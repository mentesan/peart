// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"testing"
	"time"
)

func TestListEngagementFrameworksReturnsOnlyAdopted(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)

	insertRawFramework(t, s, "fw1")
	insertRawCategory(t, s, "cat1", "fw1")
	insertRawTestCase(t, s, "tc1", "fw1", "cat1", true)
	insertRawTestCase(t, s, "tc2", "fw1", "cat1", true)
	// An inactive test case must not count toward TestCaseCount.
	insertRawTestCase(t, s, "tc3", "fw1", "cat1", false)

	before, err := s.ListEngagementFrameworks(ctx, e.ID)
	if err != nil {
		t.Fatalf("ListEngagementFrameworks before adoption: %v", err)
	}
	if len(before) != 0 {
		t.Fatalf("ListEngagementFrameworks before adoption = %+v, want none: nothing has adopted fw1 yet", before)
	}

	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO engagement_framework (engagement_id, framework_id, position) VALUES (?, 'fw1', 0)`, e.ID,
	); err != nil {
		t.Fatalf("adopt fw1: %v", err)
	}

	after, err := s.ListEngagementFrameworks(ctx, e.ID)
	if err != nil {
		t.Fatalf("ListEngagementFrameworks after adoption: %v", err)
	}
	if len(after) != 1 {
		t.Fatalf("ListEngagementFrameworks after adoption = %+v, want exactly fw1", after)
	}
	if after[0].ID != "fw1" {
		t.Errorf("ID = %q, want fw1", after[0].ID)
	}
	if after[0].TestCaseCount != 2 {
		t.Errorf("TestCaseCount = %d, want 2 (the inactive test case must not count)", after[0].TestCaseCount)
	}
	if after[0].Locale != "en" {
		t.Errorf("Locale = %q, want %q (the column's own DEFAULT, migration 0002)", after[0].Locale, "en")
	}
}

// TestListFrameworksIncludesFamilyLocaleAndDerivedFromID guards a real regression: ListFrameworks
// and ListEngagementFrameworks's own SELECT once omitted family, locale and derived_from_id
// entirely, silently returning zero values for every row -- found while building task 14.7's own
// derive form, which pre-fills version and locale from exactly this response and, empty, tripped
// the form's own required-field validation with no visible error at all. GetFramework already
// selected all three; this is the same three columns, on the two list queries that did not.
func TestListFrameworksIncludesFamilyLocaleAndDerivedFromID(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)

	source, err := s.CreateFramework(ctx, testCatalogue("source-family", "1.0", "pt-BR"), false)
	if err != nil {
		t.Fatalf("CreateFramework: %v", err)
	}
	derived, err := s.DeriveFramework(ctx, source.ID, "derived-family", "1.0", "pt-BR")
	if err != nil {
		t.Fatalf("DeriveFramework: %v", err)
	}

	listed, err := s.ListFrameworks(ctx, "", 10)
	if err != nil {
		t.Fatalf("ListFrameworks: %v", err)
	}
	byID := make(map[string]Framework, len(listed))
	for _, f := range listed {
		byID[f.ID] = f
	}

	gotSource, ok := byID[source.ID]
	if !ok {
		t.Fatalf("ListFrameworks does not include the source framework: %+v", listed)
	}
	if gotSource.Family != "source-family" || gotSource.Locale != "pt-BR" {
		t.Errorf("source Family/Locale = %q/%q, want %q/%q", gotSource.Family, gotSource.Locale, "source-family", "pt-BR")
	}
	if gotSource.DerivedFromID != nil {
		t.Errorf("source DerivedFromID = %v, want nil", gotSource.DerivedFromID)
	}

	gotDerived, ok := byID[derived.ID]
	if !ok {
		t.Fatalf("ListFrameworks does not include the derived framework: %+v", listed)
	}
	if gotDerived.Family != "derived-family" || gotDerived.Locale != "pt-BR" {
		t.Errorf("derived Family/Locale = %q/%q, want %q/%q", gotDerived.Family, gotDerived.Locale, "derived-family", "pt-BR")
	}
	if gotDerived.DerivedFromID == nil || *gotDerived.DerivedFromID != source.ID {
		t.Errorf("derived DerivedFromID = %v, want %q", gotDerived.DerivedFromID, source.ID)
	}

	if _, err := s.SetEngagementFrameworks(ctx, e.ID, []string{source.ID}); err != nil {
		t.Fatalf("SetEngagementFrameworks: %v", err)
	}
	adopted, err := s.ListEngagementFrameworks(ctx, e.ID)
	if err != nil {
		t.Fatalf("ListEngagementFrameworks: %v", err)
	}
	if len(adopted) != 1 || adopted[0].Family != "source-family" || adopted[0].Locale != "pt-BR" {
		t.Errorf("ListEngagementFrameworks = %+v, want one row with Family=source-family Locale=pt-BR", adopted)
	}
}

func TestListTestCasesExcludesInactiveAndDenormalisesCategoryName(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)

	insertRawFramework(t, s, "fw1")
	insertRawCategory(t, s, "cat1", "fw1")
	insertRawTestCase(t, s, "tc1", "fw1", "cat1", true)
	insertRawTestCase(t, s, "tc2", "fw1", "cat1", false)

	cases, err := s.ListTestCases(ctx, "fw1", "", 50)
	if err != nil {
		t.Fatalf("ListTestCases: %v", err)
	}
	if len(cases) != 1 {
		t.Fatalf("ListTestCases = %+v, want only the active test case", cases)
	}
	if cases[0].ID != "tc1" {
		t.Errorf("ID = %q, want tc1", cases[0].ID)
	}
	// insertRawCategory names a category's own id as its name too, so this is directly comparable.
	if cases[0].CategoryName != "cat1" {
		t.Errorf("CategoryName = %q, want cat1", cases[0].CategoryName)
	}
}

// TestListTestCasesIncludingInactiveReturnsBoth is the reactivation feature's own required proof:
// a deactivated test case (UpdateTestCase, task 15.7) is invisible to ListTestCases forever after,
// so reactivating it needs a way to see it again in the first place -- this is that way.
func TestListTestCasesIncludingInactiveReturnsBoth(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)

	insertRawFramework(t, s, "fw1")
	insertRawCategory(t, s, "cat1", "fw1")
	insertRawTestCase(t, s, "tc1", "fw1", "cat1", true)
	insertRawTestCase(t, s, "tc2", "fw1", "cat1", false)

	cases, err := s.ListTestCasesIncludingInactive(ctx, "fw1", "", 50)
	if err != nil {
		t.Fatalf("ListTestCasesIncludingInactive: %v", err)
	}
	if len(cases) != 2 {
		t.Fatalf("ListTestCasesIncludingInactive = %+v, want both test cases", cases)
	}
	byID := map[string]TestCase{}
	for _, tc := range cases {
		byID[tc.ID] = tc
	}
	if !byID["tc1"].IsActive {
		t.Error("tc1.IsActive = false, want true")
	}
	if byID["tc2"].IsActive {
		t.Error("tc2.IsActive = true, want false")
	}
}

func TestListTestCasesPaginatesByID(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)

	_, testCaseIDs := mustSetUpCategory(t, s, 3)

	firstPage, err := s.ListTestCases(ctx, "fw1", "", 2)
	if err != nil {
		t.Fatalf("ListTestCases first page: %v", err)
	}
	if len(firstPage) != 2 {
		t.Fatalf("first page = %+v, want 2 rows", firstPage)
	}

	secondPage, err := s.ListTestCases(ctx, "fw1", firstPage[len(firstPage)-1].ID, 2)
	if err != nil {
		t.Fatalf("ListTestCases second page: %v", err)
	}
	if len(secondPage) != 1 {
		t.Fatalf("second page = %+v, want the one remaining row", secondPage)
	}

	seen := map[string]bool{}
	for _, tc := range append(firstPage, secondPage...) {
		seen[tc.ID] = true
	}
	for _, id := range testCaseIDs {
		if !seen[id] {
			t.Errorf("test case %s never appeared across both pages", id)
		}
	}
}

func TestListTestCasesOnlyThisFramework(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)

	insertRawFramework(t, s, "fw1")
	insertRawCategory(t, s, "cat1", "fw1")
	insertRawTestCase(t, s, "tc1", "fw1", "cat1", true)

	now := formatTime(time.Now().UTC())
	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO framework (id, slug, name, family, created_at, updated_at)
		VALUES ('fw2', 'fw2', 'fw2', 'fw2', ?, ?)`, now, now,
	); err != nil {
		t.Fatalf("insert raw framework fw2: %v", err)
	}
	insertRawCategory(t, s, "cat2", "fw2")
	insertRawTestCase(t, s, "tc2", "fw2", "cat2", true)

	cases, err := s.ListTestCases(ctx, "fw1", "", 50)
	if err != nil {
		t.Fatalf("ListTestCases: %v", err)
	}
	if len(cases) != 1 || cases[0].ID != "tc1" {
		t.Fatalf("ListTestCases(fw1) = %+v, want just tc1", cases)
	}
}
