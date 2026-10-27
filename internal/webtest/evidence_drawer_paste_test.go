// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
)

// pasteIntoDrawer dispatches a real paste on the open annotate dialog, carrying one synthesized
// PNG, and waits until the capture counter says the drawer is showing one more capture than it was.
// Waiting on the counter rather than on a fixed delay is what keeps this from racing the upload.
// The count before the paste has to survive between the three actions below, which is why it goes
// on the window rather than staying a local: the wait is this package's own and runs as a separate
// evaluation from the one that dispatched the paste.
const drawerCaptureCountExpr = `(() => {
  const text = document.querySelector(".peart-evidence-modal-sub")?.textContent ?? "";
  const match = text.match(/(\d+)\s*$/);
  return match ? parseInt(match[1], 10) : 0;
})()`

func pasteIntoDrawer(width, height int, out *string) chromedp.Action {
	fire := fmt.Sprintf(`(async () => {
  window.__drawerCapturesBefore = `+drawerCaptureCountExpr+`;

  const source = document.createElement("canvas");
  source.width = %d;
  source.height = %d;
  const sctx = source.getContext("2d");
  sctx.fillStyle = "#994433";
  sctx.fillRect(0, 0, source.width, source.height);
  const blob = await new Promise((resolve) => source.toBlob(resolve, "image/png"));
  const file = new File([blob], "pasted-in-drawer.png", { type: "image/png" });
  const dt = new DataTransfer();
  dt.items.add(file);

  const dialog = document.querySelector("dialog.peart-evidence-drawer");
  if (!dialog) return false;
  dialog.dispatchEvent(new ClipboardEvent("paste", { clipboardData: dt, bubbles: true, cancelable: true }));
  return true;
})()`, width, height)
	return chromedp.Tasks{
		chromedp.Evaluate(fire, nil, awaitPromise),
		// Either outcome ends the wait, because which one happened is what the caller asserts on. A
		// drawer that was never open ends it at once, the same as the old deadline did.
		WaitFor("the drawer to answer the paste", `(() => {
			const drawer = document.querySelector("dialog.peart-evidence-drawer");
			const now = `+drawerCaptureCountExpr+`;
			const before = window.__drawerCapturesBefore;
			return {done: !drawer || now > before, seen: {drawerOpen: !!drawer, before: before, now: now}};
		})()`),
		chromedp.Evaluate(`(() => {
			if (!document.querySelector("dialog.peart-evidence-drawer")) return "no drawer open";
			return `+drawerCaptureCountExpr+` > window.__drawerCapturesBefore
				? "attached" : "the capture count never grew";
		})()`, out),
	}
}

// countEvidenceUploads watches this browser context for POSTs that attach evidence, so a test can say
// whether the request actually left. Registered before the navigation, since chromedp.ListenTarget
// only sees events emitted after the listener exists.
func countEvidenceUploads(ctx context.Context) func() int {
	var mu sync.Mutex
	count := 0
	chromedp.ListenTarget(ctx, func(ev any) {
		sent, ok := ev.(*network.EventRequestWillBeSent)
		if !ok || sent.Request.Method != "POST" || !strings.Contains(sent.Request.URL, "/evidence") {
			return
		}
		mu.Lock()
		count++
		mu.Unlock()
	})
	return func() int {
		mu.Lock()
		defer mu.Unlock()
		return count
	}
}

// drawerPasteStateExpr reads what the drawer says after a paste: how many captures the picker holds,
// which one is selected, whether the hint is stuck on "uploading", and what the rail card behind the
// dialog now shows -- the card mirrors the annotator's own list through the change event, so it is
// the proof that the host heard about the new evidence without a reload.
const drawerPasteStateExpr = `(() => {
	const picker = Array.from(document.querySelectorAll(".peart-evidence-picker-item"));
	const hint = document.querySelector(".peart-evidence-modal-paste-hint");
	const selectedIndex = picker.findIndex((item) => item.getAttribute("aria-pressed") === "true");
	return {
		pickerCount: picker.length,
		selectedIndex: selectedIndex,
		hint: hint ? hint.textContent.trim() : "",
		railThumbs: document.querySelectorAll(".peart-finding-evidence-thumbs .peart-evidence-thumb").length,
		canvasOpen: !!document.querySelector(".peart-evidence-canvas"),
		error: document.querySelector(".peart-evidence-canvas-wrap .peart-field-error")?.textContent.trim() ?? "",
	};
})()`

// drawerPasteState is what drawerPasteStateExpr returns.
type drawerPasteState struct {
	PickerCount   int    `json:"pickerCount"`
	SelectedIndex int    `json:"selectedIndex"`
	Hint          string `json:"hint"`
	RailThumbs    int    `json:"railThumbs"`
	CanvasOpen    bool   `json:"canvasOpen"`
	Error         string `json:"error"`
}

