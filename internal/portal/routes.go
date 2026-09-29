// SPDX-License-Identifier: AGPL-3.0-only

package portal

import (
	"encoding/json"
	"net/http"
)

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func decodeJSON(r *http.Request, v any) error {
	return json.NewDecoder(r.Body).Decode(v)
}

// RegisterHealthRoute registers /healthz, the one route this surface serves with no security
// requirement at all: api/openapi-portal.yaml's own description says the portal needs its own
// probe because it is the surface behind the reverse proxy that terminates TLS.
func RegisterHealthRoute(r *Router) {
	r.HandleFunc("GET /healthz", Public(), func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
}

// AllRoutePatterns returns every pattern this package would register onto a real portal Router, in
// the same "METHOD /path" shape api/openapi-portal.yaml's own paths compare against. It exists for
// cmd/peart's spec-diff subcommand, which only needs the pattern list, never a working server:
// every Register*Routes function below is called with a nil or zero-valued dependency, safe because
// registration only ever captures those values inside a handler closure -- nothing here calls a
// method on any of them until a real request arrives, which spec-diff never sends.
//
// This is also, not incidentally, the one place that names every route family the portal surface
// has: whoever wires the real HTTP server (task 8.13) should build its Router the same way this
// function does, so the two can never drift apart on which routes exist.
func AllRoutePatterns() []string {
	r := NewRouter()
	RegisterHealthRoute(r)
	RegisterAuthRoutes(r, (*AuthService)(nil), (*ReadService)(nil))
	RegisterReadRoutes(r, (*AuthService)(nil), (*ReadService)(nil))
	RegisterDownloadRoutes(r, (*AuthService)(nil), (*ReadService)(nil))
	RegisterDeclarationRoutes(r, (*AuthService)(nil), (*DeclareService)(nil))
	return r.Patterns()
}
