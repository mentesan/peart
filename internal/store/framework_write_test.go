// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"errors"
	"testing"

	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/framework"
)

// testCatalogue is a small, valid Catalogue for CreateFramework and DeriveFramework tests: two
// categories, three test cases between them, enough to prove ordering, category grouping and
// TestCaseCount all come out right without the noise of a large fixture.
func testCatalogue(family, version, locale string) *framework.Catalogue {
	return &framework.Catalogue{
		Schema: framework.SupportedSchema, Family: family, Version: version, Locale: locale,
		Name: "Test Catalogue", Description: "A catalogue for tests.",
		Source: framework.Source{License: "Apache-2.0", Attribution: "Original work."},
		Categories: []framework.Category{
			{
				Code: "CAT1", Name: "Category One",
				Tests: []framework.TestCase{
					{Code: "T1", Title: "First test"},
					{Code: "T2", Title: "Second test", Description: "With a description."},
				},
			},
			{
				Code: "CAT2", Name: "Category Two",
				Tests: []framework.TestCase{{Code: "T3", Title: "Third test"}},
			},
		},
	}
}

func TestCreateFrameworkPersistsCategoriesAndTestCases(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)

	fw, err := s.CreateFramework(ctx, testCatalogue("test-family", "1.0", "en"), false)
	if err != nil {
		t.Fatalf("CreateFramework: %v", err)
	}
	if fw.ID == "" {
		t.Fatal("CreateFramework did not assign an id")
	}
	if fw.Slug != "test-family-1.0-en" {
		t.Errorf("Slug = %q, want test-family-1.0-en", fw.Slug)
	}
	if fw.Family != "test-family" || fw.Version != "1.0" || fw.Locale != "en" {
		t.Errorf("identity = %+v, want family=test-family version=1.0 locale=en", fw)
	}
	if fw.TestCaseCount != 3 {
		t.Errorf("TestCaseCount = %d, want 3", fw.TestCaseCount)
	}
	if fw.IsSeed {
		t.Error("IsSeed = true, want false")
	}

	cases, err := s.ListTestCases(ctx, fw.ID, "", 50)
	if err != nil {
		t.Fatalf("ListTestCases: %v", err)
	}
	if len(cases) != 3 {
		t.Fatalf("ListTestCases = %+v, want 3 rows", cases)
	}
	found := map[string]TestCase{}
	for _, tc := range cases {
		found[tc.Code] = tc
	}
	if found["T2"].Description != "With a description." {
		t.Errorf("T2 description = %q, want it preserved", found["T2"].Description)
	}
	if found["T1"].CategoryName != "Category One" {
		t.Errorf("T1 category name = %q, want Category One", found["T1"].CategoryName)
	}
}

func TestCreateFrameworkIsSeedFlag(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)

	fw, err := s.CreateFramework(ctx, testCatalogue("seed-family", "1.0", "en"), true)
	if err != nil {
		t.Fatalf("CreateFramework: %v", err)
	}
	if !fw.IsSeed {
		t.Error("IsSeed = false, want true")
	}
}

// TestCreateFrameworkIsActiveFlag proves Framework.IsActive round-trips true both on the value
// CreateFramework hands back directly (its own in-memory struct literal, not read back from the
// row it just wrote) and on a fresh GetFramework -- task FRAMEWORKS-RESTYLE-1's own addition:
// framework.is_active existed in the schema and was written 1 at insert, but no store method ever
// selected it back before this.
func TestCreateFrameworkIsActiveFlag(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)

	fw, err := s.CreateFramework(ctx, testCatalogue("active-family", "1.0", "en"), false)
	if err != nil {
		t.Fatalf("CreateFramework: %v", err)
	}
	if !fw.IsActive {
		t.Error("CreateFramework's own returned IsActive = false, want true")
	}

	reloaded, err := s.GetFramework(ctx, fw.ID)
	if err != nil {
		t.Fatalf("GetFramework: %v", err)
	}
	if !reloaded.IsActive {
		t.Error("GetFramework's own IsActive = false, want true")
	}
}

// TestCreateFrameworkSourceURL proves Framework.SourceURL round-trips both on CreateFramework's own
// returned value and a fresh GetFramework, the same gap task FRAMEWORKS-RESTYLE-1 closed for
// IsActive: framework.source_url existed in the schema and was written at insert, but no store
// method ever selected it back before this (the detail drawer's own metadata is the first reader).
// A catalogue with no source.url at all (testCatalogue's own default) must leave it nil, not "".
func TestCreateFrameworkSourceURL(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)

	withURL := testCatalogue("source-url-family", "1.0", "en")
	withURL.Source.URL = "https://owasp.org/www-project-web-security-testing-guide/"
	fw, err := s.CreateFramework(ctx, withURL, false)
	if err != nil {
		t.Fatalf("CreateFramework: %v", err)
	}
	if fw.SourceURL == nil || *fw.SourceURL != withURL.Source.URL {
		t.Errorf("CreateFramework's own returned SourceURL = %v, want %q", fw.SourceURL, withURL.Source.URL)
	}

	reloaded, err := s.GetFramework(ctx, fw.ID)
	if err != nil {
		t.Fatalf("GetFramework: %v", err)
	}
	if reloaded.SourceURL == nil || *reloaded.SourceURL != withURL.Source.URL {
		t.Errorf("GetFramework's own SourceURL = %v, want %q", reloaded.SourceURL, withURL.Source.URL)
	}

	withoutURL, err := s.CreateFramework(ctx, testCatalogue("no-source-url-family", "1.0", "en"), false)
	if err != nil {
		t.Fatalf("CreateFramework (no source url): %v", err)
	}
	if withoutURL.SourceURL != nil {
		t.Errorf("SourceURL = %q, want nil when the catalogue names none", *withoutURL.SourceURL)
	}
}

