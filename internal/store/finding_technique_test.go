// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/migrations"
)

// secondTechnique picks another (step, technique) cell from the bundled methodology, so a test can
// link one finding to two different cells without inventing content of its own.
func (f findingFromTechniqueFixture) secondTechnique(t *testing.T) (stepID, techniqueID string) {
	t.Helper()
	m, err := f.s.GetMethodology(context.Background(), "peart-web-baseline")
	if err != nil {
		t.Fatalf("GetMethodology: %v", err)
	}
	for _, st := range m.Steps {
		for _, tech := range st.Techniques {
			if tech.TechniqueID != f.techniqueID {
				return st.ID, tech.TechniqueID
			}
		}
	}
	t.Fatalf("no second technique in the bundled methodology")
	return "", ""
}

// TestLinkAndUnlinkNeverTouchFindingContent is the sovereign invariant of the whole multi-link
// design, and the reason this test compares whole findings rather than a field or two: linking and
// unlinking techniques are associations, and no association may edit what the pentester wrote.
// Every step below -- including unlinking the primary link, where the "next one inherits the
// content" rule lives -- must leave the finding byte for byte as it was.
func TestLinkAndUnlinkNeverTouchFindingContent(t *testing.T) {
	ctx := context.Background()
	f := setupFindingFromTechniqueFixture(t)
	secondStepID, secondTechniqueID := f.secondTechnique(t)

	created := mustCreateFindingWith(t, f.s, f.engagementID, f.assetID, FindingInput{
		Title: "Session fixation", Severity: domain.SeverityHigh,
		ExecutiveSummary:     "The application keeps the session identifier across authentication.",
		TechnicalDescription: "POST /login returns 200 with the pre-authentication cookie unchanged.",
		Recommendation:       "Rotate the session identifier on every privilege change.",
		Risk:                 "An attacker who plants a session id can ride the victim's login.",
	})

	original, err := f.s.GetFinding(ctx, f.engagementID, created.ID)
	if err != nil {
		t.Fatalf("GetFinding: %v", err)
	}
	sameContent := func(t *testing.T, step string) {
		t.Helper()
		got, err := f.s.GetFinding(ctx, f.engagementID, created.ID)
		if err != nil {
			t.Fatalf("GetFinding after %s: %v", step, err)
		}
		if !reflect.DeepEqual(original, got) {
			t.Fatalf("the finding changed after %s:\nbefore=%+v\nafter=%+v", step, original, got)
		}
	}

	if _, err := f.s.LinkTechnique(ctx, created.ID, f.techniqueID, f.stepID); err != nil {
		t.Fatalf("LinkTechnique (first): %v", err)
	}
	sameContent(t, "linking the first technique")

	if _, err := f.s.LinkTechnique(ctx, created.ID, secondTechniqueID, secondStepID); err != nil {
		t.Fatalf("LinkTechnique (second): %v", err)
	}
	sameContent(t, "linking the second technique")

	links, err := f.s.ListFindingTechniques(ctx, created.ID)
	if err != nil {
		t.Fatalf("ListFindingTechniques: %v", err)
	}
	if len(links) != 2 || links[0].Position != 0 || links[1].Position != 1 {
		t.Fatalf("links = %+v, want two, in positions 0 and 1", links)
	}
	if links[0].TechniqueID != f.techniqueID {
		t.Errorf("primary link = %s, want the one linked first", links[0].TechniqueID)
	}

	// Unlinking the primary: the second becomes primary. There is no content to carry over, which is
	// exactly the point -- the content was never per-technique.
	if err := f.s.UnlinkTechnique(ctx, created.ID, f.techniqueID, f.stepID); err != nil {
		t.Fatalf("UnlinkTechnique (primary): %v", err)
	}
	sameContent(t, "unlinking the primary technique")

	links, err = f.s.ListFindingTechniques(ctx, created.ID)
	if err != nil {
		t.Fatalf("ListFindingTechniques after unlinking the primary: %v", err)
	}
	if len(links) != 1 || links[0].TechniqueID != secondTechniqueID || links[0].Position != 0 {
		t.Fatalf("links = %+v, want the remaining one promoted to position 0", links)
	}

	if err := f.s.UnlinkTechnique(ctx, created.ID, secondTechniqueID, secondStepID); err != nil {
		t.Fatalf("UnlinkTechnique (last): %v", err)
	}
	sameContent(t, "unlinking the last technique")

	links, err = f.s.ListFindingTechniques(ctx, created.ID)
	if err != nil {
		t.Fatalf("ListFindingTechniques after unlinking everything: %v", err)
	}
	if len(links) != 0 {
		t.Errorf("links = %+v, want none", links)
	}
}

