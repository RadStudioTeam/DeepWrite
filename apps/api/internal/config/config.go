// Package config loads DeepWrite configuration from the root .env files and
// the process environment. Precedence: process env > .env.<APP_ENV> > .env >
// built-in defaults. Loading validates cross-field invariants up front so a
// misconfigured server fails at startup rather than mid-request.
package config

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	EnvDevelopment = "development"
	EnvTest        = "test"
	EnvProduction  = "production"
)

type Config struct {
	App           AppConfig
	HTTP          HTTPConfig
	Auth          AuthConfig
	Store         StoreConfig
	Cache         CacheConfig
	Storage       StorageConfig
	LLM           LLMConfig
	Embed         EmbedConfig
	Search        SearchConfig
	Literature    LiteratureConfig
	Mail          MailConfig
	Quota         QuotaConfig
	Observability ObservabilityConfig
}

type AppConfig struct {
	Env       string
	PublicURL string
	Timezone  string
	Version   string
	AllowDemo bool // permits mock providers in production for demo deployments
}

type HTTPConfig struct {
	Addr              string
	AllowedOrigins    []string
	TrustedProxies    []string
	ReadHeaderTimeout time.Duration
	ShutdownTimeout   time.Duration
}

type AuthConfig struct {
	JWTSecret      string
	AccessTTL      time.Duration
	RefreshTTL     time.Duration
	OTPTTL         time.Duration
	OTPDevMode     bool
	CookieSecure   bool
	OTPMaxAttempts int
}

type StoreConfig struct {
	Mode        string // memory | postgres
	DatabaseURL string
}

type CacheConfig struct {
	Driver   string // memory | redis
	RedisURL string
}

type StorageConfig struct {
	Driver      string // local | s3
	LocalDir    string
	S3Endpoint  string
	S3AccessKey string
	S3SecretKey string
	S3Bucket    string
	S3Region    string
	S3UseSSL    bool
}

type LLMConfig struct {
	Provider        string // mock | openai | anthropic
	BaseURL         string
	APIKey          string
	Model           string
	Timeout         time.Duration
	MaxRetries      int
	InputPricePerM  float64 // USD per 1M prompt tokens
	OutputPricePerM float64 // USD per 1M completion tokens
}

type EmbedConfig struct {
	Provider       string // hash | openai
	BaseURL        string
	APIKey         string
	Model          string
	Dimensions     int
	Timeout        time.Duration
	InputPricePerM float64
}

type SearchConfig struct {
	Provider     string // mock | searxng | serper
	SearxngURL   string
	SerperAPIKey string
	Timeout      time.Duration
	MaxResults   int
}

// LiteratureConfig configures the external scholarly metadata adapters
// (Crossref and Semantic Scholar). Both keys are optional; Crossref asks for a
// contact mailto in the polite pool, Semantic Scholar raises rate limits with
// an API key.
type LiteratureConfig struct {
	Mailto                string
	SemanticScholarAPIKey string
	Timeout               time.Duration
}

type MailConfig struct {
	Driver       string // log | smtp | resend
	SMTPHost     string
	SMTPPort     int
	SMTPUsername string
	SMTPPassword string
	SMTPTLS      string // none | starttls | ssl
	FromAddress  string
	FromName     string
	ResendAPIKey string
	Timeout      time.Duration
}

type QuotaConfig struct {
	PlanName          string
	MonthlyTokens     int
	MaxDocuments      int
	MaxKnowledgeBases int
	MaxSourcesPerKB   int
	MaxUploadBytes    int64
	MaxConcurrentRuns int
	AIRatePerMinute   int
}

type ObservabilityConfig struct {
	LogLevel string
	Metrics  bool
}

// Load reads configuration from dir (or the discovered repo root) and the
// process environment, then validates it.
func Load() (*Config, error) {
	return LoadFrom(DiscoverEnvDir())
}

