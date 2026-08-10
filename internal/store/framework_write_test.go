package store

import (
	"context"
	"errors"
	"testing"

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

func TestGetFrameworkNotFound(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	_, err := s.GetFramework(ctx, "does-not-exist")
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}
