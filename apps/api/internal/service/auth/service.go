// Package auth implements DeepWrite's authentication use cases: email OTP
// sign-in with rate limits and attempt caps, rotating refresh sessions, HS256
// access tokens, active-space switching and logout. It depends only on the
// Store and Cache ports plus the mailer, so it is testable without HTTP.
package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"math/big"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"

	"deepwrite/api/internal/config"
	"deepwrite/api/internal/domain"
	"deepwrite/api/internal/infra/cache"
	"deepwrite/api/internal/infra/mailer"
	"deepwrite/api/internal/observability"
	"deepwrite/api/internal/repo"
)

const (
	// defaultJWTSecret mirrors config's development fallback so manually built
	// test configs without JWTSecret still work. Production config validation
	// requires an explicit 32+ character secret.
	defaultJWTSecret = "dev-only-deepwrite-jwt-secret-change-me-0001"

	// OTP / throttling policy (docs/API.md): 1 per 60s per email, 5 per hour
	// per email, a modest 120 per hour per IP, 10 minute validity, 5 attempts.
	otpCooldown          = 60 * time.Second
	otpHourlyWindow      = time.Hour
	otpEmailHourlyLimit  = 5
	otpIPHourlyLimit     = 120
	otpRecordGrace       = 30 * time.Minute
	otpCodeLength        = 6
	otpDefaultTTL        = 10 * time.Minute
	otpDefaultMaxAttemps = 5

	defaultAccessTTL  = 15 * time.Minute
	defaultRefreshTTL = 30 * 24 * time.Hour

	maxNameRunes     = 80
	maxUserAgentLen  = 512
	maxIPLen         = 64
	maxSpaceIDLen    = 128
	personalSuffix   = "的个人空间"
	maxSpaceNameLen  = 80
	defaultSpaceName = "用户"
)

// Cache key layout. The Redis implementation adds its "dw:" namespace on top.
func otpCodeKey(email string) string     { return "auth:otp:code:" + email }
func otpAttemptsKey(email string) string { return "auth:otp:attempts:" + email }
func otpCooldownKey(email string) string { return "auth:otp:cooldown:" + email }
func otpHourlyKey(email string) string   { return "auth:otp:hourly:" + email }
func otpIPKey(ip string) string          { return "auth:otp:ip:" + ip }
func otpUsedKey(email string) string     { return "auth:otp:used:" + email }

// otpRecord is stored in the cache with a TTL slightly longer than the code's
// validity so an expired-but-known code can be reported as otp_expired rather
// than a generic invalid code. ExpiresAt is authoritative. The code itself is
// never stored: CodeHash is an HMAC-SHA256 (keyed from the app secret) over
// "email:code", so a cache dump does not reveal usable sign-in codes.
type otpRecord struct {
	CodeHash  string    `json:"code_hash"`
	ExpiresAt time.Time `json:"expires_at"`
}

// Service is the auth use-case layer. Construct it once and share it across
// all requests; it is safe for concurrent use (all mutable state lives in the
// store/cache).
type Service struct {
	cfg            *config.Config
	store          repo.Store
	cache          cache.Cache
	mail           mailer.Mailer
	logger         *slog.Logger
	jwtSecret      []byte
	otpKey         []byte // derived HMAC key; the raw code never enters the cache
	accessTTL      time.Duration
	refreshTTL     time.Duration
	otpTTL         time.Duration
	otpMaxAttempts int
	now            func() time.Time
}

// New builds the auth service. Nil collaborators fall back to safe defaults
// (memory cache, a mailer that reports itself unavailable, slog.Default) so
// miswiring surfaces as a clear error instead of a panic.
func New(cfg *config.Config, store repo.Store, kv cache.Cache, mail mailer.Mailer, logger *slog.Logger) *Service {
	if cfg == nil {
		cfg = &config.Config{}
	}
	if logger == nil {
		logger = slog.Default()
	}
	if kv == nil {
		kv = cache.NewMemory()
	}
	if mail == nil {
		mail = unavailableMailer{}
	}
	secret := cfg.Auth.JWTSecret
	if secret == "" {
		secret = defaultJWTSecret
	}
	// Derive a separate key for OTP digests so the JWT signing key is not used
	// directly for another purpose (domain separation).
	otpKeySum := sha256.Sum256([]byte("deepwrite-otp-hmac-v1:" + secret))
	s := &Service{
		cfg:            cfg,
		store:          store,
		cache:          kv,
		mail:           mail,
		logger:         logger,
		jwtSecret:      []byte(secret),
		otpKey:         otpKeySum[:],
		accessTTL:      cfg.Auth.AccessTTL,
		refreshTTL:     cfg.Auth.RefreshTTL,
		otpTTL:         cfg.Auth.OTPTTL,
		otpMaxAttempts: cfg.Auth.OTPMaxAttempts,
		now:            time.Now,
	}
	if s.accessTTL <= 0 {
		s.accessTTL = defaultAccessTTL
	}
	if s.refreshTTL <= 0 {
		s.refreshTTL = defaultRefreshTTL
	}
	if s.otpTTL <= 0 {
		s.otpTTL = otpDefaultTTL
	}
	if s.otpMaxAttempts <= 0 {
		s.otpMaxAttempts = otpDefaultMaxAttemps
	}
	return s
}

