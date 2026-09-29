// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"errors"
	"testing"

	"github.com/mentesan/peart/catalogs"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/framework"
)

// reconcileTestCatalogue is testCatalogue's own sibling for UpsertSeedFramework tests: the same
// shape (two categories, three test cases) under a caller-supplied identity, so a test can build a
// "before" and an "after" version of the same catalogue by mutating a copy of what this returns,
// simulating a corrected seed file reaching an installation that already imported the earlier one.
func reconcileTestCatalogue(family, version, locale string) *framework.Catalogue {
	return &framework.Catalogue{
		Schema: framework.SupportedSchema, Family: family, Version: version, Locale: locale,
		Name: "Reconcile Test Catalogue", Description: "v1",
		Source: framework.Source{License: "Apache-2.0", Attribution: "Original work."},
		Categories: []framework.Category{
			{
				Code: "CAT1", Name: "Category One",
				Tests: []framework.TestCase{
					{Code: "T1", Title: "First test"},
					{Code: "T2", Title: "Second test", Description: "Removed or changed later."},
				},
			},
			{
				Code: "CAT2", Name: "Category Two",
				Tests: []framework.TestCase{{Code: "T3", Title: "Third test"}},
			},
		},
	}
}

// testCaseByCode finds the TestCase named code, or fails the test: every reconcile test needs a
// real id to seed coverage or a finding origin against before reimporting.
func testCaseByCode(t *testing.T, s *Store, frameworkID, code string) TestCase {
	t.Helper()
	cases, err := s.ListTestCases(context.Background(), frameworkID, "", 200)
	if err != nil {
		t.Fatalf("ListTestCases: %v", err)
	}
	for _, tc := range cases {
		if tc.Code == code {
			return tc
		}
	}
	t.Fatalf("test case %q not found in framework %s", code, frameworkID)
	return TestCase{}
}

func testCaseIsActive(t *testing.T, s *Store, id string) bool {
	t.Helper()
	var active bool
	if err := s.db.QueryRowContext(context.Background(),
		`SELECT is_active FROM test_case WHERE id = ?`, id,
	).Scan(&active); err != nil {
		t.Fatalf("query is_active of test case %s: %v", id, err)
	}
	return active
}

func testCaseRowExists(t *testing.T, s *Store, id string) bool {
	t.Helper()
	var n int
	if err := s.db.QueryRowContext(context.Background(),
		`SELECT count(*) FROM test_case WHERE id = ?`, id,
	).Scan(&n); err != nil {
		t.Fatalf("count test case %s: %v", id, err)
	}
	return n > 0
}

func categoryRowExists(t *testing.T, s *Store, id string) bool {
	t.Helper()
	var n int
	if err := s.db.QueryRowContext(context.Background(),
		`SELECT count(*) FROM test_case_category WHERE id = ?`, id,
	).Scan(&n); err != nil {
		t.Fatalf("count category %s: %v", id, err)
	}
	return n > 0
}

func TestUpsertSeedFrameworkCreatesWhenAbsent(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)

	fw, outcome, err := s.UpsertSeedFramework(ctx, reconcileTestCatalogue("upsert-create", "1.0", "en"))
	if err != nil {
		t.Fatalf("UpsertSeedFramework: %v", err)
	}
	if outcome != FrameworkImportCreated {
		t.Errorf("outcome = %v, want %v", outcome, FrameworkImportCreated)
	}
	if fw.ID == "" || !fw.IsSeed {
		t.Errorf("fw = %+v, want a seed framework with an id", fw)
	}
	if fw.TestCaseCount != 3 {
		t.Errorf("TestCaseCount = %d, want 3", fw.TestCaseCount)
	}
}

