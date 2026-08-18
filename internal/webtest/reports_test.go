package webtest

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
)

// TestReportRoutesReachableThroughApp is the harness's own required proof, ahead of any UI that
// depends on it: report.go's fake sidecar plus app.go's own wiring (RegisterReportRoutes,
// RegisterReportProfileRoutes) must actually answer through a real App before the report generation
// screen is written against it. Calls web/js/api.js's own generateReport directly, via a dynamic
// import in the page -- the same function the real UI will eventually call, with zero test-only CSRF
// handling: api.js's request() already reads the session's own CSRF cookie. A route that is not
// actually wired makes the promise reject, which chromedp.Run surfaces as this test's own error.
func TestReportRoutesReachableThroughApp(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	type generatedReport struct {
		Status string `json:"status"`
	}
	var result generatedReport
	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/index.html"),
		chromedp.WaitVisible("peart-nav", chromedp.ByQuery),
		chromedp.Evaluate(fmt.Sprintf(`(async () => {
			const api = await import("/js/api.js");
			return api.generateReport(%q, { profile_id: "builtin-executivo", format: "pdf" });
		})()`, app.Demo.EngagementID), &result,
			func(p *runtime.EvaluateParams) *runtime.EvaluateParams { return p.WithAwaitPromise(true) },
		),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	if result.Status != "pending" && result.Status != "failed" {
		t.Errorf("generateReport status = %q, want %q or %q (queue backlog full)", result.Status, "pending", "failed")
	}
}
