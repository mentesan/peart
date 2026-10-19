// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"io/fs"
	"sort"

	"github.com/mentesan/peart/internal/crypto"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/evidence"
	"github.com/mentesan/peart/internal/report"
	"github.com/mentesan/peart/internal/store"
	"github.com/mentesan/peart/internal/webhook"
)

// RouteDependencies is everything the internal surface's route families are given at registration,
// named for the job it does rather than as a generic Config: it is the argument list of
// RegisterAllRoutes, collected into one value so that four callers stop maintaining four argument
// lists (task THE-ROUTE-FAMILIES-HAVE-ONE-ASSEMBLY).
//
// Every field may be the zero value. That is not laxity, it is the property the whole arrangement
// rests on: registration only ever captures these inside a handler closure, and every handler
// decides authorization before touching any of them, so a Router assembled from a zero value can
// enumerate patterns and can answer 401 and 403 without a nil ever being dereferenced. A family
// that reached for a dependency before authorizing would break that, and it would be a defect in
// the family, not a reason to special-case it here.
type RouteDependencies struct {
	Store *store.Store
	Auth  *AuthService

	// Locales is the catalogue set GET /auth/locales serves and PATCH /auth/locale validates
	// against; Catalogues is the bundled framework catalogue set.
	Locales    fs.FS
	Catalogues fs.FS

	Master      *crypto.MasterIdentity
	ReportQueue *report.Queue
	Dispatcher  webhook.Dispatcher

	EvidenceRoot     string
	RenditionRoot    string
	ReportRoot       string
	AvatarRoot       string
	LogoRoot         string
	InstallationRoot string

	EvidenceLimits evidence.Limits

	InternalPublicURL string
	PortalPublicURL   string
	NotifySeverities  []domain.Severity
}

// RegisterAllRoutes registers every route family of the internal surface onto r. It is the one
// list, and the four places that used to keep their own now call this: the real server in
// cmd/peart, AllRoutePatterns below, internal/webtest's App, and internal/httpapi's own test mux.
//
// A route added to a family here reaches all four at once. Before this, it reached whichever of the
// four someone remembered, and the ones it missed failed in one context only: the browser suite
// rendered empty screens on a 404 nobody saw, and the httpapi test mux turned "did not answer 200"
// into a sentence that is equally true of a refusal and of a route that was never registered.
//
// RegisterWebUIRoutes is deliberately not here. It serves the static page tree onto a second
// Router, a different surface with a different authorization story, and putting it on this one
// would add / and /locales/ to the API's own pattern set. route-assembly-guard knows about that
// one exception by name.
//
// The order is the one that reads best and is not contract: these are independent registrations on
// a Router that refuses duplicates at Build time.
func RegisterAllRoutes(r *Router, deps RouteDependencies) {
	RegisterHealthRoute(r)
	RegisterAuthRoutes(r, deps.Auth, deps.Locales)
	RegisterPortfolioRoutes(r, deps.Store)

	RegisterEngagementRoutes(r, deps.Store, deps.EvidenceRoot, deps.RenditionRoot, deps.ReportRoot)
	RegisterEngagementImageRoutes(r, deps.Store, deps.InstallationRoot, deps.EvidenceLimits)

	RegisterFindingRoutes(r, deps.Store, deps.EvidenceRoot)
	RegisterFindingLockRoutes(r, deps.Store)
	RegisterFindingTechniqueRoutes(r, deps.Store)
	RegisterFindingFromTechniqueRoutes(r, deps.Store)
	RegisterFindingAttributionRoutes(r, deps.Store)
	RegisterRetestRoutes(r, deps.Store)
	RegisterPublishRoutes(
		r, deps.Store, deps.Master, deps.EvidenceRoot, deps.RenditionRoot,
		deps.Dispatcher, deps.PortalPublicURL, deps.NotifySeverities...,
	)

	RegisterCoverageRoutes(r, deps.Store)
	RegisterExecutionCoverageRoutes(r, deps.Store)
	RegisterFrameworkRoutes(r, deps.Store, deps.Catalogues)
	RegisterTechniqueRoutes(r, deps.Store)
	RegisterMethodologyRoutes(r, deps.Store)
	RegisterComplianceRoutes(r, deps.Store)
	RegisterAttackChainRoutes(r, deps.Store)
	RegisterLibraryRoutes(r, deps.Store)

	RegisterEvidenceRoutes(
		r, deps.Store, deps.Master, deps.EvidenceRoot, deps.RenditionRoot, deps.EvidenceLimits,
	)

	RegisterReportRoutes(
		r, deps.Store, deps.ReportQueue, deps.ReportRoot, deps.Dispatcher, deps.PortalPublicURL,
	)
	RegisterGeneratedReportSignatureRoutes(r, deps.Store, deps.ReportRoot)
	RegisterReportProfileRoutes(r, deps.Store)

	RegisterUserRoutes(r, deps.Store, deps.InternalPublicURL, deps.PortalPublicURL)
	RegisterUserAvatarRoutes(r, deps.Store, deps.AvatarRoot, deps.EvidenceLimits)
	RegisterPortalAccountRoutes(r, deps.Store, deps.PortalPublicURL)
	RegisterClientLogoRoutes(r, deps.Store, deps.LogoRoot, deps.EvidenceLimits)
	RegisterInstallationSettingsRoutes(r, deps.Store, deps.InstallationRoot, deps.EvidenceLimits)

	RegisterAuditRoutes(r, deps.Store)
}

// AllRoutePatterns returns every pattern the internal surface registers, in the same
// "METHOD /path" shape api/openapi.yaml's own paths compare against. It exists for cmd/peart's
// spec-diff subcommand, which only needs the pattern list and never a working server.
//
// The zero RouteDependencies is what makes that safe, and RouteDependencies' own comment says why.
func AllRoutePatterns() []string {
	return allRoutesRouter().Patterns()
}

// allRoutesRouter is a Router carrying every family, assembled from nothing. Split from
// AllRoutePatterns because TestEveryDeclaredAuthorizationIsEnforced needs the declarations beside
// the patterns, and a second hand-maintained list in a test is the drift this whole arrangement
// exists to close.
func allRoutesRouter() *Router {
	r := NewRouter()
	RegisterAllRoutes(r, RouteDependencies{})
	return r
}

// RouteAuthorization is one registered route and the authorization it declares, as text.
type RouteAuthorization struct {
	Pattern       string
	Authorization string
}

// AllRouteAuthorizations returns every route the internal surface registers, each with its declared
// authorization, sorted by pattern so that two readings of the same tree compare line by line.
//
// It exists for the route-authorization baseline, which is a different question from the one
// TestEveryDeclaredAuthorizationIsEnforced answers and is deliberately not wired to it. That test
// proves the implementation does what the route declares, which is consistency; the baseline proves
// the declaration is the one a person reviewed, which is correctness. Each is satisfiable while the
// other fails, and neither may be the other's oracle: a check whose reference moves with the thing
// it judges cannot refuse anything.
func AllRouteAuthorizations() []RouteAuthorization {
	r := allRoutesRouter()
	out := make([]RouteAuthorization, 0, len(r.registrations))
	for _, reg := range r.registrations {
		out = append(out, RouteAuthorization{Pattern: reg.pattern, Authorization: reg.authz.String()})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Pattern < out[j].Pattern })
	return out
}
