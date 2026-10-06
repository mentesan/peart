// SPDX-License-Identifier: AGPL-3.0-only

package portal

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mentesan/peart/internal/crypto"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/evidence"
	"github.com/mentesan/peart/internal/store"
)

func newTestReadFixture(t *testing.T) (*store.Store, *sql.DB, *ReadService) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "peart.db")
	db, err := store.Open(path)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	if err := store.Migrate(context.Background(), db); err != nil {
		t.Fatalf("store.Migrate: %v", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("close: %v", err)
		}
	})
	st := store.New(db)
	return st, db, NewReadService(db, st, t.TempDir(), t.TempDir())
}

// testActor returns an Actor for clientID with an arbitrary, non-persisted user id: audit_event
// carries actor_user_id with no foreign key (migrations/0001_init.sql's own comment explains why:
// the audit record must survive a purge of the account it names), so a made-up id round trips
// through RecordAuditEvent exactly like a real one for every test in this file that does not care
// which real account it is.
func testActor(clientID string) Actor {
	return Actor{UserID: "test-actor-" + clientID, ClientID: clientID}
}

func mustCreateTestClient(t *testing.T, st *store.Store, name string) store.Client {
	t.Helper()
	c, err := st.CreateClient(context.Background(), store.ClientInput{LegalName: name, DisplayName: name, IsActive: true})
	if err != nil {
		t.Fatalf("CreateClient: %v", err)
	}
	return c
}

func mustCreateTestEngagement(t *testing.T, st *store.Store, clientID string, profileID *string) store.Engagement {
	t.Helper()
	e, err := st.CreateEngagement(context.Background(), store.EngagementInput{
		ClientID: clientID, Title: "Q1 web app test", PortalProfileID: profileID,
	})
	if err != nil {
		t.Fatalf("CreateEngagement: %v", err)
	}
	return e
}

func mustCreateTestAsset(t *testing.T, st *store.Store, engagementID string) store.Asset {
	t.Helper()
	a, err := st.CreateAsset(context.Background(), engagementID, store.AssetInput{
		Name: "app.example.com", Kind: domain.AssetKindWebApp,
	})
	if err != nil {
		t.Fatalf("CreateAsset: %v", err)
	}
	return a
}

// internalOnlyMarker is a distinctive string planted in every internal_only field a fixture
// creates. TestGetFindingNeverTouchesInternalOnlyColumns greps the entire, fully assembled
// PortalFinding for it: if it shows up anywhere, an internal_only value reached the portal.
const internalOnlyMarker = "TOP-SECRET-INTERNAL-ONLY-4f8a9"

func mustCreatePublishedFinding(
	t *testing.T, st *store.Store, engagementID, assetID string, mutate func(*store.FindingInput),
) store.Finding {
	t.Helper()
	in := store.FindingInput{
		AssetID: assetID, Title: "SQL Injection in login form",
		Class: domain.FindingClassVulnerability, Severity: domain.SeverityHigh,
		ExecutiveSummary: "An attacker can bypass authentication.", TechnicalDescription: "The login form concatenates SQL.",
		Recommendation:        "Use parameterised queries.",
		ExploitationSteps:     internalOnlyMarker,
		ReproductionChecklist: internalOnlyMarker,
		ObjectionDraft:        internalOnlyMarker,
		PresentationNotes:     internalOnlyMarker,
	}
	if mutate != nil {
		mutate(&in)
	}

	f, err := st.CreateFinding(context.Background(), engagementID, in, nil)
	if err != nil {
		t.Fatalf("CreateFinding: %v", err)
	}
	if _, err := st.Publish(context.Background(), engagementID, f.ID, "", nil); err != nil {
		t.Fatalf("Publish: %v", err)
	}
	published, err := st.GetFinding(context.Background(), engagementID, f.ID)
	if err != nil {
		t.Fatalf("GetFinding: %v", err)
	}
	return published
}

func mustCreateReportProfile(t *testing.T, db *sql.DB, id string, fieldDefaults map[string]bool) {
	t.Helper()
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := db.ExecContext(context.Background(), `
		INSERT INTO report_profile (id, slug, name, created_at, updated_at) VALUES (?, ?, ?, ?, ?)`,
		id, id, id, now, now,
	); err != nil {
		t.Fatalf("insert report_profile: %v", err)
	}
	for key, enabled := range fieldDefaults {
		if _, err := db.ExecContext(context.Background(), `
			INSERT INTO report_profile_field (profile_id, field_key, enabled) VALUES (?, ?, ?)`,
			id, key, enabled,
		); err != nil {
			t.Fatalf("insert report_profile_field: %v", err)
		}
	}
}

func setFieldOverride(t *testing.T, db *sql.DB, profileID, findingID, fieldKey string, visible bool) {
	t.Helper()
	if _, err := db.ExecContext(context.Background(), `
		INSERT INTO report_profile_field_override (profile_id, finding_id, field_key, visible) VALUES (?, ?, ?, ?)`,
		profileID, findingID, fieldKey, visible,
	); err != nil {
		t.Fatalf("insert report_profile_field_override: %v", err)
	}
}

func insertRawEvidenceWithRendition(
	t *testing.T, db *sql.DB, id, engagementID string, findingID, retestID *string, kind, caption string, position int,
) {
	t.Helper()
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := db.ExecContext(context.Background(), `
		INSERT INTO evidence (
			id, engagement_id, finding_id, retest_id, kind, mime, original_filename,
			storage_path, size_bytes, sha256, caption, position, created_at
		) VALUES (?, ?, ?, ?, ?, 'image/png', 'x.png', ?, 1, 'x', ?, ?, ?)`,
		id, engagementID, findingID, retestID, kind, id+"-storage", caption, position, now,
	)
	if err != nil {
		t.Fatalf("insert evidence: %v", err)
	}
	_, err = db.ExecContext(context.Background(), `
		INSERT INTO evidence_rendition (id, evidence_id, storage_path, size_bytes, sha256, shapes_hash, created_at)
		VALUES (?, ?, ?, 1, 'x', 'x', ?)`,
		id+"-rendition", id, id+"-rendition-storage", now,
	)
	if err != nil {
		t.Fatalf("insert evidence_rendition: %v", err)
	}
}

