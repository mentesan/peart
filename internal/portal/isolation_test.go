// SPDX-License-Identifier: AGPL-3.0-only

package portal

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/mentesan/peart/internal/auth"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// tenant is one client's full, real footprint: a client, a real portal account that can log in,
// an engagement, a published finding, a draft finding never published, and a released report.
// TestPortalIsolation builds two of these and tries to reach every one of tenant B's identifiers
// while authenticated as tenant A.
type tenant struct {
	client         store.Client
	email          string
	password       string
	engagement     store.Engagement
	finding        store.Finding // published
	draftFinding   store.Finding // never published
	report         PortalReport
	actor          Actor
	sessionRequest *http.Request
}

// buildTenant creates one full tenant footprint. rw is the raw, writable *sql.DB from store.Open,
// the same one st wraps: needed for the raw inserts nothing in internal/store yet has a method
// for (a portal account, since task 5.12 scoped /users to internal only; a report, since
// generation is not built yet either -- see the follow-ups this and task 6.3's reports named).
func buildTenant(t *testing.T, st *store.Store, rw *sql.DB, label string) tenant {
	t.Helper()
	ctx := context.Background()

	client, err := st.CreateClient(ctx, store.ClientInput{LegalName: label, DisplayName: label, IsActive: true})
	if err != nil {
		t.Fatalf("CreateClient(%s): %v", label, err)
	}

	email := label + "@example.com"
	password := "correct horse battery staple " + label
	userID := "user-" + label
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := rw.ExecContext(ctx, `
		INSERT INTO user_account (
			id, kind, client_id, email, display_name, password_hash, totp_enabled, is_active, created_at, updated_at
		) VALUES (?, 'client', ?, ?, ?, ?, 0, 1, ?, ?)`,
		userID, client.ID, email, label, mustHashPassword(t, password), now, now,
	); err != nil {
		t.Fatalf("insert portal account for %s: %v", label, err)
	}

	engagement, err := st.CreateEngagement(ctx, store.EngagementInput{ClientID: client.ID, Title: label + " engagement"})
	if err != nil {
		t.Fatalf("CreateEngagement(%s): %v", label, err)
	}
	asset, err := st.CreateAsset(ctx, engagement.ID, store.AssetInput{
		Name: label + ".example.com", Kind: domain.AssetKindWebApp,
	})
	if err != nil {
		t.Fatalf("CreateAsset(%s): %v", label, err)
	}

	finding, err := st.CreateFinding(ctx, engagement.ID, store.FindingInput{
		AssetID: asset.ID, Title: label + "'s published finding",
		Class: domain.FindingClassVulnerability, Severity: domain.SeverityHigh,
		ExecutiveSummary: "summary", TechnicalDescription: "detail", Recommendation: "fix it",
	}, nil)
	if err != nil {
		t.Fatalf("CreateFinding(%s): %v", label, err)
	}
	if _, err := st.Publish(ctx, engagement.ID, finding.ID, "", nil); err != nil {
		t.Fatalf("Publish(%s): %v", label, err)
	}
	finding, err = st.GetFinding(ctx, engagement.ID, finding.ID)
	if err != nil {
		t.Fatalf("GetFinding(%s): %v", label, err)
	}

	draft, err := st.CreateFinding(ctx, engagement.ID, store.FindingInput{
		AssetID: asset.ID, Title: label + "'s draft finding, never published",
		Class: domain.FindingClassVulnerability, Severity: domain.SeverityCritical,
	}, nil)
	if err != nil {
		t.Fatalf("CreateFinding draft(%s): %v", label, err)
	}

	reportID := "report-" + label
	releaserID := "releaser-" + label
	if _, err := rw.ExecContext(ctx, `
		INSERT INTO user_account (
			id, kind, role, email, display_name, password_hash, totp_enabled, is_active, created_at, updated_at
		) VALUES (?, 'internal', 'admin', ?, 'Releaser', 'x', 1, 1, ?, ?)`,
		releaserID, releaserID+"@example.com", now, now,
	); err != nil {
		t.Fatalf("insert releaser for %s: %v", label, err)
	}
	if _, err := rw.ExecContext(ctx, `
		INSERT INTO generated_report (
			id, engagement_id, profile_name, format, locale, status, storage_path, sha256, size_bytes,
			generated_at, released_at, released_by
		) VALUES (?, ?, 'default', 'pdf', 'en', 'ready', ?, 'deadbeef', 100, ?, ?, ?)`,
		reportID, engagement.ID, reportID+"-storage", now, now, releaserID,
	); err != nil {
		t.Fatalf("insert generated_report for %s: %v", label, err)
	}

	return tenant{
		client: client, email: email, password: password,
		engagement: engagement, finding: finding, draftFinding: draft,
		report: PortalReport{ID: reportID},
	}
}

