package webtest

import (
	"context"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/store"
)

// strp is a one-line address-of helper for store.EngagementInput's own *string fields (StartsOn),
// mirroring the same helper other store-level test files in this codebase already define locally.
func strp(s string) *string { return &s }

// panelDateOrderRow is one <tr>'s own title and Date-column cell, read together so this test never
// has to assume which absolute row position a title landed at -- the demo engagement New(t) already
// seeds (its own effective date is "now," wherever that falls relative to this test's own fixture
// dates) sits in the same table, uncontrolled by this test.
type panelDateOrderRow struct {
	Title string `json:"title"`
	Date  string `json:"date"`
}

// TestEngagementPanelDateOrderOverBrowser is task DATA-ORDER's own end-to-end proof, every required
// assertion in one page load: two engagements with distinct effective dates (starts_on when set,
// else created_at) come out newest first; two with the exact same effective date tie-break on code
// descending, deterministically, instead of shuffling between loads the way last_activity_at ties
// used to (the bug report this task fixes -- two clones made in the same second, "014 antes de 015");
// and the new Date column shows exactly the effective date each row was sorted by. tieA and tieB
// share one starts_on on purpose; tieB is created after tieA so its code is strictly greater
// (domain.EngagementCode is a per-client, per-year monotonic sequence), the only way this test can
// assert the tiebreak's direction without depending on random creation timing. Relative order among
// these four titles is asserted, not absolute row position, so the demo engagement's own row (New(t)'s
// own seed, uncontrolled by this test, effective date "now") can land anywhere without breaking it.
func TestEngagementPanelDateOrderOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx0 := context.Background()

	older, err := app.Store.CreateEngagement(ctx0, store.EngagementInput{
		ClientID: app.Demo.ClientID, Title: "Engajamento mais antigo", StartsOn: strp("2001-01-01"),
	})
	if err != nil {
		t.Fatalf("CreateEngagement (older): %v", err)
	}
	tieA, err := app.Store.CreateEngagement(ctx0, store.EngagementInput{
		ClientID: app.Demo.ClientID, Title: "Engajamento empate A", StartsOn: strp("2050-06-15"),
	})
	if err != nil {
		t.Fatalf("CreateEngagement (tieA): %v", err)
	}
	tieB, err := app.Store.CreateEngagement(ctx0, store.EngagementInput{
		ClientID: app.Demo.ClientID, Title: "Engajamento empate B", StartsOn: strp("2050-06-15"),
	})
	if err != nil {
		t.Fatalf("CreateEngagement (tieB): %v", err)
	}
	if tieB.Code <= tieA.Code {
		t.Fatalf("tieB.Code = %q, want it strictly greater than tieA.Code = %q", tieB.Code, tieA.Code)
	}
	newer, err := app.Store.CreateEngagement(ctx0, store.EngagementInput{
		ClientID: app.Demo.ClientID, Title: "Engajamento mais novo", StartsOn: strp("2099-01-01"),
	})
	if err != nil {
		t.Fatalf("CreateEngagement (newer): %v", err)
	}

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var rows []panelDateOrderRow
	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/"),
		chromedp.WaitVisible("peart-engagement-panel table", chromedp.ByQuery),
		chromedp.Evaluate(
			`Array.from(document.querySelectorAll("peart-engagement-panel > table tbody tr")).map((tr) => ({
				title: tr.children[1].textContent.trim(),
				date: tr.children[3].textContent.trim(),
			}))`,
			&rows,
		),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	indexOf := func(title string) int {
		for i, r := range rows {
			if r.Title == title {
				return i
			}
		}
		t.Fatalf("no row found with title %q, rows = %+v", title, rows)
		return -1
	}
	dateOf := func(title string) string {
		for _, r := range rows {
			if r.Title == title {
				return r.Date
			}
		}
		return ""
	}

	idxNewer, idxTieB, idxTieA, idxOlder := indexOf(newer.Title), indexOf(tieB.Title), indexOf(tieA.Title), indexOf(older.Title)
	if idxNewer >= idxTieB || idxTieB >= idxTieA || idxTieA >= idxOlder {
		t.Errorf(
			"row order (index) newer=%d tieB=%d tieA=%d older=%d, want newer < tieB < tieA < older",
			idxNewer, idxTieB, idxTieA, idxOlder,
		)
	}

	if got := dateOf(newer.Title); got != "2099-01-01" {
		t.Errorf("date cell for %q = %q, want 2099-01-01", newer.Title, got)
	}
	if got := dateOf(older.Title); got != "2001-01-01" {
		t.Errorf("date cell for %q = %q, want 2001-01-01", older.Title, got)
	}
	if got := dateOf(tieA.Title); got != "2050-06-15" {
		t.Errorf("date cell for %q = %q, want 2050-06-15", tieA.Title, got)
	}
}
