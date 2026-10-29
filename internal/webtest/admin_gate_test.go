// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
)

// adminPages are the two pages whose whole content is administration, named here the way a test has
// to: by the path a person types. web/js/admin-pages.js is the declaration the product reads, and
// this list exists to fail if the two disagree -- a page gated there and not covered here would
// pass unseen.
var adminPages = []struct {
	path      string
	component string
	// marker is something only the real page renders, so "the component did not mount" is measured
	// against what a person would have been offered.
	marker string
}{
	{path: "/users.html", component: "peart-user-list", marker: `peart-user-list .peart-list-toolbar button`},
	{path: "/settings.html", component: "peart-installation-settings", marker: `peart-installation-settings form`},
}

// TestAdminPagesRefuseANonAdminBeforeOfferingAnything is criteria 1 and 2 of task
// THE-ADMIN-PAGE-REFUSES-BEFORE-IT-OFFERS. A pentester who typed /users.html used to be served the
// whole invite form, including the control that grants the administrator role, and only met the
// refusal on submit; a real pentest of this product reported that as a finding.
//
// The assertion that matters is the third one: the page component is not in the DOM at all. Hidden
// would still have fetched, and what this task promises is that nothing administrative is even
// asked for.
func TestAdminPagesRefuseANonAdminBeforeOfferingAnything(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()
	watcher := NewWatcher(ctx, t)

	for _, page := range adminPages {
		t.Run("a pentester on "+page.path, func(t *testing.T) {
			var seen struct {
				Refusals   int `json:"refusals"`
				Components int `json:"components"`
				Markers    int `json:"markers"`
			}
			if err := browserrun.Run(ctx,
				LoginAs(app.BaseURL(), app.Demo.Pentester),
				chromedp.Navigate(app.BaseURL()+page.path),
				WaitFor("the refusal to render for a non-administrator",
					`(() => {
						const el = document.querySelector(".peart-admin-refusal");
						return {done: !!el, seen: {text: (el?.textContent ?? "").trim().slice(0, 80)}};
					})()`),
				chromedp.Evaluate(fmt.Sprintf(`({
					refusals: document.querySelectorAll(".peart-admin-refusal").length,
					components: document.querySelectorAll(%q).length,
					markers: document.querySelectorAll(%q).length,
				})`, page.component, page.marker), &seen),
			); err != nil {
				t.Fatalf("chromedp.Run: %v", err)
			}
			if seen.Refusals != 1 {
				t.Errorf("refusal elements = %d, want exactly 1", seen.Refusals)
			}
			if seen.Components != 0 {
				t.Errorf("%s is in the DOM %d time(s) for a pentester, want 0: hiding it would still"+
					" have let its connectedCallback fetch", page.component, seen.Components)
			}
			if seen.Markers != 0 {
				t.Errorf("the page still offers %q to a pentester (%d found)", page.marker, seen.Markers)
			}
		})
	}

	watcher.Assert(t)
}

// TestAdminPagesStillWorkForAnAdmin is criterion 3, and it is the fence: a gate that refused
// everybody would pass the test above and break the product.
func TestAdminPagesStillWorkForAnAdmin(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()
	watcher := NewWatcher(ctx, t)

	for _, page := range adminPages {
		t.Run("an administrator on "+page.path, func(t *testing.T) {
			var refusals int
			if err := browserrun.Run(ctx,
				LoginAs(app.BaseURL(), app.Demo.Admin),
				chromedp.Navigate(app.BaseURL()+page.path),
				// The marker, not merely the component element: mounting it and having it fail to
				// load would leave the tag in the DOM and the page useless.
				chromedp.WaitVisible(page.marker, chromedp.ByQuery),
				chromedp.Evaluate(`document.querySelectorAll(".peart-admin-refusal").length`, &refusals),
			); err != nil {
				t.Fatalf("chromedp.Run: %v", err)
			}
			if refusals != 0 {
				t.Errorf("an administrator sees %d refusal(s) on %s, want none", refusals, page.path)
			}
		})
	}

	watcher.Assert(t)
}