func TestCreateFrameworkRejectsDuplicateIdentity(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)

	if _, err := s.CreateFramework(ctx, testCatalogue("dup-family", "1.0", "en"), false); err != nil {
		t.Fatalf("first CreateFramework: %v", err)
	}
	_, err := s.CreateFramework(ctx, testCatalogue("dup-family", "1.0", "en"), false)
	if !errors.Is(err, ErrFrameworkIdentityConflict) {
		t.Fatalf("err = %v, want ErrFrameworkIdentityConflict", err)
	}
}

func TestCreateFrameworkAllowsSameFamilyDifferentVersion(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)

	if _, err := s.CreateFramework(ctx, testCatalogue("versioned", "1.0", "en"), false); err != nil {
		t.Fatalf("version 1.0: %v", err)
	}
	fw2, err := s.CreateFramework(ctx, testCatalogue("versioned", "2.0", "en"), false)
	if err != nil {
		t.Fatalf("version 2.0: %v", err)
	}
	if fw2.Version != "2.0" {
		t.Errorf("Version = %q, want 2.0", fw2.Version)
	}
}

func TestIsFrameworkAdoptedBeforeAndAfterAdoption(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	fw, err := s.CreateFramework(ctx, testCatalogue("adopt-family", "1.0", "en"), false)
	if err != nil {
		t.Fatalf("CreateFramework: %v", err)
	}

	adopted, err := s.IsFrameworkAdopted(ctx, fw.ID)
	if err != nil {
		t.Fatalf("IsFrameworkAdopted before: %v", err)
	}
	if adopted {
		t.Error("IsFrameworkAdopted = true before any engagement adopted it")
	}

	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO engagement_framework (engagement_id, framework_id, position) VALUES (?, ?, 0)`, e.ID, fw.ID,
	); err != nil {
		t.Fatalf("adopt: %v", err)
	}

	adopted, err = s.IsFrameworkAdopted(ctx, fw.ID)
	if err != nil {
		t.Fatalf("IsFrameworkAdopted after: %v", err)
	}
	if !adopted {
		t.Error("IsFrameworkAdopted = false after an engagement adopted it")
	}
}

func TestUpdateFrameworkSucceedsWhenNotAdopted(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	fw, err := s.CreateFramework(ctx, testCatalogue("editable", "1.0", "en"), false)
	if err != nil {
		t.Fatalf("CreateFramework: %v", err)
	}

	updated, err := s.UpdateFramework(ctx, fw.ID, FrameworkUpdateInput{Name: "Corrected Name", Description: "Corrected description."})
	if err != nil {
		t.Fatalf("UpdateFramework: %v", err)
	}
	if updated.Name != "Corrected Name" || updated.Description != "Corrected description." {
		t.Errorf("updated = %+v, want the corrected fields", updated)
	}
}

// TestUpdateFrameworkRefusedWhenAdopted is the task's own required proof: editing an adopted
// catalogue is refused, docs/framework-format.md section 4's freeze rule.
func TestUpdateFrameworkRefusedWhenAdopted(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	fw, err := s.CreateFramework(ctx, testCatalogue("frozen", "1.0", "en"), false)
	if err != nil {
		t.Fatalf("CreateFramework: %v", err)
	}
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO engagement_framework (engagement_id, framework_id, position) VALUES (?, ?, 0)`, e.ID, fw.ID,
	); err != nil {
		t.Fatalf("adopt: %v", err)
	}

	_, err = s.UpdateFramework(ctx, fw.ID, FrameworkUpdateInput{Name: "Should not apply"})
	if !errors.Is(err, ErrFrameworkAdopted) {
		t.Fatalf("err = %v, want ErrFrameworkAdopted", err)
	}

	// The refusal must be real, not merely reported: the row itself is unchanged.
	reloaded, err := s.GetFramework(ctx, fw.ID)
	if err != nil {
		t.Fatalf("GetFramework: %v", err)
	}
	if reloaded.Name == "Should not apply" {
		t.Error("the refused update was applied anyway")
	}
}

