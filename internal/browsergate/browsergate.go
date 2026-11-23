// SPDX-License-Identifier: AGPL-3.0-only

// Package browsergate decides what a browser test does when no browser can be launched: skip it,
// which is the right answer on a contributor's machine, or fail it, which is the only right answer
// on a runner.
//
// It exists because the skip has a failure mode the gate applauds. The check for "can a browser run
// here" is the launch attempt itself, so a machine where Chrome cannot start skips every test in
// internal/webtest and internal/portaltest, in silence, and a run that executed no browser test at
// all reports success. That is not hypothetical: it is the state the CI's browser job was found in
// after the runner image began restricting unprivileged user namespaces, where the only red came
// from the five browser tests of internal/httpapi, which did not pass through the guard at all
// (task THE-GATE-SAYS-WHEN-THE-BROWSER-NEVER-RAN). The suite that costs the most had a mode in
// which it disappeared and nothing said so.
//
// The requirement is carried by this project's own environment variable and never by a generic
// CI one, so that running this suite inside somebody else's pipeline cannot inherit the strict mode
// by accident, and so that a developer who turns it on is someone who typed this name.
//
// A leaf package importing only the standard library, on the model of internal/browserprofile and
// internal/browserrun and for the same reason those two give: internal/webtest imports
// internal/httpapi, and the browser tests of internal/httpapi are in package httpapi rather than
// package httpapi_test, so a helper living in internal/webtest would be a cycle for them.
//
// What has to agree between the suites is the decision and the probe's deadline, and that is what
// lives here. The probe itself does not: each suite keeps its own, built from its own launcher,
// because a probe that started a browser differently from the tests it gates would be answering
// about a browser nobody runs. How long that launch may take is the other half, and it is a property
// of the machine rather than of either suite, which is why ProbeTimeout is here and the probes are
// not (task THE-BROWSER-PROBE-HAS-ONE-DEADLINE).
package browsergate

import (
	"fmt"
	"os"
	"time"
)

// ProbeTimeout is how long a browser-gate probe gets to launch a browser and navigate, once per test
// binary. It lives in this package, which already owns the decision the probe feeds, because the
// question it answers belongs to neither suite: "how long does Chromium take to come up on this
// machine" is a fact about the machine, and both probes ask it.
//
// Sixty seconds, and NOT derived from either suite's per-test deadline, which is the mistake this
// constant corrects. internal/webtest/chrome.go caps a browser test at BrowserTestTimeout, sixty
// seconds, and internal/httpapi caps its own five at browserTestTimeout, twenty. So "derive the
// probe from the per-test deadline" gives two different answers to one question, and the smaller of
// them is twenty seconds for the same cold Chromium already measured missing ten. A per-test
// deadline is a budget for a test's work, chosen per suite; a probe deadline is a limit on a browser
// starting, and the machine does not care which suite is asking.
//
// The measurement that put the number here, rather than an argument. Run 45189771749, 2026-11-23,
// where BOTH browser jobs lost their first attempt to a cold browser, each under a ten-second probe
// of its own:
//
//   - browser-webtest: attempt 1 failed in 14.5s with every test reporting "no working
//     Chrome/Chromium found: context deadline exceeded", and attempt 2, five seconds later and with
//     the browser's pages warm, launched it and ran the suite for half an hour. Nothing else differed
//     between the two -- same runner, same sandbox setting, same binary.
//   - browser-portal: attempt 1 reported FAIL internal/portaltest 15.342s and FAIL
//     internal/httpapi 10.219s, both of them that probe and not a test, and attempt 2 came back ok at
//     202.538s and 6.249s.
//
// A literal duration at a probe's call site is how the ten seconds arrived and survived every reading
// of the file it sat in, so neither probe writes one: both read this.
//
// The cost falls on a machine that genuinely has no browser, which now waits this long before the
// first skip -- once per test binary rather than once per test, which is what each probe's sync.Once
// is for. Accepted for the same reason the per-test deadlines are generous: a shared machine, and
// -race multiplying every Go-side operation's cost.
//
// Named for the probe and not for the browser, deliberately. An exported constant in a leaf package
// invites a third consumer that is not a probe, the name is the only defence against that, and a
// caller looking for "how long a browser may take" for some other purpose should not be able to read
// this one as theirs.
const ProbeTimeout = 60 * time.Second

// RequireEnv is the variable that turns the absence of a browser from a skip into a failure. Any
// non-empty value turns it on, including "0": this is a switch rather than a flag, and a caller who
// wants it off leaves it unset, which is also what every machine that never heard of it does.
const RequireEnv = "PEART_REQUIRE_BROWSER"

// Required reports whether this process was told to insist on a working browser.
func Required() bool {
	return os.Getenv(RequireEnv) != ""
}

// Verdict reports what to say when probeErr is the error from trying to launch a browser, and
// whether saying it must fail the test rather than skip it. required is passed in rather than read
// here so that the decision is a pure function of its two inputs and can be tested as one.
//
// Both messages name the launch error, because the cause is the same in either mode and a reader
// who sees only "required" learns nothing about why there was no browser. The failing one also
// names the variable, since the person reading that line is the one who needs to know which switch
// produced a failure where they expected a skip.
func Verdict(probeErr error, required bool) (message string, fatal bool) {
	cause := fmt.Sprintf("no working Chrome/Chromium found: %v", probeErr)
	if !required {
		return "skipping browser test: " + cause +
			" (see internal/webtest's package doc comment for how to install one locally)", false
	}
	return cause + "; " + RequireEnv + " is set, so this run requires a browser: a browser suite" +
		" that skips itself reports success without having tested anything, which is the outcome" +
		" that switch exists to prevent", true
}
