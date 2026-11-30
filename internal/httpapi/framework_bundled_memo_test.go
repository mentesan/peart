// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"net/http"
	"sync"
	"testing"
	"testing/fstest"
)

// bundledCatalogueYAML is a minimal framework.Import-valid catalogue with the identity the caller
// names, so a case can hand two muxes two catalogue sets that are distinguishable by family alone.
func bundledCatalogueYAML(family, name string) []byte {
	return []byte(`
schema: peart.framework/v1
family: ` + family + `
version: "1.0"
locale: en
name: ` + name + `
source:
  license: Apache-2.0
  attribution: Original work, not derived from any third party methodology.
categories:
  - code: CAT1
    name: Category One
    tests:
      - code: T1
        title: First test
`)
}

// countingCatalogueFS is a catalogue FS that records how many times each file's bytes were read. It
// counts ReadFile and not Open because fs.ReadFile prefers a ReadFileFS, which fstest.MapFS is and
// which this shadows: a count taken anywhere else would be measuring the helper and not the handler.
type countingCatalogueFS struct {
	fstest.MapFS
	mu    sync.Mutex
	reads map[string]int
}

func newCountingCatalogueFS(files fstest.MapFS) *countingCatalogueFS {
	return &countingCatalogueFS{MapFS: files, reads: map[string]int{}}
}

func (c *countingCatalogueFS) ReadFile(name string) ([]byte, error) {
	c.mu.Lock()
	c.reads[name]++
	c.mu.Unlock()
	return c.MapFS.ReadFile(name)
}

func (c *countingCatalogueFS) counts() map[string]int {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make(map[string]int, len(c.reads))
	for name, n := range c.reads {
		out[name] = n
	}
	return out
}

// TestBundledCataloguesAreReadOncePerRegistration is the budget: three requests that each used to
// walk the whole FS now cost one read per file for the life of the mux.
//
// The catalogue the POST asks for is the one that sorts last on purpose. Before the memoisation the
// POST's own loop returned at the match, so a target sorting first would have left the other file
// unread and made "three reads" an overstatement of what this case rules out. With the target last,
// every one of the three requests used to read both files, and the expected count without
// memoisation is exactly three apiece.
func TestBundledCataloguesAreReadOncePerRegistration(t *testing.T) {
	st := newTestStore(t)
	catalogFS := newCountingCatalogueFS(fstest.MapFS{
		"aa-first.yaml": &fstest.MapFile{Data: bundledCatalogueYAML("memo-aaa", "Memo A")},
		"zz-last.yaml":  &fstest.MapFile{Data: bundledCatalogueYAML("memo-zzz", "Memo Z")},
	})
	mux := newTestMuxWithCatalogues(t, st, catalogFS)
	admin := adminActor()

	for i := range 2 {
		rec := doRequest(t, mux, http.MethodGet, "/frameworks/bundled", &admin, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %d: status = %d, body = %s", i+1, rec.Code, rec.Body.String())
		}
		items := decodeBody[[]bundledCatalogueResponse](t, rec)
		if len(items) != 2 || items[0].Family != "memo-aaa" || items[1].Family != "memo-zzz" {
			t.Fatalf("GET %d: items = %+v, want both catalogues sorted by family", i+1, items)
		}
	}

	rec := doRequest(t, mux, http.MethodPost, "/frameworks/bundled", &admin, importBundledCatalogueBody{
		Family: "memo-zzz", Version: "1.0", Locale: "en",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if got := decodeBody[frameworkResponse](t, rec); got.Name != "Memo Z" {
		t.Errorf("POST imported %+v, want the catalogue the body names", got)
	}

	want := map[string]int{"aa-first.yaml": 1, "zz-last.yaml": 1}
	got := catalogFS.counts()
	if len(got) != len(want) {
		t.Fatalf("files read = %v, want %v", got, want)
	}
	for name, n := range want {
		if got[name] != n {
			t.Errorf("%s was read %d time(s) over two GETs and one POST, want %d: the embedded "+
				"catalogues are parsed once per route registration, and before that they were read "+
				"once per request (%v)", name, got[name], n, got)
		}
	}
}

// TestBundledCataloguesAreScopedToOneRegistration is what holds the memoised value out of package
// scope. Two muxes, two FSs, and the first one is asked first, so a value memoised per package
// would be primed with the first FS's catalogue before the second mux is ever asked.
func TestBundledCataloguesAreScopedToOneRegistration(t *testing.T) {
	admin := adminActor()

	firstMux := newTestMuxWithCatalogues(t, newTestStore(t), fstest.MapFS{
		"first.yaml": &fstest.MapFile{Data: bundledCatalogueYAML("scoped-first", "Scoped First")},
	})
	secondMux := newTestMuxWithCatalogues(t, newTestStore(t), fstest.MapFS{
		"second.yaml": &fstest.MapFile{Data: bundledCatalogueYAML("scoped-second", "Scoped Second")},
	})

	families := func(mux *http.ServeMux, which string) []string {
		rec := doRequest(t, mux, http.MethodGet, "/frameworks/bundled", &admin, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s mux: status = %d, body = %s", which, rec.Code, rec.Body.String())
		}
		var out []string
		for _, item := range decodeBody[[]bundledCatalogueResponse](t, rec) {
			out = append(out, item.Family)
		}
		return out
	}

	if got := families(firstMux, "first"); len(got) != 1 || got[0] != "scoped-first" {
		t.Fatalf("the first mux lists %v, want only its own catalogue", got)
	}
	if got := families(secondMux, "second"); len(got) != 1 || got[0] != "scoped-second" {
		t.Errorf("the second mux lists %v, want only its own catalogue: the parsed set belongs to one "+
			"route registration, and a value shared across registrations hands the first FS's "+
			"catalogues to every later mux", got)
	}
	// And the first mux still answers from its own after the second has loaded, which is the other
	// direction of the same mistake.
	if got := families(firstMux, "first again"); len(got) != 1 || got[0] != "scoped-first" {
		t.Errorf("after the second mux loaded, the first lists %v, want only its own catalogue", got)
	}
}

// TestBundledCatalogueThatDoesNotParseFailsEveryRequest is the error half of the memoisation:
// sync.OnceValues keeps the error with the value, so a catalogue the installation ships that does
// not parse is a permanent fact about that binary rather than a first-request-only failure.
func TestBundledCatalogueThatDoesNotParseFailsEveryRequest(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMuxWithCatalogues(t, st, fstest.MapFS{
		"broken.yaml": &fstest.MapFile{Data: []byte("schema: peart.framework/v1\nfamily: \ncategories: nope\n")},
	})
	admin := adminActor()

	for i := range 2 {
		rec := doRequest(t, mux, http.MethodGet, "/frameworks/bundled", &admin, nil)
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("GET %d: status = %d, want 500, body = %s", i+1, rec.Code, rec.Body.String())
		}
	}

	// The POST too, and this is the one sub-case whose behaviour the memoisation changes: its own
	// loop used to return at the match, so a broken file sorting after the requested one never got
	// parsed and the import succeeded. Now any unparseable file in the set fails both routes, which
	// is what "the error is memoised with the value" means and is the uniform answer, rather than one
	// that depends on filename order.
	rec := doRequest(t, mux, http.MethodPost, "/frameworks/bundled", &admin, importBundledCatalogueBody{
		Family: "anything", Version: "1.0", Locale: "en",
	})
	if rec.Code != http.StatusInternalServerError {
		t.Errorf("POST: status = %d, want 500, body = %s", rec.Code, rec.Body.String())
	}
}
