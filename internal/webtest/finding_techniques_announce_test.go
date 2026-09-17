package webtest

import (
	"context"
	"testing"

	"github.com/chromedp/chromedp"
)

// installTechniqueAnnounceCounters starts counting two things that have to stay equal: how many
// <peart-finding-techniques> elements enter the document, and how many
// peart-finding-techniques-changed events reach it.
//
// Mounts are counted by DOM insertion rather than by patching the class, because insertion is what
// "a mount" means to every listener downstream and it stays true however the element is built.
// Announces are counted at the document because that is where every consumer listens -- the editor's
// own compliance read among them, which is what turned this budget into a measured problem.
//
// Installed through Evaluate, which reaches the page's own globals in this suite: the same mechanism
// dozens of tests here already use to replace window.confirm.
const installTechniqueAnnounceCounters = `(() => {
	window.__peartAnnounces = 0;
	window.__peartMounts = 0;
	document.addEventListener("peart-finding-techniques-changed", () => { window.__peartAnnounces++; });
	const count = (node) => {
		if (node.nodeType !== 1) return 0;
		return (node.tagName === "PEART-FINDING-TECHNIQUES" ? 1 : 0) +
			node.querySelectorAll("peart-finding-techniques").length;
	};
	new MutationObserver((records) => {
		for (const record of records) {
			for (const node of record.addedNodes) window.__peartMounts += count(node);
		}
	}).observe(document.body, { childList: true, subtree: true });
	return true;
})()`

const readTechniqueCounters = `({ announces: window.__peartAnnounces, mounts: window.__peartMounts })`

type techniqueCounters struct {
	Announces int `json:"announces"`
	Mounts    int `json:"mounts"`
}

// TestFindingTechniquesAnnouncesOncePerMount is a budget, and the invariant it states is "one
// announce per mount" rather than a fixed number of announces: how many times the editor rebuilds
// this element is that element's host's business and is deliberately left alone by this task, while
// announcing twice for one mount is this element's own defect.
//
// It announced twice because connectedCallback calls _refresh and updated() calls it again on the
// first render, where findingId and seedTechniqueId have only just been applied from the attributes
// and therefore count as changed. Every listener paid for both, four times over a finding opened and
// then edited.
//
// The mount count is asserted to be greater than zero and the chips to be on screen before anything
// is compared. A count is the kind of assertion that goes green for the wrong reason -- nothing
// mounting at all produces zero announces and zero mounts, which would satisfy equality perfectly.
func TestFindingTechniquesAnnouncesOncePerMount(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	fx := newMappingFixture(t, app)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var installed bool
	var afterSelect, afterEdit *techniqueCounters
	if err := chromedp.Run(ctx,
		chromedp.EmulateViewport(1440, 900),
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+fx.engagementID),
		chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery),
		// Before the first selection, so no mount is missed by the observer.
		chromedp.Evaluate(installTechniqueAnnounceCounters, &installed),
		clickFindingRow(t, app, fx.onA),
		// The chips are this element's own last word, so their arrival is what says it has finished
		// announcing whatever it was going to announce for this mount.
		chromedp.Poll(`!!document.querySelector("peart-finding-techniques .peart-finding-tchip")`, nil),
		chromedp.Evaluate(readTechniqueCounters, &afterSelect),

		// Entering edit mode rebuilds the element from the editor's other template. The budget has to
		// hold per mount, not only on the first one.
		ClickWhenStill(".peart-finding-edit"),
		chromedp.WaitVisible(".peart-finding-form .peart-finding-tchip", chromedp.ByQuery),
		chromedp.Evaluate(readTechniqueCounters, &afterEdit),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}
	watcher.Assert(t)

	if !installed {
		t.Fatal("the counters were never installed")
	}
	for _, step := range []struct {
		name string
		got  *techniqueCounters
	}{{"after selecting a finding", afterSelect}, {"after entering edit mode", afterEdit}} {
		if step.got == nil {
			t.Fatalf("%s: nothing was read back", step.name)
		}
		if step.got.Mounts == 0 {
			t.Fatalf("%s: the element never entered the document, so equal counts would prove nothing",
				step.name)
		}
		if step.got.Announces != step.got.Mounts {
			t.Errorf("%s: %d announces for %d mount(s), want one each -- every listener pays for a "+
				"repeat, and the editor's own compliance read is one of them",
				step.name, step.got.Announces, step.got.Mounts)
		}
	}
}
