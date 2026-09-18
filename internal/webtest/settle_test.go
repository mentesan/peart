package webtest

import (
	"context"
	"fmt"
	"testing"

	"github.com/chromedp/chromedp"
)

// installProbeControl puts a control of the test's own on the page, disabled, and enables it after a
// delay. Nothing in the product is driven here: what is under test is the helper, and a control whose
// whole life the test dictates is the only way to say exactly when it was clickable.
//
// The click is counted by the control itself, so "the gesture landed" is answered by the page rather
// than by the absence of an error -- a click on a disabled control raises none.
func installProbeControl(selector, tag, disableAttr string, enableAfterMs int) string {
	return fmt.Sprintf(`(() => {
		document.querySelector(%q)?.remove();
		window.__peartProbeClicks = 0;
		const probe = document.createElement(%q);
		probe.id = "peart-settle-probe";
		probe.textContent = "probe";
		probe.style.cssText = "position:fixed;top:10px;left:10px;width:120px;height:40px;z-index:99999";
		probe.setAttribute(%q, %q);
		probe.addEventListener("click", () => { window.__peartProbeClicks++; });
		document.body.appendChild(probe);
		setTimeout(() => probe.removeAttribute(%q), %d);
		return true;
	})()`, selector, tag, disableAttr, disabledValue(disableAttr), disableAttr, enableAfterMs)
}

// disabledValue is what each of the two forms of "not clickable" is written as.
func disabledValue(attr string) string {
	if attr == "aria-disabled" {
		return "true"
	}
	return ""
}

// TestClickWhenStillWaitsForADisabledControlToEnable is the proof the helper's new condition is worth
// having: with the control disabled, the old wait -- visible and holding still -- was satisfied at
// once and the click was swallowed by the browser without an error, so the run failed much later at
// something else. The probe counts its own clicks, and the count is read after the control has long
// been enabled: a click that never landed cannot be explained away as one that landed late.
//
// Both spellings are covered, since a control that is not a form element says it the other way.
func TestClickWhenStillWaitsForADisabledControlToEnable(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	tests := []struct {
		name, tag, attr string
	}{
		{name: "the disabled property", tag: "button", attr: "disabled"},
		{name: "aria-disabled", tag: "div", attr: "aria-disabled"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := newBrowserContext(context.Background())
			defer cancel()
			ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
			defer cancel()

			watcher := NewWatcher(ctx, t)

			const probe = "#peart-settle-probe"
			var installed bool
			var clicks int
			var stillDisabled bool
			if err := chromedp.Run(ctx,
				LoginAs(app.BaseURL(), app.Demo.Admin),
				chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
				chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery),
				chromedp.Evaluate(installProbeControl(probe, tt.tag, tt.attr, 1500), &installed),
				// Read before the click, so the case is known to have started in the state it is about.
				chromedp.Evaluate(fmt.Sprintf(`(() => {
					const el = document.querySelector(%q);
					return el.disabled === true || el.getAttribute("aria-disabled") === "true";
				})()`, probe), &stillDisabled),

				ClickWhenStill(probe),
				chromedp.Evaluate(`window.__peartProbeClicks`, &clicks),
			); err != nil {
				t.Fatalf("chromedp.Run: %v", err)
			}
			watcher.Assert(t)

			if !installed {
				t.Fatal("the probe control was never installed")
			}
			if !stillDisabled {
				t.Fatal("the probe was already enabled when the click started: this case never reached the " +
					"state it is about")
			}
			if clicks != 1 {
				t.Errorf("the probe recorded %d click(s), want 1: the helper clicked a control that was not "+
					"accepting clicks yet, and the browser swallowed the gesture", clicks)
			}
		})
	}
}
