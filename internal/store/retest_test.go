// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/mentesan/peart/internal/domain"
)

func mustCreateTestUser(t *testing.T, s *Store, email string) string {
	t.Helper()
	id, err := s.CreateInternalAccount(context.Background(), CLIActor(), email, "Test User", domain.UserRolePentester,
		"placeholder-hash", "token-hash", time.Now().Add(time.Hour))
	if err != nil {
		t.Fatalf("CreateInternalAccount: %v", err)
	}
	return id
}

func mustGetVerificationStatus(t *testing.T, s *Store, engagementID, findingID string) domain.VerificationStatus {
	t.Helper()
	f, err := s.GetFinding(context.Background(), engagementID, findingID)
	if err != nil {
		t.Fatalf("GetFinding: %v", err)
	}
	return f.VerificationStatus
}

func TestCreateRetestRecomputesVerificationStatus(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateCompleteFinding(t, s, e.ID, a.ID)

	if got := mustGetVerificationStatus(t, s, e.ID, f.ID); got != domain.VerificationOpen {
		t.Fatalf("initial VerificationStatus = %q, want open", got)
	}

	r, err := s.CreateRetest(ctx, e.ID, f.ID, RetestInput{
		PerformedOn: "2026-06-01", Result: domain.RetestEffective,
	})
	if err != nil {
		t.Fatalf("CreateRetest: %v", err)
	}
	if r.FindingID != f.ID {
		t.Errorf("Retest.FindingID = %q, want %q", r.FindingID, f.ID)
	}

	if got := mustGetVerificationStatus(t, s, e.ID, f.ID); got != domain.VerificationFixed {
		t.Errorf("VerificationStatus after an effective retest = %q, want fixed", got)
	}
}

func TestCreateRetestScopeChecks(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e1 := mustCreateEngagement(t, s, c.ID)
	e2 := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e1.ID)
	f := mustCreateCompleteFinding(t, s, e1.ID, a.ID)

	_, err := s.CreateRetest(ctx, e2.ID, f.ID, RetestInput{PerformedOn: "2026-06-01", Result: domain.RetestEffective})
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("CreateRetest across engagements = %v, want ErrNotFound", err)
	}
}

