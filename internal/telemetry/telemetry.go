// Package telemetry sets up OpenTelemetry tracing for a service: an SDK tracer provider that batches spans and exports
// them over OTLP, the W3C trace context and baggage propagators, and a resource that names the service, its version and
// its environment.
//
// It is configured by the standard OTEL_* variables
// (https://opentelemetry.io/docs/specs/otel/configuration/sdk-environment-variables/), among them:
//
//   - OTEL_EXPORTER_OTLP_ENDPOINT (or OTEL_EXPORTER_OTLP_TRACES_ENDPOINT): where to send the spans, usually an
//     OpenTelemetry Collector. Without it, and without OTEL_TRACES_EXPORTER=otlp, nothing is exported.
//   - OTEL_EXPORTER_OTLP_PROTOCOL: grpc or http/protobuf (the default).
//   - OTEL_TRACES_SAMPLER and OTEL_TRACES_SAMPLER_ARG: parentbased_always_on by default; parentbased_traceidratio
//     with a ratio to keep a share of the traces.
//   - OTEL_SERVICE_NAME and OTEL_RESOURCE_ATTRIBUTES: override the service's name and add or override attributes,
//     such as deployment.environment.name or k8s.pod.name.
//   - OTEL_PROPAGATORS: tracecontext,baggage by default.
//   - OTEL_SDK_DISABLED=true, or OTEL_TRACES_EXPORTER=none: no tracing.
//
// Context still propagates when nothing is exported, so that a service that does not trace passes on the trace of a
// caller that does.
package telemetry

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/extra/redisotel/v9"
	"github.com/redis/go-redis/v9"
	"go.opentelemetry.io/contrib/propagators/autoprop"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.45.0"
	"go.opentelemetry.io/otel/trace"

	"github.com/benjsicam/react-golang-graphql-microservices/internal/env"
	"github.com/benjsicam/react-golang-graphql-microservices/internal/logging"
)

// Version is the version of the service, set at build time (-ldflags "-X ...telemetry.Version=<version>"). When it is
// not set, it is the commit the binary was built from, if Go recorded one, or "unknown".
var Version = ""

// ScopeName is the instrumentation scope of the spans this module starts itself.
const ScopeName = "github.com/benjsicam/react-golang-graphql-microservices"

// Tracer is the tracer of the spans this module starts itself.
func Tracer() trace.Tracer {
	return otel.Tracer(ScopeName)
}

// Shutdown flushes the spans not yet exported and stops the exporter.
type Shutdown func(ctx context.Context) error

// Setup sets the global tracer provider and propagators of a service. Call the Shutdown it returns before the process
// exits, with a deadline, so that the last spans are not lost. When tracing is disabled, the tracer provider is a
// no-op and Shutdown does nothing. An error leaves the no-op tracer provider in place: the service should run without
// tracing rather than not at all.
func Setup(ctx context.Context, service string, logger *slog.Logger) (Shutdown, error) {
	otel.SetTextMapPropagator(autoprop.NewTextMapPropagator())
	otel.SetErrorHandler(otel.ErrorHandlerFunc(func(err error) {
		logger.Warn("OpenTelemetry error", logging.Err(err))
	}))

	if !Enabled() {
		return func(context.Context) error { return nil }, nil
	}

	exporter, err := newExporter(ctx)
	if err != nil {
		return func(context.Context) error { return nil }, fmt.Errorf("creating the span exporter: %w", err)
	}

	res, err := Resource(ctx, service)
	if err != nil {
		// A resource that misses some attributes is still worth exporting with
		logger.Warn("OpenTelemetry resource incomplete", logging.Err(err))
	}

	// The sampler is OTEL_TRACES_SAMPLER's (parentbased_always_on by default), and the batching OTEL_BSP_*'s
	provider := sdktrace.NewTracerProvider(
		sdktrace.WithBatcher(exporter),
		sdktrace.WithResource(res),
	)

	otel.SetTracerProvider(provider)

	logger.Info("Tracing enabled", "exporter", "otlp", "protocol", protocol())

	return provider.Shutdown, nil
}

// ShutdownTimeout is how long Start's stop function waits for the last spans to be exported.
const ShutdownTimeout = 5 * time.Second

// Start sets up tracing (see Setup), logging rather than returning an error, and returns the function to call before
// the process exits, which flushes the last spans. logging.Fatal calls it too.
func Start(ctx context.Context, service string, logger *slog.Logger) (stop func()) {
	shutdown, err := Setup(ctx, service, logger)
	if err != nil {
		logger.Error("Tracing disabled", logging.Err(err))
	}

	stop = func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), ShutdownTimeout)
		defer cancel()

		if err := shutdown(ctx); err != nil {
			logger.Warn("Spans not flushed", logging.Err(err))
		}
	}

	// A failure to start exits without running deferred calls: flush the spans of the failed startup first
	logging.BeforeFatalExit(stop)

	return stop
}

