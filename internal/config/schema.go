package config

import (
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const redactedValue = "[REDACTED]"

// Duration wraps time.Duration so YAML accepts Go duration strings ("5s", "250ms").
type Duration time.Duration

// UnmarshalYAML parses a Go duration string from YAML.
func (d *Duration) UnmarshalYAML(unmarshal func(any) error) error {
	var raw string
	if err := unmarshal(&raw); err != nil {
		return err
	}
	parsed, err := time.ParseDuration(strings.TrimSpace(raw))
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

// String formats the duration using time.Duration's representation.
func (d Duration) String() string {
	return time.Duration(d).String()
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
	Port              int      `yaml:"port"`
	ReadHeaderTimeout Duration `yaml:"read_header_timeout"`
	ReadTimeout       Duration `yaml:"read_timeout"`
	WriteTimeout      Duration `yaml:"write_timeout"`
	IdleTimeout       Duration `yaml:"idle_timeout"`
	ShutdownTimeout   Duration `yaml:"shutdown_timeout"`
}

type DatabaseConfig struct {
	Host           string `yaml:"host"`
	Port           int    `yaml:"port"`
	Name           string `yaml:"name"`
	User           string `yaml:"user"`
	SSLMode        string `yaml:"ssl_mode"`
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
	Issuer                 string   `yaml:"issuer"`
	Audience               string   `yaml:"audience"`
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

// SlogLevel parses LoggingConfig.Level into a slog.Level.
func (l LoggingConfig) SlogLevel() (slog.Level, error) {
	switch strings.ToLower(strings.TrimSpace(l.Level)) {
	case "debug":
		return slog.LevelDebug, nil
	case "info":
		return slog.LevelInfo, nil
	case "warn", "warning":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	default:
		return slog.LevelInfo, fmt.Errorf("invalid logging.level %q (expected debug, info, warn, or error)", l.Level)
	}
}

type ObservabilityConfig struct {
	ServiceName  string  `yaml:"service_name"`
	OTLPEndpoint string  `yaml:"otlp_endpoint"`
	Sampler      string  `yaml:"sampler"`
	SamplerArg   float64 `yaml:"sampler_arg"`
}

// LogValue implements slog.LogValuer to guarantee secrets are never logged.
func (c Config) LogValue() slog.Value {
	return slog.GroupValue(
		slog.Group("server",
			slog.Int("port", c.Server.Port),
			slog.Duration("read_header_timeout", c.Server.ReadHeaderTimeout.Std()),
			slog.Duration("read_timeout", c.Server.ReadTimeout.Std()),
			slog.Duration("write_timeout", c.Server.WriteTimeout.Std()),
			slog.Duration("idle_timeout", c.Server.IdleTimeout.Std()),
			slog.Duration("shutdown_timeout", c.Server.ShutdownTimeout.Std()),
		),
		slog.Group("database",
			slog.String("host", c.Database.Host),
			slog.Int("port", c.Database.Port),
			slog.String("name", c.Database.Name),
			slog.String("user", c.Database.User),
			slog.String("ssl_mode", c.Database.SSLMode),
			slog.Int("max_connections", int(c.Database.MaxConnections)),
			slog.String("password", redactIfSet(c.Database.Password)),
			slog.String("url", redactIfSet(c.Database.ExplicitURL)),
		),
		slog.Group("nats",
			slog.String("url", c.NATS.URL),
			slog.String("commissions_stream", c.NATS.CommissionsStream),
			slog.String("smiths_stream", c.NATS.SmithsStream),
			slog.String("materials_stream", c.NATS.MaterialsStream),
			slog.String("dlq_stream", c.NATS.DLQStream),
		),
		slog.Group("auth",
			slog.String("jwks_url", c.Auth.JWKSURL),
			slog.String("issuer", c.Auth.Issuer),
			slog.String("audience", c.Auth.Audience),
		),
		slog.Group("materials_grpc",
			slog.String("address", c.MaterialsGRPC.Address),
			slog.Duration("timeout", c.MaterialsGRPC.Timeout.Std()),
		),
		slog.Group("logging",
			slog.String("level", c.Logging.Level),
			slog.String("dir", c.Logging.Dir),
		),
		slog.Group("observability",
			slog.String("service_name", c.Observability.ServiceName),
			slog.String("otlp_endpoint", formatOTLPEndpointForLog(c.Observability.OTLPEndpoint)),
			slog.String("sampler", c.Observability.Sampler),
			slog.Float64("sampler_arg", c.Observability.SamplerArg),
		),
	)
}

// String implements fmt.Stringer with all secret fields redacted.
func (c Config) String() string {
	return fmt.Sprintf(
		"Config{server.port=%d db=%s:%d/%s?sslmode=%s(max_conns=%d,password=%s,url=%s) nats=%s(%s) auth=%s(iss=%s,aud=%s) materials_grpc=%s(%s) log=%s(%s) obs=%s(otlp=%s,sampler=%s,arg=%g)}",
		c.Server.Port,
		c.Database.Host, c.Database.Port, c.Database.Name, c.Database.SSLMode, c.Database.MaxConnections,
		redactIfSet(c.Database.Password), redactIfSet(c.Database.ExplicitURL),
		c.NATS.URL, c.NATS.CommissionsStream,
		c.Auth.JWKSURL, c.Auth.Issuer, c.Auth.Audience,
		c.MaterialsGRPC.Address, c.MaterialsGRPC.Timeout,
		c.Logging.Level, c.Logging.Dir,
		c.Observability.ServiceName, formatOTLPEndpointForLog(c.Observability.OTLPEndpoint), c.Observability.Sampler, c.Observability.SamplerArg,
	)
}

func formatOTLPEndpointForLog(endpoint string) string {
	if strings.TrimSpace(endpoint) == "" {
		return "disabled"
	}
	return endpoint
}

func redactIfSet(v string) string {
	if strings.TrimSpace(v) == "" {
		return ""
	}
	return redactedValue
}
