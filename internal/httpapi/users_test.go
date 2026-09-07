package httpapi

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// TestUserCreateGetListDeactivate is the account lifecycle round trip task 5.12 asks for, reusing
// task 4.6's service: create, read back, see it in the list, deactivate, confirm is_active flips
// and stays flipped on a fresh read.
func TestUserCreateGetListDeactivate(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodPost, "/users", &admin, createUserBody{
		Email: "newpentester@example.com", DisplayName: "New Pentester", Role: "pentester",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /users status = %d, body = %s", rec.Code, rec.Body.String())
	}
	created := decodeBody[struct {
		User           userResponse `json:"user"`
		EnrolmentToken string       `json:"enrolment_token"`
	}](t, rec)
	if created.User.ID == "" || created.User.Email != "newpentester@example.com" || created.User.Kind != "internal" {
		t.Fatalf("created user = %+v", created.User)
	}
	if created.User.Role == nil || *created.User.Role != "pentester" {
		t.Fatalf("Role = %v, want pentester", created.User.Role)
	}
	if created.User.IsActive {
		t.Error("IsActive = true for a freshly invited account, want false until enrolment completes")
	}
	if created.EnrolmentToken == "" {
		t.Fatal("EnrolmentToken is empty: administrator has nothing to hand the invitee")
	}

	rec = doRequest(t, mux, http.MethodGet, "/users/"+created.User.ID, &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /users/{id} status = %d", rec.Code)
	}
	// userResponse carries pointer fields (Role, ClientID, LastLoginAt): != compares addresses, not
	// pointed-to values, so two independently-built responses with equal content never compare equal
	// that way. Field-by-field is what an equivalence check on this type actually needs.
	got := decodeBody[userResponse](t, rec)
	if got.ID != created.User.ID || got.Email != created.User.Email || got.DisplayName != created.User.DisplayName ||
		got.IsActive != created.User.IsActive || (got.Role == nil) != (created.User.Role == nil) ||
		(got.Role != nil && *got.Role != *created.User.Role) {
		t.Fatalf("GET = %+v, want %+v", got, created.User)
	}

	rec = doRequest(t, mux, http.MethodGet, "/users", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /users status = %d", rec.Code)
	}
	list := decodeBody[Page[userResponse]](t, rec)
	found := false
	for _, u := range list.Items {
		if u.ID == created.User.ID {
			found = true
		}
	}
	if !found {
		t.Fatalf("GET /users items = %+v, missing the just-created account", list.Items)
	}

	rec = doRequest(t, mux, http.MethodPatch, "/users/"+created.User.ID, &admin, map[string]any{"is_active": false})
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH status = %d, body = %s", rec.Code, rec.Body.String())
	}
	deactivated := decodeBody[userResponse](t, rec)
	if deactivated.IsActive {
		t.Error("IsActive = true right after deactivation")
	}

	rec = doRequest(t, mux, http.MethodGet, "/users/"+created.User.ID, &admin, nil)
	got = decodeBody[userResponse](t, rec)
	if got.IsActive {
		t.Error("IsActive = true on a fresh read after deactivation")
	}
}

func TestCreateUserRejectsMissingFields(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodPost, "/users", &admin, createUserBody{})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
	p := decodeBody[Problem](t, rec)
	if len(p.Errors) != 3 {
		t.Fatalf("Errors = %+v, want one entry each for email, display_name and role", p.Errors)
	}
}

func TestCreateUserRejectsInvalidRole(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodPost, "/users", &admin, createUserBody{
		Email: "x@example.com", DisplayName: "X", Role: "superadmin",
	})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", rec.Code)
	}
}

// TestCreateUserRejectsUnknownKind: kind must be internal or client, never silently coerced to
// either.
func TestCreateUserRejectsUnknownKind(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodPost, "/users", &admin, createUserBody{
		Kind: "superadmin", Email: "x@example.com", DisplayName: "X",
	})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
}

