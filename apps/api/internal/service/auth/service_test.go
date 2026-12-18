package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"

	"deepwrite/api/internal/config"
	"deepwrite/api/internal/domain"
	"deepwrite/api/internal/infra/cache"
	"deepwrite/api/internal/infra/mailer"
	"deepwrite/api/internal/repo/memory"
)

type captureMailer struct {
	mu   sync.Mutex
	name string
	fail error
	msgs []mailer.Message
}

func (m *captureMailer) Name() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.name
}

func (m *captureMailer) Send(ctx context.Context, msg mailer.Message) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fail != nil {
		return m.fail
	}
	m.msgs = append(m.msgs, msg)
	return nil
}

func (m *captureMailer) setName(name string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.name = name
}

func (m *captureMailer) setFail(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.fail = err
}

func (m *captureMailer) messages() []mailer.Message {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]mailer.Message, len(m.msgs))
	copy(out, m.msgs)
	return out
}

func (m *captureMailer) last() mailer.Message {
	msgs := m.messages()
	if len(msgs) == 0 {
		return mailer.Message{}
	}
	return msgs[len(msgs)-1]
}

func testAuthConfig() *config.Config {
	return &config.Config{
		App: config.AppConfig{Env: config.EnvTest, Timezone: "Asia/Shanghai", Version: "0.1.0"},
		Auth: config.AuthConfig{
			JWTSecret:      "test-only-auth-jwt-secret-0123456789abcdef",
			AccessTTL:      15 * time.Minute,
			RefreshTTL:     30 * 24 * time.Hour,
			OTPTTL:         10 * time.Minute,
			OTPDevMode:     true,
			CookieSecure:   false,
			OTPMaxAttempts: 5,
		},
		Mail: config.MailConfig{Driver: "log", FromAddress: "no-reply@deepwrite.local", FromName: "DeepWrite", Timeout: 5 * time.Second},
	}
}

type authFixture struct {
	t     *testing.T
	svc   *Service
	store *memory.Store
	kv    cache.Cache
	mail  *captureMailer
	cfg   *config.Config
}

func newAuthFixture(t *testing.T, mutate ...func(*config.Config)) *authFixture {
	t.Helper()
	cfg := testAuthConfig()
	for _, m := range mutate {
		m(cfg)
	}
	store := memory.New()
	kv := cache.NewMemory()
	mail := &captureMailer{name: "log"}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	svc := New(cfg, store, kv, mail, logger)
	t.Cleanup(func() { _ = kv.Close() })
	return &authFixture{t: t, svc: svc, store: store, kv: kv, mail: mail, cfg: cfg}
}

// newServiceWithStore builds a second service over the same store but a fresh
// cache (simulating a second instance / expired throttle state).
func (f *authFixture) newServiceWithStore() *authFixture {
	f.t.Helper()
	kv := cache.NewMemory()
	f.t.Cleanup(func() { _ = kv.Close() })
	mail := &captureMailer{name: "log"}
	svc := New(f.cfg, f.store, kv, mail, slog.New(slog.NewTextHandler(io.Discard, nil)))
	return &authFixture{t: f.t, svc: svc, store: f.store, kv: kv, mail: mail, cfg: f.cfg}
}

func (f *authFixture) requestCode(email string) string {
	f.t.Helper()
	res, err := f.svc.RequestOTP(context.Background(), RequestOTPInput{Email: email, IP: "203.0.113.10"})
	if err != nil {
		f.t.Fatalf("RequestOTP(%q): %v", email, err)
	}
	if len(res.DevCode) != 6 {
		f.t.Fatalf("dev_code = %q, want 6 digits", res.DevCode)
	}
	return res.DevCode
}

func (f *authFixture) login(email, name string) *AuthResult {
	f.t.Helper()
	code := f.requestCode(email)
	res, err := f.svc.VerifyOTP(context.Background(), VerifyOTPInput{
		Email: email, Code: code, Name: name, UserAgent: "auth-test/1.0", IP: "203.0.113.10",
	})
	if err != nil {
		f.t.Fatalf("VerifyOTP(%q): %v", email, err)
	}
	return res
}

func assertAuthErr(t *testing.T, err error, status int, code string) *Error {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error %d %s, got nil", status, code)
	}
	var ae *Error
	if !errors.As(err, &ae) {
		t.Fatalf("error is not *auth.Error: %v", err)
	}
	if ae.Status != status || ae.Code != code {
		t.Fatalf("error = %d %s (%q), want %d %s", ae.Status, ae.Code, ae.Message, status, code)
	}
	if ae.Message == "" {
		t.Fatalf("error message is empty")
	}
	return ae
}

func (f *authFixture) dropCooldown(email string) {
	f.t.Helper()
	if err := f.kv.Delete(context.Background(), otpCooldownKey(email)); err != nil {
		f.t.Fatalf("drop cooldown: %v", err)
	}
}

// ---------------------------------------------------------------------------
// OTP request: hashing, email content, rate limits
// ---------------------------------------------------------------------------

func TestRequestOTPStoresHashedCodeAndSendsChineseEmail(t *testing.T) {
	f := newAuthFixture(t)
	ctx := context.Background()
	email := "Hash.Check@University.EDU"

	res, err := f.svc.RequestOTP(ctx, RequestOTPInput{Email: email, IP: "203.0.113.10"})
	if err != nil {
		t.Fatalf("RequestOTP: %v", err)
	}
	normalized := "hash.check@university.edu"
	if res.Message != "验证码已发送，请查收邮箱" || len(res.DevCode) != 6 || !isSixDigits(res.DevCode) {
		t.Fatalf("result = %+v", res)
	}

	// The cache must hold only the keyed HMAC digest, never the raw code.
	raw, ok, err := f.kv.Get(ctx, otpCodeKey(normalized))
	if err != nil || !ok {
		t.Fatalf("stored OTP record missing: ok=%v err=%v", ok, err)
	}
	if strings.Contains(string(raw), res.DevCode) {
		t.Fatalf("cache record leaks the raw OTP code: %s", raw)
	}
	var rec otpRecord
	if err := json.Unmarshal(raw, &rec); err != nil {
		t.Fatalf("unmarshal otp record: %v", err)
	}
	wantHash := f.svc.otpCodeDigest(normalized, res.DevCode)
	if rec.CodeHash != wantHash || len(rec.CodeHash) != 64 {
		t.Fatalf("stored code hash = %q, want HMAC %q", rec.CodeHash, wantHash)
	}
	if rec.CodeHash == res.DevCode {
		t.Fatalf("code hash equals the raw code")
	}
	if until := time.Until(rec.ExpiresAt); until < 9*time.Minute || until > 10*time.Minute+5*time.Second {
		t.Fatalf("OTP expiry in %v, want ~10m", until)
	}
	ttl, err := f.kv.TTL(ctx, otpCodeKey(normalized))
	if err != nil {
		t.Fatalf("ttl: %v", err)
	}
	if ttl <= 10*time.Minute || ttl > 10*time.Minute+otpRecordGrace+5*time.Second {
		t.Fatalf("record cache TTL = %v, want OTP TTL + grace", ttl)
	}

	// Email content: normalized recipient, branded Chinese text + HTML, the code.
	msg := f.mail.last()
	if len(msg.To) != 1 || msg.To[0] != normalized {
		t.Fatalf("email recipient = %v, want %q", msg.To, normalized)
	}
	if msg.Subject != "DeepWrite 登录验证码" {
		t.Fatalf("subject = %q", msg.Subject)
	}
	for _, want := range []string{"DeepWrite", res.DevCode, "10 分钟", "仅可使用一次", "请勿转发", "工作人员不会向你索要验证码"} {
		if !strings.Contains(msg.Text, want) {
			t.Fatalf("text email missing %q:\n%s", want, msg.Text)
		}
	}
	for _, want := range []string{"DeepWrite", res.DevCode, "10 分钟", "请勿转发", "<!DOCTYPE html>", "color:#b3412f"} {
		if !strings.Contains(msg.HTML, want) {
			t.Fatalf("html email missing %q", want)
		}
	}

	// Throttle counters were created.
	if ttl, _ := f.kv.TTL(ctx, otpCooldownKey(normalized)); ttl <= 0 || ttl > otpCooldown {
		t.Fatalf("cooldown TTL = %v", ttl)
	}
	if n, err := f.kv.Incr(ctx, otpHourlyKey(normalized), time.Hour); true {
		if err != nil {
			t.Fatalf("read hourly: %v", err)
		}
		if n != 2 { // this call itself incremented from 1 to 2
			t.Fatalf("hourly counter after first request = %d, want 1", n-1)
		}
	}
	if n, err := f.kv.Incr(ctx, otpIPKey("203.0.113.10"), time.Hour); err != nil || n != 2 {
		t.Fatalf("ip counter = %d err=%v", n, err)
	}
}

