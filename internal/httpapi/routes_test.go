// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import "testing"

// TestAllRoutePatternsDoesNotPanicAndReturnsPatterns is a smoke test: every Register*Routes
// function must tolerate nil/zero-valued dependencies (AllRoutePatterns' whole premise), and the
// result should be non-empty and contain the one route that has no per-task handler file of its
// own, /healthz.
func TestAllRoutePatternsDoesNotPanicAndReturnsPatterns(t *testing.T) {
	patterns := AllRoutePatterns()
	if len(patterns) == 0 {
		t.Fatal("AllRoutePatterns returned no patterns")
	}
	found := false
	for _, p := range patterns {
		if p == "GET /healthz" {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("patterns = %v, want it to include \"GET /healthz\"", patterns)
	}
}

// TestAllRoutePatternsHasNoDuplicates guards the property Router.Build itself enforces
// (ErrDuplicateRoute) at the pattern-list level, before Build is ever called: two Register*Routes
// functions registering the same pattern would otherwise only surface as a panic from
// net/http.ServeMux the day a real server tries to build one.
func TestAllRoutePatternsHasNoDuplicates(t *testing.T) {
	seen := make(map[string]bool)
	for _, p := range AllRoutePatterns() {
		if seen[p] {
			t.Errorf("pattern %q registered more than once", p)
		}
		seen[p] = true
	}
}
