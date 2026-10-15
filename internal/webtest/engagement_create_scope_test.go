// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
	"github.com/mentesan/peart/internal/store"
)

// seedMethodology gives the create dialog's own picker something real to bind. The demo fixture
// carries none, and a picker with no options cannot prove that choosing one binds it.
func seedMethodology(t *testing.T, app *App) store.Methodology {
	t.Helper()
	m, err := app.Store.CreateMethodology(context.Background(), store.MethodologyInput{
		Slug: "webtest-baseline", Title: "Webtest Baseline Methodology", Version: "1.0",
	})
	if err != nil {
		t.Fatalf("webtest: seed a methodology: %v", err)
	}
	return m
}

// countEngagements is how the all-or-nothing assertions are made: the number of engagements that
// exist, never the look of a button. A disabled-looking control that still submits would satisfy
// any assertion about appearance and still create the second engagement.
func countEngagements(t *testing.T, app *App) int {
	t.Helper()
	items, err := app.Store.ListEngagements(context.Background(), store.EngagementFilter{}, "", 100)
	if err != nil {
		t.Fatalf("ListEngagements: %v", err)
	}
	return len(items)
}

// openCreateDialog logs in as the administrator, lands on the portfolio and opens the create
// dialog, which is where every test in this file starts.
func openCreateDialog(app *App) chromedp.Tasks {
	return chromedp.Tasks{
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL() + "/"),
		WaitFor("the portfolio's own new engagement button", `(() => {
			const btn = Array.from(document.querySelectorAll("button"))
				.find((b) => b.textContent.trim().toLowerCase().includes("engagement"));
			return {
				done: !!btn,
				seen: Array.from(document.querySelectorAll("button")).map((b) => b.textContent.trim()).join(" | "),
			};
		})()`),
		ClickFoundSeeing("the new engagement button",
			`Array.from(document.querySelectorAll("button"))
				.find((b) => b.textContent.trim().toLowerCase().includes("engagement"))`,
			`Array.from(document.querySelectorAll("button")).map((b) => b.textContent.trim()).join(" | ")`),
		// The wait is for a dialog that can actually be submitted, not merely for one that is on
		// screen, and the client picker is what separates the two (task
		// THE-CREATE-DIALOG-FLAKE-GETS-A-MECHANISM).
		//
		// The picker is `required` and its options come from a fetch in the component's own
		// connectedCallback. The dialog's markup, title field included, renders before that fetch
		// lands, so waiting for the title field is satisfied while the picker still holds zero
		// options. Clicking submit there does not submit: constraint validation refuses the form,
		// no submit event is dispatched, no request leaves, and nothing is written anywhere the
		// test can read -- an `invalid` event is not an application error, so the dialog shows no
		// message and the page stays exactly where it was. That is the whole of the intermittent
		// failure this helper used to produce about once in thirty runs.
		//
		// The option count is read from the DOM on purpose. The component's own _clients and
		// _clientId are assigned in the same tick, so _clientId is already set while Lit's own
		// re-render is still pending and the <select> is still empty: an earlier triage read that
		// state, found it populated, and concluded there was no race. The state was right and the
		// DOM was behind it. Only the DOM can answer whether this form can be submitted.
		//
		// It waits for the client picker and for no other. The methodology picker has the same race
		// and is deliberately not waited for here: this helper opens the dialog for five tests, and
		// one of them creates an engagement with nothing but a title and a client. On a database with
		// no methodology seeded that wait would never finish, so a shared wait demanding what a single
		// caller needs is how a helper becomes slow and brittle for everybody. The place that knows a
		// value must exist is the place that writes it, which is why selectValue waits instead
		// (task THE-PICKER-IS-SET-ONLY-WHEN-IT-HAS-THE-OPTION).
		WaitFor("the create dialog's own title field and a client picker with options", `(() => {
			const dlg = document.querySelector("dialog.peart-portfolio-create-dialog[open]");
			const client = dlg && dlg.querySelector("#portfolio-create-client");
			return {
				done: !!dlg && !!dlg.querySelector("#portfolio-create-title") && !!client && client.options.length > 0,
				seen: dlg
					? {
						clientOptions: client ? client.options.length : "no client picker",
						text: dlg.textContent.replace(/\s+/g, " ").trim().slice(0, 160),
					}
					: "no dialog open",
			};
		})()`),
	}
}

