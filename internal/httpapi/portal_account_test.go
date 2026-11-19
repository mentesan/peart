// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/mentesan/peart/internal/store"
)

// newPortalAccountTestMux registers the two route sets this file needs and nothing else: the client
// routes carry the lifecycle, and the user routes carry the password-reset route whose link the
// addendum is about. portalPublicURL is per-test, because the whole point of several tests below is
// which surface a link comes from.
func newPortalAccountTestMux(t *testing.T, st *store.Store, internalPublicURL, portalPublicURL string) *http.ServeMux {
	t.Helper()
	r := NewRouter()
	RegisterUserRoutes(r, st, internalPublicURL, portalPublicURL)
	RegisterPortalAccountRoutes(r, st, portalPublicURL)
	mux, err := r.Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return mux
}

// mustInvite invites one portal account through the route under test and returns the decoded body.
func mustInvite(t *testing.T, mux *http.ServeMux, admin Actor, clientID, email, name string) portalInviteResponse {
	t.Helper()
	rec := doRequest(t, mux, http.MethodPost, "/clients/"+clientID+"/portal-accounts", &admin,
		invitePortalAccountBody{Email: email, DisplayName: name})
	if rec.Code != http.StatusCreated {
		t.Fatalf("invite status = %d, body = %s", rec.Code, rec.Body.String())
	}
	return decodeBody[portalInviteResponse](t, rec)
}

