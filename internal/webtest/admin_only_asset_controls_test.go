// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"fmt"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
	"github.com/mentesan/peart/internal/store"
)

// These are the three places the etapa 1 sweep found where the screen offered a pentester a
// control whose route is role:admin, proved role by role on a real browser.
//
// What is proved here is an interface promise, not an authorization boundary. The server already
// refuses every one of these calls, and TestEveryDeclaredAuthorizationIsEnforced plus
// api/route-authorization-baseline.txt are what say so. Hiding a control is courtesy; a test here
// going green says the screen stopped offering what the server will refuse, and says nothing at
// all about whether the refusal works.

// openFindingCreatePanel opens the creation drawer and waits until it has settled on what it is
// going to draw. Two things make the shared OpenFindingCreate wrong here. It waits for
// `peart-finding-create form`, which a pentester on an engagement with no asset never gets: there
// is no finding form (nothing to attach to) and the asset form is not theirs. And that wait is
// satisfied the instant the element mounts, because _showAssetForm starts false and the finding
// form is therefore the first thing drawn, so a reader behind it sees the state before the load --
// which is how the first version of this file reported every control missing for both roles.
//
// settled is the terminal shape for the case under test, and it names both outcomes rather than
// the one being asserted: whichever of them arrives, the assertions afterwards are what decide
// whether it was the right one for this role. A wait that named only the expected outcome would
// turn a wrong gate into a timeout, which reports nothing about the control.
func openFindingCreatePanel(what, settled string) chromedp.Action {
	return chromedp.ActionFunc(func(ctx context.Context) error {
		return browserrun.Run(ctx,
			chromedp.WaitVisible(".peart-findings-new", chromedp.ByQuery),
			chromedp.Evaluate(`(() => {
				if (!document.querySelector("peart-finding-create")) document.querySelector(".peart-findings-new").click();
				return true;
			})()`, nil),
			WaitFor(what, fmt.Sprintf(`(() => {
				const el = document.querySelector("peart-finding-create");
				if (!el) { return {done: false, seen: "not mounted"}; }
				const settled = %s;
				return {
					done: el._roleKnown === true && settled,
					seen: {roleKnown: el._roleKnown, settled, assets: el._assets.length},
				};
			})()`, settled)),
		)
	})
}

// zeroAssetSettled is the zero-asset panel's terminal shape: the bootstrapping form, or the line
// that replaces it for a role that cannot use it. The finding form is deliberately not one of
// them, since it is also what the panel shows before the asset list has landed.
const zeroAssetSettled = `(document.querySelector("peart-finding-create #asset-name") !== null
	|| document.querySelector("peart-finding-create .peart-finding-no-asset-notice") !== null)`

// withAssetsSettled is the terminal shape when the engagement has assets: the drawer's own asset
// chip, which only the loaded list can fill, and which both roles get.
const withAssetsSettled = `document.querySelector(".peart-finding-create-asset-header .peart-asset-chip-name") !== null`

// assetControls is what one render of the creation panel offers.
type assetControls struct {
	Notice        bool   `json:"notice"`
	FirstAsset    bool   `json:"firstAsset"`
	RailCard      bool   `json:"railCard"`
	FindingTitle  bool   `json:"findingTitle"`
	ShowAssetForm bool   `json:"showAssetForm"`
	AssetsFailed  bool   `json:"assetsFailed"`
	PanelError    string `json:"panelError"`
}

const assetControlsExpr = `(() => {
	const el = document.querySelector("peart-finding-create");
	return {
		notice: document.querySelector("peart-finding-create .peart-finding-no-asset-notice") !== null,
		firstAsset: document.querySelector("peart-finding-create #asset-name") !== null,
		railCard: document.querySelector("peart-finding-create #finding-new-asset-name") !== null,
		findingTitle: document.querySelector('peart-finding-create input[name="title"]') !== null,
		showAssetForm: el ? el._showAssetForm === true : false,
		assetsFailed: el ? el._assetsFailed === true : false,
		panelError: el ? String(el._error ?? "") : "",
	};
})()`