// TestCreateUserPortalKindInvitesClientAccount is task 11.5's own round trip: an administrator
// invites a client account tied to an existing client, and the response carries an enrolment token
// -- the same shape createUserHandler's internal branch already gives, minus a round trip through
// store.GetAccount (which stays internal-only, see its own doc comment).
func TestCreateUserPortalKindInvitesClientAccount(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	client, err := st.CreateClient(context.Background(), store.ClientInput{LegalName: "Acme Ltda.", DisplayName: "Acme", IsActive: true})
	if err != nil {
		t.Fatalf("CreateClient: %v", err)
	}

	rec := doRequest(t, mux, http.MethodPost, "/users", &admin, createUserBody{
		Kind: "client", Email: "client-user@example.com", DisplayName: "Client User", ClientID: client.ID,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	created := decodeBody[createUserResponse](t, rec)
	if created.User.Kind != "client" {
		t.Errorf("Kind = %q, want client", created.User.Kind)
	}
	if created.User.Role != nil {
		t.Errorf("Role = %v, want nil for a client account", created.User.Role)
	}
	if created.User.ClientID == nil || *created.User.ClientID != client.ID {
		t.Errorf("ClientID = %v, want %q", created.User.ClientID, client.ID)
	}
	if created.User.IsActive {
		t.Error("IsActive = true for a freshly invited client account, want false until enrolment completes")
	}
	if created.EnrolmentToken == "" {
		t.Fatal("EnrolmentToken is empty: administrator has nothing to hand the invitee")
	}
}

// TestCreateUserPortalKindRejectsMissingFields mirrors TestCreateUserRejectsMissingFields for the
// client branch: email, display_name and client_id are all required.
func TestCreateUserPortalKindRejectsMissingFields(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodPost, "/users", &admin, createUserBody{Kind: "client"})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
	p := decodeBody[Problem](t, rec)
	if len(p.Errors) != 3 {
		t.Fatalf("Errors = %+v, want one entry each for email, display_name and client_id", p.Errors)
	}
}

// TestCreateUserPortalKindRejectsUnknownClientID: a bad client_id must be reported as a field error
// naming client_id, not conflated with a duplicate-email constraint violation (createPortalUser's
// own doc comment on why it checks this up front rather than trusting the insert's own foreign key).
func TestCreateUserPortalKindRejectsUnknownClientID(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodPost, "/users", &admin, createUserBody{
		Kind: "client", Email: "x@example.com", DisplayName: "X", ClientID: "no-such-client",
	})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
	p := decodeBody[Problem](t, rec)
	if len(p.Errors) != 1 || p.Errors[0].Field != "client_id" {
		t.Fatalf("Errors = %+v, want one entry naming client_id", p.Errors)
	}
}

func TestCreateUserRejectsDuplicateEmail(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	body := createUserBody{Email: "dup@example.com", DisplayName: "Dup", Role: "pentester"}
	rec := doRequest(t, mux, http.MethodPost, "/users", &admin, body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("first create status = %d, body = %s", rec.Code, rec.Body.String())
	}
	rec = doRequest(t, mux, http.MethodPost, "/users", &admin, body)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("second create status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
}

func TestListUsersKindClientFilterReturnsEmpty(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	doRequest(t, mux, http.MethodPost, "/users", &admin, createUserBody{
		Email: "x@example.com", DisplayName: "X", Role: "pentester",
	})

	rec := doRequest(t, mux, http.MethodGet, "/users?kind=client", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	page := decodeBody[Page[userResponse]](t, rec)
	if len(page.Items) != 0 {
		t.Fatalf("items = %+v, want none: store.ListAccounts stays internal-only (GetAccount's own doc comment)", page.Items)
	}
}

// TestPatchUserRejectsProfileFields: task 5.12 says to reuse task 4.6's service as it stands, which
// has no profile-update function -- only deactivation. display_name, role and locale must be
// refused, not silently ignored.
func TestPatchUserRejectsProfileFields(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodPost, "/users", &admin, createUserBody{
		Email: "x@example.com", DisplayName: "X", Role: "pentester",
	})
	created := decodeBody[struct {
		User userResponse `json:"user"`
	}](t, rec)

	rec = doRequest(t, mux, http.MethodPatch, "/users/"+created.User.ID, &admin, map[string]any{"display_name": "Y"})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
}

// TestPatchUserRejectsReactivation: this task explicitly forbids inventing account deletion; the
// mirror image, reactivating a deactivated account, is equally absent from task 4.6's service and
// must be refused the same way.
func TestPatchUserRejectsReactivation(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodPost, "/users", &admin, createUserBody{
		Email: "x@example.com", DisplayName: "X", Role: "pentester",
	})
	created := decodeBody[struct {
		User userResponse `json:"user"`
	}](t, rec)

	rec = doRequest(t, mux, http.MethodPatch, "/users/"+created.User.ID, &admin, map[string]any{"is_active": true})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
}

