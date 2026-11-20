// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"log/slog"
	"net/http"
	"runtime/debug"
	"sync"
	"time"

	"github.com/mentesan/peart/web"

	"github.com/mentesan/peart/internal/config"
)

// Middleware is the standard net/http wrapping shape every function in this file returns (or, for
// SecurityHeaders and RateLimiter, produces once given its parameters).
type Middleware func(http.Handler) http.Handler

// Chain composes mw into a single Middleware, applied outermost first: Chain(a, b, c)(h) behaves as
// a(b(c(h))). Callers list the outermost concern (Recover, so it can catch a panic anywhere inside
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

// importMapScriptHash is the CSP script-src exemption for the one inline script every page that
// imports from "lit" embeds: its own `<script type="importmap">` block, byte for byte
// web.ImportMapScriptContent (web/importmap.go explains why an inline, hash-allowlisted import map
// is what this architecture needs, and web/vendor/MANIFEST.md records the empirical test that ruled
// out an external one). CSP hashes a script's exemption from the literal bytes between its tags, so
// this is computed from that exact constant rather than copied by hand, keeping the header and every
// page's own inline block from silently drifting apart.
var importMapScriptHash = func() string {
	sum := sha256.Sum256([]byte(web.ImportMapScriptContent))
	return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
}()

// cspHeaderValue is docs/security.md section 11's Content-Security-Policy, spelled out with no
// unsafe-inline and no unsafe-eval anywhere: CLAUDE.md invariant 14 calls this a front-end
// architecture restriction, not configuration, and the task's own framing warns it is "a regra mais
// violada por conveniência na fase 8" -- the day someone building the UI reaches for an inline
// onclick or a template compiled in the browser. This header is what makes that fail instead of
// quietly working. script-src's one hash exemption is importMapScriptHash, never 'unsafe-inline'.
var cspHeaderValue = "default-src 'self'; script-src 'self' " + importMapScriptHash + "; " +
	"style-src 'self'; img-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; " +
	"form-action 'self'"

// permissionsPolicyValue denies every sensitive browser feature this API's own pages have no
// legitimate use for.
//
// It no longer names the FLoC opt-out. FLoC was a proposal the browser dropped, so a current Chrome
// does not know that feature name and answers the header with a security log entry on every page
// load: an error in the console of an application whose CSP exists to keep that console empty,
// bought by denying a feature that no longer exists. The name itself is deliberately not written
// anywhere in this tree, so that searching for it stays a check that can fail rather than one this
// comment answers; task THE-POLICY-DOES-NOT-NAME-A-FEATURE-THE-BROWSER-DROPPED removed it.
//
// Which feature names are valid is the browser's decision and nobody else's, so this list ages on
// its own. Two things notice: the browser suite running in CI, which task
// THE-GATE-SAYS-WHEN-THE-BROWSER-NEVER-RAN made happen, and the exact-set test in
// middleware_test.go, which makes editing the list a visible decision in a diff.
const permissionsPolicyValue = "camera=(), microphone=(), geolocation=(), payment=(), usb=()"

