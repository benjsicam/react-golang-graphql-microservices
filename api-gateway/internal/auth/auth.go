package auth

import (
	"context"
	"log/slog"
	"net/http"
	"net/url"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/redis/go-redis/v9"

	"github.com/benjsicam/react-golang-graphql-microservices/api-gateway/graph/model"
	"github.com/benjsicam/react-golang-graphql-microservices/api-gateway/internal/gqlerr"
	"github.com/benjsicam/react-golang-graphql-microservices/api-gateway/internal/reqctx"
	"github.com/benjsicam/react-golang-graphql-microservices/gen/proto/commonspb"
	"github.com/benjsicam/react-golang-graphql-microservices/gen/proto/userpb"
)

// The cookies that carry the tokens.
const (
	AccessTokenCookie  = "access-token"
	RefreshTokenCookie = "refresh-token"
	CookiePath         = "/"
)

// Session is what a valid refresh token identifies: its account, its session (fam claim), itself (jti claim) and the
// account's token version it was issued under (ver claim).
type Session struct {
	User    *model.User
	ID      string
	TokenID string
	Version int
}

// Tokens are the tokens of a session.
type Tokens struct {
	AccessToken  string
	RefreshToken string
}

// Auth signs users in and out, and tells who is signed in.
type Auth struct {
	Passwords      *Passwords
	RateLimiter    *RateLimiter
	PasswordResets *PasswordResets

	access   *Signer
	refresh  *Signer
	versions *TokenVersions
	sessions *RefreshSessions
	users    userpb.UsersServiceClient
	secure   bool
}

// Options configure Auth.
type Options struct {
	AccessSecret     string
	RefreshSecret    string
	Issuer           string
	Audience         string
	PasswordResetURL *url.URL
	// Secure cookies, which only travel over HTTPS: in production
	SecureCookies bool
}

// New is the auth of the gateway, with its state in Redis.
func New(options Options, client redis.UniversalClient, users userpb.UsersServiceClient, logger *slog.Logger) *Auth {
	return &Auth{
		Passwords:      &Passwords{},
		RateLimiter:    &RateLimiter{redis: client, logger: logger},
		PasswordResets: &PasswordResets{redis: client, url: options.PasswordResetURL},
		access:         NewSigner(options.AccessSecret, options.Issuer, options.Audience, AccessTokenTTL),
		refresh:        NewSigner(options.RefreshSecret, options.Issuer, options.Audience, RefreshTokenTTL),
		versions:       &TokenVersions{redis: client},
		sessions:       &RefreshSessions{redis: client},
		users:          users,
		secure:         options.SecureCookies,
	}
}

// CurrentUser is the user of the request's access token, or UNAUTHENTICATED. A token of a revoked version, or of an
// account that no longer exists, is refused like an invalid one.
func (a *Auth) CurrentUser(ctx context.Context) (*model.User, error) {
	claims, err := a.access.Verify(reqctx.Get(ctx).Cookie(AccessTokenCookie))
	if err != nil {
		return nil, gqlerr.NotAuthenticated()
	}

	return a.validUser(ctx, claims)
}

// OptionalUser is the user of the request's access token, or nil for a visitor (no valid token). Other failures,
// such as Redis or users-svc being down, are errors: a signed-in user is never taken for a visitor silently.
func (a *Auth) OptionalUser(ctx context.Context) (*model.User, error) {
	if reqctx.Get(ctx).Cookie(AccessTokenCookie) == "" {
		return nil, nil
	}

	user, err := a.CurrentUser(ctx)
	if gqlerr.IsNotAuthenticated(err) {
		return nil, nil
	}

	return user, err
}

// CurrentSession is the session of the request's refresh token, or UNAUTHENTICATED. A token without a session, of a
// revoked version, or of an account that no longer exists, is refused like an invalid one. Whether the token is still
// its session's current one is checked when it is used.
func (a *Auth) CurrentSession(ctx context.Context) (*Session, error) {
	claims, err := a.refresh.Verify(reqctx.Get(ctx).Cookie(RefreshTokenCookie))
	if err != nil || claims.Family == "" || claims.ID == "" {
		return nil, gqlerr.NotAuthenticated()
	}

	user, err := a.validUser(ctx, claims)
	if err != nil {
		return nil, err
	}

	return &Session{User: user, ID: claims.Family, TokenID: claims.ID, Version: claims.Version}, nil
}

func (a *Auth) validUser(ctx context.Context, claims *Claims) (*model.User, error) {
	current, err := a.versions.Current(ctx, claims.Subject)
	if err != nil {
		return nil, err
	}

	if claims.Version != current {
		return nil, gqlerr.NotAuthenticated()
	}

	user, err := a.users.FindUnique(ctx, &commonspb.Id{Id: claims.Subject})
	if gqlerr.IsNotFound(err) {
		return nil, gqlerr.NotAuthenticated()
	}

	if err != nil {
		return nil, err
	}

	return model.UserFrom(user), nil
}