// TestUpsertSeedFrameworkReconcileSoftDeactivatesCoveredRemovedTestCase is the ticket's own central
// scenario: a bundled catalogue file removes a test case that already has coverage recorded against
// it. The reimport must not fail on the coverage.test_case_id FK (ON DELETE RESTRICT would refuse a
// hard delete outright), the coverage row must survive and stay legible, and the test case's own id
// must not change -- it is deactivated, not deleted.
func TestUpsertSeedFrameworkReconcileSoftDeactivatesCoveredRemovedTestCase(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)

	before := reconcileTestCatalogue("covered-removed", "1.0", "en")
	fw, _, err := s.UpsertSeedFramework(ctx, before)
	if err != nil {
		t.Fatalf("initial UpsertSeedFramework: %v", err)
	}
	t2 := testCaseByCode(t, s, fw.ID, "T2")

	client := mustCreateClient(t, s)
	engagement := mustCreateEngagement(t, s, client.ID)
	asset := mustCreateAsset(t, s, engagement.ID)
	if _, err := s.SetCoverage(ctx, engagement.ID, asset.ID, t2.ID,
		CoverageInput{Status: domain.CoverageTestedNoFinding}, nil,
	); err != nil {
		t.Fatalf("SetCoverage: %v", err)
	}

	after := reconcileTestCatalogue("covered-removed", "1.0", "en")
	after.Categories[0].Tests = after.Categories[0].Tests[:1] // drop T2

	reconciled, outcome, err := s.UpsertSeedFramework(ctx, after)
	if err != nil {
		t.Fatalf("reimport with coverage in place: %v", err)
	}
	if outcome != FrameworkImportReconciled {
		t.Errorf("outcome = %v, want %v", outcome, FrameworkImportReconciled)
	}
	if reconciled.ID != fw.ID {
		t.Errorf("framework id changed across reimport: %s -> %s", fw.ID, reconciled.ID)
	}

	cov, err := s.GetCoverage(ctx, engagement.ID, asset.ID, t2.ID)
	if err != nil {
		t.Fatalf("GetCoverage after reimport: %v", err)
	}
	if cov.TestCaseID != t2.ID {
		t.Errorf("coverage now resolves to test case %s, want %s", cov.TestCaseID, t2.ID)
	}

	if !testCaseRowExists(t, s, t2.ID) {
		t.Fatal("T2's own row was deleted, want deactivated in place")
	}
	if testCaseIsActive(t, s, t2.ID) {
		t.Error("T2 is still active after being removed from the reimported catalogue")
	}
	if reconciled.TestCaseCount != 2 {
		t.Errorf("active TestCaseCount = %d, want 2 (T1, T3)", reconciled.TestCaseCount)
	}
}

// TestUpsertSeedFrameworkReconcileUpdatesTitleOfCoveredTestCase is the ticket's own second required
// scenario: a corrected title for a covered test case must reach the database on reimport, without
// disturbing its id or the coverage recorded against it.
func TestUpsertSeedFrameworkReconcileUpdatesTitleOfCoveredTestCase(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)

	before := reconcileTestCatalogue("covered-retitled", "1.0", "en")
	fw, _, err := s.UpsertSeedFramework(ctx, before)
	if err != nil {
		t.Fatalf("initial UpsertSeedFramework: %v", err)
	}
	t2 := testCaseByCode(t, s, fw.ID, "T2")

	client := mustCreateClient(t, s)
	engagement := mustCreateEngagement(t, s, client.ID)
	asset := mustCreateAsset(t, s, engagement.ID)
	if _, err := s.SetCoverage(ctx, engagement.ID, asset.ID, t2.ID,
		CoverageInput{Status: domain.CoverageTestedNoFinding}, nil,
	); err != nil {
		t.Fatalf("SetCoverage: %v", err)
	}

	after := reconcileTestCatalogue("covered-retitled", "1.0", "en")
	after.Categories[0].Tests[1].Title = "Second test (corrected)"

	if _, outcome, err := s.UpsertSeedFramework(ctx, after); err != nil {
		t.Fatalf("reimport with corrected title: %v", err)
	} else if outcome != FrameworkImportReconciled {
		t.Errorf("outcome = %v, want %v", outcome, FrameworkImportReconciled)
	}

	updated := testCaseByCode(t, s, fw.ID, "T2")
	if updated.ID != t2.ID {
		t.Errorf("test case id changed across reimport: %s -> %s", t2.ID, updated.ID)
	}
	if updated.Title != "Second test (corrected)" {
		t.Errorf("title = %q, want corrected title", updated.Title)
	}
	if !testCaseIsActive(t, s, t2.ID) {
		t.Error("T2 went inactive, want still active: it is still present in the file")
	}

	if _, err := s.GetCoverage(ctx, engagement.ID, asset.ID, t2.ID); err != nil {
		t.Errorf("GetCoverage after reimport: %v, want the coverage row still intact", err)
	}
}

