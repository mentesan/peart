// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/mentesan/peart/internal/domain"
)

// mustCreateTestUser invites an internal account through POST /users and returns its id --
// SetAccountAvatar/GetAccount are internal-only (internal/store/account.go's own doc comment), so
// every avatar test needs a real row created the same way an administrator would.
func mustCreateTestUser(t *testing.T, mux *http.ServeMux, admin Actor) string {
	t.Helper()
	rec := doRequest(t, mux, http.MethodPost, "/users", &admin, createUserBody{
		Kind: "internal", Email: "avatar-target@example.com", DisplayName: "Avatar Target", Role: "pentester",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /users status = %d, body = %s", rec.Code, rec.Body.String())
	}
	created := decodeBody[createUserResponse](t, rec)
	return created.User.ID
}

// TestUserAvatarUploadDownloadDelete is the round trip task 11.6 asks for, the same shape
// TestClientLogoUploadDownloadDelete already proves for a client logo: upload through the same
// ingest pipeline, has_avatar flips true on the User, the stored bytes come back unencrypted, and
// deleting clears both.
func TestUserAvatarUploadDownloadDelete(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()
	userID := mustCreateTestUser(t, mux, admin)

	rec := doRequest(t, mux, http.MethodGet, "/users/"+userID+"/avatar", &admin, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET before upload status = %d, want 404", rec.Code)
	}

	pngBytes := samplePNGBytes(t, 10, 8)
	rec = doLogoUploadRequest(t, mux, "/users/"+userID+"/avatar", &admin, "avatar.txt", "text/plain", pngBytes)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT avatar status = %d, body = %s", rec.Code, rec.Body.String())
	}
	updated := decodeBody[userResponse](t, rec)
	if !updated.HasAvatar {
		t.Fatal("has_avatar = false right after a successful upload")
	}

	rec = doRequest(t, mux, http.MethodGet, "/users/"+userID, &admin, nil)
	got := decodeBody[userResponse](t, rec)
	if !got.HasAvatar {
		t.Fatal("GET /users/{id} has_avatar = false after upload")
	}

	rec = doRequest(t, mux, http.MethodGet, "/users/"+userID+"/avatar", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET avatar status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q, want nosniff", rec.Header().Get("X-Content-Type-Options"))
	}
	if ct := rec.Header().Get("Content-Type"); ct != "image/png" {
		t.Errorf("Content-Type = %q, want image/png (detected by magic bytes, not the .txt filename)", ct)
	}

	rec = doRequest(t, mux, http.MethodDelete, "/users/"+userID+"/avatar", &admin, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE avatar status = %d", rec.Code)
	}
	rec = doRequest(t, mux, http.MethodGet, "/users/"+userID+"/avatar", &admin, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET after delete status = %d, want 404", rec.Code)
	}
	rec = doRequest(t, mux, http.MethodGet, "/users/"+userID, &admin, nil)
	got = decodeBody[userResponse](t, rec)
	if got.HasAvatar {
		t.Fatal("has_avatar = true after delete")
	}
}

// TestUserAvatarUploadRejectsUnsupportedType proves an avatar gets no exemption from the ingest
// pipeline's own type allowlist, the same way a client logo does not.
func TestUserAvatarUploadRejectsUnsupportedType(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()
	userID := mustCreateTestUser(t, mux, admin)

	rec := doLogoUploadRequest(
		t, mux, "/users/"+userID+"/avatar", &admin, "avatar.png", "image/png",
		[]byte{0x00, 0x01, 0x02, 0xff, 0xfe, 0xfd},
	)
	if rec.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("status = %d, want 415, body = %s", rec.Code, rec.Body.String())
	}
}

func TestUserAvatarUploadRequiresFile(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()
	userID := mustCreateTestUser(t, mux, admin)

	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	if err := w.Close(); err != nil {
		t.Fatalf("close multipart writer: %v", err)
	}
	req := httptest.NewRequest(http.MethodPut, "/users/"+userID+"/avatar", &buf)
	req.Header.Set("Content-Type", w.FormDataContentType())
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req.WithContext(WithActor(req.Context(), admin)))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
}

// TestUserAvatarUploadUnknownUserReturns404 proves the account is looked up before the upload is
// even parsed, the same "no orphan file for a nonexistent row" discipline uploadClientLogoHandler
// already establishes.
func TestUserAvatarUploadUnknownUserReturns404(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	rec := doLogoUploadRequest(t, mux, "/users/no-such-user/avatar", &admin, "avatar.png", "image/png", samplePNGBytes(t, 4, 4))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404, body = %s", rec.Code, rec.Body.String())
	}
}

// TestUserAvatarManagementForbiddenForPentester: upload and delete are account management, admin
// only, the same reasoning client logo management already carries.
func TestUserAvatarManagementForbiddenForPentester(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()
	pentester := pentesterActor(nil)
	userID := mustCreateTestUser(t, mux, admin)

	rec := doLogoUploadRequest(t, mux, "/users/"+userID+"/avatar", &pentester, "avatar.png", "image/png", samplePNGBytes(t, 4, 4))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("PUT status = %d, want 403", rec.Code)
	}

	rec = doRequest(t, mux, http.MethodDelete, "/users/"+userID+"/avatar", &pentester, nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("DELETE status = %d, want 403", rec.Code)
	}
}

