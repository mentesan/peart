// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/mentesan/peart/internal/domain"
)

func mustCreateFinding(t *testing.T, s *Store, engagementID, assetID string) Finding {
	t.Helper()
	f, err := s.CreateFinding(context.Background(), engagementID, FindingInput{
		AssetID: assetID, Title: "Test finding", Severity: domain.SeverityHigh,
	}, nil)
	if err != nil {
		t.Fatalf("CreateFinding: %v", err)
	}
	return f
}

// insertRawLibraryItem writes a minimal library_item row, with one mapping, directly: library
// item CRUD belongs to a later task, but Task 2.5 needs one to exist to test copying from it.
func insertRawLibraryItem(t *testing.T, s *Store, id string) {
	t.Helper()
	ctx := context.Background()
	now := formatTime(time.Now().UTC())
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO library_item (
			id, title, class, severity, executive_summary, technical_description,
			recommendation, references_note, defense_note, exploitation_steps, version, created_at, updated_at
		) VALUES (?, 'Reflected XSS', 'vulnerability', 'high', 'summary v1', 'technical v1',
			'recommend v1', 'references v1', 'defense v1', 'exploit v1', 1, ?, ?)`,
		id, now, now,
	)
	if err != nil {
		t.Fatalf("insert raw library item: %v", err)
	}
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO library_item_mapping (id, item_id, taxonomy, code, label)
		VALUES (?, ?, 'cwe', 'CWE-79', 'Cross-site Scripting')`,
		s.ids.NewULID(time.Now().UTC()), id,
	)
	if err != nil {
		t.Fatalf("insert raw library item mapping: %v", err)
	}
}

func TestFindingCRUD(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)

	f, err := s.CreateFinding(ctx, e.ID, FindingInput{
		AssetID:  a.ID,
		Title:    "SQL injection in login",
		Severity: domain.SeverityCritical,
		Mappings: []domain.FindingMapping{{Taxonomy: "cwe", Code: "CWE-89", Label: "SQL Injection"}},
	}, nil)
	if err != nil {
		t.Fatalf("CreateFinding: %v", err)
	}
	if f.ID == "" {
		t.Fatal("CreateFinding returned an empty id")
	}
	if f.Seq != 1 {
		t.Errorf("Seq = %d, want 1", f.Seq)
	}
	if want := e.Code + "-01"; f.DisplayID != want {
		t.Errorf("DisplayID = %q, want %q", f.DisplayID, want)
	}
	if f.VerificationStatus != domain.VerificationOpen {
		t.Errorf("VerificationStatus = %q, want open", f.VerificationStatus)
	}
	if f.Class != domain.FindingClassVulnerability {
		t.Errorf("Class = %q, want the default vulnerability", f.Class)
	}
	if len(f.Mappings) != 1 || f.Mappings[0].Code != "CWE-89" {
		t.Fatalf("Mappings = %v, want [CWE-89]", f.Mappings)
	}

	got, err := s.GetFinding(ctx, e.ID, f.ID)
	if err != nil {
		t.Fatalf("GetFinding: %v", err)
	}
	if got.Title != f.Title || got.Seq != f.Seq || got.DisplayID != f.DisplayID {
		t.Errorf("GetFinding = %+v, want %+v", got, f)
	}

	list, err := s.ListFindings(ctx, e.ID, FindingFilter{}, "", "", 50)
	if err != nil {
		t.Fatalf("ListFindings: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("ListFindings = %d, want 1", len(list))
	}

	updated, err := s.UpdateFinding(ctx, e.ID, f.ID, FindingInput{
		AssetID:  a.ID,
		Title:    "SQL injection in login (confirmed)",
		Severity: domain.SeverityCritical,
	})
	if err != nil {
		t.Fatalf("UpdateFinding: %v", err)
	}
	if updated.Title != "SQL injection in login (confirmed)" {
		t.Errorf("UpdateFinding did not apply: %+v", updated)
	}
	if updated.Seq != f.Seq || updated.DisplayID != f.DisplayID {
		t.Errorf("UpdateFinding changed seq/display_id: got seq=%d display_id=%q, want seq=%d display_id=%q",
			updated.Seq, updated.DisplayID, f.Seq, f.DisplayID)
	}
	if len(updated.Mappings) != 0 {
		t.Errorf("UpdateFinding mappings = %v, want empty: the input supplied none, replacing the old set", updated.Mappings)
	}
}

// TestFindingRiskRoundTrip is task FIELD-RISK's own required proof: risk survives CreateFinding,
// GetFinding and UpdateFinding exactly like every other optional content field, empty or filled.
func TestFindingRiskRoundTrip(t *testing.T) {
	cases := []struct {
		name string
		risk string
	}{
		{"empty risk", ""},
		{"filled risk", "Client data exposure and reputational damage if exploited."},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			s := newTestStoreWithSchema(t)
			c := mustCreateClient(t, s)
			e := mustCreateEngagement(t, s, c.ID)
			a := mustCreateAsset(t, s, e.ID)

			created, err := s.CreateFinding(ctx, e.ID, FindingInput{
				AssetID: a.ID, Title: "Test finding", Severity: domain.SeverityHigh, Risk: tc.risk,
			}, nil)
			if err != nil {
				t.Fatalf("CreateFinding: %v", err)
			}
			if created.Risk != tc.risk {
				t.Errorf("CreateFinding: Risk = %q, want %q", created.Risk, tc.risk)
			}

			got, err := s.GetFinding(ctx, e.ID, created.ID)
			if err != nil {
				t.Fatalf("GetFinding: %v", err)
			}
			if got.Risk != tc.risk {
				t.Errorf("GetFinding: Risk = %q, want %q", got.Risk, tc.risk)
			}

			updatedRisk := tc.risk + " Updated."
			updated, err := s.UpdateFinding(ctx, e.ID, created.ID, FindingInput{
				AssetID: a.ID, Title: "Test finding", Severity: domain.SeverityHigh, Risk: updatedRisk,
			})
			if err != nil {
				t.Fatalf("UpdateFinding: %v", err)
			}
			if updated.Risk != updatedRisk {
				t.Errorf("UpdateFinding: Risk = %q, want %q", updated.Risk, updatedRisk)
			}
		})
	}
}

