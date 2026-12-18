package observability

import (
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
)

func TestParseLevel(t *testing.T) {
	cases := map[string]slog.Level{
		"debug":   slog.LevelDebug,
		"DEBUG":   slog.LevelDebug,
		" info ":  slog.LevelInfo,
		"warn":    slog.LevelWarn,
		"warning": slog.LevelWarn,
		"error":   slog.LevelError,
		"":        slog.LevelInfo,
		"bogus":   slog.LevelInfo,
	}
	for in, want := range cases {
		if got := ParseLevel(in); got != want {
			t.Fatalf("ParseLevel(%q) = %v, want %v", in, got, want)
		}
	}
}

// captureStdout runs fn while capturing everything written to os.Stdout.
func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe: %v", err)
	}
	os.Stdout = w
	defer func() { os.Stdout = old }()
	fn()
	_ = w.Close()
	os.Stdout = old
	out, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("read captured stdout: %v", err)
	}
	_ = r.Close()
	return string(out)
}

func TestNewLoggerWritesStructuredJSON(t *testing.T) {
	out := captureStdout(t, func() {
		logger := NewLogger("production", "info")
		logger.Info("hello world", "k", "v", "count", 3)
		logger.Debug("debug is filtered at info")
	})
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 1 {
		t.Fatalf("expected exactly one log line, got %d: %q", len(lines), out)
	}
	var line map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &line); err != nil {
		t.Fatalf("log line is not JSON: %v (%s)", err, lines[0])
	}
	if line["msg"] != "hello world" || line["level"] != "INFO" {
		t.Fatalf("log line = %v", line)
	}
	if line["service"] != "deepwrite" || line["env"] != "production" {
		t.Fatalf("service/env attrs = %v / %v", line["service"], line["env"])
	}
	if line["k"] != "v" || line["count"] != float64(3) {
		t.Fatalf("custom attrs = %v", line)
	}
	ts, ok := line["time"].(string)
	if !ok || !strings.HasSuffix(ts, "Z") || !strings.Contains(ts, "T") {
		t.Fatalf("time attr = %v, want UTC RFC3339", line["time"])
	}
	if strings.Contains(out, "debug is filtered") {
		t.Fatalf("debug record was not filtered at info level")
	}

	// warn level filters info; env is omitted when empty.
	out = captureStdout(t, func() {
		logger := NewLogger("", "warn")
		logger.Info("too quiet")
		logger.Warn("noticed")
	})
	if strings.Contains(out, "too quiet") || !strings.Contains(out, `"msg":"noticed"`) {
		t.Fatalf("warn filtering output = %q", out)
	}
	if strings.Contains(out, `"env"`) {
		t.Fatalf("empty env should not add an env attribute: %q", out)
	}
}

func TestDefaultRegistryMetrics(t *testing.T) {
	families, err := prometheus.DefaultGatherer.Gather()
	if err != nil {
		t.Fatalf("gather default registry: %v", err)
	}
	names := map[string]bool{}
	for _, f := range families {
		names[f.GetName()] = true
	}
	for _, want := range []string{
		"deepwrite_http_requests_total",
		"deepwrite_http_request_duration_seconds",
		"deepwrite_auth_otp_events_total",
		"deepwrite_auth_refresh_events_total",
	} {
		if !names[want] {
			t.Fatalf("default registry missing %q", want)
		}
	}

	// OTP/refresh series are pre-initialised at zero so /metrics exposes them
	// before the first event. Read the request/requested sample, increment, and
	// confirm it moves.
	sampleValue := func(family string, labels map[string]string) (float64, bool) {
		fams, _ := prometheus.DefaultGatherer.Gather()
		for _, f := range fams {
			if f.GetName() != family {
				continue
			}
		metrics:
			for _, m := range f.GetMetric() {
				if len(m.GetLabel()) != len(labels) {
					continue
				}
				for _, lp := range m.GetLabel() {
					if want, ok := labels[lp.GetName()]; !ok || want != lp.GetValue() {
						continue metrics
					}
				}
				return m.GetCounter().GetValue(), true
			}
		}
		return 0, false
	}
	otpLabels := map[string]string{"action": "request", "result": "requested"}
	before, ok := sampleValue("deepwrite_auth_otp_events_total", otpLabels)
	if !ok {
		t.Fatalf("no pre-registered OTP request/requested series")
	}
	AuthOTPEvents.WithLabelValues("request", "requested").Inc()
	after, _ := sampleValue("deepwrite_auth_otp_events_total", otpLabels)
	if after != before+1 {
		t.Fatalf("OTP counter did not increase by one: before=%v after=%v", before, after)
	}

	// HTTP metrics carry only low-cardinality labels.
	for _, f := range families {
		if f.GetName() != "deepwrite_http_requests_total" {
			continue
		}
		for _, m := range f.GetMetric() {
			for _, lp := range m.GetLabel() {
				switch lp.GetName() {
				case "method", "route", "status":
				default:
					t.Fatalf("unexpected HTTP counter label %q", lp.GetName())
				}
			}
		}
	}
}
