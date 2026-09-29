// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"testing"

	"github.com/mentesan/peart/internal/domain"
)

func TestCreateLibraryItem(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)

	item, err := s.CreateLibraryItem(ctx, LibraryItemInput{
		Title: "Reflected XSS", Severity: domain.SeverityHigh,
		ExecutiveSummary: "summary v1", TechnicalDescription: "technical v1",
		ReferencesNote: "https://owasp.org/www-community/attacks/xss/",
		Tags:           []string{"web", "xss"},
		Mappings:       []domain.FindingMapping{{Taxonomy: "cwe", Code: "CWE-79", Label: "Cross-site Scripting"}},
	}, nil)
	if err != nil {
		t.Fatalf("CreateLibraryItem: %v", err)
	}
	if item.ID == "" || item.Class != domain.FindingClassVulnerability {
		t.Fatalf("got = %+v, want class defaulted to vulnerability", item)
	}
	if item.ReferencesNote != "https://owasp.org/www-community/attacks/xss/" {
		t.Errorf("ReferencesNote = %q, want it round-tripped", item.ReferencesNote)
	}
	if item.Version != 1 || item.UsageCount != 0 || !item.IsActive {
		t.Fatalf("got = %+v, want a fresh item: version 1, usage_count 0, active", item)
	}
	if len(item.Tags) != 2 || len(item.Mappings) != 1 {
		t.Fatalf("got = %+v", item)
	}
}

func TestUpdateLibraryItemBumpsVersion(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	created, err := s.CreateLibraryItem(ctx, LibraryItemInput{Title: "Draft", Severity: domain.SeverityLow}, nil)
	if err != nil {
		t.Fatalf("CreateLibraryItem: %v", err)
	}

	isActive := true
	updated, err := s.UpdateLibraryItem(ctx, created.ID, LibraryItemInput{
		Title: "Final", Severity: domain.SeverityMedium, IsActive: &isActive,
		Tags: []string{"updated"},
	})
	if err != nil {
		t.Fatalf("UpdateLibraryItem: %v", err)
	}
	if updated.Version != 2 {
		t.Fatalf("Version = %d, want 2", updated.Version)
	}
	if updated.Title != "Final" || updated.Severity != domain.SeverityMedium {
		t.Fatalf("got = %+v", updated)
	}
	if len(updated.Tags) != 1 || updated.Tags[0] != "updated" {
		t.Fatalf("Tags = %+v, want the old tag set replaced", updated.Tags)
	}
}

// TestUpdateLibraryItemLeavesIsActiveUnchangedWhenOmitted guards the COALESCE in
// UpdateLibraryItem's own UPDATE statement: since POST and PATCH share one LibraryItemInput shape,
// a caller who omits is_active (IsActive: nil) must never silently retire an active item, the way
// a plain bool field's zero value would.
func TestUpdateLibraryItemLeavesIsActiveUnchangedWhenOmitted(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	created, err := s.CreateLibraryItem(ctx, LibraryItemInput{Title: "Draft", Severity: domain.SeverityLow}, nil)
	if err != nil {
		t.Fatalf("CreateLibraryItem: %v", err)
	}
	if !created.IsActive {
		t.Fatalf("newly created item IsActive = false, want true")
	}

	updated, err := s.UpdateLibraryItem(ctx, created.ID, LibraryItemInput{
		Title: "Still draft", Severity: domain.SeverityLow,
	})
	if err != nil {
		t.Fatalf("UpdateLibraryItem: %v", err)
	}
	if !updated.IsActive {
		t.Fatal("IsActive = false after an update that omitted it, want it left unchanged at true")
	}
}

func TestUpdateLibraryItemNotFound(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	in := LibraryItemInput{Title: "x", Severity: domain.SeverityLow}
	if _, err := s.UpdateLibraryItem(ctx, "does-not-exist", in); err == nil {
		t.Fatal("err = nil, want an error for an unknown item")
	}
}

