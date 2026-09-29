// SPDX-License-Identifier: AGPL-3.0-only

package report

import (
	"bytes"
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/mentesan/peart/internal/compliance"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// mustInsertRawReleaser inserts a bare user_account row, satisfying generated_report's own CHECK
// that released_by is non-null exactly when released_at is: this package has no store-level
// CreateInternalAccount test helper of its own, only mustInsertReportProfile's raw-SQL precedent
// (queue_test.go) to follow.
func mustInsertRawReleaser(t *testing.T, db *sql.DB) string {
	t.Helper()
	id := "releaser-1"
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := db.ExecContext(context.Background(), `
		INSERT INTO user_account (id, kind, role, email, display_name, password_hash, totp_enabled, is_active, created_at, updated_at)
		VALUES (?, 'internal', 'admin', ?, ?, 'x', 0, 0, ?, ?)`,
		id, id+"@example.com", id, now, now,
	)
	if err != nil {
		t.Fatalf("insert raw releaser: %v", err)
	}
	return id
}

// TestLoadInputPopulatesFindingImages is loadFindingAssets' own required proof at the LoadInput
// layer: a finding's own published, image-kind evidence with a rendition already on disk must
// surface as ResolvedFinding.Images -- reported directly, attaching evidence never made it into a
// report by itself before this; GenerateHTML's own automatic gallery (html.go) depends entirely on
// this list actually being populated. Also proves loader.go's own documented drop rule still holds
// for this same list: evidence with no rendition yet (added after the finding's last publish) is
// silently absent, not an error.
func TestLoadInputPopulatesFindingImages(t *testing.T) {
	ctx := context.Background()
	st, db := newQueueTestStore(t)

	c, err := st.CreateClient(ctx, store.ClientInput{LegalName: "Acme S.A.", DisplayName: "Acme", IsActive: true})
	if err != nil {
		t.Fatalf("CreateClient: %v", err)
	}
	e, err := st.CreateEngagement(ctx, store.EngagementInput{ClientID: c.ID, Title: "Test engagement"})
	if err != nil {
		t.Fatalf("CreateEngagement: %v", err)
	}
	a, err := st.CreateAsset(ctx, e.ID, store.AssetInput{Name: "Website", Kind: domain.AssetKindWebApp})
	if err != nil {
		t.Fatalf("CreateAsset: %v", err)
	}
	f, err := st.CreateFinding(ctx, e.ID, store.FindingInput{
		AssetID: a.ID, Title: "SQL injection in login", Severity: domain.SeverityCritical,
		ExecutiveSummary:     "The login endpoint is vulnerable to SQL injection.",
		TechnicalDescription: "The password parameter is concatenated directly into the query.",
		Recommendation:       "Use parameterized queries throughout.",
	}, nil)
	if err != nil {
		t.Fatalf("CreateFinding: %v", err)
	}

	master := mustGenerateQueueMaster(t)
	evidenceRoot, renditionRoot := t.TempDir(), t.TempDir()
	withRendition, err := st.CreateEvidence(
		ctx, e.ID, f.ID, mustIngestPNGResult(t, 12, 9), "screenshot.png", "found this", nil, master, evidenceRoot,
	)
	if err != nil {
		t.Fatalf("CreateEvidence (with rendition): %v", err)
	}

	pub, err := st.Publish(ctx, e.ID, f.ID, "", nil)
	if err != nil {
		t.Fatalf("Publish: %v", err)
	}
	if err := st.GenerateRenditions(ctx, e.ID, f.ID, pub.Revision.ID, master, evidenceRoot, renditionRoot); err != nil {
		t.Fatalf("GenerateRenditions: %v", err)
	}

	// Added after the publish GenerateRenditions above ran for: no rendition on disk for this one,
	// so it must be silently absent from Images, not an error and not included anyway.
	if _, err := st.CreateEvidence(
		ctx, e.ID, f.ID, mustIngestPNGResult(t, 12, 9), "too-late.png", "added after publish", nil, master, evidenceRoot,
	); err != nil {
		t.Fatalf("CreateEvidence (no rendition): %v", err)
	}

	profileID := "profile-" + e.ID
	mustInsertReportProfile(t, db, profileID)

	in, _, _, err := LoadInput(ctx, st, e.ID, profileID, "", renditionRoot, t.TempDir())
	if err != nil {
		t.Fatalf("LoadInput: %v", err)
	}
	if len(in.Findings) != 1 {
		t.Fatalf("Findings = %d, want 1", len(in.Findings))
	}
	images := in.Findings[0].Images
	if len(images) != 1 {
		t.Fatalf("Images = %d, want 1 (only the one with a rendition on disk): %+v", len(images), images)
	}
	if images[0].ID != withRendition.ID {
		t.Errorf("Images[0].ID = %q, want %q", images[0].ID, withRendition.ID)
	}
	if images[0].Caption != "found this" {
		t.Errorf("Images[0].Caption = %q, want %q", images[0].Caption, "found this")
	}
}

// TestLoadInputReadsRemediationDueOnLive is task 16.7's own required proof for the cross-cutting
// bug this task's own investigation found: remediation_due_on must be read live off the working-copy
// finding row LoadInput already has, the same way VerificationStatus, Disposition and
// DispositionReason already are (see this function's own doc comment and ADR 0006), never off the
// frozen snapshot. A finding published before its first release always freezes a nil
// remediation_due_on into its snapshot; if LoadInput read that frozen value instead of the live
// column, the date ReleaseGeneratedReport computes would never surface in any report generated from
// that same publication, silently defeating the whole feature.
func TestLoadInputReadsRemediationDueOnLive(t *testing.T) {
	ctx := context.Background()
	st, db := newQueueTestStore(t)

	c, err := st.CreateClient(ctx, store.ClientInput{LegalName: "Acme S.A.", DisplayName: "Acme", IsActive: true})
	if err != nil {
		t.Fatalf("CreateClient: %v", err)
	}
	e, err := st.CreateEngagement(ctx, store.EngagementInput{ClientID: c.ID, Title: "Test engagement"})
	if err != nil {
		t.Fatalf("CreateEngagement: %v", err)
	}
	a, err := st.CreateAsset(ctx, e.ID, store.AssetInput{Name: "Website", Kind: domain.AssetKindWebApp})
	if err != nil {
		t.Fatalf("CreateAsset: %v", err)
	}
	f, err := st.CreateFinding(ctx, e.ID, store.FindingInput{
		AssetID: a.ID, Title: "SQL injection in login", Severity: domain.SeverityCritical,
		ExecutiveSummary:     "The login endpoint is vulnerable to SQL injection.",
		TechnicalDescription: "The password parameter is concatenated directly into the query.",
		Recommendation:       "Use parameterized queries throughout.",
	}, nil)
	if err != nil {
		t.Fatalf("CreateFinding: %v", err)
	}

	// Publish BEFORE any release: the frozen snapshot's own remediation_due_on (if LoadInput read it)
	// would be nil forever from this point on, regardless of what happens to the live column later.
	if _, err := st.Publish(ctx, e.ID, f.ID, "", nil); err != nil {
		t.Fatalf("Publish: %v", err)
	}

	profileID := "profile-" + e.ID
	mustInsertReportProfile(t, db, profileID)
	renditionRoot := t.TempDir()

	beforeRelease, _, _, err := LoadInput(ctx, st, e.ID, profileID, "", renditionRoot, t.TempDir())
	if err != nil {
		t.Fatalf("LoadInput (before release): %v", err)
	}
	if len(beforeRelease.Findings) != 1 {
		t.Fatalf("Findings = %d, want 1", len(beforeRelease.Findings))
	}
	if beforeRelease.Findings[0].RemediationDueOn != nil {
		t.Errorf("RemediationDueOn before any release = %v, want nil", beforeRelease.Findings[0].RemediationDueOn)
	}

	// Release a report that includes this finding's published revision -- this is what should fix
	// remediation_due_on on the live finding row (internal/store's own report_test.go proves the
	// store half of this already; this test is only about which of the two sources LoadInput reads).
	r, err := st.CreateGeneratedReport(
		ctx, e.ID, nil, "x", domain.ReportFormatPDF, domain.ReportDocumentKindFull, "en", nil)
	if err != nil {
		t.Fatalf("CreateGeneratedReport: %v", err)
	}
	got, err := st.GetFinding(ctx, e.ID, f.ID)
	if err != nil {
		t.Fatalf("GetFinding: %v", err)
	}
	if _, err := st.FinalizeGeneratedReport(ctx, e.ID, r.ID, []byte("x"), []string{*got.PublishedRevisionID}, t.TempDir()); err != nil {
		t.Fatalf("FinalizeGeneratedReport: %v", err)
	}
	releaser := mustInsertRawReleaser(t, db)
	if _, err := st.ReleaseGeneratedReport(ctx, e.ID, r.ID, &releaser, ""); err != nil {
		t.Fatalf("ReleaseGeneratedReport: %v", err)
	}

	afterRelease, _, _, err := LoadInput(ctx, st, e.ID, profileID, "", renditionRoot, t.TempDir())
	if err != nil {
		t.Fatalf("LoadInput (after release): %v", err)
	}
	if len(afterRelease.Findings) != 1 {
		t.Fatalf("Findings = %d, want 1", len(afterRelease.Findings))
	}
	if afterRelease.Findings[0].RemediationDueOn == nil {
		t.Fatal("RemediationDueOn after release = nil, want it fixed: LoadInput must read it live, not off the frozen snapshot")
	}
}

// TestLoadInputUsesFrozenNISTProvenanceForReleasedReport is task COMPLIANCE-FROZEN-PROVENANCE's own
// central behavioral proof: a released report's own provenance line cites what that release actually
// froze, never whatever the live crosswalk says today, while a document with no report context at
// all (the ordinary "generate a fresh one" path every other loader_test.go case already exercises)
// keeps reading live, completely unaffected. Checked at both format writers (HTML and Markdown), the
// ticket's own explicit success criterion -- this is the caller-facing text PEART actually presents,
// not just LoadInput's own three internal fields.
//
// The embedded crosswalk (catalogs/crosswalks/cwe-nist-800-53-rev5-1.0.yaml, real 1.0/5/4.20) cannot
// be changed at test time, so "a crosswalk version bump happened after this release" is simulated the
// other way around: the frozen row is force-set, by raw SQL, to values standing in for what an
// earlier crosswalk would have looked like -- the same "raw SQL for otherwise-unreachable fixture
// state" precedent mustInsertRawReleaser above already follows, since no production API can rewrite an
// already-frozen row (migrations/0022's own doc comment: "o congelado fica congelado"). Whichever
// direction the simulated change points, the property under test is the same: the released report's
// own re-render must show the frozen numbers, and a draft must show the real, live ones, regardless of
// what the frozen row happens to hold.
func TestLoadInputUsesFrozenNISTProvenanceForReleasedReport(t *testing.T) {
	ctx := context.Background()
	st, db := newQueueTestStore(t)

	c, err := st.CreateClient(ctx, store.ClientInput{LegalName: "Acme S.A.", DisplayName: "Acme", IsActive: true})
	if err != nil {
		t.Fatalf("CreateClient: %v", err)
	}
	e, err := st.CreateEngagement(ctx, store.EngagementInput{ClientID: c.ID, Title: "Test engagement"})
	if err != nil {
		t.Fatalf("CreateEngagement: %v", err)
	}
	a, err := st.CreateAsset(ctx, e.ID, store.AssetInput{Name: "Website", Kind: domain.AssetKindWebApp})
	if err != nil {
		t.Fatalf("CreateAsset: %v", err)
	}
	f, err := st.CreateFinding(ctx, e.ID, store.FindingInput{
		AssetID: a.ID, Title: "SQL injection in login", Severity: domain.SeverityCritical,
		ExecutiveSummary:     "The login endpoint is vulnerable to SQL injection.",
		TechnicalDescription: "The password parameter is concatenated directly into the query.",
		Recommendation:       "Use parameterized queries throughout.",
	}, nil)
	if err != nil {
		t.Fatalf("CreateFinding: %v", err)
	}
	// A curated override, not a real CWE-linked technique, is the cheapest way to give this finding a
	// non-empty composed NIST control -- exactly report_test.go's own precedent
	// (TestReleaseGeneratedReportFreezesComplianceControls) for the identical need.
	if _, err := st.UpsertComplianceControlOverride(ctx, e.ID, f.ID, store.ComplianceControlOverrideInput{
		Framework: "NIST-800-53", Control: "SC-8", Op: "add", Relation: "mitigates", Confidence: "high",
	}, nil); err != nil {
		t.Fatalf("UpsertComplianceControlOverride: %v", err)
	}

	pub, err := st.Publish(ctx, e.ID, f.ID, "", nil)
	if err != nil {
		t.Fatalf("Publish: %v", err)
	}

	profileID := "profile-" + e.ID
	mustInsertReportProfile(t, db, profileID)

	renditionRoot, installationRoot := t.TempDir(), t.TempDir()

	r, err := st.CreateGeneratedReport(
		ctx, e.ID, nil, "x", domain.ReportFormatPDF, domain.ReportDocumentKindFull, "en", nil)
	if err != nil {
		t.Fatalf("CreateGeneratedReport: %v", err)
	}

	// Pending, not yet released: the exact call queue.go's own run() makes for every ordinary
	// generation, before FinalizeGeneratedReport/ReleaseGeneratedReport ever run. Provenance must stay
	// live here -- this, not the empty-reportID case below, is the case production code actually hits
	// on every single generation.
	pending, _, _, err := LoadInput(ctx, st, e.ID, profileID, r.ID, renditionRoot, installationRoot)
	if err != nil {
		t.Fatalf("LoadInput (pending, not yet released): %v", err)
	}
	pendingNIST := pending.ComplianceProvenance[compliance.FrameworkNIST80053]
	if pendingNIST.CrosswalkVersion != "1.0" || pendingNIST.NISTRevision != "5" || pendingNIST.CWEVersion != "4.20" {
		t.Fatalf("pending report NIST provenance = %+v, want the live crosswalk's real 1.0/5/4.20", pendingNIST)
	}

	if _, err := st.FinalizeGeneratedReport(
		ctx, e.ID, r.ID, []byte("x"), []string{pub.Revision.ID}, t.TempDir(),
	); err != nil {
		t.Fatalf("FinalizeGeneratedReport: %v", err)
	}
	releaser := mustInsertRawReleaser(t, db)
	if _, err := st.ReleaseGeneratedReport(ctx, e.ID, r.ID, &releaser, ""); err != nil {
		t.Fatalf("ReleaseGeneratedReport: %v", err)
	}

	if _, err := db.ExecContext(ctx, `
		UPDATE generated_report_compliance_control
		SET crosswalk_version = '0.9', nist_revision = '4', cwe_version = '4.19'
		WHERE report_id = ?`, r.ID,
	); err != nil {
		t.Fatalf("simulate a stale frozen crosswalk provenance: %v", err)
	}

	released, _, _, err := LoadInput(ctx, st, e.ID, profileID, r.ID, renditionRoot, installationRoot)
	if err != nil {
		t.Fatalf("LoadInput (released report): %v", err)
	}
	releasedNIST := released.ComplianceProvenance[compliance.FrameworkNIST80053]
	if releasedNIST.CrosswalkVersion != "0.9" || releasedNIST.NISTRevision != "4" || releasedNIST.CWEVersion != "4.19" {
		t.Fatalf("released report NIST provenance = %+v, want the frozen 0.9/4/4.19, not the live crosswalk", releasedNIST)
	}

	draft, _, _, err := LoadInput(ctx, st, e.ID, profileID, "", renditionRoot, installationRoot)
	if err != nil {
		t.Fatalf("LoadInput (draft, no report context): %v", err)
	}
	draftNIST := draft.ComplianceProvenance[compliance.FrameworkNIST80053]
	if draftNIST.CrosswalkVersion != "1.0" || draftNIST.NISTRevision != "5" || draftNIST.CWEVersion != "4.20" {
		t.Fatalf(
			"draft NIST provenance = %+v, want the live crosswalk's real 1.0/5/4.20, unaffected by the frozen mutation",
			draftNIST)
	}

	const wantFrozenLine = "NIST 800-53 rev4, PEART crosswalk v0.9, CWE 4.19"
	const wantLiveLine = "NIST 800-53 rev5, PEART crosswalk v1.0, CWE 4.20"

	releasedHTML, err := GenerateHTML(Resolve(released), EvidencePaths{})
	if err != nil {
		t.Fatalf("GenerateHTML (released): %v", err)
	}
	if !strings.Contains(releasedHTML, wantFrozenLine) {
		t.Errorf("released report HTML does not contain the frozen provenance line %q:\n%s", wantFrozenLine, releasedHTML)
	}
	if strings.Contains(releasedHTML, wantLiveLine) {
		t.Errorf("released report HTML contains the live provenance line %q, want the frozen one instead", wantLiveLine)
	}

	draftHTML, err := GenerateHTML(Resolve(draft), EvidencePaths{})
	if err != nil {
		t.Fatalf("GenerateHTML (draft): %v", err)
	}
	if !strings.Contains(draftHTML, wantLiveLine) {
		t.Errorf("draft HTML does not contain the live provenance line %q:\n%s", wantLiveLine, draftHTML)
	}

	releasedMD, err := GenerateMarkdown(Resolve(released))
	if err != nil {
		t.Fatalf("GenerateMarkdown (released): %v", err)
	}
	if !strings.Contains(releasedMD, wantFrozenLine) {
		t.Errorf("released report Markdown does not contain the frozen provenance line %q:\n%s", wantFrozenLine, releasedMD)
	}

	draftMD, err := GenerateMarkdown(Resolve(draft))
	if err != nil {
		t.Fatalf("GenerateMarkdown (draft): %v", err)
	}
	if !strings.Contains(draftMD, wantLiveLine) {
		t.Errorf("draft Markdown does not contain the live provenance line %q:\n%s", wantLiveLine, draftMD)
	}
}

// TestLoadInputRendersFrozenControlsForReleasedReport is task SELECTION-2-FREEZE's own second
// commit's central behavioral proof, the one the ticket itself calls out as not byte-identical
// inertia: a curated override added AFTER a report's release must never change what that already-
// released report goes on to render, while a fresh draft (or a later release) picks it up exactly as
// COMPLIANCE-OVERRIDE-CHECKPOINT always intended. Before this task, ComplianceBlocks composed live
// even for an already-released report (only the provenance line was frozen); this proves the controls
// themselves are frozen too. Reverting the released/draft branch in loader.go back to always composing
// live must break this test.
func TestLoadInputRendersFrozenControlsForReleasedReport(t *testing.T) {
	ctx := context.Background()
	st, db := newQueueTestStore(t)

	c, err := st.CreateClient(ctx, store.ClientInput{LegalName: "Acme S.A.", DisplayName: "Acme", IsActive: true})
	if err != nil {
		t.Fatalf("CreateClient: %v", err)
	}
	e, err := st.CreateEngagement(ctx, store.EngagementInput{ClientID: c.ID, Title: "Test engagement"})
	if err != nil {
		t.Fatalf("CreateEngagement: %v", err)
	}
	a, err := st.CreateAsset(ctx, e.ID, store.AssetInput{Name: "Website", Kind: domain.AssetKindWebApp})
	if err != nil {
		t.Fatalf("CreateAsset: %v", err)
	}
	f, err := st.CreateFinding(ctx, e.ID, store.FindingInput{
		AssetID: a.ID, Title: "SQL injection in login", Severity: domain.SeverityCritical,
		ExecutiveSummary:     "The login endpoint is vulnerable to SQL injection.",
		TechnicalDescription: "The password parameter is concatenated directly into the query.",
		Recommendation:       "Use parameterized queries throughout.",
	}, nil)
	if err != nil {
		t.Fatalf("CreateFinding: %v", err)
	}
	if _, err := st.UpsertComplianceControlOverride(ctx, e.ID, f.ID, store.ComplianceControlOverrideInput{
		Framework: "NIST-800-53", Control: "SC-8", Op: "add", Relation: "mitigates", Confidence: "high",
	}, nil); err != nil {
		t.Fatalf("UpsertComplianceControlOverride (SC-8, before release): %v", err)
	}

	pub, err := st.Publish(ctx, e.ID, f.ID, "", nil)
	if err != nil {
		t.Fatalf("Publish: %v", err)
	}

	profileID := "profile-" + e.ID
	mustInsertReportProfile(t, db, profileID)
	renditionRoot, installationRoot := t.TempDir(), t.TempDir()

	r, err := st.CreateGeneratedReport(
		ctx, e.ID, nil, "x", domain.ReportFormatPDF, domain.ReportDocumentKindFull, "en", nil)
	if err != nil {
		t.Fatalf("CreateGeneratedReport: %v", err)
	}
	if _, err := st.FinalizeGeneratedReport(
		ctx, e.ID, r.ID, []byte("x"), []string{pub.Revision.ID}, t.TempDir(),
	); err != nil {
		t.Fatalf("FinalizeGeneratedReport: %v", err)
	}
	releaser := mustInsertRawReleaser(t, db)
	if _, err := st.ReleaseGeneratedReport(ctx, e.ID, r.ID, &releaser, ""); err != nil {
		t.Fatalf("ReleaseGeneratedReport: %v", err)
	}

	// A second override, added after the release above already froze SC-8 alone -- the "drift" the
	// ticket names explicitly. A fresh draft must see it; the already-released report must not.
	if _, err := st.UpsertComplianceControlOverride(ctx, e.ID, f.ID, store.ComplianceControlOverrideInput{
		Framework: "NIST-800-53", Control: "AC-3", Op: "add", Relation: "mitigates", Confidence: "high",
	}, nil); err != nil {
		t.Fatalf("UpsertComplianceControlOverride (AC-3, after release): %v", err)
	}

	released, _, _, err := LoadInput(ctx, st, e.ID, profileID, r.ID, renditionRoot, installationRoot)
	if err != nil {
		t.Fatalf("LoadInput (released report): %v", err)
	}
	releasedControls := nistControlsOf(released.Findings[0])
	if !controlIDsContain(releasedControls, "SC-8") {
		t.Errorf("released report controls = %+v, want the frozen SC-8", releasedControls)
	}
	if controlIDsContain(releasedControls, "AC-3") {
		t.Errorf(
			"released report controls = %+v, want AC-3 absent -- it was overridden after release, "+
				"the frozen snapshot must not pick it up", releasedControls)
	}

	draft, _, _, err := LoadInput(ctx, st, e.ID, profileID, "", renditionRoot, installationRoot)
	if err != nil {
		t.Fatalf("LoadInput (draft, no report context): %v", err)
	}
	draftControls := nistControlsOf(draft.Findings[0])
	if !controlIDsContain(draftControls, "SC-8") || !controlIDsContain(draftControls, "AC-3") {
		t.Errorf("draft controls = %+v, want both SC-8 and the post-release AC-3, composed live", draftControls)
	}

	releasedHTML, err := GenerateHTML(Resolve(released), EvidencePaths{})
	if err != nil {
		t.Fatalf("GenerateHTML (released): %v", err)
	}
	if strings.Contains(releasedHTML, "AC-3") {
		t.Errorf("released report HTML mentions AC-3, want only the frozen SC-8:\n%s", releasedHTML)
	}

	draftHTML, err := GenerateHTML(Resolve(draft), EvidencePaths{})
	if err != nil {
		t.Fatalf("GenerateHTML (draft): %v", err)
	}
	if !strings.Contains(draftHTML, "AC-3") {
		t.Errorf("draft HTML does not mention the post-release AC-3:\n%s", draftHTML)
	}
}

func controlIDsContain(controls []compliance.ComposedControl, id string) bool {
	for _, c := range controls {
		if c.ControlID == id {
			return true
		}
	}
	return false
}

// TestLoadInputPopulatesReleasedVersions is the version-control table's own end-to-end proof: a
// prior release of any report (any profile or format) must reach Document.VersionHistory through
// LoadInput and Resolve together, not just at the isolated store layer report_test.go already
// covers.
func TestLoadInputPopulatesReleasedVersions(t *testing.T) {
	ctx := context.Background()
	st, db := newQueueTestStore(t)

	c, err := st.CreateClient(ctx, store.ClientInput{LegalName: "Acme S.A.", DisplayName: "Acme", IsActive: true})
	if err != nil {
		t.Fatalf("CreateClient: %v", err)
	}
	e, err := st.CreateEngagement(ctx, store.EngagementInput{ClientID: c.ID, Title: "Test engagement"})
	if err != nil {
		t.Fatalf("CreateEngagement: %v", err)
	}
	profileID := "profile-" + e.ID
	mustInsertReportProfile(t, db, profileID)

	before, _, _, err := LoadInput(ctx, st, e.ID, profileID, "", t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatalf("LoadInput (before release): %v", err)
	}
	if len(before.ReleasedVersions) != 0 {
		t.Fatalf("ReleasedVersions before any release = %d, want 0", len(before.ReleasedVersions))
	}
	if got := Resolve(before).VersionHistory; got != nil {
		t.Fatalf("Resolve(...).VersionHistory before any release = %+v, want nil", got)
	}

	r, err := st.CreateGeneratedReport(
		ctx, e.ID, nil, "x", domain.ReportFormatPDF, domain.ReportDocumentKindFull, "en", nil)
	if err != nil {
		t.Fatalf("CreateGeneratedReport: %v", err)
	}
	if _, err := st.FinalizeGeneratedReport(ctx, e.ID, r.ID, []byte("x"), nil, t.TempDir()); err != nil {
		t.Fatalf("FinalizeGeneratedReport: %v", err)
	}
	releaser := mustInsertRawReleaser(t, db)
	if _, err := st.ReleaseGeneratedReport(ctx, e.ID, r.ID, &releaser, "Initial delivery."); err != nil {
		t.Fatalf("ReleaseGeneratedReport: %v", err)
	}

	after, _, _, err := LoadInput(ctx, st, e.ID, profileID, "", t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatalf("LoadInput (after release): %v", err)
	}
	history := Resolve(after).VersionHistory
	if len(history) != 1 {
		t.Fatalf("VersionHistory = %+v, want exactly 1 entry", history)
	}
	if history[0].Version != "v1" || history[0].Author != releaser || history[0].Notes != "Initial delivery." {
		t.Errorf("VersionHistory[0] = %+v, want v1 by %q with the release note", history[0], releaser)
	}
}

// TestLoadInputPopulatesReleaseIdentifierFromReportID is task REPORT-SIGNED-IMPORT item 1's own
// proof for LoadInput's half of the release identifier: reportID names a real generated_report row,
// so LoadInput must read that row's own id and generated_at back into Input, unchanged by time.Now()
// (Resolve's own purity requirement, this field's own doc comment) -- and an empty reportID (a
// caller with no report context, e.g. a preview) must leave both empty, not read some other row's
// data by accident.
func TestLoadInputPopulatesReleaseIdentifierFromReportID(t *testing.T) {
	ctx := context.Background()
	st, db := newQueueTestStore(t)

	c, err := st.CreateClient(ctx, store.ClientInput{LegalName: "Acme S.A.", DisplayName: "Acme", IsActive: true})
	if err != nil {
		t.Fatalf("CreateClient: %v", err)
	}
	e, err := st.CreateEngagement(ctx, store.EngagementInput{ClientID: c.ID, Title: "Test engagement"})
	if err != nil {
		t.Fatalf("CreateEngagement: %v", err)
	}
	profileID := "profile-" + e.ID
	mustInsertReportProfile(t, db, profileID)

	r, err := st.CreateGeneratedReport(
		ctx, e.ID, nil, "x", domain.ReportFormatPDF, domain.ReportDocumentKindFull, "en", nil)
	if err != nil {
		t.Fatalf("CreateGeneratedReport: %v", err)
	}

	withReport, _, _, err := LoadInput(ctx, st, e.ID, profileID, r.ID, t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatalf("LoadInput (with reportID): %v", err)
	}
	if withReport.ReportID != r.ID {
		t.Errorf("ReportID = %q, want %q", withReport.ReportID, r.ID)
	}
	if withReport.ReportGeneratedAt != r.GeneratedAt {
		t.Errorf("ReportGeneratedAt = %q, want %q (the row's own generated_at, not time.Now())",
			withReport.ReportGeneratedAt, r.GeneratedAt)
	}

	withoutReport, _, _, err := LoadInput(ctx, st, e.ID, profileID, "", t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatalf("LoadInput (without reportID): %v", err)
	}
	if withoutReport.ReportID != "" || withoutReport.ReportGeneratedAt != "" {
		t.Errorf("ReportID/ReportGeneratedAt = %q/%q, want both empty for an empty reportID",
			withoutReport.ReportID, withoutReport.ReportGeneratedAt)
	}
}

// TestLoadInputResolvesCoverAndHeaderImages is Part C3's own required proof for loadCoverAndHeaderImages:
// neither configured resolves to nothing; the installation's own default applies when the engagement
// has no override of its own; an engagement override takes precedence over that default,
// independently for the cover and the header image; and header position follows the same
// engagement-then-installation-then-"left" precedence, independently of whether a header image is
// actually configured.
func TestLoadInputResolvesCoverAndHeaderImages(t *testing.T) {
	ctx := context.Background()
	st, db := newQueueTestStore(t)

	c, err := st.CreateClient(ctx, store.ClientInput{LegalName: "Acme S.A.", DisplayName: "Acme", IsActive: true})
	if err != nil {
		t.Fatalf("CreateClient: %v", err)
	}
	e, err := st.CreateEngagement(ctx, store.EngagementInput{ClientID: c.ID, Title: "Test engagement"})
	if err != nil {
		t.Fatalf("CreateEngagement: %v", err)
	}
	profileID := "profile-" + e.ID
	mustInsertReportProfile(t, db, profileID)
	installationRoot := t.TempDir()

	// Neither installation nor engagement has anything: both empty, position defaults to "left".
	in, _, _, err := LoadInput(ctx, st, e.ID, profileID, "", t.TempDir(), installationRoot)
	if err != nil {
		t.Fatalf("LoadInput (neither): %v", err)
	}
	if in.CoverImageID != "" || in.HeaderImageID != "" {
		t.Errorf("CoverImageID/HeaderImageID = %q/%q, want both empty", in.CoverImageID, in.HeaderImageID)
	}
	if in.HeaderImagePosition != "left" {
		t.Errorf("HeaderImagePosition = %q, want left (the migration's own default)", in.HeaderImagePosition)
	}

	// Installation has both images and a "right" position; the engagement still has no override.
	installationCover := mustIngestPNGResult(t, 8, 6)
	installationHeader := mustIngestPNGResult(t, 7, 5)
	if _, err := st.SetCoverImage(ctx, installationCover, installationRoot); err != nil {
		t.Fatalf("SetCoverImage: %v", err)
	}
	if _, err := st.SetHeaderImage(ctx, installationHeader, installationRoot); err != nil {
		t.Fatalf("SetHeaderImage: %v", err)
	}
	if _, err := st.SetHeaderImagePosition(ctx, "right"); err != nil {
		t.Fatalf("SetHeaderImagePosition: %v", err)
	}

	in, assets, _, err := LoadInput(ctx, st, e.ID, profileID, "", t.TempDir(), installationRoot)
	if err != nil {
		t.Fatalf("LoadInput (installation default): %v", err)
	}
	if in.CoverImageID != coverImageAssetID || in.HeaderImageID != headerImageAssetID {
		t.Errorf("CoverImageID/HeaderImageID = %q/%q, want the installation's own default to apply", in.CoverImageID, in.HeaderImageID)
	}
	if in.HeaderImagePosition != "right" {
		t.Errorf("HeaderImagePosition = %q, want right (the installation's own default)", in.HeaderImagePosition)
	}
	if !assetDataEquals(assets, coverImageAssetID, installationCover.Data) {
		t.Error("staged cover asset does not carry the installation's own bytes")
	}
	if !assetDataEquals(assets, headerImageAssetID, installationHeader.Data) {
		t.Error("staged header asset does not carry the installation's own bytes")
	}

	// The engagement now overrides the cover image and the position, but not the header image:
	// each resolves independently, and the STAGED BYTES prove which source actually won, not just
	// which fixed sentinel id was used (both sources always resolve to the same id).
	engagementCover := mustIngestPNGResult(t, 4, 4)
	e, err = st.SetEngagementCoverImage(ctx, e.ID, engagementCover, installationRoot)
	if err != nil {
		t.Fatalf("SetEngagementCoverImage: %v", err)
	}
	left := "left"
	if _, err := st.SetEngagementHeaderImagePosition(ctx, e.ID, &left); err != nil {
		t.Fatalf("SetEngagementHeaderImagePosition: %v", err)
	}

	in, assets, _, err = LoadInput(ctx, st, e.ID, profileID, "", t.TempDir(), installationRoot)
	if err != nil {
		t.Fatalf("LoadInput (engagement override): %v", err)
	}
	if in.CoverImageID != coverImageAssetID {
		t.Errorf("CoverImageID = %q, want the (still fixed) sentinel id even for the engagement's own override", in.CoverImageID)
	}
	if in.HeaderImageID != headerImageAssetID {
		t.Errorf("HeaderImageID = %q, want the installation's own default to still apply (engagement never overrode it)", in.HeaderImageID)
	}
	if in.HeaderImagePosition != "left" {
		t.Errorf("HeaderImagePosition = %q, want left (the engagement's own override)", in.HeaderImagePosition)
	}
	if !assetDataEquals(assets, coverImageAssetID, engagementCover.Data) {
		t.Error("staged cover asset does not carry the engagement's own override bytes")
	}
	if !assetDataEquals(assets, headerImageAssetID, installationHeader.Data) {
		t.Error("staged header asset does not still carry the installation's own bytes")
	}
}

func assetDataEquals(assets []Asset, id string, want []byte) bool {
	for _, a := range assets {
		if a.ID == id {
			return bytes.Equal(a.Data, want)
		}
	}
	return false
}

// findMethodologyTechnique returns the first step and technique in m whose technique carries
// externalID, so a test can reach a specific bundled technique (and the CWEs its own catalogue entry
// names) without hardcoding a store-generated ULID.
func findMethodologyTechnique(m store.MethodologyDetail, externalID string) (stepID, techniqueID string, ok bool) {
	for _, step := range m.Steps {
		for _, link := range step.Techniques {
			if link.ExternalID == externalID {
				return step.ID, link.TechniqueID, true
			}
		}
	}
	return "", "", false
}

// nistControlsOf returns f's own NIST-800-53 block controls, the one entry
// LoadInput's own per-framework loop (task SELECTION-2) always populates for every real engagement
// today (GetEnabledComplianceFrameworks always includes NIST first) -- nil if somehow absent.
func nistControlsOf(f ResolvedFinding) []compliance.ComposedControl {
	for _, block := range f.ComplianceBlocks {
		if block.Framework == compliance.FrameworkNIST80053 {
			return block.Controls
		}
	}
	return nil
}

// TestLoadInputDerivesLiveNISTControlsFromLinkedTechniques is task COMPLIANCE-NIST-SLICE's own
// required end-to-end proof: a finding linked to real, bundled techniques inherits their own CWEs
// (catalogs/techniques), which internal/compliance's crosswalk turns into NIST 800-53 controls.
// TECH-CONF-001 carries CWE-319 and CWE-614, which the crosswalk both map to SC-8 (proving the union
// dedups rather than doubling a control two different CWEs both reach) plus CWE-1004 and CWE-693,
// both deliberately blank (proving they contribute nothing); TECH-CONF-002 carries CWE-346, which
// the crosswalk maps to SI-10(5), and CWE-942, also deliberately blank. Linking a finding to both
// techniques must derive exactly {SC-8, SI-10(5)} -- the union across two techniques' worth of CWEs,
// task COMPLIANCE-NIST-SLICE section 2's own "um achado com duas técnicas une as duas."
//
// Nothing here is computed by internal/compliance's own tests, which build a small crosswalk by
// hand: this is what proves the real, embedded crosswalk and the real, embedded technique catalogue
// actually agree once wired together through LoadInput, the same distinction
// TestNISTCrosswalkCoversEveryTechniqueCWE (internal/compliance) draws for the crosswalk's own
// coverage against every technique in the catalogue, applied here to one finding's own live read.
func TestLoadInputDerivesLiveNISTControlsFromLinkedTechniques(t *testing.T) {
	ctx := context.Background()
	st, db := newQueueTestStore(t)
	if _, err := store.ImportBundledTechniques(ctx, st); err != nil {
		t.Fatalf("ImportBundledTechniques: %v", err)
	}
	if _, err := store.ImportBundledMethodologies(ctx, st); err != nil {
		t.Fatalf("ImportBundledMethodologies: %v", err)
	}

	c, err := st.CreateClient(ctx, store.ClientInput{LegalName: "Acme S.A.", DisplayName: "Acme", IsActive: true})
	if err != nil {
		t.Fatalf("CreateClient: %v", err)
	}
	e, err := st.CreateEngagement(ctx, store.EngagementInput{ClientID: c.ID, Title: "Test engagement"})
	if err != nil {
		t.Fatalf("CreateEngagement: %v", err)
	}
	a, err := st.CreateAsset(ctx, e.ID, store.AssetInput{Name: "Website", Kind: domain.AssetKindWebApp})
	if err != nil {
		t.Fatalf("CreateAsset: %v", err)
	}

	m, err := st.GetMethodology(ctx, "peart-web-baseline")
	if err != nil {
		t.Fatalf("GetMethodology: %v", err)
	}
	step1, tech1, ok := findMethodologyTechnique(m, "TECH-CONF-001")
	if !ok {
		t.Fatal("TECH-CONF-001 not found in the bundled methodology")
	}
	step2, tech2, ok := findMethodologyTechnique(m, "TECH-CONF-002")
	if !ok {
		t.Fatal("TECH-CONF-002 not found in the bundled methodology")
	}

	f, err := st.CreateFinding(ctx, e.ID, store.FindingInput{
		AssetID: a.ID, Title: "Weak transport and origin controls", Severity: domain.SeverityMedium,
		ExecutiveSummary:     "Transport and origin controls are insufficiently enforced.",
		TechnicalDescription: "Cookies lack the Secure attribute and origin validation is missing.",
		Recommendation:       "Enforce Secure cookies and validate request origin.",
	}, nil)
	if err != nil {
		t.Fatalf("CreateFinding: %v", err)
	}
	if _, err := st.LinkTechnique(ctx, f.ID, tech1, step1); err != nil {
		t.Fatalf("LinkTechnique (TECH-CONF-001): %v", err)
	}
	if _, err := st.LinkTechnique(ctx, f.ID, tech2, step2); err != nil {
		t.Fatalf("LinkTechnique (TECH-CONF-002): %v", err)
	}
	if _, err := st.Publish(ctx, e.ID, f.ID, "", nil); err != nil {
		t.Fatalf("Publish: %v", err)
	}

	profileID := "profile-" + e.ID
	mustInsertReportProfile(t, db, profileID)

	in, _, _, err := LoadInput(ctx, st, e.ID, profileID, "", t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatalf("LoadInput: %v", err)
	}
	nist := in.ComplianceProvenance[compliance.FrameworkNIST80053]
	if nist.CrosswalkVersion == "" || nist.NISTRevision == "" || nist.CWEVersion == "" {
		t.Error("ComplianceProvenance[NIST-800-53] is empty, want the loaded crosswalk's own values")
	}
	if len(in.Findings) != 1 {
		t.Fatalf("Findings = %d, want 1", len(in.Findings))
	}

	got := make(map[string]bool)
	for _, c := range nistControlsOf(in.Findings[0]) {
		got[c.ControlID] = true
	}
	want := map[string]bool{"SC-8": true, "SI-10(5)": true}
	if len(got) != len(want) {
		t.Fatalf("NISTControls = %v, want exactly %v", got, want)
	}
	for id := range want {
		if !got[id] {
			t.Errorf("NISTControls missing %s, got %v", id, got)
		}
	}
}

// privacyBlockOf returns f's own compliance.FrameworkLGPD or FrameworkGDPR block, mirroring
// nistControlsOf's own lookup shape but returning the whole FindingComplianceBlock, since a privacy
// assertion typically needs both Controls and to confirm the block exists at all.
func privacyBlockOf(f ResolvedFinding, framework string) (FindingComplianceBlock, bool) {
	for _, block := range f.ComplianceBlocks {
		if block.Framework == framework {
			return block, true
		}
	}
	return FindingComplianceBlock{}, false
}

// TestLoadInputComposesLivePrivacyArticlesForEnabledFramework is task PRIVACY-CROSSWALK's own
// required live-path proof, one layer above TestComposedPrivacyArticlesDerivesFromLinkedTechniques
// (internal/store): an engagement with LGPD enabled (task SELECTION-1's own API), a finding linked to
// TECH-CONF-001, composes a real LGPD block through LoadInput's own per-enabled-framework loop
// (task SELECTION-2, unchanged by this task) -- the compositor case that loop always called but
// always got nil, nil back from before this task landed. GDPR stays absent: SetEngagementComplianceFrameworks
// was only ever asked to enable LGPD, and the live per-finding loop iterates enabledFrameworks alone,
// never every framework a compositor happens to exist for.
func TestLoadInputComposesLivePrivacyArticlesForEnabledFramework(t *testing.T) {
	ctx := context.Background()
	st, db := newQueueTestStore(t)
	if _, err := store.ImportBundledTechniques(ctx, st); err != nil {
		t.Fatalf("ImportBundledTechniques: %v", err)
	}
	if _, err := store.ImportBundledMethodologies(ctx, st); err != nil {
		t.Fatalf("ImportBundledMethodologies: %v", err)
	}

	c, err := st.CreateClient(ctx, store.ClientInput{LegalName: "Acme S.A.", DisplayName: "Acme", IsActive: true})
	if err != nil {
		t.Fatalf("CreateClient: %v", err)
	}
	e, err := st.CreateEngagement(ctx, store.EngagementInput{ClientID: c.ID, Title: "Test engagement"})
	if err != nil {
		t.Fatalf("CreateEngagement: %v", err)
	}
	a, err := st.CreateAsset(ctx, e.ID, store.AssetInput{Name: "Website", Kind: domain.AssetKindWebApp})
	if err != nil {
		t.Fatalf("CreateAsset: %v", err)
	}
	if err := st.SetEngagementComplianceFrameworks(ctx, e.ID, []string{compliance.FrameworkLGPD}); err != nil {
		t.Fatalf("SetEngagementComplianceFrameworks: %v", err)
	}

	m, err := st.GetMethodology(ctx, "peart-web-baseline")
	if err != nil {
		t.Fatalf("GetMethodology: %v", err)
	}
	step, tech, ok := findMethodologyTechnique(m, "TECH-CONF-001")
	if !ok {
		t.Fatal("TECH-CONF-001 not found in the bundled methodology")
	}
	f, err := st.CreateFinding(ctx, e.ID, store.FindingInput{
		AssetID: a.ID, Title: "Weak transport", Severity: domain.SeverityMedium,
		ExecutiveSummary: "x", TechnicalDescription: "x", Recommendation: "x",
	}, nil)
	if err != nil {
		t.Fatalf("CreateFinding: %v", err)
	}
	if _, err := st.LinkTechnique(ctx, f.ID, tech, step); err != nil {
		t.Fatalf("LinkTechnique: %v", err)
	}
	if _, err := st.Publish(ctx, e.ID, f.ID, "", nil); err != nil {
		t.Fatalf("Publish: %v", err)
	}

	profileID := "profile-" + e.ID
	mustInsertReportProfile(t, db, profileID)

	in, _, _, err := LoadInput(ctx, st, e.ID, profileID, "", t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatalf("LoadInput: %v", err)
	}
	if len(in.Findings) != 1 {
		t.Fatalf("Findings = %d, want 1", len(in.Findings))
	}
	lgpd, ok := privacyBlockOf(in.Findings[0], compliance.FrameworkLGPD)
	if !ok || len(lgpd.Controls) != 3 {
		t.Fatalf("LGPD block = %+v ok=%v, want 3 composed articles", lgpd, ok)
	}
	if _, ok := privacyBlockOf(in.Findings[0], compliance.FrameworkGDPR); ok {
		t.Error("a GDPR block is present, want none: GDPR was never enabled for this engagement")
	}
	lgpdProvenance := in.ComplianceProvenance[compliance.FrameworkLGPD]
	if lgpdProvenance.CrosswalkVersion == "" || lgpdProvenance.CWEVersion == "" {
		t.Errorf("ComplianceProvenance[LGPD] = %+v, want the live privacy crosswalk's own axes", lgpdProvenance)
	}

	doc := Resolve(in)
	if !doc.PrivacyNoticeActive {
		t.Fatal("PrivacyNoticeActive = false, want true: the LGPD block composed real articles")
	}
	html, err := GenerateHTML(doc, EvidencePaths{})
	if err != nil {
		t.Fatalf("GenerateHTML: %v", err)
	}
	if !strings.Contains(html, "Nexo potencial") && !strings.Contains(html, "Potential nexus") {
		t.Errorf("HTML does not mention the LGPD nexus wording:\n%s", html)
	}
	if got := strings.Count(html, compliance.PrivacyReadingCaveat); got != 1 {
		t.Errorf("PrivacyReadingCaveat appears %d times in HTML, want exactly once", got)
	}
	if got := strings.Count(html, compliance.PrivacyCrosswalkLimitations); got != 1 {
		t.Errorf("PrivacyCrosswalkLimitations appears %d times in HTML, want exactly once", got)
	}

	md, err := GenerateMarkdown(doc)
	if err != nil {
		t.Fatalf("GenerateMarkdown: %v", err)
	}
	if got := strings.Count(md, compliance.PrivacyReadingCaveat); got != 1 {
		t.Errorf("PrivacyReadingCaveat appears %d times in Markdown, want exactly once", got)
	}
	if got := strings.Count(md, compliance.PrivacyCrosswalkLimitations); got != 1 {
		t.Errorf("PrivacyCrosswalkLimitations appears %d times in Markdown, want exactly once", got)
	}
}

// TestLoadInputRendersFrozenPrivacyArticlesForReleasedReport is task PRIVACY-CROSSWALK's own
// required frozen-render proof, extending TestLoadInputRendersFrozenControlsForReleasedReport
// (task SELECTION-2-FREEZE) to a real second framework: a report released while LGPD is enabled
// freezes LGPD's own composed articles alongside NIST's; toggling LGPD back off afterward -- the
// ticket's own explicit "ligar/desligar framework pós-release não altera o liberado" requirement --
// must not remove the LGPD block from the already-released report's own re-render, since the
// released path reads frozenControlsByFinding, never enabledFrameworks.
func TestLoadInputRendersFrozenPrivacyArticlesForReleasedReport(t *testing.T) {
	ctx := context.Background()
	st, db := newQueueTestStore(t)
	if _, err := store.ImportBundledTechniques(ctx, st); err != nil {
		t.Fatalf("ImportBundledTechniques: %v", err)
	}
	if _, err := store.ImportBundledMethodologies(ctx, st); err != nil {
		t.Fatalf("ImportBundledMethodologies: %v", err)
	}

	c, err := st.CreateClient(ctx, store.ClientInput{LegalName: "Acme S.A.", DisplayName: "Acme", IsActive: true})
	if err != nil {
		t.Fatalf("CreateClient: %v", err)
	}
	e, err := st.CreateEngagement(ctx, store.EngagementInput{ClientID: c.ID, Title: "Test engagement"})
	if err != nil {
		t.Fatalf("CreateEngagement: %v", err)
	}
	a, err := st.CreateAsset(ctx, e.ID, store.AssetInput{Name: "Website", Kind: domain.AssetKindWebApp})
	if err != nil {
		t.Fatalf("CreateAsset: %v", err)
	}
	if err := st.SetEngagementComplianceFrameworks(ctx, e.ID, []string{compliance.FrameworkLGPD}); err != nil {
		t.Fatalf("SetEngagementComplianceFrameworks: %v", err)
	}

	m, err := st.GetMethodology(ctx, "peart-web-baseline")
	if err != nil {
		t.Fatalf("GetMethodology: %v", err)
	}
	step, tech, ok := findMethodologyTechnique(m, "TECH-CONF-001")
	if !ok {
		t.Fatal("TECH-CONF-001 not found in the bundled methodology")
	}
	f, err := st.CreateFinding(ctx, e.ID, store.FindingInput{
		AssetID: a.ID, Title: "Weak transport", Severity: domain.SeverityMedium,
		ExecutiveSummary: "x", TechnicalDescription: "x", Recommendation: "x",
	}, nil)
	if err != nil {
		t.Fatalf("CreateFinding: %v", err)
	}
	if _, err := st.LinkTechnique(ctx, f.ID, tech, step); err != nil {
		t.Fatalf("LinkTechnique: %v", err)
	}
	pub, err := st.Publish(ctx, e.ID, f.ID, "", nil)
	if err != nil {
		t.Fatalf("Publish: %v", err)
	}

	profileID := "profile-" + e.ID
	mustInsertReportProfile(t, db, profileID)
	renditionRoot, installationRoot := t.TempDir(), t.TempDir()

	r, err := st.CreateGeneratedReport(
		ctx, e.ID, nil, "x", domain.ReportFormatPDF, domain.ReportDocumentKindFull, "en", nil)
	if err != nil {
		t.Fatalf("CreateGeneratedReport: %v", err)
	}
	if _, err := st.FinalizeGeneratedReport(
		ctx, e.ID, r.ID, []byte("x"), []string{pub.Revision.ID}, t.TempDir(),
	); err != nil {
		t.Fatalf("FinalizeGeneratedReport: %v", err)
	}
	releaser := mustInsertRawReleaser(t, db)
	if _, err := st.ReleaseGeneratedReport(ctx, e.ID, r.ID, &releaser, ""); err != nil {
		t.Fatalf("ReleaseGeneratedReport: %v", err)
	}

	// Toggle LGPD back off after release -- the released report must be entirely unaffected.
	if err := st.SetEngagementComplianceFrameworks(ctx, e.ID, nil); err != nil {
		t.Fatalf("SetEngagementComplianceFrameworks (disable LGPD): %v", err)
	}

	released, _, _, err := LoadInput(ctx, st, e.ID, profileID, r.ID, renditionRoot, installationRoot)
	if err != nil {
		t.Fatalf("LoadInput (released report): %v", err)
	}
	lgpd, ok := privacyBlockOf(released.Findings[0], compliance.FrameworkLGPD)
	if !ok || len(lgpd.Controls) != 3 {
		t.Fatalf(
			"released report's own LGPD block = %+v ok=%v, want 3 frozen articles even after LGPD was disabled",
			lgpd, ok,
		)
	}

	doc := Resolve(released)
	if !doc.PrivacyNoticeActive {
		t.Error("PrivacyNoticeActive = false, want true: the released report still carries its own frozen LGPD block")
	}
}

// TestLoadInputComposesCuratedOverridesIntoNISTControls is task COMPLIANCE-OVERRIDE-CHECKPOINT's own
// end-to-end proof that a specialist's curation actually reaches the report, not just the database:
// starting from the exact same two-technique fixture
// TestLoadInputDerivesLiveNISTControlsFromLinkedTechniques derives {SC-8, SI-10(5)} from, removing
// SC-8 and adding IA-2(8) must produce a composed set of exactly {SI-10(5), IA-2(8)}, with IA-2(8)
// marked Curated and SI-10(5) not -- "um controle derivado que o especialista removeu permanece
// removido," and an override on a control the crosswalk did not derive still appears.
func TestLoadInputComposesCuratedOverridesIntoNISTControls(t *testing.T) {
	ctx := context.Background()
	st, db := newQueueTestStore(t)
	if _, err := store.ImportBundledTechniques(ctx, st); err != nil {
		t.Fatalf("ImportBundledTechniques: %v", err)
	}
	if _, err := store.ImportBundledMethodologies(ctx, st); err != nil {
		t.Fatalf("ImportBundledMethodologies: %v", err)
	}

	c, err := st.CreateClient(ctx, store.ClientInput{LegalName: "Acme S.A.", DisplayName: "Acme", IsActive: true})
	if err != nil {
		t.Fatalf("CreateClient: %v", err)
	}
	e, err := st.CreateEngagement(ctx, store.EngagementInput{ClientID: c.ID, Title: "Test engagement"})
	if err != nil {
		t.Fatalf("CreateEngagement: %v", err)
	}
	a, err := st.CreateAsset(ctx, e.ID, store.AssetInput{Name: "Website", Kind: domain.AssetKindWebApp})
	if err != nil {
		t.Fatalf("CreateAsset: %v", err)
	}

	m, err := st.GetMethodology(ctx, "peart-web-baseline")
	if err != nil {
		t.Fatalf("GetMethodology: %v", err)
	}
	step1, tech1, ok := findMethodologyTechnique(m, "TECH-CONF-001")
	if !ok {
		t.Fatal("TECH-CONF-001 not found in the bundled methodology")
	}
	step2, tech2, ok := findMethodologyTechnique(m, "TECH-CONF-002")
	if !ok {
		t.Fatal("TECH-CONF-002 not found in the bundled methodology")
	}

	f, err := st.CreateFinding(ctx, e.ID, store.FindingInput{
		AssetID: a.ID, Title: "Weak transport and origin controls", Severity: domain.SeverityMedium,
		ExecutiveSummary:     "Transport and origin controls are insufficiently enforced.",
		TechnicalDescription: "Cookies lack the Secure attribute and origin validation is missing.",
		Recommendation:       "Enforce Secure cookies and validate request origin.",
	}, nil)
	if err != nil {
		t.Fatalf("CreateFinding: %v", err)
	}
	if _, err := st.LinkTechnique(ctx, f.ID, tech1, step1); err != nil {
		t.Fatalf("LinkTechnique (TECH-CONF-001): %v", err)
	}
	if _, err := st.LinkTechnique(ctx, f.ID, tech2, step2); err != nil {
		t.Fatalf("LinkTechnique (TECH-CONF-002): %v", err)
	}

	if _, err := st.UpsertComplianceControlOverride(ctx, e.ID, f.ID, store.ComplianceControlOverrideInput{
		Framework: compliance.FrameworkNIST80053, Control: "SC-8", Op: compliance.OpRemove,
	}, nil); err != nil {
		t.Fatalf("UpsertComplianceControlOverride (remove SC-8): %v", err)
	}
	if _, err := st.UpsertComplianceControlOverride(ctx, e.ID, f.ID, store.ComplianceControlOverrideInput{
		Framework: compliance.FrameworkNIST80053, Control: "IA-2(8)", Op: compliance.OpAdd,
		Relation: "mitigates", Confidence: "high",
	}, nil); err != nil {
		t.Fatalf("UpsertComplianceControlOverride (add IA-2(8)): %v", err)
	}

	if _, err := st.Publish(ctx, e.ID, f.ID, "", nil); err != nil {
		t.Fatalf("Publish: %v", err)
	}

	profileID := "profile-" + e.ID
	mustInsertReportProfile(t, db, profileID)

	in, _, _, err := LoadInput(ctx, st, e.ID, profileID, "", t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatalf("LoadInput: %v", err)
	}
	if len(in.Findings) != 1 {
		t.Fatalf("Findings = %d, want 1", len(in.Findings))
	}

	byID := make(map[string]compliance.ComposedControl)
	for _, ctl := range nistControlsOf(in.Findings[0]) {
		byID[ctl.ControlID] = ctl
	}
	if _, ok := byID["SC-8"]; ok {
		t.Errorf("NISTControls still contains SC-8, want it removed by the curated override: %v", byID)
	}
	si10, ok := byID["SI-10(5)"]
	if !ok {
		t.Fatalf("NISTControls missing SI-10(5) (untouched derived control): %v", byID)
	}
	if si10.Curated {
		t.Error("SI-10(5) is marked Curated, want it uncurated -- it was never overridden")
	}
	ia2, ok := byID["IA-2(8)"]
	if !ok {
		t.Fatalf("NISTControls missing IA-2(8) (added by override, not derived): %v", byID)
	}
	if !ia2.Curated {
		t.Error("IA-2(8) is not marked Curated, want it curated -- it exists only because of the override")
	}
}

// TestLoadInputSkipsEnabledFrameworkWithNoCompositor is task SELECTION-2's own required proof that
// its per-framework loop is tolerant: an engagement with LGPD enabled (SetEngagementComplianceFrameworks,
// task SELECTION-1's own API, reachable today with no UI in front of it) has no privacy compositor
// yet (task PRIVACY-CROSSWALK, not landed) -- LoadInput must not error, and the resulting finding must
// carry an LGPD block with no controls, which model.go's own buildComplianceText renders as nothing,
// the same "nothing composed yet" store.ComposedControlsForFramework's own doc comment promises.
func TestLoadInputSkipsEnabledFrameworkWithNoCompositor(t *testing.T) {
	ctx := context.Background()
	st, db := newQueueTestStore(t)

	c, err := st.CreateClient(ctx, store.ClientInput{LegalName: "Acme S.A.", DisplayName: "Acme", IsActive: true})
	if err != nil {
		t.Fatalf("CreateClient: %v", err)
	}
	e, err := st.CreateEngagement(ctx, store.EngagementInput{ClientID: c.ID, Title: "Test engagement"})
	if err != nil {
		t.Fatalf("CreateEngagement: %v", err)
	}
	if err := st.SetEngagementComplianceFrameworks(ctx, e.ID, []string{compliance.FrameworkLGPD}); err != nil {
		t.Fatalf("SetEngagementComplianceFrameworks: %v", err)
	}
	a, err := st.CreateAsset(ctx, e.ID, store.AssetInput{Name: "Website", Kind: domain.AssetKindWebApp})
	if err != nil {
		t.Fatalf("CreateAsset: %v", err)
	}
	f, err := st.CreateFinding(ctx, e.ID, store.FindingInput{
		AssetID: a.ID, Title: "SQL injection in login", Severity: domain.SeverityCritical,
		ExecutiveSummary:     "The login endpoint is vulnerable to SQL injection.",
		TechnicalDescription: "The password parameter is concatenated directly into the query.",
		Recommendation:       "Use parameterized queries throughout.",
	}, nil)
	if err != nil {
		t.Fatalf("CreateFinding: %v", err)
	}
	if _, err := st.Publish(ctx, e.ID, f.ID, "", nil); err != nil {
		t.Fatalf("Publish: %v", err)
	}

	profileID := "profile-" + e.ID
	mustInsertReportProfile(t, db, profileID)

	in, _, _, err := LoadInput(ctx, st, e.ID, profileID, "", t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatalf("LoadInput: %v", err)
	}
	if len(in.Findings) != 1 {
		t.Fatalf("Findings = %d, want 1", len(in.Findings))
	}

	blocksByFramework := make(map[string][]compliance.ComposedControl)
	for _, block := range in.Findings[0].ComplianceBlocks {
		blocksByFramework[block.Framework] = block.Controls
	}
	if _, ok := blocksByFramework[compliance.FrameworkNIST80053]; !ok {
		t.Errorf("ComplianceBlocks = %+v, want a NIST-800-53 entry (always enabled)", blocksByFramework)
	}
	lgpdControls, ok := blocksByFramework[compliance.FrameworkLGPD]
	if !ok {
		t.Fatalf("ComplianceBlocks = %+v, want an LGPD entry (enabled via SetEngagementComplianceFrameworks)",
			blocksByFramework)
	}
	if len(lgpdControls) != 0 {
		t.Errorf("LGPD controls = %+v, want empty: no compositor exists for it yet", lgpdControls)
	}

	doc := Resolve(in)
	d := doc.AssetGroups[0].Details[0]
	for _, block := range d.ComplianceBlocks {
		if block.Framework == compliance.FrameworkLGPD {
			t.Errorf("rendered an LGPD compliance block %+v, want it skipped: no compositor exists for it yet", block)
		}
	}
}
