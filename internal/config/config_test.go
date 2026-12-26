package config

import (
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"
)

func testDefaultYAML(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile("../../config/default.yaml")
	if err != nil {
		t.Fatalf("read default.yaml: %v", err)
	}
	return b
}

func TestLoadWithLookupAndSecretRedaction(t *testing.T) {
	defBytes := testDefaultYAML(t)
	files := map[string][]byte{
		"config/default.yaml":      defBytes,
		"/tmp/overlay.yaml":        []byte("server:\n  port: 8099\nmaterials_grpc:\n  address: materials:9093\n"),
		"/tmp/empty.yaml":          []byte("   \n"),
		"/run/secrets/db_password": []byte("s3cr3t@pw#1\n"),
	}
	env := map[string]string{
		"CONFIG_FILE":                 "/tmp/overlay.yaml",
		"DATABASE_PASSWORD_FILE":      "/run/secrets/db_password",
		"OTEL_EXPORTER_OTLP_ENDPOINT": "http://otel-lgtm:4318",
		"OTEL_TRACES_SAMPLER":         "traceidratio",
		"OTEL_TRACES_SAMPLER_ARG":     "0.5",
		"MATERIALS_GRPC_TIMEOUT":      "8s",
		"LOG_LEVEL":                   "debug",
		"LOG_DIR":                     "/var/log/forge",
	}

	readFile := func(p string) ([]byte, error) {
		b, ok := files[p]
		if !ok {
			return nil, os.ErrNotExist
		}
		return b, nil
	}
	lookup := func(k string) (string, bool) {
		v, ok := env[k]
		return v, ok
	}

	cfg, err := LoadWithLookup(lookup, readFile)
	if err != nil {
		t.Fatalf("LoadWithLookup: %v", err)
	}
	if cfg.Server.Port != 8099 || cfg.Server.ReadHeaderTimeout.Std() != 5*time.Second {
		t.Fatalf("unexpected server config: %+v", cfg.Server)
	}
	if cfg.Server.ReadHeaderTimeout.String() != "5s" {
		t.Fatalf("expected Duration.String()=5s, got %q", cfg.Server.ReadHeaderTimeout.String())
	}
	if cfg.MaterialsGRPC.Address != "materials:9093" {
		t.Fatalf("unexpected grpc addr %q", cfg.MaterialsGRPC.Address)
	}
	if !strings.Contains(cfg.Database.ConnectionURL(), "s3cr3t%40pw%231") {
		t.Fatalf("expected percent-encoded password in DSN, got %q", cfg.Database.ConnectionURL())
	}
	logVal := cfg.LogValue().String()
	if strings.Contains(logVal, "s3cr3t") || !strings.Contains(logVal, "[REDACTED]") {
		t.Fatalf("expected password redacted in LogValue, got %s", logVal)
	}
	strVal := cfg.String()
	if strings.Contains(strVal, "s3cr3t") || !strings.Contains(strVal, "[REDACTED]") {
		t.Fatalf("expected password redacted in String(), got %s", strVal)
	}

	// Explicit DATABASE_URL is also redacted in LogValue() and String()
	cfgURL := cfg
	cfgURL.Database.ExplicitURL = "postgres://admin:supersecret@db:5432/forge"
	cfgURL.Observability.OTLPEndpoint = ""
	if strings.Contains(cfgURL.LogValue().String(), "supersecret") || strings.Contains(cfgURL.String(), "supersecret") {
		t.Fatal("expected DATABASE_URL redacted in LogValue and String")
	}
	if !strings.Contains(cfgURL.String(), "otlp=disabled") {
		t.Fatalf("expected otlp=disabled when empty, got %s", cfgURL.String())
	}

	// Empty overlay YAML file is valid no-op
	env["CONFIG_FILE"] = "/tmp/empty.yaml"
	if _, err := LoadWithLookup(lookup, readFile); err != nil {
		t.Fatalf("expected empty overlay YAML to succeed, got %v", err)
	}
	// Missing secret file returns error
	env["DATABASE_PASSWORD_FILE"] = "/run/secrets/missing"
	if _, err := LoadWithLookup(lookup, readFile); err == nil {
		t.Fatal("expected error for missing DATABASE_PASSWORD_FILE")
	}
}