func TestRequestOTPDevModeOff(t *testing.T) {
	f := newAuthFixture(t, func(cfg *config.Config) { cfg.Auth.OTPDevMode = false })
	res, err := f.svc.RequestOTP(context.Background(), RequestOTPInput{Email: "nodev@university.edu", IP: "203.0.113.11"})
	if err != nil {
		t.Fatalf("RequestOTP: %v", err)
	}
	if res.DevCode != "" {
		t.Fatalf("dev_code must be empty when OTP_DEV_MODE=false, got %q", res.DevCode)
	}
	if res.Message != "验证码已发送，请查收邮箱" {
		t.Fatalf("message = %q", res.Message)
	}
	msg := f.mail.last()
	code := sixDigitRe.FindString(msg.Text)
	if code == "" || len(msg.To) != 1 {
		t.Fatalf("email not sent with a code: %+v", msg)
	}
	// The code from the email verifies (and dev mode is off, so it came from mail).
	if _, err := f.svc.VerifyOTP(context.Background(), VerifyOTPInput{Email: "nodev@university.edu", Code: code}); err != nil {
		t.Fatalf("verify with emailed code: %v", err)
	}
}

var sixDigitRe = regexp.MustCompile(`\b[0-9]{6}\b`)

func TestMain(m *testing.M) {
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	os.Exit(m.Run())
}

func TestRequestOTPCooldownAndHourlyLimits(t *testing.T) {
	f := newAuthFixture(t)
	ctx := context.Background()
	email := "limits@university.edu"
	ip := "203.0.113.20"

	if _, err := f.svc.RequestOTP(ctx, RequestOTPInput{Email: email, IP: ip}); err != nil {
		t.Fatalf("first request: %v", err)
	}
	// Second request within 60s -> 429 with Retry-After <= 60 and no email sent.
	_, err := f.svc.RequestOTP(ctx, RequestOTPInput{Email: email, IP: ip})
	ae := assertAuthErr(t, err, 429, "rate_limited")
	if ae.RetryAfter < 1 || ae.RetryAfter > 60 {
		t.Fatalf("cooldown RetryAfter = %d, want 1..60", ae.RetryAfter)
	}
	if got := len(f.mail.messages()); got != 1 {
		t.Fatalf("throttled request sent mail: %d messages", got)
	}
	// The cooldown rejection must not consume the hourly budget.
	hourlyBefore, _, _ := f.kv.Get(ctx, otpHourlyKey(email))
	if string(hourlyBefore) != "1" {
		t.Fatalf("hourly counter after cooldown rejection = %q, want 1", hourlyBefore)
	}

	// Four more sends (cooldown cleared between) reach the 5/hour cap.
	for i := 0; i < 4; i++ {
		f.dropCooldown(email)
		if _, err := f.svc.RequestOTP(ctx, RequestOTPInput{Email: email, IP: ip}); err != nil {
			t.Fatalf("request %d within hourly limit: %v", i+2, err)
		}
	}
	if got := len(f.mail.messages()); got != 5 {
		t.Fatalf("sent %d emails, want 5", got)
	}
	// Sixth request: 429 with an hourly Retry-After and the cooldown released.
	f.dropCooldown(email)
	_, err = f.svc.RequestOTP(ctx, RequestOTPInput{Email: email, IP: ip})
	ae = assertAuthErr(t, err, 429, "rate_limited")
	if ae.RetryAfter < 1 || ae.RetryAfter > 3600 {
		t.Fatalf("hourly RetryAfter = %d, want 1..3600", ae.RetryAfter)
	}
	if got := len(f.mail.messages()); got != 5 {
		t.Fatalf("hourly-limited request sent mail: %d messages", got)
	}
	ok, err := f.kv.SetNX(ctx, otpCooldownKey(email), []byte("1"), time.Second)
	if err != nil || !ok {
		t.Fatalf("cooldown should be released after an hourly rejection (setnx ok=%v err=%v)", ok, err)
	}
	_ = f.kv.Delete(ctx, otpCooldownKey(email))

	// Once the hourly window resets, sending works again.
	if err := f.kv.Delete(ctx, otpHourlyKey(email)); err != nil {
		t.Fatalf("reset hourly: %v", err)
	}
	if _, err := f.svc.RequestOTP(ctx, RequestOTPInput{Email: email, IP: ip}); err != nil {
		t.Fatalf("request after hourly window reset: %v", err)
	}
}

func TestRequestOTPPerIPLimit(t *testing.T) {
	f := newAuthFixture(t)
	ctx := context.Background()
	ip := "203.0.113.30"
	for i := 0; i < otpIPHourlyLimit; i++ {
		email := fmt.Sprintf("ip%d@university.edu", i)
		if _, err := f.svc.RequestOTP(ctx, RequestOTPInput{Email: email, IP: ip}); err != nil {
			t.Fatalf("request %d: %v", i+1, err)
		}
	}
	if got := len(f.mail.messages()); got != otpIPHourlyLimit {
		t.Fatalf("sent %d emails before IP cap, want %d", got, otpIPHourlyLimit)
	}
	blockedEmail := "blocked@university.edu"
	_, err := f.svc.RequestOTP(ctx, RequestOTPInput{Email: blockedEmail, IP: ip})
	ae := assertAuthErr(t, err, 429, "rate_limited")
	if ae.RetryAfter < 1 || ae.RetryAfter > 3600 {
		t.Fatalf("IP RetryAfter = %d", ae.RetryAfter)
	}
	if got := len(f.mail.messages()); got != otpIPHourlyLimit {
		t.Fatalf("IP-limited request sent mail")
	}
	// No code stored for the blocked request; its cooldown was released.
	if _, found, _ := f.kv.Get(ctx, otpCodeKey(blockedEmail)); found {
		t.Fatalf("blocked request stored a code")
	}
	if ok, _ := f.kv.SetNX(ctx, otpCooldownKey(blockedEmail), []byte("1"), time.Second); !ok {
		t.Fatalf("blocked request left a cooldown behind")
	}
	_ = f.kv.Delete(ctx, otpCooldownKey(blockedEmail)) // undo the probe above
	// A different IP is unaffected.
	other := "203.0.113.31"
	if _, err := f.svc.RequestOTP(ctx, RequestOTPInput{Email: blockedEmail, IP: other}); err != nil {
		t.Fatalf("different IP should not be blocked: %v", err)
	}
}

// ---------------------------------------------------------------------------
// OTP verification: attempts, expiry, hashing, single use, login
// ---------------------------------------------------------------------------

func TestVerifyOTPWrongCodeAndAttemptCap(t *testing.T) {
	f := newAuthFixture(t)
	ctx := context.Background()
	email := "attempts@university.edu"
	code := f.requestCode(email)
	wrong := "000000"
	if code == wrong {
		wrong = "111111"
	}

	// Attempts 1..4: invalid_otp, counter grows.
	for i := 1; i <= 4; i++ {
		_, err := f.svc.VerifyOTP(ctx, VerifyOTPInput{Email: email, Code: wrong, IP: "203.0.113.40"})
		assertAuthErr(t, err, 400, "invalid_otp")
		raw, found, _ := f.kv.Get(ctx, otpAttemptsKey(email))
		if !found || string(raw) != string(rune('0'+i)) {
			t.Fatalf("attempts after %d failures = %q (found=%v), want %d", i, raw, found, i)
		}
	}
	// The 5th attempt is the last one; a correct code on it still succeeds.
	if _, err := f.svc.VerifyOTP(ctx, VerifyOTPInput{Email: email, Code: code, IP: "203.0.113.40"}); err != nil {
		t.Fatalf("correct code on 5th attempt should succeed: %v", err)
	}

	// A different email: the 5th wrong attempt locks the code.
	email2 := "attempts2@university.edu"
	code2 := f.requestCode(email2)
	wrong2 := "000000"
	if code2 == wrong2 {
		wrong2 = "111111"
	}
	for i := 1; i <= 4; i++ {
		_, err := f.svc.VerifyOTP(ctx, VerifyOTPInput{Email: email2, Code: wrong2})
		assertAuthErr(t, err, 400, "invalid_otp")
	}
	_, err := f.svc.VerifyOTP(ctx, VerifyOTPInput{Email: email2, Code: wrong2})
	assertAuthErr(t, err, 400, "otp_too_many_attempts")
	// Correct code is useless now, and attempts stay capped.
	_, err = f.svc.VerifyOTP(ctx, VerifyOTPInput{Email: email2, Code: code2})
	assertAuthErr(t, err, 400, "otp_too_many_attempts")
	// The record survives (only single-use/expiry remove it) so the lock holds.
	if _, found, _ := f.kv.Get(ctx, otpCodeKey(email2)); !found {
		t.Fatalf("attempt cap should not delete the OTP record")
	}

	// Malformed codes do not consume attempts.
	email3 := "attempts3@university.edu"
	f.requestCode(email3)
	for _, bad := range []string{"12345", "abcdef", "1234567", "12 345"} {
		_, err := f.svc.VerifyOTP(ctx, VerifyOTPInput{Email: email3, Code: bad})
		assertAuthErr(t, err, 400, "invalid_otp")
	}
	if _, found, _ := f.kv.Get(ctx, otpAttemptsKey(email3)); found {
		t.Fatalf("malformed codes must not consume attempts")
	}
	_, err = f.svc.VerifyOTP(ctx, VerifyOTPInput{Email: email3, Code: ""})
	ae := assertAuthErr(t, err, 400, "validation_error")
	if ae.Details == nil {
		t.Fatalf("missing code should carry details")
	}
}

