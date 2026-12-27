package config

import (
	"os"
	"strings"
	"testing"
	"time"
)

func TestConfigValidationAndLoaderExactBoundaries(t *testing.T) {
	defBytes := testDefaultYAML(t)
	readFile := func(p string) ([]byte, error) {
		if p == "config/default.yaml" {
			return defBytes, nil
		}
		return nil, os.ErrNotExist
	}

	base, err := LoadWithLookup(func(k string) (string, bool) {
		if k == "DATABASE_PASSWORD" {
			return "pw", true
		}
		// Whitespace-only CONFIG_FILE must be ignored without attempting to read a file
		if k == "CONFIG_FILE" {
			return "   ", true
		}
		return "", false
	}, readFile)
	if err != nil {
		t.Fatalf("load base config: %v", err)
	}

	// Exact valid boundaries (kills < vs <= and > vs >= mutants)
	validBoundaries := []struct {
		name   string
		mutate func(*Config)
	}{
		{"server.port=1", func(c *Config) { c.Server.Port = 1 }},
		{"server.port=65535", func(c *Config) { c.Server.Port = 65535 }},
		{"db.port=1", func(c *Config) { c.Database.Port = 1 }},
		{"db.port=65535", func(c *Config) { c.Database.Port = 65535 }},
		{"outbox.max_backoff==base_backoff", func(c *Config) {
			c.Outbox.BaseBackoff = Duration(5 * time.Second)
			c.Outbox.MaxBackoff = Duration(5 * time.Second)
		}},
		{"auth.jwt_leeway=0", func(c *Config) { c.Auth.JWTLeeway = 0 }},
		{"obs.sampler_arg=0.0", func(c *Config) { c.Observability.SamplerArg = 0.0 }},
		{"obs.sampler_arg=1.0", func(c *Config) { c.Observability.SamplerArg = 1.0 }},
	}
	for _, tc := range validBoundaries {
		c := base
		tc.mutate(&c)
		if err := validate(c); err != nil {
			t.Fatalf("expected valid boundary %s to pass, got %v", tc.name, err)
		}
	}

	// Additional invalid branches missed in broad matrix
	invalidCases := []struct {
		name   string
		mutate func(*Config)
	}{
		{"server.port=65536", func(c *Config) { c.Server.Port = 65536 }},
		{"db.port=0", func(c *Config) { c.Database.Port = 0 }},
		{"nats.commissions_stream", func(c *Config) { c.NATS.CommissionsStream = "" }},
		{"nats.smiths_stream", func(c *Config) { c.NATS.SmithsStream = "" }},
		{"nats.materials_stream", func(c *Config) { c.NATS.MaterialsStream = "" }},
		{"nats.materials_consumer", func(c *Config) { c.NATS.MaterialsConsumer = "" }},
		{"outbox.poll_interval=0", func(c *Config) { c.Outbox.PollInterval = 0 }},
		{"outbox.max_backoff=0", func(c *Config) { c.Outbox.MaxBackoff = 0 }},
		{"obs.sampler_arg=-0.1", func(c *Config) { c.Observability.SamplerArg = -0.1 }},
	}
	for _, tc := range invalidCases {
		c := base
		tc.mutate(&c)
		if err := validate(c); err == nil {
			t.Fatalf("expected invalid case %s to fail", tc.name)
		}
	}

	// LoadHealthcheckPortWithLookup exact boundaries (1 & 65535 pass; 65536 fails)
	for _, tc := range []struct {
		port    string
		want    int
		wantErr bool
	}{
		{"1", 1, false},
		{"65535", 65535, false},
		{"65536", 0, true},
	} {
		got, err := LoadHealthcheckPortWithLookup(func(k string) (string, bool) {
			if k == "PORT" {
				return tc.port, true
			}
			return "", false
		}, readFile)
		if (err != nil) != tc.wantErr || (!tc.wantErr && got != tc.want) {
			t.Fatalf("LoadHealthcheckPort(%s): got=%d err=%v want=%d wantErr=%v", tc.port, got, err, tc.want, tc.wantErr)
		}
	}

	// parsePositiveInt boundary: "1" passes, "0" fails
	if v, err := parsePositiveInt("PORT", "1"); err != nil || v != 1 {
		t.Fatalf("expected parsePositiveInt(1)=1, got %d err=%v", v, err)
	}
	if _, err := parsePositiveInt("PORT", "0"); err == nil {
		t.Fatal("expected parsePositiveInt(0) to fail")
	}

	// Schema: empty SSLMode omits sslmode query param; empty ExplicitURL renders empty (not [REDACTED])
	dbNoSSL := base.Database
	dbNoSSL.SSLMode = ""
	if strings.Contains(dbNoSSL.ConnectionURL(), "sslmode") {
		t.Fatalf("expected no sslmode param when SSLMode empty, got %q", dbNoSSL.ConnectionURL())
	}
	if !strings.Contains(base.String(), "url=)") {
		t.Fatalf("expected empty ExplicitURL to render as url=), got %s", base.String())
	}
}
