package httpapi

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/mentesan/peart/internal/store"
)

// ---------------------------------------------------------------------------------------------
// Response shapes: internal/store has no exported way to create a framework or test case outside
// a real catalogue import (internal/store/framework.go's own doc comment), so -- the same
// constraint coverage_test.go's own TestCoverageResponseFieldNames works around -- these check the
// mapping directly, never through the database. The full real-data path is proven end to end by
// internal/webtest's coverage matrix browser tests, which do have a way to seed one.
// ---------------------------------------------------------------------------------------------

func TestFrameworkResponseFieldNames(t *testing.T) {
	resp := newFrameworkResponse(store.Framework{
		ID: "fw-1", Slug: "wstg", Name: "OWASP WSTG", Version: "4.2",
		Description: "Web Security Testing Guide", IsSeed: true, TestCaseCount: 42,
	})
	raw, err := json.Marshal(resp)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	for _, field := range []string{"id", "slug", "name", "version", "description", "is_seed", "test_case_count"} {
		if _, ok := decoded[field]; !ok {
			t.Errorf("response missing field %q: %s", field, raw)
		}
	}
	if decoded["test_case_count"] != float64(42) {
		t.Errorf("test_case_count = %v, want 42", decoded["test_case_count"])
	}
}

func TestTestCaseResponseFieldNames(t *testing.T) {
	resp := newTestCaseResponse(store.TestCase{
		ID: "tc-1", FrameworkID: "fw-1", CategoryID: "cat-1", CategoryName: "Information Gathering",
		Code: "WSTG-INFO-01", Title: "Conduct Search Engine Discovery", Description: "...",
	})
	raw, err := json.Marshal(resp)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	for _, field := range []string{"id", "framework_id", "category_id", "category_name", "code", "title", "description"} {
		if _, ok := decoded[field]; !ok {
			t.Errorf("response missing field %q: %s", field, raw)
		}
	}
	if decoded["category_name"] != "Information Gathering" {
		t.Errorf("category_name = %v, want %q", decoded["category_name"], "Information Gathering")
	}
}

// ---------------------------------------------------------------------------------------------
// List frameworks adopted by an engagement
// ---------------------------------------------------------------------------------------------

func TestListEngagementFrameworksEmptyForFreshEngagement(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodGet, "/engagements/"+e.ID+"/frameworks", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	items := decodeBody[[]frameworkResponse](t, rec)
	if len(items) != 0 {
		t.Fatalf("items = %+v, want none: nothing has adopted a framework yet", items)
	}
}

func TestListEngagementFrameworksNonMemberGetsNotFoundNotForbidden(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	nonMember := pentesterActor(memberOf("some-other-engagement-id"))

	rec := doRequest(t, mux, http.MethodGet, "/engagements/"+e.ID+"/frameworks", &nonMember, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

func TestListEngagementFrameworksUnknownEngagementNotFound(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodGet, "/engagements/does-not-exist/frameworks", &admin, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

// ---------------------------------------------------------------------------------------------
// List a framework's test cases
// ---------------------------------------------------------------------------------------------

func TestListTestCasesEmptyForUnknownFramework(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodGet, "/frameworks/does-not-exist/test-cases", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	page := decodeBody[Page[testCaseResponse]](t, rec)
	if len(page.Items) != 0 {
		t.Fatalf("items = %+v, want none: an unknown framework has no test cases, not an error", page.Items)
	}
}

func TestListTestCasesRequiresAuthentication(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)

	rec := doRequest(t, mux, http.MethodGet, "/frameworks/some-framework/test-cases", nil, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}