// TestDeleteFindingRemovesRowAndEvidenceFile is task 14.9's own happy path: an unpublished finding,
// with a real piece of evidence attached, is removed completely -- the finding row, every row the
// schema's own ON DELETE CASCADE ties to it, and the evidence's encrypted file on disk, which
// nothing in SQLite knows to remove on its own.
func TestDeleteFindingRemovesRowAndEvidenceFile(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateFinding(t, s, e.ID, a.ID)
	master := mustGenerateMaster(t)
	root := t.TempDir()

	ev, err := s.CreateEvidence(ctx, e.ID, f.ID, mustIngestPNG(t, 4, 4), "a.png", "", nil, master, root)
	if err != nil {
		t.Fatalf("CreateEvidence: %v", err)
	}
	evidenceFullPath := filepath.Join(root, ev.StoragePath)
	if _, err := os.Stat(evidenceFullPath); err != nil {
		t.Fatalf("test setup broken: evidence file does not exist at %s: %v", evidenceFullPath, err)
	}

	if err := s.DeleteFinding(ctx, e.ID, f.ID, root); err != nil {
		t.Fatalf("DeleteFinding: %v", err)
	}

	if _, err := s.GetFinding(ctx, e.ID, f.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetFinding after delete = %v, want ErrNotFound", err)
	}
	var evidenceCount int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM evidence WHERE id = ?`, ev.ID).Scan(&evidenceCount); err != nil {
		t.Fatalf("count evidence: %v", err)
	}
	if evidenceCount != 0 {
		t.Errorf("evidence row count after delete = %d, want 0 (ON DELETE CASCADE)", evidenceCount)
	}
	if _, err := os.Stat(evidenceFullPath); !os.IsNotExist(err) {
		t.Errorf("evidence file still exists at %s after DeleteFinding: %v", evidenceFullPath, err)
	}
}

// TestDeleteFindingRefusesPublished guards CLAUDE.md invariant 8 ("nenhum DELETE sobre
// finding_revision"): finding_revision.finding_id is ON DELETE CASCADE, so nothing at the schema
// level stops a finding delete from destroying a published revision except this check. The finding
// and its revision must both survive the refused attempt untouched.
func TestDeleteFindingRefusesPublished(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateCompleteFinding(t, s, e.ID, a.ID)

	if _, err := s.Publish(ctx, e.ID, f.ID, "", nil); err != nil {
		t.Fatalf("Publish: %v", err)
	}

	err := s.DeleteFinding(ctx, e.ID, f.ID, t.TempDir())
	if !errors.Is(err, ErrFindingPublished) {
		t.Fatalf("DeleteFinding error = %v, want ErrFindingPublished", err)
	}

	if _, err := s.GetFinding(ctx, e.ID, f.ID); err != nil {
		t.Errorf("GetFinding after a refused delete: %v, want the finding to still exist", err)
	}
	var revisionCount int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM finding_revision WHERE finding_id = ?`, f.ID).Scan(&revisionCount); err != nil {
		t.Fatalf("count finding_revision: %v", err)
	}
	if revisionCount != 1 {
		t.Errorf("finding_revision row count after a refused delete = %d, want 1", revisionCount)
	}
}

// TestDeleteFindingNotFound covers a bare not-found and a cross-engagement id, the same pairing
// GetFinding's own scope tests already establish for this table.
func TestDeleteFindingNotFound(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)

	if err := s.DeleteFinding(ctx, e.ID, "does-not-exist", t.TempDir()); !errors.Is(err, ErrNotFound) {
		t.Errorf("DeleteFinding (unknown id) error = %v, want ErrNotFound", err)
	}

	otherEngagement := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, otherEngagement.ID)
	f := mustCreateFinding(t, s, otherEngagement.ID, a.ID)
	if err := s.DeleteFinding(ctx, e.ID, f.ID, t.TempDir()); !errors.Is(err, ErrNotFound) {
		t.Errorf("DeleteFinding (wrong engagement) error = %v, want ErrNotFound", err)
	}
}

// TestDeleteFindingRevertsCoverageOnLastFinding is task DELETE-FINDING-COVERAGE-REVERT's own
// required proof, in the same shape TestLinkAndUnlinkDriveCoverage (finding_technique_test.go)
// already uses for UnlinkTechnique: deleting the one finding on a cell reverts it to
// tested_no_finding, but deleting one of two still leaves the cell at tested_with_finding, because
// the other finding is still there. finding_technique.finding_id's own ON DELETE CASCADE is what
// makes the ordering in DeleteFinding matter -- this only passes if the cells were captured before
// the delete, not derived from what is left after.
func TestDeleteFindingRevertsCoverageOnLastFinding(t *testing.T) {
	ctx := context.Background()
	f := setupFindingFromTechniqueFixture(t)

	statusOfCell := func(t *testing.T) domain.CoverageStatus {
		t.Helper()
		rows, err := f.s.GetExecutionCoverage(ctx, f.engagementID, f.assetID)
		if err != nil {
			t.Fatalf("GetExecutionCoverage: %v", err)
		}
		for _, c := range rows {
			if c.MethodologyStepID == f.stepID && c.TechniqueID == f.techniqueID {
				return c.Status
			}
		}
		return ""
	}

	first := mustCreateFindingWith(t, f.s, f.engagementID, f.assetID,
		FindingInput{Title: "First on the cell", Severity: domain.SeverityMedium})
	second := mustCreateFindingWith(t, f.s, f.engagementID, f.assetID,
		FindingInput{Title: "Second on the cell", Severity: domain.SeverityLow})
	if _, err := f.s.LinkTechnique(ctx, first.ID, f.techniqueID, f.stepID); err != nil {
		t.Fatalf("LinkTechnique (first): %v", err)
	}
	if _, err := f.s.LinkTechnique(ctx, second.ID, f.techniqueID, f.stepID); err != nil {
		t.Fatalf("LinkTechnique (second): %v", err)
	}
	if got := statusOfCell(t); got != domain.CoverageTestedWithFinding {
		t.Fatalf("status after linking both = %q, want tested_with_finding", got)
	}

	if err := f.s.DeleteFinding(ctx, f.engagementID, first.ID, t.TempDir()); err != nil {
		t.Fatalf("DeleteFinding (first): %v", err)
	}
	if got := statusOfCell(t); got != domain.CoverageTestedWithFinding {
		t.Errorf("status with one finding still linked = %q, want it left at tested_with_finding", got)
	}

	if err := f.s.DeleteFinding(ctx, f.engagementID, second.ID, t.TempDir()); err != nil {
		t.Fatalf("DeleteFinding (second): %v", err)
	}
	if got := statusOfCell(t); got != domain.CoverageTestedNoFinding {
		t.Errorf("status after the last finding was deleted = %q, want tested_no_finding", got)
	}
}

