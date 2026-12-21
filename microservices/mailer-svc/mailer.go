package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/wneessen/go-mail"
	"go.opentelemetry.io/otel/codes"
	semconv "go.opentelemetry.io/otel/semconv/v1.45.0"
	"go.opentelemetry.io/otel/trace"

	"github.com/benjsicam/react-golang-graphql-microservices/gen/proto/mailerpb"
	"github.com/benjsicam/react-golang-graphql-microservices/internal/rpcerr"
	"github.com/benjsicam/react-golang-graphql-microservices/internal/telemetry"
)

// DefaultFrom is the sender of every mail, unless MAIL_FROM says otherwise.
const DefaultFrom = `"GraphQL Blog" <no-reply@localhost>`

// Sender sends a rendered mail.
type Sender interface {
	Send(ctx context.Context, to string, mail Rendered) error
}

// Server implements mailer.MailerService.
type Server struct {
	mailerpb.UnimplementedMailerServiceServer
	renderer *Renderer
	sender   Sender
}

// NewServer is the gRPC service of mail.
func NewServer(renderer *Renderer, sender Sender) *Server {
	return &Server{renderer: renderer, sender: sender}
}

// Send renders a template with its data (JSON) and sends it to one address. Neither the address nor the data is
// logged: they are personal, and the data can hold a password reset link.
func (s *Server) Send(ctx context.Context, input *mailerpb.SendMailInput) (*mailerpb.SendMailPayload, error) {
	definition, ok := Templates[input.GetTemplate()]
	if !ok {
		return nil, rpcerr.Invalid("Unknown template.")
	}

	if !IsSingleAddress(input.GetTo()) {
		return nil, rpcerr.Invalid("The recipient must be one email address.")
	}

	var data any
	if err := json.Unmarshal(input.GetData(), &data); err != nil {
		return nil, rpcerr.Invalid("The template data is not JSON.")
	}

	object, ok := data.(map[string]any)
	if !ok {
		return nil, rpcerr.Invalid("The template data must be a JSON object.")
	}

	context, invalid := Context(definition, object)
	if invalid != "" {
		return nil, rpcerr.Invalid(fmt.Sprintf("The template data has no valid %s.", invalid))
	}

	rendered, err := s.renderer.Render(input.GetTemplate(), context)
	if err != nil {
		return nil, err
	}

	if err := s.sender.Send(ctx, input.GetTo(), rendered); err != nil {
		return nil, err
	}

	return &mailerpb.SendMailPayload{IsSent: true}, nil
}

// SMTPConfig is the SMTP connection. Secure is TLS from the start (port 465 by default); otherwise the connection is
// upgraded with STARTTLS when the server offers it (port 587 by default). Without User, no login is attempted, as
// with a local relay or Mailpit.
type SMTPConfig struct {
	Host     string
	Port     string
	Secure   bool
	User     string
	Password string
	From     string
}

// SMTPSender sends mail over SMTP.
type SMTPSender struct {
	client *mail.Client
	from   string
	host   string
	port   int
}

// NewSMTPSender checks the configuration: a typo must stop the service at startup, rather than send to another port
// than the one configured.
func NewSMTPSender(config SMTPConfig) (*SMTPSender, error) {
	port := 587
	if config.Secure {
		port = 465
	}

	if config.Port != "" {
		parsed, err := strconv.Atoi(config.Port)
		if err != nil || parsed < 1 || parsed > 65535 {
			return nil, fmt.Errorf("SMTP_PORT must be a port number, not %q", config.Port)
		}

		port = parsed
	}

	options := []mail.Option{mail.WithPort(port)}

	if config.Secure {
		options = append(options, mail.WithSSL())
	} else {
		options = append(options, mail.WithTLSPolicy(mail.TLSOpportunistic))
	}

	if config.User != "" {
		options = append(options, mail.WithSMTPAuth(mail.SMTPAuthAutoDiscover), mail.WithUsername(config.User), mail.WithPassword(config.Password))
	}

	client, err := mail.NewClient(config.Host, options...)
	if err != nil {
		return nil, err
	}

	from := config.From
	if from == "" {
		from = DefaultFrom
	}

	return &SMTPSender{client: client, from: from, host: config.Host, port: port}, nil
}

// Send sends one mail, plain text with an HTML alternative, in a client span of the call's trace. The span names the
// SMTP server, never the recipient. A failure is recorded, and logged by the server, without any email address: an
// SMTP server's answer can quote the recipient.
func (s *SMTPSender) Send(ctx context.Context, to string, rendered Rendered) error {
	message := mail.NewMsg()

	if err := message.From(s.from); err != nil {
		return err
	}

	if err := message.To(to); err != nil {
		return rpcerr.Invalid("The recipient must be one email address.")
	}

	message.Subject(rendered.Subject)
	message.SetBodyString(mail.TypeTextPlain, rendered.Text)
	message.AddAlternativeString(mail.TypeTextHTML, rendered.HTML)

	// The span covers the SMTP exchange only: a message refused before it is not an SMTP failure
	ctx, span := telemetry.Tracer().Start(ctx, "smtp send", trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(semconv.ServerAddress(s.host), semconv.ServerPort(s.port)))
	defer span.End()

	if err := s.client.DialAndSendWithContext(ctx, message); err != nil {
		span.SetAttributes(semconv.ErrorTypeKey.String(fmt.Sprintf("%T", err)))

		err = redactAddresses(err, to)
		span.RecordError(err)
		span.SetStatus(codes.Error, "mail not sent")

		return rpcerr.Unavailable(err)
	}

	return nil
}