// unavailableMailer is used only when no mailer was supplied; it makes OTP
// delivery fail loudly (503 mail_unavailable) instead of pretending to send.
type unavailableMailer struct{}

func (unavailableMailer) Name() string { return "unavailable" }

func (unavailableMailer) Send(context.Context, mailer.Message) error {
	return mailer.ErrNotConfigured
}

// AuthPayload is the body of /auth/otp/verify, /auth/refresh, /auth/me and
// /auth/switch-space.
type AuthPayload struct {
	User          domain.User    `json:"user"`
	Spaces        []domain.Space `json:"spaces"`
	ActiveSpaceID string         `json:"active_space_id"`
}

// AuthResult is returned by flows that mint tokens. AccessToken is always
// present; RefreshToken is empty for switch-space (the refresh token stays).
type AuthResult struct {
	Payload          *AuthPayload
	AccessToken      string
	RefreshToken     string
	AccessExpiresAt  time.Time
	RefreshExpiresAt time.Time
}

// Identity is the authenticated principal placed on the request context by the
// HTTP middleware. Role is always the CURRENT role from the store.
type Identity struct {
	UserID    string
	Email     string
	SpaceID   string
	Role      string
	SessionID string
}

// RequestOTPInput is the input to RequestOTP. IP may be empty.
type RequestOTPInput struct {
	Email string
	IP    string
}

// RequestOTPResult is the body of POST /auth/otp/request. DevCode is only set
// when OTP_DEV_MODE is enabled.
type RequestOTPResult struct {
	Message string `json:"message"`
	DevCode string `json:"dev_code,omitempty"`
}

// VerifyOTPInput is the input to VerifyOTP.
type VerifyOTPInput struct {
	Email     string
	Code      string
	Name      string
	UserAgent string
	IP        string
}

// ---------------------------------------------------------------------------
// OTP request
// ---------------------------------------------------------------------------

// RequestOTP issues a one-time code. It never reveals whether the email has an
// account: the same throttles and the same success response apply to every
// syntactically valid address. Codes are stored before the email is sent; if
// delivery fails (other than the development log driver) the code and the
// 60-second cooldown are removed and a 503 mail_unavailable error is returned
// so the user can retry immediately.
func (s *Service) RequestOTP(ctx context.Context, in RequestOTPInput) (*RequestOTPResult, error) {
	email, err := normalizeEmail(in.Email)
	if err != nil {
		return nil, validationErr("请输入有效的邮箱地址", map[string]any{"field": "email"})
	}

	// 1) Per-email cooldown: 1 request per 60 seconds. Acquiring it first means
	//    cooldown-rejected clicks do not consume the hourly/IP budgets.
	cooldownKey := otpCooldownKey(email)
	acquired, err := s.cache.SetNX(ctx, cooldownKey, []byte("1"), otpCooldown)
	if err != nil {
		s.otpMetric("request", "error")
		return nil, internalErr(err)
	}
	if !acquired {
		s.otpMetric("request", "throttled")
		return nil, rateLimitedErr("验证码发送过于频繁，请稍后再试", s.retryAfter(ctx, cooldownKey, otpCooldown))
	}

	// 2) Per-IP hourly budget (30). Only requests that passed the cooldown are
	//    counted, i.e. actual send attempts.
	if ip := sanitizeIP(in.IP); ip != "" {
		ipKey := otpIPKey(ip)
		n, err := s.cache.Incr(ctx, ipKey, otpHourlyWindow)
		if err != nil {
			s.releaseCooldown(ctx, cooldownKey)
			s.otpMetric("request", "error")
			return nil, internalErr(err)
		}
		if n > otpIPHourlyLimit {
			s.releaseCooldown(ctx, cooldownKey)
			s.otpMetric("request", "throttled")
			return nil, rateLimitedErr("请求过于频繁，请稍后再试", s.retryAfter(ctx, ipKey, otpHourlyWindow))
		}
	}

	// 3) Per-email hourly budget (5). Fixed window: the TTL is set when the
	//    first request creates the key.
	hourlyKey := otpHourlyKey(email)
	n, err := s.cache.Incr(ctx, hourlyKey, otpHourlyWindow)
	if err != nil {
		s.releaseCooldown(ctx, cooldownKey)
		s.otpMetric("request", "error")
		return nil, internalErr(err)
	}
	if n > otpEmailHourlyLimit {
		s.releaseCooldown(ctx, cooldownKey)
		s.otpMetric("request", "throttled")
		return nil, rateLimitedErr("该邮箱验证码请求次数过多，请稍后再试", s.retryAfter(ctx, hourlyKey, otpHourlyWindow))
	}

	// 4) Generate and store the code (with a grace TTL for expiry reporting).
	code, err := generateOTP()
	if err != nil {
		s.releaseCooldown(ctx, cooldownKey)
		s.otpMetric("request", "error")
		return nil, internalErr(err)
	}
	now := s.now().UTC()
	// Only the keyed digest of the code is persisted; the raw digits exist in
	// memory, the outbound email and (in dev mode) the response's dev_code.
	record, err := json.Marshal(otpRecord{CodeHash: s.otpCodeDigest(email, code), ExpiresAt: now.Add(s.otpTTL)})
	if err != nil {
		s.releaseCooldown(ctx, cooldownKey)
		s.otpMetric("request", "error")
		return nil, internalErr(err)
	}
	if err := s.cache.Set(ctx, otpCodeKey(email), record, s.otpTTL+otpRecordGrace); err != nil {
		s.releaseCooldown(ctx, cooldownKey)
		s.otpMetric("request", "error")
		return nil, internalErr(err)
	}
	// A fresh code starts with a fresh attempt budget and is not marked used.
	for _, staleKey := range []string{otpAttemptsKey(email), otpUsedKey(email)} {
		if err := s.cache.Delete(ctx, staleKey); err != nil {
			s.cleanup(ctx, otpCodeKey(email), cooldownKey)
			s.otpMetric("request", "error")
			return nil, internalErr(err)
		}
	}

	// 5) Send. The dev log driver is best-effort; every real driver failure is
	//    surfaced and the stored code + cooldown are rolled back.
	emailMsg := buildOTPEmail(code, s.otpTTL)
	sendErr := s.mail.Send(ctx, mailer.Message{
		To:      []string{email},
		Subject: emailMsg.Subject,
		Text:    emailMsg.Text,
		HTML:    emailMsg.HTML,
	})
	if sendErr != nil {
		if s.mail.Name() == "log" {
			s.logger.Warn("otp mail (log driver) failed; continuing", "error", sendErr)
		} else {
			s.cleanup(ctx, otpCodeKey(email), cooldownKey)
			s.otpMetric("request", "mail_failed")
			s.logger.Error("otp email delivery failed",
				"driver", s.mail.Name(),
				"to", email,
				"error", sendErr,
			)
			return nil, mailUnavailableErr(sendErr)
		}
	}

	s.otpMetric("request", "requested")
	res := &RequestOTPResult{Message: "验证码已发送，请查收邮箱"}
	if s.cfg.Auth.OTPDevMode {
		res.DevCode = code
	}
	return res, nil
}

