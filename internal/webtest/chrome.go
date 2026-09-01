package webtest

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

// BrowserTestTimeout is the per-test deadline every chromedp browser test runs under. It
// is generous on purpose: these tests share a developer machine with everything else
// running on it, and -race multiplies every Go-side operation's cost, so a correct but
// slow run must not be failed as a spurious "context deadline exceeded". Tune it here,
// once, not at every call site.
const BrowserTestTimeout = 60 * time.Second

var (
	chromeCheckOnce sync.Once
	chromeCheckErr  error
)

// RequireChrome skips t, with a clear reason, unless a browser test can actually run: either
// testing.Short() is set, or no working Chrome/Chromium could be launched at all. The launch attempt
// itself is the check -- chromedp's own binary lookup (its ExecAllocator, honoring $CHROME_PATH)
// already knows every place a browser might be installed far better than this package would by
// guessing paths, so this asks it directly rather than re-implementing that search. It only pays that
// cost once per test binary run (sync.Once), not once per test: dozens of browser tests calling
// RequireChrome each launch and close their own browser afterward regardless, but only the first call
// also has to find out whether a browser exists at all.
func RequireChrome(t *testing.T) {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping browser test in -short mode (go test -short)")
	}

	chromeCheckOnce.Do(func() {
		ctx, cancel := chromedp.NewContext(context.Background())
		defer cancel()
		ctx, cancel = context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		chromeCheckErr = chromedp.Run(ctx, chromedp.Navigate("about:blank"))
	})
	if chromeCheckErr != nil {
		t.Skipf("no working Chrome/Chromium found, skipping browser test: %v (see internal/webtest's "+
			"package doc comment for how to install one locally)", chromeCheckErr)
	}
}

// ---------------------------------------------------------------------------------------------
// Upload fixtures
// ---------------------------------------------------------------------------------------------

// browserProbeContent is what browserCanReadTemp writes and reads back. Distinctive on purpose: a
// browser that cannot open the file answers with its own error page, not with this string.
const browserProbeContent = "peart-webtest-file-access-probe"

var (
	browserReadsTempOnce sync.Once
	browserReadsTemp     bool
)

