package graph

import (
	"context"

	"github.com/benjsicam/react-golang-graphql-microservices/api-gateway/graph/model"
	"github.com/benjsicam/react-golang-graphql-microservices/api-gateway/internal/auth"
	"github.com/benjsicam/react-golang-graphql-microservices/api-gateway/internal/gqlerr"
	"github.com/benjsicam/react-golang-graphql-microservices/api-gateway/internal/loaders"
	"github.com/benjsicam/react-golang-graphql-microservices/api-gateway/internal/querybuild"
	"github.com/benjsicam/react-golang-graphql-microservices/gen/proto/commonspb"
	"github.com/benjsicam/react-golang-graphql-microservices/gen/proto/userpb"
	"github.com/benjsicam/react-golang-graphql-microservices/internal/logging"
)

// Users is a page of users.
func (r *queryResolver) Users(ctx context.Context, after *string, before *string, first *int, last *int, orderBy []map[string]any, q *string, where map[string]any) (*model.UsersConnection, error) {
	if _, err := r.Auth.CurrentUser(ctx); err != nil {
		return nil, err
	}

	query, err := querybuild.FindMany([]map[string]any{querybuild.Search("name", q), where}, orderBy, querybuild.Connection{First: first, Last: last, Before: before, After: after})
	if err != nil {
		return nil, err
	}

	page, err := r.Clients.Users.FindMany(ctx, query)
	if err != nil {
		return nil, err
	}

	return model.UsersConnectionFrom(page), nil
}

// User is a user.
func (r *queryResolver) User(ctx context.Context, id string) (*model.User, error) {
	if _, err := r.Auth.CurrentUser(ctx); err != nil {
		return nil, err
	}

	user, err := r.Clients.Users.FindUnique(ctx, &commonspb.Id{Id: id})
	if err != nil {
		return nil, err
	}

	return model.UserFrom(user), nil
}

// UserCount is how many users match.
func (r *queryResolver) UserCount(ctx context.Context, q *string, where map[string]any) (int, error) {
	if _, err := r.Auth.CurrentUser(ctx); err != nil {
		return 0, err
	}

	count, err := r.Clients.Users.Count(ctx, &commonspb.Query{Where: querybuild.Where(querybuild.Search("name", q), where)})
	if err != nil {
		return 0, err
	}

	return int(count.GetCount()), nil
}

// Me is the signed-in user.
func (r *queryResolver) Me(ctx context.Context) (*model.User, error) {
	user, err := r.Auth.CurrentUser(ctx)
	if err != nil {
		return nil, err
	}

	found, err := r.Clients.Users.FindUnique(ctx, &commonspb.Id{Id: user.ID})
	if err != nil {
		return nil, err
	}

	me := model.UserFrom(found)
	me.Own = true

	return me, nil
}

// UpdateProfile changes the signed-in user's name and age, and mails them which changed.
func (r *mutationResolver) UpdateProfile(ctx context.Context, data model.UpdateProfileInput) (*model.UserPayload, error) {
	user, err := r.Auth.CurrentUser(ctx)
	if err != nil {
		return nil, err
	}

	if err := checkAll(checkLength("name", data.Name, MaxNameLength, 1), checkAge(data.Age)); err != nil {
		return nil, err
	}

	// The fields whose value differs from the account's, before the update
	changes := []any{}
	update := &userpb.User{}

	if data.Name != nil {
		update.Name = data.Name

		if *data.Name != user.Name {
			changes = append(changes, "name")
		}
	}

	if data.Age != nil {
		update.Age = ptr(int32(*data.Age))

		if user.Age == nil || *user.Age != *data.Age {
			changes = append(changes, "age")
		}
	}

	updated, err := r.Clients.Users.Update(ctx, &userpb.UpdateUserInput{Id: user.ID, Data: update})
	if err != nil {
		return nil, err
	}

	result := model.UserFrom(updated)

	if len(changes) > 0 {
		r.Mailer.Send(ctx, "profile-updated", string(result.Email), map[string]any{"name": result.Name, "changes": changes})
	}

	return ownAccount(result), nil
}