// releaseCooldown frees the 60-second cooldown after a request was rejected by
// a higher-level budget or failed before sending.
func (s *Service) releaseCooldown(ctx context.Context, key string) {
	s.cleanup(ctx, key)
}

// cleanup deletes cache keys using a context detached from the request so a
// client disconnect cannot leave a consumable OTP or a stale cooldown behind.
func (s *Service) cleanup(ctx context.Context, keys ...string) {
	cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	for _, key := range keys {
		if err := s.cache.Delete(cctx, key); err != nil {
			s.logger.Warn("auth: cache cleanup failed", "key", key, "error", err)
		}
	}
}

// retryAfter converts the TTL of a rate-limit key into whole seconds for the
// Retry-After header, falling back to the window when the TTL is unreadable.
func (s *Service) retryAfter(ctx context.Context, key string, fallback time.Duration) int {
	ttl, err := s.cache.TTL(ctx, key)
	if err != nil || ttl <= 0 {
		ttl = fallback
	}
	secs := int(math.Ceil(ttl.Seconds()))
	if secs < 1 {
		secs = 1
	}
	return secs
}

// ---------------------------------------------------------------------------
// OTP verification / login
// ---------------------------------------------------------------------------

// VerifyOTP validates a code and signs the user in. On first successful
// verification it atomically creates the user, their personal space and the
// owner membership. Success creates a new session, sets the active space to
// the personal space and records an auth.login audit entry (without the code).
func (s *Service) VerifyOTP(ctx context.Context, in VerifyOTPInput) (*AuthResult, error) {
	email, err := normalizeEmail(in.Email)
	if err != nil {
		return nil, validationErr("请输入有效的邮箱地址", map[string]any{"field": "email"})
	}
	code := strings.TrimSpace(in.Code)
	if code == "" {
		return nil, validationErr("请输入验证码", map[string]any{"field": "code"})
	}
	if !isSixDigits(code) {
		s.otpMetric("verify", "invalid")
		return nil, invalidOTPErr("验证码不正确")
	}
	name, hasName, nerr := normalizeOptionalName(in.Name)
	if nerr != nil {
		return nil, nerr
	}

	// 1) Load the stored code. Expired-but-not-yet-evicted records are kept
	//    for a grace period so we can answer otp_expired precisely.
	rawRecord, found, err := s.cache.Get(ctx, otpCodeKey(email))
	if err != nil {
		s.otpMetric("verify", "error")
		return nil, internalErr(err)
	}
	var rec otpRecord
	if found {
		if jerr := json.Unmarshal(rawRecord, &rec); jerr != nil || rec.CodeHash == "" {
			found = false
		}
	}
	now := s.now().UTC()
	if !found {
		s.otpMetric("verify", "invalid")
		return nil, invalidOTPErr("验证码不正确或已失效，请重新获取")
	}
	if !now.Before(rec.ExpiresAt) {
		s.otpMetric("verify", "expired")
		return nil, otpExpiredErr()
	}

	// 2) Count this attempt atomically. Attempts 1..max are processed; a wrong
	//    answer on the last allowed attempt locks the code immediately and any
	//    further attempt is rejected with otp_too_many_attempts. A correct code
	//    on the last allowed attempt still succeeds.
	attemptsKey := otpAttemptsKey(email)
	attempt, err := s.cache.Incr(ctx, attemptsKey, s.otpTTL+otpRecordGrace)
	if err != nil {
		s.otpMetric("verify", "error")
		return nil, internalErr(err)
	}
	if attempt > int64(s.otpMaxAttempts) {
		s.otpMetric("verify", "too_many_attempts")
		return nil, otpTooManyErr()
	}
	// Compare the keyed digest of the submitted code with the stored digest in
	// constant time; the plaintext code is never stored or compared directly.
	if subtle.ConstantTimeCompare([]byte(s.otpCodeDigest(email, code)), []byte(rec.CodeHash)) != 1 {
		if attempt >= int64(s.otpMaxAttempts) {
			s.otpMetric("verify", "too_many_attempts")
			return nil, otpTooManyErr()
		}
		s.otpMetric("verify", "invalid")
		return nil, invalidOTPErr("验证码不正确")
	}

	// 3) Single use, concurrency-safe: claim the code with an atomic SetNX
	//    before doing anything with it. Only one in-flight verification can win;
	//    a concurrent duplicate gets invalid_otp. The used marker outlives this
	//    request (and is cleared by the next RequestOTP) so a straggler that
	//    already read the record cannot claim it after the winner cleans up.
	used, err := s.cache.SetNX(ctx, otpUsedKey(email), []byte("1"), s.otpTTL+otpRecordGrace)
	if err != nil {
		s.otpMetric("verify", "error")
		return nil, internalErr(err)
	}
	if !used {
		s.otpMetric("verify", "invalid")
		return nil, invalidOTPErr("验证码已被使用，请重新获取")
	}
	// The code and its attempt counter are consumed. Cleanup uses a detached
	// context so a disconnect cannot leave the code reusable.
	s.cleanup(ctx, otpCodeKey(email), attemptsKey)

	// 4) Resolve the account (first login creates user + personal space).
	user, err := s.findOrCreateUser(ctx, email, name, hasName)
	if err != nil {
		return nil, err
	}
	spaces, err := s.loadSpaces(ctx, user.ID)
	if err != nil {
		return nil, internalErr(err)
	}
	active, ok := pickSpace(spaces, "")
	if !ok {
		return nil, internalErr(errors.New("auth: user has no accessible space"))
	}

	// 5) New session + tokens. Login always activates the personal space.
	rawRefresh, hash, err := newRefreshToken()
	if err != nil {
		return nil, internalErr(err)
	}
	session := &domain.Session{
		ID:            uuid.NewString(),
		UserID:        user.ID,
		ActiveSpaceID: active.ID,
		TokenHash:     hash,
		UserAgent:     truncateRunes(in.UserAgent, maxUserAgentLen),
		IP:            truncateRunes(sanitizeIP(in.IP), maxIPLen),
		ExpiresAt:     now.Add(s.refreshTTL),
		CreatedAt:     now,
	}
	if err := s.store.CreateSession(ctx, session); err != nil {
		return nil, internalErr(err)
	}
	access, accessExp, err := s.issueAccessToken(user.ID, active.ID, active.Role, user.Email, session.ID)
	if err != nil {
		return nil, internalErr(err)
	}

	// 6) Audit the login. Best effort: a failed audit write must not block
	//    sign-in, and the OTP is never included.
	s.recordAudit(ctx, &domain.AuditLog{
		SpaceID:      active.ID,
		UserID:       user.ID,
		UserEmail:    user.Email,
		Action:       "auth.login",
		ResourceType: "session",
		ResourceID:   session.ID,
		Metadata:     map[string]any{"method": "otp"},
		IP:           truncateRunes(sanitizeIP(in.IP), maxIPLen),
		CreatedAt:    now,
	})

	s.otpMetric("verify", "verified")
	return &AuthResult{
		Payload:          &AuthPayload{User: *user, Spaces: spaces, ActiveSpaceID: active.ID},
		AccessToken:      access,
		RefreshToken:     rawRefresh,
		AccessExpiresAt:  accessExp,
		RefreshExpiresAt: session.ExpiresAt,
	}, nil
}