// TestPatchUserRefusesDeactivatingLastActiveAdmin is task 14.3's own HTTP-level proof: the actor
// issuing the request (adminActor(), UserID "admin-1") has no backing user_account row at all, the
// same synthetic-Actor shape every test in this file already uses, so the only account this test's
// own active-admin count can see is the one it creates and enrolls itself.
// mustCreateActiveInternalAccount (auth_test.go) is what actually sets is_active = 1 --
// createUserHandler's own POST /users leaves a fresh account inactive until enrolled, so a PATCH
// against that alone would never reach the guard this test exists to prove.
func TestPatchUserRefusesDeactivatingLastActiveAdmin(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	id, _ := mustCreateActiveInternalAccount(
		t, st, "lone-admin@example.com", "Lone Admin", domain.UserRoleAdmin, "correct horse battery staple",
	)

	rec := doRequest(t, mux, http.MethodPatch, "/users/"+id, &admin, map[string]any{"is_active": false})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
	p := decodeBody[Problem](t, rec)
	if len(p.Errors) != 1 || p.Errors[0].Field != "is_active" {
		t.Fatalf("Errors = %+v, want one entry naming is_active", p.Errors)
	}

	rec = doRequest(t, mux, http.MethodGet, "/users/"+id, &admin, nil)
	got := decodeBody[userResponse](t, rec)
	if !got.IsActive {
		t.Error("account was deactivated despite the refused PATCH: the guard's own refusal must be effective, not cosmetic")
	}
}

// TestDeleteUserRemovesAnAccountWithNoHistory is task 14.4's own HTTP-level happy path: a freshly
// invited account, never referenced by anything, is really gone after DELETE, not merely
// deactivated -- a second GET must answer 404.
func TestDeleteUserRemovesAnAccountWithNoHistory(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodPost, "/users", &admin, createUserBody{
		Email: "unused@example.com", DisplayName: "Unused", Role: "pentester",
	})
	created := decodeBody[struct {
		User userResponse `json:"user"`
	}](t, rec)

	rec = doRequest(t, mux, http.MethodDelete, "/users/"+created.User.ID, &admin, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE status = %d, want 204, body = %s", rec.Code, rec.Body.String())
	}

	rec = doRequest(t, mux, http.MethodGet, "/users/"+created.User.ID, &admin, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET after delete status = %d, want 404: the account must actually be gone", rec.Code)
	}
}

