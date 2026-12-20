// Package gqlerr decides what clients see of an error. Errors the client caused (bad input, 401 and 403, records not
// found or not theirs) are shown with an extensions.code; anything else is replaced with "Unexpected error." and the
// request's id, and logged in full.
package gqlerr

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"

	"github.com/99designs/gqlgen/graphql"
	"github.com/vektah/gqlparser/v2/gqlerror"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/benjsicam/react-golang-graphql-microservices/api-gateway/internal/reqctx"
	"github.com/benjsicam/react-golang-graphql-microservices/internal/logging"
	"github.com/benjsicam/react-golang-graphql-microservices/internal/requestid"
)

// The extensions.code of the errors clients see.
const (
	BadRequest      = "BAD_REQUEST"
	BadUserInput    = "BAD_USER_INPUT"
	Conflict        = "CONFLICT"
	Forbidden       = "FORBIDDEN"
	NotFoundCode    = "NOT_FOUND"
	TooManyRequests = "TOO_MANY_REQUESTS"
	Unauthenticated = "UNAUTHENTICATED"
	// A part of the service is down for now: the client may retry later
	ServiceUnavailable = "SERVICE_UNAVAILABLE"
)

// The messages of the errors the gateway itself shows clients.
const (
	EmailTaken           = "Email taken"
	InvalidResetLink     = "This password reset link is invalid or has expired."
	LoginFailed          = "Unable to login"
	MixedPaging          = "Page forward with first and after, or backward with last and before."
	PasswordTooShort     = "Password must be at least 8 characters."
	PasswordTooLong      = "Password must be at most 72 bytes."
	PostNotFound         = "Post not found."
	RecordNotFound       = "Record not found."
	SearchUnavailable    = "Search is unavailable right now. Try again in a moment."
	ResetPasswordFailed  = "Error resetting password. Kindly check your passwords."
	TooManyAttempts      = "Too many attempts. Try again later."
	UpdateEmailFailed    = "Error updating email. Kindly check the email or password provided"
	UpdatePasswordFailed = "Error updating password. Kindly check your passwords."
	Unauthorized         = "Unauthorized"
	UnexpectedError      = "Unexpected error."
)

// PageSizeOutOfRange is the error of a connection page that is too small or too large.
func PageSizeOutOfRange(max int) string {
	return fmt.Sprintf("first and last must be between 1 and %d.", max)
}

// The gRPC statuses the microservices answer for a client's mistake, with a message meant for the client.
var grpcCodes = map[codes.Code]string{
	codes.InvalidArgument:    BadUserInput,
	codes.NotFound:           NotFoundCode,
	codes.PermissionDenied:   Forbidden,
	codes.AlreadyExists:      Conflict,
	codes.FailedPrecondition: BadUserInput,
	codes.Aborted:            Conflict,
}

// ExposedError is an error shown to the client as it is, with its code.
type ExposedError struct {
	Message    string
	Code       string
	Extensions map[string]any
	// An HTTP status and headers to answer with, such as 429 and Retry-After
	HTTPStatus int
	Headers    map[string]string
}

func (e *ExposedError) Error() string { return e.Message }

// UserInput is an error caused by what the client sent.
func UserInput(message string) error {
	return &ExposedError{Message: message, Code: BadUserInput}
}

// NotFound is a record that does not exist, as the microservices' NOT_FOUND shows it to clients.
func NotFound() error {
	return &ExposedError{Message: RecordNotFound, Code: NotFoundCode}
}

// NotAuthenticated is the error of an operation that needs a signed-in user, or a valid refresh token.
func NotAuthenticated() error {
	return &ExposedError{Message: Unauthorized, Code: Unauthenticated}
}

// RateLimited is the error of a request over a limit: the same whichever limit was hit, and whether or not the account
// exists. The HTTP status is 429, with Retry-After.
func RateLimited(retryAfter int) error {
	return &ExposedError{
		Message:    TooManyAttempts,
		Code:       TooManyRequests,
		Extensions: map[string]any{"retryAfter": retryAfter},
		HTTPStatus: http.StatusTooManyRequests,
		Headers:    map[string]string{"Retry-After": strconv.Itoa(retryAfter)},
	}
}

// IsNotAuthenticated tells whether err is UNAUTHENTICATED: no valid access token.
func IsNotAuthenticated(err error) bool {
	var exposed *ExposedError

	return errors.As(err, &exposed) && exposed.Code == Unauthenticated
}

// IsNotFound is whether an error says that the record does not exist: a microservice's NOT_FOUND, or NotFound (such as
// a post the viewer may not see).
func IsNotFound(err error) bool {
	var exposed *ExposedError
	if errors.As(err, &exposed) {
		return exposed.Code == NotFoundCode
	}

	return status.Code(err) == codes.NotFound
}

// The "Did you mean" suggestions of validation errors, which tell about the schema.
var suggestions = regexp.MustCompile(` Did you mean .*\?$`)

// Presenter turns resolver errors into the errors clients see. In production, validation errors leave out field
// suggestions.
func Presenter(logger *slog.Logger, production bool) graphql.ErrorPresenterFunc {
	return func(ctx context.Context, err error) *gqlerror.Error {
		presented := graphql.DefaultErrorPresenter(ctx, err)

		var exposed *ExposedError
		if errors.As(err, &exposed) {
			presented.Message = exposed.Message
			presented.Extensions = map[string]any{"code": exposed.Code}

			for key, value := range exposed.Extensions {
				presented.Extensions[key] = value
			}

			if exposed.HTTPStatus != 0 {
				if response := reqctx.Get(ctx).Response; response != nil {
					for key, value := range exposed.Headers {
						response.Header().Set(key, value)
					}

					response.SetStatus(exposed.HTTPStatus)
				}
			}

			return presented
		}

		if s, ok := status.FromError(cause(err)); ok {
			if code, known := grpcCodes[s.Code()]; known && s.Message() != "" {
				presented.Message = s.Message()
				presented.Extensions = map[string]any{"code": code}

				return presented
			}
		}

		// An error of GraphQL itself (parsing, validation, a variable of the wrong type) is the client's
		var gqlErr *gqlerror.Error
		if errors.As(err, &gqlErr) && gqlErr.Err == nil {
			if production {
				presented.Message = suggestions.ReplaceAllString(presented.Message, "")
			}

			return presented
		}

		path := ""
		if presented.Path != nil {
			path = presented.Path.String()
		}

		logger.ErrorContext(ctx, "GraphQL operation failed", logging.Err(cause(err)), "graphqlPath", path)

		masked := &gqlerror.Error{Message: UnexpectedError, Path: presented.Path, Locations: presented.Locations, Extensions: map[string]any{}}

		if id := requestid.Get(ctx); id != "" {
			masked.Extensions["requestId"] = id
		}

		return masked
	}
}

// The error a resolver returned, which gqlgen wraps in a gqlerror.Error.
func cause(err error) error {
	var gqlErr *gqlerror.Error
	if errors.As(err, &gqlErr) && gqlErr.Err != nil {
		return gqlErr.Err
	}

	return err
}

// Recover turns a panic of a resolver into an unexpected error, logged with the rest.
func Recover(_ context.Context, recovered any) error {
	return fmt.Errorf("panic: %v", recovered)
}
