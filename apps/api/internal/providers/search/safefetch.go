// Package search implements the search provider port: search APIs (mock,
// SearxNG, Serper) plus the SSRF-safe URL fetcher shared by every adapter's
// Fetch method and by knowledge-base URL ingestion.
package search

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"deepwrite/api/internal/extract"
	"deepwrite/api/internal/providers"
)

const (
	// DefaultFetchTimeout bounds one page fetch (including redirects + body).
	DefaultFetchTimeout = 15 * time.Second
	// DefaultMaxRedirects is the redirect budget (API.md: max 3 redirects).
	DefaultMaxRedirects = 3
	// DefaultMaxFetchBytes caps the response body (API.md: 3 MB).
	DefaultMaxFetchBytes int64 = 3 << 20
)

var (
	// ErrBlockedURL marks a URL/redirect/host that the SSRF guard refuses.
	ErrBlockedURL = errors.New("search: url is not allowed")
	// ErrTooManyRedirects marks a redirect chain longer than the budget.
	ErrTooManyRedirects = errors.New("search: too many redirects")
	// ErrUnsupportedContent marks a response whose content type cannot be
	// turned into readable text.
	ErrUnsupportedContent = errors.New("search: unsupported content type")
	// ErrBodyTooLarge marks a response larger than the body cap.
	ErrBodyTooLarge = errors.New("search: response body too large")
	// ErrFetchFailed is a generic network/upstream failure.
	ErrFetchFailed = errors.New("search: fetch failed")
)

// StatusError reports a non-2xx HTTP status from a fetched page.
type StatusError struct {
	StatusCode int
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("upstream returned HTTP %d", e.StatusCode)
}

// FetcherOptions configures a Fetcher. Zero values pick the API defaults.
type FetcherOptions struct {
	Timeout      time.Duration
	MaxRedirects int
	MaxBytes     int64
	// LookupIP is injectable for tests. The default uses the system resolver.
	// It must never be replaced with an unchecked resolver on user input.
	LookupIP func(ctx context.Context, host string) ([]netip.Addr, error)
}

// Fetcher retrieves user-supplied http(s) URLs safely: http/https only,
// public IPs only, dial-time IP pinning (no DNS rebinding), redirect
// validation, bounded body and timeout, and readable text extraction.
type Fetcher struct {
	timeout      time.Duration
	maxRedirects int
	maxBytes     int64
	lookupIP     func(ctx context.Context, host string) ([]netip.Addr, error)
	client       *http.Client
}

// NewFetcher builds a safe fetcher.
func NewFetcher(opts FetcherOptions) *Fetcher {
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = DefaultFetchTimeout
	}
	maxRedirects := opts.MaxRedirects
	if maxRedirects <= 0 {
		maxRedirects = DefaultMaxRedirects
	}
	maxBytes := opts.MaxBytes
	if maxBytes <= 0 {
		maxBytes = DefaultMaxFetchBytes
	}
	lookup := opts.LookupIP
	if lookup == nil {
		lookup = func(ctx context.Context, host string) ([]netip.Addr, error) {
			return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		}
	}
	f := &Fetcher{timeout: timeout, maxRedirects: maxRedirects, maxBytes: maxBytes, lookupIP: lookup}
	tr := &http.Transport{
		// Never honor HTTP(S)_PROXY: a proxy would bypass dial-time IP checks.
		Proxy:                 nil,
		DialContext:           f.dialContext,
		ForceAttemptHTTP2:     false,
		MaxIdleConns:          4,
		MaxIdleConnsPerHost:   2,
		IdleConnTimeout:       30 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: time.Second,
	}
	f.client = &http.Client{
		Transport: tr,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) > f.maxRedirects {
				return ErrTooManyRedirects
			}
			if err := f.validateURL(req.Context(), req.URL); err != nil {
				return err
			}
			return nil
		},
	}
	return f
}

