package graph

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"golang.org/x/crypto/bcrypt"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/benjsicam/react-golang-graphql-microservices/api-gateway/graph/model"
	"github.com/benjsicam/react-golang-graphql-microservices/api-gateway/internal/auth"
	"github.com/benjsicam/react-golang-graphql-microservices/api-gateway/internal/clients"
	"github.com/benjsicam/react-golang-graphql-microservices/api-gateway/internal/gqlerr"
	"github.com/benjsicam/react-golang-graphql-microservices/api-gateway/internal/mailer"
	"github.com/benjsicam/react-golang-graphql-microservices/api-gateway/internal/reqctx"
	"github.com/benjsicam/react-golang-graphql-microservices/gen/proto/commonspb"
	"github.com/benjsicam/react-golang-graphql-microservices/gen/proto/mailerpb"
	"github.com/benjsicam/react-golang-graphql-microservices/gen/proto/userpb"
)

const (
	loginEmail    = "jane@example.com"
	loginPassword = "correct horse battery"
)

type fakeUsers struct {
	userpb.UsersServiceClient

	user     *userpb.User
	findErr  error
	onUpdate func()
}

func (f *fakeUsers) FindFirst(context.Context, *commonspb.Query, ...grpc.CallOption) (*userpb.User, error) {
	if f.findErr != nil {
		return nil, f.findErr
	}

	return f.user, nil
}

func (f *fakeUsers) FindUnique(context.Context, *commonspb.Id, ...grpc.CallOption) (*userpb.User, error) {
	return f.user, nil
}

func (f *fakeUsers) Update(_ context.Context, in *userpb.UpdateUserInput, _ ...grpc.CallOption) (*userpb.User, error) {
	if f.onUpdate != nil {
		f.onUpdate()
	}

	f.user.Password = in.GetData().Password

	return f.user, nil
}

type fakeMailer struct{ mailerpb.MailerServiceClient }

func (fakeMailer) Send(context.Context, *mailerpb.SendMailInput, ...grpc.CallOption) (*mailerpb.SendMailPayload, error) {
	return &mailerpb.SendMailPayload{}, nil
}

type loginFixture struct {
	mutations *mutationResolver
	auth      *auth.Auth
	users     *fakeUsers
}

func newLoginFixture(t *testing.T) *loginFixture {
	t.Helper()

	client := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
	t.Cleanup(func() { _ = client.Close() })

	// At the lowest cost, so that the many logins below stay fast; Compare reads the cost from the hash
	hashed, err := bcrypt.GenerateFromPassword([]byte(loginPassword), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}

	hash := string(hashed)

	users := &fakeUsers{user: &userpb.User{Id: "8f1d5c1e-1f2a-4f5b-9c3d-0a1b2c3d4e5f", Name: ptr("Jane"), Email: ptr(loginEmail), Password: &hash}}
	logger := slog.New(slog.DiscardHandler)
	resetURL, _ := url.Parse("https://app.example.com/reset-password")
	a := auth.New(auth.Options{AccessSecret: "access", RefreshSecret: "refresh", PasswordResetURL: resetURL}, client, users, logger)
	mail := mailer.New(fakeMailer{}, logger)
	t.Cleanup(mail.Wait)

	return &loginFixture{
		mutations: &mutationResolver{&Resolver{Clients: &clients.Clients{Users: users}, Auth: a, Mailer: mail, Logger: logger}},
		auth:      a,
		users:     users,
	}
}

// from is a request from a client address, whose response cookies the recorder keeps.
func from(ip string, cookies ...*http.Cookie) (context.Context, *httptest.ResponseRecorder) {
	w := httptest.NewRecorder()

	return reqctx.With(context.Background(), &reqctx.Request{ClientIP: ip, Cookies: cookies, Response: reqctx.NewResponse(w)}), w
}

func (f *loginFixture) login(ip, password string) error {
	ctx, _ := from(ip)
	_, err := f.mutations.Login(ctx, model.LoginUserInput{Email: loginEmail, Password: password})

	return err
}

func isRateLimited(err error) bool {
	return err != nil && err.Error() == gqlerr.RateLimited(1).Error()
}

// Someone else's wrong passwords, from their own address, do not lock the owner out of their account.
func TestLoginCountsFailuresPerAccountAndAddress(t *testing.T) {
	f := newLoginFixture(t)

	for range 10 {
		if err := f.login("203.0.113.1", "wrong password"); err == nil || isRateLimited(err) {
			t.Fatalf("a wrong password: %v", err)
		}
	}

	if err := f.login("203.0.113.1", loginPassword); !isRateLimited(err) {
		t.Fatalf("the 11th attempt from the same address: %v", err)
	}

	if err := f.login("198.51.100.7", loginPassword); err != nil {
		t.Fatalf("the owner, from another address: %v", err)
	}
}

// A login that the users service could not check is not a failed login: it does not count against the account.
func TestLoginDoesNotCountFailedChecks(t *testing.T) {
	f := newLoginFixture(t)
	f.users.findErr = status.Error(codes.Unavailable, "down")

	for range 12 {
		if err := f.login("203.0.113.1", loginPassword); status.Code(err) != codes.Unavailable {
			t.Fatalf("a login while the users service is down: %v", err)
		}
	}

	f.users.findErr = nil

	if err := f.login("203.0.113.1", loginPassword); err != nil {
		t.Fatalf("a login once it is back: %v", err)
	}
}

// A successful login clears its account's failures: only failures in a row count.
func TestLoginClearsFailuresOnSuccess(t *testing.T) {
	f := newLoginFixture(t)

	for range 3 {
		for range 9 {
			if err := f.login("203.0.113.1", "wrong password"); isRateLimited(err) {
				t.Fatal("rate limited before the limit")
			}
		}

		if err := f.login("203.0.113.1", loginPassword); err != nil {
			t.Fatalf("the right password: %v", err)
		}
	}
}

// A login that checked the old password while a reset was changing it gets no lasting session, and the reset clears
// the failed logins of the account.
func TestResetPasswordRevokesSessionsAgainOnceThePasswordChanged(t *testing.T) {
	f := newLoginFixture(t)

	for range 10 {
		_ = f.login("203.0.113.1", "wrong password")
	}

	link, err := f.auth.PasswordResets.Create(context.Background(), f.users.user.GetId())
	if err != nil {
		t.Fatal(err)
	}

	parsed, _ := url.Parse(link)

	// A login that read the account's token version after the reset's first revocation, and checked the old password
	var raced *http.Cookie

	f.users.onUpdate = func() {
		ctx, w := from("198.51.100.7")
		version, err := f.auth.TokenVersion(ctx, f.users.user.GetId())

		if err == nil {
			err = f.auth.StartSession(ctx, model.UserFrom(f.users.user), version)
		}

		if err != nil {
			t.Error(err)
		}

		for _, cookie := range w.Result().Cookies() {
			if cookie.Name == auth.AccessTokenCookie {
				raced = cookie
			}
		}
	}

	ctx, _ := from("203.0.113.1")
	if _, err := f.mutations.ResetPassword(ctx, model.ResetPasswordInput{Token: parsed.Query().Get("token"), NewPassword: "a new password", ConfirmPassword: "a new password"}); err != nil {
		t.Fatal(err)
	}

	ctx, _ = from("198.51.100.7", raced)
	if _, err := f.auth.CurrentUser(ctx); !gqlerr.IsNotAuthenticated(err) {
		t.Fatalf("the raced session is still valid: %v", err)
	}

	if err := f.login("203.0.113.1", "a new password"); err != nil {
		t.Fatalf("the owner, after the reset: %v", err)
	}
}