func TestVerifyOTPExpiredAndEmailBinding(t *testing.T) {
	f := newAuthFixture(t)
	ctx := context.Background()
	email := "expired@university.edu"
	code := f.requestCode(email)

	// Move the service clock 11 minutes ahead: the record still exists (grace
	// TTL) but its ExpiresAt has passed -> otp_expired.
	realNow := f.svc.now
	f.svc.now = func() time.Time { return realNow().Add(11 * time.Minute) }
	_, err := f.svc.VerifyOTP(ctx, VerifyOTPInput{Email: email, Code: code})
	ae := assertAuthErr(t, err, 400, "otp_expired")
	_ = ae
	if _, found, _ := f.kv.Get(ctx, otpAttemptsKey(email)); found {
		t.Fatalf("expired code must not consume attempts")
	}
	// Still expired on a retry with the right code.
	_, err = f.svc.VerifyOTP(ctx, VerifyOTPInput{Email: email, Code: code})
	assertAuthErr(t, err, 400, "otp_expired")
	f.svc.now = realNow

	// A code is bound to its email: A's code cannot verify B.
	emailA := "bind-a@university.edu"
	emailB := "bind-b@university.edu"
	codeA := f.requestCode(emailA)
	codeB := f.requestCode(emailB)
	if codeA == codeB {
		// Astronomically unlikely; re-request a new code for B if it happens.
		f.dropCooldown(emailB)
		codeB = f.requestCode(emailB)
	}
	_, err = f.svc.VerifyOTP(ctx, VerifyOTPInput{Email: emailB, Code: codeA})
	assertAuthErr(t, err, 400, "invalid_otp")
	if _, err := f.svc.VerifyOTP(ctx, VerifyOTPInput{Email: emailB, Code: codeB}); err != nil {
		t.Fatalf("B's own code should verify: %v", err)
	}

	// Once the grace TTL has passed the record is gone -> invalid_otp, not expired.
	email3 := "gone@university.edu"
	code3 := f.requestCode(email3)
	if err := f.kv.Delete(ctx, otpCodeKey(email3)); err != nil {
		t.Fatalf("delete record: %v", err)
	}
	_, err = f.svc.VerifyOTP(ctx, VerifyOTPInput{Email: email3, Code: code3})
	assertAuthErr(t, err, 400, "invalid_otp")
}

func TestVerifyOTPFirstLoginCreatesUserSpaceAndSession(t *testing.T) {
	f := newAuthFixture(t)
	ctx := context.Background()
	email := "First.Login@University.EDU"
	code := f.requestCode(email)

	res, err := f.svc.VerifyOTP(ctx, VerifyOTPInput{
		Email: email, Code: code, Name: "  爱丽丝  ", UserAgent: "deepwrite-test/1.0", IP: "203.0.113.50",
	})
	if err != nil {
		t.Fatalf("VerifyOTP: %v", err)
	}
	if res.Payload == nil || res.Payload.User.Email != "first.login@university.edu" {
		t.Fatalf("payload = %+v", res.Payload)
	}
	user := res.Payload.User
	if user.ID == "" || user.Name != "爱丽丝" || user.CreatedAt.IsZero() {
		t.Fatalf("user = %+v", user)
	}
	// The access token is not the refresh token and never appears in the payload JSON.
	if res.AccessToken == "" || res.RefreshToken == "" || res.AccessToken == res.RefreshToken {
		t.Fatalf("tokens are invalid")
	}
	payloadJSON, _ := json.Marshal(res.Payload)
	for _, secret := range []string{res.AccessToken, res.RefreshToken, code} {
		if strings.Contains(string(payloadJSON), secret) {
			t.Fatalf("AuthPayload JSON leaks a token/code")
		}
	}

	// Personal space + owner membership created atomically on first login.
	if len(res.Payload.Spaces) != 1 {
		t.Fatalf("spaces = %+v", res.Payload.Spaces)
	}
	ps := res.Payload.Spaces[0]
	if ps.Kind != domain.SpaceKindPersonal || ps.Role != domain.RoleOwner || ps.Plan != domain.PlanFree ||
		ps.Name != "爱丽丝的个人空间" || ps.CreatedBy != user.ID {
		t.Fatalf("personal space = %+v", ps)
	}
	if res.Payload.ActiveSpaceID != ps.ID {
		t.Fatalf("active space = %q, want personal %q", res.Payload.ActiveSpaceID, ps.ID)
	}
	if ps.Name != personalSpaceName(user.Name) {
		t.Fatalf("personal space name = %q", ps.Name)
	}
	if _, err := f.store.GetUserByID(ctx, user.ID); err != nil {
		t.Fatalf("user not persisted: %v", err)
	}
	byEmail, err := f.store.GetUserByEmail(ctx, "first.login@university.edu")
	if err != nil || byEmail.ID != user.ID {
		t.Fatalf("user lookup by normalized email: %+v, %v", byEmail, err)
	}
	if m, err := f.store.GetMembership(ctx, ps.ID, user.ID); err != nil || m.Role != domain.RoleOwner {
		t.Fatalf("owner membership = %+v, %v", m, err)
	}

	// Session: refresh token stored only as SHA-256 hash with metadata.
	session, err := f.store.GetSessionByTokenHash(ctx, hashRefreshToken(res.RefreshToken))
	if err != nil {
		t.Fatalf("session not stored by token hash: %v", err)
	}
	if session.UserID != user.ID || session.ActiveSpaceID != ps.ID || session.RevokedAt != nil {
		t.Fatalf("session = %+v", session)
	}
	if session.TokenHash == res.RefreshToken || session.TokenHash != hashRefreshToken(res.RefreshToken) {
		t.Fatalf("refresh token must be stored as a hash only")
	}
	if len(session.TokenHash) != 64 {
		t.Fatalf("token hash length = %d", len(session.TokenHash))
	}
	if session.UserAgent != "deepwrite-test/1.0" || session.IP != "203.0.113.50" {
		t.Fatalf("session metadata = ua %q ip %q", session.UserAgent, session.IP)
	}
	if until := time.Until(session.ExpiresAt); until < 29*24*time.Hour || until > 30*24*time.Hour+time.Minute {
		t.Fatalf("refresh expiry in %v, want ~30d", until)
	}
	if until := time.Until(res.AccessExpiresAt); until < 14*time.Minute || until > 15*time.Minute+5*time.Second {
		t.Fatalf("access expiry in %v, want ~15m", until)
	}

	// Access token claims: sub/sid/role/email/jti(=session id)/iat/exp/iss.
	claims, err := f.svc.parseAccessToken(res.AccessToken)
	if err != nil {
		t.Fatalf("parse access token: %v", err)
	}
	if claims.Subject != user.ID || claims.SpaceID != ps.ID || claims.Role != domain.RoleOwner ||
		claims.Email != "first.login@university.edu" || claims.ID != session.ID || claims.Issuer != Issuer {
		t.Fatalf("access claims = %+v", claims)
	}
	if claims.IssuedAt == nil || claims.ExpiresAt == nil || !claims.ExpiresAt.After(claims.IssuedAt.Time) {
		t.Fatalf("access iat/exp = %v / %v", claims.IssuedAt, claims.ExpiresAt)
	}

	// OTP consumed: record and attempts deleted, replay fails.
	if _, found, _ := f.kv.Get(ctx, otpCodeKey("first.login@university.edu")); found {
		t.Fatalf("OTP record must be deleted after success")
	}
	if _, found, _ := f.kv.Get(ctx, otpAttemptsKey("first.login@university.edu")); found {
		t.Fatalf("OTP attempts key must be deleted after success")
	}
	_, err = f.svc.VerifyOTP(ctx, VerifyOTPInput{Email: email, Code: code})
	assertAuthErr(t, err, 400, "invalid_otp")

	// Audit: auth.login, no OTP/code field.
	logs, total, err := f.store.ListAuditLogs(ctx, ps.ID, 50, 0)
	if err != nil || total != 1 || len(logs) != 1 {
		t.Fatalf("audit logs = %d/%d, err=%v", total, len(logs), err)
	}
	entry := logs[0]
	if entry.Action != "auth.login" || entry.UserID != user.ID || entry.UserEmail != "first.login@university.edu" ||
		entry.SpaceID != ps.ID || entry.ResourceType != "session" || entry.ResourceID != session.ID ||
		entry.IP != "203.0.113.50" || entry.Metadata["method"] != "otp" {
		t.Fatalf("audit entry = %+v", entry)
	}
	auditJSON, _ := json.Marshal(entry)
	for _, secret := range []string{code, res.RefreshToken, res.AccessToken} {
		if strings.Contains(string(auditJSON), secret) {
			t.Fatalf("audit entry leaks a secret")
		}
	}
	for key := range entry.Metadata {
		if strings.Contains(strings.ToLower(key), "code") {
			t.Fatalf("audit metadata has a code key: %v", entry.Metadata)
		}
	}

	// Second login via a fresh service/cache: same user, same personal space,
	// name NOT overwritten, new session + new audit entry.
	f2 := f.newServiceWithStore()
	res2, err := f2.svc.VerifyOTP(ctx, VerifyOTPInput{Email: "first.login@university.edu", Code: f2.requestCode("first.login@university.edu"), Name: "另一个名字"})
	if err != nil {
		t.Fatalf("second login: %v", err)
	}
	if res2.Payload.User.ID != user.ID || res2.Payload.User.Name != "爱丽丝" {
		t.Fatalf("second login changed the user: %+v", res2.Payload.User)
	}
	if len(res2.Payload.Spaces) != 1 || res2.Payload.ActiveSpaceID != ps.ID {
		t.Fatalf("second login spaces = %+v", res2.Payload)
	}
	if res2.RefreshToken == res.RefreshToken {
		t.Fatalf("second login reused the refresh token")
	}
	_, total, _ = f.store.ListAuditLogs(ctx, ps.ID, 50, 0)
	if total != 2 {
		t.Fatalf("audit entries after second login = %d, want 2", total)
	}
}