// validateURL enforces the scheme, host shape and public-address rules. It
// resolves hostnames to check that at least one public address exists; the
// dialer resolves and checks again so a rebinding DNS answer cannot slip in.
func (f *Fetcher) validateURL(ctx context.Context, u *url.URL) error {
	if u == nil {
		return fmt.Errorf("%w: empty url", ErrBlockedURL)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return fmt.Errorf("%w: only http and https are allowed", ErrBlockedURL)
	}
	if u.User != nil {
		return fmt.Errorf("%w: credentials in url are not allowed", ErrBlockedURL)
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if host == "" {
		return fmt.Errorf("%w: missing host", ErrBlockedURL)
	}
	if isBlockedHostname(host) {
		return fmt.Errorf("%w: host %q is not allowed", ErrBlockedURL, host)
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		if !IsPublicIP(ip) {
			return fmt.Errorf("%w: address %s is not public", ErrBlockedURL, ip)
		}
		return nil
	}
	addrs, err := f.lookupIP(ctx, host)
	if err != nil {
		return fmt.Errorf("%w: cannot resolve host %q", ErrFetchFailed, host)
	}
	for _, a := range addrs {
		if IsPublicIP(a) {
			return nil
		}
	}
	return fmt.Errorf("%w: host %q resolves only to non-public addresses", ErrBlockedURL, host)
}

// dialContext resolves the host, keeps only public addresses and dials the
// vetted IP directly. TLS SNI is still derived from the URL hostname by
// net/http, so certificate validation remains correct.
func (f *Fetcher) dialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid address", ErrBlockedURL)
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if isBlockedHostname(host) {
		return nil, fmt.Errorf("%w: host %q is not allowed", ErrBlockedURL, host)
	}
	var addrs []netip.Addr
	if ip, perr := netip.ParseAddr(host); perr == nil {
		addrs = []netip.Addr{ip}
	} else {
		addrs, err = f.lookupIP(ctx, host)
		if err != nil {
			return nil, fmt.Errorf("%w: cannot resolve host %q", ErrFetchFailed, host)
		}
	}
	vetted := make([]netip.Addr, 0, len(addrs))
	for _, a := range addrs {
		if IsPublicIP(a) {
			vetted = append(vetted, a.Unmap())
		}
	}
	if len(vetted) == 0 {
		return nil, fmt.Errorf("%w: host %q resolves only to non-public addresses", ErrBlockedURL, host)
	}
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	var lastErr error
	for _, ip := range vetted {
		conn, derr := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		if derr == nil {
			return conn, nil
		}
		lastErr = derr
		if ctx.Err() != nil {
			break
		}
	}
	if lastErr == nil {
		lastErr = ErrFetchFailed
	}
	return nil, fmt.Errorf("%w: %v", ErrFetchFailed, lastErr)
}

