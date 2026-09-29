// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// TestPentesterSeesTheClientDeclaration is criterion 9 of task THE-CLIENT-DECLARES-WHAT-IT-FIXED:
// the declaration on the finding, and the count on the engagement. Both read through the real
// routes, because a store method the pentester's screen never calls is not the pentester seeing it.
func TestPentesterSeesTheClientDeclaration(t *testing.T) {
	ctx := context.Background()
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)
	f := mustCreateTestFinding(t, st, e.ID, a.ID)

	get := func(path string) *httptest.ResponseRecorder {
		t.Helper()
		rec := doRequest(t, mux, http.MethodGet, path, &admin, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s: status = %d, body = %s", path, rec.Code, rec.Body.String())
		}
		return rec
	}

	// Silence first: absent from the response, and not counted. This is what separates "said
	// nothing" from "said and withdrew", and it is the half a test written after the declaration
	// would never check.
	before := decodeBody[findingResponse](t, get("/findings/"+f.ID))
	if before.ClientFixDeclaration != nil {
		t.Errorf("a finding nobody declared about carries %+v, want nothing at all",
			before.ClientFixDeclaration)
	}
	engBefore := decodeBody[engagementResponse](t, get("/engagements/"+e.ID))
	if engBefore.ClientFixDeclaredFindings != 0 {
		t.Errorf("the engagement counts %d declared findings before any declaration, want 0",
			engBefore.ClientFixDeclaredFindings)
	}

	if _, err := st.DeclareClientFix(ctx, store.ClientFixDeclarationInput{
		FindingID: f.ID, State: store.ClientFixMitigated,
		Note: "WAF rule in front of it until the release ships", DeclaredBy: "portal-user-acme",
		DeclaredByLabel: "Cliente Acme",
	}, time.Now()); err != nil {
		t.Fatalf("DeclareClientFix: %v", err)
	}

	after := decodeBody[findingResponse](t, get("/findings/"+f.ID))
	if after.ClientFixDeclaration == nil {
		t.Fatal("the pentester's own finding response does not carry the client's declaration, so" +
			" the one screen that decides what to reverify cannot show it")
	}
	if got, want := after.ClientFixDeclaration.State, string(store.ClientFixMitigated); got != want {
		t.Errorf("state = %q, want %q", got, want)
	}
	if after.ClientFixDeclaration.Note != "WAF rule in front of it until the release ships" {
		t.Errorf("note = %q, want it as the client wrote it", after.ClientFixDeclaration.Note)
	}
	if after.ClientFixDeclaration.DeclaredByLabel != "Cliente Acme" {
		t.Errorf("declared_by_label = %q, want the client's own label: an unattributed statement is"+
			" not evidence of anything", after.ClientFixDeclaration.DeclaredByLabel)
	}
	if after.ClientFixDeclaration.DeclaredAt == "" {
		t.Error("declared_at is empty; when a client said something is half of what it means")
	}

	engAfter := decodeBody[engagementResponse](t, get("/engagements/"+e.ID))
	if engAfter.ClientFixDeclaredFindings != 1 {
		t.Errorf("the engagement counts %d declared findings, want 1",
			engAfter.ClientFixDeclaredFindings)
	}

	// And the other two axes are exactly where they were, read through the same response the
	// pentester's screen reads. This is ADR 0021's central claim, checked on the surface that would
	// show a reader the lie if it were wrong.
	if after.VerificationStatus != before.VerificationStatus {
		t.Errorf("verification_status moved from %q to %q because a client declared",
			before.VerificationStatus, after.VerificationStatus)
	}
	if after.Disposition != before.Disposition {
		t.Errorf("disposition moved from %q to %q because a client declared",
			before.Disposition, after.Disposition)
	}
}

// TestWithdrawnDeclarationLeavesTheCountButKeepsTheRow is the case a count built on "has any
// declaration" would get wrong: the pentester should stop being told to reverify, while the history
// of what was claimed stays on the finding.
func TestWithdrawnDeclarationLeavesTheCountButKeepsTheRow(t *testing.T) {
	ctx := context.Background()
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)
	f := mustCreateTestFinding(t, st, e.ID, a.ID)

	get := func(path string) *httptest.ResponseRecorder {
		t.Helper()
		rec := doRequest(t, mux, http.MethodGet, path, &admin, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s: status = %d, body = %s", path, rec.Code, rec.Body.String())
		}
		return rec
	}

	base := time.Now()
	for i, state := range []store.ClientFixState{store.ClientFixFixed, store.ClientFixWithdrawn} {
		if _, err := st.DeclareClientFix(ctx, store.ClientFixDeclarationInput{
			FindingID: f.ID, State: state, DeclaredByLabel: "Cliente Acme",
		}, base.Add(time.Duration(i)*time.Minute)); err != nil {
			t.Fatalf("DeclareClientFix(%s): %v", state, err)
		}
	}

	eng := decodeBody[engagementResponse](t, get("/engagements/"+e.ID))
	if eng.ClientFixDeclaredFindings != 0 {
		t.Errorf("a withdrawn declaration still counts (%d), want 0: the count follows the newest"+
			" statement, not whether one was ever made", eng.ClientFixDeclaredFindings)
	}

	shown := decodeBody[findingResponse](t, get("/findings/"+f.ID))
	if shown.ClientFixDeclaration == nil || shown.ClientFixDeclaration.State != string(store.ClientFixWithdrawn) {
		t.Errorf("the finding shows %+v after a withdrawal, want the withdrawal itself: it is a"+
			" statement the client made and the record keeps it", shown.ClientFixDeclaration)
	}
}
