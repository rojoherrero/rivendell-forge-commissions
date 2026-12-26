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
	if err := validateServer(cfg.Server); err != nil {
		return err
	}
	if err := validateDatabase(cfg.Database); err != nil {
		return err
	}
	if err := validateNATS(cfg.NATS); err != nil {
		return err
	}
	if err := validateOutbox(cfg.Outbox); err != nil {
		return err
	}
	if err := validateAuth(cfg.Auth); err != nil {
		return err
	}
	if strings.TrimSpace(cfg.MaterialsGRPC.Address) == "" {
		return errors.New("materials_grpc.address is required")
	}
	if cfg.MaterialsGRPC.Timeout.Std() <= 0 {
		return errors.New("materials_grpc.timeout must be > 0")
	}
	if _, err := cfg.Logging.SlogLevel(); err != nil {
		return err
	}
	return validateObservability(cfg.Observability)
}

func validateServer(s ServerConfig) error {
	if s.Port < 1 || s.Port > 65535 {
		return fmt.Errorf("server.port must be between 1 and 65535, got %d", s.Port)
	}
	if s.ReadHeaderTimeout.Std() <= 0 {
		return errors.New("server.read_header_timeout must be > 0")
	}
	if s.ReadTimeout.Std() <= 0 {
		return errors.New("server.read_timeout must be > 0")
	}
	if s.WriteTimeout.Std() <= 0 {
		return errors.New("server.write_timeout must be > 0")
	}
	if s.IdleTimeout.Std() <= 0 {
		return errors.New("server.idle_timeout must be > 0")
	}
	if s.ShutdownTimeout.Std() <= 0 {
		return errors.New("server.shutdown_timeout must be > 0")
	}
	return nil
}

func validateDatabase(d DatabaseConfig) error {
	if d.ExplicitURL == "" {
		if d.Host == "" || d.Name == "" || d.User == "" {
			return errors.New("database.host, database.name, and database.user are required when DATABASE_URL is unset")
		}
		if d.Port < 1 || d.Port > 65535 {
			return fmt.Errorf("database.port must be between 1 and 65535, got %d", d.Port)
		}
		if d.Password == "" {
			return errors.New("database password is required (set DATABASE_PASSWORD_FILE, DATABASE_PASSWORD, or DATABASE_URL)")
		}
	}
	if d.MaxConnections <= 0 {
		return fmt.Errorf("database.max_connections must be > 0, got %d", d.MaxConnections)
	}
	return nil
}

func validateNATS(n NATSConfig) error {
	if strings.TrimSpace(n.URL) == "" {
		return errors.New("nats.url is required")
	}
	if n.CommissionsStream == "" || n.SmithsStream == "" || n.MaterialsStream == "" || n.DLQStream == "" {
		return errors.New("all NATS stream names are required")
	}
	if strings.TrimSpace(n.SmithsConsumer) == "" || strings.TrimSpace(n.MaterialsConsumer) == "" {
		return errors.New("nats.smiths_consumer and nats.materials_consumer are required")
	}
	if n.MaxDeliver <= 0 {
		return fmt.Errorf("nats.max_deliver must be > 0, got %d", n.MaxDeliver)
	}
	if n.NakDelay.Std() <= 0 {
		return errors.New("nats.nak_delay must be > 0")
	}
	return nil
}

func validateOutbox(o OutboxConfig) error {
	if o.BatchSize <= 0 || o.PollInterval.Std() <= 0 {
		return errors.New("outbox.batch_size and outbox.poll_interval must be > 0")
	}
	if o.PublishTimeout.Std() <= 0 {
		return errors.New("outbox.publish_timeout must be > 0")
	}
	if o.BaseBackoff.Std() <= 0 || o.MaxBackoff.Std() <= 0 {
		return errors.New("outbox.base_backoff and outbox.max_backoff must be > 0")
	}
	if o.MaxBackoff.Std() < o.BaseBackoff.Std() {
		return errors.New("outbox.max_backoff must be >= outbox.base_backoff")
	}
	return nil
}

func validateAuth(a AuthConfig) error {
	if err := validateHTTPURL("auth.jwks_url", a.JWKSURL); err != nil {
		return err
	}
	if a.JWKSCacheTTL.Std() <= 0 {
		return errors.New("auth.jwks_cache_ttl must be > 0")
	}
	if a.JWKSMinRefreshInterval.Std() <= 0 {
		return errors.New("auth.jwks_min_refresh_interval must be > 0")
	}
	if a.JWKSHTTPTimeout.Std() <= 0 {
		return errors.New("auth.jwks_http_timeout must be > 0")
	}
	if strings.TrimSpace(a.Issuer) == "" {
		return errors.New("auth.issuer is required")
	}
	if strings.TrimSpace(a.Audience) == "" {
		return errors.New("auth.audience is required")
	}
	if a.JWTLeeway.Std() < 0 {
		return errors.New("auth.jwt_leeway must be >= 0")
	}
	return nil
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