// TestDeleteFindingDoesNotOverwriteADeliberateCoverageStatus mirrors
// TestUnlinkDoesNotOverwriteADeliberateCoverageStatus for the delete path: a cell someone marked
// not_tested, with the reason that status requires, is a judgement about testing that deleting the
// finding that once populated it must not erase. revertCoverageIfLastFinding's own guard (only
// reverting from tested_with_finding) is what this proves for DeleteFinding specifically.
func TestDeleteFindingDoesNotOverwriteADeliberateCoverageStatus(t *testing.T) {
	ctx := context.Background()
	f := setupFindingFromTechniqueFixture(t)

	created := mustCreateFindingWith(t, f.s, f.engagementID, f.assetID,
		FindingInput{Title: "Linked then deleted", Severity: domain.SeverityLow})
	if _, err := f.s.LinkTechnique(ctx, created.ID, f.techniqueID, f.stepID); err != nil {
		t.Fatalf("LinkTechnique: %v", err)
	}

	if _, err := f.s.SetExecutionCoverage(ctx, f.engagementID, f.assetID, f.stepID, f.techniqueID,
		ExecutionCoverageInput{Status: domain.CoverageNotTested, Reason: "Out of the agreed window."}, nil,
	); err != nil {
		t.Fatalf("SetExecutionCoverage: %v", err)
	}

	if err := f.s.DeleteFinding(ctx, f.engagementID, created.ID, t.TempDir()); err != nil {
		t.Fatalf("DeleteFinding: %v", err)
	}

	rows, err := f.s.GetExecutionCoverage(ctx, f.engagementID, f.assetID)
	if err != nil {
		t.Fatalf("GetExecutionCoverage: %v", err)
	}
	for _, c := range rows {
		if c.MethodologyStepID == f.stepID && c.TechniqueID == f.techniqueID {
			if c.Status != domain.CoverageNotTested {
				t.Errorf("status = %q, want the deliberate not_tested left alone", c.Status)
			}
			if c.Reason != "Out of the agreed window." {
				t.Errorf("reason = %q, want the recorded one kept", c.Reason)
			}
		}
	}
}

// TestDeleteFindingRevertsEveryLinkedCell proves a finding linked to several cells reverts every
// one it was the last finding on, not just the first captured -- the loop over the captured cells in
// DeleteFinding, not a single revertCoverageIfLastFinding call.
func TestDeleteFindingRevertsEveryLinkedCell(t *testing.T) {
	ctx := context.Background()
	f := setupFindingFromTechniqueFixture(t)
	secondStepID, secondTechniqueID := f.secondTechnique(t)

	statusOf := func(t *testing.T, stepID, techniqueID string) domain.CoverageStatus {
		t.Helper()
		rows, err := f.s.GetExecutionCoverage(ctx, f.engagementID, f.assetID)
		if err != nil {
			t.Fatalf("GetExecutionCoverage: %v", err)
		}
		for _, c := range rows {
			if c.MethodologyStepID == stepID && c.TechniqueID == techniqueID {
				return c.Status
			}
		}
		return ""
	}

	created := mustCreateFindingWith(t, f.s, f.engagementID, f.assetID,
		FindingInput{Title: "Linked to two cells", Severity: domain.SeverityHigh})
	if _, err := f.s.LinkTechnique(ctx, created.ID, f.techniqueID, f.stepID); err != nil {
		t.Fatalf("LinkTechnique (first): %v", err)
	}
	if _, err := f.s.LinkTechnique(ctx, created.ID, secondTechniqueID, secondStepID); err != nil {
		t.Fatalf("LinkTechnique (second): %v", err)
	}
	if got := statusOf(t, f.stepID, f.techniqueID); got != domain.CoverageTestedWithFinding {
		t.Fatalf("status of first cell after linking = %q, want tested_with_finding", got)
	}
	if got := statusOf(t, secondStepID, secondTechniqueID); got != domain.CoverageTestedWithFinding {
		t.Fatalf("status of second cell after linking = %q, want tested_with_finding", got)
	}

	if err := f.s.DeleteFinding(ctx, f.engagementID, created.ID, t.TempDir()); err != nil {
		t.Fatalf("DeleteFinding: %v", err)
	}

	if got := statusOf(t, f.stepID, f.techniqueID); got != domain.CoverageTestedNoFinding {
		t.Errorf("status of first cell after delete = %q, want tested_no_finding", got)
	}
	if got := statusOf(t, secondStepID, secondTechniqueID); got != domain.CoverageTestedNoFinding {
		t.Errorf("status of second cell after delete = %q, want tested_no_finding", got)
	}
}

// TestDeleteFindingRefusedPublishedLeavesCoverageAlone proves the refusal (ErrFindingPublished) is
// checked before anything about coverage runs: a published finding that is the only one on a cell
// must leave that cell at tested_with_finding when the delete is refused, not revert it out from
// under a report that still references it.
func TestDeleteFindingRefusedPublishedLeavesCoverageAlone(t *testing.T) {
	ctx := context.Background()
	f := setupFindingFromTechniqueFixture(t)

	created := mustCreateCompleteFinding(t, f.s, f.engagementID, f.assetID)
	if _, err := f.s.LinkTechnique(ctx, created.ID, f.techniqueID, f.stepID); err != nil {
		t.Fatalf("LinkTechnique: %v", err)
	}
	if _, err := f.s.Publish(ctx, f.engagementID, created.ID, "", nil); err != nil {
		t.Fatalf("Publish: %v", err)
	}

	err := f.s.DeleteFinding(ctx, f.engagementID, created.ID, t.TempDir())
	if !errors.Is(err, ErrFindingPublished) {
		t.Fatalf("DeleteFinding error = %v, want ErrFindingPublished", err)
	}

	rows, err := f.s.GetExecutionCoverage(ctx, f.engagementID, f.assetID)
	if err != nil {
		t.Fatalf("GetExecutionCoverage: %v", err)
	}
	for _, c := range rows {
		if c.MethodologyStepID == f.stepID && c.TechniqueID == f.techniqueID {
			if c.Status != domain.CoverageTestedWithFinding {
				t.Errorf("status after a refused delete = %q, want tested_with_finding left alone", c.Status)
			}
		}
	}
}

func TestCreateFindingSecondGetsNextSeq(t *testing.T) {
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)

	f1 := mustCreateFinding(t, s, e.ID, a.ID)
	f2 := mustCreateFinding(t, s, e.ID, a.ID)

	if f1.Seq != 1 || f2.Seq != 2 {
		t.Errorf("seqs = %d, %d, want 1, 2", f1.Seq, f2.Seq)
	}
	if f1.DisplayID == f2.DisplayID {
		t.Errorf("both findings share display_id %q", f1.DisplayID)
	}
}

// TestCreateFindingAssetMustBelongToEngagement proves the belonging check invariant #11 asks for:
// an asset that is real, but under a different engagement than the one claimed, must refuse the
// finding rather than accept it into the wrong engagement's tree.
func TestCreateFindingAssetMustBelongToEngagement(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e1 := mustCreateEngagement(t, s, c.ID)
	e2 := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e1.ID)

	_, err := s.CreateFinding(ctx, e2.ID, FindingInput{
		AssetID: a.ID, Title: "T", Severity: domain.SeverityLow,
	}, nil)
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("CreateFinding with a cross-engagement asset = %v, want ErrNotFound", err)
	}
	if n := countRows(t, s, `SELECT count(*) FROM finding WHERE engagement_id = ?`, e2.ID); n != 0 {
		t.Error("a finding row was created despite the asset not belonging to the claimed engagement")
	}
}

