package webtest

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

// BrowserTestTimeout is the per-test deadline every chromedp browser test runs under. It
// is generous on purpose: these tests share a developer machine with everything else
// running on it, and -race multiplies every Go-side operation's cost, so a correct but
// slow run must not be failed as a spurious "context deadline exceeded". Tune it here,
// once, not at every call site.
const BrowserTestTimeout = 60 * time.Second

var (
	chromeCheckOnce sync.Once
	chromeCheckErr  error
)

// RequireChrome skips t, with a clear reason, unless a browser test can actually run: either
// testing.Short() is set, or no working Chrome/Chromium could be launched at all. The launch attempt
// itself is the check -- chromedp's own binary lookup (its ExecAllocator, honoring $CHROME_PATH)
// already knows every place a browser might be installed far better than this package would by
// guessing paths, so this asks it directly rather than re-implementing that search. It only pays that
// cost once per test binary run (sync.Once), not once per test: dozens of browser tests calling
// RequireChrome each launch and close their own browser afterward regardless, but only the first call
// also has to find out whether a browser exists at all.
func RequireChrome(t *testing.T) {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping browser test in -short mode (go test -short)")
	}

	chromeCheckOnce.Do(func() {
		ctx, cancel := chromedp.NewContext(context.Background())
		defer cancel()
		ctx, cancel = context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		chromeCheckErr = chromedp.Run(ctx, chromedp.Navigate("about:blank"))
	})
	if chromeCheckErr != nil {
		t.Skipf("no working Chrome/Chromium found, skipping browser test: %v (see internal/webtest's "+
			"package doc comment for how to install one locally)", chromeCheckErr)
	}
}