func TestUpdateFrameworkNotFound(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	_, err := s.UpdateFramework(ctx, "does-not-exist", FrameworkUpdateInput{Name: "x"})
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

// TestDeleteFrameworkRemovesCategoriesAndTestCases is task FRAMEWORK-DELETE's own happy path: a
// derived, unadopted, uncovered framework is removed completely, together with every category and
// test case the schema's own ON DELETE CASCADE ties to it.
func TestDeleteFrameworkRemovesCategoriesAndTestCases(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	source, err := s.CreateFramework(ctx, testCatalogue("delete-source", "1.0", "en"), true)
	if err != nil {
		t.Fatalf("CreateFramework: %v", err)
	}
	derived, err := s.DeriveFramework(ctx, source.ID, "delete-source-custom", "1.0", "en")
	if err != nil {
		t.Fatalf("DeriveFramework: %v", err)
	}
	derivedCases, err := s.ListTestCases(ctx, derived.ID, "", 50)
	if err != nil {
		t.Fatalf("ListTestCases: %v", err)
	}
	if len(derivedCases) == 0 {
		t.Fatalf("test setup broken: derived framework has no test cases")
	}

	if err := s.DeleteFramework(ctx, derived.ID); err != nil {
		t.Fatalf("DeleteFramework: %v", err)
	}

	if _, err := s.GetFramework(ctx, derived.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetFramework after delete: err = %v, want ErrNotFound", err)
	}
	var categoryCount, testCaseCount int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM test_case_category WHERE framework_id = ?`, derived.ID).
		Scan(&categoryCount); err != nil {
		t.Fatalf("count test_case_category: %v", err)
	}
	if categoryCount != 0 {
		t.Errorf("test_case_category row count after delete = %d, want 0 (ON DELETE CASCADE)", categoryCount)
	}
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM test_case WHERE framework_id = ?`, derived.ID).
		Scan(&testCaseCount); err != nil {
		t.Fatalf("count test_case: %v", err)
	}
	if testCaseCount != 0 {
		t.Errorf("test_case row count after delete = %d, want 0 (ON DELETE CASCADE)", testCaseCount)
	}
}

// TestDeleteFrameworkClearsFindingOriginTestCaseID proves finding.origin_test_case_id's own ON
// DELETE SET NULL: a finding raised from a test case of the deleted framework survives the delete,
// losing only its own pointer back to the (now gone) test case that inspired it.
func TestDeleteFrameworkClearsFindingOriginTestCaseID(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	source, err := s.CreateFramework(ctx, testCatalogue("origin-source", "1.0", "en"), true)
	if err != nil {
		t.Fatalf("CreateFramework: %v", err)
	}
	derived, err := s.DeriveFramework(ctx, source.ID, "origin-source-custom", "1.0", "en")
	if err != nil {
		t.Fatalf("DeriveFramework: %v", err)
	}
	derivedCases, err := s.ListTestCases(ctx, derived.ID, "", 50)
	if err != nil {
		t.Fatalf("ListTestCases: %v", err)
	}
	testCaseID := derivedCases[0].ID

	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f := mustCreateFindingWith(t, s, e.ID, a.ID, FindingInput{
		Title: "Raised from a framework test case", Severity: domain.SeverityMedium,
		OriginTestCaseID: &testCaseID,
	})

	if err := s.DeleteFramework(ctx, derived.ID); err != nil {
		t.Fatalf("DeleteFramework: %v", err)
	}

	got, err := s.GetFinding(ctx, e.ID, f.ID)
	if err != nil {
		t.Fatalf("GetFinding after delete: %v", err)
	}
	if got.OriginTestCaseID != nil {
		t.Errorf("OriginTestCaseID after delete = %v, want nil (ON DELETE SET NULL)", *got.OriginTestCaseID)
	}
}

// TestDeleteFrameworkClearsDerivedFromIDOfChildren proves framework.derived_from_id's own ON DELETE
// SET NULL: a framework derived from the one being deleted survives, losing only its own
// provenance pointer -- it is an independent copy, and staying one is the whole point of deriving.
func TestDeleteFrameworkClearsDerivedFromIDOfChildren(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	source, err := s.CreateFramework(ctx, testCatalogue("grandparent-source", "1.0", "en"), true)
	if err != nil {
		t.Fatalf("CreateFramework: %v", err)
	}
	middle, err := s.DeriveFramework(ctx, source.ID, "grandparent-source-middle", "1.0", "en")
	if err != nil {
		t.Fatalf("DeriveFramework (middle): %v", err)
	}
	grandchild, err := s.DeriveFramework(ctx, middle.ID, "grandparent-source-grandchild", "1.0", "en")
	if err != nil {
		t.Fatalf("DeriveFramework (grandchild): %v", err)
	}

	if err := s.DeleteFramework(ctx, middle.ID); err != nil {
		t.Fatalf("DeleteFramework: %v", err)
	}

	reloaded, err := s.GetFramework(ctx, grandchild.ID)
	if err != nil {
		t.Fatalf("GetFramework(grandchild) after delete: %v", err)
	}
	if reloaded.DerivedFromID != nil {
		t.Errorf("DerivedFromID after delete = %v, want nil (ON DELETE SET NULL)", *reloaded.DerivedFromID)
	}
}

// TestDeleteFrameworkRefusedWhenNotDerived covers both shapes of "not derived" DeleteFramework
// refuses: the seed catalogue (reimport recreates it) and a framework imported directly from a
// file (derived_from_id NULL either way, is_seed only tells them apart).
func TestDeleteFrameworkRefusedWhenNotDerived(t *testing.T) {
	cases := []struct {
		name   string
		isSeed bool
	}{
		{"seed", true},
		{"imported, not derived", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			s := newTestStoreWithSchema(t)
			fw, err := s.CreateFramework(ctx, testCatalogue("not-derived-"+tc.name, "1.0", "en"), tc.isSeed)
			if err != nil {
				t.Fatalf("CreateFramework: %v", err)
			}

			err = s.DeleteFramework(ctx, fw.ID)
			if !errors.Is(err, ErrFrameworkNotDeletable) {
				t.Fatalf("err = %v, want ErrFrameworkNotDeletable", err)
			}

			if _, err := s.GetFramework(ctx, fw.ID); err != nil {
				t.Errorf("GetFramework after a refused delete: %v, want the framework to still exist", err)
			}
		})
	}
}

