package store

import (
	"context"
	"errors"
	"fmt"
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
			recommendation, defense_note, exploitation_steps, version, created_at, updated_at
		) VALUES (?, 'Reflected XSS', 'vulnerability', 'high', 'summary v1', 'technical v1',
			'recommend v1', 'defense v1', 'exploit v1', 1, ?, ?)`,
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

	list, err := s.ListFindings(ctx, e.ID)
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

	// Edit the library item after the copy: title, technical description and version all change.
	if _, err := s.db.ExecContext(ctx, `
		UPDATE library_item SET title = 'Stored XSS', technical_description = 'technical v2', version = 2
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

	list, err := s.ListFindings(ctx, e.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != n {
		t.Fatalf("ListFindings = %d, want %d", len(list), n)
	}
}