func insertRawGeneratedReport(
	t *testing.T, st *store.Store, db *sql.DB, id, engagementID, format string, released bool,
) {
	t.Helper()
	now := time.Now().UTC().Format(time.RFC3339)
	var releasedAt, releasedBy any
	if released {
		userID, err := st.CreateInternalAccount(
			context.Background(), store.CLIActor(), id+"-releaser@example.com", "Releaser",
			domain.UserRoleAdmin, "placeholder-hash", id+"-token-hash", time.Now().Add(time.Hour))
		if err != nil {
			t.Fatalf("CreateInternalAccount: %v", err)
		}
		releasedAt, releasedBy = now, userID
	}
	_, err := db.ExecContext(context.Background(), `
		INSERT INTO generated_report (
			id, engagement_id, profile_name, format, locale, status, storage_path, sha256, size_bytes,
			generated_at, released_at, released_by
		) VALUES (?, ?, 'default', ?, 'en', 'ready', ?, 'deadbeef', 100, ?, ?, ?)`,
		id, engagementID, format, id+"-storage", now, releasedAt, releasedBy,
	)
	if err != nil {
		t.Fatalf("insert generated_report: %v", err)
	}
}

// ---------------------------------------------------------------------------------------------
// Engagements
// ---------------------------------------------------------------------------------------------

