// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"context"
	"net/http"
	"time"

	"github.com/mentesan/peart/internal/domain"
)

// Actor is the authenticated internal account making the current request. AuthService.Authenticate
// (auth.go) populates it from a real session, resolved by SessionActor (middleware.go) -- the gap
// flagged since task 4.2 is closed as of task 9.9; before that, only WithActor/ActorFromContext
// existed here, and every caller had to build an Actor by hand.
type Actor struct {
	UserID string
	Role   domain.UserRole
	// DisplayName, Locale and ExpiresAt exist for GET /auth/session's own response
	// (api/openapi.yaml's Session schema) and cost nothing extra to carry: AuthService.Authenticate
	// and establishSession both already have the row these came from in scope.
	DisplayName string
	Locale      string
	ExpiresAt   time.Time
	// IsEngagementMember reports whether this actor may see engagementID. Always consulted for a
	// pentester; an admin never calls it, since docs/security.md section 3.4 restricts visibility
	// by membership only for the pentester role. A nil func means "no membership information
	// available", treated as "not a member" -- fail closed, per CLAUDE.md's negation-by-default
	// invariant.
	IsEngagementMember func(ctx context.Context, engagementID string) (bool, error)
}

// CanSeeEngagement reports whether a may access engagementID: unconditionally true for an admin,
// and delegated to IsEngagementMember for a pentester. Any error from IsEngagementMember is treated
// as "cannot see" -- a caller unable to determine membership must not default to granting it.
func (a Actor) CanSeeEngagement(ctx context.Context, engagementID string) bool {
	if a.Role == domain.UserRoleAdmin {
		return true
	}
	if a.IsEngagementMember == nil {
		return false
	}
	ok, err := a.IsEngagementMember(ctx, engagementID)
	if err != nil {
		return false
	}
	return ok
}

type actorContextKey struct{}

// WithActor returns a context carrying actor as the request's authenticated identity.
func WithActor(ctx context.Context, actor Actor) context.Context {
	return context.WithValue(ctx, actorContextKey{}, actor)
}

// ActorFromContext returns the Actor WithActor attached to ctx, and whether one was found at all.
func ActorFromContext(ctx context.Context) (Actor, bool) {
	a, ok := ctx.Value(actorContextKey{}).(Actor)
	return a, ok
}

// requireRole reads the route's declared Authorization (router.go) and the request's Actor,
// refusing with Unauthorized when no Actor is present and Forbidden when the Actor's role does not
// satisfy a RequireRole declaration. A Public route never reaches the Actor check at all. This
// function never returns NotFound itself: engagement-level visibility is a resource-specific check
// each handler runs once it knows which engagement is in question (see requireEngagement in
// engagement.go), not something a role check alone can decide.
func requireRole(r *http.Request) (Actor, Problem, bool) {
	authz, _ := AuthorizationFromContext(r.Context())
	if authz.AllowsAnonymous() {
		return Actor{}, Problem{}, true
	}

	actor, ok := ActorFromContext(r.Context())
	if !ok {
		return Actor{}, Unauthorized("authentication required"), false
	}

	if roles := authz.Roles(); len(roles) > 0 {
		allowed := false
		for _, want := range roles {
			if actor.Role == want {
				allowed = true
				break
			}
		}
		if !allowed {
			return Actor{}, Forbidden("this role cannot access this route"), false
		}
	}

	return actor, Problem{}, true
}
