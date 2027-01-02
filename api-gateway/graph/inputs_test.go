package graph

import (
	"strings"
	"testing"

	"github.com/benjsicam/react-golang-graphql-microservices/api-gateway/graph/model"
)

func TestCheckLength(t *testing.T) {
	cases := []struct {
		name     string
		value    *string
		max, min int
		want     string
	}{
		{"none", nil, 10, 1, ""},
		{"within", new("hello"), 10, 1, ""},
		{"empty", new(""), 10, 1, "title must be 1 to 10 characters."},
		{"too long", new(strings.Repeat("a", 11)), 10, 1, "title must be 1 to 10 characters."},
		{"too long without a minimum", new(strings.Repeat("a", 11)), 10, 0, "title must be at most 10 characters."},
		{"characters, not bytes", new(strings.Repeat("é", 10)), 10, 1, ""},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := checkLength("title", c.value, c.max, c.min)

			if got := errorText(err); got != c.want {
				t.Fatalf("checkLength = %q, want %q", got, c.want)
			}
		})
	}
}

func TestCheckAge(t *testing.T) {
	ok, old := model.UnsignedInt(MaxAge), model.UnsignedInt(MaxAge+1)

	if err := checkAge(nil); err != nil {
		t.Fatal(err)
	}

	if err := checkAge(&ok); err != nil {
		t.Fatal(err)
	}

	if got := errorText(checkAge(&old)); got != "age must be at most 150." {
		t.Fatalf("checkAge = %q", got)
	}
}

func errorText(err error) string {
	if err == nil {
		return ""
	}

	return err.Error()
}