// TestUpdateLibraryItemDoesNotAffectExistingFindings is docs/prd.md section 9's own acceptance
// criterion, exercised through the real CRUD path this task adds rather than the raw SQL
// TestCreateFindingFromLibraryItemIsIndependentOfLaterEdits (finding_test.go) already used before
// UpdateLibraryItem existed.
func TestUpdateLibraryItemDoesNotAffectExistingFindings(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)

	item, err := s.CreateLibraryItem(ctx, LibraryItemInput{
		Title: "Reflected XSS", Severity: domain.SeverityHigh, TechnicalDescription: "technical v1",
	}, nil)
	if err != nil {
		t.Fatalf("CreateLibraryItem: %v", err)
	}
	f, err := s.CreateFindingFromLibraryItem(ctx, e.ID, a.ID, item.ID, nil)
	if err != nil {
		t.Fatalf("CreateFindingFromLibraryItem: %v", err)
	}

	if _, err := s.UpdateLibraryItem(ctx, item.ID, LibraryItemInput{
		Title: "Stored XSS", Severity: domain.SeverityHigh, TechnicalDescription: "technical v2",
	}); err != nil {
		t.Fatalf("UpdateLibraryItem: %v", err)
	}

	reloaded, err := s.GetFinding(ctx, e.ID, f.ID)
	if err != nil {
		t.Fatalf("GetFinding: %v", err)
	}
	if reloaded.Title != "Reflected XSS" || reloaded.TechnicalDescription != "technical v1" {
		t.Fatalf("finding changed after the library item was updated: %+v", reloaded)
	}
}

// TestDeleteLibraryItem proves the CASCADE half of task LIBRARY-ITEM-DELETE's own schema guarantee
// (migrations/0001): deleting the item removes it, and its own tags and mappings go with it --
// library_item_tag.item_id and library_item_mapping.item_id are both ON DELETE CASCADE.
func TestDeleteLibraryItem(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	item, err := s.CreateLibraryItem(ctx, LibraryItemInput{
		Title: "Reflected XSS", Severity: domain.SeverityHigh,
		Tags:     []string{"web", "xss"},
		Mappings: []domain.FindingMapping{{Taxonomy: "cwe", Code: "CWE-79", Label: "Cross-site Scripting"}},
	}, nil)
	if err != nil {
		t.Fatalf("CreateLibraryItem: %v", err)
	}

	if err := s.DeleteLibraryItem(ctx, item.ID); err != nil {
		t.Fatalf("DeleteLibraryItem: %v", err)
	}

	var itemCount, tagCount, mappingCount int
	if err := s.db.QueryRowContext(
		ctx, `SELECT count(*) FROM library_item WHERE id = ?`, item.ID,
	).Scan(&itemCount); err != nil {
		t.Fatalf("count library_item: %v", err)
	}
	if itemCount != 0 {
		t.Errorf("library_item count = %d, want 0", itemCount)
	}
	if err := s.db.QueryRowContext(
		ctx, `SELECT count(*) FROM library_item_tag WHERE item_id = ?`, item.ID,
	).Scan(&tagCount); err != nil {
		t.Fatalf("count library_item_tag: %v", err)
	}
	if tagCount != 0 {
		t.Errorf("library_item_tag count = %d, want 0 (cascade)", tagCount)
	}
	if err := s.db.QueryRowContext(
		ctx, `SELECT count(*) FROM library_item_mapping WHERE item_id = ?`, item.ID,
	).Scan(&mappingCount); err != nil {
		t.Fatalf("count library_item_mapping: %v", err)
	}
	if mappingCount != 0 {
		t.Errorf("library_item_mapping count = %d, want 0 (cascade)", mappingCount)
	}
}

