// SPDX-License-Identifier: AGPL-3.0-only

package portal

import (
	"context"
	"errors"
	"fmt"
	"net/http"
)

// authKind distinguishes the two shapes an Authorization can take on the portal surface.
// authKindInvalid is deliberately the zero value: an Authorization nobody constructed through
// Public or Authenticated -- a bare Authorization{}, or one built by copying a zero-value struct
// literal -- fails Router.Build for exactly that reason. See
// TestRouterBuildFailsOnRouteWithoutAuthorization.
type authKind int

const (
	authKindInvalid authKind = iota
	authKindPublic
	authKindAuthenticated
)

// Authorization is this surface's own copy of internal/httpapi's declared-authorization
// requirement: every route registered through Router names one, and the zero value is not a valid
// one. Unlike the internal surface, the portal has no role distinction to carry -- a client
// account is never an admin or a pentester -- so this type only ever says "public" or
// "authenticated," never a role list.
type Authorization struct {
	kind authKind
}

// Public declares a route reachable with no session at all: /healthz, and the two steps of login
// itself (a request cannot present a session cookie for a session it is still trying to create).
func Public() Authorization {
	return Authorization{kind: authKindPublic}
}

// Authenticated declares a route reachable only by a request carrying a valid portal session,
// checked by AuthService.Authenticate. Every route in api/openapi-portal.yaml other than /healthz,
// /auth/login and /auth/totp declares this.
func Authenticated() Authorization {
	return Authorization{kind: authKindAuthenticated}
}

func (a Authorization) valid() bool {
	return a.kind == authKindPublic || a.kind == authKindAuthenticated
}

// AllowsAnonymous reports whether a admits a request with no valid portal session.
func (a Authorization) AllowsAnonymous() bool {
	return a.kind == authKindPublic
}

// Router accumulates route registrations, each with its mandatory Authorization, and is the only
// path a handler in this package ever takes to reach a net/http.ServeMux. This is a deliberate,
// separate copy of internal/httpapi's Router, not a shared import: ADR 0007 accepts "dois
// roteadores, dois conjuntos de middleware" as the cost of a trust boundary the portal process
// cannot afford to blur by depending on the internal surface's own routing package.
type Router struct {
	registrations []registration
}

type registration struct {
	pattern string
	authz   Authorization
	handler http.Handler
}

// NewRouter returns an empty Router, ready for Handle/HandleFunc calls followed by one Build.
func NewRouter() *Router {
	return &Router{}
}

// Handle registers pattern with its mandatory Authorization and handler. It does not touch a
// net/http.ServeMux yet: Build does, once every registration this Router will ever have has been
// added, so a missing or invalid Authorization anywhere is reported all at once at boot.
func (rt *Router) Handle(pattern string, authz Authorization, handler http.Handler) {
	rt.registrations = append(rt.registrations, registration{pattern: pattern, authz: authz, handler: handler})
}

// HandleFunc is Handle for a plain function.
func (rt *Router) HandleFunc(pattern string, authz Authorization, handler http.HandlerFunc) {
	rt.Handle(pattern, authz, handler)
}

// Patterns returns every pattern registered so far, exactly as passed to Handle or HandleFunc,
// before Build: a future spec-diff subcommand covering this surface (task 8.12) only needs the
// pattern list, never a working mux.
func (rt *Router) Patterns() []string {
	patterns := make([]string, len(rt.registrations))
	for i, r := range rt.registrations {
		patterns[i] = r.pattern
	}
	return patterns
}

// ErrRouteWithoutAuthorization means Build found at least one registered pattern whose
// Authorization is not valid -- the zero value. Mirrors httpapi.ErrRouteWithoutAuthorization for
// this surface.
var ErrRouteWithoutAuthorization = errors.New("portal: route registered without a valid authorization declaration")

// ErrDuplicateRoute means the same pattern was registered more than once.
var ErrDuplicateRoute = errors.New("portal: route pattern registered more than once")

// Build validates every registration this Router has accumulated and, only if all of them are
// valid and none collide, wires them into a fresh *http.ServeMux and returns it. Every problem
// found is reported together, joined into one error, rather than stopping at the first.
//
// inner, if non-nil, wraps each individual registered handler, applied AFTER the Authorization
// context is attached (withAuthorization runs outermost, inner second, the real handler
// innermost). This is deliberately not "wrap the whole *http.ServeMux this returns from outside":
// AuthorizationFromContext only ever sees the value withAuthorization set on the request it was
// actually called with, and a request passed to a *http.ServeMux is never the same request object
// any per-route context injection inside that mux later constructs -- context flows down through a
// call chain, never back up to a caller that already dispatched into it. AccessLog is exactly the
// middleware this matters for: pass it here, not in an outer Chain, or its own "authorization"
// field always reads the zero value. SecurityHeaders, CSRF and Recover need no per-route data and
// belong in an outer Chain wrapping the *http.ServeMux this returns, same as before.
func (rt *Router) Build(inner Middleware) (*http.ServeMux, error) {
	var problems []error

	seen := make(map[string]bool, len(rt.registrations))
	for _, r := range rt.registrations {
		if !r.authz.valid() {
			problems = append(problems, fmt.Errorf("%w: %s", ErrRouteWithoutAuthorization, r.pattern))
		}
		if seen[r.pattern] {
			problems = append(problems, fmt.Errorf("%w: %s", ErrDuplicateRoute, r.pattern))
		}
		seen[r.pattern] = true
	}
	if len(problems) > 0 {
		return nil, errors.Join(problems...)
	}

	mux := http.NewServeMux()
	for _, r := range rt.registrations {
		h := r.handler
		if inner != nil {
			h = inner(h)
		}
		mux.Handle(r.pattern, withAuthorization(r.authz, h))
	}
	return mux, nil
}

type contextKey int

const authorizationContextKey contextKey = 0

func withAuthorization(authz Authorization, handler http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := context.WithValue(r.Context(), authorizationContextKey, authz)
		handler.ServeHTTP(w, r.WithContext(ctx))
	})
}

// AuthorizationFromContext returns the Authorization Router.Build attached to the request that
// produced ctx, and whether one was found at all.
func AuthorizationFromContext(ctx context.Context) (Authorization, bool) {
	authz, ok := ctx.Value(authorizationContextKey).(Authorization)
	return authz, ok
}

// String is Authorization's own diagnostic form, used in test failure messages and log lines.
func (a Authorization) String() string {
	switch a.kind {
	case authKindPublic:
		return "public"
	case authKindAuthenticated:
		return "authenticated"
	default:
		return "invalid"
	}
}