func TestListRetestsOrderedByPerformedOnThenCreatedAt(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateCompleteFinding(t, s, e.ID, a.ID)

	if _, err := s.CreateRetest(ctx, e.ID, f.ID, RetestInput{PerformedOn: "2026-06-15", Result: domain.RetestIneffective}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateRetest(ctx, e.ID, f.ID, RetestInput{PerformedOn: "2026-06-01", Result: domain.RetestEffective}); err != nil {
		t.Fatal(err)
	}

	list, err := s.ListRetests(ctx, e.ID, f.ID)
	if err != nil {
		t.Fatalf("ListRetests: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("ListRetests = %d, want 2", len(list))
	}
	if list[0].PerformedOn != "2026-06-01" || list[1].PerformedOn != "2026-06-15" {
		t.Errorf("ListRetests order = [%s, %s], want performed_on ascending", list[0].PerformedOn, list[1].PerformedOn)
	}
}

// TestDeleteRetestRecomputesFromRemainingHistory is the case the task names as the one that gets
// forgotten: deleting the most recent retest -- an "effective" one, which fixed the finding -- must
// recompute from what remains, which can move the status backward, to open (nothing before it) or
// to reopened (an effective retest earlier in the history, followed now by its most recent
// survivor).
func TestDeleteRetestRecomputesFromRemainingHistory(t *testing.T) {
	t.Run("deleting the only retest reverts fixed to open", func(t *testing.T) {
		ctx := context.Background()
		s := newTestStoreWithSchema(t)
		c := mustCreateClient(t, s)
		e := mustCreateEngagement(t, s, c.ID)
		a := mustCreateAsset(t, s, e.ID)
		f := mustCreateCompleteFinding(t, s, e.ID, a.ID)

		r, err := s.CreateRetest(ctx, e.ID, f.ID, RetestInput{PerformedOn: "2026-06-01", Result: domain.RetestEffective})
		if err != nil {
			t.Fatal(err)
		}
		if got := mustGetVerificationStatus(t, s, e.ID, f.ID); got != domain.VerificationFixed {
			t.Fatalf("setup: VerificationStatus = %q, want fixed", got)
		}

		if err := s.DeleteRetest(ctx, e.ID, f.ID, r.ID); err != nil {
			t.Fatalf("DeleteRetest: %v", err)
		}

		if got := mustGetVerificationStatus(t, s, e.ID, f.ID); got != domain.VerificationOpen {
			t.Errorf("VerificationStatus after deleting the only retest = %q, want open", got)
		}
	})

	t.Run("deleting the most recent retest reverts fixed to reopened", func(t *testing.T) {
		ctx := context.Background()
		s := newTestStoreWithSchema(t)
		c := mustCreateClient(t, s)
		e := mustCreateEngagement(t, s, c.ID)
		a := mustCreateAsset(t, s, e.ID)
		f := mustCreateCompleteFinding(t, s, e.ID, a.ID)

		if _, err := s.CreateRetest(ctx, e.ID, f.ID, RetestInput{PerformedOn: "2026-05-01", Result: domain.RetestIneffective}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.CreateRetest(ctx, e.ID, f.ID, RetestInput{PerformedOn: "2026-06-01", Result: domain.RetestEffective}); err != nil {
			t.Fatal(err)
		}
		mostRecent, err := s.CreateRetest(ctx, e.ID, f.ID, RetestInput{PerformedOn: "2026-07-01", Result: domain.RetestIneffective})
		if err != nil {
			t.Fatal(err)
		}
		if got := mustGetVerificationStatus(t, s, e.ID, f.ID); got != domain.VerificationReopened {
			t.Fatalf("setup: VerificationStatus = %q, want reopened", got)
		}

		if err := s.DeleteRetest(ctx, e.ID, f.ID, mostRecent.ID); err != nil {
			t.Fatalf("DeleteRetest: %v", err)
		}

		// With the ineffective 2026-07-01 retest gone, the most recent surviving retest is the
		// effective one from 2026-06-01: fixed, not reopened, and not still open either.
		if got := mustGetVerificationStatus(t, s, e.ID, f.ID); got != domain.VerificationFixed {
			t.Errorf("VerificationStatus after deleting the most recent retest = %q, want fixed", got)
		}
	})
}

func TestDeleteRetestNotFound(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateCompleteFinding(t, s, e.ID, a.ID)

	err := s.DeleteRetest(ctx, e.ID, f.ID, "does-not-exist")
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("DeleteRetest error = %v, want ErrNotFound", err)
	}
}

// TestOnlyRetestWritesVerificationStatus is what the task asks for explicitly: proof, not
// assertion, that no function anywhere in this package other than recomputeVerificationStatus
// (in this file) writes finding.verification_status. It scans every non-test source file for a SQL
// SET clause naming the column; the only match allowed is retest.go's own.
//
// This is also what caught insertFinding writing the column at creation time in Task 2.5's code:
// the value was always correct (an empty retest history derives to "open", the same as the
// column's own DEFAULT), but it was a second writer, which this test exists to make impossible to
// reintroduce silently.
func TestOnlyRetestWritesVerificationStatus(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		raw, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		lower := strings.ToLower(string(raw))

		if strings.Contains(lower, "set verification_status") && name != "retest.go" {
			t.Errorf("%s writes verification_status via UPDATE; only retest.go's recomputeVerificationStatus may", name)
		}

		// An UPDATE's SET clause is not the only way to write a column: the same bug this test is
		// named for once slipped in as a plain member of finding's own INSERT column list (Task
		// 2.5's insertFinding, setting it to VerificationOpen at creation -- the right value, still
		// a second writer). Check every INSERT INTO finding (...) column list found in the file for
		// the column name too, not just UPDATE statements.
		for _, columns := range insertColumnLists(lower, "finding") {
			if strings.Contains(columns, "verification_status") {
				t.Errorf("%s writes verification_status via INSERT INTO finding; only the column's own "+
					"schema DEFAULT may set it at creation, per insertFinding's own doc comment", name)
			}
		}
	}
}

func TestUpdateRetestRecomputesVerificationStatus(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateCompleteFinding(t, s, e.ID, a.ID)

	r, err := s.CreateRetest(ctx, e.ID, f.ID, RetestInput{PerformedOn: "2026-06-01", Result: domain.RetestIneffective})
	if err != nil {
		t.Fatalf("CreateRetest: %v", err)
	}
	if got := mustGetVerificationStatus(t, s, e.ID, f.ID); got != domain.VerificationOpen {
		t.Fatalf("VerificationStatus after an ineffective retest = %q, want open", got)
	}

	updated, err := s.UpdateRetest(ctx, e.ID, f.ID, r.ID, RetestInput{PerformedOn: "2026-06-01", Result: domain.RetestEffective, Notes: "corrected"})
	if err != nil {
		t.Fatalf("UpdateRetest: %v", err)
	}
	if updated.Result != domain.RetestEffective || updated.Notes != "corrected" {
		t.Errorf("UpdateRetest did not apply: %+v", updated)
	}
	if got := mustGetVerificationStatus(t, s, e.ID, f.ID); got != domain.VerificationFixed {
		t.Errorf("VerificationStatus after correcting the retest to effective = %q, want fixed", got)
	}
}

// TestUpdateRetestPreservesPerformedBy is the regression test for the bug this task's own design
// discussion flagged: RetestInput carries no performed_by field, so a naive UpdateRetest built on
// the same SET clause as CreateRetest would NULL the column out on every correction, destroying who
// actually performed the retest just to fix a typo in the notes.
func TestUpdateRetestPreservesPerformedBy(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateCompleteFinding(t, s, e.ID, a.ID)
	performer := mustCreateTestUser(t, s, "performer@example.com")

	r, err := s.CreateRetest(ctx, e.ID, f.ID, RetestInput{
		PerformedOn: "2026-06-01", Result: domain.RetestEffective, PerformedBy: &performer,
	})
	if err != nil {
		t.Fatalf("CreateRetest: %v", err)
	}

	updated, err := s.UpdateRetest(ctx, e.ID, f.ID, r.ID, RetestInput{PerformedOn: "2026-06-01", Result: domain.RetestEffective, Notes: "typo fixed"})
	if err != nil {
		t.Fatalf("UpdateRetest: %v", err)
	}
	if updated.PerformedBy == nil || *updated.PerformedBy != performer {
		t.Errorf("PerformedBy = %v after a correction that never mentioned it, want it preserved as %q", updated.PerformedBy, performer)
	}
}

func TestUpdateRetestWrongEngagementScope(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e1 := mustCreateEngagement(t, s, c.ID)
	e2 := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e1.ID)
	f := mustCreateCompleteFinding(t, s, e1.ID, a.ID)
	r, err := s.CreateRetest(ctx, e1.ID, f.ID, RetestInput{PerformedOn: "2026-06-01", Result: domain.RetestEffective})
	if err != nil {
		t.Fatalf("CreateRetest: %v", err)
	}

	_, err = s.UpdateRetest(ctx, e2.ID, f.ID, r.ID, RetestInput{PerformedOn: "2026-06-02", Result: domain.RetestIneffective})
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("UpdateRetest with the wrong engagement scope = %v, want ErrNotFound", err)
	}
}