func TestDeleteFrameworkRefusedWhenAdopted(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	source, err := s.CreateFramework(ctx, testCatalogue("frozen-delete-source", "1.0", "en"), true)
	if err != nil {
		t.Fatalf("CreateFramework: %v", err)
	}
	derived, err := s.DeriveFramework(ctx, source.ID, "frozen-delete-derived", "1.0", "en")
	if err != nil {
		t.Fatalf("DeriveFramework: %v", err)
	}
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO engagement_framework (engagement_id, framework_id, position) VALUES (?, ?, 0)`, e.ID, derived.ID,
	); err != nil {
		t.Fatalf("adopt: %v", err)
	}

	err = s.DeleteFramework(ctx, derived.ID)
	if !errors.Is(err, ErrFrameworkAdopted) {
		t.Fatalf("err = %v, want ErrFrameworkAdopted", err)
	}
	if _, err := s.GetFramework(ctx, derived.ID); err != nil {
		t.Errorf("GetFramework after a refused delete: %v, want the framework to still exist", err)
	}
}

// TestDeleteFrameworkRefusedWhenCovered proves the pre-check named in coverage.test_case_id's own
// ON DELETE RESTRICT (migrations/0001_init.sql): a test case of the framework already has a
// coverage row recorded against it, and the delete must be refused by name, not surface the
// schema's own opaque constraint failure.
func TestDeleteFrameworkRefusedWhenCovered(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	source, err := s.CreateFramework(ctx, testCatalogue("covered-delete-source", "1.0", "en"), true)
	if err != nil {
		t.Fatalf("CreateFramework: %v", err)
	}
	derived, err := s.DeriveFramework(ctx, source.ID, "covered-delete-derived", "1.0", "en")
	if err != nil {
		t.Fatalf("DeriveFramework: %v", err)
	}
	derivedCases, err := s.ListTestCases(ctx, derived.ID, "", 50)
	if err != nil {
		t.Fatalf("ListTestCases: %v", err)
	}
	if _, err := s.SetCoverage(ctx, e.ID, a.ID, derivedCases[0].ID,
		CoverageInput{Status: domain.CoverageTestedNoFinding}, nil,
	); err != nil {
		t.Fatalf("SetCoverage: %v", err)
	}

	err = s.DeleteFramework(ctx, derived.ID)
	if !errors.Is(err, ErrFrameworkCovered) {
		t.Fatalf("err = %v, want ErrFrameworkCovered", err)
	}
	if _, err := s.GetFramework(ctx, derived.ID); err != nil {
		t.Errorf("GetFramework after a refused delete: %v, want the framework to still exist", err)
	}
}

func TestDeleteFrameworkNotFound(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	err := s.DeleteFramework(ctx, "does-not-exist")
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

// TestDeriveFrameworkProducesIndependentCopy is the task's own second required proof: deriving
// produces an independent copy, docs/framework-format.md section 4's "customização é derivação."
func TestDeriveFrameworkProducesIndependentCopy(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	source, err := s.CreateFramework(ctx, testCatalogue("original", "1.0", "en"), true)
	if err != nil {
		t.Fatalf("CreateFramework: %v", err)
	}

	derived, err := s.DeriveFramework(ctx, source.ID, "original-custom", "1.0", "en")
	if err != nil {
		t.Fatalf("DeriveFramework: %v", err)
	}

	if derived.ID == source.ID {
		t.Fatal("derived framework has the same id as its source")
	}
	if derived.Family != "original-custom" {
		t.Errorf("Family = %q, want original-custom", derived.Family)
	}
	if derived.IsSeed {
		t.Error("IsSeed = true on a derived copy, want false: only the original ships as seed")
	}
	if derived.DerivedFromID == nil || *derived.DerivedFromID != source.ID {
		t.Errorf("DerivedFromID = %v, want a pointer to %q", derived.DerivedFromID, source.ID)
	}
	if derived.TestCaseCount != source.TestCaseCount {
		t.Errorf("TestCaseCount = %d, want %d (copied from source)", derived.TestCaseCount, source.TestCaseCount)
	}

	sourceCases, err := s.ListTestCases(ctx, source.ID, "", 50)
	if err != nil {
		t.Fatalf("ListTestCases(source): %v", err)
	}
	derivedCases, err := s.ListTestCases(ctx, derived.ID, "", 50)
	if err != nil {
		t.Fatalf("ListTestCases(derived): %v", err)
	}
	if len(sourceCases) != len(derivedCases) {
		t.Fatalf("derived has %d test cases, want %d", len(derivedCases), len(sourceCases))
	}
	for i := range sourceCases {
		if sourceCases[i].ID == derivedCases[i].ID {
			t.Errorf("derived test case %q shares an id with the source: not an independent copy", derivedCases[i].Code)
		}
		if sourceCases[i].Code != derivedCases[i].Code || sourceCases[i].Title != derivedCases[i].Title {
			t.Errorf("derived test case = %+v, want the same code and title as source %+v", derivedCases[i], sourceCases[i])
		}
	}

	// Editing the derived copy must never reach the source: independence proven, not assumed.
	if _, err := s.UpdateFramework(ctx, derived.ID, FrameworkUpdateInput{Name: "Customised Name"}); err != nil {
		t.Fatalf("UpdateFramework(derived): %v", err)
	}
	reloadedSource, err := s.GetFramework(ctx, source.ID)
	if err != nil {
		t.Fatalf("GetFramework(source): %v", err)
	}
	if reloadedSource.Name == "Customised Name" {
		t.Error("editing the derived copy changed the source: not an independent copy")
	}
}

// TestDeriveFrameworkWorksEvenWhenSourceIsAdopted proves deriving is not editing: a frozen source
// can still be derived from, docs/framework-format.md section 4's own framing that customisation
// never touches the original at all.
func TestDeriveFrameworkWorksEvenWhenSourceIsAdopted(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	source, err := s.CreateFramework(ctx, testCatalogue("adopted-source", "1.0", "en"), false)
	if err != nil {
		t.Fatalf("CreateFramework: %v", err)
	}
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO engagement_framework (engagement_id, framework_id, position) VALUES (?, ?, 0)`, e.ID, source.ID,
	); err != nil {
		t.Fatalf("adopt: %v", err)
	}

	derived, err := s.DeriveFramework(ctx, source.ID, "adopted-source-custom", "1.0", "en")
	if err != nil {
		t.Fatalf("DeriveFramework from an adopted source: %v", err)
	}
	if derived.DerivedFromID == nil || *derived.DerivedFromID != source.ID {
		t.Errorf("DerivedFromID = %v, want a pointer to %q", derived.DerivedFromID, source.ID)
	}
}

