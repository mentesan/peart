// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browsererror"
	"github.com/mentesan/peart/internal/browsergate"
	"github.com/mentesan/peart/internal/browserprofile"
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
	chromeCheckTook time.Duration
)

// probeLauncher is what this suite calls itself on the probe's own line. It names the launch that
// was measured rather than the test binary that printed it, which is why a run of
// internal/portaltest reports this name too: that suite calls RequireChrome below instead of
// probing for itself, so this is the browser whose start-up it waited for.
const probeLauncher = "webtest"

// RequireChrome skips t, with a clear reason, unless a browser test can actually run: either
// testing.Short() is set, or no working Chrome/Chromium could be launched at all. The launch attempt
// itself is the check -- chromedp's own binary lookup already knows every place a browser might be
// installed far better than this package would by guessing paths, so this asks it directly rather
// than re-implementing that search. That lookup is the allocator's own list of well-known paths and
// nothing else: the pinned chromedp v0.16.0 reads no CHROME_PATH, as this comment used to say it
// did, so there is no environment variable that points this probe at another binary. It only pays that
// cost once per test binary run (sync.Once), not once per test: dozens of browser tests calling
// RequireChrome each launch and close their own browser afterward regardless, but only the first call
// also has to find out whether a browser exists at all.
func RequireChrome(t *testing.T) {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping browser test in -short mode (go test -short)")
	}

	chromeCheckOnce.Do(func() {
		// Deliberately the healthy launcher, never the fault injection below: what this decides is
		// whether browser tests run at all on this machine, and a test proving that a broken browser is
		// reported must not be skipped for having one.
		ctx, cancel := newBrowserContextWith(context.Background(), "")
		defer cancel()
		ctx, cancel = context.WithTimeout(ctx, browsergate.ProbeTimeout)
		defer cancel()
		begin := time.Now()
		chromeCheckErr = chromedp.Run(ctx, chromedp.Navigate("about:blank"))
		chromeCheckTook = time.Since(begin)
		// Inside the Once, and not in reportBrowserProbe below, which every browser test calls. The
		// reading is about one cold launch on this machine, so a line per test would be hundreds of
		// copies of a single measurement and nothing more.
		browsergate.SayProbeOutcome(os.Stderr, probeLauncher, chromeCheckTook, chromeCheckErr)
	})
	reportBrowserProbe(t, chromeCheckErr, chromeCheckTook)
}

// browserProbeReporter is the part of *testing.T that reportBrowserProbe uses. It exists so that
// the guard's own two modes can be tested against the code path the guard actually takes: the
// condition they turn on is "no browser on this machine", which cannot be produced on a machine
// that has one. chromedp v0.16.0 reads no CHROME_PATH (measured: the string appears nowhere in the
// module), and brokenBrowserPath below is deliberately exempt from the probe above, so there is no
// environment variable that makes a working machine answer as a broken one.
type browserProbeReporter interface {
	Helper()
	Fatal(args ...any)
	Skip(args ...any)
}

// reportBrowserProbe turns the probe's answer into this run's verdict. Which of the two modes
// applies is not this package's decision: internal/browsergate owns it so that internal/httpapi's
// own browser tests, which cannot import this package, cannot drift into answering it differently.
// Skipping is right on a machine with no browser installed; on a runner it means the most expensive
// suite in the repository vanished and the gate applauded.
func reportBrowserProbe(r browserProbeReporter, probeErr error, took time.Duration) {
	r.Helper()
	if probeErr == nil {
		return
	}
	message, fatal := browsergate.Verdict(probeErr, took, browsergate.Required())
	if fatal {
		r.Fatal(message)
		return
	}
	r.Skip(message)
}

// browserErrors is this package's one browser error channel, shared by every browser it starts: the
// hook is installed per context and the summary is printed once per package run, and package scope is
// the only thing that connects the two. Threading a sink through newBrowserContext instead would put
// a counter in the signature of a hundred call sites whose single reader is TestMain. The state is a
// count, written by the hook and read at the end (internal/browsererror), and nothing in cmd/ can
// reach this package.
var browserErrors = browsererror.NewSink(func(format string, args ...any) {
	log.Printf("webtest-browser-error: "+format, args...)
})

