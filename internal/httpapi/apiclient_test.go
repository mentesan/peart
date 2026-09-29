// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
	"github.com/mentesan/peart/web"
)

// apiClientFixtureJS drives web/js/api.js from inside a real browser against the fake /api/v1/clients
// handlers newAPIClientTestServer registers, exercising task 8.3's three cross-cutting concerns
// directly through the module's own exported functions rather than through the low-level helpers
// (which are unexported by design -- see api.js's own module doc comment): CSRF attachment on a
// state-changing request, problem+json becoming the same ApiError shape, and cursor pagination
// staying invisible to the caller.
//
// page1.value/page2.value read .items and .hasMore, not a bare array: commit 3468737 ("web/js:
// surface hasMore from paginate instead of guessing it optimistically") changed paginate's own
// yielded shape from a plain item array to {items, hasMore} for every caller, updating
// collectAllPages and every list* function's own JSDoc, but this fixture calls listClients()'s
// generator directly, bypassing collectAllPages -- the one caller that commit's own "~18 callers,
// none had to change" accounting didn't cover. page1.value.map(...) threw a TypeError uncaught
// inside the async IIFE from that day forward: window.__result was never assigned, and this test
// failed the same way, deterministically, every single run (confirmed with -count=15, 15/15
// failed identically at the full 20s timeout) -- a stale fixture, not a flake.
const apiClientFixtureJS = `
import { listClients, createClient, updateClient, ApiError } from "/js/api.js";

(async () => {
  const pages = listClients();
  const page1 = await pages.next();
  const page2 = await pages.next();
  const page3 = await pages.next();

  const created = await createClient({ legal_name: "New Co", display_name: "New Co" });

  let caught = null;
  try {
    await updateClient("will-fail", { legal_name: "", display_name: "" });
  } catch (err) {
    caught = err;
  }

  window.__result = {
    page1Items: page1.value.items.map((c) => c.id),
    page1Done: page1.done,
    page1HasMore: page1.value.hasMore,
    page2Items: page2.value.items.map((c) => c.id),
    page2Done: page2.done,
    page2HasMore: page2.value.hasMore,
    page3Done: page3.done,
    createdCsrfSeen: created.csrf_seen === true,
    errorIsApiError: caught instanceof ApiError,
    errorStatus: caught ? caught.status : null,
    errorTitle: caught ? caught.title : null,
    errorField: caught && caught.errors[0] ? caught.errors[0].field : null,
  };
})();
`

const apiClientFixtureHTML = "<!doctype html>\n<html>\n<head>\n<script type=\"importmap\">" +
	web.ImportMapScriptContent +
	"</script>\n</head>\n<body>\n<script type=\"module\" src=\"/fixture-api.js\"></script>\n</body>\n</html>\n"

