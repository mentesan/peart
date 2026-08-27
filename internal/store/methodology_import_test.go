package store

import (
	"context"
	"errors"
	"testing"

	"github.com/mentesan/peart/internal/methodologies"
)

// newMethodologyLibrary returns a Store already populated by ImportBundledTechniques and
// ImportBundledMethodologies, in that order -- the shared fixture every test below builds on.
func newMethodologyLibrary(t *testing.T) *Store {
	t.Helper()
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	if _, err := ImportBundledTechniques(ctx, s); err != nil {
		t.Fatalf("ImportBundledTechniques: %v", err)
	}
	if _, err := ImportBundledMethodologies(ctx, s); err != nil {
		t.Fatalf("ImportBundledMethodologies: %v", err)
	}
	return s
}

func TestImportBundledMethodologiesInitial(t *testing.T) {
	ctx := context.Background()
	s := newTechniqueLibrary(t) // techniques only, so the methodology import's own result is isolated

	result, err := ImportBundledMethodologies(ctx, s)
	if err != nil {
		t.Fatalf("ImportBundledMethodologies: %v", err)
	}
	if result.Created != 1 || result.Updated != 0 || result.Skipped != 0 {
		t.Errorf("result = %+v, want {Created:1 Updated:0 Skipped:0}", result)
	}

	got, err := s.GetMethodology(ctx, "peart-web-baseline")
	if err != nil {
		t.Fatalf("GetMethodology: %v", err)
	}
	if got.Slug != "peart-web-baseline" || got.Version != "1.0" || got.Origin != "system" || got.Edited {
		t.Errorf("header = %+v, want slug=peart-web-baseline version=1.0 origin=system edited=false", got.Methodology)
	}
	if len(got.Steps) != 11 {
		t.Fatalf("len(steps) = %d, want 11", len(got.Steps))
	}

	wantTitlesInOrder := []string{
		"Reconnaissance and mapping", "Configuration and deployment", "Identity management",
		"Authentication", "Authorization", "Session management", "Input handling",
		"Cryptography and data protection", "Business logic", "API specific", "Client side",
	}
	// The consolidated catalogue distributes all 99 techniques across the 11 steps; none is empty.
	wantEmpty := map[string]bool{}

	totalLinks := 0
	gotEmpty := map[string]bool{}
	for i, st := range got.Steps {
		if st.Title != wantTitlesInOrder[i] {
			t.Errorf("step %d title = %q, want %q", i, st.Title, wantTitlesInOrder[i])
		}
		if st.Position != i+1 {
			t.Errorf("step %d (%s) position = %d, want %d (seed file uses 1-based positions)", i, st.Title, st.Position, i+1)
		}
		if st.Origin != "system" || st.Edited {
			t.Errorf("step %q origin/edited = %s/%v, want system/false", st.Title, st.Origin, st.Edited)
		}
		if len(st.Techniques) == 0 {
			gotEmpty[st.Title] = true
		}
		totalLinks += len(st.Techniques)
		for _, link := range st.Techniques {
			if link.TechniqueID == "" || link.ExternalID == "" {
				t.Errorf("step %q has an unresolved link: %+v", st.Title, link)
			}
		}
	}
	if totalLinks != 99 {
		t.Errorf("total links = %d, want 99", totalLinks)
	}
	for title := range wantEmpty {
		if !gotEmpty[title] {
			t.Errorf("step %q expected to have no technique links, but it does", title)
		}
	}
	for title := range gotEmpty {
		if !wantEmpty[title] {
			t.Errorf("step %q unexpectedly has no technique links", title)
		}
	}
}

