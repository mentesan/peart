// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
)

// TestProfileDirIsGoneAfterTheContextIsCancelled is criterion 4 of task
// THE-SUITE-TAKES-ITS-PROFILE-DIRECTORY-WITH-IT, and it asserts that the removal happened, not that
// it was called. A cleanup that runs and fails is exactly the shape of the leak being fixed:
// chromedp's own removal is called every time and simply loses a race, and its error goes into a
// field nobody reads.
func TestProfileDirIsGoneAfterTheContextIsCancelled(t *testing.T) {
	RequireChrome(t)

	// The difference between before and after, not everything matching the prefix: other browsers
	// live in this same process -- RequireChrome's one-off check, and whatever the previous test left
	// mid-teardown -- and asserting about their directories would be asserting about someone else's
	// cleanup.
	before := profileDirsUnder(t)
	ctx, cancel := newBrowserContext(context.Background())
	dirs := newSince(before, profileDirsUnder(t))
	if len(dirs) == 0 {
		cancel()
		t.Fatal("no profile directory was created for this browser, so the rest of this test would" +
			" be asserting that nothing was removed -- which any implementation satisfies")
	}

	// A real browser, actually started: a directory nobody wrote to would come away on the first
	// attempt whatever the ordering, and prove nothing about the invariant.
	if err := browserrun.Run(ctx, chromedp.Navigate("about:blank")); err != nil {
		cancel()
		t.Fatalf("chromedp.Run: %v", err)
	}

	cancel()

	for _, dir := range dirs {
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Errorf("%s still exists after the context was cancelled (stat error: %v). The cancel"+
				" closes the browser and then removes the profile; a directory still here means the"+
				" removal ran too early, or did not run", dir, err)
		}
	}
}

// TestProfileDirSurvivesRemovalWhileTheBrowserIsAlive is the other half of the ordering, and the
// reason the cancel does the two things in the order it does.
//
// Removing the profile under a live browser does not work, and it does not work loudly: this is the
// failure that showed up as "TempDir RemoveAll cleanup: unlinkat .../Default: directory not empty"
// across a whole package when an earlier version of this fix removed the directory before waiting
// for the browser to be reaped.
func TestProfileDirSurvivesRemovalWhileTheBrowserIsAlive(t *testing.T) {
	RequireChrome(t)

	before := profileDirsUnder(t)
	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()

	dirs := newSince(before, profileDirsUnder(t))
	if len(dirs) != 1 {
		t.Fatalf("this context created %d profile directories, want exactly 1 to attribute", len(dirs))
	}
	dir := dirs[0]

	if err := browserrun.Run(ctx, chromedp.Navigate("about:blank")); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}

	// Removed while the browser still holds it. The call may or may not report an error depending on
	// the platform; what matters is what is left on disk afterwards.
	_ = os.RemoveAll(dir)

	if _, err := os.Stat(dir); os.IsNotExist(err) {
		t.Skip("this platform removed the profile directory out from under a live browser, so the" +
			" ordering this test exists to justify cannot be demonstrated here")
	}
	// Still there, which is the point: the browser has to go first.
}

// profileDirsUnder lists the profile directories this package owns right now. Named by the prefix
// browserprofile.New uses, so chromedp's own chromedp-runner* directories -- which should no longer be
// created at all -- are never mistaken for ours.
func profileDirsUnder(t *testing.T) []string {
	t.Helper()
	pattern := filepath.Join(os.TempDir(), "peart-browser-profile-*")
	dirs, err := filepath.Glob(pattern)
	if err != nil {
		t.Fatalf("glob %s: %v", pattern, err)
	}
	return dirs
}

// newSince returns the entries of after that were not in before, which is how each test attributes a
// directory to the browser it started rather than to one of its neighbours.
func newSince(before, after []string) []string {
	had := make(map[string]bool, len(before))
	for _, d := range before {
		had[d] = true
	}
	var out []string
	for _, d := range after {
		if !had[d] {
			out = append(out, d)
		}
	}
	return out
}