func TestCreateCategorySucceedsWhenNotAdopted(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	fw, err := s.CreateFramework(ctx, testCatalogue("categorizable", "1.0", "en"), false)
	if err != nil {
		t.Fatalf("CreateFramework: %v", err)
	}

	cat, err := s.CreateCategory(ctx, fw.ID, CategoryInput{Code: "CUSTOM", Name: "Custom checks"})
	if err != nil {
		t.Fatalf("CreateCategory: %v", err)
	}
	if cat.ID == "" {
		t.Fatal("CreateCategory did not assign an id")
	}
	if cat.FrameworkID != fw.ID || cat.Code != "CUSTOM" || cat.Name != "Custom checks" {
		t.Errorf("category = %+v, want it to carry frameworkID, code and name", cat)
	}
}

func TestCreateCategoryRefusedWhenAdopted(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	fw, err := s.CreateFramework(ctx, testCatalogue("frozen-categories", "1.0", "en"), false)
	if err != nil {
		t.Fatalf("CreateFramework: %v", err)
	}
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO engagement_framework (engagement_id, framework_id, position) VALUES (?, ?, 0)`, e.ID, fw.ID,
	); err != nil {
		t.Fatalf("adopt: %v", err)
	}

	_, err = s.CreateCategory(ctx, fw.ID, CategoryInput{Code: "CUSTOM", Name: "Custom checks"})
	if !errors.Is(err, ErrFrameworkAdopted) {
		t.Fatalf("err = %v, want ErrFrameworkAdopted", err)
	}
}

func TestCreateCategoryDuplicateCode(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	fw, err := s.CreateFramework(ctx, testCatalogue("dup-category", "1.0", "en"), false)
	if err != nil {
		t.Fatalf("CreateFramework: %v", err)
	}
	// CAT1 already exists in testCatalogue's own fixture.
	_, err = s.CreateCategory(ctx, fw.ID, CategoryInput{Code: "CAT1", Name: "Collides with the fixture"})
	if !errors.Is(err, ErrCategoryCodeConflict) {
		t.Fatalf("err = %v, want ErrCategoryCodeConflict", err)
	}
}

func TestUpdateCategorySucceedsWhenNotAdopted(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	fw, err := s.CreateFramework(ctx, testCatalogue("editable-category", "1.0", "en"), false)
	if err != nil {
		t.Fatalf("CreateFramework: %v", err)
	}
	cat, err := s.CreateCategory(ctx, fw.ID, CategoryInput{Code: "CUSTOM", Name: "Custom checks"})
	if err != nil {
		t.Fatalf("CreateCategory: %v", err)
	}

	updated, err := s.UpdateCategory(ctx, cat.ID, CategoryUpdateInput{Name: "Corrected name"})
	if err != nil {
		t.Fatalf("UpdateCategory: %v", err)
	}
	if updated.Name != "Corrected name" {
		t.Errorf("Name = %q, want %q", updated.Name, "Corrected name")
	}
	if updated.Code != "CUSTOM" {
		t.Errorf("Code = %q, want it unchanged (CUSTOM)", updated.Code)
	}
}

func TestUpdateCategoryRefusedWhenAdopted(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	fw, err := s.CreateFramework(ctx, testCatalogue("frozen-category-update", "1.0", "en"), false)
	if err != nil {
		t.Fatalf("CreateFramework: %v", err)
	}
	cat, err := s.CreateCategory(ctx, fw.ID, CategoryInput{Code: "CUSTOM", Name: "Custom checks"})
	if err != nil {
		t.Fatalf("CreateCategory: %v", err)
	}
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO engagement_framework (engagement_id, framework_id, position) VALUES (?, ?, 0)`, e.ID, fw.ID,
	); err != nil {
		t.Fatalf("adopt: %v", err)
	}

	_, err = s.UpdateCategory(ctx, cat.ID, CategoryUpdateInput{Name: "Should not apply"})
	if !errors.Is(err, ErrFrameworkAdopted) {
		t.Fatalf("err = %v, want ErrFrameworkAdopted", err)
	}
}