func TestImportBundledMethodologiesReimportIsIdempotent(t *testing.T) {
	ctx := context.Background()
	s := newMethodologyLibrary(t)

	before, err := s.GetMethodology(ctx, "peart-web-baseline")
	if err != nil {
		t.Fatalf("GetMethodology before reimport: %v", err)
	}
	beforeStepCount := countRows(t, s, `SELECT count(*) FROM methodology_step`)
	beforeLinkCount := countRows(t, s, `SELECT count(*) FROM methodology_step_technique`)

	result, err := ImportBundledMethodologies(ctx, s)
	if err != nil {
		t.Fatalf("reimport: %v", err)
	}
	if result.Created != 0 || result.Updated != 1 || result.Skipped != 0 {
		t.Errorf("result = %+v, want {Created:0 Updated:1 Skipped:0}", result)
	}

	if got := countRows(t, s, `SELECT count(*) FROM methodology`); got != 1 {
		t.Errorf("methodology count = %d, want 1", got)
	}
	if got := countRows(t, s, `SELECT count(*) FROM methodology_step`); got != beforeStepCount {
		t.Errorf("methodology_step count changed across reimport: %d -> %d", beforeStepCount, got)
	}
	if got := countRows(t, s, `SELECT count(*) FROM methodology_step_technique`); got != beforeLinkCount {
		t.Errorf("methodology_step_technique count changed across reimport: %d -> %d", beforeLinkCount, got)
	}

	after, err := s.GetMethodology(ctx, "peart-web-baseline")
	if err != nil {
		t.Fatalf("GetMethodology after reimport: %v", err)
	}
	if before.ID != after.ID {
		t.Errorf("methodology id changed across reimport: %s -> %s", before.ID, after.ID)
	}
	if len(after.Steps) != len(before.Steps) {
		t.Fatalf("step count changed across reimport: %d -> %d", len(before.Steps), len(after.Steps))
	}
	for i := range before.Steps {
		if before.Steps[i].Title != after.Steps[i].Title || len(before.Steps[i].Techniques) != len(after.Steps[i].Techniques) {
			t.Errorf("step %d changed across reimport: before=%+v after=%+v", i, before.Steps[i], after.Steps[i])
		}
	}
}

func TestImportBundledMethodologiesEditedIsPreserved(t *testing.T) {
	ctx := context.Background()
	s := newMethodologyLibrary(t)

	before, err := s.GetMethodology(ctx, "peart-web-baseline")
	if err != nil {
		t.Fatalf("GetMethodology: %v", err)
	}
	if _, err := s.db.ExecContext(ctx,
		`UPDATE methodology SET edited = 1, title = 'Minha metodologia customizada' WHERE id = ?`, before.ID,
	); err != nil {
		t.Fatalf("mark methodology edited: %v", err)
	}
	// Also customise a step, to prove the whole structure -- not just the header -- is left alone.
	if _, err := s.db.ExecContext(ctx,
		`UPDATE methodology_step SET title = 'Passo customizado' WHERE id = ?`, before.Steps[0].ID,
	); err != nil {
		t.Fatalf("customise step: %v", err)
	}

	beforeEdited, err := s.GetMethodology(ctx, "peart-web-baseline")
	if err != nil {
		t.Fatalf("GetMethodology after customisation: %v", err)
	}

	result, err := ImportBundledMethodologies(ctx, s)
	if err != nil {
		t.Fatalf("reimport: %v", err)
	}
	if result.Skipped != 1 || result.Created != 0 || result.Updated != 0 {
		t.Errorf("result = %+v, want {Created:0 Updated:0 Skipped:1}", result)
	}

	after, err := s.GetMethodology(ctx, "peart-web-baseline")
	if err != nil {
		t.Fatalf("GetMethodology after reimport: %v", err)
	}
	if after.Title != "Minha metodologia customizada" {
		t.Errorf("title = %q, want preserved customisation", after.Title)
	}
	if !after.Edited {
		t.Errorf("edited = false, want true (preserved)")
	}
	if after.Steps[0].Title != "Passo customizado" {
		t.Errorf("step 0 title = %q, want preserved customisation", after.Steps[0].Title)
	}
	if len(after.Steps) != len(beforeEdited.Steps) {
		t.Errorf("step count changed across a reimport that should have been skipped: %d -> %d", len(beforeEdited.Steps), len(after.Steps))
	}
	for i := range beforeEdited.Steps {
		if beforeEdited.Steps[i].ID != after.Steps[i].ID {
			t.Errorf("step %d id changed across a reimport that should have been skipped: %s -> %s", i, beforeEdited.Steps[i].ID, after.Steps[i].ID)
		}
	}
}

