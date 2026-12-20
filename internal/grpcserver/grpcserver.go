// Package grpcserver runs a service's gRPC server: each call is traced (continuing the caller's trace, from the W3C
// trace context in its metadata), runs with its request id, and is logged with its method, status and duration, and
// every error is answered with a gRPC status (see rpcerr).
package grpcserver

import (
	"context"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc/filters"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/metadata"

	"github.com/benjsicam/react-golang-graphql-microservices/gen/proto/searchpb"
	"github.com/benjsicam/react-golang-graphql-microservices/internal/logging"
	"github.com/benjsicam/react-golang-graphql-microservices/internal/requestid"
	"github.com/benjsicam/react-golang-graphql-microservices/internal/rpcerr"
)

// UserKey is the metadata key that carries the id of the user making a change, for the services to check ownership.
const UserKey = "user"

// Traced is whether a call is traced, on both of its ends: neither health checks, which the probes make every few
// seconds, nor the reads of the search feeds, which search-svc makes every second.
var Traced = filters.Not(filters.Any(filters.HealthCheck(), filters.FullMethodName(searchpb.SearchFeedService_ListChanges_FullMethodName)))

// New is a gRPC server whose calls are traced, and logged with logger.
func New(logger *slog.Logger) *grpc.Server {
	return grpc.NewServer(
		// Outermost, so that the span covers the interceptors and they log with its ids
		grpc.StatsHandler(otelgrpc.NewServerHandler(otelgrpc.WithFilter(Traced))),
		grpc.ChainUnaryInterceptor(unaryInterceptor(logger)),
		grpc.ChainStreamInterceptor(streamInterceptor(logger)),
	)
}

// User is the id of the user making a change, from the call's metadata, or "".
func User(ctx context.Context) string {
	if values := metadata.ValueFromIncomingContext(ctx, UserKey); len(values) > 0 {
		return values[0]
	}

	return ""
}

// Serve serves on GRPC_HOST:GRPC_PORT until SIGTERM or SIGINT, then stops taking calls, lets the calls in flight
// finish (for up to 20 seconds) and returns.
func Serve(server *grpc.Server, address string, logger *slog.Logger) error {
	listener, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", address)
	if err != nil {
		return err
	}

	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGTERM, syscall.SIGINT)

	errs := make(chan error, 1)

	go func() { errs <- server.Serve(listener) }()

	logger.Info("gRPC server listening", "address", listener.Addr().String())

	select {
	case err := <-errs:
		return err
	case received := <-signals:
		logger.Info("Shutting down", "signal", received.String())
	}

	stopped := make(chan struct{})

	go func() {
		server.GracefulStop()
		close(stopped)
	}()

	select {
	case <-stopped:
	case <-time.After(20 * time.Second):
		server.Stop()
	}

	return nil
}

// Address is GRPC_HOST:GRPC_PORT.
func Address(host, port string) string {
	return net.JoinHostPort(host, port)
}

func withRequestID(ctx context.Context) context.Context {
	id := ""
	if values := metadata.ValueFromIncomingContext(ctx, requestid.Key); len(values) > 0 {
		id = values[0]
	}

	id = requestid.From(id)
	trace.SpanFromContext(ctx).SetAttributes(attribute.String(requestid.SpanAttribute, id))

	return requestid.With(ctx, id)
}

func unaryInterceptor(logger *slog.Logger) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, request any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (response any, err error) {
		ctx = withRequestID(ctx)
		start := time.Now()

		defer func() {
			if recovered := recover(); recovered != nil {
				logger.ErrorContext(ctx, "RPC panicked", "panic", recovered, "stack", string(debug.Stack()))
				err = rpcerr.New(codes.Internal, rpcerr.InternalError)
			}

			err = logCall(ctx, logger, info.FullMethod, start, err)
		}()

		return handler(ctx, request)
	}
}

func streamInterceptor(logger *slog.Logger) grpc.StreamServerInterceptor {
	return func(server any, stream grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
		ctx := withRequestID(stream.Context())

		return logCall(ctx, logger, info.FullMethod, time.Now(), handler(server, &contextStream{stream, ctx}))
	}
}

// Logs a call, and turns its error into the one the caller gets: the caller's mistakes are logged as warnings with
// the reason, anything else as an error with the original error (the cause of an error the service already turned
// into a status, such as UNAVAILABLE). Requests and responses are never logged, since they hold personal data.
func logCall(ctx context.Context, logger *slog.Logger, method string, start time.Time, err error) error {
	duration := time.Since(start).Milliseconds()

	if err == nil {
		// Probes call the health check every few seconds, and search-svc reads its feed every second
		level := slog.LevelInfo
		if strings.HasPrefix(method, "/"+healthpb.Health_ServiceDesc.ServiceName+"/") || method == searchpb.SearchFeedService_ListChanges_FullMethodName {
			level = slog.LevelDebug
		}

		logger.Log(ctx, level, "RPC completed", "rpc", method, "code", codes.OK.String(), "durationMs", duration)

		return nil
	}

	answer := rpcerr.From(err)
	fields := []any{"rpc", method, "code", answer.Code.String(), "durationMs", duration}

	if rpcerr.ClientErrors[answer.Code] {
		logger.WarnContext(ctx, "RPC failed", append(fields, "reason", answer.Message)...)
	} else {
		original := err
		if answer.Cause != nil {
			original = answer.Cause
		}

		logger.ErrorContext(ctx, "RPC failed", append(fields, logging.Err(original))...)
	}

	return answer
}

type contextStream struct {
	grpc.ServerStream
	ctx context.Context
}

func (s *contextStream) Context() context.Context { return s.ctx }
