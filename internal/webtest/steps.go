// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

// Step is one named piece of a browser test's own sequence.
//
// A long chromedp.Run under a single t.Fatalf reports a timeout as the whole sequence expiring,
// naming nothing: the reader learns that something took too long, not which gesture never happened
// (task BROWSER-WAITS-MATCH-ASSERTIONS, where exactly that cost a measurement). Running the sequence
// step by step costs one round trip per step and buys a failure that says where it stopped.
type Step struct {
	Name string
	Do   chromedp.Action
}

// stallReportAfter is how long one step may take before the run says, once, what the page looked like
// while it waited.
//
// Well above the 13.99 seconds the slowest passing test of the 915b9fe gate run took, and well below
// the 60-second deadline the stalling ones burn whole: a step past this is not slow, it is stuck, and
// the difference between a browser that stopped answering and a page that is answering fine while a
// gesture never lands is the difference between two entirely different repairs (task
// BROWSER-SUITE-HANGS-AT-THE-DEADLINE).
const stallReportAfter = 15 * time.Second

// stallProbeTimeout bounds the question itself. The browser is long since allocated when a stall
// report is taken, so a deadline here bounds the asking and not the browser.
const stallProbeTimeout = 5 * time.Second

// RunSteps runs each step in order and fails the test naming the one that did not finish. Fatal
// rather than Error: the steps that follow assume the ones before them happened.
func RunSteps(ctx context.Context, t *testing.T, steps ...Step) {
	t.Helper()
	runStepsDiagnosing(ctx, t, nil, steps...)
}

// stepDiagnosis is a reading one test takes of its own subject when a step of that test gives up,
// added to the failure the runner reports.
//
// A step's own error says what the gesture could not do: the selector that never matched, the wait
// that expired, the click that landed elsewhere. What it cannot say is which state the page was in
// to produce that, because the helper that failed knows nothing about the component under test. The
// reading belongs to the test, which does, and the runner is only where it gets attached to the
// failure (task THE-GIVE-UP-NAMES-THE-STATE-THAT-SWALLOWED-THE-WARNING).
//
// It returns text and never an error, because this runs on the way to a failure that is already
// decided: a diagnosis that could itself fail would replace one report with another, and the reader
// would lose the first.
type stepDiagnosis func(context.Context) string

// runStepsDiagnosing is RunSteps with that reading. Unexported, and RunSteps delegates to it: the
// steps and the diagnosis are one loop, and no caller outside this package has ever run either.
func runStepsDiagnosing(ctx context.Context, t *testing.T, diagnose stepDiagnosis, steps ...Step) {
	t.Helper()
	for _, step := range steps {
		stop := WatchStall(ctx, t, step.Name)
		err := chromedp.Run(ctx, step.Do)
		stop()
		if err == nil {
			continue
		}
		if diagnose == nil {
			t.Fatalf("step %q: %v", step.Name, err)
		}
		// Bounded here rather than inside each diagnosis, and bounded by the stall probe's own
		// deadline for the same reason that one has: the browser is long since allocated, so this
		// deadline bounds the asking. A ctx already done yields one that is done too, and the
		// diagnosis then reports a page that did not answer beside whatever it knows from the Go
		// side, which is the half that survives a dead browser.
		probeCtx, cancel := context.WithTimeout(ctx, stallProbeTimeout)
		state := diagnose(probeCtx)
		cancel()
		t.Fatalf("step %q: %v\n\tstate when it gave up: %s", step.Name, err, state)
	}
}

// sayStall writes one stall line to the run's own stderr. Same deliberate discard as the census's
// own say: a log line that could not be written must not fail the suite it is reporting on.
func sayStall(format string, args ...any) {
	_, _ = fmt.Fprintf(os.Stderr, format, args...)
}

// WatchStall starts watching one stretch of a browser test and returns the function that ends the
// watch. Exported for the tests that are one long chromedp.Run rather than named steps: those stall
// the same way and, until they are converted, this is what gives their stall a reading.
func WatchStall(ctx context.Context, t *testing.T, label string) func() {
	t.Helper()
	done := make(chan struct{})
	go reportStall(ctx, t.Name(), label, done)
	return func() { close(done) }
}

// reportStall writes one line about a step that is taking far too long, and returns quietly for every
// step that is not.
//
// Written to stderr rather than through t: this outlives the step it watches by design, and a t.Logf
// after its test has finished is a panic. The line carries the test and step names, so it is
// attributable in a log of a whole run.
func reportStall(ctx context.Context, testName, stepName string, done <-chan struct{}) {
	select {
	case <-done:
		return
	case <-time.After(stallReportAfter):
	}
	probeCtx, cancel := context.WithTimeout(ctx, stallProbeTimeout)
	defer cancel()
	var page string
	err := chromedp.Run(probeCtx, chromedp.Evaluate(`(() => JSON.stringify({
		url: document.location.pathname + document.location.search,
		ready: document.readyState,
		title: document.title,
		openDialogs: document.querySelectorAll("dialog[open]").length,
		elements: document.querySelectorAll("*").length,
		// What an open dialog is showing, which is what tells a view still waiting for its own data
		// from one that arrived and rendered something else.
		dialogSays: Array.from(document.querySelectorAll("dialog[open]"))
			.map((d) => d.textContent.replace(/\s+/g, " ").trim().slice(0, 200)),
		listStates: Array.from(document.querySelectorAll("peart-list-state"))
			.map((el) => el.getAttribute("state")),
		// A dialog present and closed tells a control whose click never ran from a view that opened and
		// is waiting for something: the two are opposite repairs.
		closedDialogs: Array.from(document.querySelectorAll("dialog:not([open])"))
			.map((d) => d.className || "(unclassed)"),
		// A button that was really pressed holds focus: mousedown focuses it. body means no press
		// landed on any control.
		focus: document.activeElement ? document.activeElement.tagName + "." +
			(typeof document.activeElement.className === "string" ? document.activeElement.className : "?") : "none",
	}))()`, &page))
	if err != nil {
		sayStall("webtest-stall: at=%s test=%s step=%q the browser stopped answering after "+
			"%s: %v\n", time.Now().Format("15:04:05"), testName, stepName, stallReportAfter, err)
		return
	}
	sayStall("webtest-stall: at=%s test=%s step=%q still waiting after %s; the browser "+
		"answers and the page says %s\n", time.Now().Format("15:04:05"), testName, stepName,
		stallReportAfter, page)
}