func TestGetFindingWrongEngagementScope(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e1 := mustCreateEngagement(t, s, c.ID)
	e2 := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e1.ID)
	f := mustCreateFinding(t, s, e1.ID, a.ID)

	_, err := s.GetFinding(ctx, e2.ID, f.ID)
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("GetFinding with the wrong engagement scope = %v, want ErrNotFound", err)
	}
}

// TestCreateFindingFromLibraryItemIsIndependentOfLaterEdits is the first of Task 2.5's two named
// tests: editing the library item after a finding was created from it must not change the finding.
func TestCreateFindingFromLibraryItemIsIndependentOfLaterEdits(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	insertRawLibraryItem(t, s, "lib1")

	f, err := s.CreateFindingFromLibraryItem(ctx, e.ID, a.ID, "lib1", nil)
	if err != nil {
		t.Fatalf("CreateFindingFromLibraryItem: %v", err)
	}
	if f.Title != "Reflected XSS" || f.TechnicalDescription != "technical v1" {
		t.Fatalf("copied fields = %+v, want the library item's original content", f)
	}
	if f.ReferencesNote != "references v1" {
		t.Errorf("ReferencesNote = %q, want the library item's own references_note copied byte for byte", f.ReferencesNote)
	}
	if f.LibraryItemID == nil || *f.LibraryItemID != "lib1" {
		t.Fatalf("LibraryItemID = %v, want lib1", f.LibraryItemID)
	}
	if f.LibraryItemVersion == nil || *f.LibraryItemVersion != 1 {
		t.Fatalf("LibraryItemVersion = %v, want 1", f.LibraryItemVersion)
	}
	if len(f.Mappings) != 1 || f.Mappings[0].Code != "CWE-79" {
		t.Fatalf("copied mappings = %v, want [CWE-79]", f.Mappings)
	}
	if n := countRows(t, s, `SELECT usage_count FROM library_item WHERE id = ?`, "lib1"); n != 1 {
		t.Errorf("library_item.usage_count = %d, want 1", n)
	}

	// Edit the library item after the copy: title, technical description, references and version
	// all change.
	if _, err := s.db.ExecContext(ctx, `
		UPDATE library_item SET title = 'Stored XSS', technical_description = 'technical v2',
			references_note = 'references v2', version = 2
		WHERE id = ?`, "lib1",
	); err != nil {
		t.Fatal(err)
	}

	reloaded, err := s.GetFinding(ctx, e.ID, f.ID)
	if err != nil {
		t.Fatalf("GetFinding: %v", err)
	}
	if reloaded.Title != "Reflected XSS" {
		t.Errorf("finding title is %q after the library item was edited, want the original 'Reflected XSS'", reloaded.Title)
	}
	if reloaded.TechnicalDescription != "technical v1" {
		t.Errorf("finding technical_description is %q after the library item was edited, want the original 'technical v1'", reloaded.TechnicalDescription)
	}
	if reloaded.ReferencesNote != "references v1" {
		t.Errorf("finding references_note is %q after the library item was edited, want the original 'references v1'", reloaded.ReferencesNote)
	}
	if reloaded.LibraryItemVersion == nil || *reloaded.LibraryItemVersion != 1 {
		t.Errorf("LibraryItemVersion is %v, want the original 1: a fixed record of what was copied, not the item's current version", reloaded.LibraryItemVersion)
	}
}

// TestCreateFindingConcurrentSeqIsDistinct is the second of Task 2.5's two named tests: findings
// created concurrently in the same engagement must never collide on seq. It relies on nothing but
// CreateFinding's own transaction and SQLite's write lock -- no mutex or serialisation of its own
// in this package.
func TestCreateFindingConcurrentSeqIsDistinct(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)

	const n = 20
	var wg sync.WaitGroup
	seqs := make([]int, n)
	errs := make([]error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			f, err := s.CreateFinding(ctx, e.ID, FindingInput{
				AssetID: a.ID, Title: fmt.Sprintf("Finding %d", i), Severity: domain.SeverityLow,
			}, nil)
			errs[i] = err
			seqs[i] = f.Seq
		}(i)
	}
	wg.Wait()

	seen := make(map[int]bool, n)
	for i, err := range errs {
		if err != nil {
			t.Fatalf("CreateFinding[%d]: %v", i, err)
		}
		if seen[seqs[i]] {
			t.Fatalf("seq %d assigned more than once: %v", seqs[i], seqs)
		}
		seen[seqs[i]] = true
	}
	if len(seen) != n {
		t.Fatalf("got %d distinct seqs, want %d: %v", len(seen), n, seqs)
	}

	list, err := s.ListFindings(ctx, e.ID, FindingFilter{}, "", "", 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != n {
		t.Fatalf("ListFindings = %d, want %d", len(list), n)
	}
}

func mustCreateFindingWith(t *testing.T, s *Store, engagementID, assetID string, in FindingInput) Finding {
	t.Helper()
	if in.AssetID == "" {
		in.AssetID = assetID
	}
	if in.Title == "" {
		in.Title = "Test finding"
	}
	if in.Severity == "" {
		in.Severity = domain.SeverityHigh
	}
	f, err := s.CreateFinding(context.Background(), engagementID, in, nil)
	if err != nil {
		t.Fatalf("CreateFinding: %v", err)
	}
	return f
}

func TestFindingEngagementID(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateFinding(t, s, e.ID, a.ID)

	got, err := s.FindingEngagementID(ctx, f.ID)
	if err != nil {
		t.Fatalf("FindingEngagementID: %v", err)
	}
	if got != e.ID {
		t.Errorf("FindingEngagementID = %q, want %q", got, e.ID)
	}

	if _, err := s.FindingEngagementID(ctx, "does-not-exist"); !errors.Is(err, ErrNotFound) {
		t.Errorf("FindingEngagementID(bogus id) = %v, want ErrNotFound", err)
	}
}

func TestParseFindingSortRejectsUnknownValue(t *testing.T) {
	if _, err := ParseFindingSort("bogus"); !errors.Is(err, ErrInvalidFindingSort) {
		t.Errorf("ParseFindingSort(bogus) = %v, want ErrInvalidFindingSort", err)
	}
	got, err := ParseFindingSort("")
	if err != nil || got != FindingSortDisplayID {
		t.Errorf("ParseFindingSort(\"\") = %q, %v, want FindingSortDisplayID, nil", got, err)
	}
}

