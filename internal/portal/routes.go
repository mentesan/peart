// SPDX-License-Identifier: AGPL-3.0-only

package portal

import (
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/mentesan/peart/internal/jsonbody"
)

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// decodeJSON reads the request body into v and refuses a body carrying a field v does not declare.
// invalidBodyProblem below is the one place that turns its error into a Problem.
func decodeJSON(r *http.Request, v any) error {
	return jsonbody.Decode(r, v)
}

// invalidBodyProblem is this surface's single translation of a decodeJSON error into a Problem,
// keeping the 400 the one route that answers legibly already answered.
//
// The five routes of handlers_auth.go do not call this, deliberately: a portal session is
// established from a link, and telling an unauthenticated caller which fields that payload declares
// is what their opaque answers exist to prevent. Strictness still applies to them, the body is
// still refused, and the answer is unchanged (ADR 0023).
//
// Anything that is not an undeclared field keeps the generic sentence: the standard library's own
// message for a malformed body or a wrong type names Go types and byte offsets, which never belong
// in a response, least of all on the surface a client reads.
func invalidBodyProblem(err error) Problem {
	if field, ok := jsonbody.UnknownField(err); ok {
		return BadRequest(fmt.Sprintf(
			"The request body carries a field this route does not accept: %q.", field))
	}
	return BadRequest("The request body is not a declaration this route can read.")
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
