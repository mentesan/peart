// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"net/http"
	"testing"

	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/report"
)

// mustReleaseTestReport submits, finishes and releases one report through the real HTTP routes,
// returning it -- the starting point every test in this file that needs a released milestone shares.
func mustReleaseTestReport(
	t *testing.T, mux *http.ServeMux, q *report.Queue, engagementID, profileID string, admin *Actor,
) generatedReportResponse {
	t.Helper()
	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+engagementID+"/reports", admin,
		map[string]any{"profile_id": profileID, "format": "pdf"})
	if rec.Code != http.StatusAccepted {
		t.Fatalf("submit status = %d, body = %s", rec.Code, rec.Body.String())
	}
	submitted := decodeBody[generatedReportResponse](t, rec)
	q.Close()

	rec = doRequest(t, mux, http.MethodPost, "/reports/"+submitted.ID+"/release", admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("release status = %d, body = %s", rec.Code, rec.Body.String())
	}
	return decodeBody[generatedReportResponse](t, rec)
}

func TestImportGeneratedReportSignatureSuccess(t *testing.T) {
	st, db := newReportsTestStore(t)
	fx := newReportsTestFixture(t, st, db)
	q := report.NewQueue(st, fakeRenderSidecar(t), t.TempDir(), fx.root, t.TempDir(), 2, 4)
	mux := newReportsTestMux(t, st, q, fx.root)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)
	released := mustReleaseTestReport(t, mux, q, fx.engagement.ID, fx.profileID, &admin)

	rec := doUploadRequest(t, mux, "/reports/"+released.ID+"/signature", &admin,
		"signed.pdf", "application/pdf", []byte("%PDF-1.4 pretend signed bytes"),
		map[string]string{"provider": "ICP-Brasil / DocuSign", "signed_at": "2026-09-01T12:00:00Z", "reference": "ref-123"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("import status = %d, body = %s", rec.Code, rec.Body.String())
	}
	sig := decodeBody[generatedReportSignatureResponse](t, rec)
	if sig.GeneratedReportID != released.ID {
		t.Errorf("GeneratedReportID = %q, want %q", sig.GeneratedReportID, released.ID)
	}
	if sig.Provider != "ICP-Brasil / DocuSign" || sig.SignedAt != "2026-09-01T12:00:00Z" || sig.Reference != "ref-123" {
		t.Errorf("metadata = %+v, want it to round-trip verbatim", sig)
	}
	if sig.SHA256 == "" || (released.SHA256 != nil && sig.SHA256 == *released.SHA256) {
		t.Errorf("signature SHA256 = %q, want a real, distinct digest from the generated report's own %v",
			sig.SHA256, released.SHA256)
	}

	// GET /reports/{id}/signature and the generated report's own Signature field must agree.
	rec = doRequest(t, mux, http.MethodGet, "/reports/"+released.ID+"/signature", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("get signature status = %d, body = %s", rec.Code, rec.Body.String())
	}
	reread := decodeBody[generatedReportSignatureResponse](t, rec)
	if reread.SHA256 != sig.SHA256 {
		t.Errorf("reread signature SHA256 = %q, want %q", reread.SHA256, sig.SHA256)
	}

	rec = doRequest(t, mux, http.MethodGet, "/reports/"+released.ID, &admin, nil)
	got := decodeBody[generatedReportResponse](t, rec)
	if got.Signature == nil {
		t.Fatal("generatedReportResponse.Signature = nil, want the just-imported signature inline")
	}
	if got.Signature.SHA256 != sig.SHA256 {
		t.Errorf("inline Signature.SHA256 = %q, want %q", got.Signature.SHA256, sig.SHA256)
	}
}