// Enabled is whether spans are exported: unless OTEL_SDK_DISABLED is true, when OTEL_TRACES_EXPORTER lists otlp, or is
// unset and an OTLP endpoint is configured. Unlike the specification's default (otlp to localhost), an unconfigured
// service exports nothing, so that tests and local runs without a collector do not keep failing to export.
func Enabled() bool {
	if env.Bool("OTEL_SDK_DISABLED", false) {
		return false
	}

	exporters := strings.ToLower(env.String("OTEL_TRACES_EXPORTER", ""))
	if exporters == "" {
		return env.String("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", "") != "" || env.String("OTEL_EXPORTER_OTLP_ENDPOINT", "") != ""
	}

	// A comma-separated list: otlp is the only exporter this service has, and the others (none, console) are ignored
	for _, exporter := range strings.Split(exporters, ",") {
		if strings.TrimSpace(exporter) == "otlp" {
			return true
		}
	}

	return false
}

// protocol is the OTLP protocol of the traces: OTEL_EXPORTER_OTLP_TRACES_PROTOCOL, OTEL_EXPORTER_OTLP_PROTOCOL or
// http/protobuf.
func protocol() string {
	return env.String("OTEL_EXPORTER_OTLP_TRACES_PROTOCOL", env.String("OTEL_EXPORTER_OTLP_PROTOCOL", "http/protobuf"))
}

// newExporter is the OTLP exporter of the protocol. Each reads its endpoint, headers, timeout, compression and TLS
// settings from the OTEL_EXPORTER_OTLP_* variables itself.
func newExporter(ctx context.Context) (sdktrace.SpanExporter, error) {
	switch p := protocol(); p {
	case "grpc":
		return otlptracegrpc.New(ctx)
	case "http/protobuf":
		return otlptracehttp.New(ctx)
	default:
		return nil, fmt.Errorf("unsupported OTLP protocol %q (grpc or http/protobuf)", p)
	}
}

// Resource describes the service: its name, version, instance and environment (APP_ENV), the SDK, the host and the
// process, then what OTEL_SERVICE_NAME and OTEL_RESOURCE_ATTRIBUTES say, which win.
func Resource(ctx context.Context, service string) (*resource.Resource, error) {
	attributes := []resource.Option{
		resource.WithSchemaURL(semconv.SchemaURL),
		resource.WithAttributes(
			semconv.ServiceName(service),
			semconv.ServiceVersion(ServiceVersion()),
			semconv.ServiceInstanceID(uuid.NewString()),
		),
	}

	if appEnv := env.AppEnv(); appEnv != "" {
		attributes = append(attributes, resource.WithAttributes(semconv.DeploymentEnvironmentNameKey.String(appEnv)))
	}

	attributes = append(attributes,
		resource.WithTelemetrySDK(),
		resource.WithHost(),
		resource.WithProcessRuntimeName(),
		resource.WithProcessRuntimeVersion(),
		resource.WithProcessPID(),
		// Last, so that the environment overrides the defaults above
		resource.WithFromEnv(),
	)

	res, err := resource.New(ctx, attributes...)
	if errors.Is(err, resource.ErrPartialResource) || errors.Is(err, resource.ErrSchemaURLConflict) {
		return res, err
	}

	if err != nil {
		return resource.Empty(), err
	}

	return res, nil
}

// ServiceVersion is Version, or else the commit the binary was built from (with -dirty when it had changes), or
// "unknown".
func ServiceVersion() string {
	if Version != "" {
		return Version
	}

	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "unknown"
	}

	revision, modified := "", false

	for _, setting := range info.Settings {
		switch setting.Key {
		case "vcs.revision":
			revision = setting.Value
		case "vcs.modified":
			modified = setting.Value == "true"
		}
	}

	if revision == "" {
		if info.Main.Version != "" && info.Main.Version != "(devel)" {
			return info.Main.Version
		}

		return "unknown"
	}

	if modified {
		revision += "-dirty"
	}

	return revision
}

// InstrumentRedis traces the commands of a Redis client, as spans of the trace of the request that sends them. Only
// the commands' names are recorded, never their arguments: the keys and values hold tokens and personal data.
func InstrumentRedis(client redis.UniversalClient) error {
	return redisotel.InstrumentTracing(client,
		redisotel.WithDBStatement(false),
		redisotel.WithCallerEnabled(false),
		// Connections are dialed by the pool, outside any request
		redisotel.WithDialFilter(true),
	)
}

// Untraced is a context whose spans are not sampled, under the parent-based samplers (the default): for the work that
// runs every second or so whatever users do, such as reading the search feeds, whose spans would drown the traces that
// matter. Its parent is a span context that no span recorded, with ids of its own so that it is valid.
func Untraced(ctx context.Context) context.Context {
	var (
		traceID trace.TraceID
		spanID  trace.SpanID
	)

	_, _ = rand.Read(traceID[:])
	_, _ = rand.Read(spanID[:])

	return trace.ContextWithSpanContext(ctx, trace.NewSpanContext(trace.SpanContextConfig{TraceID: traceID, SpanID: spanID}))
}