// TestUpsertSeedFrameworkReconcileDeletesUncoveredRemovedTestCase is the ticket's own third required
// scenario: a test case removed from the file that nothing references is hard-deleted, not kept
// around forever as a deactivated row nobody will ever look at again.
func TestUpsertSeedFrameworkReconcileDeletesUncoveredRemovedTestCase(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)

	before := reconcileTestCatalogue("uncovered-removed", "1.0", "en")
	fw, _, err := s.UpsertSeedFramework(ctx, before)
	if err != nil {
		t.Fatalf("initial UpsertSeedFramework: %v", err)
	}
	t2 := testCaseByCode(t, s, fw.ID, "T2")

	after := reconcileTestCatalogue("uncovered-removed", "1.0", "en")
	after.Categories[0].Tests = after.Categories[0].Tests[:1] // drop T2, never covered

	if _, _, err := s.UpsertSeedFramework(ctx, after); err != nil {
		t.Fatalf("reimport: %v", err)
	}

	if testCaseRowExists(t, s, t2.ID) {
		t.Error("T2's own row still exists, want hard-deleted: nothing referenced it")
	}
}

// TestUpsertSeedFrameworkReconcilePreservesTestCaseReferencedByFindingOrigin proves the second half
// of the ticket's reference check: a test case named only by finding.origin_test_case_id, never
// covered, is deactivated rather than deleted too -- coverage is not the only reason a test case's
// own id has to survive.
func TestUpsertSeedFrameworkReconcilePreservesTestCaseReferencedByFindingOrigin(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)

	before := reconcileTestCatalogue("origin-referenced", "1.0", "en")
	fw, _, err := s.UpsertSeedFramework(ctx, before)
	if err != nil {
		t.Fatalf("initial UpsertSeedFramework: %v", err)
	}
	t2 := testCaseByCode(t, s, fw.ID, "T2")

	client := mustCreateClient(t, s)
	engagement := mustCreateEngagement(t, s, client.ID)
	asset := mustCreateAsset(t, s, engagement.ID)
	if _, err := s.CreateFinding(ctx, engagement.ID, FindingInput{
		AssetID: asset.ID, Title: "Found via T2", Severity: domain.SeverityHigh,
		OriginTestCaseID: &t2.ID,
	}, nil); err != nil {
		t.Fatalf("CreateFinding: %v", err)
	}

	after := reconcileTestCatalogue("origin-referenced", "1.0", "en")
	after.Categories[0].Tests = after.Categories[0].Tests[:1] // drop T2

	if _, _, err := s.UpsertSeedFramework(ctx, after); err != nil {
		t.Fatalf("reimport: %v", err)
	}

	if !testCaseRowExists(t, s, t2.ID) {
		t.Fatal("T2's own row was deleted, want deactivated in place: a finding still names it")
	}
	if testCaseIsActive(t, s, t2.ID) {
		t.Error("T2 is still active after being removed from the reimported catalogue")
	}
}