// TokenVersion is the account's current token version, which StartSession can start a session under.
func (a *Auth) TokenVersion(ctx context.Context, userID string) (int, error) {
	return a.versions.Current(ctx, userID)
}

// RevokeAllSessions revokes every session of the account, and its access tokens, and starts a new session for the
// caller, so that a change of email or password signs out every other device (and anyone holding a stolen token) but
// not the one that made it.
func (a *Auth) RevokeAllSessions(ctx context.Context, user *model.User) error {
	version, err := a.versions.RevokeAll(ctx, user.ID)
	if err != nil {
		return err
	}

	return a.StartSession(ctx, user, version)
}

// RevokeSessions revokes every session of the account, and its access tokens, as after a password reset: no one stays
// signed in.
func (a *Auth) RevokeSessions(ctx context.Context, userID string) error {
	_, err := a.versions.RevokeAll(ctx, userID)

	return err
}

// RotateSession replaces the refresh token presented with a new one, and sets the cookies. It returns false, and
// revokes the session, if the token presented had already been replaced: refresh tokens are single use.
func (a *Auth) RotateSession(ctx context.Context, session *Session) (bool, error) {
	// Under the version the token was checked against, so that a revocation in between still revokes the new token
	refreshToken, tokenID, expires, err := a.signRefreshToken(session.User, session.ID, session.Version)
	if err != nil {
		return false, err
	}

	rotated, err := a.sessions.Rotate(ctx, session.ID, session.TokenID, tokenID, time.Until(expires))
	if err != nil || !rotated {
		return false, err
	}

	accessToken, err := a.signAccessToken(session.User, session.Version)
	if err != nil {
		return false, err
	}

	a.SetCookies(ctx, Tokens{AccessToken: accessToken, RefreshToken: refreshToken})

	return true, nil
}

// EndSession revokes the session of the request's refresh token, at logout. An invalid or expired token has nothing
// left to revoke.
func (a *Auth) EndSession(ctx context.Context) error {
	claims, err := a.refresh.Verify(reqctx.Get(ctx).Cookie(RefreshTokenCookie))
	if err != nil || claims.Family == "" {
		return nil //nolint:nilerr // nothing to revoke
	}

	return a.sessions.Revoke(ctx, claims.Family)
}

// StartSession starts a session, at login, and sets its cookies: under the account's token version read before its
// password was checked, so that a password reset that changes the password meanwhile, and then revokes, revokes this
// session too.
func (a *Auth) StartSession(ctx context.Context, user *model.User, version int) error {
	session := newID()

	refreshToken, tokenID, expires, err := a.signRefreshToken(user, session, version)
	if err != nil {
		return err
	}

	if err := a.sessions.Start(ctx, session, tokenID, time.Until(expires)); err != nil {
		return err
	}

	accessToken, err := a.signAccessToken(user, version)
	if err != nil {
		return err
	}

	a.SetCookies(ctx, Tokens{AccessToken: accessToken, RefreshToken: refreshToken})

	return nil
}

func (a *Auth) signAccessToken(user *model.User, version int) (string, error) {
	token, _, err := a.access.Sign(Claims{RegisteredClaims: jwt.RegisteredClaims{Subject: user.ID}, User: user.ID, Version: version})

	return token, err
}

func (a *Auth) signRefreshToken(user *model.User, session string, version int) (string, string, time.Time, error) {
	tokenID := newID()
	token, expires, err := a.refresh.Sign(Claims{RegisteredClaims: jwt.RegisteredClaims{Subject: user.ID, ID: tokenID}, Family: session, Version: version})

	return token, tokenID, expires, err
}

// SetCookies sets the auth cookies on the response.
func (a *Auth) SetCookies(ctx context.Context, tokens Tokens) {
	a.setCookie(ctx, AccessTokenCookie, tokens.AccessToken, AccessTokenTTL)
	a.setCookie(ctx, RefreshTokenCookie, tokens.RefreshToken, RefreshTokenTTL)
}

// ClearCookies clears the auth cookies.
func (a *Auth) ClearCookies(ctx context.Context) {
	a.setCookie(ctx, AccessTokenCookie, "", 0)
	a.setCookie(ctx, RefreshTokenCookie, "", 0)
}

// Sets an auth cookie: HTTP only, so that scripts cannot read it; SameSite=Strict, so that browsers never send it with
// a request from another site; and Secure in production, so that it only travels over HTTPS.
func (a *Auth) setCookie(ctx context.Context, name, value string, ttl time.Duration) {
	response := reqctx.Get(ctx).Response
	if response == nil {
		return
	}

	cookie := &http.Cookie{ //nolint:gosec // HttpOnly and SameSite always, Secure in production (HTTPS)
		Name:     name,
		Value:    value,
		Path:     CookiePath,
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		Secure:   a.secure,
		Expires:  time.Now().Add(ttl),
		MaxAge:   int(ttl.Seconds()),
	}

	if ttl == 0 {
		cookie.MaxAge = -1
		cookie.Expires = time.Unix(0, 0)
	}

	response.SetCookie(cookie)
}
