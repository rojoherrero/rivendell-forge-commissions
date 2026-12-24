package config

import (
	"os"
	"strings"
	"testing"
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
	if cfg.Server.Port != 8099 {
		t.Fatalf("expected port 8099, got %d", cfg.Server.Port)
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
		return nil, os.ErrNotExist
	}

	if _, err := LoadWithLookup(func(string) (string, bool) { return "", false }, readFile); err == nil {
		t.Fatal("expected error when database password is missing")
	}

	if _, err := LoadWithLookup(func(k string) (string, bool) {
		if k == "CONFIG_FILE" {
			return "/tmp/bad.yaml", true
		}
		if k == "DATABASE_PASSWORD" {
			return "pw", true
		}
		return "", false
	}, readFile); err == nil {
		t.Fatal("expected error on unknown YAML key")
	}
}

func TestLoadHealthcheckPortWithoutSecrets(t *testing.T) {
	defBytes := testDefaultYAML(t)
	readFile := func(p string) ([]byte, error) {
		if p == "config/default.yaml" {
			return defBytes, nil
		}
		return nil, os.ErrNotExist
	}

	port, err := LoadHealthcheckPortWithLookup(func(k string) (string, bool) {
		if k == "SERVER_PORT" {
			return "8094", true
		}
		return "", false
	}, readFile)
	if err != nil {
		t.Fatalf("LoadHealthcheckPortWithLookup: %v", err)
	}
	if port != 8094 {
		t.Fatalf("expected 8094, got %d", port)
	}
}

func TestEnvOverridesAndValidationBranches(t *testing.T) {
	defBytes := testDefaultYAML(t)
	readFile := func(p string) ([]byte, error) {
		if p == "config/default.yaml" {
			return defBytes, nil
		}
		return nil, os.ErrNotExist
	}
	env := map[string]string{
		"SERVER_PORT":       "8085",
		"DATABASE_URL":      "postgres://u:p@localhost:5432/db?sslmode=disable",
		"DATABASE_HOST":     "db",
		"DATABASE_PORT":     "5433",
		"DATABASE_NAME":     "forge",
		"DATABASE_USER":     "comm",
		"DATABASE_SSLMODE":  "require",
		"NATS_URL":          "nats://nats:4222",
		"JWKS_URL":          "http://identity:8081/.well-known/jwks.json",
		"JWT_ISSUER":        "iss",
		"JWT_AUDIENCE":      "aud",
		"MATERIALS_GRPC_ADDR": "materials:9093",
		"OTEL_SERVICE_NAME": "svc",
	}
	cfg, err := LoadWithLookup(func(k string) (string, bool) { v, ok := env[k]; return v, ok }, readFile)
	if err != nil {
		t.Fatalf("LoadWithLookup env overrides: %v", err)
	}
	if cfg.Database.ConnectionURL() != env["DATABASE_URL"] {
		t.Fatalf("expected explicit DATABASE_URL")
	}

	// Invalid sampler / arg / url
	bad := cfg
	bad.Observability.Sampler = "bad"
	if err := validate(bad); err == nil {
		t.Fatal("expected error on bad sampler")
	}
	bad = cfg
	bad.Observability.SamplerArg = 2.0
	if err := validate(bad); err == nil {
		t.Fatal("expected error on bad sampler_arg")
	}
	bad = cfg
	bad.Auth.JWKSURL = "ftp://invalid"
	if err := validate(bad); err == nil {
		t.Fatal("expected error on bad jwks_url")
	}

	// Env parse error branches
	for k, v := range map[string]string{
		"SERVER_PORT":             "not-int",
		"DATABASE_PORT":           "-1",
		"MATERIALS_GRPC_TIMEOUT":  "bad-dur",
		"OTEL_TRACES_SAMPLER_ARG": "not-float",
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