func TestListEngagementsScopedToClient(t *testing.T) {
	st, _, rs := newTestReadFixture(t)
	clientA := mustCreateTestClient(t, st, "Acme")
	clientB := mustCreateTestClient(t, st, "Globex")
	mustCreateTestEngagement(t, st, clientA.ID, nil)
	mustCreateTestEngagement(t, st, clientB.ID, nil)

	got, err := rs.ListEngagements(context.Background(), testActor(clientA.ID))
	if err != nil {
		t.Fatalf("ListEngagements: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("got %d engagements, want 1 (client A's own only)", len(got))
	}
}

func TestGetEngagementNotFoundForOtherClient(t *testing.T) {
	st, _, rs := newTestReadFixture(t)
	clientA := mustCreateTestClient(t, st, "Acme")
	clientB := mustCreateTestClient(t, st, "Globex")
	e := mustCreateTestEngagement(t, st, clientA.ID, nil)

	_, err := rs.GetEngagement(context.Background(), testActor(clientB.ID), e.ID)
	if !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("err = %v, want store.ErrNotFound", err)
	}
}

func TestGetEngagementIncludesAssetsAndFindingCounts(t *testing.T) {
	st, _, rs := newTestReadFixture(t)
	client := mustCreateTestClient(t, st, "Acme")
	e := mustCreateTestEngagement(t, st, client.ID, nil)
	asset := mustCreateTestAsset(t, st, e.ID)
	mustCreatePublishedFinding(t, st, e.ID, asset.ID, func(in *store.FindingInput) { in.Severity = domain.SeverityHigh })
	mustCreatePublishedFinding(t, st, e.ID, asset.ID, func(in *store.FindingInput) { in.Severity = domain.SeverityLow })

	got, err := rs.GetEngagement(context.Background(), testActor(client.ID), e.ID)
	if err != nil {
		t.Fatalf("GetEngagement: %v", err)
	}
	if len(got.Assets) != 1 || got.Assets[0].ID != asset.ID {
		t.Errorf("Assets = %+v, want one entry for %q", got.Assets, asset.ID)
	}
	if got.FindingCounts["high"] != 1 || got.FindingCounts["low"] != 1 {
		t.Errorf("FindingCounts = %+v, want high=1 low=1", got.FindingCounts)
	}
}

// TestFindingCountsUseEffectiveSeverityFromSnapshot proves the count reflects severity_adjusted
// when set, from the published snapshot -- never finding.severity live, which the working copy
// could have changed since the last publish.
func TestFindingCountsUseEffectiveSeverityFromSnapshot(t *testing.T) {
	st, _, rs := newTestReadFixture(t)
	client := mustCreateTestClient(t, st, "Acme")
	e := mustCreateTestEngagement(t, st, client.ID, nil)
	asset := mustCreateTestAsset(t, st, e.ID)
	adjusted := domain.SeverityCritical
	mustCreatePublishedFinding(t, st, e.ID, asset.ID, func(in *store.FindingInput) {
		in.Severity = domain.SeverityLow
		in.SeverityAdjusted = &adjusted
		in.SeverityAdjustReason = "confirmed exploitable in production"
	})

	got, err := rs.GetEngagement(context.Background(), testActor(client.ID), e.ID)
	if err != nil {
		t.Fatalf("GetEngagement: %v", err)
	}
	if got.FindingCounts["critical"] != 1 {
		t.Errorf("FindingCounts = %+v, want critical=1 (the adjusted severity)", got.FindingCounts)
	}
	if got.FindingCounts["low"] != 0 {
		t.Errorf("FindingCounts = %+v, want no entry counted under the original, overridden severity", got.FindingCounts)
	}
}

// ---------------------------------------------------------------------------------------------
// ListFindings
// ---------------------------------------------------------------------------------------------

func TestListFindingsOnlyPublished(t *testing.T) {
	st, _, rs := newTestReadFixture(t)
	client := mustCreateTestClient(t, st, "Acme")
	e := mustCreateTestEngagement(t, st, client.ID, nil)
	asset := mustCreateTestAsset(t, st, e.ID)
	mustCreatePublishedFinding(t, st, e.ID, asset.ID, nil)

	// A draft finding, never published.
	_, err := st.CreateFinding(context.Background(), e.ID, store.FindingInput{
		AssetID: asset.ID, Title: "Draft only", Class: domain.FindingClassVulnerability, Severity: domain.SeverityInfo,
	}, nil)
	if err != nil {
		t.Fatalf("CreateFinding: %v", err)
	}

	got, err := rs.ListFindings(context.Background(), testActor(client.ID), e.ID, FindingFilter{})
	if err != nil {
		t.Fatalf("ListFindings: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("got %d findings, want 1 (the draft must not appear)", len(got))
	}
	if got[0].EngagementID != e.ID {
		t.Errorf("EngagementID = %q, want %q -- the finding-navigation feature reads this to fetch siblings", got[0].EngagementID, e.ID)
	}
}

func TestListFindingsScopedToClientReturnsEmpty(t *testing.T) {
	st, _, rs := newTestReadFixture(t)
	clientA := mustCreateTestClient(t, st, "Acme")
	clientB := mustCreateTestClient(t, st, "Globex")
	e := mustCreateTestEngagement(t, st, clientA.ID, nil)
	asset := mustCreateTestAsset(t, st, e.ID)
	mustCreatePublishedFinding(t, st, e.ID, asset.ID, nil)

	got, err := rs.ListFindings(context.Background(), testActor(clientB.ID), e.ID, FindingFilter{})
	if err != nil {
		t.Fatalf("ListFindings: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("got %d findings, want 0: this engagement belongs to a different client", len(got))
	}
}

func TestListFindingsFiltersBySeverityAndClass(t *testing.T) {
	st, _, rs := newTestReadFixture(t)
	client := mustCreateTestClient(t, st, "Acme")
	e := mustCreateTestEngagement(t, st, client.ID, nil)
	asset := mustCreateTestAsset(t, st, e.ID)
	mustCreatePublishedFinding(t, st, e.ID, asset.ID, func(in *store.FindingInput) { in.Severity = domain.SeverityHigh })
	mustCreatePublishedFinding(t, st, e.ID, asset.ID, func(in *store.FindingInput) {
		in.Severity = domain.SeverityInfo
		in.Class = domain.FindingClassObservation
	})

	actor := testActor(client.ID)
	got, err := rs.ListFindings(context.Background(), actor, e.ID, FindingFilter{Severity: []string{"high"}})
	if err != nil {
		t.Fatalf("ListFindings: %v", err)
	}
	if len(got) != 1 || got[0].Severity != "high" {
		t.Fatalf("got = %+v, want exactly the high severity finding", got)
	}

	got, err = rs.ListFindings(context.Background(), actor, e.ID, FindingFilter{Class: "observation"})
	if err != nil {
		t.Fatalf("ListFindings: %v", err)
	}
	if len(got) != 1 || got[0].Class != "observation" {
		t.Fatalf("got = %+v, want exactly the observation", got)
	}
}

func TestListFindingsFiltersByVerificationStatus(t *testing.T) {
	st, _, rs := newTestReadFixture(t)
	client := mustCreateTestClient(t, st, "Acme")
	e := mustCreateTestEngagement(t, st, client.ID, nil)
	asset := mustCreateTestAsset(t, st, e.ID)
	mustCreatePublishedFinding(t, st, e.ID, asset.ID, nil)

	actor := testActor(client.ID)
	got, err := rs.ListFindings(context.Background(), actor, e.ID, FindingFilter{VerificationStatus: "fixed"})
	if err != nil {
		t.Fatalf("ListFindings: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("got %d findings, want 0: a freshly published finding is verification_status=open, not fixed", len(got))
	}

	got, err = rs.ListFindings(context.Background(), actor, e.ID, FindingFilter{VerificationStatus: "open"})
	if err != nil {
		t.Fatalf("ListFindings: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("got %d findings, want 1", len(got))
	}
}

// ---------------------------------------------------------------------------------------------
// GetFinding
// ---------------------------------------------------------------------------------------------

// TestGetFindingNeverTouchesInternalOnlyColumns is the test this task exists to prove. Every
// internal_only field the fixture sets carries the exact same marker string; this test json
// encodes the entire assembled PortalFinding and greps the bytes for that marker. Finding it
// anywhere -- not just in a field this test remembered to check by name -- is what "a coluna
// nunca é selecionada do banco" actually needs to demonstrate, since PortalFinding also has no
// field to hold exploitation_steps, reproduction_checklist, objection_draft or presentation_notes
// in the first place: there is no path for the marker to travel even if a future edit to this file
// accidentally selected one of those columns into a local variable nobody reads.
func TestGetFindingNeverTouchesInternalOnlyColumns(t *testing.T) {
	st, _, rs := newTestReadFixture(t)
	client := mustCreateTestClient(t, st, "Acme")
	e := mustCreateTestEngagement(t, st, client.ID, nil)
	asset := mustCreateTestAsset(t, st, e.ID)
	f := mustCreatePublishedFinding(t, st, e.ID, asset.ID, nil)

	got, err := rs.GetFinding(context.Background(), testActor(client.ID), f.ID)
	if err != nil {
		t.Fatalf("GetFinding: %v", err)
	}

	encoded, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	if strings.Contains(string(encoded), internalOnlyMarker) {
		t.Fatalf("internal_only marker leaked into the portal finding: %s", encoded)
	}
}

func TestGetFindingNotFoundForOtherClient(t *testing.T) {
	st, _, rs := newTestReadFixture(t)
	clientA := mustCreateTestClient(t, st, "Acme")
	clientB := mustCreateTestClient(t, st, "Globex")
	e := mustCreateTestEngagement(t, st, clientA.ID, nil)
	asset := mustCreateTestAsset(t, st, e.ID)
	f := mustCreatePublishedFinding(t, st, e.ID, asset.ID, nil)

	_, err := rs.GetFinding(context.Background(), testActor(clientB.ID), f.ID)
	if !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("err = %v, want store.ErrNotFound", err)
	}
}

func TestGetFindingNotFoundWhenNeverPublished(t *testing.T) {
	st, _, rs := newTestReadFixture(t)
	client := mustCreateTestClient(t, st, "Acme")
	e := mustCreateTestEngagement(t, st, client.ID, nil)
	asset := mustCreateTestAsset(t, st, e.ID)
	f, err := st.CreateFinding(context.Background(), e.ID, store.FindingInput{
		AssetID: asset.ID, Title: "Draft", Class: domain.FindingClassVulnerability, Severity: domain.SeverityInfo,
	}, nil)
	if err != nil {
		t.Fatalf("CreateFinding: %v", err)
	}

	_, err = rs.GetFinding(context.Background(), testActor(client.ID), f.ID)
	if !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("err = %v, want store.ErrNotFound", err)
	}
}

func TestGetFindingUnderRevisionReflectsPendingChanges(t *testing.T) {
	st, _, rs := newTestReadFixture(t)
	client := mustCreateTestClient(t, st, "Acme")
	e := mustCreateTestEngagement(t, st, client.ID, nil)
	asset := mustCreateTestAsset(t, st, e.ID)
	f := mustCreatePublishedFinding(t, st, e.ID, asset.ID, nil)

	got, err := rs.GetFinding(context.Background(), testActor(client.ID), f.ID)
	if err != nil {
		t.Fatalf("GetFinding: %v", err)
	}
	if got.UnderRevision {
		t.Error("UnderRevision = true right after publish, want false")
	}

	if _, err := st.UpdateFinding(context.Background(), e.ID, f.ID, store.FindingInput{
		AssetID: asset.ID, Title: "SQL Injection in login form (edited)",
		Class: domain.FindingClassVulnerability, Severity: domain.SeverityHigh,
		ExecutiveSummary: "edited", TechnicalDescription: "edited", Recommendation: "edited",
	}); err != nil {
		t.Fatalf("UpdateFinding: %v", err)
	}

	got, err = rs.GetFinding(context.Background(), testActor(client.ID), f.ID)
	if err != nil {
		t.Fatalf("GetFinding: %v", err)
	}
	if !got.UnderRevision {
		t.Error("UnderRevision = false after editing the working copy, want true")
	}
	if got.Title != "SQL Injection in login form" {
		t.Errorf("Title = %q, want the published title unchanged, not the draft edit", got.Title)
	}
}

// TestGetFindingAndListFindingsReadRemediationDueOnLive is task 16.7's own required proof for the
// cross-cutting bug this task's own investigation found: the portal must read remediation_due_on
// live off the finding row, the same way verification_status and disposition already are (see
// findingListJoin's own doc comment), never off the frozen publish-time snapshot. A finding
// published before its first release always freezes a nil remediation_due_on into that snapshot; if
// the portal read that frozen value, a client would never see the deadline ReleaseGeneratedReport
// computes, even after it is set on the live finding row.
func TestGetFindingAndListFindingsReadRemediationDueOnLive(t *testing.T) {
	st, _, rs := newTestReadFixture(t)
	client := mustCreateTestClient(t, st, "Acme")
	e := mustCreateTestEngagement(t, st, client.ID, nil)
	asset := mustCreateTestAsset(t, st, e.ID)
	f := mustCreatePublishedFinding(t, st, e.ID, asset.ID, nil)

	before, err := rs.GetFinding(context.Background(), testActor(client.ID), f.ID)
	if err != nil {
		t.Fatalf("GetFinding (before release): %v", err)
	}
	if before.RemediationDueOn != nil {
		t.Errorf("RemediationDueOn before any release = %v, want nil", before.RemediationDueOn)
	}

	report, err := st.CreateGeneratedReport(
		context.Background(), e.ID, nil, "x", domain.ReportFormatPDF, domain.ReportDocumentKindFull, "en", nil)
	if err != nil {
		t.Fatalf("CreateGeneratedReport: %v", err)
	}
	if _, err := st.FinalizeGeneratedReport(
		context.Background(), e.ID, report.ID, []byte("x"), []string{*f.PublishedRevisionID}, t.TempDir(),
	); err != nil {
		t.Fatalf("FinalizeGeneratedReport: %v", err)
	}
	releaser, err := st.CreateInternalAccount(context.Background(), store.CLIActor(), "releaser@example.com", "Releaser",
		domain.UserRoleAdmin, "placeholder-hash", "token-hash", time.Now().Add(time.Hour))
	if err != nil {
		t.Fatalf("CreateInternalAccount: %v", err)
	}
	if _, err := st.ReleaseGeneratedReport(context.Background(), e.ID, report.ID, &releaser, ""); err != nil {
		t.Fatalf("ReleaseGeneratedReport: %v", err)
	}

	afterGet, err := rs.GetFinding(context.Background(), testActor(client.ID), f.ID)
	if err != nil {
		t.Fatalf("GetFinding (after release): %v", err)
	}
	if afterGet.RemediationDueOn == nil {
		t.Fatal("GetFinding: RemediationDueOn after release = nil, want it fixed: the portal must read it live")
	}

	list, err := rs.ListFindings(context.Background(), testActor(client.ID), e.ID, FindingFilter{})
	if err != nil {
		t.Fatalf("ListFindings: %v", err)
	}
	if len(list) != 1 || list[0].RemediationDueOn == nil {
		t.Fatalf("ListFindings = %+v, want exactly one finding with RemediationDueOn set", list)
	}
	if *list[0].RemediationDueOn != *afterGet.RemediationDueOn {
		t.Errorf("ListFindings RemediationDueOn = %v, want it to match GetFinding's %v", *list[0].RemediationDueOn, *afterGet.RemediationDueOn)
	}
}

// ---------------------------------------------------------------------------------------------
// Report profile field visibility
// ---------------------------------------------------------------------------------------------

func TestFieldVisibilityDefaultHiddenWithoutProfile(t *testing.T) {
	st, _, rs := newTestReadFixture(t)
	client := mustCreateTestClient(t, st, "Acme")
	e := mustCreateTestEngagement(t, st, client.ID, nil) // no profile assigned
	asset := mustCreateTestAsset(t, st, e.ID)
	cvss := "AV:N/AC:L"
	f := mustCreatePublishedFinding(t, st, e.ID, asset.ID, func(in *store.FindingInput) { in.CVSSVector = &cvss })

	got, err := rs.GetFinding(context.Background(), testActor(client.ID), f.ID)
	if err != nil {
		t.Fatalf("GetFinding: %v", err)
	}
	if got.CVSSVector != nil {
		t.Errorf("CVSSVector = %v, want nil: no profile assigned means negação por padrão", got.CVSSVector)
	}
}

// TestPortalGetFindingRiskNeverGatedByProfile is task FIELD-RISK's own required proof for the
// portal: risk is optional (unlike ExecutiveSummary/TechnicalDescription/Recommendation) but, like
// those three and unlike CVSSVector/ChainNote/ReferencesNote, GetFinding must copy it
// unconditionally -- no profile assigned at all (the same "negação por padrão" setup
// TestFieldVisibilityDefaultHiddenWithoutProfile uses to prove CVSSVector gets hidden) must still
// leave Risk visible, since read.go never gates it behind visible("risk").
func TestPortalGetFindingRiskNeverGatedByProfile(t *testing.T) {
	st, _, rs := newTestReadFixture(t)
	client := mustCreateTestClient(t, st, "Acme")
	e := mustCreateTestEngagement(t, st, client.ID, nil) // no profile assigned
	asset := mustCreateTestAsset(t, st, e.ID)
	f := mustCreatePublishedFinding(t, st, e.ID, asset.ID, func(in *store.FindingInput) {
		in.Risk = "Client data exposure and reputational damage if exploited."
	})

	got, err := rs.GetFinding(context.Background(), testActor(client.ID), f.ID)
	if err != nil {
		t.Fatalf("GetFinding: %v", err)
	}
	if got.Risk != "Client data exposure and reputational damage if exploited." {
		t.Errorf("Risk = %q, want copied unconditionally with no profile assigned", got.Risk)
	}
}

func TestFieldVisibilityEnabledByProfileDefault(t *testing.T) {
	st, db, rs := newTestReadFixture(t)
	client := mustCreateTestClient(t, st, "Acme")
	mustCreateReportProfile(t, db, "profile-1", map[string]bool{"cvss_vector": true})
	profileID := "profile-1"
	e := mustCreateTestEngagement(t, st, client.ID, &profileID)
	asset := mustCreateTestAsset(t, st, e.ID)
	cvss := "AV:N/AC:L"
	f := mustCreatePublishedFinding(t, st, e.ID, asset.ID, func(in *store.FindingInput) { in.CVSSVector = &cvss })

	got, err := rs.GetFinding(context.Background(), testActor(client.ID), f.ID)
	if err != nil {
		t.Fatalf("GetFinding: %v", err)
	}
	if got.CVSSVector == nil || *got.CVSSVector != cvss {
		t.Errorf("CVSSVector = %v, want %q, enabled by the profile default", got.CVSSVector, cvss)
	}
}

// TestFieldVisibilityEnabledByProfileDefaultReferencesNote is Fase 23's own required proof that
// references_note (a new client-facing field, reported directly) is actually wired into
// read.go's own visibility gate for the portal specifically -- TestFieldVisibilityEnabledByProfileDefault
// above already proves the underlying mechanism generically (via cvss_vector), but not the specific
// `if visible("references_note")` branch GetFinding needed added, which a copy-paste slip or a
// "references_note" vs "referencesNote" key mismatch would not be caught by that one alone.
func TestFieldVisibilityEnabledByProfileDefaultReferencesNote(t *testing.T) {
	st, db, rs := newTestReadFixture(t)
	client := mustCreateTestClient(t, st, "Acme")
	mustCreateReportProfile(t, db, "profile-1", map[string]bool{"references_note": true})
	profileID := "profile-1"
	e := mustCreateTestEngagement(t, st, client.ID, &profileID)
	asset := mustCreateTestAsset(t, st, e.ID)
	f := mustCreatePublishedFinding(t, st, e.ID, asset.ID, func(in *store.FindingInput) {
		in.ReferencesNote = "https://owasp.org/www-community/attacks/SQL_Injection"
	})

	got, err := rs.GetFinding(context.Background(), testActor(client.ID), f.ID)
	if err != nil {
		t.Fatalf("GetFinding: %v", err)
	}
	if got.ReferencesNote != "https://owasp.org/www-community/attacks/SQL_Injection" {
		t.Errorf("ReferencesNote = %q, want it enabled by the profile default", got.ReferencesNote)
	}
}

func TestFieldVisibilityOverriddenPerFinding(t *testing.T) {
	st, db, rs := newTestReadFixture(t)
	client := mustCreateTestClient(t, st, "Acme")
	mustCreateReportProfile(t, db, "profile-1", map[string]bool{"chain_note": true})
	profileID := "profile-1"
	e := mustCreateTestEngagement(t, st, client.ID, &profileID)
	asset := mustCreateTestAsset(t, st, e.ID)
	f := mustCreatePublishedFinding(t, st, e.ID, asset.ID, func(in *store.FindingInput) {
		in.ChainNote = "part of chain X"
	})

	// The profile default enables chain_note, but this specific finding overrides it to hidden.
	setFieldOverride(t, db, "profile-1", f.ID, "chain_note", false)

	got, err := rs.GetFinding(context.Background(), testActor(client.ID), f.ID)
	if err != nil {
		t.Fatalf("GetFinding: %v", err)
	}
	if got.ChainNote != "" {
		t.Errorf("ChainNote = %q, want empty: the per-finding override hides it despite the profile default", got.ChainNote)
	}
}

// TestFieldVisibilityNeverExposesInternalOnlyEvenIfConfigured proves domain.FieldVisibility's own
// unconditional internal_only refusal actually reaches the portal: a malformed profile row naming
// an internal_only field key as enabled must not make it visible.
func TestFieldVisibilityNeverExposesInternalOnlyEvenIfConfigured(t *testing.T) {
	st, db, rs := newTestReadFixture(t)
	client := mustCreateTestClient(t, st, "Acme")
	mustCreateReportProfile(t, db, "profile-1", map[string]bool{"exploitation_steps": true})
	profileID := "profile-1"
	e := mustCreateTestEngagement(t, st, client.ID, &profileID)
	_ = e

	nullableProfileID := sql.NullString{String: "profile-1", Valid: true}
	visible, err := rs.fieldVisibility(context.Background(), nullableProfileID, "irrelevant-finding")
	if err != nil {
		t.Fatalf("fieldVisibility: %v", err)
	}
	if visible("exploitation_steps") {
		t.Fatal("exploitation_steps reads as visible despite a profile row claiming to enable it")
	}
}

// ---------------------------------------------------------------------------------------------
// Evidence and retests
// ---------------------------------------------------------------------------------------------

func TestGetFindingIncludesEvidenceRenditionsOnly(t *testing.T) {
	st, db, rs := newTestReadFixture(t)
	client := mustCreateTestClient(t, st, "Acme")
	e := mustCreateTestEngagement(t, st, client.ID, nil)
	asset := mustCreateTestAsset(t, st, e.ID)
	f := mustCreatePublishedFinding(t, st, e.ID, asset.ID, nil)

	fid := f.ID
	insertRawEvidenceWithRendition(t, db, "ev-1", e.ID, &fid, nil, "image", "screenshot", 0)

	got, err := rs.GetFinding(context.Background(), testActor(client.ID), f.ID)
	if err != nil {
		t.Fatalf("GetFinding: %v", err)
	}
	if len(got.Evidence) != 1 {
		t.Fatalf("Evidence = %+v, want 1 entry", got.Evidence)
	}
	if got.Evidence[0].RenditionID != "ev-1-rendition" || got.Evidence[0].Caption != "screenshot" {
		t.Fatalf("Evidence[0] = %+v", got.Evidence[0])
	}
}

func TestGetFindingIncludesRetestsWithTheirOwnEvidence(t *testing.T) {
	st, db, rs := newTestReadFixture(t)
	client := mustCreateTestClient(t, st, "Acme")
	e := mustCreateTestEngagement(t, st, client.ID, nil)
	asset := mustCreateTestAsset(t, st, e.ID)
	f := mustCreatePublishedFinding(t, st, e.ID, asset.ID, nil)

	rt, err := st.CreateRetest(context.Background(), e.ID, f.ID, store.RetestInput{
		PerformedOn: "2026-02-01", Result: domain.RetestEffective, Notes: "confirmed fixed",
	})
	if err != nil {
		t.Fatalf("CreateRetest: %v", err)
	}
	rid := rt.ID
	insertRawEvidenceWithRendition(t, db, "ev-2", e.ID, nil, &rid, "image", "proof of fix", 0)

	got, err := rs.GetFinding(context.Background(), testActor(client.ID), f.ID)
	if err != nil {
		t.Fatalf("GetFinding: %v", err)
	}
	if len(got.Retests) != 1 {
		t.Fatalf("Retests = %+v, want 1", got.Retests)
	}
	if got.Retests[0].Result != "effective" || got.Retests[0].Notes != "confirmed fixed" {
		t.Errorf("Retests[0] = %+v", got.Retests[0])
	}
	if len(got.Retests[0].Evidence) != 1 || got.Retests[0].Evidence[0].RenditionID != "ev-2-rendition" {
		t.Errorf("Retests[0].Evidence = %+v", got.Retests[0].Evidence)
	}
}

// ---------------------------------------------------------------------------------------------
// Reports
// ---------------------------------------------------------------------------------------------

func TestListReportsOnlyReleased(t *testing.T) {
	st, db, rs := newTestReadFixture(t)
	client := mustCreateTestClient(t, st, "Acme")
	e := mustCreateTestEngagement(t, st, client.ID, nil)
	insertRawGeneratedReport(t, st, db, "report-1", e.ID, "pdf", true)
	insertRawGeneratedReport(t, st, db, "report-2", e.ID, "pdf", false)

	got, err := rs.ListReports(context.Background(), testActor(client.ID), e.ID)
	if err != nil {
		t.Fatalf("ListReports: %v", err)
	}
	if len(got) != 1 || got[0].ID != "report-1" {
		t.Fatalf("got = %+v, want only the released report", got)
	}
}

// TestListReportsIncludesSignedMetadata is task REPORT-SIGNED-IMPORT item 4's own required proof
// for the list side: a milestone with a signed artefact imported reports signed=true with its own
// provider/signed_at, and its own SHA256 -- not the generated report's -- while a milestone with
// none stays exactly as it always has.
func TestListReportsIncludesSignedMetadata(t *testing.T) {
	st, db, rs := newTestReadFixture(t)
	client := mustCreateTestClient(t, st, "Acme")
	e := mustCreateTestEngagement(t, st, client.ID, nil)
	insertRawGeneratedReport(t, st, db, "report-1", e.ID, "pdf", true)
	insertRawGeneratedReport(t, st, db, "report-2", e.ID, "pdf", true)
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := db.ExecContext(context.Background(), `
		INSERT INTO generated_report_signature (
			id, generated_report_id, storage_path, size_bytes, sha256, enc_scheme,
			provider, signed_at, reference, imported_at
		) VALUES ('sig-1', 'report-1', 'report-1-signed', 200, 'signedhash', 'none', 'ICP-Brasil', ?, '', ?)`,
		now, now,
	); err != nil {
		t.Fatalf("insert generated_report_signature: %v", err)
	}

	got, err := rs.ListReports(context.Background(), testActor(client.ID), e.ID)
	if err != nil {
		t.Fatalf("ListReports: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("got = %+v, want 2 reports", got)
	}
	var signed, unsigned PortalReport
	for _, rep := range got {
		if rep.ID == "report-1" {
			signed = rep
		} else {
			unsigned = rep
		}
	}
	if !signed.Signed || signed.SignedProvider != "ICP-Brasil" ||
		signed.SHA256 != "signedhash" || signed.SizeBytes != 200 {
		t.Errorf("signed report = %+v, want signed=true, provider ICP-Brasil, its own sha256/size_bytes", signed)
	}
	if unsigned.Signed || unsigned.SignedProvider != "" || unsigned.SHA256 != "deadbeef" {
		t.Errorf("unsigned report = %+v, want signed=false and the generated report's own sha256", unsigned)
	}
}

func TestListReportsScopedToClientReturnsEmpty(t *testing.T) {
	st, db, rs := newTestReadFixture(t)
	clientA := mustCreateTestClient(t, st, "Acme")
	clientB := mustCreateTestClient(t, st, "Globex")
	e := mustCreateTestEngagement(t, st, clientA.ID, nil)
	insertRawGeneratedReport(t, st, db, "report-1", e.ID, "pdf", true)

	got, err := rs.ListReports(context.Background(), testActor(clientB.ID), e.ID)
	if err != nil {
		t.Fatalf("ListReports: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("got %d reports, want 0: this engagement belongs to a different client", len(got))
	}
}

// ---------------------------------------------------------------------------------------------
// Audit: docs/security.md section 9's minimum, "acesso do cliente a engajamento e a achado"
// ---------------------------------------------------------------------------------------------

func findAuditEvent(events []store.AuditEvent, action, subjectID string) *store.AuditEvent {
	for i := range events {
		if events[i].Action == action && events[i].SubjectID == subjectID {
			return &events[i]
		}
	}
	return nil
}

func TestGetEngagementRecordsAuditOnSuccess(t *testing.T) {
	st, _, rs := newTestReadFixture(t)
	client := mustCreateTestClient(t, st, "Acme")
	e := mustCreateTestEngagement(t, st, client.ID, nil)
	actor := testActor(client.ID)

	if _, err := rs.GetEngagement(context.Background(), actor, e.ID); err != nil {
		t.Fatalf("GetEngagement: %v", err)
	}

	events, err := st.ListAuditEvents(context.Background(), store.AuditEventFilter{}, "", 1000)
	if err != nil {
		t.Fatalf("ListAuditEvents: %v", err)
	}
	found := findAuditEvent(events, "portal.engagement.access", e.ID)
	if found == nil {
		t.Fatal("no audit event recorded for a successful GetEngagement")
	}
	if found.Result != store.AuditResultSuccess {
		t.Errorf("Result = %q, want success", found.Result)
	}
	if found.ActorUserID == nil || *found.ActorUserID != actor.UserID {
		t.Errorf("ActorUserID = %v, want %q", found.ActorUserID, actor.UserID)
	}
	if found.Surface != store.AuditSurfacePortal || found.ActorKind != store.AuditActorClient {
		t.Errorf("Surface/ActorKind = %q/%q, want portal/client", found.Surface, found.ActorKind)
	}
}

// TestGetEngagementRecordsAuditOnDenial is the production-code half of what task 6.4 needs to
// test: api/openapi-portal.yaml's own words for GET /engagements, "any attempt is audited as
// denied," did not exist before this task -- see the final report.
func TestGetEngagementRecordsAuditOnDenial(t *testing.T) {
	st, _, rs := newTestReadFixture(t)
	clientA := mustCreateTestClient(t, st, "Acme")
	clientB := mustCreateTestClient(t, st, "Globex")
	e := mustCreateTestEngagement(t, st, clientA.ID, nil)
	actor := testActor(clientB.ID)

	if _, err := rs.GetEngagement(context.Background(), actor, e.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("GetEngagement: err = %v, want store.ErrNotFound", err)
	}

	events, err := st.ListAuditEvents(context.Background(), store.AuditEventFilter{}, "", 1000)
	if err != nil {
		t.Fatalf("ListAuditEvents: %v", err)
	}
	found := findAuditEvent(events, "portal.engagement.access", e.ID)
	if found == nil {
		t.Fatal("no audit event recorded for a denied GetEngagement")
	}
	if found.Result != store.AuditResultDenied {
		t.Errorf("Result = %q, want denied", found.Result)
	}
	if found.ActorUserID == nil || *found.ActorUserID != actor.UserID {
		t.Errorf("ActorUserID = %v, want %q: the audit names who attempted it", found.ActorUserID, actor.UserID)
	}
}

func TestGetFindingRecordsAuditOnSuccess(t *testing.T) {
	st, _, rs := newTestReadFixture(t)
	client := mustCreateTestClient(t, st, "Acme")
	e := mustCreateTestEngagement(t, st, client.ID, nil)
	asset := mustCreateTestAsset(t, st, e.ID)
	f := mustCreatePublishedFinding(t, st, e.ID, asset.ID, nil)

	if _, err := rs.GetFinding(context.Background(), testActor(client.ID), f.ID); err != nil {
		t.Fatalf("GetFinding: %v", err)
	}

	events, err := st.ListAuditEvents(context.Background(), store.AuditEventFilter{}, "", 1000)
	if err != nil {
		t.Fatalf("ListAuditEvents: %v", err)
	}
	found := findAuditEvent(events, "portal.finding.access", f.ID)
	if found == nil {
		t.Fatal("no audit event recorded for a successful GetFinding")
	}
	if found.Result != store.AuditResultSuccess {
		t.Errorf("Result = %q, want success", found.Result)
	}
}

func TestGetFindingRecordsAuditOnDenial(t *testing.T) {
	st, _, rs := newTestReadFixture(t)
	clientA := mustCreateTestClient(t, st, "Acme")
	clientB := mustCreateTestClient(t, st, "Globex")
	e := mustCreateTestEngagement(t, st, clientA.ID, nil)
	asset := mustCreateTestAsset(t, st, e.ID)
	f := mustCreatePublishedFinding(t, st, e.ID, asset.ID, nil)

	if _, err := rs.GetFinding(context.Background(), testActor(clientB.ID), f.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("GetFinding: err = %v, want store.ErrNotFound", err)
	}

	events, err := st.ListAuditEvents(context.Background(), store.AuditEventFilter{}, "", 1000)
	if err != nil {
		t.Fatalf("ListAuditEvents: %v", err)
	}
	found := findAuditEvent(events, "portal.finding.access", f.ID)
	if found == nil {
		t.Fatal("no audit event recorded for a denied GetFinding")
	}
	if found.Result != store.AuditResultDenied {
		t.Errorf("Result = %q, want denied", found.Result)
	}
}

// TestListReportsTellsTheDocumentsApart is contract 5: two documents reach the client as PDFs, and
// the client has no other way to know which is the engagement's report and which is the summary that
// carries only its outcome.
//
// It also pins what must not travel: summary_of_report_id is the link the system keeps, and the
// client sees what the document prints, not that.
func TestListReportsTellsTheDocumentsApart(t *testing.T) {
	st, db, rs := newTestReadFixture(t)
	client := mustCreateTestClient(t, st, "Acme")
	e := mustCreateTestEngagement(t, st, client.ID, nil)
	insertRawGeneratedReport(t, st, db, "report-full", e.ID, "pdf", true)
	insertRawGeneratedReport(t, st, db, "report-summary", e.ID, "pdf", true)
	if _, err := db.ExecContext(context.Background(),
		`UPDATE generated_report SET document_kind = 'retest_summary', summary_of_report_id = 'report-full'
		 WHERE id = 'report-summary'`); err != nil {
		t.Fatalf("make one of them a summary: %v", err)
	}

	got, err := rs.ListReports(context.Background(), testActor(client.ID), e.ID)
	if err != nil {
		t.Fatalf("ListReports: %v", err)
	}
	kinds := map[string]string{}
	for _, rep := range got {
		kinds[rep.ID] = rep.DocumentKind
	}
	if kinds["report-full"] != "full" {
		t.Errorf("the full report is listed as %q, want full", kinds["report-full"])
	}
	if kinds["report-summary"] != "retest_summary" {
		t.Errorf("the summary is listed as %q, want retest_summary: both are PDFs, and this is what "+
			"tells the client which document they are looking at", kinds["report-summary"])
	}

	// What the portal must not carry. Asserted over the serialised response, because a field added to
	// the struct without being wanted here is exactly what would slip through a check on the struct.
	body, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(body), "summary_of_report_id") || strings.Contains(string(body), "report-full\"") &&
		strings.Contains(string(body), "summary_of") {
		t.Errorf("the portal exposes the internal link between the two documents: %s", body)
	}
}

// TestGetFindingUnderRevisionFollowsAnEvidenceWrite is the client-facing half of task
// THE-EVIDENCE-COUNTS-AS-A-CHANGE, and it is here because the consequence is deliberate rather
// than incidental: annotating a published finding's evidence now shows the client an "under
// revision" badge until someone republishes. The badge tells the truth, because the renditions the
// portal serves are regenerated on every publish, so the image the client holds is the old one
// until then. Proved rather than discovered in production, which is what the task asks for.
func TestGetFindingUnderRevisionFollowsAnEvidenceWrite(t *testing.T) {
	ctx := context.Background()
	st, _, rs := newTestReadFixture(t)
	client := mustCreateTestClient(t, st, "Acme")
	e := mustCreateTestEngagement(t, st, client.ID, nil)
	asset := mustCreateTestAsset(t, st, e.ID)
	f := mustCreatePublishedFinding(t, st, e.ID, asset.ID, nil)

	got, err := rs.GetFinding(ctx, testActor(client.ID), f.ID)
	if err != nil {
		t.Fatalf("GetFinding: %v", err)
	}
	if got.UnderRevision {
		t.Fatal("UnderRevision = true right after publish, want false: the scene starts settled")
	}

	master := mustGeneratePortalEvidenceMaster(t)
	root := t.TempDir()
	item, err := st.CreateEvidence(ctx, e.ID, f.ID, mustIngestPortalPNG(t), "shot.png", "", nil, master, root)
	if err != nil {
		t.Fatalf("CreateEvidence: %v", err)
	}

	got, err = rs.GetFinding(ctx, testActor(client.ID), f.ID)
	if err != nil {
		t.Fatalf("GetFinding: %v", err)
	}
	if !got.UnderRevision {
		t.Error("UnderRevision = false after attaching evidence to a published finding, want true:" +
			" the deliverable diverged from what the client holds, and the badge is what says so")
	}

	// And the same for a write to evidence that was already there, which is the case the report
	// that prompted this task actually described.
	if _, err := st.UpdateEvidence(ctx, e.ID, item.ID, "a caption the client has not seen", 0); err != nil {
		t.Fatalf("UpdateEvidence: %v", err)
	}
	if got, err = rs.GetFinding(ctx, testActor(client.ID), f.ID); err != nil {
		t.Fatalf("GetFinding: %v", err)
	}
	if !got.UnderRevision {
		t.Error("UnderRevision = false after recaptioning the evidence, want true")
	}
}

// mustGeneratePortalEvidenceMaster and mustIngestPortalPNG are this file's own minimum for building
// real evidence: the portal package has no evidence fixtures of its own, since nothing it serves is
// written through it.
func mustGeneratePortalEvidenceMaster(t *testing.T) *crypto.MasterIdentity {
	t.Helper()
	m, err := crypto.GenerateMasterIdentity()
	if err != nil {
		t.Fatalf("GenerateMasterIdentity: %v", err)
	}
	return m
}

func mustIngestPortalPNG(t *testing.T) *evidence.Result {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 16, 12))); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	ingested, err := evidence.Ingest(bytes.NewReader(buf.Bytes()), 0, evidence.DefaultLimits)
	if err != nil {
		t.Fatalf("Ingest: %v", err)
	}
	return ingested
}
