// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Page[T] is api/openapi.yaml's Page envelope: a page of items plus the opaque cursor for the
// next one. NextCursor is nil, which encoding/json renders as an absent field, when there is no
// further page -- the schema treats "absent" and "null" as equivalent, so this package never
// bothers distinguishing them.
type Page[T any] struct {
	Items      []T     `json:"items"`
	NextCursor *string `json:"next_cursor,omitempty"`
}

// NewPage builds the Page a list handler returns, from rows a keyset query already fetched with
// LIMIT limit+1: see Paginate for what that shape requires.
func NewPage[T any](rows []T, limit int, idOf func(T) string) Page[T] {
	items, next := Paginate(rows, limit, idOf)
	return Page[T]{Items: items, NextCursor: next}
}

// DefaultLimit and MaxLimit match api/openapi.yaml's Limit query parameter: 1 to 200, default 50.
const (
	DefaultLimit = 50
	MinLimit     = 1
	MaxLimit     = 200
)

// ParseLimit parses the "limit" query parameter. An empty or unparseable value returns
// DefaultLimit; a value outside [MinLimit, MaxLimit] is clamped into range rather than rejected --
// an out-of-range limit is a client asking for "as many as you'll give me," not a request this
// package has a reason to refuse outright.
func ParseLimit(raw string) int {
	if raw == "" {
		return DefaultLimit
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return DefaultLimit
	}
	if n < MinLimit {
		return MinLimit
	}
	if n > MaxLimit {
		return MaxLimit
	}
	return n
}

// ErrInvalidCursor means a cursor string did not decode to a well-formed identifier.
// api/openapi.yaml: "Opaque. Do not attempt to decode or construct one" -- a cursor that fails this
// check is refused outright, not silently treated as the first page, so a client seeing this error
// learns their cursor is wrong instead of getting a page that quietly starts over.
var ErrInvalidCursor = errors.New("httpapi: invalid cursor")

// EncodeCursor returns the opaque cursor naming id, the last row's primary key included in a page.
// Every id in this codebase is a ULID, assigned in creation order (domain.IDGenerator); that
// ordering is what gives cursor pagination its stability with no dedicated sequence column at all:
// "greater than the last id returned" is exactly "created after the last row returned," regardless
// of what gets inserted or deleted elsewhere in the table between one page fetch and the next.
func EncodeCursor(id string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(id))
}

// DecodeCursor reverses EncodeCursor. An empty cursor decodes to "", meaning the first page: no row
// id is ever the empty string, so a keyset query's "id > ?" matches every row when given "", exactly
// what the first page needs, with no special case in the SQL for "no cursor yet."
func DecodeCursor(cursor string) (id string, err error) {
	if cursor == "" {
		return "", nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalidCursor, err)
	}
	if !looksLikeULID(string(raw)) {
		return "", ErrInvalidCursor
	}
	return string(raw), nil
}

// crockfordAlphabet is the Crockford base32 alphabet ULIDs are encoded with: no I, L, O or U, to
// avoid confusion with 1, 1, 0 and V.
const crockfordAlphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

// looksLikeULID reports whether s has a ULID's exact shape: 26 characters, every one of them
// Crockford base32. This is a format check only, not proof the id names a row that still exists --
// a cursor naming a row since deleted is not an error, it is simply a keyset boundary with nothing
// after it, which the underlying query answers with zero rows, same as any other exhausted cursor.
func looksLikeULID(s string) bool {
	if len(s) != 26 {
		return false
	}
	for _, r := range s {
		if !strings.ContainsRune(crockfordAlphabet, r) {
			return false
		}
	}
	return true
}

// Paginate turns rows into the page actually returned to the client and the opaque cursor for the
// next one. rows must already come from a keyset query the caller ran: ordered by id ascending,
// starting strictly after whatever DecodeCursor returned, with LIMIT limit+1 -- one more than the
// page size. That extra row, when present, is trimmed off here and never sent to the client; its
// only job is letting this function tell "there are more rows past this page" apart from "that was
// exactly all of them" without running a second query to find out.
//
// This function does no querying itself -- internal/store owns every query, this package none --
// which is exactly what makes it usable by any future list handler: it only ever turns "one page's
// worth of rows plus one" into a Page, regardless of which table or store method produced them.
func Paginate[T any](rows []T, limit int, idOf func(T) string) (page []T, nextCursor *string) {
	if len(rows) > limit {
		next := EncodeCursor(idOf(rows[limit-1]))
		return rows[:limit], &next
	}
	// api/openapi.yaml's Page.items is a required array: a nil rows (the empty-result case) must
	// still serialize as [], not JSON null, which encoding/json would produce for a nil slice.
	if rows == nil {
		return []T{}, nil
	}
	return rows, nil
}