// TestUpsertSeedFrameworkReconcileDeletesEmptySurplusCategory proves step 5 of the design: a whole
// category the file no longer carries, with nothing left inside it, is removed too -- not left
// behind as an empty shell forever.
func TestUpsertSeedFrameworkReconcileDeletesEmptySurplusCategory(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)

	before := reconcileTestCatalogue("empty-category", "1.0", "en")
	fw, _, err := s.UpsertSeedFramework(ctx, before)
	if err != nil {
		t.Fatalf("initial UpsertSeedFramework: %v", err)
	}
	cat2 := testCaseByCode(t, s, fw.ID, "T3").CategoryID
	t3 := testCaseByCode(t, s, fw.ID, "T3")

	after := reconcileTestCatalogue("empty-category", "1.0", "en")
	after.Categories = after.Categories[:1] // drop CAT2 (and T3 with it), never covered

	if _, _, err := s.UpsertSeedFramework(ctx, after); err != nil {
		t.Fatalf("reimport: %v", err)
	}

	if testCaseRowExists(t, s, t3.ID) {
		t.Error("T3's own row still exists, want hard-deleted along with its category")
	}
	if categoryRowExists(t, s, cat2) {
		t.Error("CAT2 still exists, want deleted: nothing referenced it after T3 was removed")
	}
}

// TestUpsertSeedFrameworkReconcileKeepsSurplusCategoryHoldingDeactivatedTestCase is
// TestUpsertSeedFrameworkReconcileDeletesEmptySurplusCategory's own mirror: when the category's
// only test case survives deactivated (because it is covered), the category itself must survive
// too, or its own ON DELETE CASCADE (test_case.category_id) would destroy the very row that
// deactivation just preserved.
func TestUpsertSeedFrameworkReconcileKeepsSurplusCategoryHoldingDeactivatedTestCase(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)

	before := reconcileTestCatalogue("nonempty-surplus-category", "1.0", "en")
	fw, _, err := s.UpsertSeedFramework(ctx, before)
	if err != nil {
		t.Fatalf("initial UpsertSeedFramework: %v", err)
	}
	t3 := testCaseByCode(t, s, fw.ID, "T3")

	client := mustCreateClient(t, s)
	engagement := mustCreateEngagement(t, s, client.ID)
	asset := mustCreateAsset(t, s, engagement.ID)
	if _, err := s.SetCoverage(ctx, engagement.ID, asset.ID, t3.ID,
		CoverageInput{Status: domain.CoverageTestedNoFinding}, nil,
	); err != nil {
		t.Fatalf("SetCoverage: %v", err)
	}

	after := reconcileTestCatalogue("nonempty-surplus-category", "1.0", "en")
	after.Categories = after.Categories[:1] // drop CAT2 (and T3 with it), now covered

	if _, _, err := s.UpsertSeedFramework(ctx, after); err != nil {
		t.Fatalf("reimport with coverage in place: %v", err)
	}

	if !testCaseRowExists(t, s, t3.ID) || testCaseIsActive(t, s, t3.ID) {
		t.Fatal("T3 was not preserved deactivated as expected")
	}
	if !categoryRowExists(t, s, t3.CategoryID) {
		t.Error("CAT2 was deleted, want kept: T3 still references it")
	}
}