func TestUpdateCategoryNotFound(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	_, err := s.UpdateCategory(ctx, "does-not-exist", CategoryUpdateInput{Name: "x"})
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestDeleteCategorySucceedsWhenEmpty(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	fw, err := s.CreateFramework(ctx, testCatalogue("deletable-category", "1.0", "en"), false)
	if err != nil {
		t.Fatalf("CreateFramework: %v", err)
	}
	cat, err := s.CreateCategory(ctx, fw.ID, CategoryInput{Code: "EMPTY", Name: "Empty category"})
	if err != nil {
		t.Fatalf("CreateCategory: %v", err)
	}

	if err := s.DeleteCategory(ctx, cat.ID); err != nil {
		t.Fatalf("DeleteCategory: %v", err)
	}
	if _, err := getCategory(ctx, s.db, cat.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("getCategory after delete: err = %v, want ErrNotFound", err)
	}
}

// TestDeleteCategoryRefusedWithTestCases is the safety net this task exists for:
// test_case.category_id is ON DELETE CASCADE, so deleting a category with test cases in it -- even
// a deactivated one, kept specifically for its own history -- must be refused outright, never
// silently cascade.
func TestDeleteCategoryRefusedWithTestCases(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	fw, err := s.CreateFramework(ctx, testCatalogue("nonempty-category", "1.0", "en"), false)
	if err != nil {
		t.Fatalf("CreateFramework: %v", err)
	}
	existing, err := s.ListTestCases(ctx, fw.ID, "", 50)
	if err != nil {
		t.Fatalf("ListTestCases: %v", err)
	}

	err = s.DeleteCategory(ctx, existing[0].CategoryID)
	if !errors.Is(err, ErrCategoryHasTestCases) {
		t.Fatalf("err = %v, want ErrCategoryHasTestCases", err)
	}

	// The refusal must be real: the category and its test case both still exist.
	if _, err := getCategory(ctx, s.db, existing[0].CategoryID); err != nil {
		t.Errorf("getCategory after refused delete: %v", err)
	}
	afterCases, err := s.ListTestCases(ctx, fw.ID, "", 50)
	if err != nil {
		t.Fatalf("ListTestCases after refused delete: %v", err)
	}
	if len(afterCases) != len(existing) {
		t.Errorf("test case count after refused delete = %d, want %d (unchanged)", len(afterCases), len(existing))
	}
}

func TestDeleteCategoryRefusedWhenAdopted(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	fw, err := s.CreateFramework(ctx, testCatalogue("frozen-category-delete", "1.0", "en"), false)
	if err != nil {
		t.Fatalf("CreateFramework: %v", err)
	}
	cat, err := s.CreateCategory(ctx, fw.ID, CategoryInput{Code: "CUSTOM", Name: "Custom checks"})
	if err != nil {
		t.Fatalf("CreateCategory: %v", err)
	}
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO engagement_framework (engagement_id, framework_id, position) VALUES (?, ?, 0)`, e.ID, fw.ID,
	); err != nil {
		t.Fatalf("adopt: %v", err)
	}

	err = s.DeleteCategory(ctx, cat.ID)
	if !errors.Is(err, ErrFrameworkAdopted) {
		t.Fatalf("err = %v, want ErrFrameworkAdopted", err)
	}
}

func TestDeleteCategoryNotFound(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	err := s.DeleteCategory(ctx, "does-not-exist")
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestCreateTestCaseSucceedsWhenNotAdopted(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	fw, err := s.CreateFramework(ctx, testCatalogue("addable", "1.0", "en"), false)
	if err != nil {
		t.Fatalf("CreateFramework: %v", err)
	}
	existing, err := s.ListTestCases(ctx, fw.ID, "", 50)
	if err != nil {
		t.Fatalf("ListTestCases: %v", err)
	}
	categoryID := existing[0].CategoryID

	tc, err := s.CreateTestCase(ctx, fw.ID, NewTestCaseInput{
		CategoryID: categoryID, Code: "CUSTOM-1", Title: "A custom check", Description: "Checks something the source catalogue never did.",
	})
	if err != nil {
		t.Fatalf("CreateTestCase: %v", err)
	}
	if tc.ID == "" {
		t.Fatal("CreateTestCase did not assign an id")
	}
	if tc.CategoryID != categoryID || tc.CategoryName != existing[0].CategoryName {
		t.Errorf("category = %q/%q, want %q/%q", tc.CategoryID, tc.CategoryName, categoryID, existing[0].CategoryName)
	}

	all, err := s.ListTestCases(ctx, fw.ID, "", 50)
	if err != nil {
		t.Fatalf("ListTestCases after create: %v", err)
	}
	if len(all) != len(existing)+1 {
		t.Errorf("len(ListTestCases) = %d, want %d (one more than before)", len(all), len(existing)+1)
	}
}

func TestCreateTestCaseRefusedWhenAdopted(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	fw, err := s.CreateFramework(ctx, testCatalogue("frozen-test-cases", "1.0", "en"), false)
	if err != nil {
		t.Fatalf("CreateFramework: %v", err)
	}
	existing, err := s.ListTestCases(ctx, fw.ID, "", 50)
	if err != nil {
		t.Fatalf("ListTestCases: %v", err)
	}
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO engagement_framework (engagement_id, framework_id, position) VALUES (?, ?, 0)`, e.ID, fw.ID,
	); err != nil {
		t.Fatalf("adopt: %v", err)
	}

	_, err = s.CreateTestCase(ctx, fw.ID, NewTestCaseInput{CategoryID: existing[0].CategoryID, Code: "CUSTOM-1", Title: "x"})
	if !errors.Is(err, ErrFrameworkAdopted) {
		t.Fatalf("err = %v, want ErrFrameworkAdopted", err)
	}
}

