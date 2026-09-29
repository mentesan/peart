// SPDX-License-Identifier: AGPL-3.0-only

package portal

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func noopHandler(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusOK)
}

// TestRouterBuildFailsOnRouteWithoutAuthorization is task 8.11's own required proof: register a
// route with no authorization declaration at all -- the zero value Authorization{} -- and confirm
// Router.Build refuses to construct the mux. This is what keeps "every route declares its
// authorization" a rule the portal process cannot boot without satisfying.
func TestRouterBuildFailsOnRouteWithoutAuthorization(t *testing.T) {
	r := NewRouter()
	r.HandleFunc("GET /engagements", Authorization{}, noopHandler)

	mux, err := r.Build(nil)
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

func TestRouterBuildReportsEveryMissingDeclarationTogether(t *testing.T) {
	r := NewRouter()
	r.HandleFunc("GET /one", Authorization{}, noopHandler)
	r.HandleFunc("GET /two", Authorization{}, noopHandler)
	r.HandleFunc("GET /three", Public(), noopHandler) // valid, must not appear in the error

	_, err := r.Build(nil)
	if err == nil {
		t.Fatal("Build succeeded despite two undeclared routes")
	}
	if !strings.Contains(err.Error(), "GET /one") || !strings.Contains(err.Error(), "GET /two") {
		t.Fatalf("err = %v, want both offending patterns named together", err)
	}
	if strings.Contains(err.Error(), "GET /three") {
		t.Fatalf("err = %v, want the validly declared route left out", err)
	}
}

func TestRouterBuildFailsOnDuplicatePattern(t *testing.T) {
	r := NewRouter()
	r.HandleFunc("GET /engagements", Authenticated(), noopHandler)
	r.HandleFunc("GET /engagements", Authenticated(), noopHandler)

	_, err := r.Build(nil)
	if !errors.Is(err, ErrDuplicateRoute) {
		t.Fatalf("err = %v, want ErrDuplicateRoute", err)
	}
}

func TestRouterBuildSucceedsWithValidDeclarations(t *testing.T) {
	r := NewRouter()
	r.HandleFunc("GET /healthz", Public(), noopHandler)
	r.HandleFunc("GET /engagements", Authenticated(), noopHandler)

	mux, err := r.Build(nil)
	if err != nil {
		t.Fatalf("Build() err = %v, want nil", err)
	}

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /healthz status = %d, want 200", rec.Code)
	}
}

func TestAuthorizationFromContextRoundTrips(t *testing.T) {
	r := NewRouter()
	var seen Authorization
	var found bool
	r.HandleFunc("GET /engagements", Authenticated(), func(w http.ResponseWriter, req *http.Request) {
		seen, found = AuthorizationFromContext(req.Context())
		w.WriteHeader(http.StatusOK)
	})

	mux, err := r.Build(nil)
	if err != nil {
		t.Fatalf("Build() err = %v", err)
	}
	mux.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/engagements", nil))

	if !found {
		t.Fatal("AuthorizationFromContext found nothing, want the declared Authorization")
	}
	if seen != Authenticated() {
		t.Fatalf("seen = %v, want Authenticated()", seen)
	}
}

// TestBuildInnerMiddlewareSeesAuthorizationContext is the reason Build takes inner Middleware at
// all, rather than leaving every caller to wrap the returned *http.ServeMux from the outside:
// middleware wrapping the mux from outside is handed the original request, never the one
// withAuthorization constructs several layers deeper inside the mux's own dispatch, so
// AuthorizationFromContext would always read the zero value there. inner, applied here instead,
// sees the real, resolved Authorization.
func TestBuildInnerMiddlewareSeesAuthorizationContext(t *testing.T) {
	r := NewRouter()
	r.HandleFunc("GET /engagements", Authenticated(), noopHandler)

	var seenFromInner Authorization
	var foundFromInner bool
	inner := Middleware(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			seenFromInner, foundFromInner = AuthorizationFromContext(req.Context())
			next.ServeHTTP(w, req)
		})
	})

	mux, err := r.Build(inner)
	if err != nil {
		t.Fatalf("Build() err = %v", err)
	}
	mux.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/engagements", nil))

	if !foundFromInner {
		t.Fatal("inner middleware could not see the Authorization Build attached to the request")
	}
	if seenFromInner != Authenticated() {
		t.Fatalf("seenFromInner = %v, want Authenticated()", seenFromInner)
	}
}

func TestAuthorizationFromContextNotFoundOutsideRouter(t *testing.T) {
	_, found := AuthorizationFromContext(httptest.NewRequest(http.MethodGet, "/", nil).Context())
	if found {
		t.Fatal("found an Authorization on a request never routed through Router.Build")
	}
}

func TestPublicAllowsAnonymousAuthenticatedDoesNot(t *testing.T) {
	if !Public().AllowsAnonymous() {
		t.Error("Public().AllowsAnonymous() = false, want true")
	}
	if Authenticated().AllowsAnonymous() {
		t.Error("Authenticated().AllowsAnonymous() = true, want false")
	}
}

func TestAuthorizationStringNamesEachKind(t *testing.T) {
	cases := []struct {
		authz Authorization
		want  string
	}{
		{Public(), "public"},
		{Authenticated(), "authenticated"},
		{Authorization{}, "invalid"},
	}
	for _, c := range cases {
		if got := c.authz.String(); got != c.want {
			t.Errorf("%#v.String() = %q, want %q", c.authz, got, c.want)
		}
	}
}

func TestPatternsReflectsRegistrationsBeforeBuild(t *testing.T) {
	r := NewRouter()
	r.HandleFunc("GET /healthz", Public(), noopHandler)
	r.HandleFunc("GET /engagements", Authenticated(), noopHandler)

	got := r.Patterns()
	want := []string{"GET /healthz", "GET /engagements"}
	if len(got) != len(want) {
		t.Fatalf("Patterns() = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("Patterns() = %v, want %v", got, want)
		}
	}
}