func TestVerifyOTPDefaultNameAndLongName(t *testing.T) {
	f := newAuthFixture(t)
	ctx := context.Background()

	// Default name = email local part.
	res, err := f.svc.VerifyOTP(ctx, VerifyOTPInput{Email: "bob.smith@university.edu", Code: f.requestCode("bob.smith@university.edu")})
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if res.Payload.User.Name != "bob.smith" || res.Payload.Spaces[0].Name != "bob.smith的个人空间" {
		t.Fatalf("default name/space = %q / %q", res.Payload.User.Name, res.Payload.Spaces[0].Name)
	}

	// An 80-rune display name: the personal space keeps the suffix and stays <= 80.
	longName := strings.Repeat("长", 80)
	email := "long@university.edu"
	res, err = f.svc.VerifyOTP(ctx, VerifyOTPInput{Email: email, Code: f.requestCode(email), Name: longName})
	if err != nil {
		t.Fatalf("verify long name: %v", err)
	}
	spaceName := res.Payload.Spaces[0].Name
	if got := len([]rune(spaceName)); got != 80 {
		t.Fatalf("personal space name length = %d, want 80", got)
	}
	if !strings.HasSuffix(spaceName, "的个人空间") {
		t.Fatalf("personal space name lost the suffix: %q", spaceName)
	}
	if res.Payload.User.Name != longName {
		t.Fatalf("display name was altered")
	}

	// 81 runes is rejected before any user is created.
	email2 := "toolong@university.edu"
	code2 := f.requestCode(email2)
	_, err = f.svc.VerifyOTP(ctx, VerifyOTPInput{Email: email2, Code: code2, Name: strings.Repeat("长", 81)})
	ae := assertAuthErr(t, err, 400, "validation_error")
	if ae.Details == nil {
		t.Fatalf("long name error should carry details")
	}
	if _, gerr := f.store.GetUserByEmail(ctx, email2); !errors.Is(gerr, domain.ErrNotFound) {
		t.Fatalf("rejected name should not create a user (err=%v)", gerr)
	}
	// Validation failure must not consume the code: the same code works with no name.
	if _, err := f.svc.VerifyOTP(ctx, VerifyOTPInput{Email: email2, Code: code2}); err != nil {
		t.Fatalf("verify after name validation error: %v", err)
	}
}

// ---------------------------------------------------------------------------
// mail failure policy
// ---------------------------------------------------------------------------

func TestOTPRequestMailFailureRollsBack(t *testing.T) {
	f := newAuthFixture(t)
	ctx := context.Background()
	f.mail.setName("smtp")
	f.mail.setFail(errors.New("smtp: connection refused"))
	email := "mailfail@university.edu"

	_, err := f.svc.RequestOTP(ctx, RequestOTPInput{Email: email, IP: "203.0.113.60"})
	ae := assertAuthErr(t, err, 503, "mail_unavailable")
	if ae.RetryAfter <= 0 || ae.Err == nil {
		t.Fatalf("mail_unavailable should carry RetryAfter and wrap the cause: %+v", ae)
	}
	if _, found, _ := f.kv.Get(ctx, otpCodeKey(email)); found {
		t.Fatalf("failed send must delete the stored code")
	}
	if _, found, _ := f.kv.Get(ctx, otpCooldownKey(email)); found {
		t.Fatalf("failed send must delete the cooldown")
	}
	// Immediate retry after recovery works (no 60s cooldown left), with a new code.
	f.mail.setFail(nil)
	res, err := f.svc.RequestOTP(ctx, RequestOTPInput{Email: email, IP: "203.0.113.60"})
	if err != nil {
		t.Fatalf("retry after mail recovery: %v", err)
	}
	if len(res.DevCode) != 6 {
		t.Fatalf("retry dev_code = %q", res.DevCode)
	}
	if _, err := f.svc.VerifyOTP(ctx, VerifyOTPInput{Email: email, Code: res.DevCode}); err != nil {
		t.Fatalf("new code should verify: %v", err)
	}

	// The development log driver never converts a send error into a 503.
	f2 := newAuthFixture(t)
	f2.mail.setName("log")
	f2.mail.setFail(errors.New("log sink gone"))
	res2, err := f2.svc.RequestOTP(ctx, RequestOTPInput{Email: "logfail@university.edu", IP: "203.0.113.61"})
	if err != nil {
		t.Fatalf("log driver failure must be ignored: %v", err)
	}
	if _, err := f2.svc.VerifyOTP(ctx, VerifyOTPInput{Email: "logfail@university.edu", Code: res2.DevCode}); err != nil {
		t.Fatalf("code from log-driver flow should verify: %v", err)
	}
}

// ---------------------------------------------------------------------------
// refresh rotation, reuse, expiry, fallback
// ---------------------------------------------------------------------------

func TestRefreshRotatesAndRejectsReuse(t *testing.T) {
	f := newAuthFixture(t)
	ctx := context.Background()
	login := f.login("rotate@university.edu", "轮换")
	ps := login.Payload.Spaces[0]

	res, err := f.svc.Refresh(ctx, login.RefreshToken, "ua-2", "203.0.113.70")
	if err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if res.Payload.User.ID != login.Payload.User.ID || res.Payload.ActiveSpaceID != ps.ID {
		t.Fatalf("refresh payload = %+v", res.Payload)
	}
	if res.RefreshToken == "" || res.RefreshToken == login.RefreshToken {
		t.Fatalf("refresh token did not rotate")
	}
	if res.AccessToken == "" || res.AccessToken == login.AccessToken {
		t.Fatalf("access token did not rotate")
	}
	newSession, err := f.store.GetSessionByTokenHash(ctx, hashRefreshToken(res.RefreshToken))
	if err != nil {
		t.Fatalf("new session missing: %v", err)
	}
	if newSession.ID == "" || newSession.UserID != login.Payload.User.ID || newSession.ActiveSpaceID != ps.ID {
		t.Fatalf("new session = %+v", newSession)
	}
	oldSession, err := f.store.GetSessionByTokenHash(ctx, hashRefreshToken(login.RefreshToken))
	if err != nil {
		t.Fatalf("old session lookup: %v", err)
	}
	if oldSession.RevokedAt == nil {
		t.Fatalf("old session must be revoked after rotation")
	}
	if newSession.UserAgent != "ua-2" || newSession.IP != "203.0.113.70" {
		t.Fatalf("new session metadata = %+v", newSession)
	}

	// Reuse of the rotated token: 401; the new session stays valid.
	_, err = f.svc.Refresh(ctx, login.RefreshToken, "", "")
	assertAuthErr(t, err, 401, "unauthenticated")
	_, err = f.svc.Refresh(ctx, login.RefreshToken, "", "")
	assertAuthErr(t, err, 401, "unauthenticated")
	if _, err := f.svc.Refresh(ctx, res.RefreshToken, "", ""); err != nil {
		t.Fatalf("live refresh token should still work after a replay attempt: %v", err)
	}

	// Empty / garbage / tampered tokens: 401.
	for _, bad := range []string{"", "   ", "garbage", res.RefreshToken + "x"} {
		_, err := f.svc.Refresh(ctx, bad, "", "")
		assertAuthErr(t, err, 401, "unauthenticated")
	}
}

func TestRefreshConcurrentRotationAllowsExactlyOne(t *testing.T) {
	f := newAuthFixture(t)
	ctx := context.Background()
	login := f.login("race-refresh@university.edu", "并发")

	const n = 8
	var wg sync.WaitGroup
	results := make(chan error, n)
	start := make(chan struct{})
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := f.svc.Refresh(ctx, login.RefreshToken, "", "")
			results <- err
		}()
	}
	close(start)
	wg.Wait()
	close(results)

	successes, rejected := 0, 0
	for err := range results {
		if err == nil {
			successes++
			continue
		}
		ae := assertAuthErr(t, err, 401, "unauthenticated")
		if ae.Code != "unauthenticated" {
			t.Fatalf("concurrent loser error = %+v", ae)
		}
		rejected++
	}
	if successes != 1 || rejected != n-1 {
		t.Fatalf("concurrent refresh: %d successes, %d rejected; want 1/%d", successes, rejected, n-1)
	}
}

