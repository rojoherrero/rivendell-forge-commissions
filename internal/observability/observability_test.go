package observability

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rojoherrero/rivendell-forge-commissions/internal/config"
	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

func TestInitTracingAndLoggingNoOp(t *testing.T) {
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
}

func TestTracePropagationAndLogEnrichment(t *testing.T) {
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
	var buf bytes.Buffer
	base := slog.NewJSONHandler(&buf, nil)
	multi := NewMultiHandler(NewTraceLogHandler(base), &levelFilterHandler{next: base, minLevel: slog.LevelError})
	logger := slog.New(multi).With("component", "test")
	logger.InfoContext(extracted, "hello traced")

	if !strings.Contains(buf.String(), `"trace_id"`) || !strings.Contains(buf.String(), `"span_id"`) {
		t.Fatalf("expected trace_id/span_id in log output, got %s", buf.String())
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
