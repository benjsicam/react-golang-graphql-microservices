package graph

import (
	"fmt"
	"unicode/utf8"

	"github.com/benjsicam/react-golang-graphql-microservices/api-gateway/graph/model"
	"github.com/benjsicam/react-golang-graphql-microservices/api-gateway/internal/gqlerr"
)

// The limits of the fields a client writes. They are the same in every implementation of this API (see CLAUDE.md),
// and are checked here, at the edge, before any service is called. A password is 8 characters to 72 bytes (see
// auth.Passwords).
const (
	// A user's name, in characters
	MaxNameLength = 100
	// An email, in characters: the longest address SMTP delivers
	MaxEmailLength = 254
	MaxAge         = 150
	// A post's title, in characters
	MaxTitleLength = 200
	// A post's body, in characters
	MaxBodyLength = 20000
	// A comment, in characters
	MaxCommentLength = 2000
	// A search's query, in characters
	MaxSearchLength = 200
	// The results of a page of a search
	MaxSearchPageSize = 50
)

// checkLength refuses a text field (when it is given) of fewer than minLength or more than maxLength characters.
func checkLength(field string, value *string, maxLength, minLength int) error {
	if value == nil {
		return nil
	}

	length := utf8.RuneCountInString(*value)

	if length >= minLength && length <= maxLength {
		return nil
	}

	if minLength > 0 {
		return gqlerr.UserInput(fmt.Sprintf("%s must be %d to %d characters.", field, minLength, maxLength))
	}

	return gqlerr.UserInput(fmt.Sprintf("%s must be at most %d characters.", field, maxLength))
}

// checkAge refuses an age (when it is given) over MaxAge; the UnsignedInt scalar already refuses a negative one.
func checkAge(age *model.UnsignedInt) error {
	if age != nil && int(*age) > MaxAge {
		return gqlerr.UserInput(fmt.Sprintf("age must be at most %d.", MaxAge))
	}

	return nil
}

// checkAll is the first error of the checks, or nil.
func checkAll(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}

	return nil
}

func emailText(email model.EmailAddress) *string { return ptr(string(email)) }
