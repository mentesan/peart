// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/store"
)

// The two halves of the client search, and they fix different defects: the debounce stops the storm
// of one read per keystroke, and the freshness key in _load stops a late answer from landing over a
// newer question. The second is site 6 of docs/stale-write-inventory.md, routed out of step 2c
// rather than accepted, and the reason it is here beside the debounce rather than in its own change
// is that the first half does not do the second half's job (task THE-SEARCH-ASKS-ONCE-THE-TYPING-STOPS).
//
// That is worth being exact about, because the inventory's own addendum got it wrong: a 250ms pause
// does not leave at most one read in flight. It leaves at most one read per pause, and a server
// slower than the pause still has the answer to a shorter query in the air when the longer one is
// asked. Fewer races is not no races, so each half has its own test and its own mutation.

// clientSearchReads counts the search reads peart-client-list makes, which is the half of the
// debounce proof the page itself cannot give: the page can say what it shows, never how many times
// it asked. The initial load carries no q at all and is excluded by the same substring that selects
// the searches, so nothing has to be subtracted afterwards.
type clientSearchReads struct {
	mu   sync.Mutex
	urls []string
}

func watchClientSearchReads(ctx context.Context) *clientSearchReads {
	r := &clientSearchReads{}
	chromedp.ListenTarget(ctx, func(ev any) {
		e, ok := ev.(*network.EventRequestWillBeSent)
		if !ok || e.Request.Method != "GET" {
			return
		}
		if !strings.Contains(e.Request.URL, "/api/v1/clients?q=") {
			return
		}
		r.mu.Lock()
		defer r.mu.Unlock()
		r.urls = append(r.urls, e.Request.URL)
	})
	return r
}

func (r *clientSearchReads) sent() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.urls...)
}

// seedSearchableClients puts two clients sharing a prefix into the installation. The pair is what
// lets a shorter query and a longer one answer differently through a substring LIKE: "Zebra"
// matches both display names, "Zebrafish" matches one, so which answer landed is visible in the
// table rather than inferred.
func seedSearchableClients(t *testing.T, app *App) {
	t.Helper()
	ctx := context.Background()
	for _, in := range []store.ClientInput{
		{LegalName: "Zebra Telecom Ltda.", DisplayName: "Zebra", IsActive: true},
		{LegalName: "Zebrafish Labs Ltda.", DisplayName: "Zebrafish", IsActive: true},
	} {
		if _, err := app.Store.CreateClient(ctx, in); err != nil {
			t.Fatalf("CreateClient(%q): %v", in.DisplayName, err)
		}
	}
}

// clientRowsOnScreen reads the display names the table is showing, in order, beside the query the
// element currently holds. The two together are what tell a wrong answer apart from no answer: the
// names say which read won, and the query says which one the reader is owed.
const clientRowsOnScreen = `(() => {
	const el = document.querySelector("peart-client-list");
	return {
		names: Array.from(document.querySelectorAll("peart-client-list .peart-client-cell-name"))
			.map((n) => n.textContent.trim()),
		query: el ? el._query : null,
		status: el ? el._status : null,
	};
})()`

// typeBurst dispatches one input event per value through a single evaluation, which is what makes
// "a burst" mean something: three separate round trips would be three separate tasks, each far
// enough from the next for a debounce to expire between them and for the test to pass without one.
func typeBurst(selector string, values ...string) chromedp.Action {
	encoded, err := json.Marshal(values)
	if err != nil {
		panic(fmt.Sprintf("webtest: encode burst values: %v", err))
	}
	return chromedp.Evaluate(fmt.Sprintf(`(() => {
		const el = document.querySelector(%q);
		for (const v of %s) {
			el.value = v;
			el.dispatchEvent(new Event("input", { bubbles: true }));
		}
	})()`, selector, encoded), nil)
}

const clientSearchBox = `peart-client-list input.peart-list-toolbar-search`

// openClientListWithSearchableClients boots a seeded installation with the two prefixed clients in
// it and leaves the browser on /clients.html with the table painted.
func openClientListWithSearchableClients(t *testing.T) (context.Context, *App) {
	t.Helper()
	app := New(t)
	seedSearchableClients(t, app)

	ctx, cancel := newBrowserContext(context.Background())
	t.Cleanup(cancel)
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	t.Cleanup(cancel)
	return ctx, app
}

