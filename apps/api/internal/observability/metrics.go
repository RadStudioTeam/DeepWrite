package observability

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

// Metric names are part of the ops contract. All are registered exactly once
// on the default registry at package init (promauto), so constructing many
// servers in tests is safe. Labels are deliberately low-cardinality: no user
// ids, space ids, raw URLs or request ids.
//
//	deepwrite_http_requests_total{method,route,status}
//	deepwrite_http_request_duration_seconds{method,route,status}
//	deepwrite_auth_otp_events_total{action,result}
//	deepwrite_auth_refresh_events_total{result}
var (
	// HTTPRequestsTotal counts completed HTTP requests. route is the gin route
	// template (c.FullPath()) or "unmatched" for 404s, never the raw path.
	HTTPRequestsTotal = promauto.NewCounterVec(prometheus.CounterOpts{
		Namespace: "deepwrite",
		Subsystem: "http",
		Name:      "requests_total",
		Help:      "Total HTTP requests handled, labelled by method, route template and status code.",
	}, []string{"method", "route", "status"})

	// HTTPRequestDuration observes request latency in seconds.
	HTTPRequestDuration = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Namespace: "deepwrite",
		Subsystem: "http",
		Name:      "request_duration_seconds",
		Help:      "HTTP request latency in seconds, labelled by method, route template and status code.",
		Buckets:   []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60},
	}, []string{"method", "route", "status"})

	// AuthOTPEvents counts OTP lifecycle events.
	// action: "request" | "verify".
	// result: "requested", "throttled", "mail_failed", "verified", "invalid",
	// "expired", "too_many_attempts", "error".
	AuthOTPEvents = promauto.NewCounterVec(prometheus.CounterOpts{
		Namespace: "deepwrite",
		Subsystem: "auth",
		Name:      "otp_events_total",
		Help:      "OTP request/verification events by action and result.",
	}, []string{"action", "result"})

	// AuthRefreshEvents counts refresh-token rotation attempts.
	// result: "rotated", "invalid", "reused_or_revoked", "expired", "error".
	AuthRefreshEvents = promauto.NewCounterVec(prometheus.CounterOpts{
		Namespace: "deepwrite",
		Subsystem: "auth",
		Name:      "refresh_events_total",
		Help:      "Refresh token rotation events by result.",
	}, []string{"result"})
)

// Pre-initialise the known label combinations so every series is present at
// zero from process start. This makes /metrics useful before the first OTP or
// refresh happens (and keeps dashboards/alerts from missing series), without
// introducing unbounded label cardinality: these sets are fixed.
func init() {
	for _, action := range []string{"request", "verify"} {
		for _, result := range []string{"requested", "throttled", "mail_failed", "verified", "invalid", "expired", "too_many_attempts", "error"} {
			AuthOTPEvents.WithLabelValues(action, result)
		}
	}
	for _, result := range []string{"rotated", "invalid", "reused_or_revoked", "expired", "error"} {
		AuthRefreshEvents.WithLabelValues(result)
	}
	// Ops endpoints are a fixed, tiny set: pre-initialising them means a fresh
	// process exposes HTTP count/latency series even before the first API call.
	// All other (method, route, status) series appear on first use.
	for _, route := range []string{"/healthz", "/readyz", "/metrics"} {
		HTTPRequestsTotal.WithLabelValues("GET", route, "200")
		HTTPRequestDuration.WithLabelValues("GET", route, "200")
	}
}