func TestRefreshExpiredAndRevokedSessions(t *testing.T) {
	f := newAuthFixture(t)
	ctx := context.Background()

	// Expired session: 401 and the session is revoked.
	login := f.login("expire-refresh@university.edu", "过期")
	realNow := f.svc.now
	f.svc.now = func() time.Time { return realNow().Add(31 * 24 * time.Hour) }
	_, err := f.svc.Refresh(ctx, login.RefreshToken, "", "")
	assertAuthErr(t, err, 401, "unauthenticated")
	f.svc.now = realNow
	expiredSession, err := f.store.GetSessionByTokenHash(ctx, hashRefreshToken(login.RefreshToken))
	if err != nil {
		t.Fatalf("expired session lookup: %v", err)
	}
	if expiredSession.RevokedAt == nil {
		t.Fatalf("expired session should be revoked on the failed refresh")
	}

	// Revoked session: 401.
	login2 := f.login("revoked-refresh@university.edu", "注销")
	sess, err := f.store.GetSessionByTokenHash(ctx, hashRefreshToken(login2.RefreshToken))
	if err != nil {
		t.Fatalf("session lookup: %v", err)
	}
	if err := f.store.RevokeSession(ctx, sess.ID); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	_, err = f.svc.Refresh(ctx, login2.RefreshToken, "", "")
	assertAuthErr(t, err, 401, "unauthenticated")
}

func TestRefreshActiveSpaceKeepsMembershipOrFallsBackToPersonal(t *testing.T) {
	f := newAuthFixture(t)
	ctx := context.Background()
	login := f.login("fallback@university.edu", "回退")
	user := login.Payload.User
	personal := login.Payload.Spaces[0]
	sess, err := f.store.GetSessionByTokenHash(ctx, hashRefreshToken(login.RefreshToken))
	if err != nil {
		t.Fatalf("session lookup: %v", err)
	}

	// Another user owns a team space; our user is a plain member of it (so the
	// membership can be removed without violating the last-owner invariant).
	other := f.login("fallback-other@university.edu", "别人")
	team := &domain.Space{ID: uuid.NewString(), Name: "团队", Kind: domain.SpaceKindTeam, Plan: domain.PlanFree, CreatedBy: other.Payload.User.ID}
	if err := f.store.CreateSpace(ctx, team); err != nil {
		t.Fatalf("create team: %v", err)
	}
	if err := f.store.AddMembership(ctx, &domain.Membership{SpaceID: team.ID, UserID: other.Payload.User.ID, Role: domain.RoleOwner}); err != nil {
		t.Fatalf("add owner: %v", err)
	}
	if err := f.store.AddMembership(ctx, &domain.Membership{SpaceID: team.ID, UserID: user.ID, Role: domain.RoleMember}); err != nil {
		t.Fatalf("add member: %v", err)
	}
	switched, err := f.svc.SwitchSpace(ctx, sess.ID, user.ID, team.ID)
	if err != nil {
		t.Fatalf("SwitchSpace: %v", err)
	}
	if switched.Payload.ActiveSpaceID != team.ID {
		t.Fatalf("switch active = %q", switched.Payload.ActiveSpaceID)
	}

	// Membership valid: refresh keeps the team space active.
	res, err := f.svc.Refresh(ctx, login.RefreshToken, "", "")
	if err != nil {
		t.Fatalf("Refresh (team active): %v", err)
	}
	if res.Payload.ActiveSpaceID != team.ID {
		t.Fatalf("refresh active = %q, want team %q", res.Payload.ActiveSpaceID, team.ID)
	}

	// Remove the membership: the next refresh falls back to the personal space.
	if err := f.store.RemoveMembership(ctx, team.ID, user.ID); err != nil {
		t.Fatalf("remove membership: %v", err)
	}
	res2, err := f.svc.Refresh(ctx, res.RefreshToken, "", "")
	if err != nil {
		t.Fatalf("Refresh (membership removed): %v", err)
	}
	if res2.Payload.ActiveSpaceID != personal.ID {
		t.Fatalf("fallback active = %q, want personal %q", res2.Payload.ActiveSpaceID, personal.ID)
	}
	if _, still := spaceByIDForTest(res2.Payload.Spaces, team.ID); still {
		t.Fatalf("removed team still listed in refresh payload")
	}
	newSess, err := f.store.GetSessionByTokenHash(ctx, hashRefreshToken(res2.RefreshToken))
	if err != nil || newSess.ActiveSpaceID != personal.ID {
		t.Fatalf("rotated session active = %+v, err=%v", newSess, err)
	}
}

func spaceByIDForTest(spaces []domain.Space, id string) (domain.Space, bool) {
	for _, sp := range spaces {
		if sp.ID == id {
			return sp, true
		}
	}
	return domain.Space{}, false
}

// ---------------------------------------------------------------------------
// switch-space
// ---------------------------------------------------------------------------

func TestSwitchSpaceUpdatesSessionAndToken(t *testing.T) {
	f := newAuthFixture(t)
	ctx := context.Background()
	login := f.login("switch@university.edu", "切换")
	user := login.Payload.User
	personal := login.Payload.Spaces[0]

	// Another user owns a team space and adds our user as a plain member.
	other := f.login("switch-other@university.edu", "别人")
	team := &domain.Space{ID: uuid.NewString(), Name: "别人的团队", Kind: domain.SpaceKindTeam, Plan: domain.PlanFree, CreatedBy: other.Payload.User.ID}
	if err := f.store.CreateSpace(ctx, team); err != nil {
		t.Fatalf("create team: %v", err)
	}
	if err := f.store.AddMembership(ctx, &domain.Membership{SpaceID: team.ID, UserID: other.Payload.User.ID, Role: domain.RoleOwner}); err != nil {
		t.Fatalf("add owner: %v", err)
	}
	if err := f.store.AddMembership(ctx, &domain.Membership{SpaceID: team.ID, UserID: user.ID, Role: domain.RoleMember}); err != nil {
		t.Fatalf("add member: %v", err)
	}
	sess, err := f.store.GetSessionByTokenHash(ctx, hashRefreshToken(login.RefreshToken))
	if err != nil {
		t.Fatalf("session lookup: %v", err)
	}

	res, err := f.svc.SwitchSpace(ctx, sess.ID, user.ID, team.ID)
	if err != nil {
		t.Fatalf("SwitchSpace: %v", err)
	}
	if res.Payload.ActiveSpaceID != team.ID || res.Payload.User.ID != user.ID {
		t.Fatalf("switch payload = %+v", res.Payload)
	}
	if sp, ok := spaceByIDForTest(res.Payload.Spaces, team.ID); !ok || sp.Role != domain.RoleMember {
		t.Fatalf("team role in payload = %+v", sp)
	}
	if res.RefreshToken != "" {
		t.Fatalf("switch-space must not mint a new refresh token")
	}
	// Access token carries the new space, current role and the same session id.
	claims, err := f.svc.parseAccessToken(res.AccessToken)
	if err != nil {
		t.Fatalf("parse new access token: %v", err)
	}
	if claims.Subject != user.ID || claims.SpaceID != team.ID || claims.Role != domain.RoleMember ||
		claims.Email != user.Email || claims.ID != sess.ID {
		t.Fatalf("switched claims = %+v", claims)
	}
	// The session's active space was updated in the store.
	updated, err := f.store.GetSessionByTokenHash(ctx, hashRefreshToken(login.RefreshToken))
	if err != nil || updated.ActiveSpaceID != team.ID {
		t.Fatalf("session active space = %+v, err=%v", updated, err)
	}
	// The refresh token stays valid and now refreshes into the team space.
	ref, err := f.svc.Refresh(ctx, login.RefreshToken, "", "")
	if err != nil {
		t.Fatalf("refresh after switch: %v", err)
	}
	if ref.Payload.ActiveSpaceID != team.ID {
		t.Fatalf("refresh after switch active = %q", ref.Payload.ActiveSpaceID)
	}

	// Switching back to personal works.
	curSess, err := f.store.GetSessionByTokenHash(ctx, hashRefreshToken(ref.RefreshToken))
	if err != nil {
		t.Fatalf("session lookup: %v", err)
	}
	back, err := f.svc.SwitchSpace(ctx, curSess.ID, user.ID, personal.ID)
	if err != nil {
		t.Fatalf("switch back: %v", err)
	}
	if back.Payload.ActiveSpaceID != personal.ID {
		t.Fatalf("switch back active = %q", back.Payload.ActiveSpaceID)
	}

	// Non-member space -> 404 not_found (existence not revealed).
	foreign := &domain.Space{ID: uuid.NewString(), Name: "无关空间", Kind: domain.SpaceKindTeam, Plan: domain.PlanFree, CreatedBy: other.Payload.User.ID}
	if err := f.store.CreateSpace(ctx, foreign); err != nil {
		t.Fatalf("create foreign: %v", err)
	}
	_, err = f.svc.SwitchSpace(ctx, curSess.ID, user.ID, foreign.ID)
	assertAuthErr(t, err, 404, "not_found")
	random := uuid.NewString()
	_, err = f.svc.SwitchSpace(ctx, curSess.ID, user.ID, random)
	assertAuthErr(t, err, 404, "not_found")

	// Validation and bad session.
	_, err = f.svc.SwitchSpace(ctx, curSess.ID, user.ID, "")
	assertAuthErr(t, err, 400, "validation_error")
	_, err = f.svc.SwitchSpace(ctx, curSess.ID, user.ID, strings.Repeat("x", maxSpaceIDLen+1))
	assertAuthErr(t, err, 400, "validation_error")
	_, err = f.svc.SwitchSpace(ctx, "no-such-session", user.ID, team.ID)
	assertAuthErr(t, err, 401, "unauthenticated")
}

