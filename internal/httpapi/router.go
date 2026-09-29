// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/mentesan/peart/internal/domain"
)

// authKind distinguishes the three shapes an Authorization can take. authKindInvalid is
// deliberately the zero value: an Authorization nobody constructed through Public, Authenticated
// or RequireRole -- a bare Authorization{}, or one built by copying zero-value struct literal --
// fails Router.Build for exactly that reason. See TestRouterBuildFailsOnRouteWithoutAuthorization.
type authKind int

const (
	authKindInvalid authKind = iota
	authKindPublic
	authKindAuthenticated
	authKindRole
)

// Authorization is docs/security.md section 3.4's "declaração explícita de quem pode alcançá-la":
// every route registered through Router names one, and the zero value is not a valid one. It
// carries only a role requirement, not per-engagement scope -- section 3.4 is explicit that
// engagement-level visibility ("vínculo de pentester a engajamento") is enforced in the data layer,
// through the scoped-query invariant every internal/store function already follows, not here.
type Authorization struct {
	kind  authKind
	roles []domain.UserRole
}

// Public declares a route reachable with no authentication at all. Reserve it for a route that
// genuinely protects nothing, like a liveness probe -- api/openapi.yaml marks exactly one route
// this way, /healthz, with an empty security requirement.
func Public() Authorization {
	return Authorization{kind: authKindPublic}
}

// Authenticated declares a route reachable by any authenticated internal account, admin or
// pentester alike -- no further role check.
func Authenticated() Authorization {
	return Authorization{kind: authKindAuthenticated}
}

// RequireRole declares a route reachable only by an internal account holding one of roles.
// docs/security.md section 3.4: "papéis internos na v1: administrador e pentester." Calling it with
// no roles at all is itself an invalid declaration -- a role requirement satisfiable by nobody is
// indistinguishable from a route someone forgot to finish declaring, and Build refuses it the same
// way it refuses a bare zero value.
func RequireRole(roles ...domain.UserRole) Authorization {
	return Authorization{kind: authKindRole, roles: roles}
}

// AdminOnly is RequireRole(domain.UserRoleAdmin), spelled out because it is by far the most common
// declaration in api/openapi.yaml -- most routes tagged [admin] say exactly "Requires the admin
// role" and nothing more.
func AdminOnly() Authorization {
	return RequireRole(domain.UserRoleAdmin)
}

// valid reports whether a is one of the three ways this package's constructors build an
// Authorization, each with the shape they require. A value that did not come from Public,
// Authenticated or RequireRole -- most importantly the zero value -- is never valid.
func (a Authorization) valid() bool {
	switch a.kind {
	case authKindPublic, authKindAuthenticated:
		return true
	case authKindRole:
		return len(a.roles) > 0
	default:
		return false
	}
}

// Roles returns the roles a RequireRole (or AdminOnly) declaration allows. It is nil for Public and
// Authenticated, which do not check role at all.
func (a Authorization) Roles() []domain.UserRole {
	return a.roles
}

// AllowsAnonymous reports whether a admits an unauthenticated request.
func (a Authorization) AllowsAnonymous() bool {
	return a.kind == authKindPublic
}

// Router accumulates route registrations, each with its mandatory Authorization, and is the only
// path a handler in this codebase ever takes to reach a net/http.ServeMux: nothing outside this
// file constructs one directly. That exclusivity is what makes "every route declares its
// authorization" a property Build can actually verify, rather than a convention resting on nobody
// forgetting to use this type.
//
// Built on net/http's own ServeMux, which since Go 1.22 accepts method and wildcard patterns
// ("GET /engagements/{id}"): docs/security.md section 5.1 and this task both call for no third
// party router dependency, and the standard library has covered the case that used to require one.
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
// added, so a missing or invalid Authorization anywhere is reported all at once at boot, not
// discovered route by route across repeated restarts.
func (rt *Router) Handle(pattern string, authz Authorization, handler http.Handler) {
	rt.registrations = append(rt.registrations, registration{pattern: pattern, authz: authz, handler: handler})
}

// HandleFunc is Handle for a plain function, the common case for every route this package will
// eventually register.
func (rt *Router) HandleFunc(pattern string, authz Authorization, handler http.HandlerFunc) {
	rt.Handle(pattern, authz, handler)
}

// Patterns returns every pattern registered so far, exactly as passed to Handle or HandleFunc:
// "METHOD /path", the same shape api/openapi.yaml's own paths compare against once a method and a
// leading slash are joined onto them. It works before Build, and does not require every
// registration to carry a valid Authorization the way Build does -- cmd/peart's spec-diff
// subcommand (AllRoutePatterns) only needs the pattern list, never a working mux.
func (rt *Router) Patterns() []string {
	patterns := make([]string, len(rt.registrations))
	for i, r := range rt.registrations {
		patterns[i] = r.pattern
	}
	return patterns
}

// ErrRouteWithoutAuthorization means Build found at least one registered pattern whose
// Authorization is not valid -- the zero value, or a RequireRole with no roles at all.
// docs/security.md section 3.4: "uma rota sem declaração não sobe." This is that refusal.
var ErrRouteWithoutAuthorization = errors.New("httpapi: route registered without a valid authorization declaration")

// ErrDuplicateRoute means the same pattern was registered more than once. net/http.ServeMux itself
// would panic on this the moment Build tried to wire it in; catching it here first turns that panic
// into the same kind of clean, listable boot failure ErrRouteWithoutAuthorization produces, instead
// of a stack trace naming whichever pattern happened to be registered second.
var ErrDuplicateRoute = errors.New("httpapi: route pattern registered more than once")

// Build validates every registration this Router has accumulated and, only if all of them are
// valid and none collide, wires them into a fresh *http.ServeMux and returns it. Every problem
// found is reported together, joined into one error, rather than stopping at the first: a boot
// failure should show everything that needs fixing at once.
//
// Each handler Build wires in is wrapped to attach its own Authorization to the request context,
// retrievable with AuthorizationFromContext, so the access control and audit middleware a later
// task adds can enforce and log the declaration this Router already validated -- without Router
// needing to know anything about sessions, roles resolved from a request, or how a 403 gets written.
func (rt *Router) Build() (*http.ServeMux, error) {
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
		mux.Handle(r.pattern, withAuthorization(r.authz, r.handler))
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
// produced ctx, and whether one was found at all. It is always found for any request that reached a
// handler through a Router built by this package; the false case is for a handler invoked some
// other way, most likely a test calling it directly without going through the built mux.
func AuthorizationFromContext(ctx context.Context) (Authorization, bool) {
	authz, ok := ctx.Value(authorizationContextKey).(Authorization)
	return authz, ok
}

// String is Authorization's own diagnostic form, used in test failure messages and nowhere else --
// this package's own error formatting names the pattern, not the Authorization value.
func (a Authorization) String() string {
	switch a.kind {
	case authKindPublic:
		return "public"
	case authKindAuthenticated:
		return "authenticated"
	case authKindRole:
		names := make([]string, len(a.roles))
		for i, r := range a.roles {
			names[i] = string(r)
		}
		return "role:" + strings.Join(names, ",")
	default:
		return "invalid"
	}
}
