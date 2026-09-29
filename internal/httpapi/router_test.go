// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mentesan/peart/internal/domain"
)

func noopHandler(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusOK)
}

// TestRouterBuildFailsOnRouteWithoutAuthorization is the test the task asks for by name: register a
// route with no authorization declaration at all -- the zero value Authorization{} -- and confirm
// Router.Build refuses to construct the mux. This is what keeps "every route declares its
// authorization" a rule the process cannot boot without satisfying, rather than a convention a
// future handler can quietly skip.
func TestRouterBuildFailsOnRouteWithoutAuthorization(t *testing.T) {
	r := NewRouter()
	r.HandleFunc("GET /engagements", Authorization{}, noopHandler)

	mux, err := r.Build()
	if err == nil {
		t.Fatal("Build succeeded on a route registered with no authorization declaration, want a refusal")
	}
	if mux != nil {
		t.Error("Build returned a non-nil mux alongside an error")
	}
	if !errors.Is(err, ErrRouteWithoutAuthorization) {
		t.Fatalf("err = %v, want it to wrap ErrRouteWithoutAuthorization", err)
	}
	if !strings.Contains(err.Error(), "GET /engagements") {
		t.Fatalf("err = %v, want it to name the offending pattern", err)
	}
}

func TestRouterBuildFailsOnRequireRoleWithNoRoles(t *testing.T) {
	r := NewRouter()
	r.HandleFunc("GET /admin/dangerous", RequireRole(), noopHandler)

	if _, err := r.Build(); !errors.Is(err, ErrRouteWithoutAuthorization) {
		t.Fatalf("Build with RequireRole(): err = %v, want ErrRouteWithoutAuthorization", err)
	}
}

func TestRouterBuildReportsEveryMissingDeclarationTogether(t *testing.T) {
	r := NewRouter()
	r.HandleFunc("GET /one", Authorization{}, noopHandler)
	r.HandleFunc("GET /two", Authorization{}, noopHandler)
	r.HandleFunc("GET /three", Public(), noopHandler) // valid, must not appear in the error

	_, err := r.Build()
	if err == nil {
		t.Fatal("Build succeeded despite two undeclared routes")
	}
	for _, pattern := range []string{"GET /one", "GET /two"} {
		if !strings.Contains(err.Error(), pattern) {
			t.Errorf("err = %v, want it to name %s", err, pattern)
		}
	}
	if strings.Contains(err.Error(), "GET /three") {
		t.Errorf("err = %v, names the validly-declared route too", err)
	}
}

func TestRouterBuildFailsOnDuplicatePattern(t *testing.T) {
	r := NewRouter()
	r.HandleFunc("GET /engagements", Public(), noopHandler)
	r.HandleFunc("GET /engagements", Authenticated(), noopHandler)

	_, err := r.Build()
	if !errors.Is(err, ErrDuplicateRoute) {
		t.Fatalf("err = %v, want ErrDuplicateRoute", err)
	}
}

func TestRouterBuildSucceedsWithEveryValidDeclarationKind(t *testing.T) {
	r := NewRouter()
	r.HandleFunc("GET /healthz", Public(), noopHandler)
	r.HandleFunc("GET /engagements", Authenticated(), noopHandler)
	r.HandleFunc("GET /users", AdminOnly(), noopHandler)
	r.HandleFunc("GET /reports", RequireRole(domain.UserRoleAdmin, domain.UserRolePentester), noopHandler)

	mux, err := r.Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /healthz status = %d, want 200", rec.Code)
	}
}

func TestAuthorizationFromContextReturnsWhatWasDeclared(t *testing.T) {
	r := NewRouter()
	var seen Authorization
	var found bool
	r.HandleFunc("GET /users", AdminOnly(), func(w http.ResponseWriter, req *http.Request) {
		seen, found = AuthorizationFromContext(req.Context())
		w.WriteHeader(http.StatusOK)
	})

	mux, err := r.Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/users", nil))

	if !found {
		t.Fatal("AuthorizationFromContext found nothing inside a handler reached through Build's mux")
	}
	if seen.String() != AdminOnly().String() {
		t.Fatalf("Authorization seen by the handler = %v, want %v", seen, AdminOnly())
	}
}

func TestAuthorizationFromContextFalseWhenNotSet(t *testing.T) {
	if _, found := AuthorizationFromContext(context.Background()); found {
		t.Fatal("AuthorizationFromContext reported an Authorization on a plain, unrelated context")
	}
}

// TestPatternsReturnsEveryRegisteredPatternInOrder is what cmd/peart's spec-diff subcommand relies
// on: the exact "METHOD /path" strings passed to HandleFunc, in registration order, available
// before Build ever runs and regardless of whether every Authorization is valid -- Patterns has no
// reason to enforce that invariant itself, only Build does.
func TestPatternsReturnsEveryRegisteredPatternInOrder(t *testing.T) {
	r := NewRouter()
	r.HandleFunc("GET /healthz", Public(), noopHandler)
	r.HandleFunc("GET /clients", Authenticated(), noopHandler)
	r.HandleFunc("POST /clients", AdminOnly(), noopHandler)

	got := r.Patterns()
	want := []string{"GET /healthz", "GET /clients", "POST /clients"}
	if len(got) != len(want) {
		t.Fatalf("Patterns() = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("Patterns()[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestPatternsEmptyForAFreshRouter(t *testing.T) {
	if got := NewRouter().Patterns(); len(got) != 0 {
		t.Errorf("Patterns() on a fresh Router = %v, want empty", got)
	}
}
