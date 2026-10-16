// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"net/http"

	"github.com/mentesan/peart/internal/crypto"
	"github.com/mentesan/peart/internal/evidence"
	"github.com/mentesan/peart/internal/report"
	"github.com/mentesan/peart/internal/store"
)

// RegisterHealthRoute registers GET /healthz, api/openapi.yaml's one Public() route: a liveness
// probe with no engagement, no session and nothing to authorize.
func RegisterHealthRoute(r *Router) {
	r.HandleFunc("GET /healthz", Public(), func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
}

// AllRoutePatterns returns every pattern this package would register onto a real internal-surface
// Router, in the same "METHOD /path" shape api/openapi.yaml's own paths compare against. It exists
// for cmd/peart's spec-diff subcommand, which only needs the pattern list, never a working server:
// every Register*Routes function below is called with a nil or zero-valued dependency, safe because
// registration only ever captures those values inside a handler closure -- nothing here calls a
// method on any of them until a real request arrives, which spec-diff never sends.
//
// This is also, not incidentally, the one place that names every route family the internal surface
// has: whoever wires the real HTTP server (a later task) should build its Router the same way this
// function does, so the two can never drift apart on which routes exist.
func AllRoutePatterns() []string {
	return allRoutesRouter().Patterns()
}

// allRoutesRouter is that assembly, split out so the one list of route families has one definition.
// AllRoutePatterns needs the patterns; TestEveryDeclaredAuthorizationIsEnforced needs the
// declarations beside them, and a second hand-maintained list in a test is precisely the drift that
// task EVERY-DECLARED-AUTHORIZATION-IS-PROVEN-ENFORCED exists to close: a route added here would
// otherwise be born outside the proof.
func allRoutesRouter() *Router {
	r := NewRouter()
	RegisterHealthRoute(r)
	RegisterPortfolioRoutes(r, (*store.Store)(nil))
	RegisterAuthRoutes(r, (*AuthService)(nil), nil)
	RegisterEngagementRoutes(r, (*store.Store)(nil), "", "", "")
	RegisterFindingRoutes(r, (*store.Store)(nil), "")
	RegisterFindingLockRoutes(r, (*store.Store)(nil))
	RegisterPublishRoutes(r, (*store.Store)(nil), (*crypto.MasterIdentity)(nil), "", "", nil, "")
	RegisterRetestRoutes(r, (*store.Store)(nil))
	RegisterCoverageRoutes(r, (*store.Store)(nil))
	RegisterFrameworkRoutes(r, (*store.Store)(nil), nil)
	RegisterTechniqueRoutes(r, (*store.Store)(nil))
	RegisterMethodologyRoutes(r, (*store.Store)(nil))
	RegisterExecutionCoverageRoutes(r, (*store.Store)(nil))
	RegisterFindingFromTechniqueRoutes(r, (*store.Store)(nil))
	RegisterFindingTechniqueRoutes(r, (*store.Store)(nil))
	RegisterEvidenceRoutes(r, (*store.Store)(nil), (*crypto.MasterIdentity)(nil), "", "", evidence.Limits{})
	RegisterUserRoutes(r, (*store.Store)(nil), "", "")
	RegisterPortalAccountRoutes(r, (*store.Store)(nil), "")
	RegisterUserAvatarRoutes(r, (*store.Store)(nil), "", evidence.Limits{})
	RegisterClientLogoRoutes(r, (*store.Store)(nil), "", evidence.Limits{})
	RegisterInstallationSettingsRoutes(r, (*store.Store)(nil), "", evidence.Limits{})
	RegisterEngagementImageRoutes(r, (*store.Store)(nil), "", evidence.Limits{})
	RegisterReportRoutes(r, (*store.Store)(nil), (*report.Queue)(nil), "", nil, "")
	RegisterGeneratedReportSignatureRoutes(r, (*store.Store)(nil), "")
	RegisterComplianceRoutes(r, (*store.Store)(nil))
	RegisterReportProfileRoutes(r, (*store.Store)(nil))
	RegisterLibraryRoutes(r, (*store.Store)(nil))
	RegisterAttackChainRoutes(r, (*store.Store)(nil))
	RegisterAuditRoutes(r, (*store.Store)(nil))
	RegisterFindingAttributionRoutes(r, (*store.Store)(nil))
	return r
}
