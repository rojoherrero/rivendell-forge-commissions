package observability

import (
	"context"
	"strings"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
)

const (
	HeaderTraceparent = "traceparent"
	HeaderTracestate  = "tracestate"
)

func CaptureTraceContext(ctx context.Context) (traceparent, tracestate string) {
	carrier := propagation.MapCarrier{}
	otel.GetTextMapPropagator().Inject(ctx, carrier)
	return carrier[HeaderTraceparent], carrier[HeaderTracestate]
}

func ExtractTraceContext(ctx context.Context, traceparent, tracestate string) context.Context {
	tp := strings.TrimSpace(traceparent)
	ts := strings.TrimSpace(tracestate)
	if tp == "" && ts == "" {
		return ctx
	}
	carrier := propagation.MapCarrier{}
	if tp != "" {
		carrier[HeaderTraceparent] = tp
	}
	if ts != "" {
		carrier[HeaderTracestate] = ts
	}
	return otel.GetTextMapPropagator().Extract(ctx, carrier)
}

func InjectTraceHeaders(ctx context.Context, setHeader func(key, value string)) {
	tp, ts := CaptureTraceContext(ctx)
	if tp != "" {
		setHeader(HeaderTraceparent, tp)
	}
	if ts != "" {
		setHeader(HeaderTracestate, ts)
	}
}