// TestUpsertSeedFrameworkReimportIsIdempotent covers the ticket's own "reimportar N vezes" bar:
// reimporting an unchanged catalogue repeatedly leaves the framework's own id, every test case's
// own id, and the row counts exactly as they were, with no error on any pass.
func TestUpsertSeedFrameworkReimportIsIdempotent(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	cat := reconcileTestCatalogue("idempotent", "1.0", "en")

	var frameworkID string
	var testCaseIDs map[string]string // code -> id, captured after the first import
	for i := range 3 {
		fw, outcome, err := s.UpsertSeedFramework(ctx, cat)
		if err != nil {
			t.Fatalf("reimport %d: %v", i, err)
		}
		if i == 0 {
			if outcome != FrameworkImportCreated {
				t.Errorf("pass %d outcome = %v, want %v", i, outcome, FrameworkImportCreated)
			}
			frameworkID = fw.ID
			testCaseIDs = make(map[string]string, 3)
			for _, tc := range testCaseByCodeAll(t, s, fw.ID) {
				testCaseIDs[tc.Code] = tc.ID
			}
			continue
		}
		if outcome != FrameworkImportReconciled {
			t.Errorf("pass %d outcome = %v, want %v", i, outcome, FrameworkImportReconciled)
		}
		if fw.ID != frameworkID {
			t.Errorf("pass %d framework id = %s, want %s", i, fw.ID, frameworkID)
		}
		if fw.TestCaseCount != 3 {
			t.Errorf("pass %d TestCaseCount = %d, want 3", i, fw.TestCaseCount)
		}
		for _, tc := range testCaseByCodeAll(t, s, fw.ID) {
			if tc.ID != testCaseIDs[tc.Code] {
				t.Errorf("pass %d: test case %s id = %s, want %s (unchanged)", i, tc.Code, tc.ID, testCaseIDs[tc.Code])
			}
		}
	}

	if got := countRows(t, s, `SELECT count(*) FROM test_case WHERE framework_id = ?`, frameworkID); got != 3 {
		t.Errorf("test_case rows = %d, want 3", got)
	}
	if got := countRows(t, s, `SELECT count(*) FROM test_case_category WHERE framework_id = ?`, frameworkID); got != 2 {
		t.Errorf("test_case_category rows = %d, want 2", got)
	}
}

func testCaseByCodeAll(t *testing.T, s *Store, frameworkID string) []TestCase {
	t.Helper()
	cases, err := s.ListTestCases(context.Background(), frameworkID, "", 200)
	if err != nil {
		t.Fatalf("ListTestCases: %v", err)
	}
	return cases
}

// TestUpsertSeedFrameworkResolvesWhatCreateFrameworkStillRefuses is the mutation-style proof the
// ticket's own verification section asks for: CreateFramework's own conflict-refusal behavior is
// deliberately unchanged (an administrator's direct upload, POST /frameworks/import, must keep
// refusing outright), so the very same identity that still fails through CreateFramework is shown,
// in the same test, succeeding through UpsertSeedFramework -- proof that the reconciliation path,
// not some incidental relaxation of CreateFramework itself, is what resolves the reimport bug.
func TestUpsertSeedFrameworkResolvesWhatCreateFrameworkStillRefuses(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	cat := reconcileTestCatalogue("still-refuses", "1.0", "en")

	if _, err := s.CreateFramework(ctx, cat, true); err != nil {
		t.Fatalf("first CreateFramework: %v", err)
	}
	if _, err := s.CreateFramework(ctx, cat, true); !errors.Is(err, ErrFrameworkIdentityConflict) {
		t.Fatalf("second CreateFramework err = %v, want ErrFrameworkIdentityConflict (unchanged behavior)", err)
	}

	if _, outcome, err := s.UpsertSeedFramework(ctx, cat); err != nil || outcome != FrameworkImportReconciled {
		t.Fatalf("UpsertSeedFramework(outcome=%v, err=%v), want (%v, nil)", outcome, err, FrameworkImportReconciled)
	}
}

// TestUpsertSeedFrameworkRefusesWhenExistingIdentityIsNotASeed is the safety guard this task adds
// beyond the ticket's own literal design: reconciliation must never silently overwrite content this
// codebase did not ship. An administrator's own direct upload (CreateFramework(..., false))
// occupying a seed catalogue's exact identity is left alone, refused the same way an outright
// identity conflict always was, rather than treated as "the seed, corrected."
func TestUpsertSeedFrameworkRefusesWhenExistingIdentityIsNotASeed(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	cat := reconcileTestCatalogue("admin-owned", "1.0", "en")

	if _, err := s.CreateFramework(ctx, cat, false); err != nil {
		t.Fatalf("CreateFramework (admin upload): %v", err)
	}

	if _, _, err := s.UpsertSeedFramework(ctx, cat); !errors.Is(err, ErrFrameworkIdentityConflict) {
		t.Fatalf("err = %v, want ErrFrameworkIdentityConflict: must never overwrite an administrator's own upload", err)
	}
}

