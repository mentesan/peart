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
// What has to agree between the suites is the decision, and that is what lives here. The probe does
// not: each suite keeps its own, built from its own launcher, because a probe that started a
// browser differently from the tests it gates would be answering about a browser nobody runs.
package browsergate

import (
	"fmt"
	"os"
)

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
