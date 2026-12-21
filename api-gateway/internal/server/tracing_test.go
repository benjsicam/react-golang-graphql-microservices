package server

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

const incoming = "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"

func recordSpans(t *testing.T) *tracetest.SpanRecorder {
	t.Helper()

	recorder := tracetest.NewSpanRecorder()
	previous, previousPropagator := otel.GetTracerProvider(), otel.GetTextMapPropagator()

	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder)))
	otel.SetTextMapPropagator(propagation.TraceContext{})

	t.Cleanup(func() {
		otel.SetTracerProvider(previous)
		otel.SetTextMapPropagator(previousPropagator)
	})

	return recorder
}

func traced(t *testing.T, trust bool, r *http.Request) []sdktrace.ReadOnlySpan {
	t.Helper()

	recorder := recordSpans(t)
	engine := router(Tracing(trust))
	engine.GET(LivenessPath, ok)
	serve(engine, r)

	return recorder.Ended()
}

func TestTracingStartsATraceAtTheEdge(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "/", nil)
	r.Header.Set("traceparent", incoming)

	spans := traced(t, false, r)
	if len(spans) != 1 {
		t.Fatalf("%d spans", len(spans))
	}

	// A client does not choose the trace
	if spans[0].Parent().IsValid() || spans[0].SpanContext().TraceID().String() == "4bf92f3577b34da6a3ce929d0e0e4736" {
		t.Fatalf("continued the client's trace: %v", spans[0].Parent())
	}
}

func TestTracingTrustsTheIncomingTraceWhenToldTo(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "/", nil)
	r.Header.Set("traceparent", incoming)

	spans := traced(t, true, r)
	if len(spans) != 1 || spans[0].SpanContext().TraceID().String() != "4bf92f3577b34da6a3ce929d0e0e4736" {
		t.Fatalf("did not continue the incoming trace: %v", spans)
	}
}

func TestTracingSkipsProbesAndWebSockets(t *testing.T) {
	if spans := traced(t, false, httptest.NewRequest(http.MethodGet, LivenessPath, nil)); len(spans) != 0 {
		t.Errorf("probe traced: %d spans", len(spans))
	}

	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.Header.Set("Upgrade", "websocket")

	if spans := traced(t, false, r); len(spans) != 0 {
		t.Errorf("WebSocket connection traced: %d spans", len(spans))
	}
}

func TestTracingRecordsTheRequestWithoutItsQuery(t *testing.T) {
	recorder := recordSpans(t)
	handler := router(Tracing(false), Common(slog.New(slog.DiscardHandler), TrustProxy("")))

	r := httptest.NewRequest(http.MethodGet, `/?query={me{email}}&variables={"password":"secret"}`, nil)
	r.Header.Set("X-Request-Id", "abc-123")
	r.Header.Set("X-Forwarded-For", "203.0.113.9")
	r.RemoteAddr = "192.0.2.1:1234"
	serve(handler, r)

	spans := recorder.Ended()
	if len(spans) != 1 {
		t.Fatalf("%d spans", len(spans))
	}

	attributes := map[string]string{}
	for _, attribute := range spans[0].Attributes() {
		attributes[string(attribute.Key)] = attribute.Value.String()
	}

	for key, want := range map[string]string{
		"url.query":  redacted,
		"request.id": "abc-123",
		// Without TRUST_PROXY, X-Forwarded-For is the client's word
		"client.address": "192.0.2.1",
	} {
		if attributes[key] != want {
			t.Errorf("%s: %q, want %q", key, attributes[key], want)
		}
	}
}
