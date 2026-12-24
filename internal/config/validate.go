package config

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
)

var validSamplers = map[string]struct{}{
	"always_on":                {},
	"always_off":               {},
	"traceidratio":             {},
	"parentbased_always_on":    {},
	"parentbased_always_off":   {},
	"parentbased_traceidratio": {},
}

func validate(cfg Config) error {
	if cfg.Server.Port < 1 || cfg.Server.Port > 65535 {
		return fmt.Errorf("server.port must be between 1 and 65535, got %d", cfg.Server.Port)
	}
	if cfg.Database.ExplicitURL == "" {
		if cfg.Database.Host == "" || cfg.Database.Name == "" || cfg.Database.User == "" {
			return errors.New("database.host, database.name, and database.user are required when DATABASE_URL is unset")
		}
		if cfg.Database.Port < 1 || cfg.Database.Port > 65535 {
			return fmt.Errorf("database.port must be between 1 and 65535, got %d", cfg.Database.Port)
		}
		if cfg.Database.Password == "" {
			return errors.New("database password is required (set DATABASE_PASSWORD_FILE, DATABASE_PASSWORD, or DATABASE_URL)")
		}
	}
	if cfg.Database.MaxConnections <= 0 {
		return fmt.Errorf("database.max_connections must be > 0, got %d", cfg.Database.MaxConnections)
	}
	if strings.TrimSpace(cfg.NATS.URL) == "" {
		return errors.New("nats.url is required")
	}
	if cfg.NATS.CommissionsStream == "" || cfg.NATS.SmithsStream == "" || cfg.NATS.MaterialsStream == "" || cfg.NATS.DLQStream == "" {
		return errors.New("all NATS stream names are required")
	}
	if cfg.NATS.MaxDeliver <= 0 {
		return fmt.Errorf("nats.max_deliver must be > 0, got %d", cfg.NATS.MaxDeliver)
	}
	if cfg.Outbox.BatchSize <= 0 || cfg.Outbox.PollInterval.Std() <= 0 {
		return errors.New("outbox.batch_size and outbox.poll_interval must be > 0")
	}
	if err := validateHTTPURL("auth.jwks_url", cfg.Auth.JWKSURL); err != nil {
		return err
	}
	if strings.TrimSpace(cfg.MaterialsGRPC.Address) == "" {
		return errors.New("materials_grpc.address is required")
	}
	if cfg.MaterialsGRPC.Timeout.Std() <= 0 {
		return errors.New("materials_grpc.timeout must be > 0")
	}
	return validateObservability(cfg.Observability)
}

func validateObservability(obs ObservabilityConfig) error {
	if strings.TrimSpace(obs.ServiceName) == "" {
		return errors.New("observability.service_name is required")
	}
	if obs.OTLPEndpoint != "" {
		if err := validateHTTPURL("observability.otlp_endpoint", obs.OTLPEndpoint); err != nil {
			return err
		}
	}
	if _, ok := validSamplers[obs.Sampler]; !ok {
		return fmt.Errorf("unsupported observability.sampler %q", obs.Sampler)
	}
	if obs.SamplerArg < 0 || obs.SamplerArg > 1 {
		return fmt.Errorf("observability.sampler_arg must be in [0.0, 1.0], got %v", obs.SamplerArg)
	}
	return nil
}

func validateHTTPURL(field, raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("%s must be a valid http:// or https:// URL, got %q", field, raw)
	}
	return nil
}