// UpdateEmail changes the signed-in user's email, after checking their password. Every other session ends.
func (r *mutationResolver) UpdateEmail(ctx context.Context, data *model.UpdateEmailInput) (*model.UserPayload, error) {
	user, err := r.Auth.CurrentUser(ctx)
	if err != nil {
		return nil, err
	}

	if data == nil {
		return nil, gqlerr.UserInput(gqlerr.UpdateEmailFailed)
	}

	if err := checkLength("email", emailText(data.Email), MaxEmailLength, 0); err != nil {
		return nil, err
	}

	if err := r.Auth.RateLimiter.Consume(ctx, auth.Hit{Name: "passwordCheckPerAccount", Key: user.ID}); err != nil {
		return nil, err
	}

	// The password first, so that only the account's owner learns whether an email is taken
	same, err := r.isCurrentPassword(ctx, user, data.CurrentPassword)
	if err != nil {
		return nil, err
	}

	if !same {
		return nil, gqlerr.UserInput(gqlerr.UpdateEmailFailed)
	}

	count, err := r.Clients.Users.Count(ctx, byEmail(data.Email))
	if err != nil {
		return nil, err
	}

	if count.GetCount() >= 1 {
		return nil, gqlerr.UserInput(gqlerr.EmailTaken)
	}

	previousEmail := string(user.Email)

	updated, err := r.Clients.Users.Update(ctx, &userpb.UpdateUserInput{Id: user.ID, Data: &userpb.User{Email: ptr(string(data.Email))}})
	if err != nil {
		return nil, emailTaken(err)
	}

	result := model.UserFrom(updated)

	if err := r.Auth.RateLimiter.Reset(ctx, auth.Hit{Name: "passwordCheckPerAccount", Key: user.ID}); err != nil {
		return nil, err
	}

	if err := r.revokeOtherSessions(ctx, result); err != nil {
		return nil, err
	}

	// Both addresses: the previous one so that its owner learns of a change they did not make
	r.Mailer.Send(ctx, "email-changed", string(result.Email), map[string]any{"name": result.Name})
	r.Mailer.Send(ctx, "email-changed-previous", previousEmail, map[string]any{"name": result.Name})

	return ownAccount(result), nil
}

// UpdatePassword changes the signed-in user's password, after checking the current one. Every other session ends.
func (r *mutationResolver) UpdatePassword(ctx context.Context, data *model.UpdatePasswordInput) (*model.UserPayload, error) {
	user, err := r.Auth.CurrentUser(ctx)
	if err != nil {
		return nil, err
	}

	if data == nil {
		return nil, gqlerr.UserInput(gqlerr.UpdatePasswordFailed)
	}

	if err := r.Auth.RateLimiter.Consume(ctx, auth.Hit{Name: "passwordCheckPerAccount", Key: user.ID}); err != nil {
		return nil, err
	}

	same, err := r.isCurrentPassword(ctx, user, data.CurrentPassword)
	if err != nil {
		return nil, err
	}

	if !same || data.NewPassword != data.ConfirmPassword {
		return nil, gqlerr.UserInput(gqlerr.UpdatePasswordFailed)
	}

	hash, err := r.Auth.Passwords.Hash(data.NewPassword)
	if err != nil {
		return nil, err
	}

	updated, err := r.Clients.Users.Update(ctx, &userpb.UpdateUserInput{Id: user.ID, Data: &userpb.User{Password: &hash}})
	if err != nil {
		return nil, err
	}

	result := model.UserFrom(updated)

	if err := r.Auth.RateLimiter.Reset(ctx, auth.Hit{Name: "passwordCheckPerAccount", Key: user.ID}); err != nil {
		return nil, err
	}

	if err := r.revokeOtherSessions(ctx, result); err != nil {
		return nil, err
	}

	r.Mailer.Send(ctx, "password-changed", string(result.Email), map[string]any{"name": result.Name})

	return ownAccount(result), nil
}