// LoadFrom is Load with an explicit env directory, useful in tests.
func LoadFrom(dir string) (*Config, error) {
	env := os.Getenv("APP_ENV")
	base := map[string]string{}
	specific := map[string]string{}
	if dir != "" {
		var err error
		base, err = readEnvFile(filepath.Join(dir, ".env"))
		if err != nil {
			return nil, err
		}
		if env == "" {
			env = base["APP_ENV"]
		}
		if env == "" {
			env = EnvDevelopment
		}
		if env != EnvDevelopment && env != EnvTest && env != EnvProduction {
			return nil, fmt.Errorf("config: APP_ENV must be development, test or production, got %q", env)
		}
		specific, err = readEnvFile(filepath.Join(dir, ".env."+env))
		if err != nil {
			return nil, err
		}
	}
	if env == "" {
		env = EnvDevelopment
	}
	if err := validateEnvName(env); err != nil {
		return nil, err
	}
	// Build a lookup that preserves process env precedence, then
	// .env.<env>, then .env. This also lets tests pass config via env only.
	values := map[string]string{}
	for k, v := range base {
		values[k] = v
	}
	for k, v := range specific {
		values[k] = v
	}
	for _, kv := range os.Environ() {
		if k, v, ok := strings.Cut(kv, "="); ok {
			values[k] = v
		}
	}
	if values["APP_ENV"] == "" {
		values["APP_ENV"] = env
	}
	return fromValues(values, dir)
}

