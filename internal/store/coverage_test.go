package store

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/mentesan/peart/internal/domain"
)

func insertRawFramework(t *testing.T, s *Store, id string) {
	t.Helper()
	now := formatTime(time.Now().UTC())
	_, err := s.db.ExecContext(context.Background(), `
		INSERT INTO framework (id, slug, name, created_at, updated_at) VALUES (?, ?, ?, ?, ?)`,
		id, id, id, now, now,
	)
	if err != nil {
		t.Fatalf("insert raw framework %s: %v", id, err)
	}
}

func insertRawCategory(t *testing.T, s *Store, id, frameworkID string) {
	t.Helper()
	_, err := s.db.ExecContext(context.Background(), `
		INSERT INTO test_case_category (id, framework_id, code, name) VALUES (?, ?, ?, ?)`,
		id, frameworkID, id, id,
	)
	if err != nil {
		t.Fatalf("insert raw category %s: %v", id, err)
	}
}

func insertRawTestCase(t *testing.T, s *Store, id, frameworkID, categoryID string, active bool) {
	t.Helper()
	activeInt := 0
	if active {
		activeInt = 1
	}
	_, err := s.db.ExecContext(context.Background(), `
		INSERT INTO test_case (id, framework_id, category_id, code, title, is_active) VALUES (?, ?, ?, ?, ?, ?)`,
		id, frameworkID, categoryID, id, id, activeInt,
	)
	if err != nil {
		t.Fatalf("insert raw test case %s: %v", id, err)
	}
}

// mustSetUpCategory creates a framework and one category with n active test cases in it, and
// returns the category id and the test case ids in position order.
func mustSetUpCategory(t *testing.T, s *Store, n int) (categoryID string, testCaseIDs []string) {
	t.Helper()
	const frameworkID = "fw1"
	categoryID = "cat1"
	insertRawFramework(t, s, frameworkID)
	insertRawCategory(t, s, categoryID, frameworkID)
	for i := 0; i < n; i++ {
		id := fmt.Sprintf("tc%d", i)
		insertRawTestCase(t, s, id, frameworkID, categoryID, true)
		testCaseIDs = append(testCaseIDs, id)
	}
	return categoryID, testCaseIDs
}

func TestSetCoverage(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	_, testCaseIDs := mustSetUpCategory(t, s, 1)

	cov, err := s.SetCoverage(ctx, e.ID, a.ID, testCaseIDs[0], CoverageInput{
		Status: domain.CoverageTestedNoFinding,
	}, nil)
	if err != nil {
		t.Fatalf("SetCoverage: %v", err)
	}
	if cov.Origin != CoverageOriginManual {
		t.Errorf("Origin = %q, want manual", cov.Origin)
	}
	if cov.Status != domain.CoverageTestedNoFinding {
		t.Errorf("Status = %q, want tested_no_finding", cov.Status)
	}

	got, err := s.GetCoverage(ctx, e.ID, a.ID, testCaseIDs[0])
	if err != nil {
		t.Fatalf("GetCoverage: %v", err)
	}
	if got != cov {
		t.Errorf("GetCoverage = %+v, want %+v", got, cov)
	}
}

func TestSetCoverageOverwritesEvenAPreviousManualChoice(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	_, testCaseIDs := mustSetUpCategory(t, s, 1)

	if _, err := s.SetCoverage(ctx, e.ID, a.ID, testCaseIDs[0], CoverageInput{Status: domain.CoverageTestedNoFinding}, nil); err != nil {
		t.Fatalf("first SetCoverage: %v", err)
	}
	updated, err := s.SetCoverage(ctx, e.ID, a.ID, testCaseIDs[0], CoverageInput{Status: domain.CoverageTestedWithFinding}, nil)
	if err != nil {
		t.Fatalf("second SetCoverage: %v", err)
	}
	if updated.Status != domain.CoverageTestedWithFinding {
		t.Errorf("Status = %q, want tested_with_finding: an explicit SetCoverage always wins", updated.Status)
	}
}