// authenticate logs the tenant in through the real AuthService -- api/openapi-portal.yaml's
// /auth/login -- and returns the Actor AuthService.Authenticate resolves from the resulting
// cookie, plus a request already carrying it. This is deliberately not testActor() (read_test.go):
// task 6.4 asks to authenticate as one client and try to reach the other, which means the whole
// login-to-actor path has to be real, not a shortcut around it.
func (tn *tenant) authenticate(t *testing.T, svc *AuthService) {
	t.Helper()
	now := time.Now()
	result, err := svc.Login(context.Background(), tn.email, tn.password, "203.0.113.1", "isolation-test", now)
	if err != nil {
		t.Fatalf("Login(%s): %v", tn.email, err)
	}
	if result.Cookie == nil {
		t.Fatalf("Login(%s) did not return a session cookie", tn.email)
	}

	req := httptest.NewRequest(http.MethodGet, "/portal/api/v1/x", nil)
	req.AddCookie(result.Cookie)
	actor, err := svc.Authenticate(context.Background(), req, now)
	if err != nil {
		t.Fatalf("Authenticate(%s): %v", tn.email, err)
	}
	tn.actor = actor
	tn.sessionRequest = req
}

func newIsolationFixture(t *testing.T) (
	st *store.Store, tenantA, tenantB tenant, authSvc *AuthService, readSvc *ReadService,
) {
	t.Helper()
	stStore, rw, rs := newTestReadFixture(t)

	a := buildTenant(t, stStore, rw, "tenant-a")
	b := buildTenant(t, stStore, rw, "tenant-b")

	checker, err := auth.NewCredentialChecker(fastTestPasswordParams)
	if err != nil {
		t.Fatalf("NewCredentialChecker: %v", err)
	}
	signer, err := NewChallengeSigner()
	if err != nil {
		t.Fatalf("NewChallengeSigner: %v", err)
	}
	as := NewAuthService(
		stStore, checker, auth.NewInMemoryAttemptTracker(), signer, auth.DefaultTimeouts, fastTestPasswordParams, false,
	)

	a.authenticate(t, as)
	b.authenticate(t, as)

	return stStore, a, b, as, rs
}

// ---------------------------------------------------------------------------------------------
// TestPortalIsolation: task 6.4. Authenticated as tenant A, every attempt to reach tenant B's
// engagement, findings and reports by direct identifier must read as not found, and every
// engagement- or finding-level attempt must leave a denied audit record naming tenant A's actor
// as who tried.
// ---------------------------------------------------------------------------------------------

func TestPortalIsolationGetEngagement(t *testing.T) {
	st, a, b, _, rs := newIsolationFixture(t)

	_, err := rs.GetEngagement(context.Background(), a.actor, b.engagement.ID)
	if !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("GetEngagement(tenant B's engagement, as tenant A) = %v, want store.ErrNotFound", err)
	}

	assertDeniedAuditEvent(t, st, "portal.engagement.access", b.engagement.ID, a.actor.UserID)
}