// TestDeleteLibraryItemSetsFindingLibraryItemIDNull proves the SET NULL half: a finding already
// created from the item survives the item's own deletion, content unchanged, only losing the
// provenance pointer -- exactly the ticket's own "achado que veio dele apenas perde o link... o
// achado não quebra."
func TestDeleteLibraryItemSetsFindingLibraryItemIDNull(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)

	item, err := s.CreateLibraryItem(ctx, LibraryItemInput{
		Title: "Reflected XSS", Severity: domain.SeverityHigh, TechnicalDescription: "technical v1",
	}, nil)
	if err != nil {
		t.Fatalf("CreateLibraryItem: %v", err)
	}
	f, err := s.CreateFindingFromLibraryItem(ctx, e.ID, a.ID, item.ID, nil)
	if err != nil {
		t.Fatalf("CreateFindingFromLibraryItem: %v", err)
	}
	if f.LibraryItemID == nil || *f.LibraryItemID != item.ID {
		t.Fatalf("finding's own LibraryItemID = %v, want %q before the item is deleted", f.LibraryItemID, item.ID)
	}

	if err := s.DeleteLibraryItem(ctx, item.ID); err != nil {
		t.Fatalf("DeleteLibraryItem: %v", err)
	}

	reloaded, err := s.GetFinding(ctx, e.ID, f.ID)
	if err != nil {
		t.Fatalf("GetFinding: %v, want the finding to survive the library item's own deletion", err)
	}
	if reloaded.LibraryItemID != nil {
		t.Errorf(
			"LibraryItemID = %q after the source item was deleted, want nil (ON DELETE SET NULL)",
			*reloaded.LibraryItemID,
		)
	}
	if reloaded.Title != "Reflected XSS" || reloaded.TechnicalDescription != "technical v1" {
		t.Errorf("finding's own content changed after its source library item was deleted: %+v", reloaded)
	}
}

func TestDeleteLibraryItemNotFound(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	if err := s.DeleteLibraryItem(ctx, "does-not-exist"); err == nil {
		t.Fatal("err = nil, want an error for an unknown item")
	}
}

func TestListLibraryItemsFiltersByQuery(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	mustCreateLibraryItem(t, s, "SQL Injection", "text about databases", nil)
	mustCreateLibraryItem(t, s, "Reflected XSS", "text about scripts", nil)

	got, err := s.ListLibraryItems(ctx, LibraryItemFilter{Query: "Injection"}, "", 50)
	if err != nil {
		t.Fatalf("ListLibraryItems: %v", err)
	}
	if len(got) != 1 || got[0].Title != "SQL Injection" {
		t.Fatalf("got = %+v", got)
	}
}

// TestListLibraryItemsFiltersByQueryMatchingReferencesNote proves the free-text search
// (docs/prd.md section 9: "pesquisáveis por título, texto...") actually covers references_note too,
// not just the content fields that existed before it -- the new OR clause in ListLibraryItems' own
// query, not something a search against any other field would already exercise.
func TestListLibraryItemsFiltersByQueryMatchingReferencesNote(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	if _, err := s.CreateLibraryItem(ctx, LibraryItemInput{
		Title: "SQL Injection", Severity: domain.SeverityLow,
		ReferencesNote: "https://owasp.org/www-community/attacks/SQL_Injection",
	}, nil); err != nil {
		t.Fatalf("CreateLibraryItem: %v", err)
	}
	if _, err := s.CreateLibraryItem(ctx, LibraryItemInput{
		Title: "Reflected XSS", Severity: domain.SeverityLow,
	}, nil); err != nil {
		t.Fatalf("CreateLibraryItem: %v", err)
	}

	got, err := s.ListLibraryItems(ctx, LibraryItemFilter{Query: "owasp.org"}, "", 50)
	if err != nil {
		t.Fatalf("ListLibraryItems: %v", err)
	}
	if len(got) != 1 || got[0].Title != "SQL Injection" {
		t.Fatalf("got = %+v, want the free-text search to match references_note too", got)
	}
}