// ---------------------------------------------------------------------------
// authenticate (JWT + membership re-check)
// ---------------------------------------------------------------------------

func TestAuthenticateUsesCurrentMembershipRole(t *testing.T) {
	f := newAuthFixture(t)
	ctx := context.Background()
	login := f.login("authn@university.edu", "认证")
	user := login.Payload.User

	ident, err := f.svc.Authenticate(ctx, login.AccessToken)
	if err != nil {
		t.Fatalf("Authenticate: %v", err)
	}
	sess, _ := f.store.GetSessionByTokenHash(ctx, hashRefreshToken(login.RefreshToken))
	if ident.UserID != user.ID || ident.SpaceID != login.Payload.ActiveSpaceID || ident.Role != domain.RoleOwner ||
		ident.Email != user.Email || ident.SessionID != sess.ID {
		t.Fatalf("identity = %+v", ident)
	}

	// Team where our user is a plain member: create as another owner, join, switch.
	other := f.login("authn-other@university.edu", "别人")
	team := &domain.Space{ID: uuid.NewString(), Name: "团队", Kind: domain.SpaceKindTeam, Plan: domain.PlanFree, CreatedBy: other.Payload.User.ID}
	if err := f.store.CreateSpace(ctx, team); err != nil {
		t.Fatalf("create team: %v", err)
	}
	if err := f.store.AddMembership(ctx, &domain.Membership{SpaceID: team.ID, UserID: other.Payload.User.ID, Role: domain.RoleOwner}); err != nil {
		t.Fatalf("add owner: %v", err)
	}
	if err := f.store.AddMembership(ctx, &domain.Membership{SpaceID: team.ID, UserID: user.ID, Role: domain.RoleMember}); err != nil {
		t.Fatalf("add member: %v", err)
	}
	sw, err := f.svc.SwitchSpace(ctx, sess.ID, user.ID, team.ID)
	if err != nil {
		t.Fatalf("switch: %v", err)
	}
	ident, err = f.svc.Authenticate(ctx, sw.AccessToken)
	if err != nil || ident.Role != domain.RoleMember || ident.SpaceID != team.ID {
		t.Fatalf("member identity = %+v, err=%v", ident, err)
	}
	// Promotion takes effect for the SAME token without re-issuing it.
	if err := f.store.UpdateMembershipRole(ctx, team.ID, user.ID, domain.RoleAdmin); err != nil {
		t.Fatalf("promote: %v", err)
	}
	ident, err = f.svc.Authenticate(ctx, sw.AccessToken)
	if err != nil || ident.Role != domain.RoleAdmin {
		t.Fatalf("promoted identity = %+v, err=%v", ident, err)
	}
	// Demotion too.
	if err := f.store.UpdateMembershipRole(ctx, team.ID, user.ID, domain.RoleMember); err != nil {
		t.Fatalf("demote: %v", err)
	}
	ident, err = f.svc.Authenticate(ctx, sw.AccessToken)
	if err != nil || ident.Role != domain.RoleMember {
		t.Fatalf("demoted identity = %+v, err=%v", ident, err)
	}
	// Removal -> 401 immediately.
	if err := f.store.RemoveMembership(ctx, team.ID, user.ID); err != nil {
		t.Fatalf("remove: %v", err)
	}
	_, err = f.svc.Authenticate(ctx, sw.AccessToken)
	assertAuthErr(t, err, 401, "unauthenticated")

	// A token whose role claim says owner but whose membership is member must
	// report member (the claim is never trusted).
	if err := f.store.AddMembership(ctx, &domain.Membership{SpaceID: team.ID, UserID: user.ID, Role: domain.RoleMember}); err != nil {
		t.Fatalf("re-add: %v", err)
	}
	escalated := f.signClaims(t, Claims{
		SpaceID: team.ID, Role: domain.RoleOwner, Email: user.Email,
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer: Issuer, Subject: user.ID, ID: sess.ID,
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
			IssuedAt:  jwt.NewNumericDate(time.Now()),
		},
	})
	ident, err = f.svc.Authenticate(ctx, escalated)
	if err != nil || ident.Role != domain.RoleMember {
		t.Fatalf("role claim escalation was trusted: %+v, err=%v", ident, err)
	}
}

// TestAuthenticateInvalidatesOutstandingAccessTokens covers the session check
// in Authenticate: logout, refresh rotation and switch-space must invalidate
// access tokens immediately, and a token must not be usable for another user.
func TestAuthenticateInvalidatesOutstandingAccessTokens(t *testing.T) {
	f := newAuthFixture(t)
	ctx := context.Background()

	// --- logout invalidates the current access token -------------------------
	login := f.login("session-logout@university.edu", "登出")
	if _, err := f.svc.Authenticate(ctx, login.AccessToken); err != nil {
		t.Fatalf("fresh access token rejected: %v", err)
	}
	if err := f.svc.Logout(ctx, login.RefreshToken, ""); err != nil {
		t.Fatalf("logout: %v", err)
	}
	_, err := f.svc.Authenticate(ctx, login.AccessToken)
	assertAuthErr(t, err, 401, "unauthenticated")

	// --- refresh rotation invalidates the old access token -------------------
	login2 := f.login("session-rotate@university.edu", "轮换")
	ref, err := f.svc.Refresh(ctx, login2.RefreshToken, "", "")
	if err != nil {
		t.Fatalf("refresh: %v", err)
	}
	_, err = f.svc.Authenticate(ctx, login2.AccessToken)
	assertAuthErr(t, err, 401, "unauthenticated")
	ident, err := f.svc.Authenticate(ctx, ref.AccessToken)
	if err != nil {
		t.Fatalf("new access token after rotation rejected: %v", err)
	}
	newSess, _ := f.store.GetSessionByTokenHash(ctx, hashRefreshToken(ref.RefreshToken))
	if ident.SessionID != newSess.ID {
		t.Fatalf("identity session = %q, want new session %q", ident.SessionID, newSess.ID)
	}

	// --- an expired session rejects a still-unexpired JWT --------------------
	login3 := f.login("session-expired@university.edu", "过期")
	realNow := f.svc.now
	f.svc.now = func() time.Time { return realNow().Add(31 * 24 * time.Hour) }
	_, err = f.svc.Authenticate(ctx, login3.AccessToken)
	assertAuthErr(t, err, 401, "unauthenticated")
	f.svc.now = realNow
	if _, err := f.svc.Authenticate(ctx, login3.AccessToken); err != nil {
		t.Fatalf("access token should work again once the clock is restored: %v", err)
	}

	// --- a valid session id cannot be paired with another user's subject -----
	// user1 owns a team; other is a member. user1 switches to the team, then we
	// forge a token that uses user1's session id but other's subject. The
	// membership check alone would pass; the session-user check must reject it.
	user1 := f.login("session-u1@university.edu", "用户一")
	other := f.login("session-u2@university.edu", "用户二")
	team := &domain.Space{ID: uuid.NewString(), Name: "团队", Kind: domain.SpaceKindTeam, Plan: domain.PlanFree, CreatedBy: user1.Payload.User.ID}
	if err := f.store.CreateSpace(ctx, team); err != nil {
		t.Fatalf("create team: %v", err)
	}
	if err := f.store.AddMembership(ctx, &domain.Membership{SpaceID: team.ID, UserID: user1.Payload.User.ID, Role: domain.RoleOwner}); err != nil {
		t.Fatalf("add owner: %v", err)
	}
	if err := f.store.AddMembership(ctx, &domain.Membership{SpaceID: team.ID, UserID: other.Payload.User.ID, Role: domain.RoleMember}); err != nil {
		t.Fatalf("add member: %v", err)
	}
	sess1, _ := f.store.GetSessionByTokenHash(ctx, hashRefreshToken(user1.RefreshToken))
	sw, err := f.svc.SwitchSpace(ctx, sess1.ID, user1.Payload.User.ID, team.ID)
	if err != nil {
		t.Fatalf("switch: %v", err)
	}
	// Switching invalidates the previous access token immediately...
	_, err = f.svc.Authenticate(ctx, user1.AccessToken)
	assertAuthErr(t, err, 401, "unauthenticated")
	// ...while the new one works.
	if _, err := f.svc.Authenticate(ctx, sw.AccessToken); err != nil {
		t.Fatalf("switched access token rejected: %v", err)
	}
	// Forged token: user1's live session, other's subject (other IS a member of
	// the team, so only the session-user check stands in the way).
	forged := f.signClaims(t, Claims{
		SpaceID: team.ID, Role: domain.RoleMember, Email: other.Payload.User.Email,
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer: Issuer, Subject: other.Payload.User.ID, ID: sess1.ID,
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
			IssuedAt:  jwt.NewNumericDate(time.Now()),
		},
	})
	_, err = f.svc.Authenticate(ctx, forged)
	assertAuthErr(t, err, 401, "unauthenticated")

	// A token with a valid session but the pre-switch active space is rejected.
	staleSpace := f.signClaims(t, Claims{
		SpaceID: user1.Payload.ActiveSpaceID, Role: domain.RoleOwner, Email: user1.Payload.User.Email,
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer: Issuer, Subject: user1.Payload.User.ID, ID: sess1.ID,
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
			IssuedAt:  jwt.NewNumericDate(time.Now()),
		},
	})
	_, err = f.svc.Authenticate(ctx, staleSpace)
	assertAuthErr(t, err, 401, "unauthenticated")

	// A token whose session id does not exist at all is rejected even with a
	// valid signature and a real membership.
	ghost := f.signClaims(t, Claims{
		SpaceID: team.ID, Role: domain.RoleOwner, Email: user1.Payload.User.Email,
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer: Issuer, Subject: user1.Payload.User.ID, ID: uuid.NewString(),
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
			IssuedAt:  jwt.NewNumericDate(time.Now()),
		},
	})
	_, err = f.svc.Authenticate(ctx, ghost)
	assertAuthErr(t, err, 401, "unauthenticated")
}

