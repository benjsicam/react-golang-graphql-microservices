package graph

import (
	"context"

	"github.com/benjsicam/react-golang-graphql-microservices/api-gateway/graph/model"
	"github.com/benjsicam/react-golang-graphql-microservices/api-gateway/internal/gqlerr"
	"github.com/benjsicam/react-golang-graphql-microservices/gen/proto/userpb"
)

// checkLogin looks up the account of a login and checks its password. The token version is read before the password
// is checked: a reset that changes the password after the lookup revokes this version.
func (r *mutationResolver) checkLogin(ctx context.Context, data model.LoginUserInput) (*userpb.User, int, bool, error) {
	// The password hash comes only when select asks for it
	query := byEmail(data.Email)
	query.Select = userFieldsWithPassword

	found, err := r.Clients.Users.FindFirst(ctx, query)
	if gqlerr.IsNotFound(err) {
		r.Auth.Passwords.CompareDummy(data.Password)

		return nil, 0, false, nil
	}

	if err != nil {
		return nil, 0, false, err
	}

	version, err := r.Auth.TokenVersion(ctx, found.GetId())
	if err != nil {
		return nil, 0, false, err
	}

	return found, version, r.Auth.Passwords.Compare(data.Password, found.GetPassword()), nil
}
