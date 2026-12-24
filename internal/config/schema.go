package config

import (
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"strconv"
	"time"
)

// Duration wraps time.Duration so YAML accepts Go duration strings ("5s", "250ms").
type Duration time.Duration

// UnmarshalYAML parses a Go duration string from YAML.
func (d *Duration) UnmarshalYAML(unmarshal func(any) error) error {
	var raw string
	if err := unmarshal(&raw); err != nil {
		return err
	}
	parsed, err := time.ParseDuration(raw)
	if err != nil {
		return fmt.Errorf("invalid duration %q: %w", raw, err)
	}
	*d = Duration(parsed)
	return nil
}

// Std converts Duration to time.Duration.
func (d Duration) Std() time.Duration {
	return time.Duration(d)
}

// Config is the fully resolved runtime configuration for rivendell-forge-commissions.
type Config struct {
	Server        ServerConfig        `yaml:"server"`
	Database      DatabaseConfig      `yaml:"database"`
	NATS          NATSConfig          `yaml:"nats"`
	Outbox        OutboxConfig        `yaml:"outbox"`
	Auth          AuthConfig          `yaml:"auth"`
	MaterialsGRPC MaterialsGRPCConfig `yaml:"materials_grpc"`
	Logging       LoggingConfig       `yaml:"logging"`
	Observability ObservabilityConfig `yaml:"observability"`
}

type ServerConfig struct {
	Port            int      `yaml:"port"`
	ReadTimeout     Duration `yaml:"read_timeout"`
	WriteTimeout    Duration `yaml:"write_timeout"`
	IdleTimeout     Duration `yaml:"idle_timeout"`
	ShutdownTimeout Duration `yaml:"shutdown_timeout"`
}

type DatabaseConfig struct {
	Host           string `yaml:"host"`
	Port           int    `yaml:"port"`
	Name           string `yaml:"name"`
	User           string `yaml:"user"`
	SSLMode        string `yaml:"sslmode"`
	MaxConnections int32  `yaml:"max_connections"`

	// Runtime-only fields populated exclusively from Layer 3/4 env/secret files (never YAML).
	Password    string `yaml:"-"`
	ExplicitURL string `yaml:"-"`
}

// ConnectionURL builds the PostgreSQL connection URI safely encoding credentials.
func (d DatabaseConfig) ConnectionURL() string {
	if d.ExplicitURL != "" {
		return d.ExplicitURL
	}
	u := &url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(d.User, d.Password),
		Host:   net.JoinHostPort(d.Host, strconv.Itoa(d.Port)),
		Path:   "/" + d.Name,
	}
	q := u.Query()
	if d.SSLMode != "" {
		q.Set("sslmode", d.SSLMode)
	}
	u.RawQuery = q.Encode()
	return u.String()
}

type NATSConfig struct {
	URL               string   `yaml:"url"`
	CommissionsStream string   `yaml:"commissions_stream"`
	SmithsStream      string   `yaml:"smiths_stream"`
	MaterialsStream   string   `yaml:"materials_stream"`
	DLQStream         string   `yaml:"dlq_stream"`
	SmithsConsumer    string   `yaml:"smiths_consumer"`
	MaterialsConsumer string   `yaml:"materials_consumer"`
	MaxDeliver        int      `yaml:"max_deliver"`
	NakDelay          Duration `yaml:"nak_delay"`
}

type OutboxConfig struct {
	PollInterval   Duration `yaml:"poll_interval"`
	BatchSize      int      `yaml:"batch_size"`
	PublishTimeout Duration `yaml:"publish_timeout"`
	BaseBackoff    Duration `yaml:"base_backoff"`
	MaxBackoff     Duration `yaml:"max_backoff"`
}

type AuthConfig struct {
	JWKSURL                string   `yaml:"jwks_url"`
	JWKSCacheTTL           Duration `yaml:"jwks_cache_ttl"`
	JWKSMinRefreshInterval Duration `yaml:"jwks_min_refresh_interval"`
	JWKSHTTPTimeout        Duration `yaml:"jwks_http_timeout"`
	JWTIssuer              string   `yaml:"jwt_issuer"`
	JWTAudience            string   `yaml:"jwt_audience"`
	JWTLeeway              Duration `yaml:"jwt_leeway"`
}

type MaterialsGRPCConfig struct {
	Address string   `yaml:"address"`
	Timeout Duration `yaml:"timeout"`
}

type LoggingConfig struct {
	Level string `yaml:"level"`
	Dir   string `yaml:"dir"`
}

type ObservabilityConfig struct {
	ServiceName  string  `yaml:"service_name"`
	OTLPEndpoint string  `yaml:"otlp_endpoint"`
	Sampler      string  `yaml:"sampler"`
	SamplerArg   float64 `yaml:"sampler_arg"`
}

// LogValue implements slog.LogValuer to guarantee secrets are never logged.
func (c Config) LogValue() slog.Value {
	otlpEndpoint := c.Observability.OTLPEndpoint
	if otlpEndpoint == "" {
		otlpEndpoint = "disabled"
	}
	return slog.GroupValue(
		slog.Int("server_port", c.Server.Port),
		slog.String("db_host", c.Database.Host),
		slog.Int("db_port", c.Database.Port),
		slog.String("db_name", c.Database.Name),
		slog.String("db_user", c.Database.User),
		slog.String("db_password", "[REDACTED]"),
		slog.String("nats_url", c.NATS.URL),
		slog.String("jwks_url", c.Auth.JWKSURL),
		slog.String("materials_grpc_address", c.MaterialsGRPC.Address),
		slog.String("log_level", c.Logging.Level),
		slog.String("log_dir", c.Logging.Dir),
		slog.String("otel_service_name", c.Observability.ServiceName),
		slog.String("otel_endpoint", otlpEndpoint),
		slog.String("otel_sampler", c.Observability.Sampler),
	)
}
