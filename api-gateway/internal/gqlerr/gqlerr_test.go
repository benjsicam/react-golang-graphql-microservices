package gqlerr

import (
	"errors"
	"fmt"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestIsNotFound(t *testing.T) {
	cases := map[string]struct {
		err  error
		want bool
	}{
		"a microservice's NOT_FOUND":      {status.Error(codes.NotFound, "Record not found."), true},
		"NotFound, such as a hidden post": {NotFound(), true},
		"NotFound, wrapped":               {fmt.Errorf("post: %w", NotFound()), true},
		"another exposed error":           {UserInput("Bad."), false},
		"another microservice error":      {status.Error(codes.Unavailable, "down"), false},
		"any other error":                 {errors.New("boom"), false},
		"no error":                        {nil, false},
	}

	for name, tc := range cases {
		if got := IsNotFound(tc.err); got != tc.want {
			t.Errorf("%s: IsNotFound = %v, want %v", name, got, tc.want)
		}
	}
}
