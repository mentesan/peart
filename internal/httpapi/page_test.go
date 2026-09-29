// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"

	"github.com/mentesan/peart/internal/store"
)

func TestParseLimitDefaultsWhenEmptyOrUnparseable(t *testing.T) {
	for _, raw := range []string{"", "not-a-number", "  "} {
		if got := ParseLimit(raw); got != DefaultLimit {
			t.Errorf("ParseLimit(%q) = %d, want %d", raw, got, DefaultLimit)
		}
	}
}

func TestParseLimitClampsToRange(t *testing.T) {
	cases := map[string]int{
		"0":    MinLimit,
		"-5":   MinLimit,
		"1":    1,
		"200":  200,
		"201":  MaxLimit,
		"9999": MaxLimit,
	}
	for raw, want := range cases {
		if got := ParseLimit(raw); got != want {
			t.Errorf("ParseLimit(%q) = %d, want %d", raw, got, want)
		}
	}
}

func TestEncodeDecodeCursorRoundTrips(t *testing.T) {
	id := "01ARZ3NDEKTSV4RRFFQ69G5FAV"
	decoded, err := DecodeCursor(EncodeCursor(id))
	if err != nil {
		t.Fatalf("DecodeCursor: %v", err)
	}
	if decoded != id {
		t.Fatalf("decoded = %q, want %q", decoded, id)
	}
}

func TestDecodeCursorEmptyMeansFirstPage(t *testing.T) {
	id, err := DecodeCursor("")
	if err != nil {
		t.Fatalf("DecodeCursor(\"\"): %v", err)
	}
	if id != "" {
		t.Fatalf("id = %q, want empty string", id)
	}
}

func TestDecodeCursorRejectsGarbage(t *testing.T) {
	cases := []string{
		"not valid base64!!",
		EncodeCursor("too-short"),
		EncodeCursor("this-id-is-definitely-not-twenty-six-chars-long"),
	}
	for _, c := range cases {
		if _, err := DecodeCursor(c); !errors.Is(err, ErrInvalidCursor) {
			t.Errorf("DecodeCursor(%q): err = %v, want ErrInvalidCursor", c, err)
		}
	}
}

// TestDecodeCursorRejectsClientConstructedValue is the property api/openapi.yaml states in words --
// "Opaque. Do not attempt to decode or construct one" -- checked directly: a cursor a client built
// by hand, guessing at the format, is refused rather than silently accepted as if it had come from
// EncodeCursor.
func TestDecodeCursorRejectsClientConstructedValue(t *testing.T) {
	handCrafted := "eyJpZCI6IjEyMyJ9" // base64 of {"id":"123"}, a plausible guess at a cursor shape
	if _, err := DecodeCursor(handCrafted); !errors.Is(err, ErrInvalidCursor) {
		t.Fatalf("DecodeCursor accepted a hand-constructed cursor, err = %v, want ErrInvalidCursor", err)
	}
}

func TestPaginateReturnsNilCursorWhenNoExtraRow(t *testing.T) {
	rows := []string{"a", "b"}
	page, next := Paginate(rows, 5, func(s string) string { return s })
	if len(page) != 2 || next != nil {
		t.Fatalf("page = %v, next = %v, want all rows and a nil cursor", page, next)
	}
}

func TestPaginateTrimsExtraRowAndReturnsCursorForLastIncluded(t *testing.T) {
	rows := []string{"01ARZ3NDEKTSV4RRFFQ69G5FAA", "01ARZ3NDEKTSV4RRFFQ69G5FAB", "01ARZ3NDEKTSV4RRFFQ69G5FAC"}
	page, next := Paginate(rows, 2, func(s string) string { return s })

	if len(page) != 2 || page[0] != rows[0] || page[1] != rows[1] {
		t.Fatalf("page = %v, want the first 2 rows only", page)
	}
	if next == nil {
		t.Fatal("next cursor is nil, want a cursor for the next page")
	}
	decoded, err := DecodeCursor(*next)
	if err != nil {
		t.Fatalf("DecodeCursor(*next): %v", err)
	}
	if decoded != rows[1] {
		t.Fatalf("cursor names %q, want the last row actually included, %q", decoded, rows[1])
	}
}

// ---------------------------------------------------------------------------------------------
// The property that matters, against a real SQLite table
// ---------------------------------------------------------------------------------------------

func openScratchItemsTable(t *testing.T) *sql.DB {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "page.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("close: %v", err)
		}
	})
	if _, err := db.ExecContext(context.Background(), `CREATE TABLE items (id TEXT PRIMARY KEY)`); err != nil {
		t.Fatalf("create scratch table: %v", err)
	}
	return db
}

