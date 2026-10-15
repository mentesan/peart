// SPDX-License-Identifier: AGPL-3.0-only

package portaltest

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
	"github.com/mentesan/peart/internal/auth"
	"github.com/mentesan/peart/internal/browserprofile"
	"github.com/mentesan/peart/internal/browserrun"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
	"github.com/mentesan/peart/internal/webtest"
)

func newBrowserContext(t *testing.T) (context.Context, *webtest.Watcher) {
	t.Helper()
	webtest.RequireChrome(t)
	// An allocator of this suite's own, cancelled here, which is what internal/webtest has always
	// done and this constructor did not (task THE-SUITE-TAKES-ITS-PROFILE-DIRECTORY-WITH-IT). It is
	// needed to pass the profile option at all, and it makes the two browser suites build their
	// context the same way.
	//
	// It is not, on its own, what stopped the leak: measured, giving this constructor its own
	// allocator and cancelling it left 20 directories behind where there had been 16. The cancel does
	// wait for chromedp's own removal goroutine; that goroutine is simply failing.
	// The profile directory is this suite's, not chromedp's, for the reason browserprofile.New
	// documents at length: chromedp's own removal loses a race against the last files the browser
	// writes, and swallows the error.
	//
	// Registered before allocCancel so that t.Cleanup's reverse order runs it after: the browser has
	// to be reaped before its profile can go.
	profileDir, removeProfile := browserprofile.New()
	t.Cleanup(removeProfile)

	opts := chromedp.DefaultExecAllocatorOptions[:]
	if profileDir != "" {
		opts = append(opts, chromedp.UserDataDir(profileDir))
	}
	allocCtx, allocCancel := chromedp.NewExecAllocator(context.Background(), opts...)
	t.Cleanup(allocCancel)

	ctx, cancel := chromedp.NewContext(allocCtx)
	t.Cleanup(cancel)
	ctx, cancel = context.WithTimeout(ctx, webtest.BrowserTestTimeout)
	t.Cleanup(cancel)
	watcher := webtest.NewWatcher(ctx, t)
	return ctx, watcher
}

// ---------------------------------------------------------------------------------------------
// Step 1: authentication
// ---------------------------------------------------------------------------------------------