func TestLoadFailFastOnMissingPasswordAndUnknownYAMLKey(t *testing.T) {
	defBytes := testDefaultYAML(t)
	readFile := func(p string) ([]byte, error) {
		if p == "config/default.yaml" {
			return defBytes, nil
		}
		if p == "/tmp/bad.yaml" {
			return []byte("unknown_field: true\n"), nil
		}
		if p == "/tmp/baddur.yaml" {
			return []byte("server:\n  read_header_timeout: not-a-duration\n"), nil
		}
		return nil, os.ErrNotExist
	}

	if _, err := LoadWithLookup(func(string) (string, bool) { return "", false }, readFile); err == nil {
		t.Fatal("expected error when database password is missing")
	}

	for _, overlay := range []string{"/tmp/bad.yaml", "/tmp/baddur.yaml"} {
		if _, err := LoadWithLookup(func(k string) (string, bool) {
			if k == "CONFIG_FILE" {
				return overlay, true
			}
			if k == "DATABASE_PASSWORD" {
				return "pw", true
			}
			return "", false
		}, readFile); err == nil {
			t.Fatalf("expected error for overlay %s", overlay)
		}
	}
}

func TestLoadHealthcheckPortPrecedenceAndWrappers(t *testing.T) {
	defBytes := testDefaultYAML(t)
	readFile := func(p string) ([]byte, error) {
		if p == "config/default.yaml" {
			return defBytes, nil
		}
		return nil, os.ErrNotExist
	}

	// PORT takes precedence over SERVER_PORT
	port, err := LoadHealthcheckPortWithLookup(func(k string) (string, bool) {
		if k == "PORT" {
			return "8095", true
		}
		if k == "SERVER_PORT" {
			return "8094", true
		}
		return "", false
	}, readFile)
	if err != nil || port != 8095 {
		t.Fatalf("expected PORT=8095 to win, got port=%d err=%v", port, err)
	}

	// SERVER_PORT fallback works when PORT is unset
	port, err = LoadHealthcheckPortWithLookup(func(k string) (string, bool) {
		if k == "SERVER_PORT" {
			return "8094", true
		}
		return "", false
	}, readFile)
	if err != nil || port != 8094 {
		t.Fatalf("expected SERVER_PORT=8094 fallback, got port=%d err=%v", port, err)
	}

	// Invalid & out-of-range PORT fail cleanly
	if _, err := LoadHealthcheckPortWithLookup(func(k string) (string, bool) {
		if k == "PORT" {
			return "bad", true
		}
		return "", false
	}, readFile); err == nil {
		t.Fatal("expected parse error for bad PORT")
	}
	if _, err := LoadHealthcheckPortWithLookup(func(k string) (string, bool) {
		if k == "PORT" {
			return "70000", true
		}
		return "", false
	}, readFile); err == nil {
		t.Fatal("expected range error for PORT=70000")
	}
	if _, err := LoadHealthcheckPortWithLookup(func(string) (string, bool) { return "", false }, func(string) ([]byte, error) { return nil, os.ErrNotExist }); err == nil {
		t.Fatal("expected error when default YAML missing")
	}

	// Exercise Load() and LoadHealthcheckPort() public wrappers from repo root
	t.Chdir("../..")
	t.Setenv("DATABASE_PASSWORD", "test-pw")
	t.Setenv("PORT", "8088")
	cfg, err := Load()
	if err != nil || cfg.Server.Port != 8088 {
		t.Fatalf("Load(): port=%d err=%v", cfg.Server.Port, err)
	}
	hcPort, err := LoadHealthcheckPort()
	if err != nil || hcPort != 8088 {
		t.Fatalf("LoadHealthcheckPort(): port=%d err=%v", hcPort, err)
	}
}