func insertItem(t *testing.T, db *sql.DB, id string) {
	t.Helper()
	if _, err := db.ExecContext(context.Background(), `INSERT INTO items (id) VALUES (?)`, id); err != nil {
		t.Fatalf("insert %s: %v", id, err)
	}
}

// fetchPage runs the real keyset query a store list method would: id strictly greater than after
// (DecodeCursor's output), ordered ascending, LIMIT limit+1 -- exactly the shape Paginate expects.
func fetchPage(t *testing.T, db *sql.DB, after string, limit int) []string {
	t.Helper()
	rows, err := db.QueryContext(context.Background(),
		`SELECT id FROM items WHERE id > ? ORDER BY id LIMIT ?`, after, limit+1)
	if err != nil {
		t.Fatalf("query: %v", err)
	}
	defer func() { _ = rows.Close() }()

	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatalf("scan: %v", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("rows: %v", err)
	}
	return ids
}

func identity(s string) string { return s }

// TestInsertBetweenPagesNeverDuplicatesOrDropsAnItem is the property the task names directly: a
// row inserted after one page has already been fetched, and before the next one is, must not make
// any of the original rows appear twice or vanish from the full traversal. It runs the real keyset
// query against a real SQLite table -- id > cursor, LIMIT limit+1 -- the shape every future list
// handler in internal/store will use, not a simulation of the idea.
//
// This is exactly the failure mode OFFSET-based pagination has and keyset pagination does not: an
// insert ahead of an OFFSET window shifts every row after it by one position, so the row that used
// to sit at the next page's starting offset either gets skipped (it moved back into the page
// already returned) or returned twice (it moved forward into the next page's window too). Ordering
// by id and asking for "greater than the last id seen" makes that shift irrelevant: the boundary is
// a value, not a position.
func TestInsertBetweenPagesNeverDuplicatesOrDropsAnItem(t *testing.T) {
	db := openScratchItemsTable(t)
	// Spaced two Crockford digits apart so a properly 26-character-shaped id can be inserted
	// strictly between two of them later, rather than needing extra length to fit in the gap.
	original := []string{
		"01ARZ3NDEKTSV4RRFFQ69G5FA0",
		"01ARZ3NDEKTSV4RRFFQ69G5FA2",
		"01ARZ3NDEKTSV4RRFFQ69G5FA4",
		"01ARZ3NDEKTSV4RRFFQ69G5FA6",
		"01ARZ3NDEKTSV4RRFFQ69G5FA8",
	}
	for _, id := range original {
		insertItem(t, db, id)
	}

	const limit = 2
	seen := map[string]int{}
	var pages [][]string

	// Page 1.
	rows := fetchPage(t, db, "", limit)
	page, next := Paginate(rows, limit, identity)
	pages = append(pages, page)
	for _, id := range page {
		seen[id]++
	}
	if next == nil {
		t.Fatal("no next cursor after page 1, want one: there are 5 rows and a limit of 2")
	}
	cursor, err := DecodeCursor(*next)
	if err != nil {
		t.Fatalf("DecodeCursor: %v", err)
	}

	// Insert a row that sorts strictly between the last row page 1 returned and the first row page
	// 2 will return: exactly "a record inserted between two pages." Same 26-character ULID shape
	// as every other row, not a special case.
	const inserted = "01ARZ3NDEKTSV4RRFFQ69G5FA3"
	insertItem(t, db, inserted)

	// Page 2.
	rows = fetchPage(t, db, cursor, limit)
	page, next = Paginate(rows, limit, identity)
	pages = append(pages, page)
	for _, id := range page {
		seen[id]++
	}
	if next == nil {
		t.Fatal("no next cursor after page 2, want one: two original rows plus the inserted one remain")
	}
	cursor, err = DecodeCursor(*next)
	if err != nil {
		t.Fatalf("DecodeCursor: %v", err)
	}

	// Page 3: walk until exhausted.
	for next != nil {
		rows = fetchPage(t, db, cursor, limit)
		page, next = Paginate(rows, limit, identity)
		pages = append(pages, page)
		for _, id := range page {
			seen[id]++
		}
		if next != nil {
			cursor, err = DecodeCursor(*next)
			if err != nil {
				t.Fatalf("DecodeCursor: %v", err)
			}
		}
	}

	// Every original row appears in exactly one page.
	for _, id := range original {
		if seen[id] != 1 {
			t.Errorf("original row %s appeared %d times across the full traversal, want exactly 1 (pages: %v)", id, seen[id], pages)
		}
	}
	// The row inserted between pages appears at most once too -- it must not, itself, get
	// duplicated by whatever page boundary it happened to land near.
	if seen[inserted] > 1 {
		t.Errorf("inserted row appeared %d times, want at most 1 (pages: %v)", seen[inserted], pages)
	}
}
