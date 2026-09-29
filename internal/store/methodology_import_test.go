// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/mentesan/peart/internal/domain"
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
	// Three bundled methodology files as of task PEART-API-METHODOLOGY: peart-web-baseline,
	// owasp-wstg, and peart-api.
	if result.Created != 3 || result.Updated != 0 || result.Skipped != 0 {
		t.Errorf("result = %+v, want {Created:3 Updated:0 Skipped:0}", result)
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
	// The baseline methodology's 11 steps distribute the 99 techniques it references across the
	// catalogue; none is empty. The four newer techniques from task API-SECURITY-GAPS (TECH-API-004,
	// TECH-API-005, TECH-API-006, TECH-BUSL-007) are still absent from this methodology -- they are
	// referenced by task PEART-API-METHODOLOGY's own peart-api methodology instead -- so this total
	// intentionally stays 99, not the full catalogue count.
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

// TestImportBundledMethodologiesInitialOWASPWSTG mirrors TestImportBundledMethodologiesInitial for the
// second bundled methodology (task WSTG-METHODOLOGY): 12 steps in WSTG 4.2's own category order, each
// technique linked to exactly one step, and no step accidentally left empty by the WSTG-derivation.
// 78 of the catalogue's 103 techniques carry a WSTG mapping; the other 25 (async, cache, edge, most
// of GraphQL, deserialization, multi-tenancy, WebAuthn, webhooks, and task API-SECURITY-GAPS's own
// four: TECH-API-004, TECH-API-005, TECH-API-006, TECH-BUSL-007) intentionally sit outside this
// methodology -- they have no WSTG 4.2 category to belong to, not a gap in the derivation.
func TestImportBundledMethodologiesInitialOWASPWSTG(t *testing.T) {
	ctx := context.Background()
	s := newTechniqueLibrary(t)

	if _, err := ImportBundledMethodologies(ctx, s); err != nil {
		t.Fatalf("ImportBundledMethodologies: %v", err)
	}

	got, err := s.GetMethodology(ctx, "owasp-wstg")
	if err != nil {
		t.Fatalf("GetMethodology: %v", err)
	}
	if got.Slug != "owasp-wstg" || got.Version != "1.0" || got.Origin != "system" || got.Edited {
		t.Errorf("header = %+v, want slug=owasp-wstg version=1.0 origin=system edited=false", got.Methodology)
	}
	if len(got.Steps) != 12 {
		t.Fatalf("len(steps) = %d, want 12", len(got.Steps))
	}

	wantTitlesInOrder := []string{
		"Information gathering", "Configuration and deployment management", "Identity management",
		"Authentication", "Authorization", "Session management", "Input validation", "Error handling",
		"Weak cryptography", "Business logic", "Client-side", "API testing",
	}

	totalLinks := 0
	seen := map[string]string{} // technique external id -> owning step title
	for i, st := range got.Steps {
		if st.Title != wantTitlesInOrder[i] {
			t.Errorf("step %d title = %q, want %q", i, st.Title, wantTitlesInOrder[i])
		}
		if st.Position != i+1 {
			t.Errorf("step %d (%s) position = %d, want %d", i, st.Title, st.Position, i+1)
		}
		if st.Origin != "system" || st.Edited {
			t.Errorf("step %q origin/edited = %s/%v, want system/false", st.Title, st.Origin, st.Edited)
		}
		if len(st.Techniques) == 0 {
			t.Errorf("step %q has no technique links, want at least one", st.Title)
		}
		totalLinks += len(st.Techniques)
		for _, link := range st.Techniques {
			if link.TechniqueID == "" || link.ExternalID == "" {
				t.Errorf("step %q has an unresolved link: %+v", st.Title, link)
			}
			if owner, dup := seen[link.ExternalID]; dup {
				t.Errorf("technique %s linked to both step %q and step %q, want exactly one step",
					link.ExternalID, owner, st.Title)
			}
			seen[link.ExternalID] = st.Title
		}
	}
	if totalLinks != 78 {
		t.Errorf("total links = %d, want 78", totalLinks)
	}
}

// TestImportBundledMethodologiesInitialAPI mirrors TestImportBundledMethodologiesInitialOWASPWSTG for
// the third bundled methodology (task PEART-API-METHODOLOGY): 10 steps in API-engagement execution
// order, each technique linked to exactly one step, no step left empty. Its 36 links include the four
// techniques task API-SECURITY-GAPS added (TECH-API-004, TECH-API-005, TECH-API-006, TECH-BUSL-007),
// which neither of the other two bundled methodologies references.
func TestImportBundledMethodologiesInitialAPI(t *testing.T) {
	ctx := context.Background()
	s := newTechniqueLibrary(t)

	if _, err := ImportBundledMethodologies(ctx, s); err != nil {
		t.Fatalf("ImportBundledMethodologies: %v", err)
	}

	got, err := s.GetMethodology(ctx, "peart-api")
	if err != nil {
		t.Fatalf("GetMethodology: %v", err)
	}
	if got.Slug != "peart-api" || got.Version != "1.0" || got.Origin != "system" || got.Edited {
		t.Errorf("header = %+v, want slug=peart-api version=1.0 origin=system edited=false", got.Methodology)
	}
	if len(got.Steps) != 10 {
		t.Fatalf("len(steps) = %d, want 10", len(got.Steps))
	}

	wantTitlesInOrder := []string{
		"Reconnaissance and inventory", "Configuration and transport", "Authentication and tokens",
		"Object and function level authorization", "Object property level authorization",
		"Injection and server-side request forgery", "Resource consumption and sensitive business flows",
		"GraphQL security", "Unsafe consumption of upstream APIs", "Webhook security",
	}

	totalLinks := 0
	seen := map[string]string{} // technique external id -> owning step title
	for i, st := range got.Steps {
		if st.Title != wantTitlesInOrder[i] {
			t.Errorf("step %d title = %q, want %q", i, st.Title, wantTitlesInOrder[i])
		}
		if st.Position != i+1 {
			t.Errorf("step %d (%s) position = %d, want %d", i, st.Title, st.Position, i+1)
		}
		if st.Origin != "system" || st.Edited {
			t.Errorf("step %q origin/edited = %s/%v, want system/false", st.Title, st.Origin, st.Edited)
		}
		if len(st.Techniques) == 0 {
			t.Errorf("step %q has no technique links, want at least one", st.Title)
		}
		totalLinks += len(st.Techniques)
		for _, link := range st.Techniques {
			if link.TechniqueID == "" || link.ExternalID == "" {
				t.Errorf("step %q has an unresolved link: %+v", st.Title, link)
			}
			if owner, dup := seen[link.ExternalID]; dup {
				t.Errorf("technique %s linked to both step %q and step %q, want exactly one step",
					link.ExternalID, owner, st.Title)
			}
			seen[link.ExternalID] = st.Title
		}
	}
	if totalLinks != 36 {
		t.Errorf("total links = %d, want 36", totalLinks)
	}
	for _, id := range []string{"TECH-API-004", "TECH-API-005", "TECH-API-006", "TECH-BUSL-007"} {
		if _, ok := seen[id]; !ok {
			t.Errorf("technique %s not linked to any step", id)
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
	if result.Created != 0 || result.Updated != 3 || result.Skipped != 0 {
		t.Errorf("result = %+v, want {Created:0 Updated:3 Skipped:0}", result)
	}

	if got := countRows(t, s, `SELECT count(*) FROM methodology`); got != 3 {
		t.Errorf("methodology count = %d, want 3", got)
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

// TestImportBundledMethodologiesReimportPreservesCoveredSteps is task FIX-REIMPORT-NONDESTRUCTIVE's
// own regression trap, and it reproduces a failure that reached a real database: `peart migrate`
// aborted with "FOREIGN KEY constraint failed" on any installation that had execution coverage,
// because the reimport deleted every methodology_step and inserted the file's own again with fresh
// ULIDs. execution_coverage.methodology_step_id is ON DELETE RESTRICT, so the delete was refused and
// the whole migration rolled back -- and had it not been refused, every coverage row would have been
// left pointing at a step id that no longer existed, which is the quieter half of the same bug.
//
// What has to hold is stronger than "the import returns nil": the step keeps the same id across the
// reimport, because that id is what an engagement's coverage, and the report built from it, were
// recorded against.
func TestImportBundledMethodologiesReimportPreservesCoveredSteps(t *testing.T) {
	ctx := context.Background()
	s := newMethodologyLibrary(t)

	m, err := s.GetMethodology(ctx, "peart-web-baseline")
	if err != nil {
		t.Fatalf("GetMethodology: %v", err)
	}
	if len(m.Steps) == 0 || len(m.Steps[0].Techniques) == 0 {
		t.Fatalf("bundled methodology has no step with a technique to cover: %+v", m.Steps)
	}
	step := m.Steps[0]
	techniqueID := step.Techniques[0].TechniqueID

	client := mustCreateClient(t, s)
	engagement := mustCreateEngagement(t, s, client.ID)
	asset := mustCreateAsset(t, s, engagement.ID)
	if _, err := s.SetExecutionCoverage(ctx, engagement.ID, asset.ID, step.ID, techniqueID,
		ExecutionCoverageInput{Status: domain.CoverageTestedNoFinding}, nil,
	); err != nil {
		t.Fatalf("SetExecutionCoverage: %v", err)
	}

	if _, err := ImportBundledMethodologies(ctx, s); err != nil {
		t.Fatalf("reimport with coverage in place: %v", err)
	}

	rows, err := s.GetExecutionCoverage(ctx, engagement.ID, asset.ID)
	if err != nil {
		t.Fatalf("GetExecutionCoverage: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("coverage rows after reimport = %d, want the one written before it", len(rows))
	}
	if rows[0].MethodologyStepID != step.ID {
		t.Errorf("coverage now points at step %s, want the one it was recorded against (%s)",
			rows[0].MethodologyStepID, step.ID)
	}

	after, err := s.GetMethodology(ctx, "peart-web-baseline")
	if err != nil {
		t.Fatalf("GetMethodology after reimport: %v", err)
	}
	if len(after.Steps) == 0 || after.Steps[0].ID != step.ID {
		t.Fatalf("step id changed across reimport: %s -> %+v", step.ID, after.Steps)
	}
	if after.Steps[0].Title != step.Title || after.Steps[0].Objective != step.Objective {
		t.Errorf("step content changed across reimport: before=%q/%q after=%q/%q",
			step.Title, step.Objective, after.Steps[0].Title, after.Steps[0].Objective)
	}

	// The step the coverage names still resolves to a real row, which is the invariant the whole
	// fix exists to keep: a dangling methodology_step_id is not something any query would report.
	if got := countRows(t, s,
		`SELECT count(*) FROM execution_coverage c
		 JOIN methodology_step ms ON ms.id = c.methodology_step_id`); got != 1 {
		t.Errorf("coverage rows resolving to an existing step = %d, want 1", got)
	}
}

// TestImportBundledMethodologiesDropsSurplusStepOnlyWhenUncovered exercises the branch a fixed
// bundled version never reaches: a step in the database at a position the file no longer carries.
// Uncovered, it is simply removed. Covered, the import refuses with ErrMethodologyStepInUse rather
// than either destroying an engagement's own record of having tested it or surfacing the database's
// own "FOREIGN KEY constraint failed", which says nothing about what an operator should do next.
func TestImportBundledMethodologiesDropsSurplusStepOnlyWhenUncovered(t *testing.T) {
	ctx := context.Background()

	surplusStep := func(t *testing.T, s *Store) (methodologyID, stepID string) {
		t.Helper()
		m, err := s.GetMethodology(ctx, "peart-web-baseline")
		if err != nil {
			t.Fatalf("GetMethodology: %v", err)
		}
		// Position 900: far past anything the bundled file carries, so the next import sees it as a
		// step that was dropped from the catalogue.
		stepID = "01SURPLUSSTEP0000000000000"
		if _, err := s.db.ExecContext(ctx, `
			INSERT INTO methodology_step (id, methodology_id, position, title, objective, origin, edited)
			VALUES (?, ?, 900, 'Retired step', '', 'system', 0)`, stepID, m.ID,
		); err != nil {
			t.Fatalf("insert surplus step: %v", err)
		}
		return m.ID, stepID
	}

	t.Run("uncovered surplus step is removed", func(t *testing.T) {
		s := newMethodologyLibrary(t)
		_, stepID := surplusStep(t, s)

		if _, err := ImportBundledMethodologies(ctx, s); err != nil {
			t.Fatalf("reimport: %v", err)
		}
		if got := countRows(t, s,
			`SELECT count(*) FROM methodology_step WHERE id = '01SURPLUSSTEP0000000000000'`); got != 0 {
			t.Errorf("surplus step still present after reimport (id %s)", stepID)
		}
	})

	t.Run("covered surplus step is refused by name", func(t *testing.T) {
		s := newMethodologyLibrary(t)
		_, stepID := surplusStep(t, s)

		m, err := s.GetMethodology(ctx, "peart-web-baseline")
		if err != nil {
			t.Fatalf("GetMethodology: %v", err)
		}
		client := mustCreateClient(t, s)
		engagement := mustCreateEngagement(t, s, client.ID)
		asset := mustCreateAsset(t, s, engagement.ID)
		if _, err := s.SetExecutionCoverage(ctx, engagement.ID, asset.ID, stepID,
			m.Steps[0].Techniques[0].TechniqueID,
			ExecutionCoverageInput{Status: domain.CoverageTestedNoFinding}, nil,
		); err != nil {
			t.Fatalf("SetExecutionCoverage on the surplus step: %v", err)
		}

		_, err = ImportBundledMethodologies(ctx, s)
		if !errors.Is(err, ErrMethodologyStepInUse) {
			t.Fatalf("err = %v, want ErrMethodologyStepInUse", err)
		}
		if got := countRows(t, s, `SELECT count(*) FROM execution_coverage`); got != 1 {
			t.Errorf("coverage rows = %d, want the refused import to have changed nothing", got)
		}
	})
}

// TestImportBundledMethodologiesReimportUpdatesStepContentInPlace is the other half of reconciling
// by position: a bundled file whose wording changed inside the same version must update the row it
// already has, keeping its id, rather than replace it. Simulated by editing the row directly, the
// way a file with new wording would differ from what the database holds.
func TestImportBundledMethodologiesReimportUpdatesStepContentInPlace(t *testing.T) {
	ctx := context.Background()
	s := newMethodologyLibrary(t)

	before, err := s.GetMethodology(ctx, "peart-web-baseline")
	if err != nil {
		t.Fatalf("GetMethodology: %v", err)
	}
	step := before.Steps[0]
	if _, err := s.db.ExecContext(ctx,
		`UPDATE methodology_step SET title = 'Stale title', objective = 'Stale objective' WHERE id = ?`, step.ID,
	); err != nil {
		t.Fatalf("stale the step: %v", err)
	}

	if _, err := ImportBundledMethodologies(ctx, s); err != nil {
		t.Fatalf("reimport: %v", err)
	}

	after, err := s.GetMethodology(ctx, "peart-web-baseline")
	if err != nil {
		t.Fatalf("GetMethodology after reimport: %v", err)
	}
	if after.Steps[0].ID != step.ID {
		t.Errorf("step id changed while restoring its content: %s -> %s", step.ID, after.Steps[0].ID)
	}
	if after.Steps[0].Title != step.Title || after.Steps[0].Objective != step.Objective {
		t.Errorf("step content = %q/%q, want the bundle's own %q/%q",
			after.Steps[0].Title, after.Steps[0].Objective, step.Title, step.Objective)
	}
}

// TestImportBundledMethodologiesIsIdempotentAcrossRepeatedRuns runs the import until a fourth time
// would only repeat the third: every count that could drift -- steps, their technique links, and the
// set of step ids -- has to be identical, which is what "safe to run every time" in cmd/peart's own
// migrate command actually promises an operator.
func TestImportBundledMethodologiesIsIdempotentAcrossRepeatedRuns(t *testing.T) {
	ctx := context.Background()
	s := newMethodologyLibrary(t)

	stepIDs := func() []string {
		t.Helper()
		m, err := s.GetMethodology(ctx, "peart-web-baseline")
		if err != nil {
			t.Fatalf("GetMethodology: %v", err)
		}
		ids := make([]string, len(m.Steps))
		for i, step := range m.Steps {
			ids[i] = step.ID
		}
		return ids
	}

	firstIDs := stepIDs()
	firstSteps := countRows(t, s, `SELECT count(*) FROM methodology_step`)
	firstLinks := countRows(t, s, `SELECT count(*) FROM methodology_step_technique`)

	for run := 2; run <= 3; run++ {
		if _, err := ImportBundledMethodologies(ctx, s); err != nil {
			t.Fatalf("import run %d: %v", run, err)
		}
		if got := countRows(t, s, `SELECT count(*) FROM methodology_step`); got != firstSteps {
			t.Errorf("run %d: methodology_step count = %d, want %d", run, got, firstSteps)
		}
		if got := countRows(t, s, `SELECT count(*) FROM methodology_step_technique`); got != firstLinks {
			t.Errorf("run %d: methodology_step_technique count = %d, want %d", run, got, firstLinks)
		}
		if got := stepIDs(); !reflect.DeepEqual(got, firstIDs) {
			t.Errorf("run %d: step ids changed: %v -> %v", run, firstIDs, got)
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
	// Only peart-web-baseline was edited above; owasp-wstg and peart-api are still system-origin and
	// unedited, so both get reconciled (Updated:2) while the baseline is left alone (Skipped:1).
	if result.Skipped != 1 || result.Created != 0 || result.Updated != 2 {
		t.Errorf("result = %+v, want {Created:0 Updated:2 Skipped:1}", result)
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
	if techResult.Inserted != 103 {
		t.Errorf("techResult = %+v, want 103 inserted", techResult)
	}
	if methResult.Created != 3 {
		t.Errorf("methResult = %+v, want 3 created", methResult)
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