// findOrCreateUser returns the account for email, creating it (with personal
// space and owner membership) on first login. A concurrent first login that
// loses the unique-email race resolves to the winner's account.
func (s *Service) findOrCreateUser(ctx context.Context, email, providedName string, hasName bool) (*domain.User, error) {
	if user, err := s.store.GetUserByEmail(ctx, email); err == nil && user != nil {
		return user, nil
	} else if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return nil, internalErr(err)
	}
	now := s.now().UTC()
	displayName := ""
	if hasName {
		displayName = providedName
	} else {
		displayName = truncateRunes(emailLocalPart(email), maxNameRunes)
	}
	if displayName == "" {
		displayName = defaultSpaceName
	}
	user := &domain.User{
		ID:        uuid.NewString(),
		Email:     email,
		Name:      displayName,
		CreatedAt: now,
	}
	space := &domain.Space{
		ID:        uuid.NewString(),
		Name:      personalSpaceName(displayName),
		Kind:      domain.SpaceKindPersonal,
		Plan:      domain.PlanFree,
		CreatedBy: user.ID,
		CreatedAt: now,
	}
	membership := &domain.Membership{
		SpaceID:   space.ID,
		UserID:    user.ID,
		Role:      domain.RoleOwner,
		CreatedAt: now,
	}
	if err := s.store.CreateUserWithSpace(ctx, user, space, membership); err != nil {
		if errors.Is(err, domain.ErrConflict) {
			existing, gerr := s.store.GetUserByEmail(ctx, email)
			if gerr == nil && existing != nil {
				return existing, nil
			}
			return nil, internalErr(fmt.Errorf("auth: resolve duplicate user: %w", gerr))
		}
		return nil, internalErr(err)
	}
	return user, nil
}

