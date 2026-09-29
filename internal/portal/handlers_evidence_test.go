// SPDX-License-Identifier: AGPL-3.0-only

package portal

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGetRenditionRequiresSession(t *testing.T) {
	h := newPortalTestHarness(t)
	rec := doRequest(t, h.mux, httptest.NewRequest(http.MethodGet, "/evidence/does-not-matter", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

func TestGetRenditionServesBytesWithAttachmentHeaders(t *testing.T) {
	h := newPortalTestHarness(t)
	fx := h.newFixture(t, "acme")
	f := mustCreatePublishedFinding(t, h.st, fx.engagement.ID, fx.asset.ID, nil)
	data := []byte("fake png bytes")
	insertRawRenditionFile(t, h.db, h.renditionRoot, "rendition-1", fx.engagement.ID, &f.ID, nil, data, "image/png", "none")

	rec := doRequest(t, h.mux, authedRequest(http.MethodGet, "/evidence/rendition-1", fx.cookie))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if rec.Body.String() != string(data) {
		t.Errorf("body = %q, want %q", rec.Body.String(), data)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "image/png" {
		t.Errorf("Content-Type = %q, want image/png", ct)
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Error("X-Content-Type-Options is not nosniff")
	}
	if !strings.Contains(rec.Header().Get("Content-Disposition"), "attachment") {
		t.Errorf("Content-Disposition = %q, want attachment", rec.Header().Get("Content-Disposition"))
	}
	if rec.Header().Get("Content-Security-Policy") != "sandbox" {
		t.Errorf("Content-Security-Policy = %q, want sandbox", rec.Header().Get("Content-Security-Policy"))
	}
}

func TestGetRenditionNotFoundForOtherClient(t *testing.T) {
	h := newPortalTestHarness(t)
	fxA := h.newFixture(t, "acme")
	fxB := h.newFixture(t, "beta")
	fB := mustCreatePublishedFinding(t, h.st, fxB.engagement.ID, fxB.asset.ID, nil)
	insertRawRenditionFile(t, h.db, h.renditionRoot, "rendition-b", fxB.engagement.ID, &fB.ID, nil, []byte("x"), "image/png", "none")

	rec := doRequest(t, h.mux, authedRequest(http.MethodGet, "/evidence/rendition-b", fxA.cookie))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("client A reading client B's rendition: status = %d, want 404", rec.Code)
	}
}

func TestGetReportDownloadRequiresSession(t *testing.T) {
	h := newPortalTestHarness(t)
	rec := doRequest(t, h.mux, httptest.NewRequest(http.MethodGet, "/reports/does-not-matter/download", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", rec.Code)
	}
}

func TestGetReportDownloadServesReleasedReportBytes(t *testing.T) {
	h := newPortalTestHarness(t)
	fx := h.newFixture(t, "acme")
	insertRawReportFile(t, h.db, h.reportRoot, "report-1", fx.engagement.ID, []byte("pdf bytes"), true, "none")

	rec := doRequest(t, h.mux, authedRequest(http.MethodGet, "/reports/report-1/download", fx.cookie))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if rec.Body.String() != "pdf bytes" {
		t.Errorf("body = %q, want pdf bytes", rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/octet-stream" {
		t.Errorf("Content-Type = %q, want application/octet-stream", ct)
	}
}

func TestGetReportDownloadNotFoundWhenUnreleased(t *testing.T) {
	h := newPortalTestHarness(t)
	fx := h.newFixture(t, "acme")
	insertRawReportFile(t, h.db, h.reportRoot, "report-unreleased", fx.engagement.ID, []byte("pdf bytes"), false, "none")

	rec := doRequest(t, h.mux, authedRequest(http.MethodGet, "/reports/report-unreleased/download", fx.cookie))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 for an unreleased report", rec.Code)
	}
}
