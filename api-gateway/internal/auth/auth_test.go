package auth

import (
	"context"
	"encoding/base64"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/benjsicam/react-golang-graphql-microservices/api-gateway/graph/model"
	"github.com/benjsicam/react-golang-graphql-microservices/api-gateway/internal/reqctx"
)

func TestPasswords(t *testing.T) {
	p := &Passwords{}

	hash, err := p.Hash("correct horse battery")
	if err != nil {
		t.Fatal(err)
	}

	if !p.Compare("correct horse battery", hash) || p.Compare("wrong horse battery", hash) {
		t.Fatal("compare")
	}

	if p.CompareDummy("anything") {
		t.Fatal("the dummy hash matched")
	}

	for _, bad := range []string{"short", strings.Repeat("é", 37)} {
		if _, err := p.Hash(bad); err == nil {
			t.Errorf("hashed %q", bad)
		}
	}
}

// A session survives two days without a visit, as long as its refresh cookie, and an access token lasts half an hour,
// as long as its own; a refresh token carries no email.
func TestSessionTokens(t *testing.T) {
	a := New(Options{AccessSecret: "access", RefreshSecret: "refresh", Issuer: "issuer", Audience: "audience"}, nil, nil, slog.Default())
	user := &model.User{ID: "user-id", Email: "jane@example.com"}

	accessToken, err := a.signAccessToken(user, 1)
	if err != nil {
		t.Fatal(err)
	}

	refreshToken, _, _, err := a.signRefreshToken(user, "session", 1)
	if err != nil {
		t.Fatal(err)
	}

	for token, want := range map[string]struct {
		signer *Signer
		ttl    time.Duration
	}{accessToken: {a.access, 30 * time.Minute}, refreshToken: {a.refresh, 48 * time.Hour}} {
		claims, err := want.signer.Verify(token)
		if err != nil {
			t.Fatal(err)
		}

		if lifetime := claims.ExpiresAt.Sub(claims.IssuedAt.Time); lifetime != want.ttl {
			t.Errorf("a token lasts %v, want %v", lifetime, want.ttl)
		}
	}

	if payload, _ := base64.RawURLEncoding.DecodeString(strings.Split(refreshToken, ".")[1]); strings.Contains(string(payload), "jane@example.com") {
		t.Errorf("the refresh token carries the email: %s", payload)
	}

	w := httptest.NewRecorder()
	a.SetCookies(reqctx.With(context.Background(), &reqctx.Request{Response: reqctx.NewResponse(w)}), Tokens{AccessToken: accessToken, RefreshToken: refreshToken})

	maxAges := map[string]int{}
	for _, cookie := range w.Result().Cookies() {
		maxAges[cookie.Name] = cookie.MaxAge
	}

	if maxAges[AccessTokenCookie] != 1800 || maxAges[RefreshTokenCookie] != 172800 {
		t.Errorf("cookies last %v", maxAges)
	}
}

func TestTokens(t *testing.T) {
	signer := NewSigner("secret", "issuer", "audience", AccessTokenTTL)

	token, expires, err := signer.Sign(Claims{RegisteredClaims: jwt.RegisteredClaims{Subject: "user-id"}, Version: 3})
	if err != nil {
		t.Fatal(err)
	}

	if time.Until(expires) > AccessTokenTTL || time.Until(expires) < AccessTokenTTL-time.Minute {
		t.Fatalf("expires %v", expires)
	}

	claims, err := signer.Verify(token)
	if err != nil || claims.Subject != "user-id" || claims.Version != 3 {
		t.Fatalf("claims %+v, %v", claims, err)
	}

	for name, other := range map[string]*Signer{
		"secret":   NewSigner("other", "issuer", "audience", AccessTokenTTL),
		"issuer":   NewSigner("secret", "other", "audience", AccessTokenTTL),
		"audience": NewSigner("secret", "issuer", "other", AccessTokenTTL),
	} {
		if _, err := other.Verify(token); err == nil {
			t.Errorf("verified with another %s", name)
		}
	}

	expired := NewSigner("secret", "issuer", "audience", AccessTokenTTL)
	expired.now = func() time.Time { return time.Now().Add(AccessTokenTTL + time.Minute) }

	if _, err := expired.Verify(token); err == nil {
		t.Fatal("verified an expired token")
	}
}
