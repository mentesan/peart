// SPDX-License-Identifier: AGPL-3.0-only

package portaltest

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/chromedp/cdproto/accessibility"
	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
	"github.com/mentesan/peart/internal/webtest"
)

// wordmarkSel is the header wordmark's own link, on every authenticated portal page.
const wordmarkSel = ".app-header-home"

// TestWordmarkTakesTheReaderHome is task PORTAL-WORDMARK-GOES-HOME's own proof, and it starts from
// a finding rather than from the engagement page because a finding is the deepest a reader gets:
// it was reaching the end of one of these and having nowhere to go that was reported.
//
// What it asserts is where the browser ended up, not that an anchor exists. A link with the right
// href that something else covers, or that a component re-renders away, satisfies a markup check
// and still leaves the reader stuck.
func TestWordmarkTakesTheReaderHome(t *testing.T) {
	webtest.RequireChrome(t)
	app := New(t)
	ctx, watcher := newBrowserContext(t)

	var landed string
	if err := browserrun.Run(ctx,
		LoginViaUI(app.BaseURL(), app.Demo.TenantA.Email, app.Demo.TenantA.Password),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+app.Demo.TenantA.PublishedFindingID),
		// No WaitVisible before this: ClickWhenStill does its own waiting and, on giving up, names
		// the selector and what it saw. A WaitVisible in front would spend the whole deadline first
		// and report only that a context expired, which is the failure that says nothing -- the one
		// task A-MISSING-NODE-DOES-NOT-THROW spent itself removing from the other browser package.
		webtest.ClickWhenStill(wordmarkSel),
		// The engagement list itself, not merely the URL: a navigation that landed on the right path
		// and rendered nothing would pass a location check and help nobody.
		//
		// Named, and carrying the address, because of the two regressions that reach this line. If
		// the href changes or the destination is renamed, the click works, the browser goes
		// somewhere else, this never becomes true, and the assertion below -- the one that would
		// name where it went -- is unreachable behind the wait that hangs first. A bare WaitVisible
		// here spends the whole deadline to report that a context expired, which sends the reader
		// looking at the list component instead of at the href.
		webtest.WaitFor("the engagement list after clicking the wordmark", `(() => ({
			done: !!document.querySelector("peart-engagement-list"),
			seen: {
				at: window.location.href,
				title: document.title,
				body: document.body ? document.body.innerHTML.trim().slice(0, 200) : null,
			},
		}))()`),
		chromedp.Location(&landed),
	); err != nil {
		t.Fatalf("chromedp.Run (click the wordmark from a finding): %v", err)
	}
	watcher.Assert(t)

	want := app.BaseURL() + "/"
	if landed != want {
		t.Errorf("after clicking the wordmark the browser is at %q, want %q: the header's own mark is"+
			" the one navigation every page carries, and a reader at the end of a finding has nothing"+
			" else to reach for", landed, want)
	}
}

// TestWordmarkLinkHasAnAccessibleName is the other half, and it is the half that separates "it
// became a link" from "it became a link nobody can use". A linked image with no alt is the classic
// shape of this defect: it clicks fine with a mouse and is announced as the URL, or as nothing, to
// anyone who is not looking at it.
//
// The name comes from Chrome's own accessibility tree rather than from reading alt out of the DOM.
// Computing an accessible name is a specified algorithm with several sources and a precedence order
// among them; re-deriving it here would be asserting my reading of the spec instead of what a
// browser will actually announce.
func TestWordmarkLinkHasAnAccessibleName(t *testing.T) {
	webtest.RequireChrome(t)
	app := New(t)
	ctx, watcher := newBrowserContext(t)

	if err := browserrun.Run(ctx,
		LoginViaUI(app.BaseURL(), app.Demo.TenantA.Email, app.Demo.TenantA.Password),
	); err != nil {
		t.Fatalf("chromedp.Run (login): %v", err)
	}

	pages := []struct{ name, url string }{
		{"engagement list", app.BaseURL() + "/"},
		{"engagement detail", app.BaseURL() + "/engagement.html?id=" + app.Demo.TenantA.EngagementID},
		{"finding detail", app.BaseURL() + "/finding.html?id=" + app.Demo.TenantA.PublishedFindingID},
		{"account", app.BaseURL() + "/account.html"},
	}

	for _, p := range pages {
		t.Run(p.name, func(t *testing.T) {
			var role, name string
			if err := browserrun.Run(ctx,
				chromedp.Navigate(p.url),
				// Named rather than a bare WaitVisible, for the same reason as above: when the link
				// is not there this says so and prints the header it did find, instead of spending
				// the deadline and reporting that a context expired.
				webtest.WaitFor("the wordmark link on the "+p.name+" page", `(() => {
					const header = document.querySelector("header.app-header");
					return {
						done: !!document.querySelector("`+wordmarkSel+`"),
						seen: header ? header.innerHTML.trim().slice(0, 200) : null,
					};
				})()`),
				accessibleNameOf(wordmarkSel, &role, &name),
			); err != nil {
				t.Fatalf("chromedp.Run (%s): %v", p.name, err)
			}
			if role != "link" {
				t.Errorf("the wordmark's own accessibility role is %q, want %q", role, "link")
			}
			if strings.TrimSpace(name) == "" {
				t.Errorf("the wordmark link has no accessible name, so it is announced as its URL or"+
					" as nothing at all; the name is meant to come from the image's own alt (%s)", p.url)
			}
		})
	}
	watcher.Assert(t)
}

// accessibleNameOf reads the role and accessible name Chrome itself computed for the first element
// matching sel. It asks for the node alone (WithFetchRelatives(false)): the ancestors and children
// are what this is not about, and fetching them would make the first returned node ambiguous.
func accessibleNameOf(sel string, role, name *string) chromedp.Action {
	return chromedp.ActionFunc(func(ctx context.Context) error {
		var nodes []*cdp.Node
		if err := chromedp.Nodes(sel, &nodes, chromedp.ByQuery).Do(ctx); err != nil {
			return fmt.Errorf("portaltest: find %s: %w", sel, err)
		}
		if len(nodes) == 0 {
			return fmt.Errorf("portaltest: no element matches %s", sel)
		}
		ax, err := accessibility.GetPartialAXTree().
			WithNodeID(nodes[0].NodeID).WithFetchRelatives(false).Do(ctx)
		if err != nil {
			return fmt.Errorf("portaltest: accessibility tree for %s: %w", sel, err)
		}
		if len(ax) == 0 {
			return fmt.Errorf("portaltest: %s has no node in the accessibility tree at all", sel)
		}
		if err := axString(ax[0].Role, role); err != nil {
			return fmt.Errorf("portaltest: role of %s: %w", sel, err)
		}
		if err := axString(ax[0].Name, name); err != nil {
			return fmt.Errorf("portaltest: accessible name of %s: %w", sel, err)
		}
		return nil
	})
}

// axString unwraps one accessibility value into out. The protocol carries the computed value as raw
// JSON, so it arrives quoted; decoding it is what tells a name that is genuinely the empty string
// apart from one that was never computed, which is the whole distinction the caller asserts on.
func axString(value *accessibility.Value, out *string) error {
	if value == nil || len(value.Value) == 0 {
		*out = ""
		return nil
	}
	return json.Unmarshal([]byte(value.Value), out)
}
