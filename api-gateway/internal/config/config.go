// Package config is the gateway's configuration, from its environment.
package config

import (
	"errors"
	"net/url"
	"strings"
	"time"

	"github.com/benjsicam/react-golang-graphql-microservices/internal/env"
)

// Config is what the gateway reads from its environment.
type Config struct {
	Production bool
	Port       string
	// Origins other than the gateway's own that browsers may call the API from with the user's cookies
	CORSOrigins []string
	TrustProxy  string
	// Whether to continue the trace that a request's traceparent header names (see server.Options)
	TrustTraceContext bool

	RedisAddr     string
	RedisPassword string

	JWTAccessSecret  string
	JWTRefreshSecret string
	JWTIssuer        string
	JWTAudience      string

	PasswordResetURL *url.URL

	GRPCTimeout time.Duration
	UsersURL    string
	PostsURL    string
	CommentsURL string
	MailerURL   string
	// search-svc, which only the search query needs: it is left out of the readiness probe
	SearchURL string
}

// DefaultGRPCTimeout is how long a call to a microservice may take, unless GRPC_TIMEOUT_MS says otherwise.
const DefaultGRPCTimeout = 10 * time.Second

// Load reads the configuration. A PASSWORD_RESET_URL that is not an http(s) URL, or a missing JWT secret, stops the
// gateway at startup.
func Load() (*Config, error) {
	resetURL, err := PasswordResetURL(env.String("PASSWORD_RESET_URL", ""))
	if err != nil {
		return nil, err
	}

	if env.String("JWT_ACCESSTOKEN_SECRET", "") == "" || env.String("JWT_REFRESHTOKEN_SECRET", "") == "" {
		return nil, errors.New("JWT_ACCESSTOKEN_SECRET and JWT_REFRESHTOKEN_SECRET must be set")
	}

	return &Config{
		Production:        env.IsProduction(),
		Port:              env.String("GRAPHQL_PORT", "3000"),
		CORSOrigins:       ParseOrigins(env.String("CORS_ORIGINS", "")),
		TrustProxy:        env.String("TRUST_PROXY", ""),
		TrustTraceContext: env.Bool("TRUST_TRACE_CONTEXT", false),
		RedisAddr:         env.String("REDIS_HOST", "localhost") + ":" + env.String("REDIS_PORT", "6379"),
		RedisPassword:     env.String("REDIS_PASSWORD", ""),
		JWTAccessSecret:   env.String("JWT_ACCESSTOKEN_SECRET", ""),
		JWTRefreshSecret:  env.String("JWT_REFRESHTOKEN_SECRET", ""),
		JWTIssuer:         env.String("JWT_ISSUER", ""),
		JWTAudience:       env.String("JWT_AUDIENCE", ""),
		PasswordResetURL:  resetURL,
		GRPCTimeout:       time.Duration(env.Int("GRPC_TIMEOUT_MS", int(DefaultGRPCTimeout/time.Millisecond))) * time.Millisecond,
		UsersURL:          env.String("USERS_SVC_URL", ""),
		PostsURL:          env.String("POSTS_SVC_URL", ""),
		CommentsURL:       env.String("COMMENTS_SVC_URL", ""),
		MailerURL:         env.String("MAILER_SVC_URL", ""),
		SearchURL:         env.String("SEARCH_SVC_URL", ""),
	}, nil
}

// ParseOrigins is the comma-separated list of origins (scheme, host and port, such as https://app.example.com).
func ParseOrigins(value string) []string {
	origins := []string{}

	for _, origin := range strings.Split(value, ",") {
		if origin = strings.TrimRight(strings.TrimSpace(origin), "/"); origin != "" {
			origins = append(origins, origin)
		}
	}

	return origins
}

// PasswordResetURL is the web app's page that a reset link leads to: an http(s) URL.
func PasswordResetURL(value string) (*url.URL, error) {
	parsed, err := url.Parse(value)
	if err != nil || parsed.Host == "" {
		return nil, errors.New("PASSWORD_RESET_URL must be the URL of the page where users choose a new password")
	}

	if parsed.Scheme != "https" && parsed.Scheme != "http" {
		return nil, errors.New("PASSWORD_RESET_URL must be an http(s) URL")
	}

	return parsed, nil
}