// newBrowserContext is what every browser test uses instead of a bare
// chromedp.NewContext(context.Background()): it launches Chrome with an explicit WindowSize above
// shell.css's own 900px "fixed shell" breakpoint, rather than trusting chromedp's own
// DefaultExecAllocatorOptions to pick a window on its own. That default is undocumented and, on at
// least one dev machine's Chrome build, drifted narrower than 900px -- silently collapsing every
// fixed master-detail/cockpit layout to a genuine 0x0 box and hanging every WaitVisible against it
// for the full BrowserTestTimeout, with no error naming the real cause. A test that wants a
// different window (mobile-narrow, a specific desktop width) still overrides this with its own
// explicit chromedp.EmulateViewport right after NewContext, exactly as before.
func newBrowserContext(parent context.Context) (context.Context, context.CancelFunc) {
	return newBrowserContextWith(parent, brokenBrowserPath)
}

// newBrowserContextWith is newBrowserContext with the browser binary named explicitly: "" is the one
// chromedp finds on its own, and anything else is this task's own fault injection.
func newBrowserContextWith(parent context.Context, execPath string) (context.Context, context.CancelFunc) {
	opts := append(chromedp.DefaultExecAllocatorOptions[:], chromedp.WindowSize(1280, 900))
	// Task BROWSER-SUITE-HANGS-AT-THE-DEADLINE: whatever the browser itself says on the way up went
	// nowhere before this. chromedp's own protocol errors already reach stderr; the launched process's
	// output did not, which is exactly where "it never came up" would be written. Kept in a bounded
	// buffer rather than streamed, because a run that already prints a line per test does not need
	// every browser's startup chatter as well: NewWatcher is the first thing every browser test runs,
	// so a browser that cannot start is already reported there, in about three seconds, and this is
	// what that report can quote.
	output := newBrowserOutput()
	opts = append(opts, chromedp.CombinedOutput(output))
	if execPath != "" {
		opts = append(opts, chromedp.ExecPath(execPath))
	}
	profileDir, removeProfile := browserprofile.New()
	if profileDir != "" {
		opts = append(opts, chromedp.UserDataDir(profileDir))
	}

	allocCtx, allocCancel := chromedp.NewExecAllocator(parent, opts...)
	ctx, cancel := chromedp.NewContext(allocCtx,
		chromedp.WithErrorf(browserErrors.Printf),
	)
	return context.WithValue(ctx, browserOutputKey{}, output), func() {
		// Order: the browser first, its profile after. allocCancel waits for the browser process to
		// be reaped, so by the time removeProfile runs there is nothing holding the directory open.
		cancel()
		allocCancel()
		removeProfile()
	}
}

// brokenBrowserPath points every per-test browser at a binary that cannot start, when set: the fault
// injection this task's own proof needs, for the four tests that burned their whole deadline waiting
// on a browser. What is being modelled is a machine whose Chrome works and one test whose browser did
// not come up, so RequireChrome's own pre-flight check above is exempt on purpose. Read once, from the
// environment, so the proof is a plain `go test` invocation with no build tag and no edit to the tests
// it proves.
var brokenBrowserPath = os.Getenv("PEART_WEBTEST_BROWSER_PATH")

type browserOutputKey struct{}

// browserOutput keeps the last few kilobytes the browser wrote, and nothing older: what matters when
// a browser fails to come up is its last words, and an unbounded buffer would hold a whole run's
// chatter to print two lines of it.
type browserOutput struct {
	mu   sync.Mutex
	tail []byte
}

const browserOutputLimit = 8 << 10

func newBrowserOutput() *browserOutput { return &browserOutput{} }

func (o *browserOutput) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.tail = append(o.tail, p...)
	if len(o.tail) > browserOutputLimit {
		o.tail = o.tail[len(o.tail)-browserOutputLimit:]
	}
	return len(p), nil
}

func (o *browserOutput) String() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return strings.TrimSpace(string(o.tail))
}

