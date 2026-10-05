// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mentesan/peart/internal/auth"
)

// sessionInsertPattern matches an insertion into the session table inside a Go string literal. It
// tolerates the whitespace a multi-line SQL literal carries, the case nobody writes but nothing
// forbids, and the INSERT OR <action> form, because each of those is the same door wearing a
// different spelling. \b after the table name keeps a future session_something table from matching
// this rule, which is about one table and should not quietly claim another.
var sessionInsertPattern = regexp.MustCompile(`(?is)\bINSERT\s+(OR\s+\w+\s+)?INTO\s+session\b`)

// sessionInsert is one place a string literal in this package inserts into the session table: the
// file it is in, and the function that holds it ("" for a package-level declaration).
type sessionInsert struct {
	file string
	fn   string
}

// findSessionInserts parses every Go file in this package's own directory and returns the
// insertions it finds, split by what go test itself would call them. Test files are separated
// rather than skipped: the rule below is about production code, and the count of what it set aside
// is worth seeing rather than guessing.
//
// Reach, stated so the rule does not get read as more than it is: this finds SQL written as a
// literal in this package. An INSERT assembled by concatenating pieces, or written outside
// internal/store, passes underneath it. Those are not holes this rule pretends to close; the
// repository's own convention that every query lives in this package, spelled out in CLAUDE.md, is
// what makes a literal scan here worth anything at all.
func findSessionInserts(t *testing.T) (production, inTests []sessionInsert) {
	t.Helper()
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("read the package directory: %v", err)
	}

	fset := token.NewFileSet()
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") {
			continue
		}
		file, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		for _, decl := range file.Decls {
			fn := ""
			if f, ok := decl.(*ast.FuncDecl); ok {
				fn = f.Name.Name
			}
			ast.Inspect(decl, func(n ast.Node) bool {
				lit, ok := n.(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					return true
				}
				value, err := strconv.Unquote(lit.Value)
				if err != nil {
					value = lit.Value
				}
				if !sessionInsertPattern.MatchString(value) {
					return true
				}
				found := sessionInsert{file: name, fn: fn}
				if strings.HasSuffix(name, "_test.go") {
					inTests = append(inTests, found)
				} else {
					production = append(production, found)
				}
				return true
			})
		}
	}
	return production, inTests
}

// TestTheSessionTableHasOneDoor is the first half of what holds up
// docs/security-verification.md's claim that a session identifier is never offered from outside:
// in this package's production code there is exactly one insertion into the session table, and it
// is CreateSession's. Session fixation needs a path that accepts an identifier a caller chose, and
// a second insertion is the cheapest way for one to appear without anybody deciding it should.
//
// A test file is outside this rule because it is a test, not because it is named in an exception
// list. The helpers that build session rows directly (insertRawSession and its siblings) are the
// reason the distinction is drawn at all, and the rule reports how many it set aside so that
// number cannot drift unseen either.
func TestTheSessionTableHasOneDoor(t *testing.T) {
	production, inTests := findSessionInserts(t)
	t.Logf("session inserts: %d in production code, %d in test files (test files are not this rule's subject)",
		len(production), len(inTests))

	want := sessionInsert{file: "session.go", fn: "CreateSession"}
	if len(production) == 1 && production[0] == want {
		return
	}

	t.Errorf("the session table must have exactly one door in this package's production code, %s in %s,"+
		" and this tree has %d: %v."+
		"\nAn insertion into session that CreateSession does not own is a new way for a session identifier"+
		" to come from outside, which is what session fixation needs. If you need one, that is a"+
		" conversation and not a line of code: say why the identifier cannot come from"+
		" Store.ids.NewULID, and change this rule in the same commit so the next reader sees the"+
		" decision instead of the exception.",
		want.fn, want.file, len(production), production)
}

// createSessionSignature is the compiled shape TestCreateSessionTakesNoIdentifier pins. Written out
// rather than assembled from reflect calls, because the point of the assertion is that a human
// reading this line can see there is no identifier among the parameters.
const createSessionSignature = "func(*store.Store, context.Context, string, auth.Surface, string, string," +
	" time.Time, auth.Timeouts) (auth.SessionRecord, string, error)"

// TestCreateSessionTakesNoIdentifier is the second half, and it guards what the first cannot: the
// one door's own shape. CreateSession generates the identifier itself (Store.ids.NewULID) and has
// no parameter through which a caller could offer one, so there is no signature by which an
// attacker-chosen session id reaches the row. That is a property of the compiled type, not of how
// the source happens to be written, which is why this reads the type rather than the file.
//
// Neither rule covers the other: this one stays green when a second insertion appears, and the
// rule above stays green when a parameter is added. The pair is the mechanism; either alone is a
// guarantee with a hole in it.
func TestCreateSessionTakesNoIdentifier(t *testing.T) {
	got := reflect.TypeOf((*Store).CreateSession)

	// Asserted explicitly as well as through the string below, so a change in the number of
	// parameters names itself instead of arriving as a diff of two long lines.
	const wantIn, wantOut = 8, 3
	if got.NumIn() != wantIn || got.NumOut() != wantOut {
		t.Errorf("CreateSession takes %d parameters and returns %d, want %d and %d",
			got.NumIn(), got.NumOut(), wantIn, wantOut)
	}
	if got.String() != createSessionSignature {
		t.Errorf("CreateSession's signature changed."+
			"\n got: %s"+
			"\nwant: %s"+
			"\nIf the new parameter carries a session identifier, that reopens session fixation and"+
			" docs/security-verification.md's row about identifier rotation stops being true. If it"+
			" carries something else, update this constant in the same commit.",
			got.String(), createSessionSignature)
	}

	// The types the signature names are the ones this package actually uses, pinned here so the
	// constant above cannot drift into naming something that merely spells the same.
	wantTypes := []reflect.Type{
		reflect.TypeOf((*Store)(nil)),
		reflect.TypeOf((*context.Context)(nil)).Elem(),
		reflect.TypeOf(""),
		reflect.TypeOf(auth.Surface("")),
		reflect.TypeOf(""),
		reflect.TypeOf(""),
		reflect.TypeOf(time.Time{}),
		reflect.TypeOf(auth.Timeouts{}),
	}
	if got.NumIn() != len(wantTypes) {
		return
	}
	for i, want := range wantTypes {
		if got.In(i) != want {
			t.Errorf("CreateSession parameter %d is %s, want %s", i, got.In(i), want)
		}
	}
}