// TestUpsertSeedFrameworkReconcilesRealWSTGProvenanceFix is task WSTG-4.2-PROVENANCE-FIX's own
// required integration proof, against the real command path this whole reconciliation feature
// exists for, extended from the prior task's own version (which covered only WSTG-APIT) to a
// second, unrelated category: an installation that already imported the WSTG 4.2 catalogue before
// its own latest-vs-4.2 drift was audited (five WSTG-APIT-* codes, plus thirteen more scattered
// across ATHN, ATHZ, BUSL, CLNT, CONF, INPV and SESS, all "latest"-derived and absent from the real
// 4.2 stable release) must be able to re-seed the fully corrected file without losing coverage
// already recorded against any of those since-removed codes.
//
// The "before" state is built directly from the exact pre-audit content the real file used to
// carry for WSTG-APIT (task FRAMEWORK-REIMPORT-RECONCILE's own fixture) and for WSTG-SESS (this
// task's own fixture, added to prove the fix generalizes past the one category already covered),
// since a test cannot check out an old git revision of catalogs/owasp-wstg-4.2-en.yaml. The "after"
// state is not a second synthetic catalogue but catalogs.FS's own currently-committed
// owasp-wstg-4.2-en.yaml, parsed through the same framework.Import every real import path uses --
// this is what proves the actual file this task corrected, not a stand-in for it, reconciles
// cleanly.
func TestUpsertSeedFrameworkReconcilesRealWSTGProvenanceFix(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)

	before := &framework.Catalogue{
		Schema: framework.SupportedSchema, Family: "owasp-wstg", Version: "4.2", Locale: "en",
		Name: "OWASP Web Security Testing Guide 4.2",
		Source: framework.Source{
			License:     "CC-BY-SA-4.0",
			Attribution: "Derived from the OWASP Web Security Testing Guide, licensed under CC BY-SA 4.0.",
		},
		Categories: []framework.Category{
			{
				Code: "WSTG-APIT", Name: "API Testing",
				Tests: []framework.TestCase{
					{Code: "WSTG-APIT-01", Title: "API Reconnaissance"},
					{Code: "WSTG-APIT-02", Title: "API Broken Object Level Authorization"},
					{Code: "WSTG-APIT-03", Title: "Testing for Excessive Data Exposure"},
					{Code: "WSTG-APIT-04", Title: "API Broken Function Level Authorization"},
					{Code: "WSTG-APIT-99", Title: "Testing GraphQL"},
				},
			},
			{
				// The pre-audit WSTG-SESS category: the nine real 4.2 tests plus two latest-only
				// additions (WSTG-SESS-10 "Testing JSON Web Tokens", WSTG-SESS-11 "Testing for
				// Concurrent Sessions"), neither of which exists in the real 4.2 stable release.
				Code: "WSTG-SESS", Name: "Session Management Testing",
				Tests: []framework.TestCase{
					{Code: "WSTG-SESS-01", Title: "Testing for Session Management Schema"},
					{Code: "WSTG-SESS-02", Title: "Testing for Cookies Attributes"},
					{Code: "WSTG-SESS-03", Title: "Testing for Session Fixation"},
					{Code: "WSTG-SESS-04", Title: "Testing for Exposed Session Variables"},
					{Code: "WSTG-SESS-05", Title: "Testing for Cross Site Request Forgery"},
					{Code: "WSTG-SESS-06", Title: "Testing for Logout Functionality"},
					{Code: "WSTG-SESS-07", Title: "Testing Session Timeout"},
					{Code: "WSTG-SESS-08", Title: "Testing for Session Puzzling"},
					{Code: "WSTG-SESS-09", Title: "Testing for Session Hijacking"},
					{Code: "WSTG-SESS-10", Title: "Testing JSON Web Tokens"},
					{Code: "WSTG-SESS-11", Title: "Testing for Concurrent Sessions"},
				},
			},
		},
	}
	fw, _, err := s.UpsertSeedFramework(ctx, before)
	if err != nil {
		t.Fatalf("seed the pre-fix catalogue: %v", err)
	}
	apit02 := testCaseByCode(t, s, fw.ID, "WSTG-APIT-02")
	sess11 := testCaseByCode(t, s, fw.ID, "WSTG-SESS-11")
	sess10 := testCaseByCode(t, s, fw.ID, "WSTG-SESS-10") // left uncovered, on purpose

	client := mustCreateClient(t, s)
	engagement := mustCreateEngagement(t, s, client.ID)
	asset := mustCreateAsset(t, s, engagement.ID)
	if _, err := s.SetCoverage(ctx, engagement.ID, asset.ID, apit02.ID,
		CoverageInput{Status: domain.CoverageTestedNoFinding}, nil,
	); err != nil {
		t.Fatalf("SetCoverage against WSTG-APIT-02: %v", err)
	}
	if _, err := s.SetCoverage(ctx, engagement.ID, asset.ID, sess11.ID,
		CoverageInput{Status: domain.CoverageTestedWithFinding}, nil,
	); err != nil {
		t.Fatalf("SetCoverage against WSTG-SESS-11: %v", err)
	}

	data, err := catalogs.FS.ReadFile("owasp-wstg-4.2-en.yaml")
	if err != nil {
		t.Fatalf("read the real bundled catalogue: %v", err)
	}
	after, err := framework.Import(data)
	if err != nil {
		t.Fatalf("parse the real bundled catalogue: %v", err)
	}

	reconciled, outcome, err := s.UpsertSeedFramework(ctx, after)
	if err != nil {
		t.Fatalf("reimport the corrected WSTG 4.2 catalogue: %v", err)
	}
	if outcome != FrameworkImportReconciled {
		t.Errorf("outcome = %v, want %v", outcome, FrameworkImportReconciled)
	}
	if reconciled.ID != fw.ID {
		t.Errorf("framework id changed across the provenance fix reimport: %s -> %s", fw.ID, reconciled.ID)
	}

	// WSTG-APIT-02: covered, removed from the file, must survive deactivated.
	if _, err := s.GetCoverage(ctx, engagement.ID, asset.ID, apit02.ID); err != nil {
		t.Errorf("GetCoverage(WSTG-APIT-02) after reimport: %v, want the coverage row still intact", err)
	}
	if !testCaseRowExists(t, s, apit02.ID) {
		t.Fatal("WSTG-APIT-02's own row was deleted, want deactivated in place: it is covered")
	}
	if testCaseIsActive(t, s, apit02.ID) {
		t.Error("WSTG-APIT-02 is still active after the provenance fix removed it from the catalogue")
	}

	// WSTG-SESS-11: covered, removed from the file, in a category the APIT-only test never
	// exercised -- must survive deactivated too, proving the fix is not APIT-specific.
	if _, err := s.GetCoverage(ctx, engagement.ID, asset.ID, sess11.ID); err != nil {
		t.Errorf("GetCoverage(WSTG-SESS-11) after reimport: %v, want the coverage row still intact", err)
	}
	if !testCaseRowExists(t, s, sess11.ID) {
		t.Fatal("WSTG-SESS-11's own row was deleted, want deactivated in place: it is covered")
	}
	if testCaseIsActive(t, s, sess11.ID) {
		t.Error("WSTG-SESS-11 is still active after the provenance fix removed it from the catalogue")
	}

	// WSTG-SESS-10: removed from the file and never covered -- hard-deleted, not merely
	// deactivated, since nothing references it.
	if testCaseRowExists(t, s, sess10.ID) {
		t.Error("WSTG-SESS-10's own row still exists, want hard-deleted: nothing referenced it")
	}

	surviving := testCaseByCode(t, s, fw.ID, "WSTG-APIT-01")
	if surviving.Title != "Testing GraphQL" {
		t.Errorf("WSTG-APIT-01 title = %q, want %q (the corrected 4.2 content)", surviving.Title, "Testing GraphQL")
	}

	// A category-level count check: WSTG-SESS is exactly nine active tests after reconciling
	// (the real 4.2 count), not the pre-audit eleven.
	var activeSess int
	if err := s.db.QueryRowContext(ctx, `
		SELECT count(*) FROM test_case tc
		JOIN test_case_category cat ON cat.id = tc.category_id
		WHERE cat.framework_id = ? AND cat.code = 'WSTG-SESS' AND tc.is_active = 1`,
		fw.ID,
	).Scan(&activeSess); err != nil {
		t.Fatalf("count active WSTG-SESS test cases: %v", err)
	}
	if activeSess != 9 {
		t.Errorf("active WSTG-SESS test cases = %d, want 9", activeSess)
	}
}