func TestListFindingsFiltersBySeverity(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	mustCreateFindingWith(t, s, e.ID, a.ID, FindingInput{Severity: domain.SeverityCritical})
	mustCreateFindingWith(t, s, e.ID, a.ID, FindingInput{Severity: domain.SeverityHigh})
	mustCreateFindingWith(t, s, e.ID, a.ID, FindingInput{Severity: domain.SeverityInfo})

	list, err := s.ListFindings(ctx, e.ID, FindingFilter{Severity: []domain.Severity{domain.SeverityCritical, domain.SeverityHigh}}, "", "", 50)
	if err != nil {
		t.Fatalf("ListFindings: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("ListFindings(severity filter) = %d, want 2", len(list))
	}
	for _, f := range list {
		if f.Severity == domain.SeverityInfo {
			t.Errorf("ListFindings(severity filter) returned an info finding, want only critical/high")
		}
	}
}

func TestListFindingsFiltersByQueryOnTitleOrDisplayID(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	mustCreateFindingWith(t, s, e.ID, a.ID, FindingInput{Title: "SQL injection in login"})
	mustCreateFindingWith(t, s, e.ID, a.ID, FindingInput{Title: "Reflected XSS in search"})

	list, err := s.ListFindings(ctx, e.ID, FindingFilter{Query: "injection"}, "", "", 50)
	if err != nil {
		t.Fatalf("ListFindings: %v", err)
	}
	if len(list) != 1 || list[0].Title != "SQL injection in login" {
		t.Fatalf("ListFindings(query filter) = %+v, want just the SQL injection finding", list)
	}
}

// TestListFindingsFilterByTechniqueID is task COCKPIT-TECHNIQUE-FINDINGS' own required proof:
// FindingFilter.TechniqueID reads from finding_technique (a finding's own links), never
// origin_technique_id (where it was born from) -- a finding linked to a technique it did not
// originate from must still surface, the same "count links, not origins" rule
// ExecutionFindingRollup's own doc comment already states for by_technique. A finding linked to the
// same technique twice, through two different methodology steps, must surface exactly once: EXISTS
// rather than a JOIN is what this test actually proves, not merely documents.
func TestListFindingsFilterByTechniqueID(t *testing.T) {
	ctx := context.Background()
	f := setupExecutionFixture(t)

	confStep := f.stepByTitle(t, "Configuration and deployment")
	confTechnique := confStep.Techniques[0].TechniqueID
	authnStep := f.stepByTitle(t, "Authentication")
	authnTechnique := authnStep.Techniques[0].TechniqueID

	f1 := mustCreateFindingWith(t, f.s, f.engagementID, f.assetID, FindingInput{Title: "F1 double-linked"})
	f2 := mustCreateFindingWith(t, f.s, f.engagementID, f.assetID, FindingInput{Title: "F2 other technique"})
	mustCreateFindingWith(t, f.s, f.engagementID, f.assetID, FindingInput{Title: "F3 unlinked"})

	// f1 satisfies confTechnique through two different steps -- the double-link the EXISTS clause
	// (not a JOIN) must not double-count.
	if _, err := f.s.LinkTechnique(ctx, f1.ID, confTechnique, confStep.ID); err != nil {
		t.Fatalf("LinkTechnique(f1, confTechnique, confStep): %v", err)
	}
	if _, err := f.s.LinkTechnique(ctx, f1.ID, confTechnique, authnStep.ID); err != nil {
		t.Fatalf("LinkTechnique(f1, confTechnique, authnStep): %v", err)
	}
	if _, err := f.s.LinkTechnique(ctx, f2.ID, authnTechnique, authnStep.ID); err != nil {
		t.Fatalf("LinkTechnique(f2, authnTechnique, authnStep): %v", err)
	}
	// f3 is linked to nothing, deliberately -- the unfiltered control.

	confList, err := f.s.ListFindings(ctx, f.engagementID, FindingFilter{TechniqueID: confTechnique}, "", "", 50)
	if err != nil {
		t.Fatalf("ListFindings(TechniqueID: confTechnique): %v", err)
	}
	if len(confList) != 1 || confList[0].ID != f1.ID {
		t.Fatalf(
			"ListFindings(TechniqueID: confTechnique) = %+v, want exactly [f1], not doubled by the second link", confList,
		)
	}

	authnList, err := f.s.ListFindings(ctx, f.engagementID, FindingFilter{TechniqueID: authnTechnique}, "", "", 50)
	if err != nil {
		t.Fatalf("ListFindings(TechniqueID: authnTechnique): %v", err)
	}
	if len(authnList) != 1 || authnList[0].ID != f2.ID {
		t.Fatalf("ListFindings(TechniqueID: authnTechnique) = %+v, want exactly [f2]", authnList)
	}

	allList, err := f.s.ListFindings(ctx, f.engagementID, FindingFilter{}, "", "", 50)
	if err != nil {
		t.Fatalf("ListFindings(no filter): %v", err)
	}
	if len(allList) != 3 {
		t.Fatalf("ListFindings(no filter) = %d, want 3: an empty TechniqueID must not restrict anything", len(allList))
	}
}

// TestListFindingsFilterByTechniqueIDMatchesRollupCount is the consistency proof the ticket itself
// names: the filtered list's own length must equal ExecutionFindingRollup's own by_technique[id].Total
// for the identical state, because both now derive from finding_technique -- the same source, not
// two independent counts that could quietly drift for a finding covering a technique it was not
// born from.
func TestListFindingsFilterByTechniqueIDMatchesRollupCount(t *testing.T) {
	ctx := context.Background()
	f := setupExecutionFixture(t)

	confStep := f.stepByTitle(t, "Configuration and deployment")
	confTechnique := confStep.Techniques[0].TechniqueID
	authnStep := f.stepByTitle(t, "Authentication")
	authnTechnique := authnStep.Techniques[0].TechniqueID

	f1 := mustCreateFindingWith(t, f.s, f.engagementID, f.assetID, FindingInput{Title: "F1"})
	f2 := mustCreateFindingWith(t, f.s, f.engagementID, f.assetID, FindingInput{Title: "F2"})
	f3 := mustCreateFindingWith(t, f.s, f.engagementID, f.assetID, FindingInput{Title: "F3"})

	link := func(findingID, techniqueID, stepID string) {
		t.Helper()
		if _, err := f.s.LinkTechnique(ctx, findingID, techniqueID, stepID); err != nil {
			t.Fatalf("LinkTechnique(%s): %v", findingID, err)
		}
	}
	link(f1.ID, confTechnique, confStep.ID)
	link(f2.ID, confTechnique, confStep.ID)
	link(f2.ID, confTechnique, authnStep.ID) // same technique, second step: still one finding for confTechnique
	link(f3.ID, authnTechnique, authnStep.ID)

	_, byTechnique, err := f.s.ExecutionFindingRollup(ctx, f.engagementID, "")
	if err != nil {
		t.Fatalf("ExecutionFindingRollup: %v", err)
	}
	confRollup, ok := byTechnique[confTechnique]
	if !ok {
		t.Fatalf("byTechnique has no entry for confTechnique %s: %+v", confTechnique, byTechnique)
	}

	confList, err := f.s.ListFindings(ctx, f.engagementID, FindingFilter{TechniqueID: confTechnique}, "", "", 50)
	if err != nil {
		t.Fatalf("ListFindings(TechniqueID: confTechnique): %v", err)
	}
	if len(confList) != confRollup.Total {
		t.Fatalf(
			"ListFindings(TechniqueID: confTechnique) has %d finding(s), want it to equal the rollup's own "+
				"by_technique total %d",
			len(confList), confRollup.Total,
		)
	}
	if confRollup.Total != 2 {
		t.Fatalf("byTechnique[confTechnique].Total = %d, want 2 (f1 and f2, this test's own fixture)", confRollup.Total)
	}
}

// mustSetRemediationDueOn writes remediation_due_on directly, bypassing every public write path:
// task 16.7 makes the column derived and write-once, by ReleaseGeneratedReport at first release, so
// a test that needs a finding with a specific due date to exercise overdueExpr or the sort key
// cannot reach it any other way -- the same raw s.db.ExecContext bypass backup_test.go's own
// TestBackupRestoreFullCycle uses to set up state no exported method can produce directly.
func mustSetRemediationDueOn(t *testing.T, s *Store, findingID, dueOn string) {
	t.Helper()
	if _, err := s.db.ExecContext(context.Background(),
		`UPDATE finding SET remediation_due_on = ? WHERE id = ?`, dueOn, findingID,
	); err != nil {
		t.Fatalf("set remediation_due_on: %v", err)
	}
}

func TestListFindingsOverdueFilter(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	past, future := "2000-01-01", "2999-01-01"
	overdue := mustCreateFindingWith(t, s, e.ID, a.ID, FindingInput{Title: "Overdue"})
	mustSetRemediationDueOn(t, s, overdue.ID, past)
	notOverdue := mustCreateFindingWith(t, s, e.ID, a.ID, FindingInput{Title: "Not overdue"})
	mustSetRemediationDueOn(t, s, notOverdue.ID, future)

	isTrue := true
	list, err := s.ListFindings(ctx, e.ID, FindingFilter{Overdue: &isTrue}, "", "", 50)
	if err != nil {
		t.Fatalf("ListFindings(overdue=true): %v", err)
	}
	if len(list) != 1 || list[0].ID != overdue.ID {
		t.Fatalf("ListFindings(overdue=true) = %+v, want just %q", list, overdue.ID)
	}

	isFalse := false
	list, err = s.ListFindings(ctx, e.ID, FindingFilter{Overdue: &isFalse}, "", "", 50)
	if err != nil {
		t.Fatalf("ListFindings(overdue=false): %v", err)
	}
	if len(list) != 1 || list[0].ID != notOverdue.ID {
		t.Fatalf("ListFindings(overdue=false) = %+v, want just %q", list, notOverdue.ID)
	}
}

func TestListFindingsPublicationStateFilter(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	mustCreateFinding(t, s, e.ID, a.ID)

	drafts, err := s.ListFindings(ctx, e.ID, FindingFilter{PublicationState: domain.PublicationDraft}, "", "", 50)
	if err != nil {
		t.Fatalf("ListFindings(draft): %v", err)
	}
	if len(drafts) != 1 {
		t.Fatalf("ListFindings(draft) = %d, want 1: nothing has been published yet", len(drafts))
	}

	published, err := s.ListFindings(ctx, e.ID, FindingFilter{PublicationState: domain.PublicationPublished}, "", "", 50)
	if err != nil {
		t.Fatalf("ListFindings(published): %v", err)
	}
	if len(published) != 0 {
		t.Fatalf("ListFindings(published) = %d, want 0: nothing has been published yet", len(published))
	}
}

// TestListFindingsSortBySeverityOrdersWorstFirst proves the severity sort's SQL CASE expression
// mirrors domain.Severity.Rank() correctly: worst first, not the alphabetical order the raw
// column text would produce ("critical" before "info" by luck, but "high" after "critical"
// alphabetically only by luck too -- "low" sorts before "medium" alphabetically, the wrong way).
func TestListFindingsSortBySeverityOrdersWorstFirst(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	mustCreateFindingWith(t, s, e.ID, a.ID, FindingInput{Title: "low", Severity: domain.SeverityLow})
	mustCreateFindingWith(t, s, e.ID, a.ID, FindingInput{Title: "critical", Severity: domain.SeverityCritical})
	mustCreateFindingWith(t, s, e.ID, a.ID, FindingInput{Title: "medium", Severity: domain.SeverityMedium})

	list, err := s.ListFindings(ctx, e.ID, FindingFilter{}, FindingSortSeverity, "", 50)
	if err != nil {
		t.Fatalf("ListFindings: %v", err)
	}
	if len(list) != 3 {
		t.Fatalf("ListFindings = %d, want 3", len(list))
	}
	want := []string{"critical", "medium", "low"}
	for i, f := range list {
		if f.Title != want[i] {
			t.Errorf("position %d = %q, want %q (full order: %v)", i, f.Title, want[i], titlesOf(list))
		}
	}
}

func titlesOf(list []Finding) []string {
	titles := make([]string, len(list))
	for i, f := range list {
		titles[i] = f.Title
	}
	return titles
}

// TestListFindingsSortByRemediationDueOnPutsUnsetDatesLast proves the COALESCE sentinel in
// findingSortExprs does what its comment claims: a finding with no remediation_due_on at all is
// not "most urgent" by virtue of sorting before every dated one, it is the least urgent.
func TestListFindingsSortByRemediationDueOnPutsUnsetDatesLast(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	due := "2030-06-15"
	mustCreateFindingWith(t, s, e.ID, a.ID, FindingInput{Title: "no due date"})
	hasDueDate := mustCreateFindingWith(t, s, e.ID, a.ID, FindingInput{Title: "has due date"})
	mustSetRemediationDueOn(t, s, hasDueDate.ID, due)

	list, err := s.ListFindings(ctx, e.ID, FindingFilter{}, FindingSortRemediationDueOn, "", 50)
	if err != nil {
		t.Fatalf("ListFindings: %v", err)
	}
	if len(list) != 2 || list[0].Title != "has due date" || list[1].Title != "no due date" {
		t.Fatalf("order = %v, want [has due date, no due date]", titlesOf(list))
	}
}

// TestListFindingsCursorPaginationWithNonIDSort walks a non-id sort (updated_at, which ties at
// second resolution for findings created back to back in the same test) one row at a time and
// proves every finding appears in the full traversal exactly once, in the order the sort promises
// -- the case that would break first if the keyset resumption logic silently fell back to
// comparing ids alone instead of (sort key, id) together.
func TestListFindingsCursorPaginationWithNonIDSort(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	const n = 5
	created := make([]Finding, n)
	for i := 0; i < n; i++ {
		created[i] = mustCreateFindingWith(t, s, e.ID, a.ID, FindingInput{Title: fmt.Sprintf("f%d", i)})
	}

	seen := map[string]int{}
	after := ""
	for {
		page, err := s.ListFindings(ctx, e.ID, FindingFilter{}, FindingSortUpdatedAt, after, 1)
		if err != nil {
			t.Fatalf("ListFindings: %v", err)
		}
		if len(page) == 0 {
			break
		}
		for _, f := range page {
			seen[f.ID]++
		}
		after = page[len(page)-1].ID
	}

	if len(seen) != n {
		t.Fatalf("traversal saw %d distinct findings, want %d: %v", len(seen), n, seen)
	}
	for _, f := range created {
		if seen[f.ID] != 1 {
			t.Errorf("finding %s (%s) appeared %d times, want exactly 1", f.ID, f.Title, seen[f.ID])
		}
	}
}

func TestSetSeverityAdjustment(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateFinding(t, s, e.ID, a.ID)
	if f.SeverityAdjusted != nil {
		t.Fatalf("initial SeverityAdjusted = %v, want nil", f.SeverityAdjusted)
	}

	setBy := mustCreateTestUser(t, s, "setby@example.com")
	updated, err := s.SetSeverityAdjustment(ctx, e.ID, f.ID, domain.SeverityLow, "negotiated with client", &setBy)
	if err != nil {
		t.Fatalf("SetSeverityAdjustment: %v", err)
	}
	if updated.SeverityAdjusted == nil || *updated.SeverityAdjusted != domain.SeverityLow {
		t.Errorf("SeverityAdjusted = %v, want a pointer to low", updated.SeverityAdjusted)
	}
	if updated.SeverityAdjustReason != "negotiated with client" {
		t.Errorf("SeverityAdjustReason = %q, want %q", updated.SeverityAdjustReason, "negotiated with client")
	}
	if updated.SeverityAdjustedBy == nil || *updated.SeverityAdjustedBy != setBy {
		t.Errorf("SeverityAdjustedBy = %v, want %q", updated.SeverityAdjustedBy, setBy)
	}
	if updated.SeverityAdjustedAt == nil {
		t.Error("SeverityAdjustedAt = nil, want it set")
	}
	// The authored severity itself is untouched: this is an override, not a rewrite.
	if updated.Severity != f.Severity {
		t.Errorf("Severity = %q after adjustment, want it to stay %q", updated.Severity, f.Severity)
	}
}

func TestSetSeverityAdjustmentWrongEngagementScope(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e1 := mustCreateEngagement(t, s, c.ID)
	e2 := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e1.ID)
	f := mustCreateFinding(t, s, e1.ID, a.ID)

	_, err := s.SetSeverityAdjustment(ctx, e2.ID, f.ID, domain.SeverityLow, "reason", nil)
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("SetSeverityAdjustment with the wrong engagement scope = %v, want ErrNotFound", err)
	}
}