// TestPasteInsideTheAnnotatorDrawerAttachesAndOpensIt is the whole gesture this task adds: with the
// drawer open on one capture, Ctrl+V attaches the next one and opens it, without the drawer closing
// and reopening. Before this the paste zone lived only on the rail card behind the dialog, so a
// sequence of two or three captures meant walking the same path out and back for every one.
//
// Two captures are pasted in a row, because "it worked once" and "it works as a sequence" are
// different claims and the second is the one the report is about.
func TestPasteInsideTheAnnotatorDrawerAttachesAndOpensIt(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	findingID := app.Demo.FindingID["high"]

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)
	uploads := countEvidenceUploads(ctx)

	var first, second string
	var state drawerPasteState
	if err := browserrun.Run(ctx,
		// One capture through the card's own zone, which is what opens the drawer in the first place.
		openAnnotateCanvasWith(app.BaseURL(), findingID, app.Demo.Admin, 400, 300),
		pasteIntoDrawer(500, 400, &first),
		pasteIntoDrawer(600, 500, &second),
		chromedp.Evaluate(drawerPasteStateExpr, &state),
	); err != nil {
		t.Fatalf("chromedp.Run (paste twice inside the drawer): %v", err)
	}
	if first != "attached" {
		t.Fatalf("first paste inside the drawer: %s", first)
	}
	if second != "attached" {
		t.Fatalf("second paste inside the drawer: %s", second)
	}

	if !state.CanvasOpen {
		t.Error("the drawer closed at some point during the sequence; pasting must not send the pentester out")
	}
	if state.PickerCount != 3 {
		t.Errorf("the picker holds %d captures after one pasted into the card and two into the drawer, want 3",
			state.PickerCount)
	}
	// uploadFile opens what it uploaded, so the newest is the one on the canvas.
	if state.SelectedIndex != 2 {
		t.Errorf("capture %d of the picker is selected after pasting the third, want the last one: a paste has "+
			"to open what it just attached", state.SelectedIndex+1)
	}
	if state.Error != "" {
		t.Errorf("an error is showing after two successful pastes: %q", state.Error)
	}

	// The busy state is transient, not sticky: the hint is readable again once the upload finished.
	if state.Hint == "" {
		t.Error("the drawer carries no hint that pasting works here at all")
	}
	if strings.Contains(strings.ToLower(state.Hint), "upload") {
		t.Errorf("the hint still reads %q after both uploads finished: the busy state was never cleared",
			state.Hint)
	}

	// The rail card behind the dialog mirrors the annotator's list, so it has to know about both.
	if state.RailThumbs != 3 {
		t.Errorf("the rail's evidence card shows %d thumbnails, want 3: the host is told about a new evidence "+
			"through the annotator's own change event, with no reload", state.RailThumbs)
	}

	// Three captures, three uploads: the request actually left for each paste.
	if got := uploads(); got != 3 {
		t.Errorf("%d evidence uploads were sent for three captures", got)
	}
	watcher.Assert(t)
}

// TestPastingTextInsideTheDrawerStillPastesText is the other half of not calling preventDefault
// blindly: the caption field lives inside this dialog, and a paste carrying no image has to reach it
// untouched. A handler that swallowed every paste would break typing in the one text field the
// drawer has, which nothing else on screen would explain.
func TestPastingTextInsideTheDrawerStillPastesText(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	findingID := app.Demo.FindingID["medium"]

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)
	uploads := countEvidenceUploads(ctx)

	var pasted struct {
		Value      string `json:"value"`
		Prevented  bool   `json:"prevented"`
		PickerSize int    `json:"pickerSize"`
	}
	if err := browserrun.Run(ctx,
		openAnnotateCanvasWith(app.BaseURL(), findingID, app.Demo.Admin, 400, 300),
		chromedp.WaitVisible(".peart-evidence-caption-field input", chromedp.ByQuery),
		chromedp.Evaluate(`(() => {
			const input = document.querySelector(".peart-evidence-caption-field input");
			input.focus();
			const dt = new DataTransfer();
			dt.setData("text/plain", "captura da tela de login");
			const event = new ClipboardEvent("paste", { clipboardData: dt, bubbles: true, cancelable: true });
			const delivered = input.dispatchEvent(event);
			// jsdom-free check of what the handler did: dispatchEvent returns false when something
			// called preventDefault, which for a text paste is precisely what must not happen. The
			// browser's own default action does not run for a synthesized event, so the value is set
			// here to stand in for it -- the assertion is about the event, not about the typing.
			if (delivered) input.value = dt.getData("text/plain");
			return {
				value: input.value,
				prevented: !delivered,
				pickerSize: document.querySelectorAll(".peart-evidence-picker-item").length,
			};
		})()`, &pasted),
	); err != nil {
		t.Fatalf("chromedp.Run (paste text into the caption): %v", err)
	}

	if pasted.Prevented {
		t.Error("a text paste inside the drawer was prevented: the handler must leave alone every paste that " +
			"carries no image, or the caption field stops accepting typed-in text")
	}
	if pasted.Value != "captura da tela de login" {
		t.Errorf("caption value after a text paste = %q, want the pasted text", pasted.Value)
	}
	if pasted.PickerSize != 1 {
		t.Errorf("the picker holds %d captures after pasting text, want the one that was already there",
			pasted.PickerSize)
	}
	if got := uploads(); got != 1 {
		t.Errorf("%d evidence uploads were sent, want only the one the card's own paste made: text in the "+
			"clipboard must not attach anything", got)
	}
	watcher.Assert(t)
}

