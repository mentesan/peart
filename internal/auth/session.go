// SPDX-License-Identifier: AGPL-3.0-only

package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"time"
)

// Surface is which HTTP surface a session belongs to, matching the CHECK on session.surface in
// migrations/0001_init.sql. ADR 0007's whole reason to exist is that these two never share
// anything -- a router, a handler, a session -- and Surface is what keeps that true in this
// package: every session-related value in this file is scoped to exactly one.
type Surface string

const (
	SurfaceInternal Surface = "internal"
	SurfacePortal   Surface = "portal"
)

// sessionTokenBytes is 256 bits, docs/security.md section 3.3's explicit requirement.
const sessionTokenBytes = 32

// GenerateSessionToken returns a new, cryptographically random session token: 256 bits from
// crypto/rand, base64url encoded so it is safe to use directly as a cookie value with no further
// escaping. The caller persists only HashSessionToken's output; the raw token exists nowhere but
// this return value and, briefly, the client's cookie -- matching session.token_hash's own comment
// in the schema, "armazenado no banco apenas como hash."
func GenerateSessionToken() (string, error) {
	buf := make([]byte, sessionTokenBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("auth: generate session token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// HashSessionToken returns the hex SHA-256 of token: session.token_hash's stored form, and the
// value idx_session_token's unique index looks sessions up by directly. Unlike password hashing, a
// session token already carries 256 bits of uniform entropy of its own -- there is no offline
// dictionary to defend against the way Argon2id defends passwords, only recovering the token from a
// database read, and a deterministic hash is what makes looking a session up by its hash possible
// at all; Argon2id's random salt would make that lookup impossible by design.
func HashSessionToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// TokenMatches reports whether token hashes to storedHash, compared in constant time.
// docs/security.md section 3.2's "comparação de hash e de token usa comparação em tempo constante"
// names token comparison specifically; this is that comparison, for whichever caller in
// internal/store ends up verifying a token against an already-fetched row rather than relying
// solely on an indexed exact-match lookup.
func TokenMatches(token, storedHash string) bool {
	computed := HashSessionToken(token)
	return subtle.ConstantTimeCompare([]byte(computed), []byte(storedHash)) == 1
}

// Timeouts configures how long a session stays valid. docs/security.md section 3.3 requires both
// to be configurable and requires both: Inactivity alone lets a session live forever as long as
// something keeps touching it, and Absolute alone lets an idle, stolen session sit valid for its
// full lifetime with nobody using it to notice.
type Timeouts struct {
	Inactivity time.Duration
	Absolute   time.Duration
}

// DefaultTimeouts is what internal/config.Config.SessionTimeouts falls back to when an operator
// leaves session.inactivity_timeout or session.absolute_timeout unset in config.yaml: 1 hour idle,
// 12 hours absolute. Reported directly: 30 minutes idle (this package's own original default)
// clipped mid-task work with no server round trip of its own to renew it -- annotating pasted
// evidence (drawing a redaction, a note) is exactly that, purely client-side until "save" is
// clicked. 1 hour is still well inside what OWASP's Session Management Cheat Sheet allows for a
// system handling sensitive data, and MaxInactivityTimeout below is the ceiling a config file is
// allowed to push it out to.
var DefaultTimeouts = Timeouts{
	Inactivity: 1 * time.Hour,
	Absolute:   12 * time.Hour,
}

// MaxInactivityTimeout is the longest session.inactivity_timeout internal/config.Config.Validate
// accepts: a config file can raise the idle timeout past DefaultTimeouts' own 1 hour, but not
// without bound -- a session forgotten on an unlocked machine is still real exposure to client
// vulnerability data, evidence and credentials found during an engagement, the highest-value asset
// this system holds (docs/security.md section 2.1).
const MaxInactivityTimeout = 4 * time.Hour

// SessionRecord mirrors the columns of one session row that this package's decisions -- validity,
// rotation, bulk revocation -- actually need. internal/store, when it implements session
// persistence, is what scans a real row into one of these and writes one back; nothing in this file
// touches a database.
type SessionRecord struct {
	ID         string
	UserID     string
	Surface    Surface
	TokenHash  string
	IP         string
	UserAgent  string
	CreatedAt  time.Time
	LastSeenAt time.Time
	ExpiresAt  time.Time
	RevokedAt  *time.Time
}

// NewSession builds a brand new SessionRecord for userID on surface, generating its token and
// setting CreatedAt, LastSeenAt and ExpiresAt (CreatedAt plus timeouts.Absolute) from now. id is
// supplied by the caller -- domain.IDGenerator, the same as every other primary key in this
// codebase -- not generated here, so this function stays a pure, deterministic transformation of
// its arguments and is testable without a clock or a random ID source of its own.
func NewSession(id, userID string, surface Surface, ip, userAgent string, now time.Time, timeouts Timeouts) (SessionRecord, string, error) {
	token, err := GenerateSessionToken()
	if err != nil {
		return SessionRecord{}, "", err
	}
	return SessionRecord{
		ID:         id,
		UserID:     userID,
		Surface:    surface,
		TokenHash:  HashSessionToken(token),
		IP:         ip,
		UserAgent:  userAgent,
		CreatedAt:  now,
		LastSeenAt: now,
		ExpiresAt:  now.Add(timeouts.Absolute),
	}, token, nil
}

// IsValid reports whether s is still usable at now: not revoked, not past its absolute expiry, and
// not idle longer than timeouts.Inactivity since LastSeenAt.
func (s SessionRecord) IsValid(now time.Time, timeouts Timeouts) bool {
	if s.RevokedAt != nil {
		return false
	}
	if !now.Before(s.ExpiresAt) {
		return false
	}
	return now.Sub(s.LastSeenAt) <= timeouts.Inactivity
}

// Rotate returns a brand new session for the same user, surface, IP and user agent as old, with a
// fresh id, token and timeouts computed from now -- docs/security.md section 3.3's "rotação do
// identificador de sessão na autenticação, para eliminar fixação." A session that existed before
// authentication must not simply become authenticated in place: an attacker who fixed that pre-auth
// identifier onto a victim's browser (by sending them a link that sets it) would otherwise inherit
// the victim's authenticated session the moment they logged in. Rotate returns a full replacement
// rather than mutating old; revoking old is the caller's job, in the same transaction that persists
// the new record, so a session is never valid under two identifiers at once.
func Rotate(old SessionRecord, newID string, now time.Time, timeouts Timeouts) (SessionRecord, string, error) {
	return NewSession(newID, old.UserID, old.Surface, old.IP, old.UserAgent, now, timeouts)
}

// RevokeAll returns sessions with RevokedAt set to now for every entry not already revoked, leaving
// an already-revoked entry's original RevokedAt untouched. This is the decision behind
// docs/security.md section 3.3's "toda sessão do usuário é invalidada em troca de senha, em
// alteração de TOTP e em desativação da conta": the caller (internal/store, once it implements
// session persistence) is responsible for fetching one user's session rows and persisting the
// result this returns; keeping the decision itself free of any database call is what makes it
// testable as a plain transformation instead of only through an integration test.
func RevokeAll(sessions []SessionRecord, now time.Time) []SessionRecord {
	out := make([]SessionRecord, len(sessions))
	for i, s := range sessions {
		if s.RevokedAt == nil {
			revokedAt := now
			s.RevokedAt = &revokedAt
		}
		out[i] = s
	}
	return out
}

// CookieName returns the session cookie name for surface. docs/security.md section 3.1's "cookies
// de sessão usam nomes distintos... por superfície, de modo que um cookie do portal nunca seja
// enviado à aplicação interna" is, in the real deployment (ADR 0007: two processes, two ports, same
// possible domain), mostly enforced right here: RFC 6265 cookie scoping does not consider port at
// all, so both surfaces' cookies can genuinely arrive in the same request when they share a domain,
// and the only thing stopping a handler from trusting the wrong one is that it only ever asks for
// its own cookie by this name. See SessionTokenFromRequest.
func CookieName(surface Surface) string {
	if surface == SurfacePortal {
		return "peart_portal_session"
	}
	return "peart_session"
}

// CookiePath returns the session cookie's Path attribute for surface, distinct per surface as a
// second layer on top of CookieName: it does nothing extra in the two-port deployment ADR 0007
// describes (Path does not depend on port either), but it does real work in a reverse-proxied
// deployment that fronts both surfaces on one origin under different path prefixes, matching the
// "/portal/..." convention api/openapi-portal.yaml already uses for the portal's own routes. See
// TestPortalCookieNotSentToInternalPathThroughRealCookieJar.
func CookiePath(surface Surface) string {
	if surface == SurfacePortal {
		return "/portal"
	}
	return "/"
}

// NewSessionCookie builds the http.Cookie to send a client for token on surface, expiring at
// expires, with every attribute docs/security.md section 3.3 requires: HttpOnly (unreachable from
// JavaScript, so no XSS turns into direct token theft), Secure when secureTransport (never sent
// over plain HTTP once this deployment actually has HTTPS to send it over) and SameSite=Lax
// (docs/security.md section 3.3's first layer of CSRF defense, alongside a synchronized token on
// state-changing requests that a later task adds).
//
// secureTransport must reflect whether this connection is actually TLS, or is behind a reverse
// proxy that terminates TLS on its behalf -- the same parameter and the same reasoning as
// httpapi.SecurityHeaders's own secureTransport (that doc comment explains the HSTS side of this).
// Hardcoding Secure: true regardless was a real bug, not just an inconsistency: Chrome and Firefox
// both grant http://localhost the same "potentially trustworthy" exception a real TLS origin gets,
// so a Secure cookie set there is still stored and sent -- Safari does not grant that exception and
// silently drops it, so a plain-HTTP local deployment (config.yaml's own tls: false) never actually
// established a session in Safari at all, no matter how many times sign-in appeared to succeed.
func NewSessionCookie(surface Surface, token string, expires time.Time, secureTransport bool) *http.Cookie {
	//nolint:gosec // G124 false positive: HttpOnly and SameSite are literal true/Lax right below,
	// and Secure is not missing, it is driven by secureTransport -- gosec's own pattern match
	// cannot evaluate that variable statically, exactly the doc comment above this function
	// explains was a real bug (Secure: true, hardcoded) before it became this parameter.
	return &http.Cookie{
		Name:     CookieName(surface),
		Value:    token,
		Path:     CookiePath(surface),
		Expires:  expires,
		HttpOnly: true,
		Secure:   secureTransport,
		SameSite: http.SameSiteLaxMode,
	}
}

// ErrNoSessionCookie means r carries no cookie named CookieName(surface).
var ErrNoSessionCookie = errors.New("auth: request has no session cookie for this surface")

// SessionTokenFromRequest reads the raw token for surface out of r's cookies, using only
// CookieName(surface). A request that also carries the other surface's cookie -- which, per
// CookieName's own comment, a shared-domain deployment can genuinely deliver -- never leaks its
// value out through this function: nothing here ever inspects any cookie by any name but the one
// surface asked for.
func SessionTokenFromRequest(r *http.Request, surface Surface) (string, error) {
	c, err := r.Cookie(CookieName(surface))
	if err != nil {
		return "", ErrNoSessionCookie
	}
	return c.Value, nil
}