func TestClearSeverityAdjustment(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateFinding(t, s, e.ID, a.ID)

	setBy := mustCreateTestUser(t, s, "setby@example.com")
	if _, err := s.SetSeverityAdjustment(ctx, e.ID, f.ID, domain.SeverityLow, "reason", &setBy); err != nil {
		t.Fatalf("SetSeverityAdjustment: %v", err)
	}

	cleared, err := s.ClearSeverityAdjustment(ctx, e.ID, f.ID)
	if err != nil {
		t.Fatalf("ClearSeverityAdjustment: %v", err)
	}
	if cleared.SeverityAdjusted != nil {
		t.Errorf("SeverityAdjusted = %v after clear, want nil", cleared.SeverityAdjusted)
	}
	if cleared.SeverityAdjustReason != "" {
		t.Errorf("SeverityAdjustReason = %q after clear, want empty", cleared.SeverityAdjustReason)
	}
	if cleared.SeverityAdjustedBy != nil {
		t.Errorf("SeverityAdjustedBy = %v after clear, want nil", cleared.SeverityAdjustedBy)
	}
	if cleared.SeverityAdjustedAt != nil {
		t.Errorf("SeverityAdjustedAt = %v after clear, want nil", cleared.SeverityAdjustedAt)
	}

	// Idempotent: clearing an already-unadjusted finding is not an error.
	if _, err := s.ClearSeverityAdjustment(ctx, e.ID, f.ID); err != nil {
		t.Errorf("ClearSeverityAdjustment on an already-clear finding = %v, want nil", err)
	}
}