// TestLoginNoTOTPRedirectsToEngagementList is docs/ux-flows.md section 9 step 1's simple path.
func TestLoginNoTOTPRedirectsToEngagementList(t *testing.T) {
	webtest.RequireChrome(t)
	app := New(t)
	ctx, watcher := newBrowserContext(t)

	var url string
	if err := browserrun.Run(ctx,
		LoginViaUI(app.BaseURL(), app.Demo.TenantA.Email, app.Demo.TenantA.Password),
		chromedp.Location(&url),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	if !strings.HasSuffix(url, "/") {
		t.Errorf("url after login = %q, want the engagement list at the origin root", url)
	}
	watcher.Assert(t)
}

// TestLoginTOTPRedirectsToEngagementList is step 1's second factor path.
func TestLoginTOTPRedirectsToEngagementList(t *testing.T) {
	webtest.RequireChrome(t)
	app := New(t)
	ctx, watcher := newBrowserContext(t)

	var url string
	if err := browserrun.Run(ctx,
		CompleteTotpLoginViaUI(app.BaseURL(), app.Demo.TenantA.TOTPEmail, app.Demo.TenantA.TOTPPassword, app.Demo.TenantA.TOTPSecret),
		chromedp.Location(&url),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	if !strings.HasSuffix(url, "/") {
		t.Errorf("url after TOTP login = %q, want the engagement list at the origin root", url)
	}
	watcher.Assert(t)
}

// TestLoginKeyboardOnlyOverBrowser mirrors internal/webtest's own TestLoginKeyboardOnlyOverBrowser:
// PeartLoginForm (web/portal/js/components/login-form.js) is the same single-submit-button <form>
// pattern as the internal surface's copy, so a real Enter keypress -- not a click on the submit
// button -- must submit both the credentials step and the TOTP step, reaching the engagement list
// with the keyboard alone.
func TestLoginKeyboardOnlyOverBrowser(t *testing.T) {
	webtest.RequireChrome(t)
	app := New(t)
	ctx, watcher := newBrowserContext(t)

	var url string
	if err := browserrun.Run(ctx,
		chromedp.Navigate(app.BaseURL()+"/login.html"),
		chromedp.WaitVisible(`input[name="email"]`, chromedp.ByQuery),
		chromedp.SendKeys(`input[name="email"]`, app.Demo.TenantA.TOTPEmail, chromedp.ByQuery),
		chromedp.SendKeys(`input[name="password"]`, app.Demo.TenantA.TOTPPassword, chromedp.ByQuery),
		// A real Enter keypress dispatched at the focused field, not a click on the submit button:
		// this is what actually proves the single-submit-button <form> honours Enter.
		chromedp.KeyEvent(kb.Enter),
		chromedp.WaitVisible(`input[name="code"]`, chromedp.ByQuery),
		chromedp.SendKeys(`input[name="code"]`, auth.GenerateTOTP(app.Demo.TenantA.TOTPSecret, time.Now()), chromedp.ByQuery),
		chromedp.KeyEvent(kb.Enter),
		chromedp.WaitVisible(`peart-engagement-list`, chromedp.ByQuery),
		chromedp.Location(&url),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	if !strings.HasSuffix(url, "/") {
		t.Errorf("url after keyboard-only login = %q, want the engagement list at the origin root", url)
	}
	watcher.Assert(t)
}

// TestLoginWrongPasswordShowsErrorAndDoesNotRedirect is also task U-12's own required proof: the
// error paragraph a failed login renders (BaseElement.formError, web/portal/js/base.js) must carry
// role="alert" so a screen reader announces it, not merely appear silently on screen. Querying by
// [role="alert"] rather than by class proves the attribute is actually present, not just assumed
// from the class name.
func TestLoginWrongPasswordShowsErrorAndDoesNotRedirect(t *testing.T) {
	webtest.RequireChrome(t)
	app := New(t)
	ctx, watcher := newBrowserContext(t)

	var errorText, url string
	if err := browserrun.Run(ctx,
		chromedp.Navigate(app.BaseURL()+"/login.html"),
		chromedp.WaitVisible(`input[name="email"]`, chromedp.ByQuery),
		chromedp.SendKeys(`input[name="email"]`, app.Demo.TenantA.Email, chromedp.ByQuery),
		chromedp.SendKeys(`input[name="password"]`, "wrong password entirely", chromedp.ByQuery),
		webtest.ClickWhenStill(`button[type="submit"]`),
		chromedp.WaitVisible(`[role="alert"]`, chromedp.ByQuery),
		chromedp.Text(`[role="alert"]`, &errorText, chromedp.ByQuery),
		chromedp.Location(&url),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	if errorText == "" {
		t.Error("no error message shown for a wrong password")
	}
	if !strings.HasSuffix(url, "/login.html") {
		t.Errorf("url after failed login = %q, want to stay on /login.html", url)
	}
	watcher.Assert(t)
}

// TestUnauthenticatedVisitRedirectsToLogin proves the client-side guard every protected page
// relies on (peart-header-identity): a page loaded with no session cookie at all bounces to
// /login.html before showing anything.
func TestUnauthenticatedVisitRedirectsToLogin(t *testing.T) {
	webtest.RequireChrome(t)
	app := New(t)
	ctx, watcher := newBrowserContext(t)

	var url string
	if err := browserrun.Run(ctx,
		chromedp.Navigate(app.BaseURL()+"/"),
		chromedp.WaitVisible(`input[name="email"]`, chromedp.ByQuery),
		chromedp.Location(&url),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	if !strings.HasSuffix(url, "/login.html") {
		t.Errorf("url = %q, want redirected to /login.html", url)
	}
	watcher.Assert(t)
}

// ---------------------------------------------------------------------------------------------
// Step 2: engagement list
// ---------------------------------------------------------------------------------------------

func TestEngagementListShowsOnlyOwnEngagement(t *testing.T) {
	webtest.RequireChrome(t)
	app := New(t)
	ctx, watcher := newBrowserContext(t)
	cookie := app.LoginCookie(t, app.Demo.TenantA.Email, app.Demo.TenantA.Password)

	var pageText string
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), cookie),
		chromedp.Navigate(app.BaseURL()+"/"),
		chromedp.WaitVisible(`.peart-engagement-card`, chromedp.ByQuery),
		chromedp.Text(`.app-content`, &pageText, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	if !strings.Contains(pageText, "acme") {
		t.Errorf("page does not mention tenant A's own engagement: %q", pageText)
	}
	if strings.Contains(pageText, "beta") {
		t.Errorf("page mentions tenant B's engagement, want it invisible: %q", pageText)
	}
	watcher.Assert(t)
}

func TestEngagementListShowsIdentityAndLogsOut(t *testing.T) {
	webtest.RequireChrome(t)
	app := New(t)
	ctx, watcher := newBrowserContext(t)
	cookie := app.LoginCookie(t, app.Demo.TenantA.Email, app.Demo.TenantA.Password)

	var identityText, urlAfterLogout string
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), cookie),
		chromedp.Navigate(app.BaseURL()+"/"),
		chromedp.WaitVisible(`.app-header-identity`, chromedp.ByQuery),
		chromedp.Text(`.app-header-identity`, &identityText, chromedp.ByQuery),
		webtest.ClickWhenStill(`.app-header-identity button`),
		chromedp.WaitVisible(`input[name="email"]`, chromedp.ByQuery),
		chromedp.Location(&urlAfterLogout),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	if !strings.Contains(identityText, "acme") {
		t.Errorf("identity text = %q, want it to name the client", identityText)
	}
	if !strings.HasSuffix(urlAfterLogout, "/login.html") {
		t.Errorf("url after logout = %q, want /login.html", urlAfterLogout)
	}
	watcher.Assert(t)
}

// ---------------------------------------------------------------------------------------------
// Steps 3 and 6: engagement detail, findings and reports
// ---------------------------------------------------------------------------------------------

func TestEngagementDetailShowsScopeAssetsAndFindings(t *testing.T) {
	webtest.RequireChrome(t)
	app := New(t)
	ctx, watcher := newBrowserContext(t)
	cookie := app.LoginCookie(t, app.Demo.TenantA.Email, app.Demo.TenantA.Password)

	var pageText string
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), cookie),
		chromedp.Navigate(app.BaseURL()+"/engagement.html?id="+app.Demo.TenantA.EngagementID),
		chromedp.WaitVisible(`.peart-table`, chromedp.ByQuery),
		chromedp.Text(`.app-content`, &pageText, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	if !strings.Contains(pageText, "acme.example.com") {
		t.Errorf("page does not show the engagement's own asset: %q", pageText)
	}
	if !strings.Contains(pageText, "Injeção de SQL") {
		t.Errorf("page does not show the published finding: %q", pageText)
	}
	if strings.Contains(pageText, "Rascunho nunca publicado") {
		t.Errorf("page shows the draft finding, want it invisible: %q", pageText)
	}
	watcher.Assert(t)
}

func TestEngagementDetailFindingsFilterBySeverity(t *testing.T) {
	webtest.RequireChrome(t)
	app := New(t)
	ctx, watcher := newBrowserContext(t)
	cookie := app.LoginCookie(t, app.Demo.TenantA.Email, app.Demo.TenantA.Password)

	var rowCountBefore, rowCountAfter int
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), cookie),
		chromedp.Navigate(app.BaseURL()+"/engagement.html?id="+app.Demo.TenantA.EngagementID),
		chromedp.WaitVisible(`.peart-table tbody tr`, chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelectorAll(".peart-table tbody tr").length`, &rowCountBefore),
		chromedp.SetValue(`.peart-filter-bar select:first-of-type`, "low", chromedp.ByQuery),
		chromedp.Evaluate(
			`document.querySelector(".peart-filter-bar select:first-of-type").dispatchEvent(new Event("change", {bubbles:true}))`,
			nil,
		),
		chromedp.Poll(`document.querySelectorAll(".peart-table tbody tr, .peart-list-state").length > 0`, nil),
		chromedp.Evaluate(`document.querySelectorAll(".peart-table tbody tr").length`, &rowCountAfter),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	if rowCountBefore == 0 {
		t.Fatal("no findings shown before filtering; fixture assumption broken")
	}
	if rowCountAfter != 0 {
		t.Errorf("filtering by severity=low returned %d rows, want 0 (the fixture's only published finding is high)", rowCountAfter)
	}
	watcher.Assert(t)
}

func TestEngagementDetailReportsTabShowsOnlyReleased(t *testing.T) {
	webtest.RequireChrome(t)
	app := New(t)
	ctx, watcher := newBrowserContext(t)
	cookie := app.LoginCookie(t, app.Demo.TenantA.Email, app.Demo.TenantA.Password)

	var tabText string
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), cookie),
		chromedp.Navigate(app.BaseURL()+"/engagement.html?id="+app.Demo.TenantA.EngagementID),
		chromedp.WaitVisible(`.peart-tab`, chromedp.ByQuery),
		webtest.ClickWhenStill(`.peart-tabs .peart-tab:nth-of-type(2)`),
		chromedp.WaitVisible(`.peart-report-hash`, chromedp.ByQuery),
		chromedp.Text(`.app-content`, &tabText, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	if !strings.Contains(tabText, "deadbeefcafe") {
		t.Errorf("reports tab does not show the released report's hash: %q", tabText)
	}
	watcher.Assert(t)
}

// TestEngagementDetailTabsHaveCompleteARIAStructureOverBrowser is task A11Y-TABS's own required
// proof of the static half of the WAI-ARIA tabs pattern: each tab is wired to its own panel
// (aria-controls on the tab, aria-labelledby on the panel pointing back to the tab's own id), and
// only the selected tab is a tab stop (tabindex=0) -- the other is pulled out of the default Tab
// order (tabindex=-1) so a keyboard user's next Tab leaves the tabs entirely instead of stopping on
// both. Checked once on the default findings tab and again after clicking to reports, so the rotation
// itself -- not just one static snapshot -- is what the assertions cover.
func TestEngagementDetailTabsHaveCompleteARIAStructureOverBrowser(t *testing.T) {
	webtest.RequireChrome(t)
	app := New(t)
	ctx, watcher := newBrowserContext(t)
	cookie := app.LoginCookie(t, app.Demo.TenantA.Email, app.Demo.TenantA.Password)

	var tablistRole, findingsControls, reportsControls string
	var findingsTabindexBefore, reportsTabindexBefore string
	var panelFindingsRole, panelFindingsLabelledby string
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), cookie),
		chromedp.Navigate(app.BaseURL()+"/engagement.html?id="+app.Demo.TenantA.EngagementID),
		chromedp.WaitVisible(`.peart-filter-bar`, chromedp.ByQuery),
		chromedp.AttributeValue(`.peart-tabs`, "role", &tablistRole, nil, chromedp.ByQuery),
		chromedp.AttributeValue(`#tab-findings`, "aria-controls", &findingsControls, nil, chromedp.ByQuery),
		chromedp.AttributeValue(`#tab-reports`, "aria-controls", &reportsControls, nil, chromedp.ByQuery),
		chromedp.AttributeValue(`#tab-findings`, "tabindex", &findingsTabindexBefore, nil, chromedp.ByQuery),
		chromedp.AttributeValue(`#tab-reports`, "tabindex", &reportsTabindexBefore, nil, chromedp.ByQuery),
		chromedp.AttributeValue(`#panel-findings`, "role", &panelFindingsRole, nil, chromedp.ByQuery),
		chromedp.AttributeValue(`#panel-findings`, "aria-labelledby", &panelFindingsLabelledby, nil, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (findings tab): %v", err)
	}
	if tablistRole != "tablist" {
		t.Errorf(".peart-tabs role = %q, want %q", tablistRole, "tablist")
	}
	if findingsControls != "panel-findings" {
		t.Errorf("#tab-findings aria-controls = %q, want %q", findingsControls, "panel-findings")
	}
	if reportsControls != "panel-reports" {
		t.Errorf("#tab-reports aria-controls = %q, want %q", reportsControls, "panel-reports")
	}
	if findingsTabindexBefore != "0" {
		t.Errorf("#tab-findings tabindex = %q, want %q (the selected tab is the only tab stop)", findingsTabindexBefore, "0")
	}
	if reportsTabindexBefore != "-1" {
		t.Errorf("#tab-reports tabindex = %q, want %q (removed from the default Tab order)", reportsTabindexBefore, "-1")
	}
	if panelFindingsRole != "tabpanel" {
		t.Errorf("#panel-findings role = %q, want %q", panelFindingsRole, "tabpanel")
	}
	if panelFindingsLabelledby != "tab-findings" {
		t.Errorf("#panel-findings aria-labelledby = %q, want %q (pointing back to its own tab)",
			panelFindingsLabelledby, "tab-findings")
	}

	var findingsTabindexAfter, reportsTabindexAfter string
	var panelReportsRole, panelReportsLabelledby string
	if err := browserrun.Run(ctx,
		webtest.ClickWhenStill(`.peart-tabs .peart-tab:nth-of-type(2)`),
		chromedp.WaitVisible(`.peart-report-hash`, chromedp.ByQuery),
		chromedp.AttributeValue(`#tab-findings`, "tabindex", &findingsTabindexAfter, nil, chromedp.ByQuery),
		chromedp.AttributeValue(`#tab-reports`, "tabindex", &reportsTabindexAfter, nil, chromedp.ByQuery),
		chromedp.AttributeValue(`#panel-reports`, "role", &panelReportsRole, nil, chromedp.ByQuery),
		chromedp.AttributeValue(`#panel-reports`, "aria-labelledby", &panelReportsLabelledby, nil, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (reports tab): %v", err)
	}
	if findingsTabindexAfter != "-1" {
		t.Errorf("#tab-findings tabindex after selecting reports = %q, want %q (rotated out)", findingsTabindexAfter, "-1")
	}
	if reportsTabindexAfter != "0" {
		t.Errorf("#tab-reports tabindex after selecting reports = %q, want %q (rotated in)", reportsTabindexAfter, "0")
	}
	if panelReportsRole != "tabpanel" {
		t.Errorf("#panel-reports role = %q, want %q", panelReportsRole, "tabpanel")
	}
	if panelReportsLabelledby != "tab-reports" {
		t.Errorf("#panel-reports aria-labelledby = %q, want %q (pointing back to its own tab)",
			panelReportsLabelledby, "tab-reports")
	}
	watcher.Assert(t)
}

// TestEngagementDetailTabsArrowKeyNavigationOverBrowser is task A11Y-TABS's own required proof of
// the dynamic half of the WAI-ARIA tabs pattern: automatic activation, where an arrow key both
// moves focus and selects the tab it lands on in the same step, wrapping at both ends, plus Home/End
// jumping straight to the first/last tab without stepping through every one in between.
func TestEngagementDetailTabsArrowKeyNavigationOverBrowser(t *testing.T) {
	webtest.RequireChrome(t)
	app := New(t)
	ctx, watcher := newBrowserContext(t)
	cookie := app.LoginCookie(t, app.Demo.TenantA.Email, app.Demo.TenantA.Password)

	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), cookie),
		chromedp.Navigate(app.BaseURL()+"/engagement.html?id="+app.Demo.TenantA.EngagementID),
		chromedp.WaitVisible(`.peart-filter-bar`, chromedp.ByQuery),
		chromedp.Focus(`#tab-findings`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (setup): %v", err)
	}

	var activeID, reportsSelected, findingsSelected string
	if err := browserrun.Run(ctx,
		chromedp.KeyEvent(kb.ArrowRight),
		chromedp.WaitVisible(`.peart-report-hash`, chromedp.ByQuery),
		chromedp.Evaluate(`document.activeElement && document.activeElement.id`, &activeID),
		chromedp.AttributeValue(`#tab-reports`, "aria-selected", &reportsSelected, nil, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (ArrowRight): %v", err)
	}
	if activeID != "tab-reports" {
		t.Errorf("activeElement.id after ArrowRight = %q, want %q", activeID, "tab-reports")
	}
	if reportsSelected != "true" {
		t.Errorf("#tab-reports aria-selected after ArrowRight = %q, want %q", reportsSelected, "true")
	}

	if err := browserrun.Run(ctx,
		chromedp.KeyEvent(kb.ArrowLeft),
		chromedp.WaitVisible(`.peart-filter-bar`, chromedp.ByQuery),
		chromedp.Evaluate(`document.activeElement && document.activeElement.id`, &activeID),
		chromedp.AttributeValue(`#tab-findings`, "aria-selected", &findingsSelected, nil, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (ArrowLeft): %v", err)
	}
	if activeID != "tab-findings" {
		t.Errorf("activeElement.id after ArrowLeft = %q, want %q", activeID, "tab-findings")
	}
	if findingsSelected != "true" {
		t.Errorf("#tab-findings aria-selected after ArrowLeft = %q, want %q", findingsSelected, "true")
	}

	if err := browserrun.Run(ctx,
		chromedp.KeyEvent(kb.End),
		chromedp.WaitVisible(`.peart-report-hash`, chromedp.ByQuery),
		chromedp.Evaluate(`document.activeElement && document.activeElement.id`, &activeID),
	); err != nil {
		t.Fatalf("chromedp.Run (End): %v", err)
	}
	if activeID != "tab-reports" {
		t.Errorf("activeElement.id after End = %q, want %q", activeID, "tab-reports")
	}

	if err := browserrun.Run(ctx,
		chromedp.KeyEvent(kb.Home),
		chromedp.WaitVisible(`.peart-filter-bar`, chromedp.ByQuery),
		chromedp.Evaluate(`document.activeElement && document.activeElement.id`, &activeID),
	); err != nil {
		t.Fatalf("chromedp.Run (Home): %v", err)
	}
	if activeID != "tab-findings" {
		t.Errorf("activeElement.id after Home = %q, want %q", activeID, "tab-findings")
	}
	watcher.Assert(t)
}

// TestPortalInterfaceFollowsBrowserLanguageAndTimeZone is Fase 23's own required proof for "tanto o
// idioma quanto o timezone do portal... deve acompanhar o mesmo do browser": web/portal/js/i18n.js
// used to pick the interface language from the session's own stored account locale, a value nothing
// lets a client contact change themselves -- detectLocale now reads navigator.languages directly
// instead, so a browser configured for Portuguese renders the portal in Portuguese regardless of
// whatever locale the account was created with.
//
// Emulation.setUserAgentOverride's own acceptLanguage parameter is what actually changes
// navigator.language/navigator.languages inside the browser chromedp drives, the CDP-level
// equivalent of a real visitor's own OS/browser language setting -- Emulation.setLocaleOverride
// (tried first) looked like the more obviously-named tool for this, but only affects Intl-based
// locale resolution, never navigator.language/navigator.languages themselves, confirmed by reading
// both directly back out of a live page before settling on this one instead.
//
// The time zone half needs no separate lever: Intl.DateTimeFormat with no explicit timeZone option
// already resolves to the browser's own local time zone on its own, which is enough to prove
// generated_at is no longer rendered as a raw, unformatted ISO string.
func TestPortalInterfaceFollowsBrowserLanguageAndTimeZone(t *testing.T) {
	webtest.RequireChrome(t)
	app := New(t)
	ctx, watcher := newBrowserContext(t)
	cookie := app.LoginCookie(t, app.Demo.TenantA.Email, app.Demo.TenantA.Password)

	var identityText, generatedAtText string
	if err := browserrun.Run(ctx,
		emulation.SetUserAgentOverride("Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/128.0.0.0 Safari/537.36").
			WithAcceptLanguage("pt-BR"),
		LoginAs(app.BaseURL(), cookie),
		chromedp.Navigate(app.BaseURL()+"/"),
		chromedp.WaitVisible(`.app-header-identity`, chromedp.ByQuery),
		chromedp.Text(`.app-header-identity`, &identityText, chromedp.ByQuery),
		chromedp.Navigate(app.BaseURL()+"/engagement.html?id="+app.Demo.TenantA.EngagementID),
		chromedp.WaitVisible(`.peart-tab`, chromedp.ByQuery),
		webtest.ClickWhenStill(`.peart-tabs .peart-tab:nth-of-type(2)`),
		chromedp.WaitVisible(`.peart-report-hash`, chromedp.ByQuery),
		chromedp.Text(`table.peart-table tbody tr td:nth-of-type(2)`, &generatedAtText, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	if !strings.Contains(identityText, "Sair") {
		t.Errorf("identity area text = %q, want it to contain \"Sair\" (pt-BR's own common.signOut) with the browser's own locale overridden to pt-BR", identityText)
	}
	// A raw api.js GeneratedReport.generated_at (RFC3339) always has a literal "T" separating date
	// and time; Intl.DateTimeFormat's own output never does, in any locale.
	if strings.Contains(generatedAtText, "T") {
		t.Errorf("generated_at cell text = %q, want it formatted (Intl.DateTimeFormat), not the raw RFC3339 string", generatedAtText)
	}
	// formatGeneratedAt's own doc comment names exactly this bug, caught only by actually looking at
	// a screenshot: Intl.DateTimeFormat(undefined, ...) resolves against the OS/ICU default locale,
	// not navigator.language, so the date rendered in English ("Aug 17, 2026") even with the rest of
	// the interface already switched to Portuguese by the acceptLanguage override above. Explicitly
	// passing navigator.language is what a August month abbreviation here would mean regressed.
	if strings.Contains(generatedAtText, "Aug") {
		t.Errorf("generated_at cell text = %q, want it formatted in pt-BR (navigator.language), not English", generatedAtText)
	}
	watcher.Assert(t)
}

// TestHTMLLangFollowsResolvedLocaleNotTheStaticShell is task A11Y-LANG's own required proof:
// web/portal/index.html's own <html lang="pt-BR"> is static, but web/portal/js/i18n.js's own load()
// now sets document.documentElement.lang to whatever locale it actually resolved (WCAG 3.1.1/3.1.2 --
// a screen reader must not pronounce English content under a pt-BR language profile). Forcing the
// browser's own accept-language to "en" -- the opposite of the shell's own static "pt-BR" -- and
// finding the live attribute really is "en" afterward is what proves this is dynamic, not merely a
// coincidental match with a static default that happened to agree.
func TestHTMLLangFollowsResolvedLocaleNotTheStaticShell(t *testing.T) {
	webtest.RequireChrome(t)
	app := New(t)
	ctx, watcher := newBrowserContext(t)
	cookie := app.LoginCookie(t, app.Demo.TenantA.Email, app.Demo.TenantA.Password)

	const chromeUA = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) " +
		"Chrome/128.0.0.0 Safari/537.36"
	var htmlLang string
	if err := browserrun.Run(ctx,
		emulation.SetUserAgentOverride(chromeUA).WithAcceptLanguage("en"),
		LoginAs(app.BaseURL(), cookie),
		chromedp.Navigate(app.BaseURL()+"/"),
		chromedp.WaitVisible(`.app-header-identity`, chromedp.ByQuery),
		chromedp.Evaluate(`document.documentElement.lang`, &htmlLang),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	if htmlLang != "en" {
		t.Errorf("document.documentElement.lang = %q, want %q (the resolved locale, not the static shell)", htmlLang, "en")
	}
	watcher.Assert(t)
}

// TestSkipLinkIsFirstFocusableAndFocusesMainContentOverBrowser mirrors the internal surface's own
// proof (internal/webtest/skip_link_test.go) for task A11Y-SKIPLINK, WCAG 2.4.1: a keyboard user's
// very first Tab on a portal page must land on the skip link, and activating it must move focus
// into the content region itself, not merely scroll the viewport to it.
func TestSkipLinkIsFirstFocusableAndFocusesMainContentOverBrowser(t *testing.T) {
	webtest.RequireChrome(t)
	app := New(t)
	ctx, watcher := newBrowserContext(t)
	cookie := app.LoginCookie(t, app.Demo.TenantA.Email, app.Demo.TenantA.Password)

	var activeClassAfterTab, activeIDAfterActivate string
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), cookie),
		chromedp.Navigate(app.BaseURL()+"/"),
		// The skip link is rendered off-screen (web/portal/shell.css), not display:none, so
		// WaitVisible succeeds on it directly -- it is a real proxy for "the component itself
		// has rendered", not a stand-in for some other element.
		chromedp.WaitVisible("a.peart-skip-link", chromedp.ByQuery),
		chromedp.KeyEvent(kb.Tab),
		chromedp.Evaluate(`document.activeElement && document.activeElement.className`, &activeClassAfterTab),
	); err != nil {
		t.Fatalf("chromedp.Run (tab): %v", err)
	}
	if activeClassAfterTab != "peart-skip-link" {
		t.Fatalf("document.activeElement.className after the first Tab = %q, want %q (the skip link "+
			"must be the very first focusable element on the page)", activeClassAfterTab, "peart-skip-link")
	}

	if err := browserrun.Run(ctx,
		chromedp.KeyEvent(kb.Enter),
		chromedp.Evaluate(`document.activeElement && document.activeElement.id`, &activeIDAfterActivate),
	); err != nil {
		t.Fatalf("chromedp.Run (activate): %v", err)
	}
	if activeIDAfterActivate != "main-content" {
		t.Errorf("document.activeElement.id after activating the skip link = %q, want %q (main's own "+
			"tabindex=-1 is what lets focus land there instead of only scrolling)", activeIDAfterActivate, "main-content")
	}
	watcher.Assert(t)
}

