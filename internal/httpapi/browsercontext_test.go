// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"context"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserprofile"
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