// newAPIClientTestServer wires the real CSRF and SecurityHeaders middleware (internal/httpapi's own,
// the exact pair api.js is written against) around a small fake /api/v1/clients, so the CSRF cookie
// this test observes is set and checked by production code, not reimplemented for the test.
func newAPIClientTestServer(t *testing.T) *httptest.Server {
	t.Helper()

	mux := http.NewServeMux()
	mux.HandleFunc("/fixture-api.html", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(apiClientFixtureHTML))
	})
	mux.HandleFunc("/fixture-api.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		_, _ = w.Write([]byte(apiClientFixtureJS))
	})
	mux.HandleFunc("/api/v1/clients", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Query().Get("cursor") == "page2" {
				_, _ = w.Write([]byte(`{"items":[{"id":"c2","legal_name":"Beta","display_name":"Beta",
					"has_logo":false,"is_active":true,"created_at":"2026-01-01T00:00:00Z"}],"next_cursor":null}`))
				return
			}
			_, _ = w.Write([]byte(`{"items":[{"id":"c1","legal_name":"Acme","display_name":"Acme",
				"has_logo":false,"is_active":true,"created_at":"2026-01-01T00:00:00Z"}],"next_cursor":"page2"}`))
		case http.MethodPost:
			csrfSeen := r.Header.Get(csrfHeaderName) != ""
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"c3","legal_name":"New Co","display_name":"New Co",
				"has_logo":false,"is_active":true,"created_at":"2026-01-01T00:00:00Z","csrf_seen":` +
				boolJSON(csrfSeen) + `}`))
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	})
	mux.HandleFunc("/api/v1/clients/will-fail", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = w.Write([]byte(`{"type":"urn:peart:problem:validation-failed","title":"Validation Failed",
			"status":422,"detail":"legal_name is required",
			"errors":[{"field":"legal_name","code":"required","message":"is required"}]}`))
	})
	mux.Handle("/", http.FileServerFS(web.FS))

	srv := httptest.NewServer(Chain(SecurityHeaders(false), CSRF(false))(mux))
	t.Cleanup(srv.Close)
	return srv
}

func boolJSON(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

// TestAPIClientHandlesCSRFPaginationAndProblemJSON is task 8.3's own required proof: the three
// cross-cutting concerns the task calls out -- CSRF on every state-changing request, problem+json
// becoming one error shape, and cursor pagination staying invisible to the caller -- verified against
// a real browser running the actual module, not asserted from reading source.
func TestAPIClientHandlesCSRFPaginationAndProblemJSON(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping browser test in -short mode")
	}
	srv := newAPIClientTestServer(t)

	ctx, cancel := chromedp.NewContext(context.Background())
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	type result struct {
		Page1Items      []string `json:"page1Items"`
		Page1Done       bool     `json:"page1Done"`
		Page1HasMore    bool     `json:"page1HasMore"`
		Page2Items      []string `json:"page2Items"`
		Page2Done       bool     `json:"page2Done"`
		Page2HasMore    bool     `json:"page2HasMore"`
		Page3Done       bool     `json:"page3Done"`
		CreatedCsrfSeen bool     `json:"createdCsrfSeen"`
		ErrorIsAPIError bool     `json:"errorIsApiError"`
		ErrorStatus     int      `json:"errorStatus"`
		ErrorTitle      string   `json:"errorTitle"`
		ErrorField      string   `json:"errorField"`
	}
	var got result

	if err := chromedp.Run(ctx,
		chromedp.Navigate(srv.URL+"/fixture-api.html"),
		chromedp.Evaluate(`(async () => {
			while (!window.__result) {
				await new Promise((r) => setTimeout(r, 10));
			}
			return window.__result;
		})()`, &got, func(p *runtime.EvaluateParams) *runtime.EvaluateParams {
			return p.WithAwaitPromise(true)
		}),
	); err != nil {
		t.Fatalf("chromedp.Run: %v", err)
	}

	if len(got.Page1Items) != 1 || got.Page1Items[0] != "c1" {
		t.Errorf("page 1 items = %v, want [c1]", got.Page1Items)
	}
	if got.Page1Done {
		t.Error("page 1: generator reported done after only the first page")
	}
	if !got.Page1HasMore {
		t.Error("page 1: hasMore = false, want true (next_cursor was \"page2\")")
	}
	if len(got.Page2Items) != 1 || got.Page2Items[0] != "c2" {
		t.Errorf("page 2 items = %v, want [c2]", got.Page2Items)
	}
	if got.Page2Done {
		t.Error("page 2: generator reported done while yielding a page, want done only once exhausted")
	}
	if got.Page2HasMore {
		t.Error("page 2: hasMore = true, want false (next_cursor was null)")
	}
	if !got.Page3Done {
		t.Error("page 3: generator should be exhausted (next_cursor was null on page 2), want done")
	}
	if !got.CreatedCsrfSeen {
		t.Error("createClient (POST) did not carry the CSRF header the server expected")
	}
	if !got.ErrorIsAPIError {
		t.Fatal("updateClient against a 422 problem+json response did not throw an ApiError")
	}
	if got.ErrorStatus != 422 {
		t.Errorf("ApiError.status = %d, want 422", got.ErrorStatus)
	}
	if got.ErrorTitle != "Validation Failed" {
		t.Errorf("ApiError.title = %q, want %q", got.ErrorTitle, "Validation Failed")
	}
	if got.ErrorField != "legal_name" {
		t.Errorf("ApiError.errors[0].field = %q, want %q", got.ErrorField, "legal_name")
	}
}
