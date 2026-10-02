// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/report"
)

// submitFrom asks for a report as actor, from a chosen network address.
//
// Its own helper rather than doRequest, which fixes RemoteAddr at httptest's default: the address has
// to vary for the second half of the per-account proof, where one account calls from two of them. A
// nil actor sends no identity at all, which is how the 401 case reaches the route.
func submitFrom(
	t *testing.T, mux *http.ServeMux, actor *Actor, remoteAddr, engagementID, profileID string,
) *httptest.ResponseRecorder {
	t.Helper()
	body, err := json.Marshal(map[string]any{"profile_id": profileID, "format": "pdf"})
	if err != nil {
		t.Fatalf("marshal body: %v", err)
	}
	var r io.Reader = bytes.NewReader(body)
	req := httptest.NewRequest(http.MethodPost, "/engagements/"+engagementID+"/reports", r)
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = remoteAddr
	ctx := req.Context()
	if actor != nil {
		ctx = WithActor(ctx, *actor)
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req.WithContext(ctx))
	return rec
}

// exhaust submits until the limit is spent, failing the test if any of those is refused.
func exhaust(t *testing.T, mux *http.ServeMux, actor *Actor, remoteAddr, engagementID, profileID string) {
	t.Helper()
	for i := 0; i < reportSubmitLimit; i++ {
		rec := submitFrom(t, mux, actor, remoteAddr, engagementID, profileID)
		if rec.Code != http.StatusAccepted {
			t.Fatalf("submission %d of %d was refused with %d, body = %s: the limit must not reject work"+
				" below itself", i+1, reportSubmitLimit, rec.Code, rec.Body.String())
		}
	}
}

// TestReportGenerationRefusesAboveTheLimitPerAccount is criterion 4 of task
// THE-REPORT-ROUTE-SAYS-WHAT-BOUNDS-IT, and it is one test on purpose: the two directions together
// are what distinguish a key of account from a key of address, and either one alone is satisfied by
// the wrong key.
//
// Direction one: exhausting one account leaves another account untouched. An address key would pass
// this only by accident, and fails it whenever the two accounts share an address, which is the NAT
// case. Direction two: the same account from a second address is still refused. An address key fails
// this outright, because the second address starts a budget of its own.
func TestReportGenerationRefusesAboveTheLimitPerAccount(t *testing.T) {
	st, db := newReportsTestStore(t)
	fx := newReportsTestFixture(t, st, db)
	q := report.NewQueue(st, fakeRenderSidecar(t), t.TempDir(), fx.root, t.TempDir(), 2, 4)
	defer q.Close()
	mux := newReportsTestMux(t, st, q, fx.root)

	first := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)
	second := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)
	if first.UserID == second.UserID {
		t.Fatalf("the two accounts share an identity (%q), so this test cannot tell the keys apart", first.UserID)
	}

	// An unauthenticated caller never reaches the limiter, which is what keeps its key from ever
	// being the empty string: were this route to stop being Authenticated(), every anonymous caller
	// would pool into one bucket, and this assertion is what would fail first.
	anon := submitFrom(t, mux, nil, "198.51.100.7:1111", fx.engagement.ID, fx.profileID)
	if anon.Code != http.StatusUnauthorized {
		t.Fatalf("an unauthenticated submission got %d, want 401", anon.Code)
	}

	const officeAddr = "198.51.100.10:2222"
	exhaust(t, mux, &first, officeAddr, fx.engagement.ID, fx.profileID)

	over := submitFrom(t, mux, &first, officeAddr, fx.engagement.ID, fx.profileID)
	if over.Code != http.StatusTooManyRequests {
		t.Errorf("submission %d from the same account got %d, want 429", reportSubmitLimit+1, over.Code)
	}

	// Direction one, and from the very same address, so that passing it cannot be explained by the
	// two accounts happening to differ in address too.
	other := submitFrom(t, mux, &second, officeAddr, fx.engagement.ID, fx.profileID)
	if other.Code != http.StatusAccepted {
		t.Errorf("a second account from the same address got %d, want 202: one account spending its"+
			" budget must not spend another's, which is what a key of address would do behind a NAT",
			other.Code)
	}

	// Direction two: same account, different address, same budget.
	roaming := submitFrom(t, mux, &first, "203.0.113.55:3333", fx.engagement.ID, fx.profileID)
	if roaming.Code != http.StatusTooManyRequests {
		t.Errorf("the exhausted account from a second address got %d, want 429: the budget follows the"+
			" account, and a key of address would hand it a fresh one", roaming.Code)
	}
}

// TestReportGenerationAcceptsUpToTheLimit is criterion 5: below the limit nothing changes.
//
// The whole budget and not one call, because an off-by-one that refused the last permitted submission
// is exactly the kind of limit that teaches people to work around it, and a single-call test would
// never see it.
func TestReportGenerationAcceptsUpToTheLimit(t *testing.T) {
	st, db := newReportsTestStore(t)
	fx := newReportsTestFixture(t, st, db)
	q := report.NewQueue(st, fakeRenderSidecar(t), t.TempDir(), fx.root, t.TempDir(), 2, 4)
	defer q.Close()
	mux := newReportsTestMux(t, st, q, fx.root)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	exhaust(t, mux, &admin, "198.51.100.20:4444", fx.engagement.ID, fx.profileID)
}

// TestReportListingIsNotRateLimited pins the boundary of what this task changed: the limiter is on
// submission, which is what costs a render, and not on reading what was already generated. A limiter
// quietly spreading to the cheap routes of the same file is the regression this would catch.
func TestReportListingIsNotRateLimited(t *testing.T) {
	st, db := newReportsTestStore(t)
	fx := newReportsTestFixture(t, st, db)
	q := report.NewQueue(st, fakeRenderSidecar(t), t.TempDir(), fx.root, t.TempDir(), 2, 4)
	defer q.Close()
	mux := newReportsTestMux(t, st, q, fx.root)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	for i := 0; i < reportSubmitLimit+5; i++ {
		rec := doRequest(t, mux, http.MethodGet, "/engagements/"+fx.engagement.ID+"/reports", &admin, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("listing request %d got %d, want 200: reading is not what the limit is for", i+1, rec.Code)
		}
	}
}