// TestDeleteUserRefusesAnAccountWithHistory is the refusal task 14.4 exists for: an account that
// leads a real engagement must be refused with a clean 422 naming userId, never a raw SQL
// constraint error, and the account must still be reachable afterward.
func TestDeleteUserRefusesAnAccountWithHistory(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodPost, "/users", &admin, createUserBody{
		Email: "lead@example.com", DisplayName: "Lead", Role: "pentester",
	})
	created := decodeBody[struct {
		User userResponse `json:"user"`
	}](t, rec)

	rec = doRequest(t, mux, http.MethodPost, "/clients", &admin, clientBody{
		LegalName: "Acme S.A.", DisplayName: "Acme", IsActive: true,
	})
	client := decodeBody[clientResponse](t, rec)

	rec = doRequest(t, mux, http.MethodPost, "/engagements", &admin, map[string]any{
		"client_id": client.ID, "title": "Teste", "lead_user_id": created.User.ID,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /engagements status = %d, body = %s", rec.Code, rec.Body.String())
	}

	rec = doRequest(t, mux, http.MethodDelete, "/users/"+created.User.ID, &admin, nil)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("DELETE status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
	p := decodeBody[Problem](t, rec)
	if len(p.Errors) != 1 || p.Errors[0].Field != "userId" {
		t.Fatalf("Errors = %+v, want one entry naming userId", p.Errors)
	}

	rec = doRequest(t, mux, http.MethodGet, "/users/"+created.User.ID, &admin, nil)
	if rec.Code != http.StatusOK {
		t.Errorf("GET after refused delete status = %d, want 200: the account must still exist", rec.Code)
	}
}

func TestResetTOTPRoute(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodPost, "/users", &admin, createUserBody{
		Email: "x@example.com", DisplayName: "X", Role: "pentester",
	})
	created := decodeBody[struct {
		User userResponse `json:"user"`
	}](t, rec)

	rec = doRequest(t, mux, http.MethodDelete, "/users/"+created.User.ID+"/totp", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	got := decodeBody[struct {
		EnrolmentToken string `json:"enrolment_token"`
	}](t, rec)
	if got.EnrolmentToken == "" {
		t.Fatal("EnrolmentToken is empty: administrator has nothing to hand back to the invitee")
	}
}

func TestResetPasswordRoute(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodPost, "/users", &admin, createUserBody{
		Email: "y@example.com", DisplayName: "Y", Role: "pentester",
	})
	created := decodeBody[struct {
		User userResponse `json:"user"`
	}](t, rec)

	rec = doRequest(t, mux, http.MethodPost, "/users/"+created.User.ID+"/password-reset", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	got := decodeBody[struct {
		ResetToken string `json:"reset_token"`
	}](t, rec)
	if got.ResetToken == "" {
		t.Fatal("ResetToken is empty: administrator has nothing to hand back to the account holder")
	}
}

// newUserTestMux is a narrower stand-in for newTestMux, registering only RegisterUserRoutes, for
// task PUBLIC-URL's own tests below: they need to control internalPublicURL/portalPublicURL
// per-test, which newTestMux's own shared, package-wide "" defaults do not allow without changing
// its signature and every one of its many other callers across this package.
func newUserTestMux(t *testing.T, st *store.Store, internalPublicURL, portalPublicURL string) *http.ServeMux {
	t.Helper()
	r := NewRouter()
	RegisterUserRoutes(r, st, internalPublicURL, portalPublicURL)
	mux, err := r.Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return mux
}

// TestCreateUserInternalKindDerivesEnrolmentURLFromInternalPublicURL is task PUBLIC-URL's own
// central proof for the internal-invite half: given internal.public_url, POST /users returns an
// enrolment_url built from it -- exactly what cmd/peart/user.go's own CLI link and the interface
// (user-list.js) both now rely on the server for, instead of guessing a host.
func TestCreateUserInternalKindDerivesEnrolmentURLFromInternalPublicURL(t *testing.T) {
	st := newTestStore(t)
	mux := newUserTestMux(t, st, "https://internal.acme-consulting.test", "https://portal.acme-consulting.test")
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodPost, "/users", &admin, createUserBody{
		Email: "newpentester@example.com", DisplayName: "New Pentester", Role: "pentester",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	created := decodeBody[createUserResponse](t, rec)
	if created.EnrolmentURL == nil {
		t.Fatal("EnrolmentURL is nil, want it built from internal.public_url")
	}
	want := "https://internal.acme-consulting.test/enroll.html?token=" + created.EnrolmentToken
	if *created.EnrolmentURL != want {
		t.Errorf("EnrolmentURL = %q, want %q", *created.EnrolmentURL, want)
	}
}

// TestCreateUserInternalKindOmitsEnrolmentURLWithoutPublicURL is the refusal half: internal.public_url
// unset means POST /users must never invent a link -- enrolment_url is simply absent, the raw token
// still present for the caller to hand over by hand.
func TestCreateUserInternalKindOmitsEnrolmentURLWithoutPublicURL(t *testing.T) {
	st := newTestStore(t)
	mux := newUserTestMux(t, st, "", "")
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodPost, "/users", &admin, createUserBody{
		Email: "newpentester@example.com", DisplayName: "New Pentester", Role: "pentester",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	created := decodeBody[createUserResponse](t, rec)
	if created.EnrolmentURL != nil {
		t.Errorf("EnrolmentURL = %q, want nil when internal.public_url is unset", *created.EnrolmentURL)
	}
	if created.EnrolmentToken == "" {
		t.Fatal("EnrolmentToken is empty: administrator has nothing to hand over at all")
	}
}

// TestCreateUserClientKindDerivesEnrolmentURLFromPortalPublicURL is task PUBLIC-URL's own central
// proof for the cross-surface half: a client (portal) invite issued from the internal admin UI must
// derive its link from portal.public_url, never internal.public_url -- even though both are set here,
// to a deliberately different fake origin each, so a handler that accidentally read the wrong one
// would produce a link with the wrong host, not merely a missing one.
func TestCreateUserClientKindDerivesEnrolmentURLFromPortalPublicURL(t *testing.T) {
	st := newTestStore(t)
	mux := newUserTestMux(t, st, "https://internal.acme-consulting.test", "https://portal.acme-consulting.test")
	admin := adminActor()
	client, err := st.CreateClient(context.Background(), store.ClientInput{
		LegalName: "Acme Ltda.", DisplayName: "Acme", IsActive: true,
	})
	if err != nil {
		t.Fatalf("CreateClient: %v", err)
	}

	rec := doRequest(t, mux, http.MethodPost, "/users", &admin, createUserBody{
		Kind: "client", Email: "cliente@example.com", DisplayName: "Cliente", ClientID: client.ID,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	created := decodeBody[createUserResponse](t, rec)
	if created.EnrolmentURL == nil {
		t.Fatal("EnrolmentURL is nil, want it built from portal.public_url")
	}
	want := "https://portal.acme-consulting.test/enroll.html?token=" + created.EnrolmentToken
	if *created.EnrolmentURL != want {
		t.Errorf("EnrolmentURL = %q, want %q (derived from portal.public_url, not internal.public_url)",
			*created.EnrolmentURL, want)
	}
}

// TestCreateUserClientKindOmitsEnrolmentURLWithoutPortalPublicURL proves the client-invite refusal
// half stays independent of the internal one: internal.public_url set, portal.public_url unset, and
// a client invite still gets no link -- exactly TestInvitePortalAccountShowsRawTokenOverBrowser's own
// browser-level proof of the same rule.
func TestCreateUserClientKindOmitsEnrolmentURLWithoutPortalPublicURL(t *testing.T) {
	st := newTestStore(t)
	mux := newUserTestMux(t, st, "https://internal.acme-consulting.test", "")
	admin := adminActor()
	client, err := st.CreateClient(context.Background(), store.ClientInput{
		LegalName: "Acme Ltda.", DisplayName: "Acme", IsActive: true,
	})
	if err != nil {
		t.Fatalf("CreateClient: %v", err)
	}

	rec := doRequest(t, mux, http.MethodPost, "/users", &admin, createUserBody{
		Kind: "client", Email: "cliente@example.com", DisplayName: "Cliente", ClientID: client.ID,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	created := decodeBody[createUserResponse](t, rec)
	if created.EnrolmentURL != nil {
		t.Errorf("EnrolmentURL = %q, want nil when portal.public_url is unset", *created.EnrolmentURL)
	}
}

// TestResetTOTPDerivesEnrolmentURLFromInternalPublicURL is DELETE /users/{userId}/totp's own proof
// for the internal-account branch: the same internal.public_url derivation createUserHandler gets.
// TestResetTOTPRouteDistinguishesClientFromInternalAccounts below covers the other branch, the
// client-only downgrade task TOTP-PORTAL-2 adds, which issues no token and so has no URL to derive.
func TestResetTOTPDerivesEnrolmentURLFromInternalPublicURL(t *testing.T) {
	st := newTestStore(t)
	mux := newUserTestMux(t, st, "https://internal.acme-consulting.test", "")
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodPost, "/users", &admin, createUserBody{
		Email: "x@example.com", DisplayName: "X", Role: "pentester",
	})
	created := decodeBody[struct {
		User userResponse `json:"user"`
	}](t, rec)

	rec = doRequest(t, mux, http.MethodDelete, "/users/"+created.User.ID+"/totp", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	got := decodeBody[struct {
		EnrolmentToken string  `json:"enrolment_token"`
		EnrolmentURL   *string `json:"enrolment_url"`
	}](t, rec)
	if got.EnrolmentURL == nil {
		t.Fatal("EnrolmentURL is nil, want it built from internal.public_url")
	}
	want := "https://internal.acme-consulting.test/enroll.html?token=" + got.EnrolmentToken
	if *got.EnrolmentURL != want {
		t.Errorf("EnrolmentURL = %q, want %q", *got.EnrolmentURL, want)
	}
}

// createActiveClientAccount is task TOTP-PORTAL-2's own httpapi-level test fixture: a client (portal)
// account past enrolment, the state resetTOTPHandler's own client branch needs to act on. Built
// straight from the store methods CompletePortalEnrollment and CreatePortalAccount already give
// internal/portal's own real activation path, rather than a shortcut this package invents for itself.
func createActiveClientAccount(t *testing.T, st *store.Store) string {
	t.Helper()
	ctx := context.Background()
	client, err := st.CreateClient(ctx, store.ClientInput{
		LegalName: "Acme Ltda.", DisplayName: "Acme", IsActive: true,
	})
	if err != nil {
		t.Fatalf("CreateClient: %v", err)
	}
	userID, err := st.CreatePortalAccount(
		ctx, "cliente-totp@example.com", "Cliente", client.ID, "placeholder-hash", "token-hash-totp",
		time.Now().UTC().Add(time.Hour),
	)
	if err != nil {
		t.Fatalf("CreatePortalAccount: %v", err)
	}
	if err := st.CompletePortalEnrollment(ctx, userID, "token-hash-totp", "real-hash"); err != nil {
		t.Fatalf("CompletePortalEnrollment: %v", err)
	}
	return userID
}

// TestResetTOTPRouteDistinguishesClientFromInternalAccounts is task TOTP-PORTAL-2's own central
// requirement, in its own words: the two lockout-recovery paths behind the same route must never be
// confused. A client account's own DELETE rebases to password-only (204, is_active stays true, no
// enrolment token); an internal account's own DELETE keeps the pre-existing force-reenrollment (200,
// is_active becomes false, a fresh enrolment token) -- unchanged from before this task.
func TestResetTOTPRouteDistinguishesClientFromInternalAccounts(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()
	ctx := context.Background()

	clientID := createActiveClientAccount(t, st)
	if err := st.SetPortalTOTP(ctx, clientID, []byte("secret")); err != nil {
		t.Fatalf("SetPortalTOTP: %v", err)
	}

	rec := doRequest(t, mux, http.MethodDelete, "/users/"+clientID+"/totp", &admin, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("client DELETE status = %d, want 204, body = %s", rec.Code, rec.Body.String())
	}
	if rec.Body.Len() != 0 {
		t.Errorf("client DELETE body = %q, want empty (204 No Content)", rec.Body.String())
	}
	cred, err := st.GetPortalCredentialByID(ctx, clientID)
	if err != nil {
		t.Fatalf("GetPortalCredentialByID: %v", err)
	}
	if cred.TOTPEnabled || cred.TOTPSecretEnc != nil {
		t.Errorf("client TOTP not cleared: enabled=%v secret=%v", cred.TOTPEnabled, cred.TOTPSecretEnc)
	}
	if !cred.IsActive {
		t.Error("client IsActive = false, want true: the downgrade must never deactivate the account")
	}

	internalRec := doRequest(t, mux, http.MethodPost, "/users", &admin, createUserBody{
		Email: "internal-contrast@example.com", DisplayName: "Internal", Role: "pentester",
	})
	internalCreated := decodeBody[struct {
		User userResponse `json:"user"`
	}](t, internalRec)

	rec = doRequest(t, mux, http.MethodDelete, "/users/"+internalCreated.User.ID+"/totp", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("internal DELETE status = %d, want 200, body = %s", rec.Code, rec.Body.String())
	}
	got := decodeBody[struct {
		EnrolmentToken string `json:"enrolment_token"`
	}](t, rec)
	if got.EnrolmentToken == "" {
		t.Fatal("internal DELETE EnrolmentToken is empty, want the pre-existing force-reenrollment token")
	}
	internalAccount, err := st.GetAccount(ctx, internalCreated.User.ID)
	if err != nil {
		t.Fatalf("GetAccount: %v", err)
	}
	if internalAccount.IsActive {
		t.Error("internal IsActive = true, want false: the pre-existing force-reenrollment must still deactivate")
	}
}

// TestResetTOTPRouteUnknownAccount proves the kind lookup itself, not just the two known branches,
// answers 404 for an id that names no account at all, rather than silently falling into either path.
func TestResetTOTPRouteUnknownAccount(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodDelete, "/users/does-not-exist/totp", &admin, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404, body = %s", rec.Code, rec.Body.String())
	}
}

// TestResetPasswordDerivesResetURLFromInternalPublicURL is POST /users/{userId}/password-reset's own
// proof, the same shape as TestResetTOTPDerivesEnrolmentURLFromInternalPublicURL.
func TestResetPasswordDerivesResetURLFromInternalPublicURL(t *testing.T) {
	st := newTestStore(t)
	mux := newUserTestMux(t, st, "https://internal.acme-consulting.test", "")
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodPost, "/users", &admin, createUserBody{
		Email: "y@example.com", DisplayName: "Y", Role: "pentester",
	})
	created := decodeBody[struct {
		User userResponse `json:"user"`
	}](t, rec)

	rec = doRequest(t, mux, http.MethodPost, "/users/"+created.User.ID+"/password-reset", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	got := decodeBody[struct {
		ResetToken string  `json:"reset_token"`
		ResetURL   *string `json:"reset_url"`
	}](t, rec)
	if got.ResetURL == nil {
		t.Fatal("ResetURL is nil, want it built from internal.public_url")
	}
	want := "https://internal.acme-consulting.test/enroll.html?token=" + got.ResetToken
	if *got.ResetURL != want {
		t.Errorf("ResetURL = %q, want %q", *got.ResetURL, want)
	}
}

func TestResetPasswordRouteForbiddenForPentester(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	pentester := pentesterActor(nil)

	rec := doRequest(t, mux, http.MethodPost, "/users/some-user/password-reset", &pentester, nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403: password reset is admin only", rec.Code)
	}
}

func TestUserRoutesForbiddenForPentester(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	pentester := pentesterActor(nil)

	rec := doRequest(t, mux, http.MethodGet, "/users", &pentester, nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("GET /users status = %d, want 403: account management is admin only", rec.Code)
	}
}

func TestUserRoutesRequireAuthentication(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)

	rec := doRequest(t, mux, http.MethodGet, "/users", nil, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401 with no Actor in context", rec.Code)
	}
}

func TestGetUserNotFound(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodGet, "/users/does-not-exist", &admin, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}
