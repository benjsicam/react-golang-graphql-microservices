package graph

import (
	"context"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/benjsicam/react-golang-graphql-microservices/api-gateway/graph/model"
	"github.com/benjsicam/react-golang-graphql-microservices/api-gateway/internal/auth"
	"github.com/benjsicam/react-golang-graphql-microservices/api-gateway/internal/gqlerr"
	"github.com/benjsicam/react-golang-graphql-microservices/api-gateway/internal/querybuild"
	"github.com/benjsicam/react-golang-graphql-microservices/api-gateway/internal/reqctx"
	"github.com/benjsicam/react-golang-graphql-microservices/gen/proto/commonspb"
	"github.com/benjsicam/react-golang-graphql-microservices/gen/proto/userpb"
	"github.com/benjsicam/react-golang-graphql-microservices/internal/logging"
)

func clientIP(ctx context.Context) string {
	return reqctx.Get(ctx).ClientIP
}

func byEmail(email model.EmailAddress) *commonspb.Query {
	return &commonspb.Query{Where: querybuild.Encode(map[string]any{"email": string(email)})}
}

// The fields of a user with its password hash, which users-svc returns only when they are asked for.
var userFieldsWithPassword = []string{"id", "name", "email", "password", "age", "createdAt", "updatedAt", "version"}

// emailTaken turns the unique index's refusal (another request took the email after the check) into the same answer
// as the check.
func emailTaken(err error) error {
	if status.Code(err) == codes.AlreadyExists {
		return gqlerr.UserInput(gqlerr.EmailTaken)
	}

	return err
}

// Signup creates an account.
func (r *mutationResolver) Signup(ctx context.Context, data model.SignupUserInput) (*model.UserPayload, error) {
	if err := checkAll(checkLength("name", &data.Name, MaxNameLength, 1), checkLength("email", emailText(data.Email), MaxEmailLength, 0), checkAge(data.Age)); err != nil {
		return nil, err
	}

	if err := r.Auth.RateLimiter.Consume(ctx, auth.Hit{Name: "signupPerIp", Key: clientIP(ctx)}); err != nil {
		return nil, err
	}

	count, err := r.Clients.Users.Count(ctx, byEmail(data.Email))
	if err != nil {
		return nil, err
	}

	if count.GetCount() >= 1 {
		return nil, gqlerr.UserInput(gqlerr.EmailTaken)
	}

	hash, err := r.Auth.Passwords.Hash(data.Password)
	if err != nil {
		return nil, err
	}

	input := &userpb.CreateUserInput{Name: &data.Name, Email: ptr(string(data.Email)), Password: &hash}
	if data.Age != nil {
		input.Age = ptr(int32(*data.Age))
	}

	created, err := r.Clients.Users.Create(ctx, input)
	if err != nil {
		return nil, emailTaken(err)
	}

	user := model.UserFrom(created)
	r.Mailer.Send(ctx, "welcome", string(user.Email), map[string]any{"name": user.Name})

	return ownAccount(user), nil
}

// Login signs in with an email and a password, and sets the session's cookies.
func (r *mutationResolver) Login(ctx context.Context, data model.LoginUserInput) (*model.UserPayload, error) {
	account := auth.AccountKey(string(data.Email))
	failures := auth.LoginFailures(account, clientIP(ctx))

	// Checked before the account is looked up, and the same for every email, known or not. Each attempt reserves a
	// failure against the account at once, so that parallel attempts cannot all pass a limit that none has reached
	// yet; a login that works gives its reservation back (with the counts cleared), so that only failures count
	if err := r.Auth.RateLimiter.Consume(ctx, auth.Hit{Name: "loginPerIp", Key: clientIP(ctx)}); err != nil {
		return nil, err
	}

	if err := r.Auth.RateLimiter.Reserve(ctx, failures...); err != nil {
		return nil, err
	}

	// An unknown email gets the same answer, after the same work, as a wrong password, so that neither the message nor
	// the response time tells whether an account exists
	found, version, matches, err := r.checkLogin(ctx, data)
	if err != nil {
		// Not a failed login, but a failed check: it does not count against the account
		if releaseErr := r.Auth.RateLimiter.Release(context.WithoutCancel(ctx), failures...); releaseErr != nil {
			r.Logger.ErrorContext(ctx, "Failed to release a login reservation", logging.Err(releaseErr))
		}

		return nil, err
	}

	if !matches {
		// The account key (a hash of the email) ties failures together without keeping the email in the logs
		r.Logger.WarnContext(ctx, "Login failed", "account", account)

		return nil, gqlerr.UserInput(gqlerr.LoginFailed)
	}

	if err := r.Auth.RateLimiter.Reset(ctx, failures...); err != nil {
		return nil, err
	}

	user := model.UserFrom(found)
	if err := r.Auth.StartSession(ctx, user, version); err != nil {
		return nil, err
	}

	return ownAccount(user), nil
}

// RefreshToken trades the refresh token cookie for new token cookies.
func (r *mutationResolver) RefreshToken(ctx context.Context) (*model.UserPayload, error) {
	session, err := r.Auth.CurrentSession(ctx)
	if err != nil {
		return nil, err
	}

	if err := r.Auth.RateLimiter.Consume(ctx, auth.Hit{Name: "refreshPerIp", Key: clientIP(ctx)}); err != nil {
		return nil, err
	}

	rotated, err := r.Auth.RotateSession(ctx, session)
	if err != nil {
		return nil, err
	}

	// A refresh token works once. A second use means two holders, one of them possibly a thief: the session was
	// revoked, and both must log in again.
	if !rotated {
		r.Logger.WarnContext(ctx, "Refresh token reused: session revoked", "userId", session.User.ID)
		r.Auth.ClearCookies(ctx)

		return nil, gqlerr.NotAuthenticated()
	}

	return ownAccount(session.User), nil
}