// TestAdminMenuEntriesFollowTheSameDeclaration is criterion 4. The menu and the gate read one array
// now, so this also says that sharing it did not change what the menu shows.
func TestAdminMenuEntriesFollowTheSameDeclaration(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()
	watcher := NewWatcher(ctx, t)

	count := `({
		users: document.querySelectorAll('peart-nav a[href="/users.html"]').length,
		settings: document.querySelectorAll('peart-nav a[href="/settings.html"]').length,
	})`
	var asAdmin, asPentester struct {
		Users    int `json:"users"`
		Settings int `json:"settings"`
	}
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/"),
		WaitFor("the administration section to render for an administrator",
			`(() => {
				const n = document.querySelectorAll('peart-nav a[href="/users.html"]').length;
				return {done: n > 0, seen: {entries: n}};
			})()`),
		chromedp.Evaluate(count, &asAdmin),
	); err != nil {
		t.Fatalf("chromedp.Run (admin menu): %v", err)
	}
	if asAdmin.Users != 1 || asAdmin.Settings != 1 {
		t.Errorf("administrator menu = %+v, want one entry each", asAdmin)
	}

	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Pentester),
		chromedp.Navigate(app.BaseURL()+"/"),
		// Waiting for the menu itself to have rendered something, so the absence below is read
		// after the nav exists and not before it.
		WaitFor("the navigation to render for a pentester",
			`(() => {
				const n = document.querySelectorAll("peart-nav a").length;
				return {done: n > 0, seen: {links: n}};
			})()`),
		chromedp.Evaluate(count, &asPentester),
	); err != nil {
		t.Fatalf("chromedp.Run (pentester menu): %v", err)
	}
	if asPentester.Users != 0 || asPentester.Settings != 0 {
		t.Errorf("pentester menu = %+v, want neither entry", asPentester)
	}

	watcher.Assert(t)
}

// TestARoleRefusalReachesTheScreenInTheCatalogue is criterion 5: a 403 from the server reaches the
// form in the catalogue's own words rather than in the API's English prose.
//
// It used to drive that through the create-asset form, which a pentester really was shown. Task
// THE-CONTROL-ASKS-WHAT-THE-ROUTE-REQUIRES (etapa 2) is the separate task the old comment here
// pointed at, and it took that form away, leaving this test with no control it could click. So the
// screen is put back into the state this message exists for, by hand and on purpose: a page that
// was drawn for an administrator whose session is no longer one. That is a real state, reached
// whenever a role is withdrawn under an open page, and it is the only one left that can make this
// particular refusal arrive at a form.
//
// Forcing _isAdmin is sound here precisely because the gate is cosmetic. The refusal under test is
// the server's, and hiding a control never was the thing that produced it.
func TestARoleRefusalReachesTheScreenInTheCatalogue(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()
	watcher := NewWatcher(ctx, t)

	var message string
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Pentester),
		chromedp.Navigate(app.BaseURL()+"/engagement.html?id="+app.Demo.EngagementID),
		OpenEngagementAssets(),
		// After the session has answered and not before: _loadSession writes _isAdmin when it
		// resolves, so forcing the flag first is a value the load then overwrites. Setting it
		// early passed in isolation and timed out inside the full suite, which is the same race
		// read from the other side.
		waitForEngagementDetailRole(),
		chromedp.Evaluate(`(() => {
			const el = document.querySelector("peart-engagement-detail");
			if (el) el._isAdmin = true;
			return el !== null;
		})()`, nil),
		chromedp.WaitVisible(`#new-asset-name`, chromedp.ByQuery),
		setInputValue(`#new-asset-name`, "Ativo que o servidor vai recusar"),
		ClickWhenStill(`.peart-admin-create-form button[type="submit"]`),
		WaitFor("the refusal to reach the form", `(() => {
			const el = document.querySelector(".peart-admin-create-form .peart-setup-error");
			const text = (el?.textContent ?? "").trim();
			return {done: text.length > 0, seen: {text}};
		})()`),
		chromedp.Evaluate(
			`(document.querySelector(".peart-admin-create-form .peart-setup-error")?.textContent ?? "").trim()`,
			&message),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}

	// The catalogue's own string for this locale, read from the catalogue the page loaded rather
	// than written out here: asserting the sentence would make this a test of the copywriting.
	var fromCatalogue string
	awaitPromise := func(ep *runtime.EvaluateParams) *runtime.EvaluateParams { return ep.WithAwaitPromise(true) }
	if err := browserrun.Run(ctx, chromedp.Evaluate(
		`(async () => (await import("/js/i18n.js")).t("problem.forbidden"))()`, &fromCatalogue,
		awaitPromise)); err != nil {
		t.Fatalf("read the catalogue entry: %v", err)
	}
	if fromCatalogue == "" {
		t.Fatal("the catalogue has no problem.forbidden, so this assertion would pass for the wrong reason")
	}
	if message != fromCatalogue {
		t.Errorf("the form shows %q, want the catalogue's %q", message, fromCatalogue)
	}
	// And specifically not the server's own English prose, which is what reached the screen before.
	if strings.Contains(message, "this role cannot access this route") {
		t.Errorf("the server's own detail reached the screen: %q", message)
	}

	watcher.Assert(t)
}