func (f *authFixture) signClaims(t *testing.T, claims Claims) string {
	t.Helper()
	signed, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(f.svc.jwtSecret)
	if err != nil {
		t.Fatalf("sign claims: %v", err)
	}
	return signed
}

func TestAuthenticateRejectsBadTokens(t *testing.T) {
	f := newAuthFixture(t)
	ctx := context.Background()
	login := f.login("badtoken@university.edu", "坏令牌")
	user := login.Payload.User
	sess, _ := f.store.GetSessionByTokenHash(ctx, hashRefreshToken(login.RefreshToken))

	now := time.Now().UTC()
	valid := func() Claims {
		return Claims{
			SpaceID: login.Payload.ActiveSpaceID, Role: domain.RoleOwner, Email: user.Email,
			RegisteredClaims: jwt.RegisteredClaims{
				Issuer: Issuer, Subject: user.ID, ID: sess.ID,
				ExpiresAt: jwt.NewNumericDate(now.Add(time.Hour)), IssuedAt: jwt.NewNumericDate(now),
			},
		}
	}

	// Empty / garbage.
	for _, bad := range []string{"", "not.a.jwt", "eyJhbGciOiJub25lIn0.eyJzdWIiOiJ4In0."} {
		_, err := f.svc.Authenticate(ctx, bad)
		assertAuthErr(t, err, 401, "unauthenticated")
	}
	// Signed with the wrong secret.
	wrongSecret, _ := jwt.NewWithClaims(jwt.SigningMethodHS256, valid()).SignedString([]byte("some-other-secret-value-0123456789abcdef"))
	_, err := f.svc.Authenticate(ctx, wrongSecret)
	assertAuthErr(t, err, 401, "unauthenticated")

	// Expired.
	c := valid()
	c.ExpiresAt = jwt.NewNumericDate(now.Add(-time.Minute))
	_, err = f.svc.Authenticate(ctx, f.signClaims(t, c))
	assertAuthErr(t, err, 401, "unauthenticated")

	// Wrong issuer.
	c = valid()
	c.Issuer = "not-deepwrite"
	_, err = f.svc.Authenticate(ctx, f.signClaims(t, c))
	assertAuthErr(t, err, 401, "unauthenticated")

	// Missing required claims.
	for _, mutate := range []func(*Claims){
		func(c *Claims) { c.Subject = "" },
		func(c *Claims) { c.SpaceID = "" },
		func(c *Claims) { c.ID = "" },
	} {
		c = valid()
		mutate(&c)
		_, err = f.svc.Authenticate(ctx, f.signClaims(t, c))
		assertAuthErr(t, err, 401, "unauthenticated")
	}

	// Valid signature but no membership in the claimed space.
	c = valid()
	c.SpaceID = uuid.NewString()
	_, err = f.svc.Authenticate(ctx, f.signClaims(t, c))
	assertAuthErr(t, err, 401, "unauthenticated")

	// alg=none style token is rejected (signature cannot be valid).
	unsigned, _ := jwt.NewWithClaims(jwt.SigningMethodNone, valid()).SignedString(jwt.UnsafeAllowNoneSignatureType)
	_, err = f.svc.Authenticate(ctx, unsigned)
	assertAuthErr(t, err, 401, "unauthenticated")

	// The genuine token still works.
	if _, err := f.svc.Authenticate(ctx, login.AccessToken); err != nil {
		t.Fatalf("valid token rejected: %v", err)
	}
}

// ---------------------------------------------------------------------------
// logout + helpers
// ---------------------------------------------------------------------------

func TestLogoutRevokesSessionIdempotently(t *testing.T) {
	f := newAuthFixture(t)
	ctx := context.Background()
	login := f.login("logout@university.edu", "登出")
	sess, err := f.store.GetSessionByTokenHash(ctx, hashRefreshToken(login.RefreshToken))
	if err != nil {
		t.Fatalf("session lookup: %v", err)
	}
	if sess.RevokedAt != nil {
		t.Fatalf("fresh session is already revoked")
	}

	// Logout by refresh token revokes the session; refresh then fails.
	if err := f.svc.Logout(ctx, login.RefreshToken, ""); err != nil {
		t.Fatalf("Logout: %v", err)
	}
	revoked, _ := f.store.GetSessionByTokenHash(ctx, hashRefreshToken(login.RefreshToken))
	if revoked.RevokedAt == nil {
		t.Fatalf("session not revoked by logout")
	}
	_, err = f.svc.Refresh(ctx, login.RefreshToken, "", "")
	assertAuthErr(t, err, 401, "unauthenticated")

	// Idempotent: repeating, unknown tokens and empty cookies are not errors.
	for _, tc := range []struct{ refresh, access string }{
		{login.RefreshToken, ""},
		{"unknown-token", ""},
		{"", ""},
		{"", "unknown-session-id"},
	} {
		if err := f.svc.Logout(ctx, tc.refresh, tc.access); err != nil {
			t.Fatalf("Logout(%q,%q) = %v, want nil", tc.refresh, tc.access, err)
		}
	}

	// Logout with only an access session id (no refresh cookie) revokes it.
	login2 := f.login("logout2@university.edu", "登出2")
	sess2, _ := f.store.GetSessionByTokenHash(ctx, hashRefreshToken(login2.RefreshToken))
	if err := f.svc.Logout(ctx, "", sess2.ID); err != nil {
		t.Fatalf("Logout by access session: %v", err)
	}
	_, err = f.svc.Refresh(ctx, login2.RefreshToken, "", "")
	assertAuthErr(t, err, 401, "unauthenticated")

	// Logout revokes BOTH the refresh session and a different access session.
	login3 := f.login("logout3@university.edu", "登出3")
	// Create a second session for the same user, then pass one as refresh and
	// the other as access session (the cooldown is cleared to allow a second send).
	f.dropCooldown("logout3@university.edu")
	second, err := f.svc.VerifyOTP(ctx, VerifyOTPInput{Email: "logout3@university.edu", Code: f.requestCode("logout3@university.edu")})
	if err != nil {
		t.Fatalf("second login: %v", err)
	}
	sessB, _ := f.store.GetSessionByTokenHash(ctx, hashRefreshToken(second.RefreshToken))
	if err := f.svc.Logout(ctx, login3.RefreshToken, sessB.ID); err != nil {
		t.Fatalf("Logout two sessions: %v", err)
	}
	// Both sessions are revoked (one via the refresh cookie, one via the
	// access cookie's session id).
	for _, token := range []string{login3.RefreshToken, second.RefreshToken} {
		s, serr := f.store.GetSessionByTokenHash(ctx, hashRefreshToken(token))
		if serr != nil || s.RevokedAt == nil {
			t.Fatalf("session for token was not revoked: %+v err=%v", s, serr)
		}
	}
	// Both refresh tokens are dead.
	_, err = f.svc.Refresh(ctx, login3.RefreshToken, "", "")
	assertAuthErr(t, err, 401, "unauthenticated")
	_, err = f.svc.Refresh(ctx, second.RefreshToken, "", "")
	assertAuthErr(t, err, 401, "unauthenticated")
}

