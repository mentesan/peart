// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"net/http"
)

// RegisterHealthRoute registers GET /healthz, api/openapi.yaml's one Public() route: a liveness
// probe with no engagement, no session and nothing to authorize.
func RegisterHealthRoute(r *Router) {
	r.HandleFunc("GET /healthz", Public(), func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
}
