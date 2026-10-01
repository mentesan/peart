// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// shown renders a nullable string for a failure message: a *string printed with %v is an address,
// which tells the reader nothing about the value that was wrong.
func shown(p *string) string {
	if p == nil {
		return "absent"
	}
	return *p
}

// declareAt records one declaration with an explicit instant, so the tie-break below is a statement
// about ordering and not about how fast the test runs.
func declareAt(t *testing.T, st *store.Store, findingID string, state store.ClientFixState, when time.Time) {
	t.Helper()
	if _, err := st.DeclareClientFix(context.Background(), store.ClientFixDeclarationInput{
		FindingID: findingID, State: state, Note: "note that must not reach the list",
		DeclaredBy: "portal-user-acme", DeclaredByLabel: "Cliente Acme",
	}, when); err != nil {
		t.Fatalf("DeclareClientFix: %v", err)
	}
}

// listFindings reads the engagement's findings page through the real route.
func listFindings(t *testing.T, mux *http.ServeMux, actor Actor, engagementID string,
) []findingListItemResponse {
	t.Helper()
	rec := doRequest(t, mux, http.MethodGet, "/engagements/"+engagementID+"/findings", &actor, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET findings: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	return decodeBody[Page[findingListItemResponse]](t, rec).Items
}

// byID indexes a page by finding id, so an assertion names the finding it is about rather than a
// position that shifts with the sort.
func byID(items []findingListItemResponse) map[string]findingListItemResponse {
	out := make(map[string]findingListItemResponse, len(items))
	for _, item := range items {
		out[item.ID] = item
	}
	return out
}

// TestFindingsListCarriesTheNewestDeclaration is criterion 1: the state and the instant on the list
// item, absent when the client has said nothing, and the newest one when they have said more than
// once.
func TestFindingsListCarriesTheNewestDeclaration(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	silent := mustCreateTestFinding(t, st, e.ID, a.ID)
	declared := mustCreateTestFinding(t, st, e.ID, a.ID)
	twice := mustCreateTestFinding(t, st, e.ID, a.ID)

	// Silence first, because it is what separates "said nothing" from "said and withdrew" and a test
	// written after the declaration would never see it.
	before := byID(listFindings(t, mux, admin, e.ID))
	for _, id := range []string{silent.ID, declared.ID, twice.ID} {
		if item := before[id]; item.ClientDeclarationState != nil || item.ClientDeclarationAt != nil {
			t.Errorf("a finding nobody declared about carries state=%s at=%s, want both absent",
				shown(item.ClientDeclarationState), shown(item.ClientDeclarationAt))
		}
	}

	first := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	second := time.Date(2026, 3, 2, 10, 0, 0, 0, time.UTC)
	declareAt(t, st, declared.ID, store.ClientFixFixed, first)
	declareAt(t, st, twice.ID, store.ClientFixFixed, first)
	declareAt(t, st, twice.ID, store.ClientFixWithdrawn, second)

	items := byID(listFindings(t, mux, admin, e.ID))

	if item := items[silent.ID]; item.ClientDeclarationState != nil {
		t.Errorf("the silent finding gained a declaration state %q from its neighbours",
			*item.ClientDeclarationState)
	}

	one := items[declared.ID]
	if one.ClientDeclarationState == nil || *one.ClientDeclarationState != string(store.ClientFixFixed) {
		t.Errorf("state = %s, want %q", shown(one.ClientDeclarationState), store.ClientFixFixed)
	}
	if one.ClientDeclarationAt == nil || *one.ClientDeclarationAt != first.Format(time.RFC3339) {
		t.Errorf("at = %s, want %q", shown(one.ClientDeclarationAt), first.Format(time.RFC3339))
	}

	// Withdrawn and not fixed: the newest row wins, and this is the pair that proves it, because a
	// read that took the oldest would answer "fixed" here and look right.
	both := items[twice.ID]
	if both.ClientDeclarationState == nil || *both.ClientDeclarationState != string(store.ClientFixWithdrawn) {
		t.Errorf("state = %s after a claim then a withdrawal, want %q",
			shown(both.ClientDeclarationState), store.ClientFixWithdrawn)
	}
	if both.ClientDeclarationAt == nil || *both.ClientDeclarationAt != second.Format(time.RFC3339) {
		t.Errorf("at = %s, want the newer instant %q", shown(both.ClientDeclarationAt),
			second.Format(time.RFC3339))
	}
}

// TestFindingsListAndFindingAgreeOnATie is criterion 2: two declarations stamped at the same instant,
// where the only thing left to order by is the identifier.
//
// The assertion is not which of the two wins -- it is that the list and the finding name the same one.
// A list that broke the tie differently from the detail screen would show "fixed" in the table and
// "withdrawn" on the finding, and nothing on either screen would say which to believe.
func TestFindingsListAndFindingAgreeOnATie(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)
	f := mustCreateTestFinding(t, st, e.ID, a.ID)

	same := time.Date(2026, 3, 3, 12, 0, 0, 0, time.UTC)
	declareAt(t, st, f.ID, store.ClientFixFixed, same)
	declareAt(t, st, f.ID, store.ClientFixWithdrawn, same)

	fromList := byID(listFindings(t, mux, admin, e.ID))[f.ID]
	rec := doRequest(t, mux, http.MethodGet, "/findings/"+f.ID, &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET finding: status = %d", rec.Code)
	}
	fromFinding := decodeBody[findingResponse](t, rec)

	if fromList.ClientDeclarationState == nil {
		t.Fatal("the list carries no declaration state for a finding with two of them")
	}
	if fromFinding.ClientFixDeclaration == nil {
		t.Fatal("the finding carries no declaration")
	}
	if *fromList.ClientDeclarationState != fromFinding.ClientFixDeclaration.State {
		t.Errorf("the list says %q and the finding says %q for the same finding, both declarations"+
			" stamped at the same instant: the two reads break the tie differently, so one screen"+
			" contradicts the other and neither says which to believe",
			*fromList.ClientDeclarationState, fromFinding.ClientFixDeclaration.State)
	}
	if *fromList.ClientDeclarationAt != fromFinding.ClientFixDeclaration.DeclaredAt {
		t.Errorf("the list stamps %q and the finding %q", *fromList.ClientDeclarationAt,
			fromFinding.ClientFixDeclaration.DeclaredAt)
	}
}

// TestFindingsListCarriesNoClientText is the boundary the contract spends a paragraph on: the list
// gains a closed vocabulary and a server stamp, and nothing a client typed.
func TestFindingsListCarriesNoClientText(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)
	f := mustCreateTestFinding(t, st, e.ID, a.ID)

	const note = "<script>alert(1)</script> the note that must not reach the list"
	if _, err := st.DeclareClientFix(context.Background(), store.ClientFixDeclarationInput{
		FindingID: f.ID, State: store.ClientFixFixed, Note: note,
		DeclaredBy: "portal-user-acme", DeclaredByLabel: "Cliente Acme",
	}, time.Now()); err != nil {
		t.Fatalf("DeclareClientFix: %v", err)
	}

	rec := doRequest(t, mux, http.MethodGet, "/engagements/"+e.ID+"/findings", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	body := rec.Body.String()
	for _, fragment := range []string{note, "alert(1)", "Cliente Acme", "portal-user-acme"} {
		if strings.Contains(body, fragment) {
			t.Errorf("the findings list body carries %q, which is text or an identity the client"+
				" supplied: the list is meant to carry the state and the stamp and nothing else",
				fragment)
		}
	}
}