// TestPasteFailureInsideTheDrawerShowsAnErrorAndClearsBusy covers the unhappy path, which is where a
// busy flag usually gets stranded: the message belongs inside the dialog, beside the canvas where the
// annotator's other failures already appear, and the hint has to come back from "uploading" so the
// pentester can try again rather than face a window that looks permanently mid-upload.
//
// The refusal comes from the product's own ingestion, not from anything staged: the pasted file
// claims image/png and carries bytes that match nothing in internal/evidence's allowlist -- binary
// noise with NUL bytes in it, so the sniffer cannot read it as an image, as a video, or as the plain
// text it does accept. Deterministic, and with no dependence on this install's size limit.
func TestPasteFailureInsideTheDrawerShowsAnErrorAndClearsBusy(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	findingID := app.Demo.FindingID["low"]

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	var attempted string
	var state drawerPasteState
	if err := browserrun.Run(ctx,
		openAnnotateCanvasWith(app.BaseURL(), findingID, app.Demo.Admin, 400, 300),
		chromedp.Evaluate(`(async () => {
			const annotator = document.querySelector("peart-evidence-annotator");
			const before = annotator._items.length;
			const bytes = new Uint8Array(64);
			for (let i = 0; i < bytes.length; i++) bytes[i] = i % 7 === 0 ? 0 : 200 + (i % 50);
			const file = new File([bytes], "broken.png", { type: "image/png" });
			const dt = new DataTransfer();
			dt.items.add(file);
			document.querySelector("dialog.peart-evidence-drawer")
				.dispatchEvent(new ClipboardEvent("paste", { clipboardData: dt, bubbles: true, cancelable: true }));

			window.__brokenPasteBefore = before;
			return true;
		})()`, nil, awaitPromise),
		// Counted off the annotator's own list, not the picker: the picker shows images only, so a
		// file the server accepted as some other kind would leave it unchanged and read as "nothing
		// happened" when something did. Either outcome ends the wait; which one it was is read next,
		// because that is what the assertion is about.
		WaitFor("the broken file to be refused or accepted", `(() => {
			const error = document.querySelector(".peart-evidence-canvas-wrap .peart-field-error");
			const items = document.querySelector("peart-evidence-annotator")._items.length;
			const refused = !!error && error.textContent.trim() !== "";
			return {
				done: refused || items > window.__brokenPasteBefore,
				seen: {refused: refused, items: items, before: window.__brokenPasteBefore},
			};
		})()`),
		chromedp.Evaluate(`(() => {
			const error = document.querySelector(".peart-evidence-canvas-wrap .peart-field-error");
			if (error && error.textContent.trim() !== "") return "refused";
			const items = document.querySelector("peart-evidence-annotator")._items.length;
			return items > window.__brokenPasteBefore
				? "accepted" : "neither an error nor a new capture";
		})()`, &attempted),
		chromedp.Evaluate(drawerPasteStateExpr, &state),
	); err != nil {
		t.Fatalf("chromedp.Run (paste a file that is not really a PNG): %v", err)
	}
	if attempted != "refused" {
		t.Fatalf("a file claiming image/png with non-PNG bytes was %s: this test needs the upload to fail in "+
			"order to watch the failure path at all", attempted)
	}

	if state.Error == "" {
		t.Error("an upload that failed left no message inside the dialog")
	}
	if strings.Contains(strings.ToLower(state.Hint), "upload") {
		t.Errorf("the hint still reads %q after the upload failed: the busy state is stuck and the drawer looks "+
			"permanently mid-upload", state.Hint)
	}
	if !state.CanvasOpen {
		t.Error("the drawer closed on a failed upload; the pentester has to be able to try again")
	}
	if state.PickerCount != 1 {
		t.Errorf("the picker holds %d captures after a refused upload, want the one that was already there",
			state.PickerCount)
	}
	watcher.Assert(t)
}
