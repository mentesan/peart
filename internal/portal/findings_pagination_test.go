// SPDX-License-Identifier: AGPL-3.0-only

package portal

import (
	"fmt"
	"net/http"
	"net/url"
	"testing"

	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// publishFindings adds n published findings to fx, all of the same severity unless sev is empty, in
// which case they alternate so that the total order is not the order they were created in.
func publishFindings(t *testing.T, h *portalTestHarness, fx portalFixture, n int, sev domain.Severity) {
	t.Helper()
	rotation := []domain.Severity{
		domain.SeverityLow, domain.SeverityCritical, domain.SeverityInfo,
		domain.SeverityHigh, domain.SeverityMedium,
	}
	for i := 0; i < n; i++ {
		s := sev
		if s == "" {
			s = rotation[i%len(rotation)]
		}
		mustCreatePublishedFinding(t, h.st, fx.engagement.ID, fx.asset.ID, func(in *store.FindingInput) {
			in.Severity = s
			in.Title = fmt.Sprintf("Finding %03d", i)
		})
	}
}

// getFindingsPage performs one request and returns the decoded body, failing the test on any status
// other than 200.
func getFindingsPage(t *testing.T, h *portalTestHarness, fx portalFixture, query url.Values) listFindingsResponse {
	t.Helper()
	path := "/engagements/" + fx.engagement.ID + "/findings"
	if len(query) > 0 {
		path += "?" + query.Encode()
	}
	rec := doRequest(t, h.mux, authedRequest(http.MethodGet, path, fx.cookie))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s: status = %d, body = %s", path, rec.Code, rec.Body.String())
	}
	var out listFindingsResponse
	decodeBody(t, rec, &out)
	return out
}

// idsOf is what the sequence comparisons are made on: which findings came back, in what order.
// Comparing counts alone would let a page that repeats one item and drops another pass.
func idsOf(page listFindingsResponse) []string {
	out := make([]string, 0, len(page.Items))
	for _, it := range page.Items {
		out = append(out, it.ID)
	}
	return out
}

// walkAllPages follows next_cursor to the end and returns every identifier in the order it arrived,
// plus how many requests that took. It fails the test rather than looping forever if the route ever
// stops converging, because an endless cursor is one of the ways this could go wrong.
func walkAllPages(t *testing.T, h *portalTestHarness, fx portalFixture, base url.Values) ([]string, int) {
	t.Helper()
	var all []string
	pages := 0
	query := url.Values{}
	for k, v := range base {
		query[k] = v
	}
	for {
		page := getFindingsPage(t, h, fx, query)
		all = append(all, idsOf(page)...)
		pages++
		if page.NextCursor == nil {
			return all, pages
		}
		if pages > 50 {
			t.Fatalf("followed %d pages without reaching a null cursor; the walk is not converging", pages)
		}
		query.Set("cursor", *page.NextCursor)
	}
}

// TestFindingsPageAnnouncesThereIsMore is criterion 1. The pair is the assertion: how many items
// came back, and what the response says about what did not. "The response has 50 items" is true of
// the old behaviour and the new one alike, so alone it proves nothing at all.
func TestFindingsPageAnnouncesThereIsMore(t *testing.T) {
	h := newPortalTestHarness(t)
	fx := h.newFixture(t, "acme")
	publishFindings(t, h, fx, 120, "")

	page := getFindingsPage(t, h, fx, url.Values{"limit": {"50"}})
	if len(page.Items) != 50 {
		t.Fatalf("items = %d, want 50 (limit=50 over 120 findings)", len(page.Items))
	}
	if page.NextCursor == nil {
		t.Fatal("next_cursor is null with 70 findings past this page. Null means \"that was all\" in" +
			" this contract, so a client stops here and shows a list that looks complete and is not")
	}
}

// TestFindingsPagesConcatenateIntoTheWholeList is criterion 2, and the one that would catch an
// off-by-one in either direction: a page that starts one item late drops a finding, and one that
// starts one item early shows it twice. Either is invisible to a test that only counts.
func TestFindingsPagesConcatenateIntoTheWholeList(t *testing.T) {
	h := newPortalTestHarness(t)
	fx := h.newFixture(t, "acme")
	publishFindings(t, h, fx, 120, "")

	whole := getFindingsPage(t, h, fx, url.Values{"limit": {"200"}})
	if len(whole.Items) != 120 {
		t.Fatalf("the reference list has %d items, want 120; the comparison below needs the whole list",
			len(whole.Items))
	}
	if whole.NextCursor != nil {
		t.Error("the reference list of 120 under limit=200 announces more; there is nothing more")
	}

	walked, pages := walkAllPages(t, h, fx, url.Values{"limit": {"50"}})
	if pages != 3 {
		t.Errorf("walking 120 findings at 50 a page took %d requests, want 3", pages)
	}
	want := idsOf(whole)
	if len(walked) != len(want) {
		t.Fatalf("the pages concatenate to %d findings, want %d: the walk lost or duplicated items",
			len(walked), len(want))
	}
	for i := range want {
		if walked[i] != want[i] {
			t.Fatalf("the pages disagree with the whole list at position %d: got %s, want %s."+
				" Following the cursor has to return the rest, in order, without repeating or skipping",
				i, walked[i], want[i])
		}
	}
}

