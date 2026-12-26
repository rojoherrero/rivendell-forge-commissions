package config

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

func applyEnvOverrides(cfg *Config, lookup LookupFunc, readFile func(string) ([]byte, error)) error {
	if err := applyCoreEnvOverrides(cfg, lookup); err != nil {
		return err
	}
	if err := applyOTelEnvOverrides(&cfg.Observability, lookup); err != nil {
		return err
	}
	return applyDatabaseSecret(cfg, lookup, readFile)
}

func applyCoreEnvOverrides(cfg *Config, lookup LookupFunc) error {
	if err := applyPortEnv(&cfg.Server.Port, lookup); err != nil {
		return err
	}
	if v, ok := nonEmpty(lookup, "DATABASE_URL"); ok {
		cfg.Database.ExplicitURL = v
	}
	if v, ok := nonEmpty(lookup, "DATABASE_HOST"); ok {
		cfg.Database.Host = v
	}
	if v, ok := nonEmpty(lookup, "DATABASE_PORT"); ok {
		p, err := parsePositiveInt("DATABASE_PORT", v)
		if err != nil {
			return err
		}
		cfg.Database.Port = p
	}
	if v, ok := nonEmpty(lookup, "DATABASE_NAME"); ok {
		cfg.Database.Name = v
	}
	if v, ok := nonEmpty(lookup, "DATABASE_USER"); ok {
		cfg.Database.User = v
	}
	if v, ok := nonEmpty(lookup, "DATABASE_SSL_MODE"); ok {
		cfg.Database.SSLMode = v
	} else if v, ok := nonEmpty(lookup, "DATABASE_SSLMODE"); ok {
		cfg.Database.SSLMode = v
	}
	if v, ok := nonEmpty(lookup, "DATABASE_MAX_CONNECTIONS"); ok {
		p, err := parsePositiveInt("DATABASE_MAX_CONNECTIONS", v)
		if err != nil {
			return err
		}
		cfg.Database.MaxConnections = int32(p)
	}
	if v, ok := nonEmpty(lookup, "NATS_URL"); ok {
		cfg.NATS.URL = v
	}
	if v, ok := nonEmpty(lookup, "JWKS_URL"); ok {
		cfg.Auth.JWKSURL = v
	}
	if v, ok := nonEmpty(lookup, "JWT_ISSUER"); ok {
		cfg.Auth.Issuer = v
	}
	if v, ok := nonEmpty(lookup, "JWT_AUDIENCE"); ok {
		cfg.Auth.Audience = v
	}
	if v, ok := nonEmpty(lookup, "MATERIALS_GRPC_ADDR"); ok {
		cfg.MaterialsGRPC.Address = v
	}
	if v, ok := nonEmpty(lookup, "MATERIALS_GRPC_TIMEOUT"); ok {
		d, err := time.ParseDuration(v)
		if err != nil {
			return fmt.Errorf("invalid MATERIALS_GRPC_TIMEOUT %q: %w", v, err)
		}
		cfg.MaterialsGRPC.Timeout = Duration(d)
	}
	if v, ok := nonEmpty(lookup, "LOG_LEVEL"); ok {
		cfg.Logging.Level = v
	}
	if v, ok := lookup("LOG_DIR"); ok {
		cfg.Logging.Dir = strings.TrimSpace(v)
	}
	return nil
}

func applyPortEnv(dst *int, lookup LookupFunc) error {
	if v, ok := nonEmpty(lookup, "PORT"); ok {
		p, err := parsePositiveInt("PORT", v)
		if err != nil {
			return err
		}
		*dst = p
		return nil
	}
	if v, ok := nonEmpty(lookup, "SERVER_PORT"); ok {
		p, err := parsePositiveInt("SERVER_PORT", v)
		if err != nil {
			return err
		}
		*dst = p
	}
	return nil
}

func applyOTelEnvOverrides(obs *ObservabilityConfig, lookup LookupFunc) error {
	if v, ok := nonEmpty(lookup, "OTEL_SERVICE_NAME"); ok {
		obs.ServiceName = v
	}
	if v, ok := lookup("OTEL_EXPORTER_OTLP_ENDPOINT"); ok {
		obs.OTLPEndpoint = strings.TrimSpace(v)
	}
	if v, ok := nonEmpty(lookup, "OTEL_TRACES_SAMPLER"); ok {
		obs.Sampler = v
	}
	if v, ok := nonEmpty(lookup, "OTEL_TRACES_SAMPLER_ARG"); ok {
		parsed, err := strconv.ParseFloat(v, 64)
		if err != nil {
			return fmt.Errorf("invalid OTEL_TRACES_SAMPLER_ARG %q: %w", v, err)
		}
		obs.SamplerArg = parsed
	}
	return nil
}

func applyDatabaseSecret(cfg *Config, lookup LookupFunc, readFile func(string) ([]byte, error)) error {
	if path, ok := nonEmpty(lookup, "DATABASE_PASSWORD_FILE"); ok {
		raw, err := readFile(path)
		if err != nil {
			return fmt.Errorf("read DATABASE_PASSWORD_FILE %q: %w", path, err)
		}
		cfg.Database.Password = strings.TrimRight(string(raw), "\r\n")
		return nil
	}
	if pw, ok := nonEmpty(lookup, "DATABASE_PASSWORD"); ok {
		cfg.Database.Password = pw
	}
	return nil
}

func nonEmpty(lookup LookupFunc, key string) (string, bool) {
	v, ok := lookup(key)
	if !ok {
		return "", false
	}
	v = strings.TrimSpace(v)
	return v, v != ""
}

func parsePositiveInt(name, raw string) (int, error) {
	v, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || v <= 0 {
		return 0, fmt.Errorf("%s must be a positive integer, got %q", name, raw)
	}
	return v, nil
}
