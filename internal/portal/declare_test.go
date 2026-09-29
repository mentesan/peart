// SPDX-License-Identifier: AGPL-3.0-only

package portal

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// declareRequest posts one declaration as fx's client and returns the recorder.
func declareRequest(
	t *testing.T, h *portalTestHarness, fx portalFixture, findingID, body string,
) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(
		http.MethodPost, "/findings/"+findingID+"/fix-declaration", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(fx.cookie)
	return doRequest(t, h.mux, req)
}

// TestDeclareFixPersistsWithAuthorAndDate is criterion 1: end to end through the portal's own route,
// finishing at the row in the database.
func TestDeclareFixPersistsWithAuthorAndDate(t *testing.T) {
	h := newPortalTestHarness(t)
	fx := h.newFixture(t, "acme")
	f := mustCreatePublishedFinding(t, h.st, fx.engagement.ID, fx.asset.ID, nil)

	rec := declareRequest(t, h, fx, f.ID, `{"state":"fixed","note":"patched in release 4.2"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	latest, err := h.st.LatestClientFixDeclaration(context.Background(), f.ID)
	if err != nil {
		t.Fatalf("the declaration did not reach the database: %v", err)
	}
	if latest.State != store.ClientFixFixed {
		t.Errorf("state = %q, want %q", latest.State, store.ClientFixFixed)
	}
	if latest.Note != "patched in release 4.2" {
		t.Errorf("note = %q, want it stored as written", latest.Note)
	}
	if latest.DeclaredBy == "" || latest.DeclaredByLabel == "" {
		t.Errorf("the row is attributed to %q/%q, want the portal user and their label",
			latest.DeclaredBy, latest.DeclaredByLabel)
	}
	if latest.DeclaredAt.IsZero() {
		t.Error("the row carries no date")
	}
}

// TestDeclareFixIsRefusedForAnotherClientsFinding is criterion 3, and the refusal has to be
// indistinguishable from the finding not existing: a 403 here would turn this route into a way to
// enumerate another client's findings one identifier at a time, which is worse than the write it
// refuses.
func TestDeclareFixIsRefusedForAnotherClientsFinding(t *testing.T) {
	h := newPortalTestHarness(t)
	acme := h.newFixture(t, "acme")
	beta := h.newFixture(t, "beta")
	betaFinding := mustCreatePublishedFinding(t, h.st, beta.engagement.ID, beta.asset.ID, nil)

	rec := declareRequest(t, h, acme, betaFinding.ID, `{"state":"fixed"}`)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404: a client writing about another client's finding must be"+
			" told the finding does not exist, never that they lack permission for one that does",
			rec.Code)
	}

	if _, err := h.st.LatestClientFixDeclaration(context.Background(), betaFinding.ID); err == nil {
		t.Error("the refused request still wrote a row: the refusal is the whole point")
	}
}

// TestDeclareFixIsRefusedForADraft is criterion 4. A finding with no published revision does not
// exist for the client, so declaring about it is impossible rather than forbidden -- the same rule
// every portal read already applies (docs/adr/0006).
func TestDeclareFixIsRefusedForADraft(t *testing.T) {
	ctx := context.Background()
	h := newPortalTestHarness(t)
	fx := h.newFixture(t, "acme")
	draft, err := h.st.CreateFinding(ctx, fx.engagement.ID, store.FindingInput{
		AssetID: fx.asset.ID, Title: "Rascunho nunca publicado", Severity: domain.SeverityHigh,
	}, nil)
	if err != nil {
		t.Fatalf("CreateFinding: %v", err)
	}

	rec := declareRequest(t, h, fx, draft.ID, `{"state":"fixed"}`)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 for a finding that was never published", rec.Code)
	}
	if _, err := h.st.LatestClientFixDeclaration(context.Background(), draft.ID); err == nil {
		t.Error("a declaration was written about a draft the client cannot even read")
	}
}

// TestDeclareFixLeavesTheOtherTwoAxesAlone is criterion 5, and it is the one that holds ADR 0021 up
// in code rather than in prose. The client declaring must move neither what the consultancy
// verified nor what it declared.
func TestDeclareFixLeavesTheOtherTwoAxesAlone(t *testing.T) {
	ctx := context.Background()
	h := newPortalTestHarness(t)
	fx := h.newFixture(t, "acme")
	f := mustCreatePublishedFinding(t, h.st, fx.engagement.ID, fx.asset.ID, nil)

	readAxes := func() (verification, disposition string) {
		t.Helper()
		if err := h.db.QueryRowContext(ctx,
			`SELECT verification_status, disposition FROM finding WHERE id = ?`, f.ID,
		).Scan(&verification, &disposition); err != nil {
			t.Fatalf("read the two axes: %v", err)
		}
		return
	}

	beforeV, beforeD := readAxes()
	if rec := declareRequest(t, h, fx, f.ID, `{"state":"fixed","note":"done"}`); rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	afterV, afterD := readAxes()

	if afterV != beforeV {
		t.Errorf("verification_status moved from %q to %q because a client declared. It is derived"+
			" from a retest and written only by the retest service: a report that says verified with"+
			" nobody having verified is worth nothing, and no screen added later repairs that",
			beforeV, afterV)
	}
	if afterD != beforeD {
		t.Errorf("disposition moved from %q to %q because a client declared. It is the consultancy's"+
			" own axis: accepting risk and calling a finding a false positive are decisions the"+
			" consultancy signs in the report", beforeD, afterD)
	}
}

// TestDeclareFixRefusesAStateFromAnotherAxis is the vocabulary half of the same separation. The
// values of the other two axes are not values here, and a client sending one gets a 400 rather than
// a row that reads like a consultancy decision.
func TestDeclareFixRefusesAStateFromAnotherAxis(t *testing.T) {
	h := newPortalTestHarness(t)
	fx := h.newFixture(t, "acme")
	f := mustCreatePublishedFinding(t, h.st, fx.engagement.ID, fx.asset.ID, nil)

	for _, state := range []string{"partially_fixed", "reopened", "risk_accepted", "false_positive", ""} {
		rec := declareRequest(t, h, fx, f.ID, `{"state":"`+state+`"}`)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("state %q answered %d, want 400: the other two axes' words are not this one's,"+
				" and accepting them would let a client's statement read as the consultancy's",
				state, rec.Code)
		}
	}
}

// TestDeclareFixIsAudited is criterion 8, both outcomes. Identifiers and the result, never the
// client's own words: CLAUDE.md invariant 12.
func TestDeclareFixIsAudited(t *testing.T) {
	ctx := context.Background()
	h := newPortalTestHarness(t)
	fx := h.newFixture(t, "acme")
	f := mustCreatePublishedFinding(t, h.st, fx.engagement.ID, fx.asset.ID, nil)

	rec := declareRequest(t, h, fx, f.ID, `{"state":"fixed","note":"segredo do cliente"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d", rec.Code)
	}

	var action, actorKind, surface, result, label string
	var actorUserID, clientID *string
	if err := h.db.QueryRowContext(ctx, `
		SELECT action, actor_kind, surface, result, actor_label, actor_user_id, client_id
		FROM audit_event WHERE action = 'portal.finding.fix_declaration'
		ORDER BY occurred_at DESC LIMIT 1`,
	).Scan(&action, &actorKind, &surface, &result, &label, &actorUserID, &clientID); err != nil {
		t.Fatalf("the declaration was not audited: %v", err)
	}
	if surface != string(store.AuditSurfacePortal) || actorKind != string(store.AuditActorClient) {
		t.Errorf("surface/actor_kind = %q/%q, want portal/client", surface, actorKind)
	}
	if result != string(store.AuditResultSuccess) {
		t.Errorf("result = %q, want success", result)
	}
	if actorUserID == nil || *actorUserID == "" || clientID == nil || *clientID == "" {
		t.Error("the trail does not name the portal user or their client")
	}

	// The note must not be anywhere in the trail: the audit carries identifiers and counters, never
	// the value of a content field, and a client's own words are exactly that.
	var rows int
	if err := h.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM audit_event WHERE detail LIKE '%segredo do cliente%'`).Scan(&rows); err != nil {
		t.Fatalf("scan the trail for the note: %v", err)
	}
	if rows != 0 {
		t.Error("the client's own words reached the audit trail; it carries identifiers and counters," +
			" never the value of a content field")
	}
}

// TestDeclareFixRefusesAnOversizedNote keeps the first client-facing write on the internet-exposed
// surface from being unbounded.
func TestDeclareFixRefusesAnOversizedNote(t *testing.T) {
	h := newPortalTestHarness(t)
	fx := h.newFixture(t, "acme")
	f := mustCreatePublishedFinding(t, h.st, fx.engagement.ID, fx.asset.ID, nil)

	huge := strings.Repeat("a", maxDeclarationNoteBytes+1)
	if rec := declareRequest(t, h, fx, f.ID, `{"state":"fixed","note":"`+huge+`"}`); rec.Code != http.StatusBadRequest {
		t.Errorf("a note of %d bytes answered %d, want 400", len(huge), rec.Code)
	}
}
