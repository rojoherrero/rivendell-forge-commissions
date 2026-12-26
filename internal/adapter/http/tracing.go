package http

import (
	stdhttp "net/http"
	"strings"

	"github.com/rojoherrero/rivendell-forge-commissions/internal/app"
	"github.com/rojoherrero/rivendell-forge-commissions/internal/observability"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

func isTracingExcludedPath(path string) bool {
	return path == "/healthz" || path == "/readyz"
}

func withTracing(next stdhttp.Handler) stdhttp.Handler {
	return stdhttp.HandlerFunc(func(w stdhttp.ResponseWriter, r *stdhttp.Request) {
		if isTracingExcludedPath(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}

		extractedCtx := otel.GetTextMapPropagator().Extract(r.Context(), propagation.HeaderCarrier(r.Header))
		reqID := app.CorrelationIDFromContext(extractedCtx)

		attrs := []attribute.KeyValue{
			attribute.String("http.request.method", r.Method),
			attribute.String("url.path", r.URL.Path),
		}
		if reqID != "" {
			attrs = append(attrs, attribute.String("forge.request_id", reqID))
		}

		spanCtx, span := otel.Tracer(observability.TracerName).Start(
			extractedCtx,
			r.Method+" "+r.URL.Path,
			trace.WithSpanKind(trace.SpanKindServer),
			trace.WithAttributes(attrs...),
		)
		defer span.End()

		rec := &statusRecorder{ResponseWriter: w, status: stdhttp.StatusOK}
		reqWithSpan := r.WithContext(spanCtx)
		next.ServeHTTP(rec, reqWithSpan)

		if pattern := strings.TrimSpace(reqWithSpan.Pattern); pattern != "" {
			span.SetName(pattern)
			if route := routeFromPattern(pattern); route != "" {
				span.SetAttributes(attribute.String("http.route", route))
			}
		}

		span.SetAttributes(attribute.Int("http.response.status_code", rec.status))
		if rec.status >= stdhttp.StatusInternalServerError {
			span.SetStatus(codes.Error, stdhttp.StatusText(rec.status))
		}
	})
}

func routeFromPattern(pattern string) string {
	if _, route, ok := strings.Cut(pattern, " "); ok {
		return strings.TrimSpace(route)
	}
	return pattern
}
