package graph

import (
	"context"
	"testing"

	"github.com/benjsicam/react-golang-graphql-microservices/api-gateway/graph/model"
	"github.com/benjsicam/react-golang-graphql-microservices/api-gateway/internal/clients"
	"github.com/benjsicam/react-golang-graphql-microservices/api-gateway/internal/loaders"
)

// A user's email is theirs alone to read: the authors of posts and comments, and the users that anyone can list, come
// without it.
func TestEmailIsShownToTheUserOnly(t *testing.T) {
	users := &userResolver{&Resolver{}}
	jane := &model.User{ID: "jane", Name: "Jane", Email: "jane@example.com"}

	as := func(viewer *model.User) context.Context {
		ctx := loaders.With(context.Background(), &clients.Clients{})
		_, _ = loaders.For(ctx).Viewer(ctx, func(context.Context) (*model.User, error) { return viewer, nil })

		return ctx
	}

	cases := []struct {
		name   string
		viewer *model.User
		user   *model.User
		want   string
	}{
		{"to a visitor", nil, jane, ""},
		{"to another user", &model.User{ID: "rafa"}, jane, ""},
		{"to the user", &model.User{ID: "jane"}, jane, "jane@example.com"},
		// Signed up, signed in or refreshed by this very request, whose cookies do not name the account yet
		{"to the request of the account's own mutation", nil, &model.User{ID: "jane", Email: "jane@example.com", Own: true}, "jane@example.com"},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			email, err := users.Email(as(c.viewer), c.user)
			if err != nil {
				t.Fatal(err)
			}

			got := ""
			if email != nil {
				got = string(*email)
			}

			if got != c.want {
				t.Fatalf("email: %q, want %q", got, c.want)
			}
		})
	}
}