// TestFindingsShortListAnnouncesNothing is criterion 3, and it is what stops "always emit a cursor"
// from passing. That implementation satisfies criterion 1 perfectly and lies at the end of every
// list, which is the same defect as this task's, one page further along.
func TestFindingsShortListAnnouncesNothing(t *testing.T) {
	h := newPortalTestHarness(t)
	fx := h.newFixture(t, "acme")
	publishFindings(t, h, fx, 3, "")

	page := getFindingsPage(t, h, fx, url.Values{"limit": {"50"}})
	if len(page.Items) != 3 {
		t.Fatalf("items = %d, want 3", len(page.Items))
	}
	if page.NextCursor != nil {
		t.Errorf("next_cursor = %q with all 3 findings already in this page: a cursor that leads"+
			" nowhere teaches a client to make a request that can only come back empty", *page.NextCursor)
	}
}

// TestFindingsExactlyOneFullPageAnnouncesNothing is criterion 4, and it pins down which of the two
// defensible behaviours this route implements: a last page that exactly fills the limit carries no
// cursor. The alternative -- a cursor leading to an empty page -- is equally defensible and is not
// what is here, and the point of the test is that the answer is decided rather than accidental.
func TestFindingsExactlyOneFullPageAnnouncesNothing(t *testing.T) {
	h := newPortalTestHarness(t)
	fx := h.newFixture(t, "acme")
	publishFindings(t, h, fx, 50, "")

	page := getFindingsPage(t, h, fx, url.Values{"limit": {"50"}})
	if len(page.Items) != 50 {
		t.Fatalf("items = %d, want 50", len(page.Items))
	}
	if page.NextCursor != nil {
		t.Errorf("next_cursor = %q on a page that holds every one of the 50 findings: this route's"+
			" rule is that a cursor means there is something past the last item, and here there is not",
			*page.NextCursor)
	}
}

// TestFindingsBadCursorIsRefused is criterion 5, in both of its halves. The two share an answer for
// the same reason: neither has a correct page to return, and returning the first one would be a
// plausible, wrong reply -- which is the defect this whole task is about, one layer up.
func TestFindingsBadCursorIsRefused(t *testing.T) {
	h := newPortalTestHarness(t)
	fx := h.newFixture(t, "acme")
	publishFindings(t, h, fx, 120, "")

	first := getFindingsPage(t, h, fx, url.Values{"limit": {"50"}})
	if first.NextCursor == nil {
		t.Fatal("no cursor to tamper with; the fixture must produce more than one page")
	}
	good := *first.NextCursor

	cases := []struct {
		name   string
		query  url.Values
		reason string
	}{
		{
			name:   "tampered",
			query:  url.Values{"limit": {"50"}, "cursor": {good + "x"}},
			reason: "a token that does not survive its own checksum names no position at all",
		},
		{
			name:   "not base64",
			query:  url.Values{"limit": {"50"}, "cursor": {"!!!not a cursor!!!"}},
			reason: "a token that does not decode names no position at all",
		},
		{
			name:   "valid token, different filter",
			query:  url.Values{"limit": {"50"}, "cursor": {good}, "severity": {"high"}},
			reason: "an offset into the unfiltered list points somewhere else entirely in the filtered one",
		},
		{
			name:   "valid token, different limit",
			query:  url.Values{"limit": {"25"}, "cursor": {good}},
			reason: "an offset only means something against the page size that produced it",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := "/engagements/" + fx.engagement.ID + "/findings?" + tc.query.Encode()
			rec := doRequest(t, h.mux, authedRequest(http.MethodGet, path, fx.cookie))
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400: %s. Answering 200 with the first page would be a"+
					" well-formed reply to a question nobody asked, and the caller could not tell",
					rec.Code, tc.reason)
			}
			var p Problem
			decodeBody(t, rec, &p)
			if p.Type != problemTypeBadRequest || p.Status != http.StatusBadRequest {
				t.Errorf("problem = %+v, want the portal's own bad-request shape", p)
			}
			if p.Detail == "" {
				t.Error("the refusal carries no detail; a client shown this has nothing to act on")
			}
		})
	}
}

// TestFindingsFilterSurvivesEveryPage is criterion 6. A filter applied only to the first page is a
// real shape of this defect: the first page looks right, and the ones after it quietly widen.
func TestFindingsFilterSurvivesEveryPage(t *testing.T) {
	h := newPortalTestHarness(t)
	fx := h.newFixture(t, "acme")
	publishFindings(t, h, fx, 30, domain.SeverityHigh)
	publishFindings(t, h, fx, 30, domain.SeverityLow)

	base := url.Values{"limit": {"10"}, "severity": {"high"}}
	walked, pages := walkAllPages(t, h, fx, base)
	if pages != 3 {
		t.Errorf("walking 30 high findings at 10 a page took %d requests, want 3", pages)
	}
	if len(walked) != 30 {
		t.Fatalf("the filtered walk returned %d findings, want all 30 high ones", len(walked))
	}

	// Every identifier the walk returned has to be one of the high findings, which is the half that
	// catches a later page widening past the filter.
	high := getFindingsPage(t, h, fx, url.Values{"limit": {"200"}, "severity": {"high"}})
	inFilter := map[string]bool{}
	for _, id := range idsOf(high) {
		inFilter[id] = true
	}
	for i, id := range walked {
		if !inFilter[id] {
			t.Fatalf("page item %d (%s) is not a high finding: the filter stopped applying partway"+
				" through the walk, so a client paging a filtered list gets other severities mixed in",
				i, id)
		}
	}
}
