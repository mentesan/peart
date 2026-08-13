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
	if _, err := st.ReleaseGeneratedReport(ctx, e.ID, r.ID, &releaser); err != nil {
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