func TestListLibraryItemsFiltersByMappingCode(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	mustCreateLibraryItem(t, s, "SQL Injection", "", []domain.FindingMapping{{Taxonomy: "cwe", Code: "CWE-89"}})
	mustCreateLibraryItem(t, s, "Reflected XSS", "", []domain.FindingMapping{{Taxonomy: "cwe", Code: "CWE-79"}})

	got, err := s.ListLibraryItems(ctx, LibraryItemFilter{Query: "CWE-89"}, "", 50)
	if err != nil {
		t.Fatalf("ListLibraryItems: %v", err)
	}
	if len(got) != 1 || got[0].Title != "SQL Injection" {
		t.Fatalf("got = %+v, want the item whose mapping code matches", got)
	}
}

func TestListLibraryItemsFiltersByTag(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	if _, err := s.CreateLibraryItem(ctx, LibraryItemInput{
		Title: "A", Severity: domain.SeverityLow, Tags: []string{"web"},
	}, nil); err != nil {
		t.Fatalf("CreateLibraryItem: %v", err)
	}
	if _, err := s.CreateLibraryItem(ctx, LibraryItemInput{
		Title: "B", Severity: domain.SeverityLow, Tags: []string{"mobile"},
	}, nil); err != nil {
		t.Fatalf("CreateLibraryItem: %v", err)
	}

	got, err := s.ListLibraryItems(ctx, LibraryItemFilter{Tag: "mobile"}, "", 50)
	if err != nil {
		t.Fatalf("ListLibraryItems: %v", err)
	}
	if len(got) != 1 || got[0].Title != "B" {
		t.Fatalf("got = %+v", got)
	}
}

func TestListLibraryItemsExcludesInactive(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	item, err := s.CreateLibraryItem(ctx, LibraryItemInput{Title: "Retired", Severity: domain.SeverityLow}, nil)
	if err != nil {
		t.Fatalf("CreateLibraryItem: %v", err)
	}
	isInactive := false
	if _, err := s.UpdateLibraryItem(ctx, item.ID, LibraryItemInput{
		Title: "Retired", Severity: domain.SeverityLow, IsActive: &isInactive,
	}); err != nil {
		t.Fatalf("UpdateLibraryItem: %v", err)
	}

	got, err := s.ListLibraryItems(ctx, LibraryItemFilter{}, "", 50)
	if err != nil {
		t.Fatalf("ListLibraryItems: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("got = %+v, want a retired item excluded from search", got)
	}
}

func TestListLibraryItemsPagination(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	for i := 0; i < 3; i++ {
		mustCreateLibraryItem(t, s, "Item", "", nil)
	}

	first, err := s.ListLibraryItems(ctx, LibraryItemFilter{}, "", 2)
	if err != nil {
		t.Fatalf("ListLibraryItems: %v", err)
	}
	if len(first) != 2 {
		t.Fatalf("got %d items, want 2", len(first))
	}
	second, err := s.ListLibraryItems(ctx, LibraryItemFilter{}, first[len(first)-1].ID, 2)
	if err != nil {
		t.Fatalf("ListLibraryItems (second page): %v", err)
	}
	if len(second) != 1 {
		t.Fatalf("got %d items on the second page, want 1", len(second))
	}
	if second[0].ID == first[0].ID || second[0].ID == first[1].ID {
		t.Fatalf("second page repeats a row from the first: %+v / %+v", first, second)
	}
}

func mustCreateLibraryItem(
	t *testing.T, s *Store, title, technicalDescription string, mappings []domain.FindingMapping,
) LibraryItem {
	t.Helper()
	item, err := s.CreateLibraryItem(context.Background(), LibraryItemInput{
		Title: title, Severity: domain.SeverityLow, TechnicalDescription: technicalDescription, Mappings: mappings,
	}, nil)
	if err != nil {
		t.Fatalf("CreateLibraryItem: %v", err)
	}
	return item
}