// ---------------------------------------------------------------------------
// Refresh / switch / me / logout
// ---------------------------------------------------------------------------

// Refresh rotates the opaque refresh token. The old session is revoked and a
// new one inserted atomically by the store (reuse of a rotated, revoked or
// expired token is rejected with 401). The active space stays the session's
// active space while the user is still a member; otherwise it falls back to
// the personal space.
func (s *Service) Refresh(ctx context.Context, refreshToken, userAgent, ip string) (*AuthResult, error) {
	raw := strings.TrimSpace(refreshToken)
	if raw == "" {
		s.refreshMetric("invalid")
		return nil, unauthorizedErr("登录状态已失效，请重新登录")
	}
	session, err := s.store.GetSessionByTokenHash(ctx, hashRefreshToken(raw))
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			s.refreshMetric("invalid")
			return nil, unauthorizedErr("登录状态已失效，请重新登录")
		}
		return nil, internalErr(err)
	}
	if session == nil {
		s.refreshMetric("invalid")
		return nil, unauthorizedErr("登录状态已失效，请重新登录")
	}
	now := s.now().UTC()
	if session.RevokedAt != nil {
		s.refreshMetric("reused_or_revoked")
		return nil, unauthorizedErr("登录状态已失效，请重新登录")
	}
	if !now.Before(session.ExpiresAt) {
		s.refreshMetric("expired")
		if rerr := s.store.RevokeSession(ctx, session.ID); rerr != nil && !errors.Is(rerr, domain.ErrNotFound) {
			s.logger.Warn("auth: revoke expired session failed", "session_id", session.ID, "error", rerr)
		}
		return nil, unauthorizedErr("登录已过期，请重新登录")
	}

	user, err := s.store.GetUserByID(ctx, session.UserID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			s.refreshMetric("invalid")
			return nil, unauthorizedErr("登录状态已失效，请重新登录")
		}
		return nil, internalErr(err)
	}
	spaces, err := s.loadSpaces(ctx, user.ID)
	if err != nil {
		return nil, internalErr(err)
	}
	active, ok := pickSpace(spaces, session.ActiveSpaceID)
	if !ok {
		return nil, internalErr(errors.New("auth: user has no accessible space"))
	}

	rawNext, hashNext, err := newRefreshToken()
	if err != nil {
		return nil, internalErr(err)
	}
	next := &domain.Session{
		ID:            uuid.NewString(),
		UserID:        user.ID,
		ActiveSpaceID: active.ID,
		TokenHash:     hashNext,
		UserAgent:     truncateRunes(userAgent, maxUserAgentLen),
		IP:            truncateRunes(sanitizeIP(ip), maxIPLen),
		ExpiresAt:     now.Add(s.refreshTTL),
		CreatedAt:     now,
	}
	if err := s.store.RotateSession(ctx, session.ID, next); err != nil {
		if errors.Is(err, domain.ErrNotFound) || errors.Is(err, domain.ErrConflict) {
			// Lost a rotation race or the session was revoked concurrently:
			// the presented token is no longer valid.
			s.refreshMetric("reused_or_revoked")
			return nil, unauthorizedErr("登录状态已失效，请重新登录")
		}
		return nil, internalErr(err)
	}
	access, accessExp, err := s.issueAccessToken(user.ID, active.ID, active.Role, user.Email, next.ID)
	if err != nil {
		return nil, internalErr(err)
	}
	s.refreshMetric("rotated")
	return &AuthResult{
		Payload:          &AuthPayload{User: *user, Spaces: spaces, ActiveSpaceID: active.ID},
		AccessToken:      access,
		RefreshToken:     rawNext,
		AccessExpiresAt:  accessExp,
		RefreshExpiresAt: next.ExpiresAt,
	}, nil
}