func TestEngagementDetailNotFoundForOtherTenant(t *testing.T) {
	webtest.RequireChrome(t)
	app := New(t)
	ctx, watcher := newBrowserContext(t)
	cookie := app.LoginCookie(t, app.Demo.TenantA.Email, app.Demo.TenantA.Password)

	var pageText string
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), cookie),
		chromedp.Navigate(app.BaseURL()+"/engagement.html?id="+app.Demo.TenantB.EngagementID),
		chromedp.WaitVisible(`.peart-list-state--error`, chromedp.ByQuery),
		chromedp.Text(`.app-content`, &pageText, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	if !strings.Contains(strings.ToLower(pageText), "not found") {
		t.Errorf("page text = %q, want a not-found message for another tenant's engagement", pageText)
	}
	watcher.Assert(t)
}

// ---------------------------------------------------------------------------------------------
// Step 4: finding detail
// ---------------------------------------------------------------------------------------------

func TestFindingDetailShowsContentEvidenceAndRetests(t *testing.T) {
	webtest.RequireChrome(t)
	app := New(t)
	ctx, watcher := newBrowserContext(t)
	cookie := app.LoginCookie(t, app.Demo.TenantA.Email, app.Demo.TenantA.Password)

	var pageText string
	var imageLoaded bool
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), cookie),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+app.Demo.TenantA.PublishedFindingID),
		chromedp.WaitVisible(`.peart-finding-content`, chromedp.ByQuery),
		chromedp.Text(`.app-content`, &pageText, chromedp.ByQuery),
		chromedp.Poll(`document.querySelector(".peart-evidence-list img")?.complete === true &&
			document.querySelector(".peart-evidence-list img").naturalWidth > 0`, &imageLoaded),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	if !strings.Contains(pageText, "Um atacante pode contornar a autenticação") {
		t.Errorf("page does not show the executive summary: %q", pageText)
	}
	if !imageLoaded {
		t.Error("evidence rendition image did not load")
	}
	if !strings.Contains(pageText, "Correção confirmada") {
		t.Errorf("page does not show the retest note: %q", pageText)
	}
	if !strings.Contains(pageText, "Effective") {
		t.Errorf("page does not show the retest result: %q", pageText)
	}
	watcher.Assert(t)
}