// submitCreateDialog clicks the dialog's own submit. Found by type rather than by text, because the
// label is a shared "Save" that several dialogs use.
func submitCreateDialog() chromedp.Action {
	return ClickFoundSeeing("the create dialog's submit button",
		`document.querySelector('dialog.peart-portfolio-create-dialog[open] button[type="submit"]')`,
		`Array.from(document.querySelectorAll("dialog.peart-portfolio-create-dialog[open] button"))
			.map((b) => b.textContent.trim()).join(" | ")`)
}

// selectValue picks value in a <select>, waiting for that option to exist before writing it.
//
// The wait is the point. These pickers are filled from fetches the component fires in its own
// connectedCallback, and the dialog renders before those answer, so a <select> can be on the screen
// with zero options in it. Writing to it then does not throw: the assignment is dropped, value stays
// empty, the change event fires anyway, and the component records nothing. The test carries on and
// fails much later comparing what the database stored, reporting a wrong link and saying nothing
// about a picker that was empty four steps earlier (task THE-PICKER-IS-SET-ONLY-WHEN-IT-HAS-THE-OPTION).
//
// That is the exact shape docs/mutation-testing-conventions.md calls an assertion satisfied by the
// wrong state: writing to an empty picker used to be indistinguishable from writing to a full one.
//
// The change event is dispatched because that is what the component listens for; setting .value
// alone leaves the element looking right and the component's own state untouched. And the assignment
// is read back, because an assignment that did not take is not a success worth passing silently.
func selectValue(selector, value string) chromedp.Action {
	return WaitFor(fmt.Sprintf("the option %q to exist in %s", value, selector), fmt.Sprintf(`(() => {
		const el = document.querySelector(%s);
		if (!el) { return {done: false, seen: "no element matches " + %s}; }
		const values = Array.from(el.options).map((o) => o.value);
		if (!values.includes(%s)) { return {done: false, seen: {options: values.length, values: values}}; }
		el.value = %s;
		el.dispatchEvent(new Event("change", { bubbles: true }));
		return {done: el.value === %s, seen: {assigned: el.value, options: values.length, values: values}};
	})()`, jsString(selector), jsString(selector), jsString(value), jsString(value), jsString(value)))
}

// selectValueTheServerRefuses offers a value the picker never would, then picks it: the way to drive
// a form into a server-side refusal from a browser that would not otherwise let you.
//
// A separate helper with its own name rather than a flag on selectValue, because the name at the
// call site is what tells the next reader that the odd value is the point of the test and not a
// mistake in it. It also carries the option injection that both callers used to spell out inline,
// six lines of JS duplicated in two places, where a copy could drift from its twin unnoticed.
func selectValueTheServerRefuses(selector, value string) chromedp.Action {
	return chromedp.Tasks{
		chromedp.Evaluate(fmt.Sprintf(`(() => {
			const sel = document.querySelector(%s);
			const opt = document.createElement("option");
			opt.value = %s;
			opt.textContent = %s;
			sel.appendChild(opt);
		})()`, jsString(selector), jsString(value), jsString(value)), nil),
		selectValue(selector, value),
	}
}