// TestTheFirstAssetFormIsOfferedOnlyToAnAdministratorOverBrowser is criteria 1 and 2: the
// zero-asset state, which is the worst of the three because the asset form replaces the finding
// form there. A pentester saw only the control the route refuses, and POST .../findings is
// Authenticated(), so the one thing that is their job was behind a door that was never theirs.
func TestTheFirstAssetFormIsOfferedOnlyToAnAdministratorOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	engagement, err := app.Store.CreateEngagement(context.Background(), store.EngagementInput{
		ClientID: app.Demo.ClientID, Title: "Engajamento sem ativo ainda",
	})
	if err != nil {
		t.Fatalf("CreateEngagement: %v", err)
	}
	// The pentester has to be on the engagement to read it at all: requireEngagement refuses with
	// ErrNotFound for a non-member (internal/httpapi/engagement.go), and the panel then draws the
	// finding form over an unreadable asset list -- a third screen, neither of the two this test
	// is about.
	if _, err := app.Store.SetEngagementMembers(context.Background(), engagement.ID,
		[]string{app.Demo.Pentester.UserID}, nil); err != nil {
		t.Fatalf("SetEngagementMembers: %v", err)
	}

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()
	watcher := NewWatcher(ctx, t)

	var asPentester, asAdmin assetControls
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Pentester),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+engagement.ID),
		openFindingCreatePanel("the zero-asset panel to settle", zeroAssetSettled),
		chromedp.Evaluate(assetControlsExpr, &asPentester),
	); err != nil {
		t.Fatalf("browserrun.Run (pentester): %v", err)
	}

	// The premise, checked and not assumed: the panel really is in the zero-asset bootstrapping
	// state. If the asset list failed to load instead, _showAssetForm stays false and the panel
	// draws the finding form over an unreadable list -- a different screen entirely, in which every
	// assertion below would be about nothing.
	if asPentester.AssetsFailed || !asPentester.ShowAssetForm {
		t.Fatalf("the pentester's panel is not in the zero-asset state (%+v): the case this test is"+
			" about never happened", asPentester)
	}

	// Criterion 1, the one that judges the defect of case 1.
	if asPentester.FirstAsset {
		t.Error("the pentester is shown the first-asset form, want it gone: POST" +
			" /engagements/{id}/assets is role:admin and the submit comes back 403")
	}
	if !asPentester.Notice {
		t.Error("the pentester gets no line saying who creates an asset, want one: with the form" +
			" hidden and no finding form to fall back on, the panel would be blank -- no control," +
			" no error and no next step")
	}

	const assetName = "app.example.com"
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+engagement.ID),
		openFindingCreatePanel("the zero-asset panel to settle", zeroAssetSettled),
		chromedp.Evaluate(assetControlsExpr, &asAdmin),
	); err != nil {
		t.Fatalf("browserrun.Run (administrator): %v", err)
	}

	// Criterion 2, first half: the administrator's screen is untouched.
	if !asAdmin.FirstAsset {
		t.Fatal("the administrator lost the first-asset form: the gate took the control away from" +
			" the role that owns it, which is removal and not conditioning")
	}
	if asAdmin.Notice {
		t.Error("the administrator is told to ask an administrator for the asset")
	}

	// Criterion 2, second half: it still creates. A gate that leaves a form that no longer works
	// would satisfy every presence assertion above.
	if err := browserrun.Run(ctx,
		setInputValue(`peart-finding-create #asset-name`, assetName),
		ClickWhenStill(`peart-finding-create form button[type="submit"]`),
		chromedp.WaitVisible(`peart-finding-create input[name="title"]`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("browserrun.Run (create the first asset): %v", err)
	}
	watcher.Assert(t)

	assets, err := app.Store.ListAssets(context.Background(), engagement.ID)
	if err != nil {
		t.Fatalf("ListAssets: %v", err)
	}
	if len(assets) != 1 || assets[0].Name != assetName {
		t.Errorf("assets on the engagement = %+v, want exactly one named %q", assets, assetName)
	}
}

// TestTheAddAnotherAssetPanelIsOfferedOnlyToAnAdministratorOverBrowser is criterion 3. The rail
// card goes whole and not just its button: the name field is itself the trigger that opens the
// panel whose submit calls the admin-only route, so leaving the field would leave the promise.
func TestTheAddAnotherAssetPanelIsOfferedOnlyToAnAdministratorOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()
	watcher := NewWatcher(ctx, t)

	var asPentester, asAdmin assetControls
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Pentester),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		openFindingCreatePanel("the panel to load the engagement's assets", withAssetsSettled),
		chromedp.Evaluate(assetControlsExpr, &asPentester),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		openFindingCreatePanel("the panel to load the engagement's assets", withAssetsSettled),
		chromedp.Evaluate(assetControlsExpr, &asAdmin),
	); err != nil {
		t.Fatalf("browserrun.Run: %v", err)
	}
	watcher.Assert(t)

	if !asPentester.FindingTitle || !asAdmin.FindingTitle {
		t.Fatalf("the finding form is missing (pentester: %v, administrator: %v): this engagement"+
			" has an asset, so both roles should be writing a finding, and the assertions below"+
			" would be about a panel that never loaded",
			asPentester.FindingTitle, asAdmin.FindingTitle)
	}
	if asPentester.RailCard {
		t.Error(`the pentester is shown the "add another asset" card, want it gone: typing in its` +
			" own name field is what opens the panel whose submit is role:admin")
	}
	if !asAdmin.RailCard {
		t.Error(`the administrator lost the "add another asset" card`)
	}
}

