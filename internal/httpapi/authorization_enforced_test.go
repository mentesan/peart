// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

// publicRoutesExempt names every Public() route, with the reason it protects nothing, and is the
// only way a route leaves the proof below. It is a list of names and not a rule ("skip anything
// Public") on purpose: a rule would let a route become Public by accident and leave the proof in
// silence, which is the shape of the finding this task answers. A new Public route fails
// TestEveryDeclaredAuthorizationIsEnforced until someone writes its reason here.
var publicRoutesExempt = map[string]string{
	"GET /healthz": "liveness probe: no session, no engagement, no body, nothing to authorize, and" +
		" api/openapi.yaml marks it with an empty security requirement",

	"POST /auth/login": "establishes the session; it cannot require the session it is creating." +
		" Rate limited per client IP on top of AuthService's own account lockout",
	"POST /auth/totp": "the second factor of a login already in progress, which by definition has no" +
		" session yet. Rate limited the same way",
	"DELETE /auth/session": "logout is deliberately idempotent for a request with no cookie, an" +
		" unknown token or an already-revoked session, and the contract promises 204 and no 401;" +
		" Authenticated() would turn a second call into a failure nobody promised (see the comment" +
		" on the registration itself in auth.go)",

	"GET /auth/bootstrap": "reports whether the installation still has no account at all, which is" +
		" the question asked before any account exists to authenticate as",
	"POST /auth/bootstrap":         "starts first-account creation, for an installation with nobody to authorize against",
	"POST /auth/bootstrap/confirm": "finishes it, and the single-use token in the body is the credential",

	"POST /auth/enroll": "starts enrolment from an invitation, for an account that cannot log in" +
		" yet; the invitation token is the credential",
	"POST /auth/enroll/confirm": "finishes it, same reasoning, same token",
}

// routeWildcard matches a ServeMux pattern segment like {id} or {path...}, which has to become
// something concrete before the request can be sent.
var routeWildcard = regexp.MustCompile(`\{[^}]*\}`)

// TestEveryDeclaredAuthorizationIsEnforced proves that the authorization every route declares is the
// authorization the route actually applies, for every route in the registry rather than for the ones
// someone remembered to test (task EVERY-DECLARED-AUTHORIZATION-IS-PROVEN-ENFORCED).
//
// The two findings of the 2026-10-14 pentest had one shape: the client hid an offer and the server
// served it anyway. Role in the client is user experience; authorization is the declaration on the
// route. This is the proof that the second one holds, which is what makes the first one cosmetic.
//
// The table is read from allRoutesRouter, never written here, so a route added tomorrow is born
// inside the proof. The only hand-written list is publicRoutesExempt, and the count check below is
// what stops it from being an escape hatch: exercised plus exempt has to equal the registry.
//
// Dependencies are the zero values allRoutesRouter already uses, and the mux is wrapped in Recover
// for that reason. This judges one thing, the status code of the authorization decision, so a
// handler that gets past the check and then dies on a nil store is a 500, which is not a 403 and not
// a 401, and that is all this test needs it to be. A handler that touched a dependency *before*
// authorizing would turn its 401 into a 500 and fail here, which is the right answer: work before
// authorization is the defect, not the nil.
func TestEveryDeclaredAuthorizationIsEnforced(t *testing.T) {
	router := allRoutesRouter()
	mux, err := router.Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	handler := Recover(mux)

	admin := adminActor()
	pentester := pentesterActor(func(_ context.Context, _ string) (bool, error) { return true, nil })

	var exercised, exempt int
	for _, reg := range router.registrations {
		pattern := reg.pattern
		if reason, ok := publicRoutesExempt[pattern]; ok {
			exempt++
			if !reg.authz.AllowsAnonymous() {
				t.Errorf("%s is exempt as public (%q) but declares %s", pattern, reason, reg.authz)
			}
			continue
		}
		if reg.authz.AllowsAnonymous() {
			t.Errorf("%s declares Public() and is not in publicRoutesExempt: a route that protects"+
				" nothing needs its reason written down, or it left the proof by accident", pattern)
			continue
		}
		exercised++

		t.Run(pattern, func(t *testing.T) {
			if roles := reg.authz.Roles(); len(roles) > 0 {
				assertStatus(t, handler, pattern, "a role the route does not allow", &pentester,
					http.StatusForbidden, true)
				assertStatus(t, handler, pattern, "an allowed role", &admin,
					http.StatusForbidden, false)
				return
			}
			assertStatus(t, handler, pattern, "no session at all", nil,
				http.StatusUnauthorized, true)
			assertStatus(t, handler, pattern, "an admin session", &admin,
				http.StatusForbidden, false)
			assertStatus(t, handler, pattern, "a pentester session", &pentester,
				http.StatusForbidden, false)
		})
	}

	total := len(router.registrations)
	t.Logf("routes exercised: %d, exempt as public: %d, registered: %d", exercised, exempt, total)
	if exercised+exempt != total {
		t.Errorf("exercised (%d) plus exempt (%d) is %d, and the registry has %d: every route has to"+
			" be on one side or the other, or something left the proof unnoticed",
			exercised, exempt, exercised+exempt, total)
	}
}

// assertStatus sends pattern once as actor (nil for no session) and checks the status against want.
// When match is true the status has to be want; when false it has to be anything but want, which is
// how "an allowed role is not refused" is asserted without this test caring what the handler then
// did with a zero-valued dependency.
func assertStatus(t *testing.T, handler http.Handler, pattern, who string, actor *Actor, want int, match bool) {
	t.Helper()
	method, path, ok := strings.Cut(pattern, " ")
	if !ok {
		t.Fatalf("pattern %q is not \"METHOD /path\"", pattern)
	}
	// Every wildcard becomes the same placeholder: this never reaches a lookup on a correct route,
	// because the authorization check runs before the handler knows which resource it was asked for.
	path = routeWildcard.ReplaceAllString(path, "placeholder")

	req := httptest.NewRequest(method, path, nil)
	if actor != nil {
		req = req.WithContext(WithActor(req.Context(), *actor))
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	switch {
	case match && rec.Code != want:
		t.Errorf("%s with %s answered %d, want %d: the route declares %s and did not enforce it",
			pattern, who, rec.Code, want, authzOf(t, pattern))
	case !match && rec.Code == want:
		t.Errorf("%s with %s answered %d, and must not: the route declares %s, which admits this caller",
			pattern, who, rec.Code, authzOf(t, pattern))
	}
}

// authzOf re-reads a pattern's declaration for a failure message, so the message names the
// declaration that was broken rather than making the reader go and look it up.
func authzOf(t *testing.T, pattern string) string {
	t.Helper()
	for _, reg := range allRoutesRouter().registrations {
		if reg.pattern == pattern {
			return reg.authz.String()
		}
	}
	return "(no declaration found)"
}