func TestSetCoverageAssetMustBelongToEngagement(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e1 := mustCreateEngagement(t, s, c.ID)
	e2 := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e1.ID)
	_, testCaseIDs := mustSetUpCategory(t, s, 1)

	_, err := s.SetCoverage(ctx, e2.ID, a.ID, testCaseIDs[0], CoverageInput{Status: domain.CoverageTestedNoFinding}, nil)
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("SetCoverage across engagements = %v, want ErrNotFound", err)
	}
}

func TestBulkSetCoverageWritesAndReportsCounts(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	categoryID, testCaseIDs := mustSetUpCategory(t, s, 3)

	result, err := s.BulkSetCoverage(ctx, e.ID, a.ID, categoryID, CoverageInput{
		Status: domain.CoverageNotApplicable, Reason: "out of scope for this engagement",
	}, nil)
	if err != nil {
		t.Fatalf("BulkSetCoverage: %v", err)
	}
	if result.Written != 3 || result.Preserved != 0 {
		t.Errorf("result = %+v, want 3 written, 0 preserved", result)
	}

	for _, tcID := range testCaseIDs {
		cov, err := s.GetCoverage(ctx, e.ID, a.ID, tcID)
		if err != nil {
			t.Fatalf("GetCoverage(%s): %v", tcID, err)
		}
		if cov.Origin != CoverageOriginBulk || cov.Status != domain.CoverageNotApplicable {
			t.Errorf("coverage of %s = %+v, want bulk/not_applicable", tcID, cov)
		}
	}
}

func TestBulkSetCoverageSkipsInactiveTestCases(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)

	const frameworkID = "fw1"
	categoryID := "cat1"
	insertRawFramework(t, s, frameworkID)
	insertRawCategory(t, s, categoryID, frameworkID)
	insertRawTestCase(t, s, "active1", frameworkID, categoryID, true)
	insertRawTestCase(t, s, "retired1", frameworkID, categoryID, false)

	result, err := s.BulkSetCoverage(ctx, e.ID, a.ID, categoryID, CoverageInput{Status: domain.CoverageTestedNoFinding}, nil)
	if err != nil {
		t.Fatalf("BulkSetCoverage: %v", err)
	}
	if result.Written != 1 {
		t.Errorf("Written = %d, want 1: the retired test case must not receive a coverage row", result.Written)
	}
	if _, err := s.GetCoverage(ctx, e.ID, a.ID, "retired1"); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetCoverage(retired1) = %v, want ErrNotFound", err)
	}
}

func TestBulkSetCoverageCategoryNotFound(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)

	_, err := s.BulkSetCoverage(ctx, e.ID, a.ID, "does-not-exist", CoverageInput{Status: domain.CoverageTestedNoFinding}, nil)
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("BulkSetCoverage with an unknown category = %v, want ErrNotFound", err)
	}
}

func TestBulkSetCoverageAssetMustBelongToEngagement(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e1 := mustCreateEngagement(t, s, c.ID)
	e2 := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e1.ID)
	categoryID, _ := mustSetUpCategory(t, s, 2)

	_, err := s.BulkSetCoverage(ctx, e2.ID, a.ID, categoryID, CoverageInput{Status: domain.CoverageTestedNoFinding}, nil)
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("BulkSetCoverage across engagements = %v, want ErrNotFound", err)
	}
}

