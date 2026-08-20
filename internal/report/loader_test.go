package report

import (
	"context"
	"database/sql"
	"testing"
	"time"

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

	in, _, _, err := LoadInput(ctx, st, e.ID, profileID, renditionRoot)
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

	beforeRelease, _, _, err := LoadInput(ctx, st, e.ID, profileID, renditionRoot)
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
	r, err := st.CreateGeneratedReport(ctx, e.ID, nil, "x", domain.ReportFormatPDF, "en", nil)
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

	afterRelease, _, _, err := LoadInput(ctx, st, e.ID, profileID, renditionRoot)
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

	before, _, _, err := LoadInput(ctx, st, e.ID, profileID, t.TempDir())
	if err != nil {
		t.Fatalf("LoadInput (before release): %v", err)
	}
	if len(before.ReleasedVersions) != 0 {
		t.Fatalf("ReleasedVersions before any release = %d, want 0", len(before.ReleasedVersions))
	}
	if got := Resolve(before).VersionHistory; got != nil {
		t.Fatalf("Resolve(...).VersionHistory before any release = %+v, want nil", got)
	}

	r, err := st.CreateGeneratedReport(ctx, e.ID, nil, "x", domain.ReportFormatPDF, "en", nil)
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

	after, _, _, err := LoadInput(ctx, st, e.ID, profileID, t.TempDir())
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