// browserSaid returns what this context's browser has written, for a failure message that would
// otherwise only be able to say that nothing happened.
func browserSaid(ctx context.Context) string {
	output, ok := ctx.Value(browserOutputKey{}).(*browserOutput)
	if !ok {
		return "(not recorded)"
	}
	if said := output.String(); said != "" {
		return said
	}
	return "(nothing)"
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
//
// Its twenty seconds are its own and deliberately not browsergate.ProbeTimeout: this is not a probe
// for whether a browser starts but for what a browser that already started is allowed to read, and
// it only runs inside a test that has already called RequireChrome, so the cold launch was paid
// before it (task THE-BROWSER-PROBE-HAS-ONE-DEADLINE left it alone for that reason).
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

	ctx, cancel := newBrowserContext(context.Background())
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

// OpenEngagementMembers opens the drawer holding who is on the engagement and who leads it.
func OpenEngagementMembers() chromedp.Action { return OpenEngagementDrawer("members") }

// documentLangPollInterval is how often WaitForDocumentLang asks again. It is the gap between two
// questions, never a stand-in for one: the wait ends when the answer changes, or on the enclosing
// deadline, and never after a fixed delay.
const documentLangPollInterval = 25 * time.Millisecond

// WaitForDocumentLang waits until the document answering is one whose documentElement.lang is lang.
//
// It is what a test waits for across a reload the page triggers on its own -- changing the interface
// language, today's only such case. Nothing that is already on screen can satisfy it: web/js/i18n.js
// sets documentElement.lang from the session locale, so it holds the old locale until the reloaded
// document applies the new one, which is the guarantee TestHTMLLangFollowsSessionLocaleNotTheStatic
// Shell proves on its own.
//
// A Go-side loop rather than chromedp.Poll, because what is being waited for is a navigation: Poll
// runs inside one execution context and is destroyed together with it, so it reports "Inspected
// target navigated or closed" at the exact moment the reload it waits for happens -- measured, in
// twenty runs out of twenty. Each attempt here is its own round trip, so a context replaced
// mid-question is an error to ask through rather than a failure, and the wait still ends on the
// enclosing deadline, unchanged (task HEADER-TITLE-WAITS-FOR-THE-RELOAD).
func WaitForDocumentLang(lang string) chromedp.Action {
	return chromedp.ActionFunc(func(ctx context.Context) error {
		deadline := time.Now().Add(waitHelperLimit)
		last := "(never answered)"
		for time.Now().Before(deadline) {
			var got string
			if err := chromedp.Evaluate(`document.documentElement.lang`, &got).Do(ctx); err == nil {
				if got == lang {
					return nil
				}
				last = got
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(documentLangPollInterval):
			}
		}
		// Its own limit, not the test's (task DRAWER-CLICKS-SETTLE-AND-WAITS-NAME-THEMSELVES): riding
		// the test deadline meant a reload that never landed cost sixty seconds and reported the gesture
		// after it, which is the report this whole line of work exists to stop producing.
		return fmt.Errorf("webtest: WaitForDocumentLang(%q) gave up after %s: the document still says lang=%q, "+
			"so the reload that would carry the new locale never landed", lang, waitHelperLimit, last)
	})
}

// WaitForLocationContaining waits until the page's own URL contains want, ignoring the errors a
// navigation in flight produces: an app that navigates itself (the engagement duplicate flow) tears
// the execution context down under any JS-based poll, so this asks from the Go side and retries
// rather than treating "inspected target navigated" as a failure.
func WaitForLocationContaining(want string) chromedp.Action {
	return chromedp.ActionFunc(func(ctx context.Context) error {
		// waitHelperLimit is this function's own former literal, now shared with the other two waits so
		// all three give up the same way and say so.
		deadline := time.Now().Add(waitHelperLimit)
		last := "(never answered)"
		for time.Now().Before(deadline) {
			var current string
			if err := chromedp.Location(&current).Do(ctx); err == nil {
				if strings.Contains(current, want) {
					return nil
				}
				last = current
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(100 * time.Millisecond):
			}
		}
		return fmt.Errorf("webtest: url never came to contain %q after %s: it is still %s", want, waitHelperLimit, last)
	})
}

// findingsRowExpr is the JS expression that finds the findings.html row (.peart-findings-row) whose
// own text contains text -- undefined if none matches. OpenFindingEditor below is its first caller;
// findings_test.go's own badge, publish and unsaved-changes-switch tests need the same lookup again.
// Only ever matches once something is already selected: this is the narrow master-detail list's own
// row shape, .peart-findings-md, not the wide overview table findings.html now shows before that.
func findingsRowExpr(text string) string {
	return fmt.Sprintf(`Array.from(document.querySelectorAll(".peart-findings-row"))
		.find((r) => r.textContent.includes(%q))`, text)
}

// findingsOverviewRowExpr is findingsRowExpr's own counterpart for findings.html's overview table
// (task FINDINGS-LAYOUT-OVERVIEW, .peart-findings-overview-row): the wide, fully-detailed table
// shown whenever nothing is selected, which first-page auto-selection used to skip past on every
// load before this task retired it. Reaching master-detail at all now means clicking a row here
// first -- SelectFindingFromOverview and OpenFindingEditor below are the two sanctioned ways.
func findingsOverviewRowExpr(text string) string {
	return fmt.Sprintf(`Array.from(document.querySelectorAll(".peart-findings-overview-row"))
		.find((r) => r.textContent.includes(%q))`, text)
}

// findingIDExpr reads the finding-id attribute off findings.html's own single reused editor
// instance (findings-list.js's own doc comment: one <peart-finding-editor>, its finding-id swapped
// on selection rather than a fresh element per open) -- the ground truth for "which finding the
// detail pane currently shows," used by findings_test.go's own navigation and lock tests.
const findingIDExpr = `document.querySelector("peart-finding-editor")?.getAttribute("finding-id")`

// SelectFindingFromOverview clicks the overview table's own row whose text contains rowText (task
// FINDINGS-LAYOUT-OVERVIEW), entering master-detail read-only on it -- the entry point every
// findings.html test now has to go through deliberately for a specific finding, since first-page
// auto-selection no longer does it on arrival. Waits for the transition into master-detail
// (.peart-findings-row, the narrow list) to actually complete, not just for the click to fire; a
// caller that also wants to enter edit mode is OpenFindingEditor below, not this plus a second step,
// since re-clicking the same, already-selected row a second time in the narrow list is a silent
// no-op (_selectFinding's own early return) that would only obscure a real failure to select.
func SelectFindingFromOverview(rowText string) chromedp.Action {
	expr := findingsOverviewRowExpr(rowText)
	return chromedp.ActionFunc(func(ctx context.Context) error {
		return chromedp.Run(ctx,
			chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery),
			// Existence and the click in one wait: the row is looked up while the list may still be
			// reloading, and calling .click() on the find()'s own undefined throws instead of waiting.
			ClickFoundSeeing("the findings overview row containing "+rowText, expr,
				RowTextsExpr(".peart-findings-overview-row")),
			chromedp.WaitVisible(".peart-findings-row", chromedp.ByQuery),
		)
	})
}

