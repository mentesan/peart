package webtest

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/internal/store"
)

// clientDeleteButtonExpr finds the "Delete" button inside whichever peart-client-list row's own
// text contains clientDisplayName -- the same "find the row by its own text, then the button inside
// it" idiom TestDeleteLastActiveAdminShowsSpecificMessageOverBrowser's own deleteButtonExpr already
// establishes for peart-user-list.
func clientDeleteButtonExpr(clientDisplayName string) string {
	return fmt.Sprintf(`Array.from(document.querySelectorAll("peart-client-list table tbody tr"))
		.find((tr) => tr.textContent.includes(%q))
		.querySelector(".peart-client-delete")`, clientDisplayName)
}

// TestToastAdoptionAcrossSurfacesOverBrowser is task TOAST-2's own end-to-end proof, representative
// assertions rather than one per adopted action (the task's own instruction): a <form> save
// (engagement edit, engagement-detail.js) and a <form> create (engagement create, engagement-
// panel.js) each raise a success toast; a delete with no <form> (client, client-list.js) raises one
// too; and that same delete, attempted against a client that still has an engagement --
// store.ErrClientHasEngagements, a real, deterministic server refusal, not a simulated one -- raises
// an error toast instead, the "ação sem formulário" error path this task also requires. Each toast
// is dismissed before the next phase so a still-visible earlier one can never be mistaken for the
// next assertion's own.
func TestToastAdoptionAcrossSurfacesOverBrowser(t *testing.T) {
	RequireChrome(t)
	app := New(t)
	ctx0 := context.Background()

	deletable, err := app.Store.CreateClient(ctx0, store.ClientInput{
		LegalName: "Removable Ltda.", DisplayName: "Removable Co", IsActive: true,
	})
	if err != nil {
		t.Fatalf("CreateClient: %v", err)
	}
	demoClient, err := app.Store.GetClient(ctx0, app.Demo.ClientID)
	if err != nil {
		t.Fatalf("GetClient: %v", err)
	}

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	watcher := NewWatcher(ctx, t)

	// Phase 1: a <form> save (engagement edit) raises a success toast.
	var saveToastText string
	if err := chromedp.Run(ctx,
		LoginAs(app.BaseURL(), app.Demo.Admin),
		chromedp.Navigate(app.BaseURL()+"/engagement.html?id="+app.Demo.EngagementID),
		// The Edit button is the first .peart-button--primary in document order (the same reasoning
		// engagement_narrative_inherit_test.go's own editButtonSel comment already gives).
		chromedp.WaitVisible(`button.peart-button--primary`, chromedp.ByQuery),
		chromedp.Click(`button.peart-button--primary`, chromedp.ByQuery),
		chromedp.WaitVisible(`input[name="title"]`, chromedp.ByQuery),
		chromedp.Click(`.peart-admin-create-form button[type="submit"]`, chromedp.ByQuery),
		chromedp.WaitVisible(".peart-toast--success", chromedp.ByQuery),
		chromedp.Text(".peart-toast--success .peart-toast-message", &saveToastText, chromedp.ByQuery),
		chromedp.Click(".peart-toast--success .peart-toast-dismiss", chromedp.ByQuery),
		chromedp.Poll(`document.querySelectorAll(".peart-toast--success").length === 0`, nil),
	); err != nil {
		t.Fatalf("chromedp.Run (engagement save toast): %v", err)
	}
	if saveToastText == "" {
		t.Error("save toast has no message")
	}

	// Phase 2: a <form> create (engagement create) raises a success toast.
	var createToastText string
	if err := chromedp.Run(ctx,
		chromedp.Navigate(app.BaseURL()+"/"),
		chromedp.WaitVisible(`#engagement-title`, chromedp.ByQuery),
		setInputValue(`#engagement-title`, "TOAST-2 proof engagement"),
		chromedp.Click(`form .peart-button--primary[type="submit"]`, chromedp.ByQuery),
		chromedp.WaitVisible(".peart-toast--success", chromedp.ByQuery),
		chromedp.Text(".peart-toast--success .peart-toast-message", &createToastText, chromedp.ByQuery),
		chromedp.Click(".peart-toast--success .peart-toast-dismiss", chromedp.ByQuery),
		chromedp.Poll(`document.querySelectorAll(".peart-toast--success").length === 0`, nil),
	); err != nil {
		t.Fatalf("chromedp.Run (engagement create toast): %v", err)
	}
	if createToastText == "" {
		t.Error("create toast has no message")
	}

	// Phase 3: a delete with no <form> (client) raises a success toast.
	var deleteToastText string
	if err := chromedp.Run(ctx,
		chromedp.Navigate(app.BaseURL()+"/clients.html"),
		chromedp.WaitVisible(`peart-client-list table`, chromedp.ByQuery),
		chromedp.Evaluate(`window.confirm = () => true`, nil),
		chromedp.Evaluate(clientDeleteButtonExpr(deletable.DisplayName)+`.click()`, nil),
		chromedp.WaitVisible(".peart-toast--success", chromedp.ByQuery),
		chromedp.Text(".peart-toast--success .peart-toast-message", &deleteToastText, chromedp.ByQuery),
		chromedp.Click(".peart-toast--success .peart-toast-dismiss", chromedp.ByQuery),
		chromedp.Poll(`document.querySelectorAll(".peart-toast--success").length === 0`, nil),
	); err != nil {
		t.Fatalf("chromedp.Run (client delete toast): %v", err)
	}
	if deleteToastText == "" {
		t.Error("delete toast has no message")
	}

	// Phase 4: that same delete, against a client that still has an engagement, raises an error
	// toast (store.ErrClientHasEngagements) -- the "sem formulário" failure path.
	var errorToastText string
	if err := chromedp.Run(ctx,
		chromedp.Evaluate(clientDeleteButtonExpr(demoClient.DisplayName)+`.click()`, nil),
		chromedp.WaitVisible(".peart-toast--error", chromedp.ByQuery),
		chromedp.Text(".peart-toast--error .peart-toast-message", &errorToastText, chromedp.ByQuery),
	); err != nil {
		t.Fatalf("chromedp.Run (client delete failure toast): %v", err)
	}
	if errorToastText == "" {
		t.Error("error toast has no message")
	}

	watcher.Assert(t)
}