// SwitchSpace changes the active space of the session identified by sessionID
// (from the access token's jti, or the current refresh session when the
// handler can resolve it). The caller must currently be a member. The refresh
// token is unaffected; a new access token carries the new active space.
func (s *Service) SwitchSpace(ctx context.Context, sessionID, userID, spaceID string) (*AuthResult, error) {
	spaceID = strings.TrimSpace(spaceID)
	if spaceID == "" {
		return nil, validationErr("请选择要切换的空间", map[string]any{"field": "space_id"})
	}
	if len(spaceID) > maxSpaceIDLen {
		return nil, validationErr("空间标识无效", map[string]any{"field": "space_id"})
	}
	membership, err := s.store.GetMembership(ctx, spaceID, userID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return nil, notFoundErr("空间不存在或你不是该空间成员")
		}
		return nil, internalErr(err)
	}
	if membership == nil {
		return nil, notFoundErr("空间不存在或你不是该空间成员")
	}
	if sessionID == "" {
		return nil, unauthorizedErr("登录状态已失效，请重新登录")
	}
	if err := s.store.UpdateSessionActiveSpace(ctx, sessionID, spaceID); err != nil {
		if errors.Is(err, domain.ErrNotFound) || errors.Is(err, domain.ErrConflict) {
			return nil, unauthorizedErr("登录状态已失效，请重新登录")
		}
		return nil, internalErr(err)
	}
	user, err := s.store.GetUserByID(ctx, userID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return nil, unauthorizedErr("账号不存在，请重新登录")
		}
		return nil, internalErr(err)
	}
	spaces, err := s.loadSpaces(ctx, user.ID)
	if err != nil {
		return nil, internalErr(err)
	}
	role := membership.Role
	if role == "" {
		if sp, ok := pickSpace(spaces, spaceID); ok {
			role = sp.Role
		}
	}
	access, accessExp, err := s.issueAccessToken(user.ID, spaceID, role, user.Email, sessionID)
	if err != nil {
		return nil, internalErr(err)
	}
	return &AuthResult{
		Payload:         &AuthPayload{User: *user, Spaces: spaces, ActiveSpaceID: spaceID},
		AccessToken:     access,
		AccessExpiresAt: accessExp,
	}, nil
}

// Me returns the AuthPayload for the current access token's user and space.
func (s *Service) Me(ctx context.Context, userID, spaceID string) (*AuthPayload, error) {
	user, err := s.store.GetUserByID(ctx, userID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return nil, unauthorizedErr("账号不存在，请重新登录")
		}
		return nil, internalErr(err)
	}
	spaces, err := s.loadSpaces(ctx, user.ID)
	if err != nil {
		return nil, internalErr(err)
	}
	active, ok := pickSpace(spaces, spaceID)
	if !ok {
		return nil, internalErr(errors.New("auth: user has no accessible space"))
	}
	return &AuthPayload{User: *user, Spaces: spaces, ActiveSpaceID: active.ID}, nil
}

// UpdateName validates and updates the display name (1–80 characters).
func (s *Service) UpdateName(ctx context.Context, userID, rawName string) (*domain.User, error) {
	name, err := validateName(rawName)
	if err != nil {
		return nil, err
	}
	user, uerr := s.store.UpdateUserName(ctx, userID, name)
	if uerr != nil {
		if errors.Is(uerr, domain.ErrNotFound) {
			return nil, unauthorizedErr("账号不存在，请重新登录")
		}
		return nil, internalErr(uerr)
	}
	if user == nil {
		user, uerr = s.store.GetUserByID(ctx, userID)
		if uerr != nil {
			return nil, internalErr(uerr)
		}
	}
	return user, nil
}