// TestLinkTechniqueRefusesADuplicate proves the same statement cannot be made twice: the same
// technique under the same step is one fact about a finding, and the unique index says so by name
// rather than through a raw constraint error.
func TestLinkTechniqueRefusesADuplicate(t *testing.T) {
	ctx := context.Background()
	f := setupFindingFromTechniqueFixture(t)
	created := mustCreateFindingWith(t, f.s, f.engagementID, f.assetID,
		FindingInput{Title: "Duplicate link", Severity: domain.SeverityLow})

	if _, err := f.s.LinkTechnique(ctx, created.ID, f.techniqueID, f.stepID); err != nil {
		t.Fatalf("LinkTechnique: %v", err)
	}
	_, err := f.s.LinkTechnique(ctx, created.ID, f.techniqueID, f.stepID)
	if !errors.Is(err, ErrAlreadyLinked) {
		t.Fatalf("err = %v, want ErrAlreadyLinked", err)
	}
	links, err := f.s.ListFindingTechniques(ctx, created.ID)
	if err != nil {
		t.Fatalf("ListFindingTechniques: %v", err)
	}
	if len(links) != 1 {
		t.Errorf("links = %d, want the refused duplicate to have changed nothing", len(links))
	}
}

// TestLinkAndUnlinkDriveCoverage covers the two decisions the design took about coverage: linking a
// finding to a cell says that cell was tested and something was found, and unlinking only takes that
// back when the last finding leaves -- never overwriting a judgement someone recorded by hand.
func TestLinkAndUnlinkDriveCoverage(t *testing.T) {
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
	if got := statusOfCell(t); got != domain.CoverageTestedWithFinding {
		t.Fatalf("status after linking = %q, want tested_with_finding", got)
	}

	if _, err := f.s.LinkTechnique(ctx, second.ID, f.techniqueID, f.stepID); err != nil {
		t.Fatalf("LinkTechnique (second): %v", err)
	}
	if err := f.s.UnlinkTechnique(ctx, first.ID, f.techniqueID, f.stepID); err != nil {
		t.Fatalf("UnlinkTechnique (first): %v", err)
	}
	if got := statusOfCell(t); got != domain.CoverageTestedWithFinding {
		t.Errorf("status with one finding still linked = %q, want it left at tested_with_finding", got)
	}

	if err := f.s.UnlinkTechnique(ctx, second.ID, f.techniqueID, f.stepID); err != nil {
		t.Fatalf("UnlinkTechnique (second): %v", err)
	}
	if got := statusOfCell(t); got != domain.CoverageTestedNoFinding {
		t.Errorf("status after the last finding left = %q, want tested_no_finding", got)
	}
}

