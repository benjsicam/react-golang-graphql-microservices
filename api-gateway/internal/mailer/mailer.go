// Package mailer sends mails through mailer-svc without holding up or failing what the user did: a mail that cannot be
// sent (the mailer or the SMTP server is down, slow or refuses it) is logged, and the user's action stands.
package mailer

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync"
	"time"

	"google.golang.org/grpc/status"

	"github.com/benjsicam/react-golang-graphql-microservices/gen/proto/mailerpb"
)

// How long a mail may take to send, once the request that asked for it has been answered.
const sendTimeout = 30 * time.Second

// Mailer sends mails in the background.
type Mailer struct {
	client mailerpb.MailerServiceClient
	logger *slog.Logger
	wg     sync.WaitGroup
}

// New is a mailer.
func New(client mailerpb.MailerServiceClient, logger *slog.Logger) *Mailer {
	return &Mailer{client: client, logger: logger}
}

// Send starts sending a mail and returns at once. Neither the address nor the data is logged: they are personal, and
// a password reset link in the data would let anyone reading the logs take over the account. The call to mailer-svc
// carries the request's id.
func (m *Mailer) Send(ctx context.Context, template, to string, data map[string]any) {
	m.wg.Go(func() {
		m.SendNow(ctx, template, to, data)
	})
}

// SendNow sends a mail and returns once it is sent or its failure logged.
func (m *Mailer) SendNow(ctx context.Context, template, to string, data map[string]any) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), sendTimeout)
	defer cancel()

	encoded, _ := json.Marshal(data)

	if _, err := m.client.Send(ctx, &mailerpb.SendMailInput{Template: template, To: to, Data: encoded}); err != nil {
		s, _ := status.FromError(err)
		m.logger.ErrorContext(ctx, "Mail not sent", "template", template, slog.Group("err", "code", s.Code().String(), "message", s.Message()))

		return
	}

	m.logger.InfoContext(ctx, "Mail sent", "template", template)
}

// Wait waits for the mails being sent, at shutdown.
func (m *Mailer) Wait() {
	m.wg.Wait()
}