// TestTheClientSearchAsksOnceTheTypingStops is the debounce half. Three input events in one burst
// used to be three reads, because _onSearchInput called _load directly; they are now one, asked
// once the typing stops.
//
// The count is taken from the Go side for the reason frameworkListReads already gives: the page
// cannot report a request it made, only what came back, and "asked three times and showed the last
// answer" looks exactly like "asked once" from inside the document.
func TestTheClientSearchAsksOnceTheTypingStops(t *testing.T) {
	RequireChrome(t)
	ctx, app := openClientListWithSearchableClients(t)

	watcher := NewWatcher(ctx, t)
	reads := watchClientSearchReads(ctx)

	RunSteps(ctx, t,
		Step{"log in", LoginAs(app.BaseURL(), app.Demo.Admin)},
		Step{"open the client list", chromedp.Navigate(app.BaseURL() + "/clients.html")},
		Step{"the table is painted", WaitFor("the seeded clients to be on screen", `(() => {
			const s = `+clientRowsOnScreen+`;
			return {done: s.names.includes("Zebra") && s.names.includes("Zebrafish"), seen: s};
		})()`)},
		Step{"type three characters in one burst", typeBurst(clientSearchBox, "Zeb", "Zebr", "Zebra")},
		Step{"the search has answered", WaitFor("the table narrowed to the two prefixed clients", `(() => {
			const s = `+clientRowsOnScreen+`;
			return {done: s.query === "Zebra" && s.names.length === 2, seen: s};
		})()`)},
		// Long enough for two more debounce windows plus their round trips, so a read the burst
		// armed and this assertion would otherwise outrun has already been counted.
		Step{"give any further read its chance to go out", chromedp.Sleep(1500 * time.Millisecond)},
	)

	if sent := reads.sent(); len(sent) != 1 {
		t.Errorf("the burst produced %d search read(s), want 1: %v.\nOne input event per keystroke"+
			" became one request per keystroke, which is the storm the debounce exists to stop", len(sent), sent)
	}
	watcher.Assert(t)
}

// TestTheClientListDropsTheSearchItLeft is the freshness half, and it is the one the debounce does
// not cover. The shorter query is held at the network layer until after the longer one has been
// asked and answered, which is the same window a slow server opens for a few milliseconds.
//
// Without the key in _load, the held answer lands last and writes its own two rows over the one row
// the reader asked for, under a search box still reading "Zebrafish". Nothing on that screen says
// it is wrong, and nothing the reader does next re-reads it, because the next keystroke is the
// correction and there is no reason to type one.
func TestTheClientListDropsTheSearchItLeft(t *testing.T) {
	RequireChrome(t)
	ctx, app := openClientListWithSearchableClients(t)

	watcher := NewWatcher(ctx, t)
	hold := newRequestHold(ctx)

	RunSteps(ctx, t,
		Step{"log in", LoginAs(app.BaseURL(), app.Demo.Admin)},
		Step{"open the client list", chromedp.Navigate(app.BaseURL() + "/clients.html")},
		Step{"the table is painted", WaitFor("the seeded clients to be on screen", `(() => {
			const s = `+clientRowsOnScreen+`;
			return {done: s.names.includes("Zebra") && s.names.includes("Zebrafish"), seen: s};
		})()`)},
		// Exactly the shorter query's own URL, with no trailing wildcard: the longer one differs
		// from it after the prefix, so it goes straight through while this one waits.
		Step{"hold the read for the shorter query",
			hold.holdPatterns(exactRead("*://*:*/api/v1/clients?q=Zebra"))},
		Step{"search for the shorter query", setInputValue(clientSearchBox, "Zebra")},
		Step{"that read is in flight", hold.waitPausedN(1)},
		Step{"search for the longer one", setInputValue(clientSearchBox, "Zebrafish")},
		Step{"the longer query has been answered", hold.waitGetsFinished("/api/v1/clients?q=Zebrafish", 1)},
		Step{"the table shows the longer query", WaitFor("the one row the longer query matches", `(() => {
			const s = `+clientRowsOnScreen+`;
			return {done: s.query === "Zebrafish" && s.names.length === 1 && s.names[0] === "Zebrafish", seen: s};
		})()`)},
		Step{"let the shorter query through", hold.release()},
		Step{"that late answer has arrived", hold.waitReleasedFinished()},
		Step{"give the late write its chance to land", chromedp.Sleep(1500 * time.Millisecond)},
		Step{"the table still shows the longer query", WaitFor("the table after the late answer", `(() => {
			const s = `+clientRowsOnScreen+`;
			return {done: s.query === "Zebrafish" && s.names.length === 1 && s.names[0] === "Zebrafish", seen: s};
		})()`)},
	)
	watcher.Assert(t)
}