// Authenticate validates an access token against both its session and the
// current membership. jti is the session id: the session must still exist, be
// unrevoked and unexpired, belong to the token's user and be pinned to the
// token's active space. That makes logout, refresh rotation and switch-space
// invalidate outstanding access tokens immediately, instead of letting them
// live until their 15-minute expiry. It returns the CURRENT role, never the
// role baked into the token, so demotions/removals take effect immediately. A
// missing/revoked/expired session or removed membership is a 401.
func (s *Service) Authenticate(ctx context.Context, accessToken string) (*Identity, error) {
	raw := strings.TrimSpace(accessToken)
	if raw == "" {
		return nil, unauthorizedErr("请先登录")
	}
	claims, err := s.parseAccessToken(raw)
	if err != nil {
		return nil, unauthorizedErr("登录状态已失效，请重新登录")
	}
	// The access token is only as valid as the session it was minted for.
	session, err := s.store.GetSessionByID(ctx, claims.ID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return nil, unauthorizedErr("登录状态已失效，请重新登录")
		}
		return nil, internalErr(err)
	}
	if session == nil || session.RevokedAt != nil {
		return nil, unauthorizedErr("登录状态已失效，请重新登录")
	}
	if now := s.now().UTC(); !now.Before(session.ExpiresAt) {
		return nil, unauthorizedErr("登录已过期，请重新登录")
	}
	if session.UserID != claims.Subject {
		return nil, unauthorizedErr("登录状态已失效，请重新登录")
	}
	// The session's active space and the token's sid must agree; after a
	// switch-space call the previous access token stops working immediately.
	if session.ActiveSpaceID != "" && session.ActiveSpaceID != claims.SpaceID {
		return nil, unauthorizedErr("登录状态已失效，请重新登录")
	}
	membership, err := s.store.GetMembership(ctx, claims.SpaceID, claims.Subject)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return nil, unauthorizedErr("你已不在该空间中，请重新登录")
		}
		return nil, internalErr(err)
	}
	if membership == nil {
		return nil, unauthorizedErr("你已不在该空间中，请重新登录")
	}
	role := membership.Role
	if role == "" {
		// Defensive fallback; stores always persist a role. The token claim is
		// only consulted if the membership row somehow lacks one.
		role = claims.Role
	}
	email := claims.Email
	return &Identity{
		UserID:    claims.Subject,
		Email:     email,
		SpaceID:   claims.SpaceID,
		Role:      role,
		SessionID: claims.ID,
	}, nil
}

// Logout revokes the session behind the refresh cookie and, when it differs,
// the session behind a still-present access cookie. It is idempotent: unknown,
// already-revoked or expired tokens are not errors. The caller clears both
// cookies regardless.
func (s *Service) Logout(ctx context.Context, refreshToken, accessSessionID string) error {
	var firstErr error
	revoke := func(sessionID string) {
		if sessionID == "" {
			return
		}
		if err := s.store.RevokeSession(ctx, sessionID); err != nil {
			if errors.Is(err, domain.ErrNotFound) || errors.Is(err, domain.ErrConflict) {
				return
			}
			if firstErr == nil {
				firstErr = err
			}
		}
	}
	refreshSessionID := ""
	if raw := strings.TrimSpace(refreshToken); raw != "" {
		session, err := s.store.GetSessionByTokenHash(ctx, hashRefreshToken(raw))
		switch {
		case err != nil && !errors.Is(err, domain.ErrNotFound):
			if firstErr == nil {
				firstErr = err
			}
		case err == nil && session != nil:
			refreshSessionID = session.ID
			if session.RevokedAt == nil {
				revoke(session.ID)
			}
		}
	}
	if accessSessionID != "" && accessSessionID != refreshSessionID {
		revoke(accessSessionID)
	}
	return firstErr
}

// ActiveSession resolves a refresh token to the id and user id of a currently
// valid session. It is used by switch-space to target the session the browser
// actually holds when an older access token is still in flight. Invalid,
// revoked or expired tokens yield empty strings; errors are not surfaced.
func (s *Service) ActiveSession(ctx context.Context, refreshToken string) (sessionID, userID string) {
	raw := strings.TrimSpace(refreshToken)
	if raw == "" {
		return "", ""
	}
	session, err := s.store.GetSessionByTokenHash(ctx, hashRefreshToken(raw))
	if err != nil || session == nil {
		return "", ""
	}
	if session.RevokedAt != nil || !s.now().UTC().Before(session.ExpiresAt) {
		return "", ""
	}
	return session.ID, session.UserID
}

// ---------------------------------------------------------------------------
// Shared helpers
// ---------------------------------------------------------------------------

// loadSpaces returns the user's spaces with the caller's role filled in and
// non-member entries removed. Nil becomes an empty slice so JSON renders [].
func (s *Service) loadSpaces(ctx context.Context, userID string) ([]domain.Space, error) {
	spaces, err := s.store.ListSpacesByUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]domain.Space, 0, len(spaces))
	for _, sp := range spaces {
		if sp.Role == "" {
			m, merr := s.store.GetMembership(ctx, sp.ID, userID)
			if merr != nil {
				if errors.Is(merr, domain.ErrNotFound) {
					continue
				}
				return nil, merr
			}
			if m == nil || m.Role == "" {
				continue
			}
			sp.Role = m.Role
		}
		out = append(out, sp)
	}
	return out, nil
}

// pickSpace chooses the active space: the preferred id when it is still in the
// list (membership valid), else the personal space, else the first space.
func pickSpace(spaces []domain.Space, preferred string) (domain.Space, bool) {
	if preferred != "" {
		for _, sp := range spaces {
			if sp.ID == preferred {
				return sp, true
			}
		}
	}
	for _, sp := range spaces {
		if sp.Kind == domain.SpaceKindPersonal {
			return sp, true
		}
	}
	if len(spaces) > 0 {
		return spaces[0], true
	}
	return domain.Space{}, false
}