// OpenFindingEditor selects the findings.html row whose own text contains rowText and clicks
// "Editar" in the docked detail pane's own footer, entering edit mode on it -- the in-page
// equivalent of what used to open the modal drawer this list no longer mounts.
//
// Task FINDINGS-LAYOUT-OVERVIEW retired first-page auto-selection: arriving at findings.html shows
// the wide overview table now (.peart-findings-overview-row), not the master-detail split, until
// something is actually selected. Every current caller reaches this fresh off a Navigate (or a
// CloseFindingDrawer, which drops the selection and returns to the overview table exactly the same
// way), so this always goes through SelectFindingFromOverview first; there is no caller today that
// invokes this while master-detail is already showing a different finding, and if one ever needs
// to, findingsRowExpr's own narrow-list lookup right after is what that case would extend.
func OpenFindingEditor(rowText string) chromedp.Action {
	expr := findingsRowExpr(rowText)
	return chromedp.ActionFunc(func(ctx context.Context) error {
		if err := chromedp.Run(ctx, SelectFindingFromOverview(rowText)); err != nil {
			return err
		}
		return chromedp.Run(ctx,
			chromedp.Poll(`!!(`+expr+`)`, nil),
			// Settled, not merely visible: this is the Edit button task BROWSER-WAITS-MATCH-ASSERTIONS
			// measured disabled at the instant of the click, and the read-only view draws it too, two
			// hundred pixels from where the editing one puts it.
			ClickWhenStill(`.peart-finding-edit`),
			chromedp.WaitVisible(`peart-finding-editor input[name="title"]`, chromedp.ByQuery),
		)
	})
}

