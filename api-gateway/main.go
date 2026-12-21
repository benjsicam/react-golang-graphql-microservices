// api-gateway is the GraphQL API of the blog: it serves the schema in schema.graphql over HTTP and WebSocket, signs
// users in with JWT cookies, and resolves every field by calling the users, posts, comments and mailer microservices
// over gRPC. Subscriptions go through Redis pub/sub, so that any replica can serve them.
package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"

	"github.com/benjsicam/react-golang-graphql-microservices/api-gateway/graph"
	"github.com/benjsicam/react-golang-graphql-microservices/api-gateway/internal/auth"
	"github.com/benjsicam/react-golang-graphql-microservices/api-gateway/internal/clients"
	"github.com/benjsicam/react-golang-graphql-microservices/api-gateway/internal/config"
	"github.com/benjsicam/react-golang-graphql-microservices/api-gateway/internal/mailer"
	"github.com/benjsicam/react-golang-graphql-microservices/api-gateway/internal/pubsub"
	"github.com/benjsicam/react-golang-graphql-microservices/api-gateway/internal/server"
	"github.com/benjsicam/react-golang-graphql-microservices/internal/env"
	"github.com/benjsicam/react-golang-graphql-microservices/internal/logging"
	"github.com/benjsicam/react-golang-graphql-microservices/internal/telemetry"
)

// ShutdownTimeout is how long in-flight requests have to finish once the gateway is told to stop.
const ShutdownTimeout = 20 * time.Second

func main() {
	// The container image has no shell or HTTP client: its health check is the gateway itself
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		os.Exit(healthcheck())
	}

	logger := logging.New("api-gateway")

	cfg, err := config.Load()
	if err != nil {
		logging.Fatal(logger, "Invalid configuration", err)
	}

	stopTracing := telemetry.Start(context.Background(), "api-gateway", logger)

	rdb := redis.NewClient(&redis.Options{
		Addr:         cfg.RedisAddr,
		Password:     cfg.RedisPassword,
		DialTimeout:  2 * time.Second,
		ReadTimeout:  2 * time.Second,
		WriteTimeout: 2 * time.Second,
	})

	if err := telemetry.InstrumentRedis(rdb); err != nil {
		logger.Warn("Redis commands not traced", logging.Err(err))
	}

	backends, err := clients.Dial(cfg)
	if err != nil {
		logging.Fatal(logger, "Failed to set up the gRPC clients", err)
	}

	subscriptions := pubsub.New(rdb, logger)
	mail := mailer.New(backends.Mailer, logger)

	resolver := &graph.Resolver{
		Clients: backends,
		Auth: auth.New(auth.Options{
			AccessSecret:     cfg.JWTAccessSecret,
			RefreshSecret:    cfg.JWTRefreshSecret,
			Issuer:           cfg.JWTIssuer,
			Audience:         cfg.JWTAudience,
			PasswordResetURL: cfg.PasswordResetURL,
			SecureCookies:    cfg.Production,
		}, rdb, backends.Users, logger),
		Mailer: mail,
		PubSub: subscriptions,
		Logger: logger,
	}

	// No debug output from gin: requests are logged by the server's own middleware (see server.Common)
	gin.SetMode(gin.ReleaseMode)

	router := server.New(server.Options{
		Schema:            graph.NewExecutableSchema(graph.Config{Resolvers: resolver}),
		Clients:           backends,
		Logger:            logger,
		Production:        cfg.Production,
		CORSOrigins:       cfg.CORSOrigins,
		ClientIP:          server.TrustProxy(cfg.TrustProxy),
		TrustTraceContext: cfg.TrustTraceContext,
	})

	// Canceled on shutdown, which ends the subscriptions: http.Server.Shutdown does not close hijacked connections
	base, cancel := context.WithCancel(context.Background())

	// Comments from before they carried their post's visibility, brought in line in the background until shutdown: it
	// ends before the clients it calls are closed
	backfilled := make(chan struct{})

	go func() {
		defer close(backfilled)

		resolver.RunCommentVisibilityBackfill(base)
	}()

	httpServer := &http.Server{
		Addr:              net.JoinHostPort("", cfg.Port),
		Handler:           router,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		BaseContext:       func(net.Listener) context.Context { return base },
	}

	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGTERM, syscall.SIGINT)

	errs := make(chan error, 1)

	go func() {
		logger.Info("GraphQL gateway listening", "port", cfg.Port, "appEnv", env.AppEnv())
		errs <- httpServer.ListenAndServe()
	}()

	select {
	case err := <-errs:
		cancel()
		logging.Fatal(logger, "Failed to start", err)
	case sig := <-signals:
		logger.Info("Shutting down", "signal", sig.String())
	}

	// Stop taking requests, close the subscriptions, and let what is in flight (mails included) finish
	ctx, stop := context.WithTimeout(context.Background(), ShutdownTimeout)
	defer stop()

	cancel()

	if err := httpServer.Shutdown(ctx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		logger.Error("Shutdown did not finish", logging.Err(err))
	}

	mail.Wait()
	<-backfilled
	_ = subscriptions.Close()
	backends.Close()
	_ = rdb.Close()

	// Last, so that the spans of the requests and mails that finished above are exported
	stopTracing()

	logger.Info("Stopped")
}

// healthcheck asks the gateway on this host whether it is ready (every backend serving), and exits 0 if it is.
func healthcheck() int {
	client := &http.Client{Timeout: 3 * time.Second}

	response, err := client.Get(fmt.Sprintf("http://localhost:%s%s", env.String("GRAPHQL_PORT", "3000"), server.ReadinessPath)) //nolint:noctx // a one-off probe of a local address
	if err != nil {
		return 1
	}

	_ = response.Body.Close()

	if response.StatusCode != http.StatusOK {
		return 1
	}

	return 0
}
