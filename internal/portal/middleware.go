// SPDX-License-Identifier: AGPL-3.0-only

package portal

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"log/slog"
	"net/http"
	"runtime/debug"
	"sync"
	"time"

	"github.com/mentesan/peart/internal/config"
)

// Middleware is the standard net/http wrapping shape every function in this file returns (or, for
// SecurityHeaders and RateLimiter, produces once given its parameters). This is a deliberate,
// separate copy of internal/httpapi's middleware, not a shared import: see router.go's own comment
// on why, and ADR 0007's explicit acceptance of "dois conjuntos de middleware" as the cost of
// keeping the portal process from depending on anything in the internal surface's package.
type Middleware func(http.Handler) http.Handler

// Chain composes mw into a single Middleware, applied outermost first: Chain(a, b, c)(h) behaves as
// a(b(c(h))). List the outermost concern (Recover, so it can catch a panic anywhere inside
// everything else) first and the innermost last.
func Chain(mw ...Middleware) Middleware {
	return func(final http.Handler) http.Handler {
		h := final
		for i := len(mw) - 1; i >= 0; i-- {
			h = mw[i](h)
		}
		return h
	}
}

// ---------------------------------------------------------------------------------------------
// Security headers
// ---------------------------------------------------------------------------------------------

// permissionsPolicyValue denies every sensitive browser feature this surface's own pages have no
// legitimate use for.
//
// It no longer names the FLoC opt-out, for the reason internal/httpapi's constant of the same name
// spells out: the browser dropped the feature, so naming it buys nothing and costs a security log
// entry on every page load. The two surfaces deny the same set deliberately, and each has its own
// exact-set test, because neither inherits the other's header.
const permissionsPolicyValue = "camera=(), microphone=(), geolocation=(), payment=(), usb=()"

// SecurityHeaders sets the fixed set of headers docs/security.md section 11 requires, on both
// surfaces: CSP, X-Content-Type-Options, Referrer-Policy and Permissions-Policy unconditionally,
// plus Strict-Transport-Security when secureTransport is true.
//
// importMapScriptHash is the CSP script-src exemption for the portal's own inline
// `<script type="importmap">` block, the same mechanism internal/httpapi.SecurityHeaders uses --
// but passed in here rather than computed from a hardcoded web/portal import, because task 8.11
// (this file) is built before task 8.14 creates web/portal/ at all. Pass "" until then: with no
// pages served yet, script-src 'self' alone is correct and there is nothing to exempt. Task 8.14
// updates the call site to pass the real hash once web/portal/importmap.go exists, the same way an
// ordinary call site changes when the value it depends on starts existing -- not a placeholder to
// clean up later.
//
// secureTransport must reflect whether this connection is actually TLS, or is behind a reverse
// proxy that terminates TLS on its behalf.
func SecurityHeaders(importMapScriptHash string, secureTransport bool) Middleware {
	scriptSrc := "script-src 'self'"
	if importMapScriptHash != "" {
		scriptSrc += " " + importMapScriptHash
	}
	cspHeaderValue := "default-src 'self'; " + scriptSrc + "; style-src 'self'; img-src 'self'; " +
		"object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'"

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			h := w.Header()
			h.Set("Content-Security-Policy", cspHeaderValue)
			h.Set("X-Content-Type-Options", "nosniff")
			h.Set("Referrer-Policy", "no-referrer")
			h.Set("Permissions-Policy", permissionsPolicyValue)
			if secureTransport {
				h.Set("Strict-Transport-Security", "max-age=63072000; includeSubDomains")
			}
			next.ServeHTTP(w, r)
		})
	}
}

// ---------------------------------------------------------------------------------------------
// CSRF
// ---------------------------------------------------------------------------------------------

// csrfCookieName and csrfHeaderName deliberately differ from internal/httpapi's "peart_csrf": RFC
// 6265 cookie scoping does not consider port, so a deployment that fronts both surfaces on the
// same domain (ADR 0007's own caveat, also the reason auth.CookieName branches per surface) can
// genuinely deliver the internal surface's CSRF cookie to a portal request and vice versa. Naming
// this surface's cookie distinctly keeps that collision from being possible at all, rather than
// relying on both surfaces happening to agree on the same double-submit value.
const csrfCookieName = "peart_portal_csrf"
const csrfHeaderName = "X-CSRF-Token"

