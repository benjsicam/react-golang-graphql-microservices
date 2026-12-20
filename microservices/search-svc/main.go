package main

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"

	"github.com/benjsicam/react-golang-graphql-microservices/gen/proto/searchpb"
	"github.com/benjsicam/react-golang-graphql-microservices/internal/env"
	"github.com/benjsicam/react-golang-graphql-microservices/internal/grpcserver"
	"github.com/benjsicam/react-golang-graphql-microservices/internal/health"
	"github.com/benjsicam/react-golang-graphql-microservices/internal/logging"
	"github.com/benjsicam/react-golang-graphql-microservices/internal/telemetry"
)

// feedTimeout is how long a call to a search feed may take, so that a service that hangs is retried rather than
// holding its feed.
const feedTimeout = 10 * time.Second

func main() {
	// The image's health check (see health.Probe)
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		os.Exit(health.Probe(env.String("GRPC_PORT", "50051")))
	}

	logger := logging.New(Name)
	slog.SetDefault(logger)

	stopTracing := telemetry.Start(context.Background(), Name, logger)
	defer stopTracing()

	openSearch, err := NewOpenSearch(OpenSearchConfig{
		URL:      env.String("OPENSEARCH_URL", "http://localhost:9200"),
		Username: env.String("OPENSEARCH_USERNAME", ""),
		Password: env.String("OPENSEARCH_PASSWORD", ""),
	})
	if err != nil {
		logging.Fatal(logger, "Failed to start", err)
	}

	index := NewIndex(openSearch, env.String("SEARCH_INDEX", "blog-search"), logger)

	feeds, closeFeeds, err := dialFeeds(map[searchpb.RecordType]string{
		searchpb.RecordType_RECORD_TYPE_USER:    env.String("USERS_SVC_URL", ""),
		searchpb.RecordType_RECORD_TYPE_POST:    env.String("POSTS_SVC_URL", ""),
		searchpb.RecordType_RECORD_TYPE_COMMENT: env.String("COMMENTS_SVC_URL", ""),
	})
	if err != nil {
		logging.Fatal(logger, "Failed to start", err)
	}
	defer closeFeeds()

	indexer := NewIndexer(index, feeds, logger, time.Duration(env.Int("SEARCH_POLL_INTERVAL_MS", int(DefaultPollInterval/time.Millisecond)))*time.Millisecond)

	server := grpcserver.New(logger)
	// Not ready while OpenSearch is down: searches would fail. The checks are not traced, as the probes make them
	// every few seconds.
	healthpb.RegisterHealthServer(server, health.NewServer(func(ctx context.Context) bool { return index.Ping(telemetry.Untraced(ctx)) == nil },
		searchpb.SearchService_ServiceDesc.ServiceName))
	searchpb.RegisterSearchServiceServer(server, NewServer(index))

	ctx, stopIndexing := context.WithCancel(context.Background())
	indexed := make(chan struct{})

	go func() {
		defer close(indexed)

		if err := indexer.Run(ctx); err != nil {
			logger.ErrorContext(ctx, "The indexer stopped", logging.Err(err))
		}
	}()

	err = grpcserver.Serve(server, grpcserver.Address(env.String("GRPC_HOST", "0.0.0.0"), env.String("GRPC_PORT", "50051")), logger)

	stopIndexing()
	<-indexed

	if err != nil {
		logging.Fatal(logger, "Failed to start", err)
	}
}

// dialFeeds connects to the search feeds of the services, by the type of their records. Connections are made lazily:
// a service that is down is retried by the indexer, not fatal at startup.
func dialFeeds(targets map[searchpb.RecordType]string) ([]Feed, func(), error) {
	feeds := make([]Feed, 0, len(targets))
	conns := make([]*grpc.ClientConn, 0, len(targets))
	closeAll := func() {
		for _, conn := range conns {
			_ = conn.Close()
		}
	}

	for recordType, target := range targets {
		if target == "" {
			closeAll()

			return nil, nil, errors.New("USERS_SVC_URL, POSTS_SVC_URL and COMMENTS_SVC_URL are required")
		}

		conn, err := grpc.NewClient(target,
			grpc.WithTransportCredentials(insecure.NewCredentials()),
			grpc.WithStatsHandler(otelgrpc.NewClientHandler(otelgrpc.WithFilter(grpcserver.Traced))),
			grpc.WithChainUnaryInterceptor(withDeadline),
		)
		if err != nil {
			closeAll()

			return nil, nil, err
		}

		conns = append(conns, conn)
		feeds = append(feeds, Feed{Type: recordType, Client: searchpb.NewSearchFeedServiceClient(conn)})
	}

	return feeds, closeAll, nil
}

func withDeadline(ctx context.Context, method string, req, reply any, cc *grpc.ClientConn, invoker grpc.UnaryInvoker, opts ...grpc.CallOption) error {
	ctx, cancel := context.WithTimeout(ctx, feedTimeout)
	defer cancel()

	return invoker(ctx, method, req, reply, cc, opts...)
}