func TestImportBundledMethodologiesUserAuthoredIsUntouched(t *testing.T) {
	ctx := context.Background()
	s := newMethodologyLibrary(t)

	m, err := s.GetMethodology(ctx, "peart-web-baseline")
	if err != nil {
		t.Fatalf("GetMethodology: %v", err)
	}
	if _, err := s.db.ExecContext(ctx,
		`UPDATE methodology SET origin = 'user', title = 'Minha própria metodologia' WHERE id = ?`, m.ID,
	); err != nil {
		t.Fatalf("mark methodology user-authored: %v", err)
	}

	result, err := ImportBundledMethodologies(ctx, s)
	if err != nil {
		t.Fatalf("reimport: %v", err)
	}
	if result.Skipped != 1 {
		t.Errorf("result = %+v, want at least one skipped", result)
	}

	after, err := s.GetMethodology(ctx, "peart-web-baseline")
	if err != nil {
		t.Fatalf("GetMethodology after reimport: %v", err)
	}
	if after.Origin != "user" || after.Title != "Minha própria metodologia" {
		t.Errorf("origin/title = %s/%q, want user/preserved", after.Origin, after.Title)
	}
}

// TestImportBundledMethodologiesUnknownTechniqueRef proves a methodology file referencing a
// technique external_id this installation has no technique for fails with ErrUnknownTechniqueRef,
// naming the offending id. A real file cannot be used for this: catalogs.MethodologiesFS is fixed
// into the binary at compile time (an embed directive), so a file written to
// catalogs/methodologies/ during a test run is invisible to the already-compiled embed.FS within
// the same test binary. This instead constructs the same methodologies.File value Load would
// produce for such a file and feeds it to the same unexported per-file import path
// ImportBundledMethodologies itself calls, exercising the identical validation logic without a
// throwaway fixture file that this repository's build model has no way to observe anyway.
func TestImportBundledMethodologiesUnknownTechniqueRef(t *testing.T) {
	ctx := context.Background()
	s := newTechniqueLibrary(t)

	badFile := methodologies.File{
		Schema: methodologies.SupportedSchema, Family: "synthetic-bad-methodology", Version: "1.0", Locale: "en",
		Name: "Synthetic methodology with a broken reference",
		Methodology: methodologies.Methodology{
			Slug: "synthetic-bad", Title: "Synthetic Bad Methodology", Version: "1.0",
			Steps: []methodologies.Step{
				{Position: 1, Title: "Broken step", Objective: "x", Techniques: []string{"TECH-DOES-NOT-EXIST"}},
			},
		},
	}

	_, err := importMethodologyFile(ctx, s, badFile)
	if !errors.Is(err, ErrUnknownTechniqueRef) {
		t.Fatalf("err = %v, want ErrUnknownTechniqueRef", err)
	}

	// Nothing was written: the whole file's own write is one transaction, rolled back on failure.
	if got := countRows(t, s, `SELECT count(*) FROM methodology`); got != 0 {
		t.Errorf("methodology count = %d, want 0 after a failed import", got)
	}
}

func TestImportBundledExecutionPlane(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)

	techResult, methResult, err := ImportBundledExecutionPlane(ctx, s)
	if err != nil {
		t.Fatalf("ImportBundledExecutionPlane: %v", err)
	}
	if techResult.Inserted != 99 {
		t.Errorf("techResult = %+v, want 99 inserted", techResult)
	}
	if methResult.Created != 1 {
		t.Errorf("methResult = %+v, want 1 created", methResult)
	}

	if _, err := s.GetMethodology(ctx, "peart-web-baseline"); err != nil {
		t.Errorf("GetMethodology after ImportBundledExecutionPlane: %v", err)
	}
}

// TestImportBundledMethodologiesRequiresTechniquesFirst proves the ordering requirement Passo 5
// documents: importing methodologies before techniques exist fails with ErrUnknownTechniqueRef,
// rather than silently creating a methodology with dangling references.
func TestImportBundledMethodologiesRequiresTechniquesFirst(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t) // no ImportBundledTechniques

	if _, err := ImportBundledMethodologies(ctx, s); !errors.Is(err, ErrUnknownTechniqueRef) {
		t.Fatalf("err = %v, want ErrUnknownTechniqueRef", err)
	}
}