func TestEnvOverridesAndFullValidationMatrix(t *testing.T) {
	defBytes := testDefaultYAML(t)
	readFile := func(p string) ([]byte, error) {
		if p == "config/default.yaml" {
			return defBytes, nil
		}
		return nil, os.ErrNotExist
	}
	env := map[string]string{
		"PORT":                     "8086",
		"SERVER_PORT":              "8085",
		"DATABASE_URL":             "postgres://u:p@localhost:5432/db?sslmode=disable",
		"DATABASE_HOST":            "db",
		"DATABASE_PORT":            "5433",
		"DATABASE_NAME":            "forge",
		"DATABASE_USER":            "comm",
		"DATABASE_SSL_MODE":        "verify-full",
		"DATABASE_SSLMODE":         "require",
		"DATABASE_MAX_CONNECTIONS": "25",
		"NATS_URL":                 "nats://nats:4222",
		"JWKS_URL":                 "http://identity:8081/.well-known/jwks.json",
		"JWT_ISSUER":               "iss",
		"JWT_AUDIENCE":             "aud",
		"MATERIALS_GRPC_ADDR":      "materials:9093",
		"OTEL_SERVICE_NAME":        "svc",
	}
	cfg, err := LoadWithLookup(func(k string) (string, bool) { v, ok := env[k]; return v, ok }, readFile)
	if err != nil {
		t.Fatalf("LoadWithLookup env overrides: %v", err)
	}
	if cfg.Server.Port != 8086 || cfg.Database.SSLMode != "verify-full" || cfg.Database.MaxConnections != 25 {
		t.Fatalf("unexpected override values: port=%d ssl=%q maxConns=%d", cfg.Server.Port, cfg.Database.SSLMode, cfg.Database.MaxConnections)
	}
	if cfg.Database.ConnectionURL() != env["DATABASE_URL"] {
		t.Fatalf("expected explicit DATABASE_URL")
	}

	// DATABASE_SSLMODE fallback when DATABASE_SSL_MODE unset
	delete(env, "DATABASE_SSL_MODE")
	cfg2, err := LoadWithLookup(func(k string) (string, bool) { v, ok := env[k]; return v, ok }, readFile)
	if err != nil || cfg2.Database.SSLMode != "require" {
		t.Fatalf("expected DATABASE_SSLMODE fallback, got ssl=%q err=%v", cfg2.Database.SSLMode, err)
	}

	// LoggingConfig.SlogLevel coverage
	for lvl, want := range map[string]slog.Level{
		"debug":   slog.LevelDebug,
		"info":    slog.LevelInfo,
		"warn":    slog.LevelWarn,
		"warning": slog.LevelWarn,
		"error":   slog.LevelError,
	} {
		got, err := (LoggingConfig{Level: lvl}).SlogLevel()
		if err != nil || got != want {
			t.Fatalf("SlogLevel(%q): got=%v err=%v", lvl, got, err)
		}
	}

	// Comprehensive validate() matrix covering every rule
	base := cfg
	base.Database.ExplicitURL = ""
	base.Database.Password = "pw"
	cases := []struct {
		name   string
		mutate func(*Config)
	}{
		{"server.port", func(c *Config) { c.Server.Port = 0 }},
		{"server.read_header_timeout", func(c *Config) { c.Server.ReadHeaderTimeout = 0 }},
		{"server.read_timeout", func(c *Config) { c.Server.ReadTimeout = 0 }},
		{"server.write_timeout", func(c *Config) { c.Server.WriteTimeout = 0 }},
		{"server.idle_timeout", func(c *Config) { c.Server.IdleTimeout = 0 }},
		{"server.shutdown_timeout", func(c *Config) { c.Server.ShutdownTimeout = 0 }},
		{"db.host", func(c *Config) { c.Database.Host = "" }},
		{"db.port", func(c *Config) { c.Database.Port = 70000 }},
		{"db.password", func(c *Config) { c.Database.Password = "" }},
		{"db.max_connections", func(c *Config) { c.Database.MaxConnections = 0 }},
		{"nats.url", func(c *Config) { c.NATS.URL = "" }},
		{"nats.streams", func(c *Config) { c.NATS.DLQStream = "" }},
		{"nats.consumers", func(c *Config) { c.NATS.SmithsConsumer = "" }},
		{"nats.max_deliver", func(c *Config) { c.NATS.MaxDeliver = 0 }},
		{"nats.nak_delay", func(c *Config) { c.NATS.NakDelay = 0 }},
		{"outbox.batch_size", func(c *Config) { c.Outbox.BatchSize = 0 }},
		{"outbox.publish_timeout", func(c *Config) { c.Outbox.PublishTimeout = 0 }},
		{"outbox.base_backoff", func(c *Config) { c.Outbox.BaseBackoff = 0 }},
		{"outbox.max_backoff_lt_base", func(c *Config) { c.Outbox.BaseBackoff = Duration(10 * time.Second); c.Outbox.MaxBackoff = Duration(5 * time.Second) }},
		{"auth.jwks_url", func(c *Config) { c.Auth.JWKSURL = "ftp://invalid" }},
		{"auth.jwks_cache_ttl", func(c *Config) { c.Auth.JWKSCacheTTL = 0 }},
		{"auth.jwks_min_refresh_interval", func(c *Config) { c.Auth.JWKSMinRefreshInterval = 0 }},
		{"auth.jwks_http_timeout", func(c *Config) { c.Auth.JWKSHTTPTimeout = 0 }},
		{"auth.issuer", func(c *Config) { c.Auth.Issuer = "" }},
		{"auth.audience", func(c *Config) { c.Auth.Audience = "" }},
		{"auth.jwt_leeway_neg", func(c *Config) { c.Auth.JWTLeeway = Duration(-1 * time.Second) }},
		{"materials_grpc.address", func(c *Config) { c.MaterialsGRPC.Address = "" }},
		{"materials_grpc.timeout", func(c *Config) { c.MaterialsGRPC.Timeout = 0 }},
		{"logging.level", func(c *Config) { c.Logging.Level = "verbose" }},
		{"obs.service_name", func(c *Config) { c.Observability.ServiceName = "" }},
		{"obs.otlp_endpoint", func(c *Config) { c.Observability.OTLPEndpoint = "not-a-url" }},
		{"obs.sampler", func(c *Config) { c.Observability.Sampler = "bad" }},
		{"obs.sampler_arg", func(c *Config) { c.Observability.SamplerArg = 2.0 }},
	}
	for _, tc := range cases {
		c := base
		tc.mutate(&c)
		if err := validate(c); err == nil {
			t.Fatalf("expected validation error for %s", tc.name)
		}
	}

	// Env parse error branches
	for k, v := range map[string]string{
		"PORT":                     "not-int",
		"SERVER_PORT":              "not-int",
		"DATABASE_PORT":            "-1",
		"DATABASE_MAX_CONNECTIONS": "0",
		"MATERIALS_GRPC_TIMEOUT":   "bad-dur",
		"OTEL_TRACES_SAMPLER_ARG":  "not-float",
	} {
		if _, err := LoadWithLookup(func(key string) (string, bool) {
			if key == k {
				return v, true
			}
			if key == "DATABASE_PASSWORD" {
				return "pw", true
			}
			return "", false
		}, readFile); err == nil {
			t.Fatalf("expected parse error for %s=%s", k, v)
		}
	}
	if _, err := LoadWithLookup(func(string) (string, bool) { return "", false }, func(string) ([]byte, error) { return nil, os.ErrNotExist }); err == nil {
		t.Fatal("expected error when default YAML is missing")
	}
}