func TestCreateTestCaseUnknownCategory(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	fw, err := s.CreateFramework(ctx, testCatalogue("bad-category", "1.0", "en"), false)
	if err != nil {
		t.Fatalf("CreateFramework: %v", err)
	}
	_, err = s.CreateTestCase(ctx, fw.ID, NewTestCaseInput{CategoryID: "does-not-exist", Code: "CUSTOM-1", Title: "x"})
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

// TestCreateTestCaseCategoryFromDifferentFramework proves in.CategoryID is checked against the
// framework CreateTestCase was actually called on, not just that the category exists somewhere: a
// category id borrowed from another framework must be refused exactly like one that does not exist
// at all, never silently attached to the wrong framework's own roster.
func TestCreateTestCaseCategoryFromDifferentFramework(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	fw1, err := s.CreateFramework(ctx, testCatalogue("owner", "1.0", "en"), false)
	if err != nil {
		t.Fatalf("CreateFramework fw1: %v", err)
	}
	fw2, err := s.CreateFramework(ctx, testCatalogue("borrower", "1.0", "en"), false)
	if err != nil {
		t.Fatalf("CreateFramework fw2: %v", err)
	}
	fw1Cases, err := s.ListTestCases(ctx, fw1.ID, "", 50)
	if err != nil {
		t.Fatalf("ListTestCases: %v", err)
	}

	_, err = s.CreateTestCase(ctx, fw2.ID, NewTestCaseInput{CategoryID: fw1Cases[0].CategoryID, Code: "CUSTOM-1", Title: "x"})
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestUpdateTestCaseSucceedsWhenNotAdopted(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	fw, err := s.CreateFramework(ctx, testCatalogue("editable-test-case", "1.0", "en"), false)
	if err != nil {
		t.Fatalf("CreateFramework: %v", err)
	}
	existing, err := s.ListTestCases(ctx, fw.ID, "", 50)
	if err != nil {
		t.Fatalf("ListTestCases: %v", err)
	}

	updated, err := s.UpdateTestCase(ctx, existing[0].ID, TestCaseUpdateInput{
		Title: "Corrected title", Description: "Corrected description.", IsActive: true,
	})
	if err != nil {
		t.Fatalf("UpdateTestCase: %v", err)
	}
	if updated.Title != "Corrected title" || updated.Description != "Corrected description." {
		t.Errorf("updated = %+v, want the corrected fields", updated)
	}
}

// TestUpdateTestCaseDeactivateRemovesItFromListing is the deactivation half of task 15.7: a test
// case a derived copy inherited but the consultancy does not want is turned off, not deleted, and
// ListTestCases (every caller this codebase has) stops offering it -- the same is_active filter
// that already governed a deactivated import-time test case, now reachable for the first time.
func TestUpdateTestCaseDeactivateRemovesItFromListing(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	fw, err := s.CreateFramework(ctx, testCatalogue("deactivatable", "1.0", "en"), false)
	if err != nil {
		t.Fatalf("CreateFramework: %v", err)
	}
	existing, err := s.ListTestCases(ctx, fw.ID, "", 50)
	if err != nil {
		t.Fatalf("ListTestCases: %v", err)
	}
	target := existing[0]

	updated, err := s.UpdateTestCase(ctx, target.ID, TestCaseUpdateInput{
		Title: target.Title, Description: target.Description, IsActive: false,
	})
	if err != nil {
		t.Fatalf("UpdateTestCase: %v", err)
	}
	if updated.ID != target.ID {
		t.Fatalf("updated.ID = %q, want %q", updated.ID, target.ID)
	}

	after, err := s.ListTestCases(ctx, fw.ID, "", 50)
	if err != nil {
		t.Fatalf("ListTestCases after deactivation: %v", err)
	}
	if len(after) != len(existing)-1 {
		t.Errorf("len(ListTestCases) = %d, want %d (one fewer)", len(after), len(existing)-1)
	}
	for _, tc := range after {
		if tc.ID == target.ID {
			t.Error("deactivated test case still appears in ListTestCases")
		}
	}
}

func TestUpdateTestCaseRefusedWhenAdopted(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	fw, err := s.CreateFramework(ctx, testCatalogue("frozen-update", "1.0", "en"), false)
	if err != nil {
		t.Fatalf("CreateFramework: %v", err)
	}
	existing, err := s.ListTestCases(ctx, fw.ID, "", 50)
	if err != nil {
		t.Fatalf("ListTestCases: %v", err)
	}
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO engagement_framework (engagement_id, framework_id, position) VALUES (?, ?, 0)`, e.ID, fw.ID,
	); err != nil {
		t.Fatalf("adopt: %v", err)
	}

	_, err = s.UpdateTestCase(ctx, existing[0].ID, TestCaseUpdateInput{Title: "Should not apply", IsActive: true})
	if !errors.Is(err, ErrFrameworkAdopted) {
		t.Fatalf("err = %v, want ErrFrameworkAdopted", err)
	}

	reloaded, err := getTestCase(ctx, s.db, existing[0].ID)
	if err != nil {
		t.Fatalf("getTestCase: %v", err)
	}
	if reloaded.Title == "Should not apply" {
		t.Error("the refused update was applied anyway")
	}
}

func TestUpdateTestCaseNotFound(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	_, err := s.UpdateTestCase(ctx, "does-not-exist", TestCaseUpdateInput{Title: "x", IsActive: true})
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestGetFrameworkNotFound(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	_, err := s.GetFramework(ctx, "does-not-exist")
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestListFrameworksPagination(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	first, err := s.CreateFramework(ctx, testCatalogue("list-a", "1.0", "en"), false)
	if err != nil {
		t.Fatalf("CreateFramework(a): %v", err)
	}
	second, err := s.CreateFramework(ctx, testCatalogue("list-b", "1.0", "en"), false)
	if err != nil {
		t.Fatalf("CreateFramework(b): %v", err)
	}

	page, err := s.ListFrameworks(ctx, "", 1)
	if err != nil {
		t.Fatalf("ListFrameworks: %v", err)
	}
	if len(page) != 1 || page[0].ID != first.ID {
		t.Fatalf("page = %+v, want just %q", page, first.ID)
	}

	rest, err := s.ListFrameworks(ctx, page[0].ID, 50)
	if err != nil {
		t.Fatalf("ListFrameworks (second page): %v", err)
	}
	if len(rest) != 1 || rest[0].ID != second.ID {
		t.Fatalf("rest = %+v, want just %q", rest, second.ID)
	}
}

func TestSetEngagementFrameworksAdoptsAndFreezes(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	fw, err := s.CreateFramework(ctx, testCatalogue("adopt-http", "1.0", "en"), false)
	if err != nil {
		t.Fatalf("CreateFramework: %v", err)
	}

	adopted, err := s.SetEngagementFrameworks(ctx, e.ID, []string{fw.ID})
	if err != nil {
		t.Fatalf("SetEngagementFrameworks: %v", err)
	}
	if len(adopted) != 1 || adopted[0].ID != fw.ID {
		t.Fatalf("adopted = %+v", adopted)
	}

	isAdopted, err := s.IsFrameworkAdopted(ctx, fw.ID)
	if err != nil {
		t.Fatalf("IsFrameworkAdopted: %v", err)
	}
	if !isAdopted {
		t.Error("IsFrameworkAdopted = false right after SetEngagementFrameworks adopted it")
	}
	_, updateErr := s.UpdateFramework(ctx, fw.ID, FrameworkUpdateInput{Name: "Renamed"})
	if !errors.Is(updateErr, ErrFrameworkAdopted) {
		t.Errorf("UpdateFramework after adoption: err = %v, want ErrFrameworkAdopted", updateErr)
	}
}

func TestSetEngagementFrameworksReplacesThePreviousSet(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	fw1, err := s.CreateFramework(ctx, testCatalogue("replace-a", "1.0", "en"), false)
	if err != nil {
		t.Fatalf("CreateFramework(a): %v", err)
	}
	fw2, err := s.CreateFramework(ctx, testCatalogue("replace-b", "1.0", "en"), false)
	if err != nil {
		t.Fatalf("CreateFramework(b): %v", err)
	}

	if _, err := s.SetEngagementFrameworks(ctx, e.ID, []string{fw1.ID}); err != nil {
		t.Fatalf("SetEngagementFrameworks(fw1): %v", err)
	}
	got, err := s.SetEngagementFrameworks(ctx, e.ID, []string{fw2.ID})
	if err != nil {
		t.Fatalf("SetEngagementFrameworks(fw2): %v", err)
	}
	if len(got) != 1 || got[0].ID != fw2.ID {
		t.Fatalf("got = %+v, want only fw2", got)
	}

	stillAdopted, err := s.IsFrameworkAdopted(ctx, fw1.ID)
	if err != nil {
		t.Fatalf("IsFrameworkAdopted(fw1): %v", err)
	}
	if stillAdopted {
		t.Error("IsFrameworkAdopted(fw1) = true, want false: no engagement adopts it anymore")
	}
}

func TestSetEngagementFrameworksUnknownFramework(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)

	_, err := s.SetEngagementFrameworks(ctx, e.ID, []string{"does-not-exist"})
	if !errors.Is(err, ErrUnknownFramework) {
		t.Fatalf("err = %v, want ErrUnknownFramework", err)
	}
}

func TestSetEngagementFrameworksUnknownEngagement(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	fw, err := s.CreateFramework(ctx, testCatalogue("orphan", "1.0", "en"), false)
	if err != nil {
		t.Fatalf("CreateFramework: %v", err)
	}

	_, err = s.SetEngagementFrameworks(ctx, "does-not-exist", []string{fw.ID})
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestExportFrameworkRoundTripsThroughImport(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	cat := testCatalogue("export-family", "2.0", "pt-BR")
	fw, err := s.CreateFramework(ctx, cat, false)
	if err != nil {
		t.Fatalf("CreateFramework: %v", err)
	}

	data, err := s.ExportFramework(ctx, fw.ID)
	if err != nil {
		t.Fatalf("ExportFramework: %v", err)
	}

	reimported, err := framework.Import(data)
	if err != nil {
		t.Fatalf("framework.Import(exported data): %v", err)
	}
	if reimported.Family != cat.Family || reimported.Version != cat.Version || reimported.Locale != cat.Locale {
		t.Errorf("identity = %+v, want %s/%s/%s", reimported, cat.Family, cat.Version, cat.Locale)
	}
	if len(reimported.Categories) != len(cat.Categories) {
		t.Fatalf("categories = %+v, want %d", reimported.Categories, len(cat.Categories))
	}
}

func TestExportFrameworkNotFound(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	if _, err := s.ExportFramework(ctx, "does-not-exist"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}
