package webtest

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/auth"
)

// complianceCheckboxSelector finds the checkbox belonging to a compliance-framework label rendered
// exactly as PeartEngagementDetail's own _renderComplianceFrameworks names it ("NIST 800-53", "LGPD"
// or "GDPR"), mirroring framework_link_test.go's own frameworkCheckboxSelector for the taxonomy
// checklist -- the label text lives on the <label> itself, not the <input>, so this walks up from
// the input to its own label and matches on that. Scoped to .peart-compliance-framework-checklist, a
// class distinct from the taxonomy adoption list's own .peart-framework-checklist on purpose (task
// SELECTION-3), so the two checklists' own inputs never collide under a shared selector.
func complianceCheckboxSelector(label string) string {
	return fmt.Sprintf(`Array.from(document.querySelectorAll(".peart-compliance-framework-checklist input")).find(
		(el) => el.closest("label")?.textContent.includes(%q)
	)`, label)
}

// TestEngagementComplianceFrameworksToggleAndSave is task SELECTION-3's own end-to-end proof, the
// last piece of the compliance-framework-selection line (SELECTION-1 foundation, SELECTION-2 live
// report, SELECTION-2-FREEZE, PRIVACY-CROSSWALK): an admin can see and change which compliance
// frameworks an engagement's own report presents, NIST-800-53 always on and never a toggle, LGPD/GDPR
// opt-in -- the same toggle-checklist-save shape TestImportAndLinkFrameworkOverBrowser already proves
// for taxonomy adoption, against the real GET/PUT /engagements/{id}/compliance-frameworks routes
// (task SELECTION-1), never mocked.
func TestEngagementComplianceFrameworksToggleAndSave(t *testing.T) {
	RequireChrome(t)
	baseURL, admin := newLoginTestServer(t)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	code := auth.GenerateTOTP(admin.TOTPSecret, time.Now())
	if err := chromedp.Run(ctx,
		DesktopViewport(),
		chromedp.Navigate(baseURL+"/"),
		chromedp.WaitVisible(`input[name="email"]`, chromedp.ByQuery),
		setInputValue(`input[name="email"]`, admin.Email),
		setInputValue(`input[name="password"]`, admin.Password),
		chromedp.Click(`.peart-setup-card button[type="submit"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`input[name="code"]`, chromedp.ByQuery),
		setInputValue(`input[name="code"]`, code),
		chromedp.Click(`.peart-setup-card button[type="submit"]`, chromedp.ByQuery),
		chromedp.WaitVisible(`.peart-portfolio-kpi-grid`, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (login): %v", err)
	}

	// The seeded engagement's own "Details" link, the same navigation a real admin would use --
	// mirrors framework_link_test.go's own frameworkRowLinkSel.
	rowLinkSel := fmt.Sprintf(
		`Array.from(document.querySelectorAll(".peart-portfolio-engagements-card a")).find(
			(a) => a.closest(".peart-portfolio-eng").textContent.includes(%q) && a.textContent.includes("Details")
		)`, admin.EngagementTitle,
	)

	var nistDisabled, nistChecked bool
	var readOnlyBeforeSave, freezeNoteText, alwaysOnNoteText string
	if err := chromedp.Run(ctx,
		chromedp.Evaluate(rowLinkSel+".click()", nil),
		WaitForLocationContaining("/engagement.html?id="),
		OpenEngagementSettings(),
		chromedp.WaitVisible(`.peart-compliance-framework-checklist`, chromedp.ByQuery),
		chromedp.Text(`.peart-compliance-framework-checklist`, &readOnlyBeforeSave, chromedp.ByQuery),
		chromedp.Text(`.peart-compliance-framework-freeze-note`, &freezeNoteText, chromedp.ByQuery),
		chromedp.Click(`.peart-compliance-framework-checklist ~ button.peart-button--secondary`, chromedp.ByQuery),
		chromedp.WaitVisible(`.peart-compliance-framework-checklist input`, chromedp.ByQuery),
		chromedp.Evaluate(complianceCheckboxSelector("NIST 800-53")+".disabled", &nistDisabled),
		chromedp.Evaluate(complianceCheckboxSelector("NIST 800-53")+".checked", &nistChecked),
		chromedp.Text(`.peart-compliance-framework-note`, &alwaysOnNoteText, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (open settings, expand): %v", err)
	}

	if !strings.Contains(readOnlyBeforeSave, "NIST 800-53") {
		t.Errorf("read-only summary = %q, want it to mention NIST 800-53 (always on)", readOnlyBeforeSave)
	}
	if strings.Contains(readOnlyBeforeSave, "LGPD") {
		t.Errorf("read-only summary = %q, want no LGPD yet -- nothing has been saved", readOnlyBeforeSave)
	}
	if strings.TrimSpace(freezeNoteText) == "" {
		t.Error("freeze note is empty, want the one-line caveat about an already-released report")
	}
	if strings.TrimSpace(alwaysOnNoteText) == "" {
		t.Error("always-on note beside NIST is empty, want a short explanation it cannot be turned off")
	}
	if !nistDisabled {
		t.Error("NIST checkbox is not disabled, want it permanently checked and unclickable")
	}
	if !nistChecked {
		t.Error("NIST checkbox is not checked, want it always on")
	}

	// Check LGPD and save. The poll hits the real API directly, the same pattern
	// TestImportAndLinkFrameworkOverBrowser uses, since chromedp has no direct way to await a fetch
	// this test's own JS triggered via a click.
	var savedFrameworks []string
	if err := chromedp.Run(ctx,
		chromedp.Evaluate(complianceCheckboxSelector("LGPD")+".click()", nil),
		chromedp.Click(`.peart-compliance-framework-checklist ~ button.peart-button--primary`, chromedp.ByQuery),
		chromedp.Poll(fmt.Sprintf(`(async () => {
			const page = await fetch("/api/v1/engagements?limit=50", { credentials: "same-origin" }).then((r) => r.json());
			const eng = page.items.find((e) => e.title === %q);
			if (!eng) return null;
			const result = await fetch(
				"/api/v1/engagements/" + eng.id + "/compliance-frameworks", { credentials: "same-origin" },
			).then((r) => r.json());
			return result.frameworks.length === 2 ? result.frameworks : null;
		})()`, admin.EngagementTitle), &savedFrameworks, chromedp.WithPollingTimeout(5*time.Second)),
	); err != nil {
		t.Fatalf("chromedp.Run (check LGPD, save): %v", err)
	}
	wantSaved := map[string]bool{"NIST-800-53": true, "LGPD": true}
	if len(savedFrameworks) != 2 || !wantSaved[savedFrameworks[0]] || !wantSaved[savedFrameworks[1]] {
		t.Fatalf("saved frameworks = %v, want exactly {NIST-800-53, LGPD} -- GDPR must never have been sent", savedFrameworks)
	}

	// Reopen settings (the drawer closed itself on save) and confirm the reload reflects the get:
	// LGPD now appears in the read-only summary, and reopening the checklist shows it checked.
	var readOnlyAfterSave string
	var lgpdCheckedAfterReload bool
	if err := chromedp.Run(ctx,
		chromedp.Reload(),
		OpenEngagementSettings(),
		chromedp.WaitVisible(`.peart-compliance-framework-checklist`, chromedp.ByQuery),
		chromedp.Text(`.peart-compliance-framework-checklist`, &readOnlyAfterSave, chromedp.ByQuery),
		chromedp.Click(`.peart-compliance-framework-checklist ~ button.peart-button--secondary`, chromedp.ByQuery),
		chromedp.WaitVisible(`.peart-compliance-framework-checklist input`, chromedp.ByQuery),
		chromedp.Evaluate(complianceCheckboxSelector("LGPD")+".checked", &lgpdCheckedAfterReload),
	); err != nil {
		t.Fatalf("chromedp.Run (reload, verify persisted): %v", err)
	}
	if !strings.Contains(readOnlyAfterSave, "LGPD") {
		t.Errorf("read-only summary after reload = %q, want it to mention the saved LGPD", readOnlyAfterSave)
	}
	if !lgpdCheckedAfterReload {
		t.Error("LGPD checkbox after reload = unchecked, want it checked -- the load must reflect what the get returned")
	}

	// Uncheck LGPD and save again: the set reverts to {NIST-800-53} alone.
	var revertedFrameworks []string
	if err := chromedp.Run(ctx,
		chromedp.Evaluate(complianceCheckboxSelector("LGPD")+".click()", nil),
		chromedp.Click(`.peart-compliance-framework-checklist ~ button.peart-button--primary`, chromedp.ByQuery),
		chromedp.Poll(fmt.Sprintf(`(async () => {
			const page = await fetch("/api/v1/engagements?limit=50", { credentials: "same-origin" }).then((r) => r.json());
			const eng = page.items.find((e) => e.title === %q);
			if (!eng) return null;
			const result = await fetch(
				"/api/v1/engagements/" + eng.id + "/compliance-frameworks", { credentials: "same-origin" },
			).then((r) => r.json());
			return result.frameworks.length === 1 ? result.frameworks : null;
		})()`, admin.EngagementTitle), &revertedFrameworks, chromedp.WithPollingTimeout(5*time.Second)),
	); err != nil {
		t.Fatalf("chromedp.Run (uncheck LGPD, save): %v", err)
	}
	if len(revertedFrameworks) != 1 || revertedFrameworks[0] != "NIST-800-53" {
		t.Errorf("frameworks after unchecking LGPD = %v, want exactly [NIST-800-53]", revertedFrameworks)
	}

	watcher.Assert(t)
}