// DiscoverEnvDir walks up from the working directory to find the repository
// root, identified by .git, go.work or a root package.json, and falls back to
// the working directory. DEEPWRITE_ENV_DIR overrides discovery.
func DiscoverEnvDir() string {
	if dir := os.Getenv("DEEPWRITE_ENV_DIR"); dir != "" {
		return dir
	}
	cwd, err := os.Getwd()
	if err != nil {
		return ""
	}
	dir := cwd
	for {
		for _, marker := range []string{".git", "go.work", "package.json"} {
			if _, err := os.Stat(filepath.Join(dir, marker)); err == nil {
				return dir
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return cwd
}

func validateEnvName(env string) error {
	switch env {
	case EnvDevelopment, EnvTest, EnvProduction:
		return nil
	}
	return fmt.Errorf("config: APP_ENV must be development, test or production, got %q", env)
}

func readEnvFile(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return map[string]string{}, nil
		}
		return nil, fmt.Errorf("config: open %s: %w", path, err)
	}
	defer f.Close()
	out := map[string]string{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	lineNo := 0
	for sc.Scan() {
		lineNo++
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			return nil, fmt.Errorf("config: %s:%d: expected KEY=VALUE", path, lineNo)
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		if len(v) >= 2 && ((v[0] == '"' && v[len(v)-1] == '"') || (v[0] == '\'' && v[len(v)-1] == '\'')) {
			v = v[1 : len(v)-1]
		}
		if k == "" {
			return nil, fmt.Errorf("config: %s:%d: empty key", path, lineNo)
		}
		out[k] = v
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("config: read %s: %w", path, err)
	}
	return out, nil
}

type loader struct {
	values map[string]string
	errs   []string
}

func (l *loader) str(key, def string) string {
	if v, ok := l.values[key]; ok {
		return v
	}
	return def
}

func (l *loader) required(key string) string {
	v := strings.TrimSpace(l.values[key])
	if v == "" {
		l.errs = append(l.errs, key+" is required")
	}
	return v
}

func (l *loader) boolean(key string, def bool) bool {
	v, ok := l.values[key]
	if !ok || strings.TrimSpace(v) == "" {
		return def
	}
	b, err := strconv.ParseBool(strings.TrimSpace(v))
	if err != nil {
		l.errs = append(l.errs, fmt.Sprintf("%s must be a boolean (got %q)", key, v))
		return def
	}
	return b
}

func (l *loader) integer(key string, def int) int {
	v, ok := l.values[key]
	if !ok || strings.TrimSpace(v) == "" {
		return def
	}
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil {
		l.errs = append(l.errs, fmt.Sprintf("%s must be an integer (got %q)", key, v))
		return def
	}
	return n
}

func (l *loader) int64(key string, def int64) int64 {
	v, ok := l.values[key]
	if !ok || strings.TrimSpace(v) == "" {
		return def
	}
	n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
	if err != nil {
		l.errs = append(l.errs, fmt.Sprintf("%s must be an integer (got %q)", key, v))
		return def
	}
	return n
}

func (l *loader) float(key string, def float64) float64 {
	v, ok := l.values[key]
	if !ok || strings.TrimSpace(v) == "" {
		return def
	}
	f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
	if err != nil {
		l.errs = append(l.errs, fmt.Sprintf("%s must be a number (got %q)", key, v))
		return def
	}
	return f
}

func (l *loader) duration(key string, def time.Duration) time.Duration {
	v, ok := l.values[key]
	if !ok || strings.TrimSpace(v) == "" {
		return def
	}
	d, err := time.ParseDuration(strings.TrimSpace(v))
	if err != nil {
		l.errs = append(l.errs, fmt.Sprintf("%s must be a duration such as 15m or 60s (got %q)", key, v))
		return def
	}
	return d
}

func (l *loader) list(key string, def []string) []string {
	v, ok := l.values[key]
	if !ok || strings.TrimSpace(v) == "" {
		return def
	}
	parts := strings.Split(v, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	if len(out) == 0 {
		return def
	}
	return out
}

func fromValues(v map[string]string, dir string) (*Config, error) {
	l := &loader{values: v}
	env := l.str("APP_ENV", EnvDevelopment)
	if err := validateEnvName(env); err != nil {
		return nil, err
	}
	allowDemo := l.boolean("ALLOW_DEMO_MODE", env != EnvProduction)
	version := l.str("APP_VERSION", "0.1.0")
	if version == "" {
		version = "0.1.0"
	}
	cfg := &Config{
		App: AppConfig{
			Env:       env,
			PublicURL: strings.TrimRight(l.str("APP_PUBLIC_URL", "http://localhost:3000"), "/"),
			Timezone:  l.str("APP_TIMEZONE", "Asia/Shanghai"),
			Version:   version,
			AllowDemo: allowDemo,
		},
		HTTP: HTTPConfig{
			Addr:              l.str("HTTP_ADDR", ":8080"),
			AllowedOrigins:    l.list("CORS_ALLOWED_ORIGINS", []string{"http://localhost:3000", "http://127.0.0.1:3000"}),
			TrustedProxies:    l.list("TRUSTED_PROXIES", []string{"127.0.0.1", "::1"}),
			ReadHeaderTimeout: l.duration("HTTP_READ_HEADER_TIMEOUT", 10*time.Second),
			ShutdownTimeout:   l.duration("HTTP_SHUTDOWN_TIMEOUT", 20*time.Second),
		},
		Auth: AuthConfig{
			JWTSecret:      l.str("JWT_SECRET", ""),
			AccessTTL:      l.duration("ACCESS_TOKEN_TTL", 15*time.Minute),
			RefreshTTL:     l.duration("REFRESH_TOKEN_TTL", 30*24*time.Hour),
			OTPTTL:         l.duration("OTP_TTL", 10*time.Minute),
			OTPDevMode:     l.boolean("OTP_DEV_MODE", env != EnvProduction),
			CookieSecure:   l.boolean("COOKIE_SECURE", env == EnvProduction),
			OTPMaxAttempts: l.integer("OTP_MAX_ATTEMPTS", 5),
		},
		Store: StoreConfig{
			Mode:        strings.ToLower(l.str("STORE_MODE", "memory")),
			DatabaseURL: l.str("DATABASE_URL", ""),
		},
		Cache: CacheConfig{
			Driver:   strings.ToLower(l.str("CACHE_DRIVER", "memory")),
			RedisURL: l.str("REDIS_URL", ""),
		},
		Storage: StorageConfig{
			Driver:      strings.ToLower(l.str("STORAGE_DRIVER", "local")),
			LocalDir:    l.str("STORAGE_LOCAL_DIR", filepath.Join(dataRoot(dir), "storage")),
			S3Endpoint:  l.str("S3_ENDPOINT", ""),
			S3AccessKey: l.str("S3_ACCESS_KEY", ""),
			S3SecretKey: l.str("S3_SECRET_KEY", ""),
			S3Bucket:    l.str("S3_BUCKET", "deepwrite"),
			S3Region:    l.str("S3_REGION", "us-east-1"),
			S3UseSSL:    l.boolean("S3_USE_SSL", false),
		},
		LLM: LLMConfig{
			Provider:        strings.ToLower(l.str("LLM_PROVIDER", "mock")),
			BaseURL:         strings.TrimRight(l.str("LLM_BASE_URL", ""), "/"),
			APIKey:          l.str("LLM_API_KEY", ""),
			Model:           l.str("LLM_MODEL", ""),
			Timeout:         l.duration("LLM_TIMEOUT", 60*time.Second),
			MaxRetries:      l.integer("LLM_MAX_RETRIES", 2),
			InputPricePerM:  l.float("LLM_INPUT_PRICE_PER_MTOK", 0),
			OutputPricePerM: l.float("LLM_OUTPUT_PRICE_PER_MTOK", 0),
		},
		Embed: EmbedConfig{
			Provider:       strings.ToLower(l.str("EMBED_PROVIDER", "hash")),
			BaseURL:        strings.TrimRight(l.str("EMBED_BASE_URL", ""), "/"),
			APIKey:         l.str("EMBED_API_KEY", ""),
			Model:          l.str("EMBED_MODEL", ""),
			Dimensions:     l.integer("EMBED_DIMENSIONS", 0),
			Timeout:        l.duration("EMBED_TIMEOUT", 30*time.Second),
			InputPricePerM: l.float("EMBED_INPUT_PRICE_PER_MTOK", 0),
		},
		Search: SearchConfig{
			Provider:     strings.ToLower(l.str("SEARCH_PROVIDER", "mock")),
			SearxngURL:   strings.TrimRight(l.str("SEARXNG_URL", ""), "/"),
			SerperAPIKey: l.str("SERPER_API_KEY", ""),
			Timeout:      l.duration("SEARCH_TIMEOUT", 15*time.Second),
			MaxResults:   l.integer("SEARCH_MAX_RESULTS", 5),
		},
		Literature: LiteratureConfig{
			Mailto:                l.str("CROSSREF_MAILTO", ""),
			SemanticScholarAPIKey: l.str("SEMANTIC_SCHOLAR_API_KEY", ""),
			Timeout:               l.duration("LITERATURE_TIMEOUT", 12*time.Second),
		},
		Mail: MailConfig{
			Driver:       strings.ToLower(l.str("MAIL_DRIVER", "log")),
			SMTPHost:     l.str("SMTP_HOST", ""),
			SMTPPort:     l.integer("SMTP_PORT", 1025),
			SMTPUsername: l.str("SMTP_USERNAME", ""),
			SMTPPassword: l.str("SMTP_PASSWORD", ""),
			SMTPTLS:      strings.ToLower(l.str("SMTP_TLS", "none")),
			FromAddress:  l.str("MAIL_FROM", "no-reply@deepwrite.local"),
			FromName:     l.str("MAIL_FROM_NAME", "DeepWrite"),
			ResendAPIKey: l.str("RESEND_API_KEY", ""),
			Timeout:      l.duration("MAIL_TIMEOUT", 10*time.Second),
		},
		Quota: QuotaConfig{
			PlanName:          "free",
			MonthlyTokens:     l.integer("QUOTA_MONTHLY_TOKENS", 100_000),
			MaxDocuments:      l.integer("QUOTA_MAX_DOCUMENTS", 100),
			MaxKnowledgeBases: l.integer("QUOTA_MAX_KNOWLEDGE_BASES", 5),
			MaxSourcesPerKB:   l.integer("QUOTA_MAX_SOURCES_PER_KB", 50),
			MaxUploadBytes:    l.int64("QUOTA_MAX_UPLOAD_BYTES", 20*1024*1024),
			MaxConcurrentRuns: l.integer("QUOTA_MAX_CONCURRENT_RUNS", 2),
			AIRatePerMinute:   l.integer("QUOTA_AI_RATE_PER_MINUTE", 20),
		},
		Observability: ObservabilityConfig{
			LogLevel: strings.ToLower(l.str("LOG_LEVEL", "info")),
			Metrics:  l.boolean("METRICS_ENABLED", true),
		},
	}
	// Credentials fallbacks that are convenient for OpenAI-compatible setups.
	if cfg.LLM.Provider == "openai" {
		if cfg.LLM.BaseURL == "" {
			cfg.LLM.BaseURL = "https://api.openai.com/v1"
		}
		if cfg.LLM.Model == "" {
			cfg.LLM.Model = "gpt-4o-mini"
		}
		if cfg.LLM.APIKey == "" {
			l.errs = append(l.errs, "LLM_API_KEY is required when LLM_PROVIDER=openai")
		}
	}
	if cfg.LLM.Provider == "anthropic" {
		if cfg.LLM.BaseURL == "" {
			cfg.LLM.BaseURL = "https://api.anthropic.com"
		}
		if cfg.LLM.Model == "" {
			cfg.LLM.Model = "claude-sonnet-4-5"
		}
		if cfg.LLM.APIKey == "" {
			l.errs = append(l.errs, "LLM_API_KEY is required when LLM_PROVIDER=anthropic")
		}
	}
	if cfg.LLM.Provider == "mock" {
		if cfg.LLM.Model == "" {
			cfg.LLM.Model = "deepwrite-mock"
		}
	}
	if cfg.Embed.Provider == "openai" {
		if cfg.Embed.BaseURL == "" {
			cfg.Embed.BaseURL = "https://api.openai.com/v1"
		}
		if cfg.Embed.Model == "" {
			cfg.Embed.Model = "text-embedding-3-small"
		}
		if cfg.Embed.APIKey == "" {
			cfg.Embed.APIKey = cfg.LLM.APIKey
		}
		if cfg.Embed.APIKey == "" {
			l.errs = append(l.errs, "EMBED_API_KEY (or LLM_API_KEY) is required when EMBED_PROVIDER=openai")
		}
	}
	if cfg.Embed.Provider == "hash" {
		if cfg.Embed.Model == "" {
			cfg.Embed.Model = "hash-ngram-384"
		}
		if cfg.Embed.Dimensions == 0 {
			cfg.Embed.Dimensions = 384
		}
	}
	if cfg.Search.Provider == "searxng" && cfg.Search.SearxngURL == "" {
		l.errs = append(l.errs, "SEARXNG_URL is required when SEARCH_PROVIDER=searxng")
	}
	if cfg.Search.Provider == "serper" && cfg.Search.SerperAPIKey == "" {
		l.errs = append(l.errs, "SERPER_API_KEY is required when SEARCH_PROVIDER=serper")
	}
	if cfg.Storage.Driver == "s3" {
		if cfg.Storage.S3Endpoint == "" || cfg.Storage.S3AccessKey == "" || cfg.Storage.S3SecretKey == "" || cfg.Storage.S3Bucket == "" {
			l.errs = append(l.errs, "S3_ENDPOINT, S3_ACCESS_KEY, S3_SECRET_KEY and S3_BUCKET are required when STORAGE_DRIVER=s3")
		}
	}
	if cfg.Store.Mode == "postgres" && cfg.Store.DatabaseURL == "" {
		l.errs = append(l.errs, "DATABASE_URL is required when STORE_MODE=postgres")
	}
	if cfg.Cache.Driver == "redis" && cfg.Cache.RedisURL == "" {
		l.errs = append(l.errs, "REDIS_URL is required when CACHE_DRIVER=redis")
	}
	if cfg.Mail.Driver == "smtp" && cfg.Mail.SMTPHost == "" {
		l.errs = append(l.errs, "SMTP_HOST is required when MAIL_DRIVER=smtp")
	}
	if cfg.Mail.Driver == "resend" && cfg.Mail.ResendAPIKey == "" {
		l.errs = append(l.errs, "RESEND_API_KEY is required when MAIL_DRIVER=resend")
	}
	if cfg.Auth.JWTSecret == "" {
		if env == EnvProduction {
			l.errs = append(l.errs, "JWT_SECRET is required in production (at least 32 characters)")
		} else {
			cfg.Auth.JWTSecret = "dev-only-deepwrite-jwt-secret-change-me-0001"
		}
	}
	if len(cfg.Auth.JWTSecret) < 32 {
		l.errs = append(l.errs, "JWT_SECRET must be at least 32 characters")
	}
	if env == EnvProduction && isKnownSampleJWTSecret(cfg.Auth.JWTSecret) {
		l.errs = append(l.errs, "JWT_SECRET must not be a sample/demo value in production; generate a unique secret (openssl rand -hex 32)")
	}
	if env == EnvProduction && cfg.Auth.OTPDevMode {
		l.errs = append(l.errs, "OTP_DEV_MODE must be false in production")
	}
	if env == EnvProduction && cfg.Mail.Driver == "log" && !cfg.Auth.OTPDevMode {
		l.errs = append(l.errs, "MAIL_DRIVER=log is not allowed in production; configure smtp or resend")
	}
	if env == EnvProduction && cfg.Store.Mode == "memory" && !cfg.App.AllowDemo {
		l.errs = append(l.errs, "STORE_MODE=memory is not allowed in production; use postgres")
	}
	if env == EnvProduction && !cfg.App.AllowDemo {
		var demo []string
		if cfg.LLM.Provider == "mock" {
			demo = append(demo, "LLM_PROVIDER=mock")
		}
		if cfg.Embed.Provider == "hash" {
			demo = append(demo, "EMBED_PROVIDER=hash")
		}
		if cfg.Search.Provider == "mock" {
			demo = append(demo, "SEARCH_PROVIDER=mock")
		}
		if len(demo) > 0 {
			l.errs = append(l.errs, fmt.Sprintf("production requires real providers: %s; configure real providers or set ALLOW_DEMO_MODE=true for an explicit demo deployment", strings.Join(demo, ", ")))
		}
	}
	// Validate enum-ish values.
	switch cfg.Store.Mode {
	case "memory", "postgres":
	default:
		l.errs = append(l.errs, fmt.Sprintf("STORE_MODE must be memory or postgres (got %q)", cfg.Store.Mode))
	}
	switch cfg.Cache.Driver {
	case "memory", "redis":
	default:
		l.errs = append(l.errs, fmt.Sprintf("CACHE_DRIVER must be memory or redis (got %q)", cfg.Cache.Driver))
	}
	switch cfg.Storage.Driver {
	case "local", "s3":
	default:
		l.errs = append(l.errs, fmt.Sprintf("STORAGE_DRIVER must be local or s3 (got %q)", cfg.Storage.Driver))
	}
	switch cfg.LLM.Provider {
	case "mock", "openai", "anthropic":
	default:
		l.errs = append(l.errs, fmt.Sprintf("LLM_PROVIDER must be mock, openai or anthropic (got %q)", cfg.LLM.Provider))
	}
	switch cfg.Embed.Provider {
	case "hash", "openai":
	default:
		l.errs = append(l.errs, fmt.Sprintf("EMBED_PROVIDER must be hash or openai (got %q)", cfg.Embed.Provider))
	}
	switch cfg.Search.Provider {
	case "mock", "searxng", "serper":
	default:
		l.errs = append(l.errs, fmt.Sprintf("SEARCH_PROVIDER must be mock, searxng or serper (got %q)", cfg.Search.Provider))
	}
	switch cfg.Mail.Driver {
	case "log", "smtp", "resend":
	default:
		l.errs = append(l.errs, fmt.Sprintf("MAIL_DRIVER must be log, smtp or resend (got %q)", cfg.Mail.Driver))
	}
	switch cfg.Mail.SMTPTLS {
	case "none", "starttls", "ssl":
	default:
		l.errs = append(l.errs, fmt.Sprintf("SMTP_TLS must be none, starttls or ssl (got %q)", cfg.Mail.SMTPTLS))
	}
	if cfg.App.Timezone == "" {
		cfg.App.Timezone = "Asia/Shanghai"
	}
	if _, err := time.LoadLocation(cfg.App.Timezone); err != nil {
		l.errs = append(l.errs, fmt.Sprintf("APP_TIMEZONE is invalid: %v", err))
	}
	if cfg.Auth.AccessTTL <= 0 || cfg.Auth.RefreshTTL <= 0 || cfg.Auth.OTPTTL <= 0 {
		l.errs = append(l.errs, "token/OTP TTLs must be positive")
	}
	if cfg.LLM.Timeout <= 0 || cfg.Embed.Timeout <= 0 || cfg.Search.Timeout <= 0 || cfg.Literature.Timeout <= 0 {
		l.errs = append(l.errs, "provider timeouts must be positive")
	}
	if cfg.Quota.MonthlyTokens <= 0 {
		l.errs = append(l.errs, "QUOTA_MONTHLY_TOKENS must be positive")
	}
	if len(l.errs) > 0 {
		return nil, fmt.Errorf("config: invalid configuration:\n  - %s", strings.Join(l.errs, "\n  - "))
	}
	return cfg, nil
}

// dataRoot returns a repository-local data directory, used by default for the
// local file storage. If dir is empty it falls back to ./data.
func dataRoot(dir string) string {
	if dir != "" {
		return filepath.Join(dir, ".data")
	}
	return ".data"
}

// DemoMode reports whether any capability is serving deterministic demo
// output. The UI labels demo mode from GET /meta.
func (c *Config) DemoMode() bool {
	return c.LLM.Provider == "mock" || c.Embed.Provider == "hash" || c.Search.Provider == "mock"
}

// IsProduction reports whether the app runs with production validation.
func (c *Config) IsProduction() bool { return c.App.Env == EnvProduction }

// isKnownSampleJWTSecret reports whether s is one of the sample/demo values
// shipped in .env.example, the development fallback or docker-compose.yml.
// These are public values and must never sign tokens for real users.
func isKnownSampleJWTSecret(s string) bool {
	switch s {
	case "dev-only-deepwrite-jwt-secret-change-me-0001",
		"dev-only-deepwrite-jwt-secret-change-me-0123456789",
		"deepwrite-compose-demo-jwt-secret-change-me-0123456789":
		return true
	}
	return false
}
