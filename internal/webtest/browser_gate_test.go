// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/mentesan/peart/internal/browsergate"
)

// probeRecorder stands in for *testing.T so that both modes of the guard can be exercised on the
// path RequireChrome takes. Neither Fatal nor Skip can be observed on a real *testing.T, and the
// condition under test -- a machine with no usable browser -- is one this machine cannot be put
// into: chromedp v0.16.0 honours no CHROME_PATH, and brokenBrowserPath is exempt from the probe on
// purpose, so the error is injected where the probe would have produced it.
type probeRecorder struct {
	fatal   bool
	skipped bool
	message string
}

func (r *probeRecorder) Helper() {}

func (r *probeRecorder) Fatal(args ...any) {
	r.fatal = true
	r.message = fmt.Sprint(args...)
}

func (r *probeRecorder) Skip(args ...any) {
	r.skipped = true
	r.message = fmt.Sprint(args...)
}

// TestBrowserGateFailsOnlyWhenTheRunRequiresABrowser is criteria 1 and 2 of task
// THE-GATE-SAYS-WHEN-THE-BROWSER-NEVER-RAN, and both halves are asserted because only the pair
// distinguishes this guard from one that always fails and from the one it replaced, which always
// skipped. The third case is the one that must not become collateral: a machine that does have a
// browser is not reported at all, in either mode.
func TestBrowserGateFailsOnlyWhenTheRunRequiresABrowser(t *testing.T) {
	probeErr := errors.New("chrome failed to start: No usable sandbox!")
	// A duration the probe could plausibly have taken, and distinctive enough that finding it in the
	// message proves it was carried rather than coincided with something else in the sentence.
	const probeTook = 1500 * time.Millisecond

	for _, tc := range []struct {
		name        string
		require     string
		probeErr    error
		wantFatal   bool
		wantSkipped bool
		why         string
	}{
		{
			name: "no browser and nothing requires one", require: "", probeErr: probeErr,
			wantSkipped: true,
			why:         "a contributor with no browser installed must still be able to run go test ./...",
		},
		{
			name: "no browser and the run requires one", require: "1", probeErr: probeErr,
			wantFatal: true,
			why: "on a runner the skip is how the whole suite disappears while the job reports" +
				" success, which is the defect this switch exists to end",
		},
		{
			name: "a working browser, requirement off", require: "", probeErr: nil,
			why: "the guard says nothing when there is nothing wrong",
		},
		{
			name: "a working browser, requirement on", require: "1", probeErr: nil,
			why: "requiring a browser is not requiring a failure",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(browsergate.RequireEnv, tc.require)
			var r probeRecorder
			reportBrowserProbe(&r, tc.probeErr, probeTook)

			if r.fatal != tc.wantFatal {
				t.Errorf("failed = %t, want %t (message %q): %s", r.fatal, tc.wantFatal, r.message, tc.why)
			}
			if r.skipped != tc.wantSkipped {
				t.Errorf("skipped = %t, want %t (message %q): %s", r.skipped, tc.wantSkipped, r.message, tc.why)
			}
			if tc.probeErr != nil && !strings.Contains(r.message, "No usable sandbox!") {
				t.Errorf("message = %q, and it never names why the browser did not start", r.message)
			}
			if tc.wantFatal && !strings.Contains(r.message, browsergate.RequireEnv) {
				t.Errorf("message = %q, and it never names the switch that turned a skip into a"+
					" failure", r.message)
			}
			// The duration travels the path the site takes, and not only the formatter's own test:
			// what the reader of a refusal has to be able to tell apart is a browser that failed to
			// start from one that never finished starting, and the number is the only thing that says
			// which (task THE-PROBE-SAYS-HOW-LONG-IT-TOOK).
			if tc.probeErr != nil && !strings.Contains(r.message, "1.5s") {
				t.Errorf("message = %q, and it never says how long the probe waited", r.message)
			}
		})
	}
}