// TestCreateEngagementWithFirstAssetAndMethodologyOverBrowser is criterion 1, plus criterion 4a: a
// complete success redirects, and shows no outcome panel on the way out. Both halves matter --
// after the addendum the redirect is conditional, so "it navigated" is now a claim about which
// branch ran, not a given.
func TestCreateEngagementWithFirstAssetAndMethodologyOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	methodology := seedMethodology(t, app)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var landed string
	var sawOutcome bool
	if err := browserrun.Run(ctx,
		openCreateDialog(app),
		setInputValue(`#portfolio-create-title`, "Engajamento com escopo"),
		setInputValue(`#portfolio-create-asset-name`, "alvo-inicial.exemplo.test"),
		selectValue(`#portfolio-create-asset-kind`, "web_app"),
		selectValue(`#portfolio-create-methodology`, methodology.ID),
		submitCreateDialog(),
		WaitFor("the new engagement's own dashboard, which is the confirmation", `(() => ({
			done: window.location.pathname === "/engagement.html",
			seen: {at: window.location.href, dialog: !!document.querySelector("dialog.peart-portfolio-create-dialog[open]")},
		}))()`),
		chromedp.Location(&landed),
		chromedp.Evaluate(`!!document.querySelector(".peart-portfolio-create-outcome-go")`, &sawOutcome),
	); err != nil {
		t.Fatalf("chromedp.Run (create an engagement with its first asset and a methodology): %v", err)
	}

	// Criterion 4a: the outcome panel belongs to the failure branch only.
	if sawOutcome {
		t.Error("the outcome panel was rendered on a submit where everything succeeded")
	}

	items := findEngagementByTitle(t, app, "Engajamento com escopo")
	if !strings.Contains(landed, items.ID) {
		t.Fatalf("landed at %q, which does not name the engagement that was created (%s)", landed, items.ID)
	}

	assets, err := app.Store.ListAssets(context.Background(), items.ID)
	if err != nil {
		t.Fatalf("ListAssets: %v", err)
	}
	if len(assets) != 1 || assets[0].Name != "alvo-inicial.exemplo.test" || string(assets[0].Kind) != "web_app" {
		t.Errorf("the engagement has %d asset(s) %v, want the one the dialog was given", len(assets), assets)
	}

	bound, err := app.Store.GetEngagementMethodology(context.Background(), items.ID)
	if err != nil {
		t.Fatalf("GetEngagementMethodology: %v", err)
	}
	if bound.ID != methodology.ID {
		t.Errorf("the engagement is bound to methodology %q, want %q", bound.ID, methodology.ID)
	}
	watcher.Assert(t)
}

// TestCreateEngagementWithNothingElseStillWorksOverBrowser is criterion 2, the compatibility one:
// client and title remain the whole minimum, and leaving both new blocks alone creates a bare
// engagement with no error and no asset.
func TestCreateEngagementWithNothingElseStillWorksOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	if err := browserrun.Run(ctx,
		openCreateDialog(app),
		setInputValue(`#portfolio-create-title`, "Engajamento sem escopo ainda"),
		submitCreateDialog(),
		WaitFor("the new engagement's own dashboard", `(() => ({
			done: window.location.pathname === "/engagement.html",
			seen: {
				at: window.location.href,
				error: (document.querySelector(".peart-setup-error") || {}).textContent || null,
			},
		}))()`),
	); err != nil {
		t.Fatalf("chromedp.Run (create an engagement with nothing else): %v", err)
	}

	created := findEngagementByTitle(t, app, "Engajamento sem escopo ainda")
	assets, err := app.Store.ListAssets(context.Background(), created.ID)
	if err != nil {
		t.Fatalf("ListAssets: %v", err)
	}
	if len(assets) != 0 {
		t.Errorf("the engagement was created with %d asset(s), want none: the block was left empty", len(assets))
	}
	if _, err := app.Store.GetEngagementMethodology(context.Background(), created.ID); err == nil {
		t.Error("a methodology is bound although the picker was left alone")
	}
	watcher.Assert(t)
}