// SecurityHeaders sets the fixed set of headers docs/security.md section 11 requires on every
// response, on both surfaces: CSP, X-Content-Type-Options, Referrer-Policy and Permissions-Policy
// unconditionally, plus Strict-Transport-Security when secureTransport is true.
//
// secureTransport must reflect whether this connection is actually TLS, or is behind a reverse
// proxy that terminates TLS on its behalf: sending HSTS over a connection that is not, and will
// never be, HTTPS-capable would instruct the browser to upgrade future requests to a scheme this
// deployment cannot serve, turning the site unreachable rather than more secure.
func SecurityHeaders(secureTransport bool) Middleware {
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

const csrfCookieName = "peart_csrf"
const csrfHeaderName = "X-CSRF-Token"

// CSRF is docs/security.md section 3.3's second layer, on top of the session cookie's own
// SameSite=Lax: a double-submit token, readable by same-origin JavaScript in a cookie and echoed
// back in a header on every state-changing request. A cross-site page forging a request gets the
// cookie attached automatically by the browser (what SameSite=Lax already mostly prevents for
// POST) but cannot read its value to also set the header, since reading a cookie's value requires
// running same-origin script.
//
// There is no exemption for an Authorization header, and the absence is the point. This check used
// to skip entirely whenever that header named a token scheme, justified by a sentence
// docs/security.md carried about API authentication by token -- which no code in this repository
// ever implemented. Nothing authenticated a token, so the header was not a credential; it was a
// switch that turned the check off for every state-changing route behind this middleware, and the
// only thing standing in the way of using it was the absence of a CORS policy. If token
// authentication ever arrives, the exemption comes back with the authenticator that makes it true,
// never before it.
//
// secureTransport mirrors SecurityHeaders's own parameter, and for the same reason: the cookie's
// own Secure flag must match whether this connection is actually TLS-capable, not be hardcoded
// true. Chrome and Firefox both special-case http://localhost as "potentially trustworthy" and
// store a Secure cookie there anyway, which is what let this ship unnoticed; Safari does not grant
// that exception and silently drops a Secure cookie set over plain HTTP, so the cookie this
// middleware just set is never actually in the browser's jar, the next request's header is empty,
// and every state-changing request 403s with "missing or invalid CSRF token" -- reachable from the
// very first sign-in attempt, since the login POST is itself state-changing.
func CSRF(secureTransport bool) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			cookie, err := r.Cookie(csrfCookieName)
			if err != nil || cookie.Value == "" {
				if token, genErr := generateCSRFToken(); genErr == nil {
					//nolint:gosec // G124 false positive x2: Secure is driven by secureTransport
					// (not missing, gosec's own pattern match cannot evaluate a variable), and
					// HttpOnly's own absence is the documented, deliberate point of this cookie
					// right below, not an oversight.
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
// per Window for a given key, refusing the rest with 429 until the window rolls over. An in-process
// counter is deliberately enough here -- PEART is a single-process, self-hosted deployment, not a
// fleet behind a shared cache -- and resetting on restart is an acceptable cost for what this
// defends against (sustained abuse from one source), not a correctness bug.
//
// docs/security.md section 11: "limitação de taxa nas rotas de autenticação e nas rotas caras, com
// destaque para a geração de relatório." This type is deliberately not part of Chain or applied
// globally: a future task wraps it selectively around the specific routes that need it (login,
// report generation), each with its own Limiter instance and its own Limit/Window, once those
// routes exist.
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
// either way. Exported directly, in addition to Middleware, so the account/origin lockout logic in
// internal/auth/ratelimit.go and a route handler needing a non-HTTP check can both use the same
// counter shape without going through a fake http.Request.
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
// Session
// ---------------------------------------------------------------------------------------------

// SessionActor resolves the caller's internal session, if any, into an Actor attached to the
// request context (WithActor, actor.go) before running next -- the gap flagged since task 4.2,
// closed here. It is applied globally, in Chain, not per route: a request with no session, an
// unknown token, or an expired one simply reaches next with no Actor attached, exactly as if this
// middleware were not there at all. A Public route never needed one; an Authenticated or
// RequireRole route's own requireRole call (actor.go) is what turns the absence into 401 or 403 --
// this middleware only ever populates, it never itself refuses a request. See
// internal/webtest/session.go's sessionBridge, the test-only version this makes real: that one
// still exists because it also has to build synthetic sessions cmd/peart's login route now makes
// unnecessary for a real server, only for a test harness driving a browser directly.
func SessionActor(authSvc *AuthService) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			actor, err := authSvc.Authenticate(r.Context(), r, time.Now())
			if err != nil {
				next.ServeHTTP(w, r)
				return
			}
			next.ServeHTTP(w, r.WithContext(WithActor(r.Context(), actor)))
		})
	}
}

// ---------------------------------------------------------------------------------------------
// Access log
// ---------------------------------------------------------------------------------------------

// AccessLog writes one structured log line per request: method, path, status, remote IP, duration
// and the route's declared Authorization if one was found (AuthorizationFromContext, set by
// Router.Build). It never logs the query string, request body or response body: docs/security.md
// section 9's rule for the database audit trail -- identifiers and counters, never a value that
// could be content -- applies just as much to this access log, which is why only r.URL.Path is
// logged and never r.URL.RawQuery, a header value, or anything read from either body.
//
// Resolving the actual authenticated user, rather than just the declared authorization requirement,
// needs a real session lookup against persisted state that does not exist yet (the same gap flagged
// since task 4.2); until then this logs what a request itself carries, not who it turned out to be.
func AccessLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}

		next.ServeHTTP(rec, r)

		authz, _ := AuthorizationFromContext(r.Context())
		slog.InfoContext(r.Context(), "http request",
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
// or the stack itself, which stay in the log only. This is the task's own framing: "o middleware de
// panic devolve erro genérico e registra o rastreamento no log, sem vazá-lo na resposta." Place it
// outermost in Chain so it can catch a panic from any other middleware too, not only from the final
// handler.
//
// Like every recovery middleware built on net/http, it cannot undo a response a handler already
// started writing before it panicked: if headers or a body were already sent, this still runs and
// still logs, but the client sees whatever malformed mix of the original response and this one's
// attempt already went out. That limitation is inherent to http.ResponseWriter, not something this
// function can close.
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