// Fetch retrieves a URL and extracts readable text (HTML or PDF, or plain
// text). Relative/absent titles fall back to the hostname.
func (f *Fetcher) Fetch(ctx context.Context, rawURL string) (*providers.FetchedPage, error) {
	rawURL = strings.TrimSpace(rawURL)
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid url", ErrBlockedURL)
	}
	if err := f.validateURL(ctx, u); err != nil {
		return nil, err
	}
	fetchCtx := ctx
	var cancel context.CancelFunc = func() {}
	if _, ok := ctx.Deadline(); !ok {
		fetchCtx, cancel = context.WithTimeout(ctx, f.timeout)
	}
	defer cancel()

	req, err := http.NewRequestWithContext(fetchCtx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid url", ErrBlockedURL)
	}
	req.Header.Set("User-Agent", "DeepWriteBot/0.1 (safe-fetch; +https://deepwrite.local)")
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/pdf,text/plain;q=0.9,*/*;q=0.1")
	resp, err := f.client.Do(req)
	if err != nil {
		switch {
		case errors.Is(err, ErrBlockedURL), errors.Is(err, ErrTooManyRedirects):
			return nil, err
		case errors.Is(err, context.DeadlineExceeded):
			return nil, fmt.Errorf("%w: request timed out", ErrFetchFailed)
		case errors.Is(err, context.Canceled):
			return nil, err
		default:
			return nil, fmt.Errorf("%w: %v", ErrFetchFailed, unwrapURLError(err))
		}
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &StatusError{StatusCode: resp.StatusCode}
	}
	if resp.ContentLength > f.maxBytes {
		return nil, ErrBodyTooLarge
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, f.maxBytes+1))
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, fmt.Errorf("%w: request timed out", ErrFetchFailed)
		}
		return nil, fmt.Errorf("%w: %v", ErrFetchFailed, err)
	}
	if int64(len(data)) > f.maxBytes {
		return nil, ErrBodyTooLarge
	}
	return extractPage(resp, data)
}

func unwrapURLError(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}

// extractPage turns a fetched response into a FetchedPage. Allowed types:
// HTML/XHTML, PDF, plain text/markdown/CSV. Unknown types are sniffed; binary
// content is rejected with ErrUnsupportedContent.
func extractPage(resp *http.Response, data []byte) (*providers.FetchedPage, error) {
	ctype := resp.Header.Get("Content-Type")
	mediaType := ""
	if ctype != "" {
		if mt, _, err := mime.ParseMediaType(ctype); err == nil {
			mediaType = strings.ToLower(mt)
		}
	}
	finalURL := resp.Request.URL.String()
	page := &providers.FetchedPage{URL: finalURL, ContentType: mediaType}

	switch mediaType {
	case "text/html", "application/xhtml+xml":
		res, err := extract.HTML(data, ctype)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrUnsupportedContent, err)
		}
		page.Title = res.Title
		page.Text = res.Text
		if res.Description != "" {
			page.Metadata = map[string]string{"description": res.Description}
		}
	case "application/pdf":
		text, err := extract.PDF(data)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrUnsupportedContent, err)
		}
		page.Text = text
	case "text/plain", "text/markdown", "text/x-markdown", "text/csv":
		text, err := extract.PlainText(data)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrUnsupportedContent, err)
		}
		page.Text = extract.Normalize(text)
	case "", "application/octet-stream", "binary/octet-stream":
		// Sniff: PDF magic, HTML, or text.
		lower := strings.ToLower(string(data[:minInt(len(data), 1024)]))
		switch {
		case strings.HasPrefix(string(data), "%PDF-"):
			page.ContentType = "application/pdf"
			text, err := extract.PDF(data)
			if err != nil {
				return nil, fmt.Errorf("%w: %v", ErrUnsupportedContent, err)
			}
			page.Text = text
		case strings.Contains(lower, "<html") || strings.Contains(lower, "<!doctype html") || strings.Contains(lower, "<body"):
			page.ContentType = "text/html"
			res, err := extract.HTML(data, "text/html")
			if err != nil {
				return nil, fmt.Errorf("%w: %v", ErrUnsupportedContent, err)
			}
			page.Title = res.Title
			page.Text = res.Text
			if res.Description != "" {
				page.Metadata = map[string]string{"description": res.Description}
			}
		default:
			text, err := extract.PlainText(data)
			if err != nil || strings.TrimSpace(text) == "" {
				return nil, fmt.Errorf("%w: %s", ErrUnsupportedContent, mediaType)
			}
			page.ContentType = "text/plain"
			page.Text = extract.Normalize(text)
		}
	default:
		// Unknown declared type: accept only if it is clearly textual/PDF, so a
		// misconfigured server serving HTML as text/* still works.
		if strings.HasPrefix(mediaType, "text/") {
			text, err := extract.PlainText(data)
			if err != nil {
				return nil, fmt.Errorf("%w: %s", ErrUnsupportedContent, mediaType)
			}
			page.ContentType = mediaType
			page.Text = extract.Normalize(text)
			break
		}
		return nil, fmt.Errorf("%w: %s", ErrUnsupportedContent, mediaType)
	}

	if page.Title == "" {
		// Graceful fallback: hostname (or "网页") when the page has no title.
		if u, err := url.Parse(finalURL); err == nil && u.Hostname() != "" {
			page.Title = u.Hostname()
		}
	}
	return page, nil
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// isBlockedHostname rejects obvious local names before any DNS lookup.
func isBlockedHostname(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if host == "" {
		return true
	}
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	for _, suffix := range []string{".local", ".internal", ".localdomain", ".home.arpa", ".lan"} {
		if strings.HasSuffix(host, suffix) {
			return true
		}
	}
	return false
}

// --- IP classification -------------------------------------------------------

var blockedV4Prefixes = mustPrefixes(
	"0.0.0.0/8",          // "this network"
	"10.0.0.0/8",         // RFC1918
	"100.64.0.0/10",      // CGNAT (includes Alibaba metadata 100.100.100.200)
	"127.0.0.0/8",        // loopback
	"169.254.0.0/16",     // link-local (AWS/GCP/Azure metadata)
	"172.16.0.0/12",      // RFC1918
	"192.0.0.0/24",       // IETF protocol assignments
	"192.0.2.0/24",       // TEST-NET-1
	"192.31.196.0/24",    // AS112
	"192.52.193.0/24",    // AMT
	"192.88.99.0/24",     // 6to4 relay anycast
	"192.168.0.0/16",     // RFC1918
	"192.175.48.0/24",    // AS112 direct delegation
	"198.18.0.0/15",      // benchmarking
	"198.51.100.0/24",    // TEST-NET-2
	"203.0.113.0/24",     // TEST-NET-3
	"224.0.0.0/4",        // multicast
	"240.0.0.0/4",        // reserved + broadcast
	"255.255.255.255/32", // limited broadcast
)

var blockedV6Prefixes = mustPrefixes(
	"::/128",         // unspecified
	"::1/128",        // loopback
	"64:ff9b::/96",   // NAT64 (checked for embedded v4 separately)
	"64:ff9b:1::/48", // local-use NAT64
	"100::/64",       // discard-only
	"2001::/32",      // Teredo
	"2001:2::/48",    // benchmarking
	"2001:10::/28",   // ORCHID
	"2001:20::/28",   // ORCHIDv2
	"2001:db8::/32",  // documentation
	"2002::/16",      // 6to4 (checked for embedded v4 separately)
	"fec0::/10",      // deprecated site-local
)

func mustPrefixes(cidrs ...string) []netip.Prefix {
	out := make([]netip.Prefix, 0, len(cidrs))
	for _, c := range cidrs {
		p, err := netip.ParsePrefix(c)
		if err != nil {
			panic("search: bad blocked prefix " + c)
		}
		out = append(out, p)
	}
	return out
}

// IsPublicIP reports whether addr is a globally routable unicast address that
// the safe fetcher is willing to contact. Loopback, private, link-local,
// CGNAT, multicast, documentation, reserved and mapped/transition addresses
// are rejected.
func IsPublicIP(addr netip.Addr) bool {
	if !addr.IsValid() {
		return false
	}
	if addr.Zone() != "" {
		return false
	}
	if addr.Is4In6() {
		addr = addr.Unmap()
	}
	if addr.Is4() {
		for _, p := range blockedV4Prefixes {
			if p.Contains(addr) {
				return false
			}
		}
		// Defensive: built-in checks for unusual representations.
		if addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() ||
			addr.IsMulticast() || addr.IsUnspecified() || addr.IsInterfaceLocalMulticast() {
			return false
		}
		return true
	}
	if addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() ||
		addr.IsMulticast() || addr.IsUnspecified() || addr.IsInterfaceLocalMulticast() {
		return false
	}
	if addr.Is4In6() {
		return false
	}
	// 6to4: 2002::/16 embeds an IPv4 address in bits 16..47.
	if p2002 := mustPrefix("2002::/16"); p2002.Contains(addr) {
		b := addr.As16()
		embedded := netip.AddrFrom4([4]byte{b[2], b[3], b[4], b[5]})
		return IsPublicIP(embedded)
	}
	// NAT64 well-known prefix: 64:ff9b::/96 embeds an IPv4 address in the last 32 bits.
	if pnat := mustPrefix("64:ff9b::/96"); pnat.Contains(addr) {
		b := addr.As16()
		embedded := netip.AddrFrom4([4]byte{b[12], b[13], b[14], b[15]})
		return IsPublicIP(embedded)
	}
	for _, p := range blockedV6Prefixes {
		if p.Contains(addr) {
			return false
		}
	}
	return true
}

func mustPrefix(cidr string) netip.Prefix {
	p, err := netip.ParsePrefix(cidr)
	if err != nil {
		panic("search: bad prefix " + cidr)
	}
	return p
}

// WrapFetchError normalizes a safe-fetch failure into providers.Error for the
// search adapters. The original error is preserved in the chain so callers
// can errors.Is against the sentinel values.
func WrapFetchError(providerName string, err error) error {
	if err == nil {
		return nil
	}
	retryable := errors.Is(err, ErrFetchFailed)
	if errors.Is(err, ErrBlockedURL) {
		retryable = false
	}
	return &providers.Error{Provider: providerName, Message: err.Error(), Retryable: retryable, Err: err}
}
