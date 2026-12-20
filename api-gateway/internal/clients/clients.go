// Package clients connects the gateway to the microservices over gRPC: every call is a span of the request's trace,
// and carries the trace context (W3C traceparent), the request's id in its metadata, and a deadline.
package clients

import (
	"context"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc/filters"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/metadata"

	"github.com/benjsicam/react-golang-graphql-microservices/api-gateway/internal/config"
	"github.com/benjsicam/react-golang-graphql-microservices/gen/proto/commentpb"
	"github.com/benjsicam/react-golang-graphql-microservices/gen/proto/mailerpb"
	"github.com/benjsicam/react-golang-graphql-microservices/gen/proto/postpb"
	"github.com/benjsicam/react-golang-graphql-microservices/gen/proto/searchpb"
	"github.com/benjsicam/react-golang-graphql-microservices/gen/proto/userpb"
	"github.com/benjsicam/react-golang-graphql-microservices/internal/requestid"
)

// UserKey is the metadata key that carries the id of the user making a change, for the microservices to check
// ownership.
const UserKey = "user"

// Clients are the gRPC clients of the microservices.
type Clients struct {
	Users    userpb.UsersServiceClient
	Posts    postpb.PostsServiceClient
	Comments commentpb.CommentsServiceClient
	Mailer   mailerpb.MailerServiceClient
	Search   searchpb.SearchServiceClient
	// The health service of each backend, by name, for the readiness probe
	Health map[string]healthpb.HealthClient

	conns []*grpc.ClientConn
}

// Dial connects to the microservices. Connections are made lazily: a backend that is down fails its calls, not the
// gateway's startup.
func Dial(cfg *config.Config) (*Clients, error) {
	clients := &Clients{Health: map[string]healthpb.HealthClient{}}

	backends := []struct {
		name, target string
		set          func(*grpc.ClientConn)
		// Whether the gateway is ready only when the backend is: not search-svc, so that an OpenSearch outage fails
		// searches only, rather than taking every gateway out of service
		required bool
	}{
		{"users", cfg.UsersURL, func(c *grpc.ClientConn) { clients.Users = userpb.NewUsersServiceClient(c) }, true},
		{"posts", cfg.PostsURL, func(c *grpc.ClientConn) { clients.Posts = postpb.NewPostsServiceClient(c) }, true},
		{"comments", cfg.CommentsURL, func(c *grpc.ClientConn) { clients.Comments = commentpb.NewCommentsServiceClient(c) }, true},
		{"mailer", cfg.MailerURL, func(c *grpc.ClientConn) { clients.Mailer = mailerpb.NewMailerServiceClient(c) }, true},
		{"search", cfg.SearchURL, func(c *grpc.ClientConn) { clients.Search = searchpb.NewSearchServiceClient(c) }, false},
	}

	for _, backend := range backends {
		target := backend.target
		if target == "" {
			target = "localhost:50051"
		}

		conn, err := grpc.NewClient(target,
			grpc.WithTransportCredentials(insecure.NewCredentials()),
			// The readiness probe's health checks are not traced
			grpc.WithStatsHandler(otelgrpc.NewClientHandler(otelgrpc.WithFilter(filters.Not(filters.HealthCheck())))),
			grpc.WithChainUnaryInterceptor(RequestIDInterceptor, DeadlineInterceptor(cfg.GRPCTimeout)),
		)
		if err != nil {
			clients.Close()

			return nil, err
		}

		clients.conns = append(clients.conns, conn)
		backend.set(conn)

		if backend.target != "" && backend.required {
			clients.Health[backend.name] = healthpb.NewHealthClient(conn)
		}
	}

	return clients, nil
}

// Close closes the connections.
func (c *Clients) Close() {
	for _, conn := range c.conns {
		_ = conn.Close()
	}
}

// RequestIDInterceptor sends the id of the request being handled in each call's metadata, so that the microservice
// logs it too.
func RequestIDInterceptor(ctx context.Context, method string, req, reply any, cc *grpc.ClientConn, invoker grpc.UnaryInvoker, opts ...grpc.CallOption) error {
	if id := requestid.Get(ctx); id != "" {
		ctx = metadata.AppendToOutgoingContext(ctx, requestid.Key, id)
	}

	return invoker(ctx, method, req, reply, cc, opts...)
}

// DeadlineInterceptor gives each call a deadline, so that a microservice that hangs fails the request with
// DEADLINE_EXCEEDED (logged, and masked for the client) instead of keeping it open.
func DeadlineInterceptor(timeout time.Duration) grpc.UnaryClientInterceptor {
	return func(ctx context.Context, method string, req, reply any, cc *grpc.ClientConn, invoker grpc.UnaryInvoker, opts ...grpc.CallOption) error {
		if _, ok := ctx.Deadline(); !ok {
			var cancel context.CancelFunc

			ctx, cancel = context.WithTimeout(ctx, timeout)
			defer cancel()
		}

		return invoker(ctx, method, req, reply, cc, opts...)
	}
}

// AsUser returns a context whose calls tell the microservice which user makes the change.
func AsUser(ctx context.Context, userID string) context.Context {
	return metadata.AppendToOutgoingContext(ctx, UserKey, userID)
}
