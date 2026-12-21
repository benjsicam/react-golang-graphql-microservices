package model

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"regexp"
	"strconv"
	"time"
)

// DateTime is a date-time string at UTC, such as 2007-12-03T10:15:30Z (RFC 3339).
type DateTime string

// UnmarshalGQL takes an RFC 3339 date-time string.
func (d *DateTime) UnmarshalGQL(value any) error {
	text, ok := value.(string)
	if !ok {
		return errors.New("DateTime cannot represent a non string value")
	}

	if _, err := time.Parse(time.RFC3339Nano, text); err != nil {
		return fmt.Errorf("DateTime cannot represent an invalid date-time-string %s", text)
	}

	*d = DateTime(text)

	return nil
}

// MarshalGQL writes the date-time as a string.
func (d DateTime) MarshalGQL(w io.Writer) {
	writeString(w, string(d))
}

// The email address format of the HTML specification
// (https://html.spec.whatwg.org/multipage/input.html#valid-e-mail-address).
var emailAddress = regexp.MustCompile(`^[a-zA-Z0-9.!#$%&'*+/=?^_` + "`" + `{|}~-]+@[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?(?:\.[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?)*$`)

// EmailAddress is an email address in the format of the HTML specification.
type EmailAddress string

// UnmarshalGQL takes a valid email address.
func (e *EmailAddress) UnmarshalGQL(value any) error {
	text, ok := value.(string)
	if !ok {
		return errors.New("Value is not string: " + fmt.Sprint(value))
	}

	if !emailAddress.MatchString(text) {
		return errors.New("Value is not a valid email address: " + text)
	}

	*e = EmailAddress(text)

	return nil
}

// MarshalGQL writes the address as a string.
func (e EmailAddress) MarshalGQL(w io.Writer) {
	writeString(w, string(e))
}

// UnsignedInt is an integer of 0 or more.
type UnsignedInt int

// UnmarshalGQL takes an integer of 0 or more, up to 2^31-1.
func (u *UnsignedInt) UnmarshalGQL(value any) error {
	var number float64

	switch v := value.(type) {
	case int:
		number = float64(v)
	case int64:
		number = float64(v)
	case float64:
		number = v
	case json.Number:
		parsed, err := v.Float64()
		if err != nil {
			return fmt.Errorf("Value is not a number: %v", v) //nolint:staticcheck // the message GraphQL clients see
		}

		number = parsed
	case string:
		parsed, err := strconv.ParseFloat(v, 64)
		if err != nil {
			return fmt.Errorf("Value is not a number: %v", v) //nolint:staticcheck // the message GraphQL clients see
		}

		number = parsed
	default:
		return fmt.Errorf("Value is not a number: %v", value) //nolint:staticcheck // the message GraphQL clients see
	}

	if number != math.Trunc(number) {
		return fmt.Errorf("Value is not an integer: %v", value) //nolint:staticcheck // the message GraphQL clients see
	}

	if number < 0 || number > math.MaxInt32 {
		return fmt.Errorf("Value is not a non-negative number: %v", value) //nolint:staticcheck // the message GraphQL clients see
	}

	*u = UnsignedInt(number)

	return nil
}

// MarshalGQL writes the number.
func (u UnsignedInt) MarshalGQL(w io.Writer) {
	_, _ = io.WriteString(w, strconv.Itoa(int(u)))
}

func writeString(w io.Writer, value string) {
	encoded, _ := json.Marshal(value)
	_, _ = w.Write(encoded)
}
