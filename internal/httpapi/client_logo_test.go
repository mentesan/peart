// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"bytes"
	"context"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"testing"

	"github.com/mentesan/peart/internal/store"
)

func mustCreateTestClient(t *testing.T, st *store.Store) store.Client {
	t.Helper()
	c, err := st.CreateClient(context.Background(), store.ClientInput{LegalName: "Acme S.A.", DisplayName: "Acme"})
	if err != nil {
		t.Fatalf("CreateClient: %v", err)
	}
	return c
}

// doLogoUploadRequest is doUploadRequest (evidence_test.go), specialised to PUT: every logo route
// is a PUT, unlike evidence's POST, and doUploadRequest's 12 existing callers have no reason to
// carry a method parameter just for this one file's sake.
func doLogoUploadRequest(t *testing.T, mux *http.ServeMux, path string, actor *Actor, filename, contentType string, fileBytes []byte) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)

	header := make(textproto.MIMEHeader)
	header.Set("Content-Disposition", fmt.Sprintf(`form-data; name="file"; filename=%q`, filename))
	header.Set("Content-Type", contentType)
	part, err := w.CreatePart(header)
	if err != nil {
		t.Fatalf("CreatePart: %v", err)
	}
	if _, err := part.Write(fileBytes); err != nil {
		t.Fatalf("write file part: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("close multipart writer: %v", err)
	}

	req := httptest.NewRequest(http.MethodPut, path, &buf)
	req.Header.Set("Content-Type", w.FormDataContentType())
	ctx := req.Context()
	if actor != nil {
		ctx = WithActor(ctx, *actor)
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req.WithContext(ctx))
	return rec
}

// TestClientLogoUploadDownloadDelete is the round trip task 5.12 asks for: upload through the same
// ingest pipeline evidence uses, has_logo flips true on the Client, the stored bytes come back
// unencrypted -- unlike evidence's own download, which decrypts -- and deleting clears both.
func TestClientLogoUploadDownloadDelete(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()
	c := mustCreateTestClient(t, st)

	rec := doRequest(t, mux, http.MethodGet, "/clients/"+c.ID+"/logo", &admin, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET before upload status = %d, want 404", rec.Code)
	}

	pngBytes := samplePNGBytes(t, 10, 8)
	rec = doLogoUploadRequest(t, mux, "/clients/"+c.ID+"/logo", &admin, "logo.txt", "text/plain", pngBytes)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT logo status = %d, body = %s", rec.Code, rec.Body.String())
	}
	updated := decodeBody[clientResponse](t, rec)
	if !updated.HasLogo {
		t.Fatal("has_logo = false right after a successful upload")
	}

	rec = doRequest(t, mux, http.MethodGet, "/clients/"+c.ID, &admin, nil)
	got := decodeBody[clientResponse](t, rec)
	if !got.HasLogo {
		t.Fatal("GET /clients/{id} has_logo = false after upload")
	}

	rec = doRequest(t, mux, http.MethodGet, "/clients/"+c.ID+"/logo", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET logo status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q, want nosniff", rec.Header().Get("X-Content-Type-Options"))
	}
	if ct := rec.Header().Get("Content-Type"); ct != "image/png" {
		t.Errorf("Content-Type = %q, want image/png (detected by magic bytes, not the .txt filename)", ct)
	}

	rec = doRequest(t, mux, http.MethodDelete, "/clients/"+c.ID+"/logo", &admin, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE logo status = %d", rec.Code)
	}
	rec = doRequest(t, mux, http.MethodGet, "/clients/"+c.ID+"/logo", &admin, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET after delete status = %d, want 404", rec.Code)
	}
	rec = doRequest(t, mux, http.MethodGet, "/clients/"+c.ID, &admin, nil)
	got = decodeBody[clientResponse](t, rec)
	if got.HasLogo {
		t.Fatal("has_logo = true after delete")
	}
}

// TestClientLogoUploadRejectsUnsupportedType proves a logo gets no exemption from the ingest
// pipeline's own type allowlist -- the task's own wording -- the same way evidence does not.
func TestClientLogoUploadRejectsUnsupportedType(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()
	c := mustCreateTestClient(t, st)

	rec := doLogoUploadRequest(t, mux, "/clients/"+c.ID+"/logo", &admin, "logo.png", "image/png", []byte{0x00, 0x01, 0x02, 0xff, 0xfe, 0xfd})
	if rec.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("status = %d, want 415, body = %s", rec.Code, rec.Body.String())
	}
}

func TestClientLogoUploadRequiresFile(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()
	c := mustCreateTestClient(t, st)

	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	if err := w.Close(); err != nil {
		t.Fatalf("close multipart writer: %v", err)
	}
	req := httptest.NewRequest(http.MethodPut, "/clients/"+c.ID+"/logo", &buf)
	req.Header.Set("Content-Type", w.FormDataContentType())
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req.WithContext(WithActor(req.Context(), admin)))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
}

// TestClientLogoManagementForbiddenForPentester: upload and delete are client management, admin
// only, the same reasoning create/update/delete already carry for a Client itself.
func TestClientLogoManagementForbiddenForPentester(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	pentester := pentesterActor(nil)
	c := mustCreateTestClient(t, st)

	rec := doLogoUploadRequest(t, mux, "/clients/"+c.ID+"/logo", &pentester, "logo.png", "image/png", samplePNGBytes(t, 4, 4))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("PUT status = %d, want 403", rec.Code)
	}

	rec = doRequest(t, mux, http.MethodDelete, "/clients/"+c.ID+"/logo", &pentester, nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("DELETE status = %d, want 403", rec.Code)
	}
}

// TestClientLogoDownloadAllowedForPentester: reading a logo follows GET /clients/{clientId}'s own
// authorization, both roles, since it is display material for the report cover, not "gestão".
func TestClientLogoDownloadAllowedForPentester(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()
	pentester := pentesterActor(nil)
	c := mustCreateTestClient(t, st)

	rec := doLogoUploadRequest(t, mux, "/clients/"+c.ID+"/logo", &admin, "logo.png", "image/png", samplePNGBytes(t, 4, 4))
	if rec.Code != http.StatusOK {
		t.Fatalf("upload status = %d", rec.Code)
	}

	rec = doRequest(t, mux, http.MethodGet, "/clients/"+c.ID+"/logo", &pentester, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: logo reads are not client management", rec.Code)
	}
}