// CloseFindingDrawer collapses the findings.html detail pane through its own close control (task
// FINDINGS-REDESIGN, .peart-findings-detail-close, replacing the modal drawer's own close button)
// and waits for the docked editor to be gone, which is also when _closeDetail's own stopEditing()
// (if anything was being edited) has resolved.
func CloseFindingDrawer() chromedp.Action {
	return chromedp.ActionFunc(func(ctx context.Context) error {
		return chromedp.Run(ctx,
			ClickWhenStill(`.peart-findings-detail-close`),
			chromedp.WaitNotPresent(`peart-finding-editor`, chromedp.ByQuery),
		)
	})
}

// OpenFindingCreate opens the docked pane a finding is created in (task FINDINGS-REDESIGN):
// findings.html's own master-detail docks peart-finding-create directly in the detail column
// instead of the modal drawer this used to open, reached the same way, from the list's own
// "New finding" action.
//
// Idempotent, for the same reason OpenEngagementDrawer is: the coverage screen's own link into
// findings.html?asset=&test_case= opens this pane on arrival.
func OpenFindingCreate() chromedp.Action {
	return chromedp.ActionFunc(func(ctx context.Context) error {
		return chromedp.Run(ctx,
			chromedp.WaitVisible(".peart-findings-new", chromedp.ByQuery),
			chromedp.Evaluate(`(() => {
				if (!document.querySelector("peart-finding-create")) document.querySelector(".peart-findings-new").click();
				return true;
			})()`, nil),
			// The form itself, not merely the element: peart-finding-create loads assets, library
			// items and test cases before it renders anything to fill in.
			chromedp.WaitVisible(`peart-finding-create form`, chromedp.ByQuery),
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
			ClickWhenStill(selector),
			// The hidden input is what the form submits, so waiting on it is waiting for the pick to
			// have actually landed rather than for a class to have been painted.
			chromedp.Poll(fmt.Sprintf(
				`document.querySelector(%q)?.value === %q`,
				strings.TrimSpace(scope+` .peart-sevpick input[name="severity"]`), severity,
			), nil),
		)
	})
}

