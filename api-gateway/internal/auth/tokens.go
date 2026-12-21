package auth

import (
	"errors"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

// How long tokens last: an access token half an hour, and a refresh token two days, so that a session survives two
// days without a visit (each refresh starting the two days again) while an access token stays short-lived. Each
// cookie lasts as long as its token.
const (
	AccessTokenTTL  = 30 * time.Minute
	RefreshTokenTTL = 48 * time.Hour
)

// Claims are what a token says: its account (sub), the account's token version it was issued under (ver), and for a
// refresh token its session (fam) and itself (jti). No email or other personal data: a token can be decoded by anyone
// who holds it.
type Claims struct {
	jwt.RegisteredClaims
	User    string `json:"user,omitempty"`
	Version int    `json:"ver"`
	Family  string `json:"fam,omitempty"`
}

// Signer signs and verifies one kind of token (access or refresh) with HS256.
type Signer struct {
	secret   []byte
	issuer   string
	audience string
	ttl      time.Duration
	now      func() time.Time
}

// NewSigner is a signer of tokens with a secret, an issuer and an audience, which last ttl.
func NewSigner(secret, issuer, audience string, ttl time.Duration) *Signer {
	return &Signer{secret: []byte(secret), issuer: issuer, audience: audience, ttl: ttl, now: time.Now}
}

// Sign signs claims, adding the issuer, the audience, the issue time and the expiry.
func (s *Signer) Sign(claims Claims) (string, time.Time, error) {
	now := s.now()
	expires := now.Add(s.ttl)

	claims.Issuer = s.issuer
	if s.audience != "" {
		claims.Audience = jwt.ClaimStrings{s.audience}
	}

	claims.IssuedAt = jwt.NewNumericDate(now)
	claims.ExpiresAt = jwt.NewNumericDate(expires)

	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(s.secret)

	return token, expires, err
}

// Verify is the claims of a token that is signed with the secret, not expired, and of the issuer and audience.
func (s *Signer) Verify(token string) (*Claims, error) {
	if token == "" {
		return nil, errors.New("no token")
	}

	options := []jwt.ParserOption{jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}), jwt.WithExpirationRequired(), jwt.WithTimeFunc(s.now)}
	if s.issuer != "" {
		options = append(options, jwt.WithIssuer(s.issuer))
	}

	if s.audience != "" {
		options = append(options, jwt.WithAudience(s.audience))
	}

	claims := &Claims{}

	if _, err := jwt.ParseWithClaims(token, claims, func(*jwt.Token) (any, error) { return s.secret, nil }, options...); err != nil {
		return nil, err
	}

	if claims.Subject == "" {
		return nil, errors.New("no subject")
	}

	return claims, nil
}

func newID() string {
	return uuid.NewString()
}
