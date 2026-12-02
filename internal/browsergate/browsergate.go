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
// What has to agree between the suites is the decision, the probe's deadline and what the probe says
// about itself, and that is what lives here. The probe itself does not: each suite keeps its own,
// built from its own launcher, because a probe that started a browser differently from the tests it
// gates would be answering about a browser nobody runs. How long that launch may take is the second
// half, and it is a property of the machine rather than of either suite, which is why ProbeTimeout
// is here and the probes are not (task THE-BROWSER-PROBE-HAS-ONE-DEADLINE). What the probe says
// about itself is the third, and it is here for the same reason: a line each suite worded for
// itself would be two series where the decision needs one (task THE-PROBE-SAYS-HOW-LONG-IT-TOOK).
package browsergate

import (
	"fmt"
	"io"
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

// probeLinePrefix heads the line a successful probe leaves behind, and it is stable and greppable
// because a single reading is worth nothing: the decision this line exists to inform needs a series,
// and a series is assembled out of many job logs with grep and awk rather than by reading them.
//
// Shaped like the suite's census lines (internal/webtest/browser_census.go), which are a prefix and
// then key=value fields, for the same reason. The prefix itself names no suite, so that one grep
// collects every reading there is; which probe took one is a field on the line and never part of
// its head, because a head that varied would be as many greps as there are suites.
const probeLinePrefix = "peart-browser-probe:"

// SayProbeOutcome writes the one line a browser-gate probe leaves behind when a browser did start,
// and writes nothing when none did.
//
// The silence on failure is not an omission, it is the other half of the same report: Verdict
// already puts the duration beside the cause, and whoever reads a refusal needs one message about
// it rather than two. What had no line at all was the success, and that is why this gate could only
// ever be read at its tail. Three probes refused in two days against the sixty seconds of
// ProbeTimeout, and nothing anywhere said what a probe costs when it works, so there was no way to
// tell a ceiling with room to spare from one being grazed (task THE-PROBE-SAYS-HOW-LONG-IT-TOOK).
//
// launcher names which probe took the reading, because the two probes do not launch the same
// browser: internal/webtest starts one with that suite's own window size and profile directory, and
// internal/httpapi with the allocator's defaults. Without the field a grep over job logs returns
// durations with no key, and the two cannot be told apart even in principle. The value names the
// probe and not the test binary, which is why a run of internal/portaltest reports webtest's: that
// suite has no probe of its own and calls webtest.RequireChrome, so webtest's launch is the one
// that was measured.
//
// Whether the two differ systematically is NOT known, and the field is here so that the question
// can be asked rather than because the answer is in hand. Seven readings on one machine on
// 2026-12-02 span 465ms to 2.119s for webtest and 932ms to 2.268s for httpapi: fully overlapping,
// with the ordering reversing between isolated runs and a full gate run. On that evidence what
// dominates is the state of the machine and not the launcher, which is an argument for the field
// and not against it, because a bag of durations could not have said even that much.
//
// The limit travels with the reading rather than being looked up when the log is read, so that a
// point stays interpretable after ProbeTimeout changes. A duration without the ceiling it was
// measured under is not a data point about a ceiling.
//
// The write error is discarded deliberately, as the census's own say discards it: this is a report
// about a run, going to that run's stderr, and failing a browser suite because one log line could
// not be written would cost more than the missing line.
func SayProbeOutcome(w io.Writer, launcher string, took time.Duration, probeErr error) {
	if probeErr != nil {
		return
	}
	_, _ = fmt.Fprintf(w, "%s launcher=%s took=%s limit=%s\n",
		probeLinePrefix, launcher, probeDuration(took), ProbeTimeout)
}

// probeDuration renders how long a probe took, the one way both of its outcomes render it. Rounded
// to the millisecond, as the census rounds its own readings: a probe that launches a browser costs
// hundreds of milliseconds at best and a minute at worst, and nanoseconds in that range are noise
// that makes two readings harder to compare rather than easier.
func probeDuration(took time.Duration) string {
	return took.Round(time.Millisecond).String()
}

// Verdict reports what to say when probeErr is the error from trying to launch a browser, how long
// that attempt took, and whether saying it must fail the test rather than skip it. required is
// passed in rather than read here so that the decision is a pure function of its inputs and can be
// tested as one.
//
// Both messages name the launch error, because the cause is the same in either mode and a reader
// who sees only "required" learns nothing about why there was no browser. The failing one also
// names the variable, since the person reading that line is the one who needs to know which switch
// produced a failure where they expected a skip.
//
// Both also name the duration, and that is the half this message was missing. "No browser came up"
// and "no browser came up within the sixty seconds the gate allows" send the reader to different
// questions, and only the second one says which of the two it was without them going to look up a
// constant (task THE-PROBE-SAYS-HOW-LONG-IT-TOOK).
func Verdict(probeErr error, took time.Duration, required bool) (message string, fatal bool) {
	cause := fmt.Sprintf("no working Chrome/Chromium found after %s: %v", probeDuration(took), probeErr)
	if !required {
		return "skipping browser test: " + cause +
			" (see internal/webtest's package doc comment for how to install one locally)", false
	}
	return cause + "; " + RequireEnv + " is set, so this run requires a browser: a browser suite" +
		" that skips itself reports success without having tested anything, which is the outcome" +
		" that switch exists to prevent", true
}
