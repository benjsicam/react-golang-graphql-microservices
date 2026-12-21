package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/benjsicam/react-golang-graphql-microservices/gen/proto/mailerpb"
	"github.com/benjsicam/react-golang-graphql-microservices/internal/rpcerr"
)

type sent struct{ to, subject, html, text string }

type fakeSender struct {
	mails []sent
	err   error
}

func (f *fakeSender) Send(_ context.Context, to string, mail Rendered) error {
	f.mails = append(f.mails, sent{to, mail.Subject, mail.HTML, mail.Text})

	return f.err
}

func newServer(t *testing.T) (*Server, *fakeSender) {
	t.Helper()

	renderer, err := NewRenderer()
	if err != nil {
		t.Fatal(err)
	}

	sender := &fakeSender{}

	return NewServer(renderer, sender), sender
}

func TestEveryTemplateRenders(t *testing.T) {
	server, sender := newServer(t)

	data := map[string]string{
		"welcome":                `{"name":"Jane"}`,
		"password-changed":       `{"name":"Jane"}`,
		"password-reset":         `{"name":"Jane","resetUrl":"https://app.example.com/reset?token=x","expiresInMinutes":30}`,
		"email-changed":          `{"name":"Jane"}`,
		"email-changed-previous": `{"name":"Jane"}`,
		"profile-updated":        `{"name":"Jane","changes":["name","age"]}`,
		"new-comment":            `{"postAuthor":"Jane","commentAuthor":"John","comment":"<b>Nice</b>","post":"Hello"}`,
	}

	for name := range Templates {
		if _, err := server.Send(context.Background(), &mailerpb.SendMailInput{Template: name, To: "jane@example.com", Data: []byte(data[name])}); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}

	if len(sender.mails) != len(Templates) {
		t.Fatalf("sent %d mails", len(sender.mails))
	}

	for _, mail := range sender.mails {
		if strings.Contains(mail.html, "<b>Nice</b>") {
			t.Errorf("%s: data not escaped", mail.subject)
		}

		if strings.Contains(mail.html, "{{") || !strings.Contains(mail.html, "</html>") {
			t.Errorf("%s: not rendered", mail.subject)
		}

		if !strings.Contains(mail.text, "Hi Jane,") || strings.Contains(mail.text, "{{") || strings.Contains(mail.text, "<p>") {
			t.Errorf("%s: no plain text alternative: %q", mail.subject, mail.text)
		}
	}
}

func TestSendRefusesBadInput(t *testing.T) {
	server, sender := newServer(t)

	for _, input := range []*mailerpb.SendMailInput{
		{Template: "unknown", To: "jane@example.com", Data: []byte(`{}`)},
		{Template: "welcome", To: "jane@example.com, john@example.com", Data: []byte(`{"name":"Jane"}`)},
		{Template: "welcome", To: "jane@example.com", Data: []byte(`not json`)},
		{Template: "welcome", To: "jane@example.com", Data: []byte(`[1]`)},
		{Template: "welcome", To: "jane@example.com", Data: []byte(`{"name":3}`)},
		{Template: "password-reset", To: "jane@example.com", Data: []byte(`{"name":"Jane","resetUrl":"javascript:alert(1)","expiresInMinutes":30}`)},
	} {
		if _, err := server.Send(context.Background(), input); status.Code(err) != codes.InvalidArgument {
			t.Errorf("%s %s %s: %v", input.Template, input.To, input.Data, err)
		}
	}

	if len(sender.mails) != 0 {
		t.Fatalf("sent %d mails", len(sender.mails))
	}
}

// The SMTP sender reports a failed delivery as UNAVAILABLE, which the gateway logs without retrying.
func TestSendFailureIsUnavailable(t *testing.T) {
	server, sender := newServer(t)
	sender.err = rpcerr.Unavailable(errors.New("connection refused"))

	if _, err := server.Send(context.Background(), &mailerpb.SendMailInput{Template: "welcome", To: "jane@example.com", Data: []byte(`{"name":"Jane"}`)}); status.Code(err) != codes.Unavailable {
		t.Fatalf("%v", err)
	}
}

func TestPlainTextQuotesEveryLineOfAComment(t *testing.T) {
	renderer, err := NewRenderer()
	if err != nil {
		t.Fatal(err)
	}

	rendered, err := renderer.Render("new-comment", map[string]any{
		"postAuthor": "Ada\n\nLovelace", "commentAuthor": "Bob", "comment": "First line\r\n\nThird line", "post": "Hello\nWorld",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Names and titles stay on their line, and no line of the comment reads as the mail's own words
	want := "Hi Ada Lovelace,\n\nBob commented on your post \"Hello World\":\n\n> First line\n>\n> Third line\n"
	if rendered.Text != want {
		t.Fatalf("text = %q, want %q", rendered.Text, want)
	}
}
