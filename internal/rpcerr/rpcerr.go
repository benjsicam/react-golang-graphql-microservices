// Package rpcerr turns any error of a service into the gRPC status its caller gets, with a message that tells nothing
// of the service's internals: query mistakes are INVALID_ARGUMENT, database errors get a status of their own, and
// anything else is INTERNAL.
package rpcerr

import (
	"context"
	"errors"
	"net"

	"github.com/jackc/pgx/v5/pgconn"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// The messages of the errors the services answer callers with.
const (
	CacheUnavailable     = "The cache is unavailable."
	ConflictingChange    = "Conflicting change. Try again."
	FieldRequired        = "The field argument is required."
	InternalError        = "Internal error."
	InvalidCursor        = "Invalid cursor."
	InvalidData          = "Invalid data."
	InvalidOrderBy       = "The orderBy argument must be an object or a list of objects."
	InvalidQuery         = "Invalid query."
	InvalidWhere         = "The where argument must be an object."
	RecordExists         = "Record already exists."
	RecordNotFound       = "Record not found."
	RelatedRecordMissing = "A related record does not exist."
	ServiceUnavailable   = "Service unavailable."
	WhereRequired        = "A where argument is required."
)

// Error is an error with the gRPC status and message the caller gets.
type Error struct {
	Code    codes.Code
	Message string
	// What caused it, for the logs only
	Cause error
}

func (e *Error) Error() string { return e.Message }

func (e *Error) Unwrap() error { return e.Cause }

// GRPCStatus lets grpc-go answer with the error's code and message.
func (e *Error) GRPCStatus() *status.Status { return status.New(e.Code, e.Message) }

// New is an error with a code and a message.
func New(code codes.Code, message string) *Error { return &Error{Code: code, Message: message} }

// Invalid is an INVALID_ARGUMENT error: the caller's query or data is wrong.
func Invalid(message string) *Error { return New(codes.InvalidArgument, message) }

// NotFound is the error of a record that does not exist.
func NotFound() *Error { return New(codes.NotFound, RecordNotFound) }

// PermissionDenied is the error of a change to a record the caller does not own.
func PermissionDenied(message string) *Error { return New(codes.PermissionDenied, message) }

// Unavailable is the error of a dependency (the database, the cache) that cannot be reached: the call can be retried.
func Unavailable(cause error) *Error {
	return &Error{Code: codes.Unavailable, Message: ServiceUnavailable, Cause: cause}
}

// ClientErrors are the codes of errors the caller made, rather than the service: logged as warnings.
var ClientErrors = map[codes.Code]bool{
	codes.Canceled: true, codes.InvalidArgument: true, codes.NotFound: true, codes.AlreadyExists: true,
	codes.PermissionDenied: true, codes.FailedPrecondition: true, codes.Aborted: true, codes.OutOfRange: true,
	codes.Unauthenticated: true,
}

// PostgreSQL error codes (https://www.postgresql.org/docs/current/errcodes-appendix.html) with a status of their own.
var postgresErrors = map[string]*Error{
	"23505": New(codes.AlreadyExists, RecordExists),
	"23503": New(codes.FailedPrecondition, RelatedRecordMissing),
	"23502": Invalid(InvalidData),
	"23514": Invalid(InvalidData),
	"22P02": Invalid(InvalidData),
	"22003": Invalid(InvalidData),
	"22001": Invalid(InvalidData),
	"22007": Invalid(InvalidData),
	"22008": Invalid(InvalidData),
	"40001": New(codes.Aborted, ConflictingChange),
	"40P01": New(codes.Aborted, ConflictingChange),
	// Too many connections, the database is starting or shutting down, or the pooler's queue timed out
	"53300": Unavailable(nil),
	"57P01": Unavailable(nil),
	"57P02": Unavailable(nil),
	"57P03": Unavailable(nil),
	"08000": Unavailable(nil),
	"08003": Unavailable(nil),
	"08006": Unavailable(nil),
	"08001": Unavailable(nil),
	"08004": Unavailable(nil),
}

// From turns any error into the Error the caller gets.
func From(err error) *Error {
	if rpcErr, ok := errors.AsType[*Error](err); ok {
		return rpcErr
	}

	if s, ok := status.FromError(err); ok && s.Code() != codes.Unknown {
		return &Error{Code: s.Code(), Message: s.Message(), Cause: err}
	}

	if errors.Is(err, context.Canceled) {
		return &Error{Code: codes.Canceled, Message: "Cancelled.", Cause: err}
	}

	if errors.Is(err, context.DeadlineExceeded) {
		return &Error{Code: codes.DeadlineExceeded, Message: ServiceUnavailable, Cause: err}
	}

	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok {
		if mapped, ok := postgresErrors[pgErr.Code]; ok {
			return &Error{Code: mapped.Code, Message: mapped.Message, Cause: err}
		}
	}

	var netErr net.Error
	if errors.As(err, &netErr) || pgconn.SafeToRetry(err) || isConnectError(err) {
		return Unavailable(err)
	}

	return &Error{Code: codes.Internal, Message: InternalError, Cause: err}
}

func isConnectError(err error) bool {
	var connectErr *pgconn.ConnectError

	return errors.As(err, &connectErr)
}
