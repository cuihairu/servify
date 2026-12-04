// Visitor token issuance and WS handshake validation (M3 mobile SDK
// companion §10 #2 / design doc D6): the host backend holds a service API key
// and calls /api/v1/guest/session to exchange for a short-lived HS256 token
// bound to a session_id; the hub validates it when the SDK handshakes at
// /api/v1/ws?access_token=. Issuance and validation reuse jwt.secret (one
// trust domain: this service signs and verifies its own tokens). Issuance does
// not require the session row to exist — the row is created when the first
// message persists, and the guest token binds the client session_id string
// itself.
package delivery

import (
	"errors"
	"strings"
	"time"

	platformauth "servify/apps/server/internal/platform/auth"
)

// DefaultGuestTokenTTL is the default visitor token lifetime; a non-positive
// configured ttl normalizes to it.
const DefaultGuestTokenTTL = 24 * time.Hour

// GuestTokenIssuer is the narrow contract for visitor token issuance (the
// handlers layer depends on this interface).
type GuestTokenIssuer interface {
	IssueGuestToken(sessionID string) (token string, expiresAt int64, err error)
}

// GuestTokenService is the production issuer: stateless (secret + ttl
// suffice), no persistence.
type GuestTokenService struct {
	secret string
	ttl    time.Duration
}

// NewGuestTokenService creates the issuer. A blank secret is rejected outright
// (the assembly layer already blocks default secrets via the
// production/staging config gate; this guards against paths that build the
// Runtime directly bypassing config); a non-positive ttl normalizes to
// DefaultGuestTokenTTL.
func NewGuestTokenService(secret string, ttl time.Duration) (*GuestTokenService, error) {
	if strings.TrimSpace(secret) == "" {
		return nil, errors.New("guest token issuer requires a non-empty jwt secret")
	}
	if ttl <= 0 {
		ttl = DefaultGuestTokenTTL
	}
	return &GuestTokenService{secret: secret, ttl: ttl}, nil
}

// IssueGuestToken issues a visitor token bound to sessionID and returns the
// token with its expiry as Unix seconds.
func (s *GuestTokenService) IssueGuestToken(sessionID string) (string, int64, error) {
	return platformauth.SignGuestToken(s.secret, sessionID, s.ttl, time.Now())
}

// NewGuestTokenValidator returns the WS handshake validation closure
// (injected via hub.SetTokenValidator, signature
// func(sessionID, accessToken string) error): three layers — signature,
// freshness, and session binding. A valid token bound to another session is
// still rejected, preventing a session-A token from handshaking session B.
func NewGuestTokenValidator(secret string) func(sessionID, accessToken string) error {
	return func(sessionID, accessToken string) error {
		claims, err := platformauth.ParseGuestToken(secret, accessToken, time.Now())
		if err != nil {
			return err
		}
		if claims.SessionID != sessionID {
			return errors.New("guest token is bound to a different session")
		}
		return nil
	}
}
