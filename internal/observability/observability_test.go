package observability

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rojoherrero/rivendell-forge-commissions/internal/config"
	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

type failingSlogHandler struct {
	enabled bool
	err     error
}

func (h failingSlogHandler) Enabled(context.Context, slog.Level) bool { return h.enabled }
func (h failingSlogHandler) Handle(context.Context, slog.Record) error {
	return h.err
}
func (h failingSlogHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h failingSlogHandler) WithGroup(string) slog.Handler      { return h }

func TestInitTracingAndLoggingNoOpAndErrors(t *testing.T) {
	cfg := config.ObservabilityConfig{
		ServiceName: "rivendell-forge-commissions",
		Sampler:     "parentbased_always_on",
		SamplerArg:  1.0,
	}
	shutdownTrace, err := InitTracing(context.Background(), cfg)
	if err != nil {
		t.Fatalf("InitTracing noop: %v", err)
	}
	if err := shutdownTrace(context.Background()); err != nil {
		t.Fatalf("shutdown noop trace: %v", err)
	}

	h, shutdownLog, err := InitLogging(context.Background(), cfg, slog.LevelInfo)
	if err != nil || h != nil {
		t.Fatalf("expected nil handler in noop mode, got h=%v err=%v", h, err)
	}
	if err := shutdownLog(context.Background()); err != nil {
		t.Fatalf("shutdown noop log: %v", err)
	}

	// Error paths for bad endpoint / bad sampler
	badURL := cfg
	badURL.OTLPEndpoint = "not-a-url"
	if _, err := InitTracing(context.Background(), badURL); err == nil {
		t.Fatal("expected InitTracing error for invalid OTLP endpoint")
	}
	if _, _, err := InitLogging(context.Background(), badURL, slog.LevelInfo); err == nil {
		t.Fatal("expected InitLogging error for invalid OTLP endpoint")
	}
	badSampler := cfg
	badSampler.OTLPEndpoint = "http://127.0.0.1:4318"
	badSampler.Sampler = "invalid_sampler"
	if _, err := InitTracing(context.Background(), badSampler); err == nil {
		t.Fatal("expected InitTracing error for invalid sampler")
	}
}

func TestTracePropagationAndLogHandlers(t *testing.T) {
	tp := sdktrace.NewTracerProvider(sdktrace.WithSampler(sdktrace.AlwaysSample()))
	defer func() { _ = tp.Shutdown(context.Background()) }()
	otel.SetTracerProvider(tp)
	_, _ = InitTracing(context.Background(), config.ObservabilityConfig{ServiceName: "test", Sampler: "always_on"})
	otel.SetTracerProvider(tp)

	ctx, span := tp.Tracer("test").Start(context.Background(), "op")
	defer span.End()

	headers := map[string]string{}
	InjectTraceHeaders(ctx, func(k, v string) { headers[k] = v })
	if headers[HeaderTraceparent] == "" {
		t.Fatal("expected traceparent header")
	}

	extracted := ExtractTraceContext(context.Background(), headers[HeaderTraceparent], "k=v")
	headers2 := map[string]string{}
	InjectTraceHeaders(extracted, func(k, v string) { headers2[k] = v })
	if headers2[HeaderTracestate] != "k=v" {
		t.Fatalf("expected tracestate k=v injected, got %q", headers2[HeaderTracestate])
	}
	var buf bytes.Buffer
	base := slog.NewJSONHandler(&buf, nil)
	multi := NewMultiHandler(NewTraceLogHandler(base), &levelFilterHandler{next: base, minLevel: slog.LevelError})
	logger := slog.New(multi).With("component", "test").WithGroup("grp")
	logger.InfoContext(extracted, "hello traced")

	if !strings.Contains(buf.String(), `"trace_id"`) || !strings.Contains(buf.String(), `"span_id"`) {
		t.Fatalf("expected trace_id/span_id in log output, got %s", buf.String())
	}

	// Single handler unwrap & MultiHandler Enabled(false) + error joining
	if single := NewMultiHandler(nil, base); single != base {
		t.Fatal("expected NewMultiHandler to unwrap single non-nil handler")
	}
	disabledMulti := NewMultiHandler(failingSlogHandler{enabled: false}, failingSlogHandler{enabled: false})
	if disabledMulti.Enabled(context.Background(), slog.LevelInfo) {
		t.Fatal("expected Enabled=false when all handlers are disabled")
	}
	errMulti := NewMultiHandler(failingSlogHandler{enabled: true, err: errors.New("e1")}, failingSlogHandler{enabled: true, err: errors.New("e2")})
	if err := errMulti.Handle(context.Background(), slog.NewRecord(time.Now(), slog.LevelError, "msg", 0)); err == nil {
		t.Fatal("expected joined error from MultiHandler.Handle")
	}

	// levelFilterHandler Handle drops record below minLevel and forwards WithAttrs/WithGroup
	lf := &levelFilterHandler{next: base, minLevel: slog.LevelError}
	if err := lf.WithAttrs([]slog.Attr{slog.String("k", "v")}).WithGroup("g").Handle(context.Background(), slog.NewRecord(time.Now(), slog.LevelInfo, "dropped", 0)); err != nil {
		t.Fatalf("unexpected error dropping below-level record: %v", err)
	}
}

func TestBuildSamplerAndEndpoints(t *testing.T) {
	for _, name := range []string{"always_on", "always_off", "traceidratio", "parentbased_always_on", "parentbased_always_off", "parentbased_traceidratio"} {
		if _, err := BuildSampler(name, 0.5); err != nil {
			t.Fatalf("BuildSampler(%s): %v", name, err)
		}
	}
	if _, err := BuildSampler("bogus", 1); err == nil {
		t.Fatal("expected error for bogus sampler")
	}
	u, err := tracesEndpointURL("http://otel-lgtm:4318")
	if err != nil || u != "http://otel-lgtm:4318/v1/traces" {
		t.Fatalf("unexpected traces url %q err=%v", u, err)
	}
	lu, err := logsEndpointURL("http://otel-lgtm:4318/v1/logs")
	if err != nil || lu != "http://otel-lgtm:4318/v1/logs" {
		t.Fatalf("unexpected logs url %q err=%v", lu, err)
	}
	if _, err := tracesEndpointURL("not-a-url"); err == nil {
		t.Fatal("expected error for invalid endpoint")
	}
	if _, err := tracesEndpointURL("://bad"); err == nil {
		t.Fatal("expected parse error for malformed URL")
	}
}

func TestInitTracingAndLoggingEnabledAgainstMockOTLP(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	cfg := config.ObservabilityConfig{
		ServiceName:  "rivendell-forge-commissions",
		OTLPEndpoint: srv.URL,
		Sampler:      "always_on",
		SamplerArg:   1.0,
	}
	shutdownTrace, err := InitTracing(context.Background(), cfg)
	if err != nil {
		t.Fatalf("InitTracing enabled: %v", err)
	}
	defer func() { _ = shutdownTrace(context.Background()) }()

	h, shutdownLog, err := InitLogging(context.Background(), cfg, slog.LevelWarn)
	if err != nil || h == nil {
		t.Fatalf("InitLogging enabled: h=%v err=%v", h, err)
	}
	defer func() { _ = shutdownLog(context.Background()) }()

	logger := slog.New(NewMultiHandler(NewTraceLogHandler(h).WithGroup("g"), h.WithGroup("g2")))
	logger.Info("filtered below warn")
	logger.Warn("emitted at warn")
}
