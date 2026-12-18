package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadFromPrecedence(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	write(".env", "APP_ENV=development\nLLM_PROVIDER=mock\nLLM_MODEL=base-model\nHTTP_ADDR=:9000\n")
	write(".env.development", "LLM_MODEL=dev-model\nHTTP_ADDR=:9001\n")

	// Keep external process env from interfering; set the one variable we use
	// to prove process env > env-specific file > base file.
	t.Setenv("APP_ENV", "")
	t.Setenv("LLM_MODEL", "env-model")

	cfg, err := LoadFrom(dir)
	if err != nil {
		t.Fatalf("LoadFrom: %v", err)
	}
	if cfg.App.Env != EnvDevelopment {
		t.Errorf("APP_ENV = %q, want development from .env", cfg.App.Env)
	}
	if cfg.LLM.Model != "env-model" {
		t.Errorf("LLM_MODEL = %q, want process env value", cfg.LLM.Model)
	}
	if cfg.HTTP.Addr != ":9001" {
		t.Errorf("HTTP_ADDR = %q, want .env.development override", cfg.HTTP.Addr)
	}
	if !cfg.DemoMode() {
		t.Error("default development config should report demo mode")
	}
}

func TestDevelopmentDefaults(t *testing.T) {
	cfg, err := fromValues(map[string]string{"APP_ENV": EnvDevelopment}, "")
	if err != nil {
		t.Fatalf("fromValues: %v", err)
	}
	if cfg.Store.Mode != "memory" || cfg.LLM.Provider != "mock" || cfg.Embed.Provider != "hash" || cfg.Search.Provider != "mock" {
		t.Errorf("unexpected dev defaults: store=%s llm=%s embed=%s search=%s", cfg.Store.Mode, cfg.LLM.Provider, cfg.Embed.Provider, cfg.Search.Provider)
	}
	if !cfg.Auth.OTPDevMode || cfg.Auth.CookieSecure {
		t.Errorf("dev auth defaults wrong: otpDev=%v cookieSecure=%v", cfg.Auth.OTPDevMode, cfg.Auth.CookieSecure)
	}
	if cfg.App.Timezone != "Asia/Shanghai" {
		t.Errorf("timezone = %q", cfg.App.Timezone)
	}
	if cfg.Auth.JWTSecret == "" || len(cfg.Auth.JWTSecret) < 32 {
		t.Error("dev should get a long fallback JWT secret")
	}
}

// productionBase returns a configuration that passes production validation.
func productionBase() map[string]string {
	return map[string]string{
		"APP_ENV":                    EnvProduction,
		"ALLOW_DEMO_MODE":            "false",
		"JWT_SECRET":                 "test-only-unique-jwt-secret-0123456789abcdef",
		"OTP_DEV_MODE":               "false",
		"COOKIE_SECURE":              "true",
		"STORE_MODE":                 "postgres",
		"DATABASE_URL":               "postgres://deepwrite:pw@postgres:5432/deepwrite?sslmode=require",
		"CACHE_DRIVER":               "redis",
		"REDIS_URL":                  "redis://redis:6379/0",
		"STORAGE_DRIVER":             "local",
		"MAIL_DRIVER":                "smtp",
		"SMTP_HOST":                  "smtp.example.edu",
		"LLM_PROVIDER":               "openai",
		"LLM_API_KEY":                "test-llm-key",
		"EMBED_PROVIDER":             "openai",
		"EMBED_API_KEY":              "test-embed-key",
		"EMBED_MODEL":                "text-embedding-3-small",
		"SEARCH_PROVIDER":            "searxng",
		"SEARXNG_URL":                "http://searxng:8080",
		"APP_PUBLIC_URL":             "https://write.example.edu",
		"LLM_INPUT_PRICE_PER_MTOK":   "0.27",
		"LLM_OUTPUT_PRICE_PER_MTOK":  "1.10",
		"EMBED_INPUT_PRICE_PER_MTOK": "0.02",
	}
}

func TestProductionValidation(t *testing.T) {
	base := productionBase()
	if _, err := fromValues(base, ""); err != nil {
		t.Fatalf("valid production config rejected: %v", err)
	}

	cases := []struct {
		name string
		mut  func(map[string]string)
		want string
	}{
		{"mock llm", func(m map[string]string) { m["LLM_PROVIDER"] = "mock" }, "LLM_PROVIDER=mock"},
		{"hash embedding", func(m map[string]string) { m["EMBED_PROVIDER"] = "hash" }, "EMBED_PROVIDER=hash"},
		{"mock search", func(m map[string]string) { m["SEARCH_PROVIDER"] = "mock" }, "SEARCH_PROVIDER=mock"},
		{"sample jwt secret", func(m map[string]string) { m["JWT_SECRET"] = "deepwrite-compose-demo-jwt-secret-change-me-0123456789" }, "sample/demo value"},
		{"short jwt secret", func(m map[string]string) { m["JWT_SECRET"] = "too-short" }, "at least 32"},
		{"otp dev mode", func(m map[string]string) { m["OTP_DEV_MODE"] = "true" }, "OTP_DEV_MODE must be false"},
		{"memory store without demo", func(m map[string]string) { m["STORE_MODE"] = "memory" }, "STORE_MODE=memory"},
		{"log mailer without dev otp", func(m map[string]string) { m["MAIL_DRIVER"] = "log" }, "MAIL_DRIVER=log"},
		{"missing database url", func(m map[string]string) { delete(m, "DATABASE_URL") }, "DATABASE_URL is required"},
		{"unknown llm provider", func(m map[string]string) { m["LLM_PROVIDER"] = "acme" }, "LLM_PROVIDER must be"},
		{"bad timezone", func(m map[string]string) { m["APP_TIMEZONE"] = "Mars/Olympus" }, "APP_TIMEZONE is invalid"},
		{"missing smtp host", func(m map[string]string) { delete(m, "SMTP_HOST") }, "SMTP_HOST is required"},
		{"missing searxng url", func(m map[string]string) { delete(m, "SEARXNG_URL") }, "SEARXNG_URL is required"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := productionBase()
			tc.mut(m)
			_, err := fromValues(m, "")
			if err == nil {
				t.Fatalf("expected validation error containing %q, got nil", tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want substring %q", err, tc.want)
			}
		})
	}
}

func TestProductionDemoModeOptIn(t *testing.T) {
	m := productionBase()
	m["ALLOW_DEMO_MODE"] = "true"
	m["LLM_PROVIDER"] = "mock"
	m["EMBED_PROVIDER"] = "hash"
	m["SEARCH_PROVIDER"] = "mock"
	m["LLM_MODEL"] = ""
	m["EMBED_MODEL"] = ""
	cfg, err := fromValues(m, "")
	if err != nil {
		t.Fatalf("explicit demo mode should be allowed in production: %v", err)
	}
	if !cfg.App.AllowDemo || !cfg.DemoMode() {
		t.Errorf("expected allowDemo and demoMode true")
	}
}

func TestProductionAllowsNoWebSearchWithRealProviders(t *testing.T) {
	// Search is optional at runtime; but selecting the mock search provider is
	// still demo behaviour and must be an explicit opt-in.
	m := productionBase()
	m["SEARCH_PROVIDER"] = "serper"
	m["SERPER_API_KEY"] = "test-serper-key"
	if _, err := fromValues(m, ""); err != nil {
		t.Fatalf("serper config rejected: %v", err)
	}
}