// TestUnlinkDoesNotOverwriteADeliberateCoverageStatus is the guard the design asks for by name: a
// cell someone marked not_tested, with the reason that status requires, is a judgement about
// testing. Unlinking a finding says nothing about that judgement and must not erase it.
func TestUnlinkDoesNotOverwriteADeliberateCoverageStatus(t *testing.T) {
	ctx := context.Background()
	f := setupFindingFromTechniqueFixture(t)

	created := mustCreateFindingWith(t, f.s, f.engagementID, f.assetID,
		FindingInput{Title: "Linked then unlinked", Severity: domain.SeverityLow})
	if _, err := f.s.LinkTechnique(ctx, created.ID, f.techniqueID, f.stepID); err != nil {
		t.Fatalf("LinkTechnique: %v", err)
	}

	// A pentester then decides the cell was never really tested, and says why.
	if _, err := f.s.SetExecutionCoverage(ctx, f.engagementID, f.assetID, f.stepID, f.techniqueID,
		ExecutionCoverageInput{Status: domain.CoverageNotTested, Reason: "Out of the agreed window."}, nil,
	); err != nil {
		t.Fatalf("SetExecutionCoverage: %v", err)
	}

	if err := f.s.UnlinkTechnique(ctx, created.ID, f.techniqueID, f.stepID); err != nil {
		t.Fatalf("UnlinkTechnique: %v", err)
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

// TestTechniqueCountsByFinding is task FINDINGS-REDESIGN's own required proof: a finding with
// several linked techniques reports the right count, a finding with none reports zero, and neither
// finding's own count leaks into the other's -- all from the one aggregated query
// TechniqueCountsByFinding runs for the whole page, never one query per finding.
func TestTechniqueCountsByFinding(t *testing.T) {
	ctx := context.Background()
	f := setupFindingFromTechniqueFixture(t)
	secondStepID, secondTechniqueID := f.secondTechnique(t)

	withLinks := mustCreateFindingWith(t, f.s, f.engagementID, f.assetID, FindingInput{
		Title: "Has techniques", Severity: domain.SeverityHigh,
	})
	if _, err := f.s.LinkTechnique(ctx, withLinks.ID, f.techniqueID, f.stepID); err != nil {
		t.Fatalf("LinkTechnique (first): %v", err)
	}
	if _, err := f.s.LinkTechnique(ctx, withLinks.ID, secondTechniqueID, secondStepID); err != nil {
		t.Fatalf("LinkTechnique (second): %v", err)
	}

	withoutLinks := mustCreateFindingWith(t, f.s, f.engagementID, f.assetID, FindingInput{
		Title: "No techniques", Severity: domain.SeverityLow,
	})

	counts, err := f.s.TechniqueCountsByFinding(ctx, []string{withLinks.ID, withoutLinks.ID})
	if err != nil {
		t.Fatalf("TechniqueCountsByFinding: %v", err)
	}
	if counts[withLinks.ID] != 2 {
		t.Errorf("withLinks count = %d, want 2", counts[withLinks.ID])
	}
	if counts[withoutLinks.ID] != 0 {
		t.Errorf("withoutLinks count = %d, want 0", counts[withoutLinks.ID])
	}
}

// TestTechniqueCountsByFindingEmptyIDs proves the empty-ids short circuit returns an empty map
// rather than running a query with no IN clause to restrict it, which SQLite would reject outright.
func TestTechniqueCountsByFindingEmptyIDs(t *testing.T) {
	f := setupFindingFromTechniqueFixture(t)
	counts, err := f.s.TechniqueCountsByFinding(context.Background(), nil)
	if err != nil {
		t.Fatalf("TechniqueCountsByFinding: %v", err)
	}
	if len(counts) != 0 {
		t.Errorf("counts = %+v, want empty", counts)
	}
}

// TestRollupCountsEveryLinkedCell is the counting rule multi-linking exists for: one finding that
// satisfies two techniques is one finding on each of their cells, not one on the technique it
// happened to be born from.
func TestRollupCountsEveryLinkedCell(t *testing.T) {
	ctx := context.Background()
	f := setupFindingFromTechniqueFixture(t)
	secondStepID, secondTechniqueID := f.secondTechnique(t)

	created := mustCreateFindingWith(t, f.s, f.engagementID, f.assetID,
		FindingInput{Title: "Covers two techniques", Severity: domain.SeverityHigh})
	if _, err := f.s.LinkTechnique(ctx, created.ID, f.techniqueID, f.stepID); err != nil {
		t.Fatalf("LinkTechnique (first): %v", err)
	}
	if _, err := f.s.LinkTechnique(ctx, created.ID, secondTechniqueID, secondStepID); err != nil {
		t.Fatalf("LinkTechnique (second): %v", err)
	}

	_, byTechnique, err := f.s.ExecutionFindingRollup(ctx, f.engagementID, "")
	if err != nil {
		t.Fatalf("ExecutionFindingRollup: %v", err)
	}
	for _, techniqueID := range []string{f.techniqueID, secondTechniqueID} {
		rollup, ok := byTechnique[techniqueID]
		if !ok {
			t.Fatalf("no rollup for technique %s: a linked technique must count the finding", techniqueID)
		}
		if rollup.Total != 1 {
			t.Errorf("technique %s total = %d, want 1", techniqueID, rollup.Total)
		}
		if rollup.BySeverity[domain.SeverityHigh] != 1 {
			t.Errorf("technique %s by severity = %v, want one high", techniqueID, rollup.BySeverity)
		}
	}
}

// TestBackfillLinksEveryFindingBornFromATechnique runs migration 0021's own backfill statement --
// read from the migration file itself, not copied here, so this cannot drift from what a real
// upgrade executes -- against a finding shaped the way one looks before the migration: origin
// columns set, no link. Every such finding has to come out of the upgrade with its association
// intact, as its primary link.
func TestBackfillLinksEveryFindingBornFromATechnique(t *testing.T) {
	ctx := context.Background()
	f := setupFindingFromTechniqueFixture(t)

	findingID, err := f.s.CreateFindingFromTechnique(ctx, f.engagementID, f.assetID, f.stepID, f.techniqueID,
		FindingInput{Title: "Born from a technique", Severity: domain.SeverityMedium}, &f.userID)
	if err != nil {
		t.Fatalf("CreateFindingFromTechnique: %v", err)
	}
	// Back to the pre-migration shape: the origin columns still say where it came from, and the link
	// this version writes does not exist yet.
	if _, err := f.s.db.ExecContext(ctx, `DELETE FROM finding_technique WHERE finding_id = ?`, findingID); err != nil {
		t.Fatalf("drop the link to simulate an old row: %v", err)
	}

	if _, err := f.s.db.ExecContext(ctx, backfillStatement(t)); err != nil {
		t.Fatalf("run the backfill: %v", err)
	}

	links, err := f.s.ListFindingTechniques(ctx, findingID)
	if err != nil {
		t.Fatalf("ListFindingTechniques: %v", err)
	}
	if len(links) != 1 {
		t.Fatalf("links after the backfill = %d, want the one its origin names", len(links))
	}
	if links[0].TechniqueID != f.techniqueID || links[0].MethodologyStepID != f.stepID {
		t.Errorf("backfilled link = (%s, %s), want the origin pair (%s, %s)",
			links[0].TechniqueID, links[0].MethodologyStepID, f.techniqueID, f.stepID)
	}
	if links[0].Position != 0 {
		t.Errorf("backfilled link position = %d, want 0", links[0].Position)
	}
}

// backfillStatement reads migration 0021's own INSERT out of the embedded migration, so the test
// runs the real statement rather than a copy of it that could drift.
func backfillStatement(t *testing.T) string {
	t.Helper()
	raw, err := migrations.FS.ReadFile("0021_finding_technique.sql")
	if err != nil {
		t.Fatalf("read migration 0021: %v", err)
	}
	sql := string(raw)
	start := strings.Index(sql, "INSERT INTO finding_technique")
	if start < 0 {
		t.Fatalf("migration 0021 no longer contains the backfill INSERT")
	}
	end := strings.Index(sql[start:], ";")
	if end < 0 {
		t.Fatalf("migration 0021's backfill INSERT is unterminated")
	}
	return sql[start : start+end+1]
}

// TestMigrateTwiceKeepsLinksAndContent is the lesson of task FIX-REIMPORT-NONDESTRUCTIVE applied to
// this migration: running the whole migration set again over a database that already has findings
// and links must change nothing at all -- not duplicate a link, not touch a finding.
func TestMigrateTwiceKeepsLinksAndContent(t *testing.T) {
	ctx := context.Background()
	f := setupFindingFromTechniqueFixture(t)

	findingID, err := f.s.CreateFindingFromTechnique(ctx, f.engagementID, f.assetID, f.stepID, f.techniqueID,
		FindingInput{Title: "Survives a second migrate", Severity: domain.SeverityHigh}, &f.userID)
	if err != nil {
		t.Fatalf("CreateFindingFromTechnique: %v", err)
	}
	before, err := f.s.GetFinding(ctx, f.engagementID, findingID)
	if err != nil {
		t.Fatalf("GetFinding before: %v", err)
	}
	linksBefore := countRows(t, f.s, `SELECT count(*) FROM finding_technique`)

	if err := Migrate(ctx, f.s.db); err != nil {
		t.Fatalf("Migrate (second run): %v", err)
	}

	if got := countRows(t, f.s, `SELECT count(*) FROM finding_technique`); got != linksBefore {
		t.Errorf("link count changed across a second migrate: %d -> %d", linksBefore, got)
	}
	after, err := f.s.GetFinding(ctx, f.engagementID, findingID)
	if err != nil {
		t.Fatalf("GetFinding after: %v", err)
	}
	if !reflect.DeepEqual(before, after) {
		t.Errorf("the finding changed across a second migrate:\nbefore=%+v\nafter=%+v", before, after)
	}
}
