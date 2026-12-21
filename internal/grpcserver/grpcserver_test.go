package grpcserver

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/benjsicam/react-golang-graphql-microservices/internal/rpcerr"
)

// An error the service already turned into a status (UNAVAILABLE, with the error of the dependency it could not reach)
// is logged with that error, so that the log says what failed; the caller gets only the status and its message.
func TestLogCallLogsTheCauseOfAnError(t *testing.T) {
	var logs bytes.Buffer

	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	answer := logCall(context.Background(), logger, "/blog.Mailer/Send", time.Now(), rpcerr.Unavailable(errors.New("dial tcp 10.0.0.5:587: connection refused")))

	if status.Code(answer) != codes.Unavailable || strings.Contains(answer.Error(), "refused") {
		t.Fatalf("the answer: %v", answer)
	}

	if !strings.Contains(logs.String(), "connection refused") {
		t.Fatalf("the log: %s", logs.String())
	}
}

// The caller's mistakes are logged as warnings, with the reason given to the caller.
func TestLogCallWarnsOfTheCallersMistakes(t *testing.T) {
	var logs bytes.Buffer

	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	_ = logCall(context.Background(), logger, "/blog.Users/Create", time.Now(), rpcerr.Invalid("The email is invalid."))

	if !strings.Contains(logs.String(), `"level":"WARN"`) || !strings.Contains(logs.String(), "The email is invalid.") {
		t.Fatalf("the log: %s", logs.String())
	}
}
