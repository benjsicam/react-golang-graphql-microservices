package main

import (
	"regexp"
	"strings"
)

// emailAddress matches what looks like an email address in a message: a local part (quoted, or with any character
// an address may have unquoted, apostrophes included), then a domain.
var emailAddress = regexp.MustCompile(`(?:"[^"\r\n]*"|[^\s<>"@,;:()\[\]]+)@[^\s<>"'@,;:()\[\]]+`)

// addressRedactedError is an error with the email addresses in its message replaced: SMTP servers quote the
// recipient in their replies ("550 5.1.1 <jane@example.com>: Recipient address rejected"), and the message reaches
// the logs and the traces. It unwraps to the original, so that a network error is still told apart.
type addressRedactedError struct {
	err error
	to  string
}

func (e addressRedactedError) Error() string {
	message := e.err.Error()
	// The recipient itself, however it is written, then anything else that looks like an address
	if e.to != "" {
		message = strings.ReplaceAll(message, e.to, "[address]")
	}

	return emailAddress.ReplaceAllString(message, "[address]")
}

func (e addressRedactedError) Unwrap() error { return e.err }

// redactAddresses is err, with neither the recipient nor any other email address in its message.
func redactAddresses(err error, to string) error { return addressRedactedError{err: err, to: to} }