// TestUpsertSeedFrameworkRealWSTGFileReimportIsIdempotent is the ticket's own "import idempotente;
// ids estáveis" bar applied directly to the real, currently-committed catalogs/owasp-wstg-4.2-en.yaml
// (not a synthetic stand-in): reimporting the corrected file three times in a row, unchanged, leaves
// the framework's own id, every test case's own id, the active count (97, this task's own target),
// and the total row count all exactly the same across every pass, with no error on any of them.
func TestUpsertSeedFrameworkRealWSTGFileReimportIsIdempotent(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)

	data, err := catalogs.FS.ReadFile("owasp-wstg-4.2-en.yaml")
	if err != nil {
		t.Fatalf("read the real bundled catalogue: %v", err)
	}
	cat, err := framework.Import(data)
	if err != nil {
		t.Fatalf("parse the real bundled catalogue: %v", err)
	}

	var frameworkID string
	var testCaseIDs map[string]string // code -> id, captured after the first import
	for i := range 3 {
		fw, outcome, err := s.UpsertSeedFramework(ctx, cat)
		if err != nil {
			t.Fatalf("reimport %d: %v", i, err)
		}
		if fw.TestCaseCount != 97 {
			t.Errorf("pass %d active TestCaseCount = %d, want 97", i, fw.TestCaseCount)
		}
		if i == 0 {
			if outcome != FrameworkImportCreated {
				t.Errorf("pass %d outcome = %v, want %v", i, outcome, FrameworkImportCreated)
			}
			frameworkID = fw.ID
			testCaseIDs = make(map[string]string, 97)
			for _, tc := range testCaseByCodeAll(t, s, fw.ID) {
				testCaseIDs[tc.Code] = tc.ID
			}
			continue
		}
		if outcome != FrameworkImportReconciled {
			t.Errorf("pass %d outcome = %v, want %v", i, outcome, FrameworkImportReconciled)
		}
		if fw.ID != frameworkID {
			t.Errorf("pass %d framework id = %s, want %s", i, fw.ID, frameworkID)
		}
		for _, tc := range testCaseByCodeAll(t, s, fw.ID) {
			if tc.ID != testCaseIDs[tc.Code] {
				t.Errorf("pass %d: test case %s id = %s, want %s (unchanged)", i, tc.Code, tc.ID, testCaseIDs[tc.Code])
			}
		}
	}

	if got := countRows(t, s, `SELECT count(*) FROM test_case WHERE framework_id = ?`, frameworkID); got != 97 {
		t.Errorf("test_case rows = %d, want 97", got)
	}
	if got := countRows(t, s, `SELECT count(*) FROM test_case_category WHERE framework_id = ?`, frameworkID); got != 12 {
		t.Errorf("test_case_category rows = %d, want 12", got)
	}
}
