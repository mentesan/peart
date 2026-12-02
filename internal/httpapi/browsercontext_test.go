// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"context"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chromedp/cdproto/log"
	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browsergate"
	"github.com/mentesan/peart/internal/browserprofile"
	"github.com/mentesan/peart/internal/browserrun"
)

// browserTestTimeout is the deadline every browser test in this package already carried, kept as the
// literal each of them used so that moving the construction into one place changes nothing about how
// long any of them may run.
const browserTestTimeout = 20 * time.Second

// newBrowserContext returns a chromedp context whose profile directory belongs to this package.
//
// This is the third browser suite in the repository, after internal/webtest and internal/portaltest,
// and it was the one nobody had counted: five contexts across three files, each built straight from
// chromedp.NewContext, each leaving chromedp to make and remove its own chromedp-runner directory --
// a removal that loses a race and swallows the error (browserprofile.New documents the mechanism and
// the measurements).
//
// The rule lives in internal/browserprofile rather than in internal/webtest, where it started,
// because these tests are in package httpapi and internal/webtest imports internal/httpapi: calling
// into webtest from here would be an import cycle. browserprofile imports nothing of this project,
// so it cannot be in one.
//
// The cleanups are registered in the order that makes them run in the right one. t.Cleanup runs in
// reverse, so removeProfile first means removeProfile last: the browser is reaped, then its profile
// goes. The other way round fails, and fails loudly and confusingly -- "unlinkat .../Default:
// directory not empty", across a whole package.
func newBrowserContext(t *testing.T) context.Context {
	t.Helper()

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
	ctx, cancel = context.WithTimeout(ctx, browserTestTimeout)
	t.Cleanup(cancel)
	return ctx
}

var (
	browserProbeOnce sync.Once
	browserProbeErr  error
	browserProbeTook time.Duration
)

// probeLauncher is what this suite calls itself on the probe's own line. These five tests launch a
// browser from the allocator's defaults rather than from internal/webtest's window size and
// profile, so the two probes measure two launches and the line has to say which one it timed.
const probeLauncher = "httpapi"

// requireBrowser is this package's half of the guard internal/webtest's RequireChrome is for the
// other two suites. These five tests used to carry only a testing.Short() check, so on a machine
// where Chrome cannot start they did not skip: they ran, and failed with the browser's own start-up
// dump. That made them the only thing red on a runner whose Chrome was broken, while the suites
// that did have the guard skipped in silence, which is how a job could report that nothing was
// wrong while no browser test had run at all (task THE-GATE-SAYS-WHEN-THE-BROWSER-NEVER-RAN).
//
// The probe is this package's own, built from newBrowserContext's own options above rather than
// from webtest's, because the question is whether a browser starts the way these tests start one.
// The decision about what to do with the answer is not local: internal/browsergate holds it, so
// that this package and webtest cannot drift into answering it differently.
func requireBrowser(t *testing.T) {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping browser test in -short mode (go test -short)")
	}
	browserProbeOnce.Do(func() {
		profileDir, removeProfile := browserprofile.New()
		defer removeProfile()

		opts := chromedp.DefaultExecAllocatorOptions[:]
		if profileDir != "" {
			opts = append(opts, chromedp.UserDataDir(profileDir))
		}
		allocCtx, allocCancel := chromedp.NewExecAllocator(context.Background(), opts...)
		defer allocCancel()
		ctx, cancel := chromedp.NewContext(allocCtx)
		defer cancel()
		ctx, cancel = context.WithTimeout(ctx, browsergate.ProbeTimeout)
		defer cancel()

		begin := time.Now()
		browserProbeErr = browserrun.Run(ctx, chromedp.Navigate("about:blank"))
		browserProbeTook = time.Since(begin)
		// Inside the Once, and not in reportBrowserProbe below, which every browser test calls: one
		// cold launch was measured, so one line reports it.
		browsergate.SayProbeOutcome(os.Stderr, probeLauncher, browserProbeTook, browserProbeErr)
	})
	reportBrowserProbe(t, browserProbeErr, browserProbeTook)
}

// browserProbeReporter is the part of *testing.T that reportBrowserProbe uses, so that the guard's
// two modes can be exercised on the path the guard takes. The condition they turn on is "no browser
// on this machine", which a machine with one cannot produce.
type browserProbeReporter interface {
	Helper()
	Fatal(args ...any)
	Skip(args ...any)
}

// reportBrowserProbe is internal/webtest's function of the same name, kept here rather than
// imported for the reason this file already gives: that package imports this one.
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

// securityLogLabel reports how a Log-domain entry should be named in a failure message, and whether
// it is one a browser test must fail on at all.
//
// It is internal/webtest.securityLogLabel, kept here rather than imported for the reason this file
// already gives twice: that package imports this one. The three listeners in this package's browser
// tests each carried their own copy of the detection, all of them announcing every security-sourced
// entry as a CSP violation, which is the mislabel task
// THE-POLICY-DOES-NOT-NAME-A-FEATURE-THE-BROWSER-DROPPED removed from the Watcher. The copies had
// the same line, so they get the same fix; that there are now two labelling functions and nothing
// keeping them in agreement is recorded in that task's report as the structural follow-up.
func securityLogLabel(entry *log.Entry) (string, bool) {
	if entry == nil {
		return "", false
	}
	if strings.Contains(entry.Text, "Content Security Policy") {
		return "CSP violation: " + entry.Text, true
	}
	if entry.Source == log.SourceSecurity {
		return "browser security log entry: " + entry.Text, true
	}
	return "", false
}