// TestUserAvatarDownloadAllowedForPentester: reading an avatar follows Authenticated(), both
// roles, the same reasoning GET /clients/{clientId}/logo already carries for a client logo.
func TestUserAvatarDownloadAllowedForPentester(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()
	pentester := pentesterActor(nil)
	userID := mustCreateTestUser(t, mux, admin)

	rec := doLogoUploadRequest(t, mux, "/users/"+userID+"/avatar", &admin, "avatar.png", "image/png", samplePNGBytes(t, 4, 4))
	if rec.Code != http.StatusOK {
		t.Fatalf("upload status = %d", rec.Code)
	}

	rec = doRequest(t, mux, http.MethodGet, "/users/"+userID+"/avatar", &pentester, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET status = %d, want 200", rec.Code)
	}
}

func TestUserAvatarRoutesRequireAuthentication(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()
	userID := mustCreateTestUser(t, mux, admin)

	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
		rec := doRequest(t, mux, method, "/users/"+userID+"/avatar", nil, nil)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s with no Actor in context: status = %d, want 401", method, rec.Code)
		}
	}
}

// TestOwnAvatarUploadDownloadDelete is PUT/DELETE /auth/avatar's own round trip, mirroring
// TestUserAvatarUploadDownloadDelete but for the actor's own account rather than a path-supplied
// id, and as a pentester rather than an admin: this is the whole point of the self-service route,
// since AdminOnly() on /users/{userId}/avatar refuses a pentester even for their own id.
func TestOwnAvatarUploadDownloadDelete(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()
	userID := mustCreateTestUser(t, mux, admin)
	pentester := Actor{UserID: userID, Role: domain.UserRolePentester}

	rec := doRequest(t, mux, http.MethodGet, "/users/"+pentester.UserID+"/avatar", &pentester, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET before upload status = %d, want 404", rec.Code)
	}

	pngBytes := samplePNGBytes(t, 10, 8)
	rec = doLogoUploadRequest(t, mux, "/auth/avatar", &pentester, "avatar.txt", "text/plain", pngBytes)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT /auth/avatar status = %d, body = %s", rec.Code, rec.Body.String())
	}
	updated := decodeBody[userResponse](t, rec)
	if !updated.HasAvatar {
		t.Fatal("has_avatar = false right after a successful upload")
	}
	if updated.ID != pentester.UserID {
		t.Fatalf("updated user id = %q, want the actor's own id %q", updated.ID, pentester.UserID)
	}

	rec = doRequest(t, mux, http.MethodGet, "/users/"+pentester.UserID+"/avatar", &pentester, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET avatar status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "image/png" {
		t.Errorf("Content-Type = %q, want image/png (detected by magic bytes, not the .txt filename)", ct)
	}

	rec = doRequest(t, mux, http.MethodDelete, "/auth/avatar", &pentester, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE /auth/avatar status = %d, body = %s", rec.Code, rec.Body.String())
	}
	rec = doRequest(t, mux, http.MethodGet, "/users/"+pentester.UserID+"/avatar", &pentester, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET after delete status = %d, want 404", rec.Code)
	}
}

// TestOwnAvatarCannotTargetAnotherAccount proves userID always comes from the session actor, never
// from request data: a pentester uploading to /auth/avatar can only ever set their own avatar, with
// no field or parameter able to name someone else's account.
func TestOwnAvatarCannotTargetAnotherAccount(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()
	selfID := mustCreateTestUser(t, mux, admin)
	pentester := Actor{UserID: selfID, Role: domain.UserRolePentester}

	rec := doRequest(t, mux, http.MethodPost, "/users", &admin, createUserBody{
		Kind: "internal", Email: "avatar-other@example.com", DisplayName: "Avatar Other", Role: "pentester",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /users status = %d, body = %s", rec.Code, rec.Body.String())
	}
	otherUserID := decodeBody[createUserResponse](t, rec).User.ID

	rec = doLogoUploadRequest(t, mux, "/auth/avatar", &pentester, "avatar.png", "image/png", samplePNGBytes(t, 4, 4))
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT /auth/avatar status = %d, body = %s", rec.Code, rec.Body.String())
	}

	rec = doRequest(t, mux, http.MethodGet, "/users/"+otherUserID+"/avatar", &admin, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("other account's avatar status = %d, want 404: the upload must not have reached it", rec.Code)
	}
}

// TestOwnAvatarRoutesRequireAuthentication proves /auth/avatar carries no implicit exemption from
// Authenticated(), the same guarantee TestUserAvatarRoutesRequireAuthentication already gives the
// admin-only routes.
func TestOwnAvatarRoutesRequireAuthentication(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)

	for _, method := range []string{http.MethodPut, http.MethodDelete} {
		rec := doRequest(t, mux, method, "/auth/avatar", nil, nil)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s with no Actor in context: status = %d, want 401", method, rec.Code)
		}
	}
}