func TestPortalIsolationListFindings(t *testing.T) {
	_, a, b, _, rs := newIsolationFixture(t)

	got, err := rs.ListFindings(context.Background(), a.actor, b.engagement.ID, FindingFilter{})
	if err != nil {
		t.Fatalf("ListFindings(tenant B's engagement, as tenant A): %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("ListFindings(tenant B's engagement, as tenant A) = %+v, want empty", got)
	}
}

func TestPortalIsolationGetFindingPublished(t *testing.T) {
	st, a, b, _, rs := newIsolationFixture(t)

	_, err := rs.GetFinding(context.Background(), a.actor, b.finding.ID)
	if !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("GetFinding(tenant B's published finding, as tenant A) = %v, want store.ErrNotFound", err)
	}

	assertDeniedAuditEvent(t, st, "portal.finding.access", b.finding.ID, a.actor.UserID)
}

// TestPortalIsolationDraftFindingInvisibleToOwner is the case task 6.4 names explicitly: tenant
// B's own draft finding, reached by its correct identifier, by tenant B's own authenticated actor
// -- not a cross-tenant attempt at all -- must still read as not found. Publication, not
// ownership, is what makes a finding exist for the portal (ADR 0006).
func TestPortalIsolationDraftFindingInvisibleToOwner(t *testing.T) {
	st, _, b, _, rs := newIsolationFixture(t)

	_, err := rs.GetFinding(context.Background(), b.actor, b.draftFinding.ID)
	if !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("GetFinding(own draft finding, correct identifier) = %v, want store.ErrNotFound", err)
	}

	assertDeniedAuditEvent(t, st, "portal.finding.access", b.draftFinding.ID, b.actor.UserID)
}

// TestPortalIsolationDraftFindingAlsoUnreachableCrossTenant folds the two failure modes together:
// tenant A reaching for tenant B's draft finding fails for two independent reasons at once (wrong
// client, never published), and the response must be exactly the same store.ErrNotFound either
// way -- no third, more specific outcome that would tell an attacker which reason applied.
func TestPortalIsolationDraftFindingAlsoUnreachableCrossTenant(t *testing.T) {
	_, a, b, _, rs := newIsolationFixture(t)

	_, err := rs.GetFinding(context.Background(), a.actor, b.draftFinding.ID)
	if !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("GetFinding(tenant B's draft finding, as tenant A) = %v, want store.ErrNotFound", err)
	}
}

func TestPortalIsolationListReports(t *testing.T) {
	_, a, b, _, rs := newIsolationFixture(t)

	got, err := rs.ListReports(context.Background(), a.actor, b.engagement.ID)
	if err != nil {
		t.Fatalf("ListReports(tenant B's engagement, as tenant A): %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("ListReports(tenant B's engagement, as tenant A) = %+v, want empty", got)
	}
}

// TestPortalIsolationOwnDataStillReachable is the negative control every isolation suite needs:
// if ListEngagements or GetFinding started refusing everyone, every test above would still pass
// for the wrong reason. Each tenant must still reach its own engagement and its own published
// finding, authenticated as itself.
func TestPortalIsolationOwnDataStillReachable(t *testing.T) {
	_, a, b, _, rs := newIsolationFixture(t)

	if _, err := rs.GetEngagement(context.Background(), a.actor, a.engagement.ID); err != nil {
		t.Errorf("tenant A cannot reach its own engagement: %v", err)
	}
	if _, err := rs.GetFinding(context.Background(), a.actor, a.finding.ID); err != nil {
		t.Errorf("tenant A cannot reach its own published finding: %v", err)
	}
	if _, err := rs.GetEngagement(context.Background(), b.actor, b.engagement.ID); err != nil {
		t.Errorf("tenant B cannot reach its own engagement: %v", err)
	}
	if _, err := rs.GetFinding(context.Background(), b.actor, b.finding.ID); err != nil {
		t.Errorf("tenant B cannot reach its own published finding: %v", err)
	}
}

func assertDeniedAuditEvent(t *testing.T, st *store.Store, action, subjectID, actorUserID string) {
	t.Helper()
	events, err := st.ListAuditEvents(context.Background(), store.AuditEventFilter{}, "", 1000)
	if err != nil {
		t.Fatalf("ListAuditEvents: %v", err)
	}
	found := findAuditEvent(events, action, subjectID)
	if found == nil {
		t.Fatalf("no audit event recorded for %s %s", action, subjectID)
	}
	if found.Result != store.AuditResultDenied {
		t.Errorf("Result = %q, want denied", found.Result)
	}
	if found.ActorUserID == nil || *found.ActorUserID != actorUserID {
		t.Errorf("ActorUserID = %v, want %q: the audit record must name who attempted it", found.ActorUserID, actorUserID)
	}
}