// TestFindingDetailPreviousNextNavigatesBetweenSiblingsOverBrowser is the required proof for
// "a navegação pra frente e pra trás nos achados se dá apenas por vias de browser": reported
// directly as missing, a centered Previous/Next control above the title must let a client move
// between every published finding of the same engagement, in the same order the engagement's own
// findings table lists them, with no browser back/forward needed -- and it must actually stay
// correctly disabled at either end, not just visually present.
func TestFindingDetailPreviousNextNavigatesBetweenSiblingsOverBrowser(t *testing.T) {
	webtest.RequireChrome(t)
	app := New(t)
	tenant := app.Demo.TenantA

	// tenant.PublishedFindingID (seed.go) was published first, during seed: it is sibling 1 of 3.
	// findingB and findingC, published here in this order, become siblings 2 and 3.
	findingB, err := app.Store.CreateFinding(context.Background(), tenant.EngagementID, store.FindingInput{
		AssetID: mustSeedAssetID(t, app, tenant.EngagementID), Title: "Achado B do meio",
		Class: domain.FindingClassVulnerability, Severity: domain.SeverityMedium,
		ExecutiveSummary: "Resumo B.", TechnicalDescription: "Descrição técnica B.", Recommendation: "Recomendação B.",
	}, nil)
	if err != nil {
		t.Fatalf("CreateFinding B: %v", err)
	}
	if _, err := app.Store.Publish(context.Background(), tenant.EngagementID, findingB.ID, "", nil); err != nil {
		t.Fatalf("Publish B: %v", err)
	}
	findingC, err := app.Store.CreateFinding(context.Background(), tenant.EngagementID, store.FindingInput{
		AssetID: findingB.AssetID, Title: "Achado C do fim",
		Class: domain.FindingClassVulnerability, Severity: domain.SeverityLow,
		ExecutiveSummary: "Resumo C.", TechnicalDescription: "Descrição técnica C.", Recommendation: "Recomendação C.",
	}, nil)
	if err != nil {
		t.Fatalf("CreateFinding C: %v", err)
	}
	if _, err := app.Store.Publish(context.Background(), tenant.EngagementID, findingC.ID, "", nil); err != nil {
		t.Fatalf("Publish C: %v", err)
	}

	ctx, watcher := newBrowserContext(t)
	cookie := app.LoginCookie(t, tenant.Email, tenant.Password)

	var positionAtB string
	var prevDisabledAtA, nextDisabledAtC bool
	var titleAfterPrevFromB, titleAfterNextFromB string
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), cookie),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+findingB.ID),
		chromedp.WaitVisible(`.peart-finding-nav`, chromedp.ByQuery),
		chromedp.Text(`.peart-finding-nav-position`, &positionAtB, chromedp.ByQuery),
		webtest.ClickWhenStill(`.peart-finding-nav-prev`),
		chromedp.WaitVisible(`.peart-finding-header`, chromedp.ByQuery),
		chromedp.Text(`.peart-finding-header h2`, &titleAfterPrevFromB, chromedp.ByQuery),
		// Sibling 1 of 3: Previous must now be disabled, there is nothing before it.
		chromedp.WaitVisible(`.peart-finding-nav`, chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelector(".peart-finding-nav-prev").disabled`, &prevDisabledAtA),

		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+findingB.ID),
		chromedp.WaitVisible(`.peart-finding-nav`, chromedp.ByQuery),
		webtest.ClickWhenStill(`.peart-finding-nav-next`),
		chromedp.WaitVisible(`.peart-finding-header`, chromedp.ByQuery),
		chromedp.Text(`.peart-finding-header h2`, &titleAfterNextFromB, chromedp.ByQuery),
		// Sibling 3 of 3: Next must now be disabled, there is nothing after it.
		chromedp.WaitVisible(`.peart-finding-nav`, chromedp.ByQuery),
		chromedp.Evaluate(`document.querySelector(".peart-finding-nav-next").disabled`, &nextDisabledAtC),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}

	if !strings.Contains(positionAtB, "2") || !strings.Contains(positionAtB, "3") {
		t.Errorf("position text at the middle finding = %q, want it to name 2 and 3", positionAtB)
	}
	if !strings.Contains(titleAfterPrevFromB, "Injeção de SQL no formulário de login") {
		t.Errorf("title after clicking Previous from B = %q, want the seeded first finding's own title", titleAfterPrevFromB)
	}
	if !prevDisabledAtA {
		t.Error("Previous is not disabled at the first finding")
	}
	if !strings.Contains(titleAfterNextFromB, "Achado C do fim") {
		t.Errorf("title after clicking Next from B = %q, want %q", titleAfterNextFromB, "Achado C do fim")
	}
	if !nextDisabledAtC {
		t.Error("Next is not disabled at the last finding")
	}
	watcher.Assert(t)
}

// mustSeedAssetID reuses the asset seed.go already created for tenant's own engagement, rather than
// creating a second one this test would have to name and clean up itself.
func mustSeedAssetID(t *testing.T, app *App, engagementID string) string {
	t.Helper()
	assets, err := app.Store.ListAssets(context.Background(), engagementID)
	if err != nil {
		t.Fatalf("ListAssets: %v", err)
	}
	if len(assets) == 0 {
		t.Fatalf("engagement %s has no seeded asset", engagementID)
	}
	return assets[0].ID
}

// TestFindingDetailNeverExposesInternalOnlyContent is CLAUDE.md invariant 6 and docs/ux-flows.md
// section 9's own "o que não acontece" made concrete against a real rendered page, not just the
// API response: no internal_only field name, no editor identity, no list of changed fields
// anywhere in the finding page's own text.
func TestFindingDetailNeverExposesInternalOnlyContent(t *testing.T) {
	webtest.RequireChrome(t)
	app := New(t)
	ctx, watcher := newBrowserContext(t)
	cookie := app.LoginCookie(t, app.Demo.TenantA.Email, app.Demo.TenantA.Password)

	var html string
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), cookie),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+app.Demo.TenantA.PublishedFindingID),
		chromedp.WaitVisible(`.peart-finding-content`, chromedp.ByQuery),
		chromedp.OuterHTML("html", &html),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	for _, forbidden := range []string{"exploitation_steps", "reproduction_checklist", "objection_draft", "presentation_notes", "changed_fields", "locked_by"} {
		if strings.Contains(html, forbidden) {
			t.Errorf("rendered page contains internal-only marker %q", forbidden)
		}
	}
	watcher.Assert(t)
}

func TestFindingDetailUnderRevisionIndicator(t *testing.T) {
	webtest.RequireChrome(t)
	app := New(t)
	// Editing the published finding without republishing sets has_pending_changes, which
	// ReadService.GetFinding surfaces as under_revision -- the neutral indicator step 5 asks for,
	// with no detail of what is changing.
	f, err := app.Store.GetFinding(context.Background(), app.Demo.TenantA.EngagementID, app.Demo.TenantA.PublishedFindingID)
	if err != nil {
		t.Fatalf("GetFinding: %v", err)
	}
	if _, err := app.Store.UpdateFinding(context.Background(), app.Demo.TenantA.EngagementID, app.Demo.TenantA.PublishedFindingID, store.FindingInput{
		AssetID: f.AssetID, Title: f.Title, Class: f.Class, Severity: f.Severity,
		ExecutiveSummary: "Resumo em edição, ainda não publicado.",
	}); err != nil {
		t.Fatalf("UpdateFinding: %v", err)
	}

	ctx, watcher := newBrowserContext(t)
	cookie := app.LoginCookie(t, app.Demo.TenantA.Email, app.Demo.TenantA.Password)

	var pageText string
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), cookie),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+app.Demo.TenantA.PublishedFindingID),
		chromedp.WaitVisible(`.peart-under-revision-badge`, chromedp.ByQuery),
		chromedp.Text(`.app-content`, &pageText, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	// The client keeps seeing the previously published content, not the edit in progress.
	if !strings.Contains(pageText, "Um atacante pode contornar a autenticação") {
		t.Errorf("page shows the edit in progress instead of the last published content: %q", pageText)
	}
	if strings.Contains(pageText, "ainda não publicado") {
		t.Errorf("page leaked the unpublished edit: %q", pageText)
	}
	watcher.Assert(t)
}

func TestFindingDetailNotFoundForDraftEvenToOwner(t *testing.T) {
	webtest.RequireChrome(t)
	app := New(t)
	ctx, watcher := newBrowserContext(t)
	cookie := app.LoginCookie(t, app.Demo.TenantA.Email, app.Demo.TenantA.Password)

	var pageText string
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), cookie),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+app.Demo.TenantA.DraftFindingID),
		chromedp.WaitVisible(`.peart-list-state--error`, chromedp.ByQuery),
		chromedp.Text(`.app-content`, &pageText, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	if !strings.Contains(strings.ToLower(pageText), "not found") {
		t.Errorf("page text = %q, want a not-found message for a never-published finding", pageText)
	}
	watcher.Assert(t)
}

func TestFindingDetailNotFoundForOtherTenant(t *testing.T) {
	webtest.RequireChrome(t)
	app := New(t)
	ctx, watcher := newBrowserContext(t)
	cookie := app.LoginCookie(t, app.Demo.TenantA.Email, app.Demo.TenantA.Password)

	var pageText string
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), cookie),
		chromedp.Navigate(app.BaseURL()+"/finding.html?id="+app.Demo.TenantB.PublishedFindingID),
		chromedp.WaitVisible(`.peart-list-state--error`, chromedp.ByQuery),
		chromedp.Text(`.app-content`, &pageText, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	if !strings.Contains(strings.ToLower(pageText), "not found") {
		t.Errorf("page text = %q, want a not-found message for another tenant's finding", pageText)
	}
	watcher.Assert(t)
}

// TestEvidenceRenditionRequiresSession proves the rendition URL the finding page points <img> at
// is not a public file: fetched with no session cookie at all, it must fail exactly like any other
// protected route, never serve the bytes to an anonymous request just because it looks like a
// static asset path.
func TestEvidenceRenditionRequiresSession(t *testing.T) {
	webtest.RequireChrome(t)
	app := New(t)
	ctx, watcher := newBrowserContext(t)

	var status int
	if err := browserrun.Run(ctx,
		// /login.html, not "/": this test needs a document on the origin with no session cookie, to
		// fetch from. The root with no session is not a document, it is a document on its way to
		// /login.html (header-identity.js), and asking a page that is leaving answers nothing -- the
		// execution context the promise lives in stops existing mid-evaluation, which CDP reports as
		// "Inspected target navigated or closed". Measured at two failures in six runs before this
		// (task A-PAGE-ABOUT-TO-REDIRECT-ANSWERS-NOTHING).
		//
		// Waiting for the redirect would also work and is the wrong fix: it would make this test wait
		// on a behaviour that is not its subject, and the next reader would take that wait to mean the
		// redirect mattered here. The login page is terminal for an anonymous visitor and says so.
		chromedp.Navigate(app.BaseURL()+"/login.html"),
		chromedp.Evaluate(
			`fetch("`+apiPrefix+`/evidence/`+app.Demo.TenantA.RenditionID+`").then(r => r.status)`,
			&status,
			func(p *runtime.EvaluateParams) *runtime.EvaluateParams { return p.WithAwaitPromise(true) },
		),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	if status != 401 {
		t.Errorf("status = %d, want 401 for an unauthenticated rendition fetch", status)
	}
	watcher.Assert(t)
}
