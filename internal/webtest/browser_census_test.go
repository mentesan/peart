// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"testing"

	"github.com/chromedp/cdproto/log"
	"github.com/chromedp/cdproto/runtime"
	"github.com/mentesan/peart/internal/browserrun"
)

// TestTheCensusCountsALiveBrowser is the assertion the census never had, and the one that would have
// caught it reading zero for six weeks (task THE-CENSUS-COUNTS-WHAT-THE-SUITE-ACTUALLY-LAUNCHES).
//
// The shape matters. A browser is started the way every test here starts one, and then proved alive
// the way NewWatcher proves it: log.Enable and runtime.Enable are a real round trip to the browser,
// and they fail naming what the browser said if there is nothing on the other end. Only then is the
// census asked. Without that first half, a census reading zero and a browser that never came up are
// the same picture, and the test would be measuring nothing -- which is the defect, not the check.
//
// At least one, never exactly one, for each of the three: this counts processes of the machine, and
// a profile directory left by an earlier run, or a second browser from a test running beside this
// one, is a normal state of the world. Equality would turn that residue into a red.
func TestTheCensusCountsALiveBrowser(t *testing.T) {
	RequireChrome(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	if err := browserrun.Run(ctx, log.Enable(), runtime.Enable()); err != nil {
		t.Fatalf("the browser did not answer, so nothing below would be measuring the census: %v", err)
	}

	processes, browsers, err := countChromedpBrowsers()
	if err != nil {
		t.Fatalf("countChromedpBrowsers: %v", err)
	}
	profiles, err := countChromedpProfiles()
	if err != nil {
		t.Fatalf("countChromedpProfiles: %v", err)
	}

	if browsers < 1 {
		t.Errorf("the census counts %d browser(s) while one is answering CDP: it is identifying them"+
			" by a prefix this suite does not use, which is how it read zero in every gate log from"+
			" 2026-10-05 on", browsers)
	}
	if processes < 1 {
		t.Errorf("the census counts %d process(es) while a browser is answering CDP", processes)
	}
	if profiles < 1 {
		t.Errorf("the census counts %d profile director(ies) while a browser is running against one"+
			" that browserprofile.New just created", profiles)
	}
}