// TestPortalAccountAppearsOnItsClientAfterInvite is criterion 1: the account the product creates is
// the account the product can now show. Before this task the creating screen was the one screen
// unable to list it, because ListAccounts is kind = 'internal' only.
func TestPortalAccountAppearsOnItsClientAfterInvite(t *testing.T) {
	st := newTestStore(t)
	mux := newPortalAccountTestMux(t, st, "https://internal.test", "https://portal.test")
	admin := adminActor()
	client := mustCreateTestClient(t, st)

	invited := mustInvite(t, mux, admin, client.ID, "ana@acme.example", "Ana Lima")

	rec := doRequest(t, mux, http.MethodGet, "/clients/"+client.ID+"/portal-accounts", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	page := decodeBody[Page[portalAccountResponse]](t, rec)
	if len(page.Items) != 1 {
		t.Fatalf("the invited account is not in its own client's listing: %d item(s)", len(page.Items))
	}

	got := page.Items[0]
	if got.ID != invited.Account.ID {
		t.Errorf("listed id = %q, want the invited %q", got.ID, invited.Account.ID)
	}
	// The five facts revocation and review turn on, each one asserted rather than counted.
	if got.Email != "ana@acme.example" {
		t.Errorf("email = %q, want ana@acme.example", got.Email)
	}
	if got.DisplayName != "Ana Lima" {
		t.Errorf("display_name = %q, want Ana Lima", got.DisplayName)
	}
	if got.IsActive {
		t.Error("is_active is true for an invite nobody has redeemed yet")
	}
	if got.TOTPEnabled {
		t.Error("totp_enabled is true for an account that never enrolled one")
	}
	if got.LastLoginAt != nil {
		t.Errorf("last_login_at = %v, want null for an account that has never been used", *got.LastLoginAt)
	}
}

// TestPortalAccountListingCarriesNothingBeyondItsContract is criterion 4, written the way that
// criterion asks for: an allowlist of what may appear, failing on anything else. A denylist of
// password_hash and totp_secret ages badly -- it protects against the two names somebody thought of
// -- while the allowlist keeps protecting against a field that does not exist yet.
func TestPortalAccountListingCarriesNothingBeyondItsContract(t *testing.T) {
	st := newTestStore(t)
	mux := newPortalAccountTestMux(t, st, "https://internal.test", "https://portal.test")
	admin := adminActor()
	client := mustCreateTestClient(t, st)
	mustInvite(t, mux, admin, client.ID, "ana@acme.example", "Ana Lima")

	rec := doRequest(t, mux, http.MethodGet, "/clients/"+client.ID+"/portal-accounts", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	var raw struct {
		Items []map[string]json.RawMessage `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode listing: %v", err)
	}
	if len(raw.Items) != 1 {
		t.Fatalf("want one item to inspect, got %d", len(raw.Items))
	}

	// deactivated_at joined this list in task THE-PORTAL-ROW-HAS-A-REASON-TO-SHOW, deliberately and
	// not by widening the test to fit: it is a date and carries no credential material, which is the
	// question this allowlist exists to make somebody answer out loud.
	allowed := map[string]bool{
		"id": true, "email": true, "display_name": true,
		"is_active": true, "totp_enabled": true, "deactivated_at": true, "last_login_at": true,
	}
	for field := range raw.Items[0] {
		if !allowed[field] {
			t.Errorf("the listing carries %q, which is not in this response's contract; a portal account"+
				" response may only carry the allowed fields above, and anything else has to be added"+
				" there deliberately after somebody decides it is safe to publish", field)
		}
	}
	for field := range allowed {
		if _, ok := raw.Items[0][field]; !ok {
			t.Errorf("the listing is missing %q, which the client screen needs", field)
		}
	}
}

// TestPortalAccountDeactivationAndRestoreOverHTTP is criteria 2 and 3 at the API's own level: the
// state the client screen drives, and its undo. That deactivation cuts an OPEN portal session is
// asserted where that behaviour lives, in internal/portal.
func TestPortalAccountDeactivationAndRestoreOverHTTP(t *testing.T) {
	st := newTestStore(t)
	mux := newPortalAccountTestMux(t, st, "https://internal.test", "https://portal.test")
	admin := adminActor()
	client := mustCreateTestClient(t, st)
	invited := mustInvite(t, mux, admin, client.ID, "ana@acme.example", "Ana Lima")
	path := "/clients/" + client.ID + "/portal-accounts/" + invited.Account.ID

	on := true
	rec := doRequest(t, mux, http.MethodPatch, path, &admin, patchPortalAccountBody{IsActive: &on})
	if rec.Code != http.StatusOK {
		t.Fatalf("activate status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if got := decodeBody[portalAccountResponse](t, rec); !got.IsActive {
		t.Error("the response says the account is still inactive after is_active: true")
	}

	off := false
	rec = doRequest(t, mux, http.MethodPatch, path, &admin, patchPortalAccountBody{IsActive: &off})
	if rec.Code != http.StatusOK {
		t.Fatalf("deactivate status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if got := decodeBody[portalAccountResponse](t, rec); got.IsActive {
		t.Error("the response says the account is still active after is_active: false")
	}
}

// TestPortalAccountRoutesRefuseAnotherClientsAccount is the scope invariant at the routing layer.
// Without clientId in the path and in the query, an administrator holding one client's id could
// read, revoke or remove another client's accounts by guessing a user id.
//
// Removal was the verb this table was missing, and it is the one the clients screen's own remove
// button uses: task THE-ANSWER-IS-DROPPED-WHEN-NOBODY-ASKED-ANY-MORE asked whether a drawer showing
// one client's accounts under another could delete across, and the answer has to be measured rather
// than read off the SQL.
func TestPortalAccountRoutesRefuseAnotherClientsAccount(t *testing.T) {
	st := newTestStore(t)
	mux := newPortalAccountTestMux(t, st, "https://internal.test", "https://portal.test")
	admin := adminActor()
	acme := mustCreateTestClient(t, st)
	other, err := st.CreateClient(t.Context(), store.ClientInput{
		LegalName: "Globex Ltda.", DisplayName: "Globex", IsActive: true,
	})
	if err != nil {
		t.Fatalf("CreateClient(Globex): %v", err)
	}
	stranger := mustInvite(t, mux, admin, other.ID, "carla@globex.example", "Carla")

	wrong := "/clients/" + acme.ID + "/portal-accounts/" + stranger.Account.ID
	off := false
	for _, tc := range []struct {
		name, method string
		body         any
	}{
		{"revoke", http.MethodPatch, patchPortalAccountBody{IsActive: &off}},
		{"re-issue", http.MethodPost, nil},
		{"remove", http.MethodDelete, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := wrong
			if tc.method == http.MethodPost {
				path += "/invite"
			}
			rec := doRequest(t, mux, tc.method, path, &admin, tc.body)
			if rec.Code != http.StatusNotFound {
				t.Errorf("status = %d, want 404: an account reached through the wrong client must not be"+
					" actionable, body = %s", rec.Code, rec.Body.String())
			}
		})
	}
}

// TestInviteLinkFollowsTheAccountsOwnSurface is the addendum's criterion 10, and it is the one that
// stops the defect coming back. The two responses are structurally identical and differ only in the
// host, which is exactly why nobody noticed the reset route handing a client a link to the internal
// surface: the shape looked right.
//
// Both surfaces are configured and distinct, so neither answer can be right by coincidence.
func TestInviteLinkFollowsTheAccountsOwnSurface(t *testing.T) {
	const (
		internalURL = "https://internal.acme-consulting.test"
		portalURL   = "https://portal.acme-consulting.test"
	)
	st := newTestStore(t)
	mux := newPortalAccountTestMux(t, st, internalURL, portalURL)
	admin := adminActor()
	client := mustCreateTestClient(t, st)

	// A client account, re-issued through the administrator route the addendum measured.
	invited := mustInvite(t, mux, admin, client.ID, "ana@acme.example", "Ana Lima")
	rec := doRequest(t, mux, http.MethodPost,
		"/clients/"+client.ID+"/portal-accounts/"+invited.Account.ID+"/invite", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("re-issue status = %d, body = %s", rec.Code, rec.Body.String())
	}
	reissued := decodeBody[portalInviteResponse](t, rec)
	if reissued.EnrolmentURL == nil {
		t.Fatal("the re-issued client invite carries no enrolment_url, with portal.public_url configured")
	}
	if !hasPrefix(*reissued.EnrolmentURL, portalURL) {
		t.Errorf("client re-issue link = %q, want it under the PORTAL address %q: a client redeems on the"+
			" portal and cannot reach the internal surface at all", *reissued.EnrolmentURL, portalURL)
	}

	// The same operation on an internal account, through the route whose link was wrong.
	rec = doRequest(t, mux, http.MethodPost, "/users", &admin, createUserBody{
		Email: "pentester@acme-consulting.test", DisplayName: "Pentester", Role: "pentester",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create internal status = %d, body = %s", rec.Code, rec.Body.String())
	}
	internalUser := decodeBody[struct {
		User userResponse `json:"user"`
	}](t, rec)

	rec = doRequest(t, mux, http.MethodPost, "/users/"+internalUser.User.ID+"/password-reset", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("internal reset status = %d, body = %s", rec.Code, rec.Body.String())
	}
	internalReset := decodeBody[struct {
		ResetURL *string `json:"reset_url"`
	}](t, rec)
	if internalReset.ResetURL == nil {
		t.Fatal("the internal reset carries no reset_url, with internal.public_url configured")
	}
	if !hasPrefix(*internalReset.ResetURL, internalURL) {
		t.Errorf("internal reset link = %q, want it under the INTERNAL address %q",
			*internalReset.ResetURL, internalURL)
	}

	// And the route that carried the defect, asked about a CLIENT account: it used to answer with
	// the internal host here.
	rec = doRequest(t, mux, http.MethodPost, "/users/"+invited.Account.ID+"/password-reset", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("client reset status = %d, body = %s", rec.Code, rec.Body.String())
	}
	clientReset := decodeBody[struct {
		ResetURL *string `json:"reset_url"`
	}](t, rec)
	if clientReset.ResetURL == nil {
		t.Fatal("the client reset carries no reset_url, with portal.public_url configured")
	}
	if !hasPrefix(*clientReset.ResetURL, portalURL) {
		t.Errorf("password-reset link for a CLIENT account = %q, want it under the portal address %q."+
			" This is the defect the addendum measured: the route is administrator-only on the internal"+
			" surface, and assumed that made every account it touched internal",
			*clientReset.ResetURL, portalURL)
	}
}

// TestInviteLinkIsOmittedWithoutAPortalPublicURL is the addendum's criterion 11. The absence has to
// be an absence: falling back to the internal surface's address is precisely the defect, and a
// guessed host would be worse than no link at all, because a wrong link looks usable.
func TestInviteLinkIsOmittedWithoutAPortalPublicURL(t *testing.T) {
	const internalURL = "https://internal.acme-consulting.test"
	st := newTestStore(t)
	mux := newPortalAccountTestMux(t, st, internalURL, "")
	admin := adminActor()
	client := mustCreateTestClient(t, st)

	invited := mustInvite(t, mux, admin, client.ID, "ana@acme.example", "Ana Lima")
	if invited.EnrolmentURL != nil {
		t.Errorf("enrolment_url = %q with no portal.public_url configured, want the field absent",
			*invited.EnrolmentURL)
	}
	if invited.EnrolmentToken == "" {
		t.Error("the token is missing too: without a URL the raw token is the only thing to hand over")
	}

	rec := doRequest(t, mux, http.MethodPost, "/users/"+invited.Account.ID+"/password-reset", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode reset: %v", err)
	}
	if v, present := raw["reset_url"]; present {
		t.Errorf("reset_url is present as %s for a client account with no portal.public_url; the field"+
			" must be absent, never the internal surface's address", v)
	}
}

// TestInvitingAPortalAccountRefusesWhatItCannotHonour keeps the validation that moved with the
// route, rather than letting it be re-derived later from whatever the insert happens to reject.
func TestInvitingAPortalAccountRefusesWhatItCannotHonour(t *testing.T) {
	st := newTestStore(t)
	mux := newPortalAccountTestMux(t, st, "https://internal.test", "https://portal.test")
	admin := adminActor()
	client := mustCreateTestClient(t, st)
	mustInvite(t, mux, admin, client.ID, "ana@acme.example", "Ana Lima")

	tests := []struct {
		name     string
		clientID string
		body     invitePortalAccountBody
		want     int
	}{
		{"no email", client.ID, invitePortalAccountBody{DisplayName: "Ana"}, http.StatusUnprocessableEntity},
		{"no display name", client.ID, invitePortalAccountBody{Email: "b@acme.example"}, http.StatusUnprocessableEntity},
		{"unknown client", "01JUNKJUNKJUNKJUNKJUNKJUNK",
			invitePortalAccountBody{Email: "b@acme.example", DisplayName: "B"}, http.StatusNotFound},
		{"email already taken", client.ID,
			invitePortalAccountBody{Email: "ana@acme.example", DisplayName: "Ana Again"},
			http.StatusUnprocessableEntity},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := doRequest(t, mux, http.MethodPost, "/clients/"+tt.clientID+"/portal-accounts", &admin, tt.body)
			if rec.Code != tt.want {
				t.Errorf("status = %d, want %d, body = %s", rec.Code, tt.want, rec.Body.String())
			}
		})
	}
}

func hasPrefix(s, prefix string) bool {
	return len(s) >= len(prefix) && s[:len(prefix)] == prefix
}

// TestPortalAccountJSONSaysWhyAccessIsGone is the field crossing the wire in both states, read off
// the raw JSON rather than off the decoded struct: the contract is that the key is always present
// and null when there is no date, the same shape GET /users already publishes, and a struct with an
// omitempty tag would decode identically while sending a different document.
func TestPortalAccountJSONSaysWhyAccessIsGone(t *testing.T) {
	st := newTestStore(t)
	mux := newPortalAccountTestMux(t, st, "https://internal.test", "https://portal.test")
	admin := adminActor()
	client := mustCreateTestClient(t, st)
	invited := mustInvite(t, mux, admin, client.ID, "ana@acme.example", "Ana Lima")
	path := "/clients/" + client.ID + "/portal-accounts/" + invited.Account.ID

	readField := func(t *testing.T) string {
		t.Helper()
		rec := doRequest(t, mux, http.MethodGet, "/clients/"+client.ID+"/portal-accounts", &admin, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("listing status = %d, body = %s", rec.Code, rec.Body.String())
		}
		var raw struct {
			Items []map[string]json.RawMessage `json:"items"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
			t.Fatalf("decode listing: %v", err)
		}
		if len(raw.Items) != 1 {
			t.Fatalf("want one item to inspect, got %d", len(raw.Items))
		}
		value, ok := raw.Items[0]["deactivated_at"]
		if !ok {
			t.Fatal("the listing has no deactivated_at key at all: the contract has it always present")
		}
		return string(value)
	}

	if got := readField(t); got != "null" {
		t.Errorf("an invited account publishes deactivated_at = %s, want null: nobody withdrew its"+
			" access, and is_active false here means the invite was never redeemed", got)
	}

	off := false
	rec := doRequest(t, mux, http.MethodPatch, path, &admin, patchPortalAccountBody{IsActive: &off})
	if rec.Code != http.StatusOK {
		t.Fatalf("deactivate status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if got := decodeBody[portalAccountResponse](t, rec); got.DeactivatedAt == nil {
		t.Error("the PATCH response does not carry deactivated_at after revoking")
	}
	withdrawn := readField(t)
	if withdrawn == "null" {
		t.Fatal("a revoked account still publishes deactivated_at = null: the screen cannot tell it" +
			" apart from an unredeemed invite")
	}
	var stamp time.Time
	if err := json.Unmarshal([]byte(withdrawn), &stamp); err != nil {
		t.Errorf("deactivated_at = %s is not an RFC3339 instant: %v", withdrawn, err)
	}

	on := true
	rec = doRequest(t, mux, http.MethodPatch, path, &admin, patchPortalAccountBody{IsActive: &on})
	if rec.Code != http.StatusOK {
		t.Fatalf("activate status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if got := readField(t); got != "null" {
		t.Errorf("deactivated_at = %s after the restore, want null: the value outlived the access it"+
			" describes", got)
	}
}