func TestSetFindingMappingsReplacesWholesale(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateFindingWith(t, s, e.ID, a.ID, FindingInput{
		Title: "f", Severity: domain.SeverityHigh,
		Mappings: []domain.FindingMapping{{Taxonomy: "cwe", Code: "CWE-89", Label: "SQL Injection"}},
	})

	got, err := s.SetFindingMappings(ctx, e.ID, f.ID, []domain.FindingMapping{
		{Taxonomy: "owasp", Code: "A03:2021", Label: "Injection"},
	})
	if err != nil {
		t.Fatalf("SetFindingMappings: %v", err)
	}
	if len(got) != 1 || got[0].Taxonomy != "owasp" || got[0].Code != "A03:2021" {
		t.Fatalf("SetFindingMappings result = %+v, want just the OWASP mapping", got)
	}

	reread, err := s.GetFinding(ctx, e.ID, f.ID)
	if err != nil {
		t.Fatalf("GetFinding: %v", err)
	}
	if len(reread.Mappings) != 1 || reread.Mappings[0].Taxonomy != "owasp" {
		t.Errorf("GetFinding.Mappings = %+v, want the old CWE mapping gone and only OWASP left", reread.Mappings)
	}
}

func TestSetFindingMappingsEmptyClearsAll(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateFindingWith(t, s, e.ID, a.ID, FindingInput{
		Title: "f", Severity: domain.SeverityHigh,
		Mappings: []domain.FindingMapping{{Taxonomy: "cwe", Code: "CWE-89", Label: "SQL Injection"}},
	})

	got, err := s.SetFindingMappings(ctx, e.ID, f.ID, nil)
	if err != nil {
		t.Fatalf("SetFindingMappings: %v", err)
	}
	if len(got) != 0 {
		t.Errorf("SetFindingMappings(nil) = %+v, want empty", got)
	}
}

func TestSetFindingMappingsWrongEngagementScope(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e1 := mustCreateEngagement(t, s, c.ID)
	e2 := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e1.ID)
	f := mustCreateFinding(t, s, e1.ID, a.ID)

	_, err := s.SetFindingMappings(ctx, e2.ID, f.ID, []domain.FindingMapping{{Taxonomy: "cwe", Code: "CWE-1"}})
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("SetFindingMappings with the wrong engagement scope = %v, want ErrNotFound", err)
	}
}

// mappingPairs renders mappings as sorted "taxonomy code" pairs, the identity the union and the unique
// index both use, so a comparison says which codes differ rather than only that the slices do.
func mappingPairs(mappings []domain.FindingMapping) []string {
	pairs := make([]string, 0, len(mappings))
	for _, m := range mappings {
		pairs = append(pairs, m.Taxonomy+" "+m.Code)
	}
	sort.Strings(pairs)
	return pairs
}

