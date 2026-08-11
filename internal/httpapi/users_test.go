package httpapi

import (
	"net/http"
	"testing"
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

// TestCreateUserRejectsPortalKind: no service anywhere creates a portal (client) account -- see
// RegisterUserRoutes' doc comment. kind: client must be refused, not silently coerced to internal.
func TestCreateUserRejectsPortalKind(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodPost, "/users", &admin, createUserBody{
		Kind: "client", Email: "x@example.com", DisplayName: "X", ClientID: "some-client",
	})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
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
		t.Fatalf("items = %+v, want none: no portal account creation service exists yet", page.Items)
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