// UploadFixtureDir returns a directory a test can write a file into and then hand to
// chromedp.SetUploadFiles, knowing the browser under test can actually open it.
//
// Normally that is t.TempDir(), and this changes nothing. It exists for the case where it is not:
// a confined browser -- the snap-packaged Chromium that is the default install on Ubuntu -- runs in
// its own mount namespace with a private /tmp, so a fixture the Go process wrote to /tmp does not
// exist as far as that browser is concerned. Nothing about that failure announces itself. The file
// input accepts the path, the page's own fetch is issued, and the request dies while the body is
// being read, surfacing in the DevTools protocol as net::ERR_ALPN_NEGOTIATION_FAILED on a plain
// HTTP connection -- an error about TLS, on a request that was never going to use TLS. The upload
// then fails, the element the test is waiting for never appears, and the test sits there until its
// deadline. Every browser test in this package that uploaded a file failed exactly that way, for as
// long as the machine running them had a snap Chromium (task AVATAR-UPLOAD-TESTS).
//
// So the directory is chosen by asking the browser, once per test binary, whether it can read a
// file out of the Go process's own temporary directory, rather than by guessing at how it was
// packaged. When it can, this is t.TempDir(). When it cannot, the fixture goes to a directory under
// the user's home instead, which a confined browser is allowed to read, and which is removed when
// the test ends.
func UploadFixtureDir(t *testing.T) string {
	t.Helper()
	browserReadsTempOnce.Do(func() { browserReadsTemp = browserCanReadTemp() })
	if browserReadsTemp {
		return t.TempDir()
	}

	home, err := os.UserHomeDir()
	if err != nil {
		t.Skipf("browser cannot read %s and this user has no home directory to fall back to: %v", os.TempDir(), err)
	}
	dir, err := os.MkdirTemp(home, "peart-webtest-upload")
	if err != nil {
		t.Fatalf("webtest: create upload fixture directory in %s: %v", home, err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

// browserCanReadTemp writes a file into the Go process's own temporary directory and asks the
// browser to open it over file://, which is the same question SetUploadFiles' own caller needs
// answered and the cheapest way to ask it. A confined browser answers ERR_FILE_NOT_FOUND for a path
// that plainly exists.
func browserCanReadTemp() bool {
	dir, err := os.MkdirTemp("", "peart-webtest-probe")
	if err != nil {
		return false
	}
	defer func() { _ = os.RemoveAll(dir) }()

	path := filepath.Join(dir, "probe.txt")
	if err := os.WriteFile(path, []byte(browserProbeContent), 0o600); err != nil {
		return false
	}

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	var body string
	if err := chromedp.Run(ctx,
		chromedp.Navigate("file://"+path),
		chromedp.Evaluate(`document.body ? document.body.innerText : ""`, &body),
	); err != nil {
		return false
	}
	return strings.Contains(body, browserProbeContent)
}

// OpenEngagementDrawer opens one of the engagement dashboard's own focused drawers -- "edit",
// "assets" or "settings" -- which is where the engagement editing surface lives since tasks
// ENGAGEMENT-DASH-1 and DASH-2: peart-engagement-detail did not change, but it renders one section
// of itself per drawer, and every drawer starts closed. A test that drives editing has to open the
// one that holds what it is about, the way a person would.
//
// Idempotent, and that is not a nicety: a flow that saves, navigates and comes back needs it again,
// while one that simply continues editing does not, and showModal() on an already-open dialog
// throws. So it clicks only when that drawer is closed.
func OpenEngagementDrawer(section string) chromedp.Action {
	// The dashboard marks each trigger with data-drawer, so this names the control the way the
	// screen does instead of counting buttons in a row that may grow one.
	trigger := fmt.Sprintf(`peart-engagement-dashboard [data-drawer=%q]`, section)
	drawer := fmt.Sprintf(`dialog[data-section=%q]`, section)
	return chromedp.ActionFunc(func(ctx context.Context) error {
		return chromedp.Run(ctx,
			chromedp.WaitVisible(trigger, chromedp.ByQuery),
			// Both selectors go in as Go-quoted strings: writing them inline would put quotes inside
			// an already-quoted JS string and produce a syntax error rather than a selector.
			chromedp.Evaluate(fmt.Sprintf(`(() => {
				const drawer = document.querySelector(%q);
				if (drawer && !drawer.open) document.querySelector(%q).click();
				return true;
			})()`, drawer, trigger), nil),
			// Waits for the surface's own content, not merely for its element: it is mounted when the
			// drawer opens and starts loading only then, so the element exists a beat before it has
			// rendered anything to click. A caller that clicked in that window hit a button the next
			// render replaced.
			chromedp.WaitVisible(drawer+`[open] peart-engagement-detail h2, `+
				drawer+`[open] peart-engagement-detail h3`, chromedp.ByQuery),
		)
	})
}

// OpenEngagementEdit opens the drawer holding the engagement's own metadata and narrative fields.
func OpenEngagementEdit() chromedp.Action { return OpenEngagementDrawer("edit") }

// OpenEngagementAssets opens the drawer holding the asset table and the form that adds one.
func OpenEngagementAssets() chromedp.Action { return OpenEngagementDrawer("assets") }

// OpenEngagementSettings opens the drawer holding report images, finding import and the danger zone.
func OpenEngagementSettings() chromedp.Action { return OpenEngagementDrawer("settings") }

// WaitForLocationContaining waits until the page's own URL contains want, ignoring the errors a
// navigation in flight produces: an app that navigates itself (the engagement duplicate flow) tears
// the execution context down under any JS-based poll, so this asks from the Go side and retries
// rather than treating "inspected target navigated" as a failure.
func WaitForLocationContaining(want string) chromedp.Action {
	return chromedp.ActionFunc(func(ctx context.Context) error {
		deadline := time.Now().Add(20 * time.Second)
		for time.Now().Before(deadline) {
			var current string
			if err := chromedp.Location(&current).Do(ctx); err == nil && strings.Contains(current, want) {
				return nil
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(100 * time.Millisecond):
			}
		}
		return fmt.Errorf("webtest: url never came to contain %q", want)
	})
}

// OpenFindingEditor opens the drawer a finding is edited in, by clicking the Edit button on the row
// whose text contains rowText. Since task FINAL-3b the editor is not a sub-row of the findings table
// any more; it lives in a drawer both the list and the deep link mount, so a test that drives editing
// has to open it the way a person does.
//
// The row is found by its own text and the button by its own label rather than by position, because
// the action cell has grown a button more than once and a positional selector silently starts
// clicking the wrong one when it does.
func OpenFindingEditor(rowText string) chromedp.Action {
	expr := fmt.Sprintf(`Array.from(
		Array.from(document.querySelectorAll("table.peart-table tbody tr"))
			.find((tr) => tr.textContent.includes(%q))
			?.querySelectorAll("button") ?? []
	).find((b) => b.textContent.trim() === "Edit")`, rowText)
	return chromedp.ActionFunc(func(ctx context.Context) error {
		return chromedp.Run(ctx,
			chromedp.WaitVisible("table.peart-table", chromedp.ByQuery),
			// Existence first, then the click: the row is looked up while the list may still be
			// reloading, and calling .click() on the find()'s own undefined throws instead of waiting.
			chromedp.Poll(`!!(`+expr+`)`, nil),
			chromedp.Evaluate(expr+".click()", nil),
			chromedp.WaitVisible(`dialog.peart-drawer--finding[open] peart-finding-editor`, chromedp.ByQuery),
		)
	})
}

// CloseFindingDrawer closes the finding drawer through its own close control and waits for the editor
// to be gone, which is also when the list behind it has finished reloading.
func CloseFindingDrawer() chromedp.Action {
	return chromedp.ActionFunc(func(ctx context.Context) error {
		return chromedp.Run(ctx,
			chromedp.Click(`dialog.peart-drawer--finding[open] .peart-drawer-close`, chromedp.ByQuery),
			chromedp.WaitNotPresent(`dialog.peart-drawer--finding[open]`, chromedp.ByQuery),
		)
	})
}

// OpenFindingCreate opens the drawer a finding is created in. Since task FINAL-3b findings.html does
// not carry a permanent create form below the table any more: creating and editing are the same
// activity in the same drawer, reached from the list's own "New finding" action.
//
// Idempotent, for the same reason OpenEngagementDrawer is: the coverage screen's own link into
// findings.html?asset=&test_case= opens this drawer on arrival, and showModal() on an already-open
// dialog throws.
func OpenFindingCreate() chromedp.Action {
	return chromedp.ActionFunc(func(ctx context.Context) error {
		return chromedp.Run(ctx,
			chromedp.WaitVisible(".peart-findings-new", chromedp.ByQuery),
			chromedp.Evaluate(`(() => {
				const drawer = document.querySelector("dialog.peart-drawer--finding");
				if (!drawer || !drawer.open) document.querySelector(".peart-findings-new").click();
				return true;
			})()`, nil),
			// The form itself, not merely the element: peart-finding-create loads assets, library
			// items and test cases before it renders anything to fill in.
			chromedp.WaitVisible(`dialog.peart-drawer--finding[open] peart-finding-create form`, chromedp.ByQuery),
		)
	})
}

// CloseEvidenceDrawer closes the annotation drawer the annotator opens on a capture. Since task
// EDITOR-REDESIGN marking up evidence happens over the finding rather than in a block under it --
// a side drawer since EDITOR-ADJUST -- and pasting a screenshot opens it on what was just pasted, so
// a test that pastes and then wants the item list behind it has to close it the way a person would.
//
// Idempotent: nothing to close is not an error, since not every paste path leaves it open.
func CloseEvidenceDrawer() chromedp.Action {
	return chromedp.ActionFunc(func(ctx context.Context) error {
		return chromedp.Run(ctx,
			chromedp.Evaluate(`(() => {
				const dialog = document.querySelector("dialog.peart-evidence-drawer[open]");
				if (dialog) dialog.querySelector(".peart-drawer-close").click();
				return true;
			})()`, nil),
			chromedp.WaitNotPresent(`dialog.peart-evidence-drawer[open]`, chromedp.ByQuery),
		)
	})
}

// PickSeverity chooses a severity on the pill control the finding rail carries since task
// EDITOR-RAIL-UNIFY. The pills replaced a <select> in the visible layer only: a hidden input under
// the same name still carries the value into the form, which is why nothing about submitting changed.
//
// scope narrows it to one surface (the creation form and the editor can both be on screen at once,
// inside the same drawer); pass "" for whichever one is alone on the page.
func PickSeverity(scope, severity string) chromedp.Action {
	selector := strings.TrimSpace(scope + ` .peart-sevpick-btn[data-severity="` + severity + `"]`)
	return chromedp.ActionFunc(func(ctx context.Context) error {
		return chromedp.Run(ctx,
			chromedp.WaitVisible(selector, chromedp.ByQuery),
			chromedp.Click(selector, chromedp.ByQuery),
			// The hidden input is what the form submits, so waiting on it is waiting for the pick to
			// have actually landed rather than for a class to have been painted.
			chromedp.Poll(fmt.Sprintf(
				`document.querySelector(%q)?.value === %q`,
				strings.TrimSpace(scope+` .peart-sevpick input[name="severity"]`), severity,
			), nil),
		)
	})
}

// SubmitFinding clicks the finding drawer's real submit button, in its own real .peart-drawer-foot
// (task EDITOR-ADJUST-4/5) -- not the first `button[type="submit"]` a naive selector finds, which is
// exactly the recurring bug task HYGIENE-2 named: peart-library-item-dialog carries its own <form>
// with its own "Create item" submit, rendered as a sibling of peart-finding-create/peart-finding-editor
// (see finding-create.js's own render() comment for why HTML forbids the two forms nesting), and it
// comes first in document order whenever a naive `peart-finding-create form button[type="submit"]` (or
// worse, a bare `form button[type="submit"]`) goes looking. finding_create_test.go hit it first;
// cockpit_test.go hit it again, a deterministic failure against clean main, not load-dependent flake --
// the third time the same shape of selector caused the same wrong click. .peart-drawer-foot is the fix
// that generalizes: finding-drawer.js renders exactly one, for whichever panel (create or editor) is
// currently mounted, so there is never a second one on the page to disambiguate from.
//
// Use this everywhere a test submits the finding drawer's own form. A test that means to click the
// library dialog's "Create item" on purpose keeps its own explicit
// ".peart-library-item-dialog form button[type=\"submit\"]" selector -- this helper only ever means the
// finding's own submit, never a stand-in for "whichever submit button happens to be around".
func SubmitFinding() chromedp.Action {
	const selector = `.peart-drawer-foot button[type="submit"]`
	return chromedp.ActionFunc(func(ctx context.Context) error {
		return chromedp.Run(ctx,
			chromedp.WaitVisible(selector, chromedp.ByQuery),
			chromedp.Click(selector, chromedp.ByQuery),
		)
	})
}

// DesktopViewport sizes the browser above the shell's own 900px breakpoint, where the navigation
// sidebar is a column rather than a drawer (task REDESIGN-NAV).
//
// A test that reaches another screen by clicking a sidebar link needs it: chromedp's default window
// is narrower than that breakpoint, so without it the sidebar is off canvas and the click lands on
// nothing. Tests that drive the drawer itself set their own narrow viewport instead.
func DesktopViewport() chromedp.Action {
	return chromedp.EmulateViewport(1280, 800)
}