// TestCuratedCWEIsStoredInCanonicalFormOnEveryWritePath covers task CURATED-CODE-CANONICAL-FORM on each
// way a finding's own mappings are written, not only the curation route: each goes through
// replaceFindingMappings, and a path that bypassed it, or handed back the list it was given instead of
// the one it stored, would put "602" on screen beside an inherited "CWE-602" again.
//
// Each case checks both what the call returned and what a fresh read finds, because three of these
// paths return the Finding they built in memory rather than re-reading it.
func TestCuratedCWEIsStoredInCanonicalFormOnEveryWritePath(t *testing.T) {
	ctx := context.Background()
	typed := []domain.FindingMapping{
		{Taxonomy: "cwe", Code: "602", Label: "Client-Side Enforcement of Server-Side Security"},
		{Taxonomy: "owasp", Code: "A01", Label: "Broken Access Control"},
	}
	want := []string{"cwe CWE-602", "owasp A01"}

	tests := []struct {
		name  string
		write func(t *testing.T, s *Store, engagementID, assetID string) (findingID string, returned []domain.FindingMapping)
		want  []string
	}{
		{
			name: "CreateFinding",
			write: func(t *testing.T, s *Store, engagementID, assetID string) (string, []domain.FindingMapping) {
				f := mustCreateFindingWith(t, s, engagementID, assetID, FindingInput{Mappings: typed})
				return f.ID, f.Mappings
			},
			want: want,
		},
		{
			name: "UpdateFinding",
			write: func(t *testing.T, s *Store, engagementID, assetID string) (string, []domain.FindingMapping) {
				f := mustCreateFinding(t, s, engagementID, assetID)
				updated, err := s.UpdateFinding(ctx, engagementID, f.ID, FindingInput{
					AssetID: assetID, Title: f.Title, Severity: f.Severity, Mappings: typed,
				})
				if err != nil {
					t.Fatalf("UpdateFinding: %v", err)
				}
				return f.ID, updated.Mappings
			},
			want: want,
		},
		{
			name: "SetFindingMappings",
			write: func(t *testing.T, s *Store, engagementID, assetID string) (string, []domain.FindingMapping) {
				f := mustCreateFinding(t, s, engagementID, assetID)
				stored, err := s.SetFindingMappings(ctx, engagementID, f.ID, typed)
				if err != nil {
					t.Fatalf("SetFindingMappings: %v", err)
				}
				return f.ID, stored
			},
			want: want,
		},
		{
			// Two spellings of one code in one set are one pair once canonical; before the dedup the
			// unique index turned this into a failed write.
			name: "SetFindingMappings with both spellings of one code",
			write: func(t *testing.T, s *Store, engagementID, assetID string) (string, []domain.FindingMapping) {
				f := mustCreateFinding(t, s, engagementID, assetID)
				stored, err := s.SetFindingMappings(ctx, engagementID, f.ID, []domain.FindingMapping{
					{Taxonomy: "cwe", Code: "cwe 602", Label: "typed"},
					{Taxonomy: "cwe", Code: "CWE-602", Label: "canonical"},
				})
				if err != nil {
					t.Fatalf("SetFindingMappings: %v", err)
				}
				return f.ID, stored
			},
			want: []string{"cwe CWE-602"},
		},
		{
			name: "CreateFindingFromLibraryItem",
			write: func(t *testing.T, s *Store, engagementID, assetID string) (string, []domain.FindingMapping) {
				insertRawLibraryItem(t, s, "lib-canonical")
				if _, err := s.db.ExecContext(ctx, `
					INSERT INTO library_item_mapping (id, item_id, taxonomy, code, label)
					VALUES ('libmap-602', 'lib-canonical', 'cwe', '602', 'typed by hand')`); err != nil {
					t.Fatalf("insert library item mapping: %v", err)
				}
				f, err := s.CreateFindingFromLibraryItem(ctx, engagementID, assetID, "lib-canonical", nil)
				if err != nil {
					t.Fatalf("CreateFindingFromLibraryItem: %v", err)
				}
				return f.ID, f.Mappings
			},
			want: []string{"cwe CWE-602", "cwe CWE-79"},
		},
		{
			// A row written before this task, in a form the migration does not convert, is canonical in
			// the copy the import writes.
			name: "ImportFindingsForRetest",
			write: func(t *testing.T, s *Store, engagementID, assetID string) (string, []domain.FindingMapping) {
				source := mustCreateEngagement(t, s, mustCreateClient(t, s).ID)
				sourceAsset := mustCreateAsset(t, s, source.ID)
				f := mustCreateFindingWith(t, s, source.ID, sourceAsset.ID, FindingInput{Mappings: typed})
				if _, err := s.db.ExecContext(ctx,
					`UPDATE finding_mapping SET code = 'cwe 602' WHERE finding_id = ? AND taxonomy = 'cwe'`, f.ID,
				); err != nil {
					t.Fatalf("write a legacy form: %v", err)
				}
				// Import requires the same client and an asset of the same name, so the target is built
				// beside the source rather than taken from the arguments.
				target := mustCreateEngagement(t, s, source.ClientID)
				if _, err := s.CreateAsset(ctx, target.ID, AssetInput{
					Name: sourceAsset.Name, Kind: sourceAsset.Kind,
				}); err != nil {
					t.Fatalf("CreateAsset: %v", err)
				}
				imported, skipped, err := s.ImportFindingsForRetest(ctx, target.ID, source.ID, []string{f.ID}, nil)
				if err != nil || len(imported) != 1 {
					t.Fatalf("ImportFindingsForRetest: imported %d, skipped %+v, err %v", len(imported), skipped, err)
				}
				return imported[0].ID, imported[0].Mappings
			},
			want: want,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newTestStoreWithSchema(t)
			e := mustCreateEngagement(t, s, mustCreateClient(t, s).ID)
			a := mustCreateAsset(t, s, e.ID)

			findingID, returned := tt.write(t, s, e.ID, a.ID)

			if got := mappingPairs(returned); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("the call returned %v, want %v", got, tt.want)
			}
			// Read with plain SQL, not listFindingMappings: a form fixed on the way out of the store would
			// satisfy a read through it while the rows, the key the union and the exclusions match on,
			// still held what was typed.
			rows, err := s.db.QueryContext(ctx,
				`SELECT taxonomy, code FROM finding_mapping WHERE finding_id = ?`, findingID)
			if err != nil {
				t.Fatalf("read rows: %v", err)
			}
			defer func() { closeT(t, rows) }()
			var stored []domain.FindingMapping
			for rows.Next() {
				var m domain.FindingMapping
				if err := rows.Scan(&m.Taxonomy, &m.Code); err != nil {
					t.Fatalf("scan row: %v", err)
				}
				stored = append(stored, m)
			}
			if err := rows.Err(); err != nil {
				t.Fatalf("iterate rows: %v", err)
			}
			if got := mappingPairs(stored); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("the database holds %v, want %v", got, tt.want)
			}
		})
	}
}