// CSRF is the portal's own double-submit token check, on top of the session cookie's own
// SameSite=Lax: a token readable by same-origin JavaScript in a cookie and echoed back in a header
// on every state-changing request. The portal has no route that accepts a bearer token -- every
// request is either anonymous or cookie-authenticated -- and so has never had an
// Authorization-header bypass branch. Neither surface has one now: task
// THE-BYPASS-GOES-WITH-THE-FEATURE-THAT-NEVER-CAME removed the internal surface's, which this
// comment used to contrast itself against, because the token authentication it was written for
// never existed.
//
// The cookie's Path is "/", not "/portal": unlike the session cookie (auth.CookiePath, HttpOnly,
// never read by JavaScript, only ever attached to a request automatically), this cookie exists
// specifically so same-origin script can read it back into the header -- and a browser only
// exposes a cookie through document.cookie to a page whose own path the cookie's Path attribute
// covers. web/portal's pages are served from the bare root while the API lives under
// /portal/api/v1 (cmd/peart-portal's own apiPrefix); a cookie scoped to "/portal" is invisible to
// document.cookie on every page this surface actually ships, which is exactly the bug task 8.14's
// own browser test caught: logout failed with 403 "missing or invalid CSRF token" because
// web/portal/js/api.js could never see the cookie it needed to echo back. Path "/" still reaches
// every request under apiPrefix (a prefix match), so this loses nothing CSRF needs.
//
// secureTransport mirrors SecurityHeaders's own parameter, and for the same reason internal/httpapi
// .CSRF now takes one too: the cookie's own Secure flag must match whether this connection is
// actually TLS-capable, not be hardcoded true, or Safari (which does not grant http://localhost the
// same "potentially trustworthy" exception Chrome and Firefox do) silently drops the cookie this
// middleware just set, and the very first state-changing request -- sign-in itself -- 403s with
// "missing or invalid CSRF token".
func CSRF(secureTransport bool) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			cookie, err := r.Cookie(csrfCookieName)
			if err != nil || cookie.Value == "" {
				if token, genErr := generateCSRFToken(); genErr == nil {
					//nolint:gosec // G124 false positive x2: Secure is driven by secureTransport
					// (not missing, gosec's own pattern match cannot evaluate a variable), and
					// HttpOnly's own absence is the documented, deliberate point of this cookie
					// right below, not an oversight. The second flagged line, cookie = &http.Cookie
					// {Value: token}, is never sent anywhere at all -- a local bookkeeping value,
					// read back at cookie.Value below, not a response cookie.
					http.SetCookie(w, &http.Cookie{
						Name:     csrfCookieName,
						Value:    token,
						Path:     "/",
						Secure:   secureTransport,
						SameSite: http.SameSiteLaxMode,
						// Deliberately not HttpOnly: the whole point is that same-origin script can
						// read this value back and put it in the header, which is what an attacker's
						// cross-site page cannot do.
					})
					// G124 false positive: never sent anywhere, a local bookkeeping value read back
					// at cookie.Value below, not a response cookie.
					cookie = &http.Cookie{Value: token} //nolint:gosec
				}
			}

			if !isSafeMethod(r.Method) {
				header := r.Header.Get(csrfHeaderName)
				if cookie == nil || header == "" || subtle.ConstantTimeCompare([]byte(header), []byte(cookie.Value)) != 1 {
					WriteProblem(w, Forbidden("missing or invalid CSRF token"))
					return
				}
			}

			next.ServeHTTP(w, r)
		})
	}
}

func isSafeMethod(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return true
	}
	return false
}

func generateCSRFToken() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

// ---------------------------------------------------------------------------------------------
// Rate limiting
// ---------------------------------------------------------------------------------------------

// RateLimiter is a simple in-memory, per-key fixed-window request counter: at most Limit requests
// per Window for a given key, refusing the rest with 429 until the window rolls over. Login and
// TOTP completion are this surface's own expensive, attacker-reachable routes -- docs/security.md
// section 11's "limitação de taxa nas rotas de autenticação" applies to the portal exactly as it
// does to the internal surface.
type RateLimiter struct {
	Limit  int
	Window time.Duration

	mu      sync.Mutex
	buckets map[string]*bucket
}

