package telemetry

import (
	"context"
	"log/slog"
	"net/http"
	"testing"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

func TestEnabled(t *testing.T) {
	for _, test := range []struct {
		name string
		env  map[string]string
		want bool
	}{
		{"unconfigured", nil, false},
		{"endpoint", map[string]string{"OTEL_EXPORTER_OTLP_ENDPOINT": "http://collector:4318"}, true},
		{"traces endpoint", map[string]string{"OTEL_EXPORTER_OTLP_TRACES_ENDPOINT": "http://collector:4318/v1/traces"}, true},
		{"otlp exporter", map[string]string{"OTEL_TRACES_EXPORTER": "otlp"}, true},
		{"exporter list", map[string]string{"OTEL_TRACES_EXPORTER": "console, otlp"}, true},
		{"other exporter", map[string]string{"OTEL_TRACES_EXPORTER": "console"}, false},
		{"none", map[string]string{"OTEL_TRACES_EXPORTER": "none", "OTEL_EXPORTER_OTLP_ENDPOINT": "http://collector:4318"}, false},
		{"disabled", map[string]string{"OTEL_SDK_DISABLED": "true", "OTEL_EXPORTER_OTLP_ENDPOINT": "http://collector:4318"}, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			for _, name := range []string{"OTEL_SDK_DISABLED", "OTEL_TRACES_EXPORTER", "OTEL_EXPORTER_OTLP_ENDPOINT", "OTEL_EXPORTER_OTLP_TRACES_ENDPOINT"} {
				t.Setenv(name, test.env[name])
			}

			if got := Enabled(); got != test.want {
				t.Errorf("Enabled() = %v, want %v", got, test.want)
			}
		})
	}
}

func TestResource(t *testing.T) {
	t.Setenv("APP_ENV", "production")
	t.Setenv("OTEL_SERVICE_NAME", "")
	t.Setenv("OTEL_RESOURCE_ATTRIBUTES", "deployment.environment.name=staging,k8s.pod.name=posts-svc-abc")

	res, _ := Resource(context.Background(), "posts-svc")

	attributes := map[string]string{}
	for _, attribute := range res.Attributes() {
		attributes[string(attribute.Key)] = attribute.Value.String()
	}

	for key, want := range map[string]string{
		"service.name": "posts-svc",
		// OTEL_RESOURCE_ATTRIBUTES wins over APP_ENV
		"deployment.environment.name": "staging",
		"k8s.pod.name":                "posts-svc-abc",
		"telemetry.sdk.language":      "go",
	} {
		if attributes[key] != want {
			t.Errorf("%s: %q, want %q", key, attributes[key], want)
		}
	}

	if attributes["service.version"] == "" || attributes["service.instance.id"] == "" {
		t.Errorf("no version or instance: %v", attributes)
	}
}

func TestSetupDisabled(t *testing.T) {
	t.Setenv("OTEL_TRACES_EXPORTER", "none")
	t.Setenv("OTEL_PROPAGATORS", "")

	previous := otel.GetTextMapPropagator()
	t.Cleanup(func() { otel.SetTextMapPropagator(previous) })

	shutdown, err := Setup(context.Background(), "test-svc", slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}

	if err := shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}

	// Without exporting, the trace context of a caller still goes through
	header := http.Header{}
	header.Set("traceparent", "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01")

	span := trace.SpanContextFromContext(otel.GetTextMapPropagator().Extract(context.Background(), propagation.HeaderCarrier(header)))
	if span.TraceID().String() != "4bf92f3577b34da6a3ce929d0e0e4736" {
		t.Fatalf("traceparent not extracted: %v", span)
	}
}

func TestSetupUnsupportedProtocol(t *testing.T) {
	t.Setenv("OTEL_TRACES_EXPORTER", "otlp")
	t.Setenv("OTEL_EXPORTER_OTLP_PROTOCOL", "http/json")

	if _, err := Setup(context.Background(), "test-svc", slog.New(slog.DiscardHandler)); err == nil {
		t.Fatal("an unsupported protocol is an error")
	}
}

func TestServiceVersion(t *testing.T) {
	previous := Version
	t.Cleanup(func() { Version = previous })

	Version = "1.2.3"
	if got := ServiceVersion(); got != "1.2.3" {
		t.Fatalf("ServiceVersion() = %q", got)
	}
}

// The sampler is OTEL_TRACES_SAMPLER's: the SDK reads it when Setup passes none.
func TestSetupSamplerFromEnvironment(t *testing.T) {
	t.Setenv("OTEL_TRACES_EXPORTER", "otlp")
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "http://127.0.0.1:1")
	t.Setenv("OTEL_EXPORTER_OTLP_PROTOCOL", "http/protobuf")

	previous := otel.GetTracerProvider()
	t.Cleanup(func() { otel.SetTracerProvider(previous) })

	for sampler, sampled := range map[string]bool{"always_off": false, "always_on": true, "traceidratio": false} {
		t.Setenv("OTEL_TRACES_SAMPLER", sampler)
		t.Setenv("OTEL_TRACES_SAMPLER_ARG", "0")

		shutdown, err := Setup(context.Background(), "test-svc", slog.New(slog.DiscardHandler))
		if err != nil {
			t.Fatal(err)
		}

		_, span := otel.Tracer("test").Start(context.Background(), "root")
		if span.SpanContext().IsSampled() != sampled {
			t.Errorf("%s: sampled %v, want %v", sampler, span.SpanContext().IsSampled(), sampled)
		}

		span.End()

		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		_ = shutdown(ctx)
		cancel()
	}
}
