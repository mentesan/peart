// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/log"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/web"
)

// TestComponentsPageImportMapMatchesCanonical is the drift check web/importmap.go's own doc comment
// promised once a real page started using it (task 8.2): web/components.html is that first page, and
// it can only carry a hand-typed copy of web.ImportMapJSON, not a Go-generated one, since it is a
// static file embedded as-is. If that copy ever drifts from the canonical constant, the CSP hash
// internal/httpapi computes from ImportMapScriptContent stops matching what the page actually sends,
// and every module import on the page breaks under CSP -- this test catches the drift directly,
// before a browser ever has to.
func TestComponentsPageImportMapMatchesCanonical(t *testing.T) {
	raw, err := web.FS.ReadFile("components.html")
	if err != nil {
		t.Fatalf("read components.html: %v", err)
	}
	html := string(raw)

	const openTag = `<script type="importmap">`
	start := strings.Index(html, openTag)
	if start == -1 {
		t.Fatal("components.html has no <script type=\"importmap\"> block")
	}
	start += len(openTag)
	end := strings.Index(html[start:], "</script>")
	if end == -1 {
		t.Fatal("components.html's importmap script tag is never closed")
	}
	got := html[start : start+end]

	if got != web.ImportMapScriptContent {
		t.Errorf("components.html's import map block does not match web.ImportMapScriptContent verbatim\ngot:  %q\nwant: %q",
			got, web.ImportMapScriptContent)
	}
}

// TestComponentsPageHasNoCSPViolations mirrors TestWebUIShellHasNoCSPViolations for the components
// page: the real proof that the hand-copied import map block above actually satisfies the CSP hash
// this server computes, not merely that the two strings match in isolation.
func TestComponentsPageHasNoCSPViolations(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping browser test in -short mode")
	}
	srv := newWebUITestServer(t)

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	var violations []string
	chromedp.ListenTarget(ctx, func(ev any) {
		entry, ok := ev.(*log.EventEntryAdded)
		if !ok || entry.Entry == nil {
			return
		}
		if entry.Entry.Source == log.SourceSecurity || strings.Contains(entry.Entry.Text, "Content Security Policy") {
			violations = append(violations, entry.Entry.Text)
		}
	})

	if err := chromedp.Run(ctx,
		log.Enable(),
		chromedp.Navigate(srv.URL+"/components.html"),
		chromedp.WaitReady("body"),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}

	if len(violations) > 0 {
		t.Errorf("CSP violation(s) reported by the browser: %v", violations)
	}
}

// componentsPageProbeExpr waits for both custom elements to finish their first render, then reports
// what a page reading this gallery actually needs proven: that severity is legible from text alone
// and distinguishable by color, that light DOM makes a slotted action reachable from the document,
// and that PeartListState's retry button really dispatches an event a listener can act on.
const componentsPageProbeExpr = `(async () => {
  await customElements.whenDefined("peart-severity-badge");
  await customElements.whenDefined("peart-list-state");
  const badges = Array.from(document.querySelectorAll("peart-severity-badge"));
  for (const badge of badges) { await badge.updateComplete; }
  const states = Array.from(document.querySelectorAll("peart-list-state"));
  for (const state of states) { await state.updateComplete; }

  const bySeverity = {};
  for (const badge of badges) {
    bySeverity[badge.getAttribute("severity")] = {
      text: badge.textContent.trim(),
      color: getComputedStyle(badge.querySelector(".peart-severity-badge")).backgroundColor,
      hasShadowRoot: badge.shadowRoot !== null,
    };
  }

  const loading = document.querySelector('peart-list-state[state="loading"] [role="status"]');
  const emptyAction = document.querySelector('peart-list-state[state="empty"] [slot="action"]');
  const errorAlert = document.querySelector('peart-list-state[state="error"] [role="alert"]');
  const retryButton = document.querySelector("#retry-demo .peart-button");
  retryButton.click();
  await new Promise((resolve) => setTimeout(resolve, 50));

  return {
    bySeverity,
    loadingHasStatusRole: loading !== null,
    emptyActionReachableFromDocument: emptyAction !== null && emptyAction.textContent.includes("Create the first item"),
    errorHasAlertRole: errorAlert !== null,
    retryCountAfterClick: document.querySelector("#retry-demo-count").textContent,
  };
})()`

// TestComponentsPageSeverityAndListStates is task 8.4's own required proof: severity carries both a
// text label and a distinguishable color, the three list states render with the right ARIA role and
// a document-reachable slotted action (light DOM, web/js/base.js), and the error state's retry
// button really dispatches peart-retry to a listener outside the component -- all against a real
// browser loading the real embedded page, not asserted from reading source.
func TestComponentsPageSeverityAndListStates(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping browser test in -short mode")
	}
	srv := newWebUITestServer(t)

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	type severityInfo struct {
		Text          string `json:"text"`
		Color         string `json:"color"`
		HasShadowRoot bool   `json:"hasShadowRoot"`
	}
	type result struct {
		BySeverity                       map[string]severityInfo `json:"bySeverity"`
		LoadingHasStatusRole             bool                    `json:"loadingHasStatusRole"`
		EmptyActionReachableFromDocument bool                    `json:"emptyActionReachableFromDocument"`
		ErrorHasAlertRole                bool                    `json:"errorHasAlertRole"`
		RetryCountAfterClick             string                  `json:"retryCountAfterClick"`
	}
	var got result

	if err := chromedp.Run(ctx,
		chromedp.Navigate(srv.URL+"/components.html"),
		chromedp.Evaluate(componentsPageProbeExpr, &got, func(p *runtime.EvaluateParams) *runtime.EvaluateParams {
			return p.WithAwaitPromise(true)
		}),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}

	// This anonymous test server has no session for web/js/i18n.js to read a locale from, so the
	// interface catalogue (task 9.5) falls back to its own default, English.
	wantLabels := map[string]string{
		"critical": "Critical",
		"high":     "High",
		"medium":   "Medium",
		"low":      "Low",
		"info":     "Informational",
	}
	for severity, wantLabel := range wantLabels {
		info, ok := got.BySeverity[severity]
		if !ok {
			t.Errorf("no peart-severity-badge rendered for severity %q", severity)
			continue
		}
		if info.Text != wantLabel {
			t.Errorf("severity %q: text = %q, want %q", severity, info.Text, wantLabel)
		}
		if info.HasShadowRoot {
			t.Errorf("severity %q: badge attached a shadow root, want light DOM", severity)
		}
	}
	if got.BySeverity["critical"].Color == got.BySeverity["info"].Color {
		t.Error("critical and info severities render the same background color; severity must be distinguishable by color, not only by label")
	}

	if !got.LoadingHasStatusRole {
		t.Error("loading state: no descendant with role=\"status\"")
	}
	if !got.EmptyActionReachableFromDocument {
		t.Error("empty state: slotted action button not reachable from a document-level query, or wrong text")
	}
	if !got.ErrorHasAlertRole {
		t.Error("error state: no descendant with role=\"alert\"")
	}
	if got.RetryCountAfterClick != "1" {
		t.Errorf("retry counter after one click = %q, want %q (peart-retry did not reach the page's listener)",
			got.RetryCountAfterClick, "1")
	}
}