// SubmitFinding clicks the finding create form's real submit button -- not the first
// `button[type="submit"]` a naive selector finds, which is exactly the recurring bug task HYGIENE-2
// named: peart-library-item-dialog carries its own <form> with its own "Create item" submit, mounted
// by peart-finding-create as a sibling of its own main form, and comes first in document order
// whenever a naive `peart-finding-create form button[type="submit"]` (or worse, a bare `form
// button[type="submit"]`) goes looking. finding_create_test.go hit it first; cockpit_test.go hit it
// again, a deterministic failure against clean main, not load-dependent flake -- the third time the
// same shape of selector caused the same wrong click.
//
// The real submit lives in one of two different footers depending which of peart-finding-create's
// two hosts a test is driving: finding-drawer.js's own real .peart-drawer-foot for the Cockpit
// (unchanged, task FINDINGS-REDESIGN never touches it) and findings.html's own
// .peart-findings-detail-actions for the master-detail pane that redesign replaced the old drawer
// with. Only one is ever on the page at a time -- cockpit.html and findings.html are different pages,
// and findings-list.js never mounts finding-drawer.js any more -- so matching both in one selector is
// unambiguous in practice, not a real "which one" guess.
//
// finding-editor.js's own footer actions (Salvar, Concluir edição, ...) are all type="button", never
// type="submit", in either host -- this selector only ever matches while a create form is docked.
//
// Use this everywhere a test submits the finding drawer's or the finding create pane's own form. A
// test that means to click the library dialog's "Create item" on purpose keeps its own explicit
// ".peart-library-item-dialog form button[type=\"submit\"]" selector -- this helper only ever means the
// finding's own submit, never a stand-in for "whichever submit button happens to be around".
func SubmitFinding() chromedp.Action {
	const selector = `.peart-drawer-foot button[type="submit"], .peart-findings-detail-actions button[type="submit"]`
	return chromedp.ActionFunc(func(ctx context.Context) error {
		return chromedp.Run(ctx, ClickWhenStill(selector))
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

// clickFindingRow clicks the findings screen's row for findingID, in either of the two shapes that
// screen has: the overview table it opens in, and the master-detail list it becomes once something
// is selected. Matched on the display id, the only finding identity either row actually renders.
func clickFindingRow(t *testing.T, app *App, findingID string) chromedp.Action {
	t.Helper()
	finding, err := app.Store.GetFinding(context.Background(), app.Demo.EngagementID, findingID)
	if err != nil {
		t.Fatalf("GetFinding %s: %v", findingID, err)
	}
	return chromedp.Evaluate(`(() => {
	  const label = (r) => (r.querySelector(".peart-findings-row-id") ?? r.firstElementChild)?.textContent.trim();
	  const row = Array.from(document.querySelectorAll(".peart-findings-overview-row, .peart-findings-row"))
	    .find((r) => label(r) === "`+finding.DisplayID+`");
	  if (!row) throw new Error("no row for `+finding.DisplayID+`");
	  row.click();
	})()`, nil)
}

// OpenFindingForEditing selects a finding's row on the findings screen and puts that finding in edit
// mode, waiting first for the editor to be showing it.
//
// The wait before the click is the whole point (task EVIDENCE-SWITCH-CARD-STAYS-EMPTY). Leaving a
// finding is not immediate: the host awaits stopEditing() -- a save if there is a draft, then the lock
// release -- and only then changes finding-id. For that whole window the finding being left is still
// on screen with its own Editar button, and a click there is either taken by it or, once that button
// is disabled during the switch, swallowed by the browser. Either way the finding the test asked for
// never enters edit mode, everything the editing layout renders is missing, and the failure arrives
// thirty seconds later as a deadline naming an empty list.
//
// Measured at d65836a: in four runs of five the button was disabled at the instant of the click, and
// the second finding never reached edit mode; at 42192dc, before that button was ever disabled, the
// click was taken by the finding being left instead, with the same result.
func OpenFindingForEditing(t *testing.T, app *App, findingID string) chromedp.Tasks {
	t.Helper()
	editorOn := `(() => {
		const editor = document.querySelector("peart-finding-editor");
		return !!editor && editor.findingId === "` + findingID + `" && editor.finding?.id === "` + findingID + `" &&
			editor._status === "ready"`
	return chromedp.Tasks{
		clickFindingRow(t, app, findingID),
		chromedp.Poll(editorOn+` && !editor.isEditing; })()`, nil),
		// Clicked still, because entering edit mode moves everything below it.
		ClickWhenStill(".peart-finding-edit"),
		chromedp.Poll(editorOn+` && editor.isEditing; })()`, nil),
	}
}

// ClickEngagementDetailsLink clicks the "Details" link on the portfolio card row for the engagement
// titled title. Three test files wrote this by hand: the row is reached by walking up from the link
// to .peart-portfolio-eng and matching that ancestor's own text, two searches a selector wait can
// express neither of (task A-MISSING-NODE-DOES-NOT-THROW).
func ClickEngagementDetailsLink(title string) chromedp.Action {
	expr := fmt.Sprintf(`Array.from(document.querySelectorAll(".peart-portfolio-engagements-card a")).find(
		(a) => a.closest(".peart-portfolio-eng")?.textContent.includes(%q) && a.textContent.includes("Details")
	)`, title)
	return ClickFoundSeeing("the Details link for the engagement titled "+title, expr,
		RowTextsExpr(".peart-portfolio-eng"))
}