// TestCreateEngagementHalfAnAssetIsRefusedOverBrowser is criterion 4f. The all-or-nothing rule is
// asserted in both directions -- a name with no kind and a kind with no name -- and the thing
// asserted is that NOTHING was created, not that a message appeared. A form that shows an error and
// posts anyway satisfies the message check and is the defect.
func TestCreateEngagementHalfAnAssetIsRefusedOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	before := countEngagements(t, app)

	// Name with no kind.
	var nameOnlyError string
	if err := browserrun.Run(ctx,
		openCreateDialog(app),
		setInputValue(`#portfolio-create-title`, "Meio ativo, so o nome"),
		setInputValue(`#portfolio-create-asset-name`, "alvo.exemplo.test"),
		submitCreateDialog(),
		WaitFor("the form's own refusal of a name with no kind", `(() => {
			const err = document.querySelector("dialog.peart-portfolio-create-dialog[open] .peart-setup-error");
			return {
				done: !!err,
				seen: {
					at: window.location.pathname,
					dialog: (document.querySelector("dialog.peart-portfolio-create-dialog[open]") || {}).textContent,
				},
			};
		})()`),
		chromedp.Text(`dialog.peart-portfolio-create-dialog[open] .peart-setup-error`, &nameOnlyError, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (submit a name with no kind): %v", err)
	}
	if strings.TrimSpace(nameOnlyError) == "" {
		t.Error("a name with no kind produced no message")
	}
	if got := countEngagements(t, app); got != before {
		t.Fatalf("engagements went from %d to %d: a refused form still called the server. The block is"+
			" checked before anything goes out, or the refusal is decoration", before, got)
	}

	// Kind with no name, in the same dialog: clear the name and choose a kind.
	var kindOnlyError string
	if err := browserrun.Run(ctx,
		setInputValue(`#portfolio-create-asset-name`, ""),
		selectValue(`#portfolio-create-asset-kind`, "api"),
		submitCreateDialog(),
		WaitFor("the form's own refusal of a kind with no name", `(() => {
			const err = document.querySelector("dialog.peart-portfolio-create-dialog[open] .peart-setup-error");
			return {
				done: !!err,
				seen: {
					at: window.location.pathname,
					dialog: (document.querySelector("dialog.peart-portfolio-create-dialog[open]") || {}).textContent,
				},
			};
		})()`),
		chromedp.Text(`dialog.peart-portfolio-create-dialog[open] .peart-setup-error`, &kindOnlyError, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (submit a kind with no name): %v", err)
	}
	if strings.TrimSpace(kindOnlyError) == "" {
		t.Error("a kind with no name produced no message: silently dropping the chosen kind throws away" +
			" something the person did say")
	}
	if got := countEngagements(t, app); got != before {
		t.Fatalf("engagements went from %d to %d on a kind with no name", before, got)
	}
	watcher.Assert(t)
}

// TestCreateEngagementPartialFailureStaysAndReportsOverBrowser is criteria 4b, 4c and 4d together,
// because they are three claims about one state and separating them would mean provoking it three
// times.
//
// The failure is provoked by putting a kind the server does not know into the select. That is not a
// contrived detour: the asset endpoint's own refusals are an empty name, an unrecognised kind, and
// "other" with nothing beside it, and the first and third are exactly what the dialog now checks
// before calling. An unrecognised kind is the one shape that gets past the form and is refused by
// the server, which is precisely the state contract 6 is about -- and the message the person reads
// has to be the server's, not one this element invented.
func TestCreateEngagementPartialFailureStaysAndReportsOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var outcomeText, at string
	if err := browserrun.Run(ctx,
		openCreateDialog(app),
		setInputValue(`#portfolio-create-title`, "Engajamento com ativo recusado"),
		setInputValue(`#portfolio-create-asset-name`, "alvo.exemplo.test"),
		selectValueTheServerRefuses(`#portfolio-create-asset-kind`, "nao_e_um_tipo"),
		submitCreateDialog(),
		WaitFor("the outcome panel, with the browser still on the portfolio", `(() => {
			const go = document.querySelector(".peart-portfolio-create-outcome-go");
			return {
				done: !!go,
				seen: {
					at: window.location.pathname,
					dialog: (document.querySelector("dialog.peart-portfolio-create-dialog[open]") || {}).textContent,
				},
			};
		})()`),
		chromedp.Location(&at),
		chromedp.Text(`dialog.peart-portfolio-create-dialog[open]`, &outcomeText, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (provoke a refused asset): %v", err)
	}

	// 4b: still here.
	if !strings.HasSuffix(at, "/") {
		t.Errorf("the browser is at %q: a partial failure must not navigate away from where the"+
			" action was taken, because the message has nowhere to survive to", at)
	}
	created := findEngagementByTitle(t, app, "Engajamento com ativo recusado")
	if assets, err := app.Store.ListAssets(context.Background(), created.ID); err != nil {
		t.Fatalf("ListAssets: %v", err)
	} else if len(assets) != 0 {
		t.Errorf("the engagement has %d asset(s), want none: the server refused this one", len(assets))
	}
	// The server's own reason, not a sentence this element made up.
	if !strings.Contains(strings.ToLower(outcomeText), "kind") {
		t.Errorf("the outcome does not carry the server's reason: %q", outcomeText)
	}

	// 4c: the dialog is a report now, and a second submit creates nothing.
	afterFirst := countEngagements(t, app)
	if err := browserrun.Run(ctx,
		chromedp.Evaluate(`(() => {
			const dlg = document.querySelector("dialog.peart-portfolio-create-dialog[open]");
			const submit = dlg && dlg.querySelector('button[type="submit"]');
			const form = dlg && dlg.querySelector("form");
			if (submit) { submit.click(); }
			if (form) { form.dispatchEvent(new Event("submit", {bubbles: true, cancelable: true})); }
		})()`, nil),
		WaitFor("the outcome panel still being what the dialog shows", `(() => ({
			done: !!document.querySelector(".peart-portfolio-create-outcome-go"),
			seen: (document.querySelector("dialog.peart-portfolio-create-dialog[open]") || {}).textContent,
		}))()`),
	); err != nil {
		t.Fatalf("chromedp.Run (try to submit the outcome panel): %v", err)
	}
	if got := countEngagements(t, app); got != afterFirst {
		t.Errorf("engagements went from %d to %d: the dialog accepted another submit after the"+
			" engagement already existed, which is how one click too many becomes two engagements",
			afterFirst, got)
	}

	// 4d: the way out leads to the engagement that does exist.
	var landed string
	if err := browserrun.Run(ctx,
		ClickWhenStill(`.peart-portfolio-create-outcome-go`),
		WaitFor("the created engagement's own dashboard", `(() => ({
			done: window.location.pathname === "/engagement.html",
			seen: window.location.href,
		}))()`),
		chromedp.Location(&landed),
	); err != nil {
		t.Fatalf("chromedp.Run (follow the way out): %v", err)
	}
	if !strings.Contains(landed, created.ID) {
		t.Errorf("the way out landed at %q, which does not name the engagement that was created (%s)",
			landed, created.ID)
	}
	watcher.Assert(t)
}

// TestCreateEngagementDismissedAfterPartialFailureShowsItOverBrowser is criterion 4e, and it is the
// quiet half of the same defect: someone who closes the dialog instead of reading it must still see
// that something was created, or the portfolio looks exactly as it did before a real engagement
// appeared in the database.
func TestCreateEngagementDismissedAfterPartialFailureShowsItOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	const title = "Engajamento que some da lista"
	if err := browserrun.Run(ctx,
		openCreateDialog(app),
		setInputValue(`#portfolio-create-title`, title),
		setInputValue(`#portfolio-create-asset-name`, "alvo.exemplo.test"),
		selectValueTheServerRefuses(`#portfolio-create-asset-kind`, "nao_e_um_tipo"),
		submitCreateDialog(),
		WaitFor("the outcome panel", `(() => ({
			done: !!document.querySelector(".peart-portfolio-create-outcome-go"),
			seen: (document.querySelector("dialog.peart-portfolio-create-dialog[open]") || {}).textContent,
		}))()`),
		// Escape, not the dismiss button: the ways out that no button owns are the ones a handler
		// bound to a click would miss.
		chromedp.KeyEvent("\x1b"),
		// The listing, not document.body: the closed dialog is still in the DOM and still carries the
		// title in its own outcome text, so a body-wide search passes without the list ever
		// refreshing. It did, until the mutation that was supposed to break this left it green.
		WaitFor("the new engagement in the portfolio listing behind the dialog", `(() => {
			const open = !!document.querySelector("dialog.peart-portfolio-create-dialog[open]");
			const list = document.querySelector(".peart-portfolio-engagements-card");
			return {
				done: !open && !!list && list.textContent.includes(`+jsString(title)+`),
				seen: {
					dialogOpen: open,
					list: list ? list.textContent.replace(/\s+/g, " ").trim().slice(0, 400) : "no listing",
				},
			};
		})()`),
	); err != nil {
		t.Fatalf("chromedp.Run (dismiss the outcome and look for the engagement): %v", err)
	}
	watcher.Assert(t)
}

// findEngagementByTitle is the server-side lookup every assertion here ends at: what the database
// holds, never what the screen drew.
func findEngagementByTitle(t *testing.T, app *App, title string) store.EngagementListItem {
	t.Helper()
	items, err := app.Store.ListEngagements(context.Background(), store.EngagementFilter{}, "", 100)
	if err != nil {
		t.Fatalf("ListEngagements: %v", err)
	}
	for _, it := range items {
		if it.Title == title {
			return it
		}
	}
	t.Fatalf("no engagement titled %q exists; the database holds %d", title, len(items))
	return store.EngagementListItem{}
}