func (s *Service) recordAudit(ctx context.Context, entry *domain.AuditLog) {
	if entry == nil {
		return
	}
	if s.store == nil {
		return
	}
	if entry.ID == "" {
		entry.ID = uuid.NewString()
	}
	if entry.CreatedAt.IsZero() {
		entry.CreatedAt = s.now().UTC()
	}
	if err := s.store.CreateAuditLog(ctx, entry); err != nil {
		s.logger.Warn("auth: audit log write failed", "action", entry.Action, "space_id", entry.SpaceID, "error", err)
	}
}

func (s *Service) otpMetric(action, result string) {
	observability.AuthOTPEvents.WithLabelValues(action, result).Inc()
}

func (s *Service) refreshMetric(result string) {
	observability.AuthRefreshEvents.WithLabelValues(result).Inc()
}

// personalSpaceName builds "<name>的个人空间", truncating only the name part
// so the suffix survives and the whole name stays within the 80-rune limit.
func personalSpaceName(displayName string) string {
	base := truncateRunes(strings.TrimSpace(displayName), maxSpaceNameLen-len([]rune(personalSuffix)))
	if base == "" {
		base = defaultSpaceName
	}
	return base + personalSuffix
}

func emailLocalPart(email string) string {
	if at := strings.LastIndex(email, "@"); at > 0 {
		return email[:at]
	}
	return email
}

// otpCodeDigest returns hex(HMAC-SHA256(otpKey, email + ":" + code)). Binding
// the email into the MAC means a digest cannot be replayed for another email.
func (s *Service) otpCodeDigest(email, code string) string {
	mac := hmac.New(sha256.New, s.otpKey)
	mac.Write([]byte(email))
	mac.Write([]byte(":"))
	mac.Write([]byte(code))
	return hex.EncodeToString(mac.Sum(nil))
}

func generateOTP() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return "", fmt.Errorf("auth: generate otp: %w", err)
	}
	return fmt.Sprintf("%06d", n.Int64()), nil
}

func isSixDigits(s string) bool {
	if len(s) != otpCodeLength {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func truncateRunes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max])
}

// sanitizeIP keeps an IP usable as a rate-limit key: trimmed, printable and
// bounded in length. It never needs to be a canonical IP (gin's ClientIP has
// already parsed the trusted-proxy chain); this only prevents odd cache keys.
func sanitizeIP(raw string) string {
	ip := strings.TrimSpace(raw)
	if ip == "" {
		return ""
	}
	var b strings.Builder
	for _, r := range ip {
		if r < 0x20 || r == 0x7f || r == ' ' || r == '\t' || r == '\n' || r == '\r' {
			continue
		}
		b.WriteRune(r)
		if b.Len() >= maxIPLen {
			break
		}
	}
	return strings.TrimSpace(b.String())
}

func normalizeOptionalName(raw string) (name string, provided bool, err error) {
	name = strings.TrimSpace(raw)
	if name == "" {
		return "", false, nil
	}
	validated, verr := validateName(name)
	if verr != nil {
		return "", false, verr
	}
	return validated, true, nil
}

// validateName enforces the 1–80 character display-name rule and rejects
// control characters.
func validateName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" {
		return "", validationErr("请输入姓名", map[string]any{"field": "name"})
	}
	runes := []rune(name)
	if len(runes) > maxNameRunes {
		return "", validationErr("姓名不能超过 80 个字符", map[string]any{"field": "name"})
	}
	for _, r := range runes {
		if r < 0x20 || r == 0x7f {
			return "", validationErr("姓名包含无效字符", map[string]any{"field": "name"})
		}
	}
	return name, nil
}

// emailPattern is intentionally pragmatic rather than full RFC 5322: a
// dot-atom local part and at least one domain label, ASCII only.
var emailPattern = regexp.MustCompile("^[a-z0-9.!#$%&'*+/=?^_`{|}~-]+@[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)+$")

// NormalizeEmail exposes the sign-in email normalization and validation to
// other transport handlers (for example, adding an existing user to a space).
func NormalizeEmail(raw string) (string, error) { return normalizeEmail(raw) }

// normalizeEmail trims and lower-cases the address, then validates it. Emails
// are treated case-insensitively so the same person cannot create two accounts
// by changing capitalisation.
func normalizeEmail(raw string) (string, error) {
	email := strings.ToLower(strings.TrimSpace(raw))
	if email == "" || len(email) > 254 {
		return "", errors.New("invalid email")
	}
	if strings.ContainsAny(email, " \t\r\n") {
		return "", errors.New("invalid email")
	}
	at := strings.LastIndex(email, "@")
	if at <= 0 || at >= len(email)-1 {
		return "", errors.New("invalid email")
	}
	local, domainPart := email[:at], email[at+1:]
	if len(local) > 64 || len(domainPart) > 253 {
		return "", errors.New("invalid email")
	}
	if strings.HasPrefix(local, ".") || strings.HasSuffix(local, ".") || strings.Contains(local, "..") {
		return "", errors.New("invalid email")
	}
	if !emailPattern.MatchString(email) {
		return "", errors.New("invalid email")
	}
	return email, nil
}