// waitForEngagementDetailRole holds until the drawer's surface has asked who is looking. Its
// sections are conditioned on _isAdmin, whose default is false, so a reader arriving before the
// session answers would find a pentester's screen whatever the session says -- the assertion would
// go green for the administrator's absence of controls, which is the opposite of what it claims.
func waitForEngagementDetailRole() chromedp.Action {
	return WaitFor("the engagement detail to know the role", `(() => {
		const el = document.querySelector("peart-engagement-detail");
		if (!el) { return {done: false, seen: "not mounted"}; }
		return {done: el._roleKnown === true, seen: {roleKnown: el._roleKnown, isAdmin: el._isAdmin}};
	})()`)
}

// openEngagementAssetsDrawer is OpenEngagementAssets without its heading wait. The shared helper
// waits for an h2 or h3 inside the surface, and in this drawer the only heading there is belongs
// to the assets section itself -- so the calibration mutation that hides the whole section instead
// of its controls turned this test into a timeout in the opening helper rather than the assertion
// that says the reading was taken away with the writing. Waiting on the surface's own load state
// is independent of whether anything was drawn.
func openEngagementAssetsDrawer() chromedp.Action {
	return chromedp.ActionFunc(func(ctx context.Context) error {
		return browserrun.Run(ctx,
			chromedp.WaitVisible(`peart-engagement-dashboard [data-drawer="assets"]`, chromedp.ByQuery),
			chromedp.Evaluate(`(() => {
				const drawer = document.querySelector('dialog[data-section="assets"]');
				if (drawer && !drawer.open) document.querySelector('peart-engagement-dashboard [data-drawer="assets"]').click();
				return true;
			})()`, nil),
			waitForEngagementDetailAssets(),
		)
	})
}

// waitForEngagementDetailAssets is waitForEngagementDetailRole plus the asset list having landed.
// Read from the surface's own state and never from the rendered table, because the table is one of
// the things under assertion: a wait on it would turn "the section was hidden whole" into a
// timeout instead of the assertion that says the reading was taken away with the writing.
func waitForEngagementDetailAssets() chromedp.Action {
	return WaitFor("the engagement detail to know the role and have its assets", `(() => {
		const el = document.querySelector("peart-engagement-detail");
		if (!el) { return {done: false, seen: "not mounted"}; }
		return {
			done: el._roleKnown === true && el._assetsStatus === "ready",
			seen: {roleKnown: el._roleKnown, assetsStatus: el._assetsStatus},
		};
	})()`)
}

// waitForEngagementDetailCover is the same for the branding block: the engagement is loaded and
// really carries a cover image, which the administrator's half of that test uploaded. Asserting
// "the preview is there" after waiting for the preview would be asserting the wait.
func waitForEngagementDetailCover() chromedp.Action {
	return WaitFor("the engagement detail to know the role and have its cover image", `(() => {
		const el = document.querySelector("peart-engagement-detail");
		if (!el) { return {done: false, seen: "not mounted"}; }
		return {
			done: el._roleKnown === true && el._engagement?.has_cover_image === true,
			seen: {roleKnown: el._roleKnown, engagement: el._engagement?.id ?? null,
				hasCover: el._engagement?.has_cover_image ?? null},
		};
	})()`)
}

// assetsDrawer is what the engagement's asset drawer offers.
type assetsDrawer struct {
	Rows       int  `json:"rows"`
	RowActions int  `json:"rowActions"`
	CreateForm bool `json:"createForm"`
}

const assetsDrawerExpr = `(() => ({
	rows: document.querySelectorAll("peart-engagement-detail table.peart-table tbody tr").length,
	rowActions: document.querySelectorAll("peart-engagement-detail table.peart-table tbody button").length,
	createForm: document.querySelector("peart-engagement-detail .peart-admin-create-form") !== null,
}))()`

