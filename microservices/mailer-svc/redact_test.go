package main

import (
	"bufio"
	"context"
	"errors"
	"net"
	"strings"
	"testing"

	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestRedactAddresses(t *testing.T) {
	cause := &net.OpError{Op: "dial", Err: errors.New("550 5.1.1 <jane.doe+blog@example.com>: Recipient address rejected; also bob@mail.example.org")}

	err := redactAddresses(cause, "jane.doe+blog@example.com")
	if want := "dial: 550 5.1.1 <[address]>: Recipient address rejected; also [address]"; err.Error() != want {
		t.Fatalf("%q, want %q", err.Error(), want)
	}

	var netErr net.Error
	if !errors.As(err, &netErr) {
		t.Fatal("not a network error underneath any more")
	}
}

func TestRedactUnusualAddresses(t *testing.T) {
	for message, to := range map[string]string{
		"550 <o'brien@example.com>: no such user":    "o'brien@example.com",
		`550 <"jane doe"@example.com>: no such user`: `"jane doe"@example.com`,
		"550 user unknown: x!y%z@example.com":        "",
	} {
		redacted := redactAddresses(errors.New(message), to).Error()
		if strings.ContainsAny(redacted, "@") || strings.Contains(redacted, "brien") || strings.Contains(redacted, "jane") {
			t.Errorf("%q gives %q", message, redacted)
		}
	}
}

// fakeSMTP is an SMTP server that refuses every recipient, quoting the address as real servers do.
func fakeSMTP(t *testing.T) string {
	t.Helper()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = listener.Close() })

	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}

			go func() {
				defer conn.Close()

				reader := bufio.NewReader(conn)
				reply := func(line string) { _, _ = conn.Write([]byte(line + "\r\n")) }

				reply("220 localhost ESMTP")

				for {
					line, err := reader.ReadString('\n')
					if err != nil {
						return
					}

					switch command := strings.ToUpper(strings.TrimSpace(line)); {
					case strings.HasPrefix(command, "EHLO"), strings.HasPrefix(command, "HELO"):
						reply("250 localhost")
					case strings.HasPrefix(command, "RCPT TO:"):
						address := strings.TrimSpace(line)[len("RCPT TO:"):]
						reply("550 5.1.1 " + address + ": Recipient address rejected")
					case strings.HasPrefix(command, "QUIT"):
						reply("221 bye")

						return
					default:
						reply("250 OK")
					}
				}
			}()
		}
	}()

	return listener.Addr().String()
}

// A refused recipient is recorded on the span, and reaches the logs, without the address the server quoted.
func TestSMTPSenderKeepsTheRecipientOutOfItsErrors(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	previous := otel.GetTracerProvider()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder)))
	t.Cleanup(func() { otel.SetTracerProvider(previous) })

	host, port, _ := net.SplitHostPort(fakeSMTP(t))

	sender, err := NewSMTPSender(SMTPConfig{Host: host, Port: port})
	if err != nil {
		t.Fatal(err)
	}

	err = sender.Send(context.Background(), "jane.doe@example.com", Rendered{Subject: "Hello", Text: "Hi", HTML: "<p>Hi</p>"})
	if status.Code(err) != codes.Unavailable {
		t.Fatalf("%v", err)
	}

	cause := errors.Unwrap(err)
	if cause == nil || !strings.Contains(cause.Error(), "Recipient address rejected") || strings.Contains(cause.Error(), "@") {
		t.Fatalf("the cause to log: %v", cause)
	}

	spans := recorder.Ended()
	if len(spans) != 1 || len(spans[0].Events()) == 0 {
		t.Fatalf("spans %v", spans)
	}

	for _, event := range spans[0].Events() {
		for _, attr := range event.Attributes {
			if strings.Contains(attr.Value.String(), "@") {
				t.Errorf("the span's %s holds an address: %s", attr.Key, attr.Value.String())
			}
		}
	}
}