// DeleteAccount deletes the signed-in user's account.
func (r *mutationResolver) DeleteAccount(ctx context.Context) (*model.DeleteAccountPayload, error) {
	user, err := r.Auth.CurrentUser(ctx)
	if err != nil {
		return nil, err
	}

	// Everything the account wrote goes first: the comments on its posts, its comments and its posts. Each step can run
	// again, and the account goes last, so that a failure part way leaves it in place for a retry
	for _, where := range []map[string]any{{"postAuthor": user.ID}, {"author": user.ID}} {
		if _, err := r.Clients.Comments.DeleteMany(ctx, &commonspb.Query{Where: querybuild.Encode(where)}); err != nil {
			return nil, err
		}
	}

	if _, err := r.Clients.Posts.DeleteMany(ctx, &commonspb.Query{Where: querybuild.Encode(map[string]any{"author": user.ID})}); err != nil {
		return nil, err
	}

	count, err := r.Clients.Users.DeleteMany(ctx, &commonspb.Query{Where: querybuild.Encode(map[string]any{"id": user.ID})})
	if err != nil {
		return nil, err
	}

	// The account is gone by then: the cookies are cleared, and its sessions revoked, whatever happens, even when the
	// client has gone
	r.Auth.ClearCookies(ctx)

	if err := r.Auth.RevokeSessions(context.WithoutCancel(ctx), user.ID); err != nil {
		r.Logger.ErrorContext(ctx, "Failed to revoke the sessions of a deleted account", logging.Err(err))
	}

	return &model.DeleteAccountPayload{Count: ptr(int(count.GetCount()))}, nil
}

// Whether this is the account's password. The signed-in user comes from the users service's cache, which never holds
// the password hash: it is read from the database, only here.
func (r *mutationResolver) isCurrentPassword(ctx context.Context, user *model.User, password string) (bool, error) {
	found, err := r.Clients.Users.FindFirst(ctx, &commonspb.Query{Where: querybuild.Encode(map[string]any{"id": user.ID}), Select: []string{"password"}})
	if err != nil {
		return false, err
	}

	return r.Auth.Passwords.Compare(password, found.GetPassword()), nil
}

// After a change of credentials (email or password): every session, on every device, every access token and any
// password reset link, ends; the one that made the change continues with new tokens.
func (r *mutationResolver) revokeOtherSessions(ctx context.Context, user *model.User) error {
	if err := r.Auth.RevokeAllSessions(ctx, user); err != nil {
		return err
	}

	// A reset link mailed before (possibly to the previous address) no longer works either
	return r.Auth.PasswordResets.Revoke(ctx, user.ID)
}

// Email is the user's email, to the user themselves only: anyone else gets null, so that the API does not hand out
// every member's email.
func (r *userResolver) Email(ctx context.Context, obj *model.User) (*model.EmailAddress, error) {
	if obj.Own {
		return &obj.Email, nil
	}

	viewer, err := r.viewer(ctx)
	if err != nil {
		return nil, err
	}

	if viewer == nil || viewer.ID != obj.ID {
		return nil, nil
	}

	return &obj.Email, nil
}

// Posts are the user's posts that the viewer may see: their drafts only to themselves.
func (r *userResolver) Posts(ctx context.Context, obj *model.User, after *string, before *string, first *int, last *int, orderBy []map[string]any, q *string, where map[string]any) (*model.PostsConnection, error) {
	visible, err := r.visiblePosts(ctx)
	if err != nil {
		return nil, err
	}

	query, err := querybuild.FindMany([]map[string]any{visible, querybuild.Search("title", q), where}, orderBy, querybuild.Connection{First: first, Last: last, Before: before, After: after})
	if err != nil {
		return nil, err
	}

	return loaders.For(ctx).PostsBy("author", query).Load(ctx, obj.ID)
}

// Comments are the user's comments.
func (r *userResolver) Comments(ctx context.Context, obj *model.User, after *string, before *string, first *int, last *int, orderBy []map[string]any, q *string, where map[string]any) (*model.CommentsConnection, error) {
	// The comments on published posts, and on the viewer's own drafts
	visible, err := r.visibleComments(ctx)
	if err != nil {
		return nil, err
	}

	query, err := querybuild.FindMany([]map[string]any{visible, querybuild.Search("text", q), where}, orderBy, querybuild.Connection{First: first, Last: last, Before: before, After: after})
	if err != nil {
		return nil, err
	}

	return loaders.For(ctx).CommentsBy("author", query).Load(ctx, obj.ID)
}