func TestImportGeneratedReportSignatureRequiresAdmin(t *testing.T) {
	st, db := newReportsTestStore(t)
	fx := newReportsTestFixture(t, st, db)
	q := report.NewQueue(st, fakeRenderSidecar(t), t.TempDir(), fx.root, t.TempDir(), 2, 4)
	mux := newReportsTestMux(t, st, q, fx.root)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)
	released := mustReleaseTestReport(t, mux, q, fx.engagement.ID, fx.profileID, &admin)

	pentester := pentesterActor(memberOf(fx.engagement.ID))
	rec := doUploadRequest(t, mux, "/reports/"+released.ID+"/signature", &pentester,
		"signed.pdf", "application/pdf", []byte("signed bytes"),
		map[string]string{"provider": "provider", "signed_at": "2026-09-01T12:00:00Z"})
	if rec.Code != http.StatusForbidden {
		t.Errorf("status = %d, want 403 for a non-admin engagement member", rec.Code)
	}
}

func TestImportGeneratedReportSignatureRefusedWhenNotReleased(t *testing.T) {
	st, db := newReportsTestStore(t)
	fx := newReportsTestFixture(t, st, db)
	q := report.NewQueue(st, fakeRenderSidecar(t), t.TempDir(), fx.root, t.TempDir(), 2, 4)
	mux := newReportsTestMux(t, st, q, fx.root)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+fx.engagement.ID+"/reports", &admin,
		map[string]any{"profile_id": fx.profileID, "format": "pdf"})
	submitted := decodeBody[generatedReportResponse](t, rec)
	q.Close() // ready, but never released

	rec = doUploadRequest(t, mux, "/reports/"+submitted.ID+"/signature", &admin,
		"signed.pdf", "application/pdf", []byte("signed bytes"),
		map[string]string{"provider": "provider", "signed_at": "2026-09-01T12:00:00Z"})
	if rec.Code != http.StatusConflict {
		t.Errorf("status = %d, want 409 for a report that has not been released", rec.Code)
	}
}

func TestImportGeneratedReportSignatureValidatesBody(t *testing.T) {
	st, db := newReportsTestStore(t)
	fx := newReportsTestFixture(t, st, db)
	q := report.NewQueue(st, fakeRenderSidecar(t), t.TempDir(), fx.root, t.TempDir(), 2, 4)
	mux := newReportsTestMux(t, st, q, fx.root)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)
	released := mustReleaseTestReport(t, mux, q, fx.engagement.ID, fx.profileID, &admin)

	tests := []struct {
		name   string
		fields map[string]string
		file   []byte
	}{
		{"missing file", map[string]string{"provider": "p", "signed_at": "2026-09-01T12:00:00Z"}, nil},
		{"missing provider", map[string]string{"signed_at": "2026-09-01T12:00:00Z"}, []byte("bytes")},
		{"missing signed_at", map[string]string{"provider": "p"}, []byte("bytes")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := doUploadRequest(t, mux, "/reports/"+released.ID+"/signature", &admin,
				"signed.pdf", "application/pdf", tt.file, tt.fields)
			if rec.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
			}
		})
	}
}

func TestImportGeneratedReportSignatureRefusedWhenAlreadyImported(t *testing.T) {
	st, db := newReportsTestStore(t)
	fx := newReportsTestFixture(t, st, db)
	q := report.NewQueue(st, fakeRenderSidecar(t), t.TempDir(), fx.root, t.TempDir(), 2, 4)
	mux := newReportsTestMux(t, st, q, fx.root)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)
	released := mustReleaseTestReport(t, mux, q, fx.engagement.ID, fx.profileID, &admin)

	fields := map[string]string{"provider": "provider", "signed_at": "2026-09-01T12:00:00Z"}
	rec := doUploadRequest(t, mux, "/reports/"+released.ID+"/signature", &admin,
		"signed.pdf", "application/pdf", []byte("first signed copy"), fields)
	if rec.Code != http.StatusCreated {
		t.Fatalf("first import status = %d, body = %s", rec.Code, rec.Body.String())
	}

	rec = doUploadRequest(t, mux, "/reports/"+released.ID+"/signature", &admin,
		"signed.pdf", "application/pdf", []byte("second signed copy"), fields)
	if rec.Code != http.StatusConflict {
		t.Errorf("second import status = %d, want 409", rec.Code)
	}
}