// TestManualCoverageSurvivesLaterBulkAction is the task's first named test: an item adjusted
// individually must survive a bulk action that runs over its category afterward.
func TestManualCoverageSurvivesLaterBulkAction(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	categoryID, testCaseIDs := mustSetUpCategory(t, s, 3)

	manual, err := s.SetCoverage(ctx, e.ID, a.ID, testCaseIDs[1], CoverageInput{
		Status: domain.CoverageTestedWithFinding,
	}, nil)
	if err != nil {
		t.Fatalf("SetCoverage: %v", err)
	}

	result, err := s.BulkSetCoverage(ctx, e.ID, a.ID, categoryID, CoverageInput{
		Status: domain.CoverageNotApplicable, Reason: "out of scope for this engagement",
	}, nil)
	if err != nil {
		t.Fatalf("BulkSetCoverage: %v", err)
	}
	if result.Written != 2 || result.Preserved != 1 {
		t.Errorf("result = %+v, want 2 written, 1 preserved", result)
	}

	got, err := s.GetCoverage(ctx, e.ID, a.ID, testCaseIDs[1])
	if err != nil {
		t.Fatalf("GetCoverage: %v", err)
	}
	if got.Status != manual.Status || got.Origin != CoverageOriginManual || got.Reason != manual.Reason {
		t.Errorf("manually adjusted coverage changed after the bulk action: got %+v, want unchanged from %+v", got, manual)
	}

	for _, tcID := range []string{testCaseIDs[0], testCaseIDs[2]} {
		cov, err := s.GetCoverage(ctx, e.ID, a.ID, tcID)
		if err != nil {
			t.Fatalf("GetCoverage(%s): %v", tcID, err)
		}
		if cov.Origin != CoverageOriginBulk || cov.Status != domain.CoverageNotApplicable {
			t.Errorf("coverage of %s = %+v, want bulk/not_applicable", tcID, cov)
		}
	}
}

// TestCoverageStatusRequiringReasonRefusedBeforeAnyWrite is the task's second named test, checked
// for both SetCoverage and BulkSetCoverage: not_tested and not_applicable require a reason, and the
// refusal must happen before any row is touched, not partway through a category.
func TestCoverageStatusRequiringReasonRefusedBeforeAnyWrite(t *testing.T) {
	t.Run("SetCoverage, not_tested without a reason", func(t *testing.T) {
		ctx := context.Background()
		s := newTestStoreWithSchema(t)
		c := mustCreateClient(t, s)
		e := mustCreateEngagement(t, s, c.ID)
		a := mustCreateAsset(t, s, e.ID)
		_, testCaseIDs := mustSetUpCategory(t, s, 1)

		_, err := s.SetCoverage(ctx, e.ID, a.ID, testCaseIDs[0], CoverageInput{Status: domain.CoverageNotTested}, nil)
		if !errors.Is(err, ErrCoverageReasonRequired) {
			t.Fatalf("SetCoverage error = %v, want ErrCoverageReasonRequired", err)
		}
		if n := countRows(t, s, `SELECT count(*) FROM coverage WHERE asset_id = ?`, a.ID); n != 0 {
			t.Errorf("coverage rows = %d, want 0: refused before any write", n)
		}
	})

	t.Run("SetCoverage, not_applicable without a reason", func(t *testing.T) {
		ctx := context.Background()
		s := newTestStoreWithSchema(t)
		c := mustCreateClient(t, s)
		e := mustCreateEngagement(t, s, c.ID)
		a := mustCreateAsset(t, s, e.ID)
		_, testCaseIDs := mustSetUpCategory(t, s, 1)

		_, err := s.SetCoverage(ctx, e.ID, a.ID, testCaseIDs[0], CoverageInput{Status: domain.CoverageNotApplicable}, nil)
		if !errors.Is(err, ErrCoverageReasonRequired) {
			t.Fatalf("SetCoverage error = %v, want ErrCoverageReasonRequired", err)
		}
	})

	t.Run("BulkSetCoverage, not written for any test case in the category", func(t *testing.T) {
		ctx := context.Background()
		s := newTestStoreWithSchema(t)
		c := mustCreateClient(t, s)
		e := mustCreateEngagement(t, s, c.ID)
		a := mustCreateAsset(t, s, e.ID)
		categoryID, _ := mustSetUpCategory(t, s, 5)

		_, err := s.BulkSetCoverage(ctx, e.ID, a.ID, categoryID, CoverageInput{Status: domain.CoverageNotApplicable}, nil)
		if !errors.Is(err, ErrCoverageReasonRequired) {
			t.Fatalf("BulkSetCoverage error = %v, want ErrCoverageReasonRequired", err)
		}
		if n := countRows(t, s, `SELECT count(*) FROM coverage WHERE asset_id = ?`, a.ID); n != 0 {
			t.Errorf("coverage rows = %d, want 0: refused before any write, not partway through the category of 5", n)
		}
	})
}