type bucket struct {
	count      int
	windowEnds time.Time
}

// NewRateLimiter returns a RateLimiter allowing at most limit requests per window, per key.
func NewRateLimiter(limit int, window time.Duration) *RateLimiter {
	return &RateLimiter{Limit: limit, Window: window, buckets: make(map[string]*bucket)}
}

// Allow reports whether one more request for key is permitted at now, incrementing key's count
// either way.
func (rl *RateLimiter) Allow(key string, now time.Time) bool {
	rl.mu.Lock()
	defer rl.mu.Unlock()

	b, ok := rl.buckets[key]
	if !ok || now.After(b.windowEnds) {
		b = &bucket{windowEnds: now.Add(rl.Window)}
		rl.buckets[key] = b
	}
	b.count++
	return b.count <= rl.Limit
}

// Middleware refuses a request whose client IP has exceeded rl's limit within the current window.
func (rl *RateLimiter) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !rl.Allow(config.ClientIPFrom(r), time.Now()) {
			WriteProblem(w, TooManyRequests("rate limit exceeded, try again later"))
			return
		}
		next.ServeHTTP(w, r)
	})
}

// ---------------------------------------------------------------------------------------------
// Access log
// ---------------------------------------------------------------------------------------------

// AccessLog writes one structured log line per request: method, path, status, remote IP, duration
// and the route's declared Authorization. It never logs the query string, request body or response
// body: the same rule as the audit trail's own -- identifiers and counters, never content -- and
// this surface's traffic is, by ADR 0007's own framing, the most internet-exposed in the system.
func AccessLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}

		next.ServeHTTP(rec, r)

		authz, _ := AuthorizationFromContext(r.Context())
		slog.InfoContext(r.Context(), "portal http request",
			"method", r.Method,
			"path", r.URL.Path,
			"status", rec.status,
			"remote_ip", config.ClientIPFrom(r),
			"duration_ms", time.Since(start).Milliseconds(),
			"authorization", authz.String(),
		)
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

// ---------------------------------------------------------------------------------------------
// Panic recovery
// ---------------------------------------------------------------------------------------------

// Recover catches a panic anywhere in the handler it wraps, logs the panic value and a stack trace
// via slog, and writes the same generic 500 Problem InternalError produces -- never the panic value
// or the stack itself, which stay in the log only. Place it outermost in Chain so it can catch a
// panic from any other middleware too, not only from the final handler.
func Recover(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				correlationID := correlationIDFrom(r.Context())
				slog.ErrorContext(r.Context(), "panic recovered",
					"correlation_id", correlationID,
					"panic", fmt.Sprint(rec),
					"stack", string(debug.Stack()),
				)
				WriteProblem(w, internalProblem(correlationID))
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// ---------------------------------------------------------------------------------------------
// Authentication
// ---------------------------------------------------------------------------------------------

// actorContextKey is where RequireSession stores the Actor it resolved, for a handler further down
// the chain to read back with ActorFromContext.
type actorContextKey int

const actorContextKeyValue actorContextKey = 0

// RequireSession returns a Middleware that resolves the caller's portal session through auth --
// AuthService.Authenticate -- before running next, refusing with 401 when Authenticate fails. It
// is meant for the "authenticated" branch of the route dispatch task 8.12 builds on top of Router:
// a route declared Public() never runs behind this middleware, since it has no session to check in
// the first place.
//
// This does not consult Authorization from the request context itself: task 8.12's own dispatch
// decides, per route, whether to wrap a handler with RequireSession, using the same Authorization
// value Router.Build already validated exists.
func RequireSession(auth *AuthService) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			actor, err := auth.Authenticate(r.Context(), r, time.Now())
			if err != nil {
				WriteProblem(w, Unauthorized("no valid session"))
				return
			}
			ctx := context.WithValue(r.Context(), actorContextKeyValue, actor)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// ActorFromContext returns the Actor RequireSession resolved for the request that produced ctx,
// and whether one was found at all. The false case is a handler reached through a Public() route,
// or a handler invoked directly in a test without going through RequireSession.
func ActorFromContext(ctx context.Context) (Actor, bool) {
	actor, ok := ctx.Value(actorContextKeyValue).(Actor)
	return actor, ok
}
