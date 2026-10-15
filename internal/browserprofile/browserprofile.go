// SPDX-License-Identifier: AGPL-3.0-only

// Package browserprofile owns the temporary profile directory a chromedp browser runs against, for
// every suite in this repository that starts one.
//
// It exists because three packages need the same rule and one of them cannot import another: the
// browser tests of internal/httpapi are in package httpapi, and internal/webtest imports
// internal/httpapi, so reaching back the other way is a cycle the compiler refuses. This package
// imports nothing of this project at all -- only os and time -- so no package here can import it
// into a cycle. Moving the rule down here is what keeps it in one place; the alternative was three
// copies of something whose failure mode is silent.
package browserprofile

import (
	"os"
	"time"
)

// Prefix is what every profile directory this package creates is named with, and the one definition
// of it in the repository. Exported because identifying this suite's own browsers is done by it:
// internal/webtest's census reads it from here rather than carrying a copy, after a copy that had
// gone stale counted zero for six weeks (task THE-CENSUS-COUNTS-WHAT-THE-SUITE-ACTUALLY-LAUNCHES).
//
// A process is attributable because New's directory reaches the browser's command line as
// --user-data-dir, and a leftover directory because it sits in os.TempDir with this on the front.
const Prefix = "peart-browser-profile-"

// removalBudget is how long New's own remove func keeps trying before it gives up, and it is
// generous because it is only ever spent when the removal fails: a directory that comes away on the
// first attempt costs nothing. Measured over a full pass of internal/portaltest, fifty-three of
// fifty-five came away at once.
const (
	removalAttempts = 200
	removalInterval = 10 * time.Millisecond
)

// New creates a browser profile directory the caller owns, and returns it with the func that removes
// it. Pass the directory to chromedp.UserDataDir, and call the func after the browser is gone.
//
// The leak it fixes is chromedp's, and it is silent. Left to itself, chromedp makes a
// chromedp-runner* directory, and after the browser exits it removes it in a goroutine -- with a
// 10 ms pause first, because, in its own words, "sometimes files/directories are still created in
// the user data directory at this point". When that removal fails anyway the error goes into
// cancelErr and nobody ever reads it, so the directory simply stays. Measured over one green pass:
// 128 left by internal/webtest and 16 by internal/portaltest, 326 KiB each, about 41 MiB for one run
// of one package. A working session had 1731 of them, on the order of half a gigabyte.
//
// Setting user-data-dir makes chromedp skip its own creation and removal entirely (allocate.go:
// removeDir stays false), so the directory is ours and so is getting rid of it.
//
// Order matters, and it is the caller's to get right: the browser has to be reaped before the
// directory goes. Removing it under a live browser does not work, and it does not work loudly --
// "TempDir RemoveAll cleanup: unlinkat .../Default: directory not empty", across a whole package.
// In t.Cleanup, which runs in reverse, that means registering this removal BEFORE the cancel.
//
// The removal retries rather than sleeping a fixed time. The browser process is already gone by the
// time the allocator's cancel returns -- that cancel waits on the same WaitGroup the exit goroutine
// signals -- but the last files can land a moment after, which is the race chromedp papers over with
// its 10 ms. Retrying says what is being waited for; a sleep would only say how long.
func New() (dir string, remove func()) {
	dir, err := os.MkdirTemp("", Prefix)
	if err != nil {
		// A machine that cannot make a temporary directory fails the first browser action anyway.
		// Returning "" leaves chromedp to its own behaviour, which is the old leak and nothing worse.
		return "", func() {}
	}
	return dir, func() {
		for attempt := 0; attempt < removalAttempts; attempt++ {
			if err := os.RemoveAll(dir); err == nil {
				return
			}
			time.Sleep(removalInterval)
		}
		// Two seconds and the directory is still busy: leave it rather than fail a test over
		// housekeeping. A run killed by a signal, a panic or a deadline skips this entirely, the way
		// it skips every deferred cleanup, and that residue is expected.
	}
}