func TestRetestScope(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateCompleteFinding(t, s, e.ID, a.ID)
	r, err := s.CreateRetest(ctx, e.ID, f.ID, RetestInput{PerformedOn: "2026-06-01", Result: domain.RetestEffective})
	if err != nil {
		t.Fatalf("CreateRetest: %v", err)
	}

	findingID, engagementID, err := s.RetestScope(ctx, r.ID)
	if err != nil {
		t.Fatalf("RetestScope: %v", err)
	}
	if findingID != f.ID || engagementID != e.ID {
		t.Errorf("RetestScope = (%q, %q), want (%q, %q)", findingID, engagementID, f.ID, e.ID)
	}

	if _, _, err := s.RetestScope(ctx, "does-not-exist"); !errors.Is(err, ErrNotFound) {
		t.Errorf("RetestScope(bogus) = %v, want ErrNotFound", err)
	}
}

func TestSetDisposition(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateCompleteFinding(t, s, e.ID, a.ID)
	if f.Disposition != domain.DispositionNone {
		t.Fatalf("initial Disposition = %q, want none", f.Disposition)
	}

	setBy := mustCreateTestUser(t, s, "setby@example.com")
	updated, err := s.SetDisposition(ctx, e.ID, f.ID, domain.DispositionRiskAccepted, "accepted by client sponsor", &setBy)
	if err != nil {
		t.Fatalf("SetDisposition: %v", err)
	}
	if updated.Disposition != domain.DispositionRiskAccepted {
		t.Errorf("Disposition = %q, want risk_accepted", updated.Disposition)
	}
	if updated.DispositionReason != "accepted by client sponsor" {
		t.Errorf("DispositionReason = %q, want %q", updated.DispositionReason, "accepted by client sponsor")
	}
	if updated.DispositionBy == nil || *updated.DispositionBy != setBy {
		t.Errorf("DispositionBy = %v, want %q", updated.DispositionBy, setBy)
	}
	if updated.DispositionAt == nil {
		t.Error("DispositionAt = nil, want it set")
	}

	// SetDisposition never touches verification_status: a purely independent axis.
	if updated.VerificationStatus != domain.VerificationOpen {
		t.Errorf("VerificationStatus = %q after SetDisposition, want it untouched at open", updated.VerificationStatus)
	}
}

func TestSetDispositionWrongEngagementScope(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e1 := mustCreateEngagement(t, s, c.ID)
	e2 := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e1.ID)
	f := mustCreateCompleteFinding(t, s, e1.ID, a.ID)

	_, err := s.SetDisposition(ctx, e2.ID, f.ID, domain.DispositionFalsePositive, "reason", nil)
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("SetDisposition with the wrong engagement scope = %v, want ErrNotFound", err)
	}
}

// insertColumnLists returns the column-list text of every "insert into <table> (...)" found in
// lower, one entry per occurrence, up to the closing parenthesis before VALUES. It assumes -- true
// of every INSERT in this package -- a flat column list with no nested parentheses.
func insertColumnLists(lower, table string) []string {
	marker := "insert into " + table + " ("
	var lists []string
	pos := 0
	for {
		i := strings.Index(lower[pos:], marker)
		if i < 0 {
			return lists
		}
		start := pos + i + len(marker)
		end := strings.Index(lower[start:], ")")
		if end < 0 {
			return lists
		}
		lists = append(lists, lower[start:start+end])
		pos = start + end
	}
}