// TestTheAssetsDrawerKeepsTheTableAndDropsTheControlsForAPentesterOverBrowser is criterion 4, and
// the calibration that matters: the reading stays and only the writing goes. GET .../assets is
// Authenticated() on purpose -- what is in scope is the pentester's own business -- while POST,
// PATCH and DELETE on the same path are all role:admin.
func TestTheAssetsDrawerKeepsTheTableAndDropsTheControlsForAPentesterOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()
	watcher := NewWatcher(ctx, t)

	var asPentester, asAdmin assetsDrawer
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Pentester),
		chromedp.Navigate(app.BaseURL()+"/engagement.html?id="+app.Demo.EngagementID),
		openEngagementAssetsDrawer(),
		chromedp.Evaluate(assetsDrawerExpr, &asPentester),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/engagement.html?id="+app.Demo.EngagementID),
		openEngagementAssetsDrawer(),
		chromedp.Evaluate(assetsDrawerExpr, &asAdmin),
	); err != nil {
		t.Fatalf("browserrun.Run: %v", err)
	}
	watcher.Assert(t)

	if asPentester.Rows == 0 {
		t.Error("the pentester sees no asset rows, want the table: hiding the section would take" +
			" away what the read route grants on purpose, which is the opposite repair")
	}
	if asPentester.RowActions != 0 {
		t.Errorf("the pentester's table carries %d row action button(s), want none", asPentester.RowActions)
	}
	if asPentester.CreateForm {
		t.Error("the pentester is shown the asset creation form, want it gone")
	}
	if asAdmin.Rows != asPentester.Rows || asAdmin.RowActions == 0 || !asAdmin.CreateForm {
		t.Errorf("the administrator's drawer = %+v, want the same %d row(s) with their actions and"+
			" the creation form: conditioning must leave that role's screen as it was",
			asAdmin, asPentester.Rows)
	}
}

// reportImages is what the settings drawer's branding block offers.
type reportImages struct {
	Hint     bool `json:"hint"`
	Previews int  `json:"previews"`
	Uploads  int  `json:"uploads"`
	Removes  int  `json:"removes"`
	Position bool `json:"position"`
}

const reportImagesExpr = `(() => {
	const buttons = Array.from(document.querySelectorAll("peart-engagement-detail .installation-settings-image button"));
	return {
		hint: document.querySelector("peart-engagement-detail .peart-report-images-row") !== null,
		previews: document.querySelectorAll("peart-engagement-detail img.installation-settings-preview").length,
		uploads: document.querySelectorAll("peart-engagement-detail .installation-settings-image input[type=file]").length,
		removes: buttons.length,
		position: document.querySelector("peart-engagement-detail #engagement-header-image-position") !== null,
	};
})()`

// TestTheReportImagesKeepThePreviewsAndDropTheControlsForAPentesterOverBrowser is criterion 5. The
// administrator half runs first and uploads the cover, so the pentester half has a preview to be
// about: asserting "previews present" against an engagement with no image would pass against a
// screen that renders nothing at all.
func TestTheReportImagesKeepThePreviewsAndDropTheControlsForAPentesterOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	coverFile := sampleBrandingPNGFile(t, "etapa2-cover.png", 10, 5)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()
	watcher := NewWatcher(ctx, t)

	var asAdmin, asPentester reportImages
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/engagement.html?id="+app.Demo.EngagementID),
		OpenEngagementSettings(),
		waitForEngagementDetailRole(),
		chromedp.WaitReady(`peart-engagement-detail #engagement-cover-image-upload`, chromedp.ByQuery),
		chromedp.SetUploadFiles(`peart-engagement-detail #engagement-cover-image-upload`,
			[]string{coverFile}, chromedp.ByQuery),
		chromedp.WaitVisible(`peart-engagement-detail img.installation-settings-preview`, chromedp.ByQuery),
		chromedp.Evaluate(reportImagesExpr, &asAdmin),
	); err != nil {
		t.Fatalf("browserrun.Run (administrator): %v", err)
	}

	if asAdmin.Uploads == 0 || asAdmin.Removes == 0 || !asAdmin.Position || asAdmin.Previews == 0 {
		t.Fatalf("the administrator's branding block = %+v, want uploads, a remove, the position"+
			" selector and the preview: conditioning must leave that role's screen as it was", asAdmin)
	}

	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Pentester),
		chromedp.Navigate(app.BaseURL()+"/engagement.html?id="+app.Demo.EngagementID),
		OpenEngagementSettings(),
		waitForEngagementDetailCover(),
		chromedp.Evaluate(reportImagesExpr, &asPentester),
	); err != nil {
		t.Fatalf("browserrun.Run (pentester): %v", err)
	}
	watcher.Assert(t)

	if !asPentester.Hint || asPentester.Previews == 0 {
		t.Errorf("the pentester's branding block = %+v, want the hint and the preview: which images"+
			" the report will carry is served to any session and is worth seeing", asPentester)
	}
	if asPentester.Uploads != 0 || asPentester.Removes != 0 {
		t.Errorf("the pentester's branding block offers %d upload input(s) and %d button(s), want"+
			" none: PUT and DELETE on both images are role:admin",
			asPentester.Uploads, asPentester.Removes)
	}
	if asPentester.Position {
		t.Error("the pentester is shown the header position selector, want it gone:" +
			" PATCH .../header-image-position is role:admin")
	}
}