// Logout revokes the session of the refresh token, so that a copy of it cannot be used, and clears the cookies.
func (r *mutationResolver) Logout(ctx context.Context) (bool, error) {
	if err := r.Auth.EndSession(ctx); err != nil {
		return false, err
	}

	r.Auth.ClearCookies(ctx)

	return true, nil
}

// ForgotPassword mails a password reset link to the account of the email, if there is one. The answer is always true,
// and comes before the account is even looked up, so that neither it nor its timing tells whether the email has an
// account.
func (r *mutationResolver) ForgotPassword(ctx context.Context, data model.ForgotPasswordInput) (bool, error) {
	if err := r.Auth.RateLimiter.Consume(ctx, auth.Hit{Name: "forgotPasswordPerIp", Key: clientIP(ctx)}, auth.Hit{Name: "forgotPasswordPerAccount", Key: auth.AccountKey(string(data.Email))}); err != nil {
		return false, err
	}

	go r.mailPasswordReset(context.WithoutCancel(ctx), data.Email)

	return true, nil
}

// After forgotPassword has answered: failures are logged, never shown.
func (r *mutationResolver) mailPasswordReset(ctx context.Context, email model.EmailAddress) {
	found, err := r.Clients.Users.FindFirst(ctx, byEmail(email))
	if gqlerr.IsNotFound(err) {
		return
	}

	if err != nil {
		r.Logger.ErrorContext(ctx, "Password reset not sent", logging.Err(err))

		return
	}

	user := model.UserFrom(found)

	link, err := r.Auth.PasswordResets.Create(ctx, user.ID)
	if err != nil {
		r.Logger.ErrorContext(ctx, "Password reset not sent", logging.Err(err))

		return
	}

	r.Mailer.SendNow(ctx, "password-reset", string(user.Email), map[string]any{"name": user.Name, "resetUrl": link, "expiresInMinutes": int(auth.PasswordResetTTL.Minutes())})
}

// ResetPassword sets a new password with the token of a reset link, which then stops working. Every session of the
// account ends, and the caller logs in with the new password.
func (r *mutationResolver) ResetPassword(ctx context.Context, data model.ResetPasswordInput) (bool, error) {
	if err := r.Auth.RateLimiter.Consume(ctx, auth.Hit{Name: "resetPasswordPerIp", Key: clientIP(ctx)}); err != nil {
		return false, err
	}

	// Before the token is used up, so that a typo does not cost the user their link
	if data.NewPassword != data.ConfirmPassword {
		return false, gqlerr.UserInput(gqlerr.ResetPasswordFailed)
	}

	hash, err := r.Auth.Passwords.Hash(data.NewPassword)
	if err != nil {
		return false, err
	}

	userID, ttl, err := r.Auth.PasswordResets.Consume(ctx, data.Token)
	if err != nil {
		return false, err
	}

	if userID == "" {
		return false, gqlerr.UserInput(gqlerr.InvalidResetLink)
	}

	// Every session and access token ends before the password changes: if Redis fails, the password stays as it was,
	// rather than changing while stolen sessions carry on
	err = r.Auth.RevokeSessions(ctx, userID)

	var updated *userpb.User
	if err == nil {
		updated, err = r.Clients.Users.Update(ctx, &userpb.UpdateUserInput{Id: userID, Data: &userpb.User{Password: &hash}})
	}

	// The account was deleted since the link was sent
	if gqlerr.IsNotFound(err) {
		return false, gqlerr.UserInput(gqlerr.InvalidResetLink)
	}

	if err != nil {
		// The password did not change: the link works again, for the time it had left
		if restoreErr := r.Auth.PasswordResets.Restore(context.WithoutCancel(ctx), data.Token, ttl); restoreErr != nil {
			r.Logger.WarnContext(ctx, "Password reset link not restored", logging.Err(restoreErr))
		}

		return false, err
	}

	user := model.UserFrom(updated)

	// The password has changed and the link is spent, so what follows is logged if it fails, not answered as a failed
	// reset: the user would retry with a link that no longer works, and miss the mail that the password changed.

	// And again once it has: a login that checked the old password while it was changing gets no lasting session
	if err := r.Auth.RevokeSessions(ctx, user.ID); err != nil {
		r.Logger.ErrorContext(ctx, "Failed to end the sessions of an account after a password reset", "userId", user.ID, logging.Err(err))
	}

	// Whoever locked the account out with wrong passwords no longer stops its owner from logging in
	if err := r.Auth.RateLimiter.Reset(ctx, auth.LoginFailures(auth.AccountKey(string(user.Email)), clientIP(ctx))...); err != nil {
		r.Logger.ErrorContext(ctx, "Failed to clear the login failures of an account after a password reset", logging.Err(err))
	}

	r.Mailer.Send(ctx, "password-changed", string(user.Email), map[string]any{"name": user.Name})

	return true, nil
}

// ownAccount is the payload of a mutation on the request's own account, whose email it shows: after a signup, a login
// or a refresh, the request's cookies do not name the account yet (or any longer).
func ownAccount(user *model.User) *model.UserPayload {
	user.Own = true

	return &model.UserPayload{User: user}
}

func ptr[T any](value T) *T {
	return &value
}