func TestActiveSessionAndAccessSessionHelpers(t *testing.T) {
	f := newAuthFixture(t)
	ctx := context.Background()
	login := f.login("helpers@university.edu", "辅助")
	sess, _ := f.store.GetSessionByTokenHash(ctx, hashRefreshToken(login.RefreshToken))

	if sid, uid := f.svc.ActiveSession(ctx, login.RefreshToken); sid != sess.ID || uid != login.Payload.User.ID {
		t.Fatalf("ActiveSession = %q/%q, want %q/%q", sid, uid, sess.ID, login.Payload.User.ID)
	}
	for _, bad := range []string{"", "garbage", login.RefreshToken + "x"} {
		if sid, uid := f.svc.ActiveSession(ctx, bad); sid != "" || uid != "" {
			t.Fatalf("ActiveSession(%q) = %q/%q, want empty", bad, sid, uid)
		}
	}
	// Expired refresh token -> no active session.
	realNow := f.svc.now
	f.svc.now = func() time.Time { return realNow().Add(31 * 24 * time.Hour) }
	if sid, _ := f.svc.ActiveSession(ctx, login.RefreshToken); sid != "" {
		t.Fatalf("expired refresh token still resolved to a session")
	}
	f.svc.now = realNow
	// Revoked -> empty.
	if err := f.svc.Logout(ctx, login.RefreshToken, ""); err != nil {
		t.Fatalf("logout: %v", err)
	}
	if sid, _ := f.svc.ActiveSession(ctx, login.RefreshToken); sid != "" {
		t.Fatalf("revoked refresh token still resolved to a session")
	}

	// SessionIDFromAccessToken: signature-valid tokens (even expired) yield the
	// session id; anything else yields "".
	login2 := f.login("helpers2@university.edu", "辅助2")
	sess2, _ := f.store.GetSessionByTokenHash(ctx, hashRefreshToken(login2.RefreshToken))
	if got := f.svc.SessionIDFromAccessToken(login2.AccessToken); got != sess2.ID {
		t.Fatalf("SessionIDFromAccessToken = %q, want %q", got, sess2.ID)
	}
	expiredClaims := Claims{
		SpaceID: login2.Payload.ActiveSpaceID, Role: domain.RoleOwner, Email: login2.Payload.User.Email,
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer: Issuer, Subject: login2.Payload.User.ID, ID: sess2.ID,
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(-time.Hour)),
			IssuedAt:  jwt.NewNumericDate(time.Now().Add(-2 * time.Hour)),
		},
	}
	expired := f.signClaims(t, expiredClaims)
	if got := f.svc.SessionIDFromAccessToken(expired); got != sess2.ID {
		t.Fatalf("expired access token should still reveal its session for logout, got %q", got)
	}
	wrongIssuer := expiredClaims
	wrongIssuer.Issuer = "other"
	if got := f.svc.SessionIDFromAccessToken(f.signClaims(t, wrongIssuer)); got != "" {
		t.Fatalf("wrong-issuer token must not yield a session id")
	}
	wrongKey, _ := jwt.NewWithClaims(jwt.SigningMethodHS256, expiredClaims).SignedString([]byte("another-secret-0123456789abcdefghij"))
	for _, bad := range []string{"", "garbage", login2.AccessToken + "x", wrongKey} {
		if got := f.svc.SessionIDFromAccessToken(bad); got != "" {
			t.Fatalf("SessionIDFromAccessToken(%q) = %q, want empty", bad, got)
		}
	}
}

// ---------------------------------------------------------------------------
// profile updates + validation helpers
// ---------------------------------------------------------------------------

func TestUpdateNameAndValidationHelpers(t *testing.T) {
	f := newAuthFixture(t)
	ctx := context.Background()
	login := f.login("rename@university.edu", "旧名")
	userID := login.Payload.User.ID

	u, err := f.svc.UpdateName(ctx, userID, "  新名字  ")
	if err != nil {
		t.Fatalf("UpdateName: %v", err)
	}
	if u.Name != "新名字" || u.ID != userID {
		t.Fatalf("updated user = %+v", u)
	}
	if got, _ := f.store.GetUserByID(ctx, userID); got.Name != "新名字" {
		t.Fatalf("name not persisted: %+v", got)
	}
	// 80 runes allowed, 81 rejected, empty/control rejected.
	if _, err := f.svc.UpdateName(ctx, userID, strings.Repeat("名", 80)); err != nil {
		t.Fatalf("80-rune name rejected: %v", err)
	}
	_, err = f.svc.UpdateName(ctx, userID, strings.Repeat("名", 81))
	ae := assertAuthErr(t, err, 400, "validation_error")
	if ae.Details == nil {
		t.Fatalf("name validation error missing details")
	}
	for _, bad := range []string{"", "   ", "a\nb", "a\tb", "a\x00b"} {
		_, err := f.svc.UpdateName(ctx, userID, bad)
		assertAuthErr(t, err, 400, "validation_error")
	}
	// Unknown user -> 401 (account gone).
	_, err = f.svc.UpdateName(ctx, uuid.NewString(), "某人")
	assertAuthErr(t, err, 401, "unauthenticated")

	// Email normalization table.
	validEmails := map[string]string{
		"Teacher@University.EDU":      "teacher@university.edu",
		"  a.b+tag@sub.example.edu  ": "a.b+tag@sub.example.edu",
		"first_last@example.co.uk":    "first_last@example.co.uk",
		"x@y.io":                      "x@y.io",
		"USER-1@LAB.EXAMPLE.AC.UK":    "user-1@lab.example.ac.uk",
	}
	for in, want := range validEmails {
		got, err := NormalizeEmail(in)
		if err != nil || got != want {
			t.Fatalf("NormalizeEmail(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	invalidEmails := []string{
		"", "   ", "plainaddress", "@example.com", "user@", "user@localhost",
		"user@@example.com", "user name@example.com", "user@exa mple.com",
		"user@example..com", ".user@example.com", "user.@example.com",
		"user..name@example.com", "user@-example.com", "user@example-.com",
		strings.Repeat("a", 65) + "@example.com",
		"user@example.com\nBcc:evil@example.com",
	}
	for _, bad := range invalidEmails {
		if got, err := NormalizeEmail(bad); err == nil {
			t.Fatalf("NormalizeEmail(%q) = %q, want error", bad, got)
		}
	}

	// personalSpaceName: suffix kept, total <= 80.
	if got := personalSpaceName("老师"); got != "老师的个人空间" {
		t.Fatalf("personalSpaceName(老师) = %q", got)
	}
	if got := personalSpaceName(strings.Repeat("长", 80)); len([]rune(got)) != 80 || !strings.HasSuffix(got, "的个人空间") {
		t.Fatalf("personalSpaceName(80 runes) = %q (%d runes)", got, len([]rune(got)))
	}
	if got := personalSpaceName("   "); got != "用户的个人空间" {
		t.Fatalf("personalSpaceName(blank) = %q", got)
	}
	if got := truncateRunes("中文abc", 2); got != "中文" {
		t.Fatalf("truncateRunes = %q", got)
	}
	if got := truncateRunes("abc", 0); got != "" {
		t.Fatalf("truncateRunes(s,0) = %q", got)
	}
}

// TestNewFallsBackSafely ensures nil collaborators do not panic and that an
// unavailable mailer produces 503 mail_unavailable rather than a panic.
func TestNewFallsBackSafely(t *testing.T) {
	cfg := testAuthConfig()
	store := memory.New()
	svc := New(cfg, store, nil, nil, nil)
	if svc.cache == nil || svc.mail == nil || svc.logger == nil {
		t.Fatalf("New did not fill defaults")
	}
	_, err := svc.RequestOTP(context.Background(), RequestOTPInput{Email: "nomail@university.edu", IP: "203.0.113.80"})
	ae := assertAuthErr(t, err, 503, "mail_unavailable")
	if ae.RetryAfter <= 0 {
		t.Fatalf("mail_unavailable RetryAfter = %d", ae.RetryAfter)
	}
	// No plaintext code left behind after the rollback.
	if _, found, _ := svc.cache.Get(context.Background(), otpCodeKey("nomail@university.edu")); found {
		t.Fatalf("code left behind after unavailable mailer")
	}
}

// TestVerifyOTPConcurrentSingleUse fires several simultaneous verifications
// with the same correct code: exactly one may sign in (atomic SetNX claim),
// the others get invalid_otp, and only one auth.login is audited.
func TestVerifyOTPConcurrentSingleUse(t *testing.T) {
	f := newAuthFixture(t)
	ctx := context.Background()
	email := "single-use-race@university.edu"
	code := f.requestCode(email)

	const n = 4
	start := make(chan struct{})
	results := make(chan error, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := f.svc.VerifyOTP(ctx, VerifyOTPInput{Email: email, Code: code})
			results <- err
		}()
	}
	close(start)
	wg.Wait()
	close(results)

	successes := 0
	for err := range results {
		if err == nil {
			successes++
			continue
		}
		var ae *Error
		if !errors.As(err, &ae) || ae.Status != 400 || ae.Code != "invalid_otp" {
			t.Fatalf("concurrent duplicate returned unexpected error: %v", err)
		}
	}
	if successes != 1 {
		t.Fatalf("concurrent single-use verify: %d successes, want exactly 1", successes)
	}
	user, err := f.store.GetUserByEmail(ctx, email)
	if err != nil {
		t.Fatalf("user missing: %v", err)
	}
	spaces, err := f.store.ListSpacesByUser(ctx, user.ID)
	if err != nil || len(spaces) != 1 {
		t.Fatalf("spaces = %+v, err=%v", spaces, err)
	}
	_, total, err := f.store.ListAuditLogs(ctx, spaces[0].ID, 50, 0)
	if err != nil || total != 1 {
		t.Fatalf("audit logins = %d, err=%v; want exactly 1", total, err)
	}
	// A new request clears the used marker and works.
	f.dropCooldown(email)
	code2 := f.requestCode(email)
	if _, err := f.svc.VerifyOTP(ctx, VerifyOTPInput{Email: email, Code: code2}); err != nil {
		t.Fatalf("new code after a completed login: %v", err)
	}
}
