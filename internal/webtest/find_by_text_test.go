// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/browserrun"
)

// rowProbeSel is a table of the test's own, so what the row search finds is entirely this test's to
// dictate. Nothing in the product is driven here: what is under test is the helper.
const rowProbeSel = "#peart-row-probe tr"

// installRowProbe puts two rows on the page, each with its own button, and neither of them the row
// the search below asks for. It is the state the original defect met in production -- the list is
// there, the row is not -- rather than an empty page, which any helper survives.
const installRowProbe = `(() => {
	document.querySelector("#peart-row-probe")?.remove();
	const table = document.createElement("table");
	table.id = "peart-row-probe";
	table.innerHTML =
		"<tbody>" +
		"<tr><td>Acme Industries</td><td><button>Edit</button></td></tr>" +
		"<tr><td>Globex Corporation</td><td><button>Edit</button></td></tr>" +
		"</tbody>";
	document.body.appendChild(table);
	return true;
})()`

// TestClickRowButtonSaysWhatItWantedWhenTheRowIsMissing is task A-MISSING-NODE-DOES-NOT-THROW's own
// contract 3, and the reason the repair is two halves rather than one.
//
// Optional-chaining the expression alone would turn "TypeError: Cannot read properties of undefined"
// into a click that never happens and never says so, which is the worse repair: a mute failure
// surfaces a minute later as some other step's timeout. So the expression yields undefined and the
// wait is what reports, naming the row it wanted and printing the rows the page actually had.
//
// Both halves are asserted here. The TypeError must be gone, and the sentence must carry the row
// that was asked for and the rows that were there -- a message that said only "gave up" would pass a
// contains-check on the helper's name while telling the next reader nothing.
func TestClickRowButtonSaysWhatItWantedWhenTheRowIsMissing(t *testing.T) {
	RequireChrome(t)
	app := New(t)

	withShortWaitHelperLimit(t, 2*time.Second)

	ctx, cancel := newBrowserContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, BrowserTestTimeout)
	defer cancel()

	var installed bool
	if err := browserrun.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/findings.html?engagement="+app.Demo.EngagementID),
		chromedp.WaitVisible(".peart-findings-overview-row", chromedp.ByQuery),
		chromedp.Evaluate(installRowProbe, &installed),
	); err != nil {
		t.Fatalf("chromedp.Run (set the rows up): %v", err)
	}
	if !installed {
		t.Fatal("the row probe was never installed: this test never reached the state it is about")
	}

	const missing = "Initech Limited"
	err := browserrun.Run(ctx, ClickRowButton(rowProbeSel, missing, "Edit"))
	if err == nil {
		t.Fatal("ClickRowButton returned with no error against a row that is not on the page")
	}
	got := err.Error()

	if strings.Contains(got, "TypeError") {
		t.Errorf("error = %q, want the wait's own sentence and not the TypeError this task removed", got)
	}
	for _, want := range []string{missing, "Edit", rowProbeSel, "gave up"} {
		if !strings.Contains(got, want) {
			t.Errorf("error = %q, want it to name %q", got, want)
		}
	}
	// The rows that were there, which is what tells "the list has not rendered" apart from "it
	// rendered and none of them is the one asked for". Without this the message names the wanted row
	// and leaves the reader to instrument the page by hand for the other half.
	for _, seen := range []string{"Acme Industries", "Globex Corporation"} {
		if !strings.Contains(got, seen) {
			t.Errorf("error = %q, want it to report the row %q it did see", got, seen)
		}
	}
}
