// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestInstallationSettingsGetReturnsTheSeededDefaults is the boot-time reachability proof: a fresh
// installation has no images and the migration's own default header side, before any admin has
// touched the settings.
func TestInstallationSettingsGetReturnsTheSeededDefaults(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodGet, "/installation-settings", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET status = %d, body = %s", rec.Code, rec.Body.String())
	}
	got := decodeBody[installationSettingsResponse](t, rec)
	if got.HasCoverImage || got.HasHeaderImage {
		t.Errorf("HasCoverImage/HasHeaderImage = %v/%v, want both false on a fresh installation", got.HasCoverImage, got.HasHeaderImage)
	}
	if got.HeaderImagePosition != "left" {
		t.Errorf("HeaderImagePosition = %q, want left", got.HeaderImagePosition)
	}
}

// TestCoverImageUploadDownloadDelete mirrors client_logo_test.go's own TestClientLogoUploadDownloadDelete
// round trip, for the installation's own cover image.
func TestCoverImageUploadDownloadDelete(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodGet, "/installation-settings/cover-image", &admin, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET before upload status = %d, want 404", rec.Code)
	}

	pngBytes := samplePNGBytes(t, 10, 8)
	rec = doLogoUploadRequest(t, mux, "/installation-settings/cover-image", &admin, "cover.txt", "text/plain", pngBytes)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT status = %d, body = %s", rec.Code, rec.Body.String())
	}
	updated := decodeBody[installationSettingsResponse](t, rec)
	if !updated.HasCoverImage {
		t.Fatal("has_cover_image = false right after a successful upload")
	}

	rec = doRequest(t, mux, http.MethodGet, "/installation-settings/cover-image", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "image/png" {
		t.Errorf("Content-Type = %q, want image/png (detected by magic bytes, not the .txt filename)", ct)
	}

	rec = doRequest(t, mux, http.MethodDelete, "/installation-settings/cover-image", &admin, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE status = %d", rec.Code)
	}
	rec = doRequest(t, mux, http.MethodGet, "/installation-settings/cover-image", &admin, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET after delete status = %d, want 404", rec.Code)
	}
}

// TestHeaderImageUploadDownloadDelete is the same round trip, for the header image, proving it is
// tracked completely independently of the cover image.
func TestHeaderImageUploadDownloadDelete(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	rec := doLogoUploadRequest(t, mux, "/installation-settings/cover-image", &admin, "cover.png", "image/png", samplePNGBytes(t, 4, 4))
	if rec.Code != http.StatusOK {
		t.Fatalf("cover upload status = %d", rec.Code)
	}

	rec = doLogoUploadRequest(t, mux, "/installation-settings/header-image", &admin, "header.png", "image/png", samplePNGBytes(t, 6, 3))
	if rec.Code != http.StatusOK {
		t.Fatalf("header upload status = %d, body = %s", rec.Code, rec.Body.String())
	}
	updated := decodeBody[installationSettingsResponse](t, rec)
	if !updated.HasCoverImage || !updated.HasHeaderImage {
		t.Fatalf("HasCoverImage/HasHeaderImage = %v/%v after header upload, want both true", updated.HasCoverImage, updated.HasHeaderImage)
	}

	rec = doRequest(t, mux, http.MethodDelete, "/installation-settings/header-image", &admin, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE header status = %d", rec.Code)
	}

	rec = doRequest(t, mux, http.MethodGet, "/installation-settings", &admin, nil)
	got := decodeBody[installationSettingsResponse](t, rec)
	if !got.HasCoverImage {
		t.Error("HasCoverImage = false after deleting only the header image, want it undisturbed")
	}
	if got.HasHeaderImage {
		t.Error("HasHeaderImage = true after DELETE, want false")
	}
}

// TestInstallationSettingsPatchUpdatesHeaderImagePosition proves the position toggle, and that an
// invalid value is refused with a 422 rather than an opaque database error.
func TestInstallationSettingsPatchUpdatesHeaderImagePosition(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodPatch, "/installation-settings", &admin, map[string]any{"header_image_position": "right"})
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH status = %d, body = %s", rec.Code, rec.Body.String())
	}
	got := decodeBody[installationSettingsResponse](t, rec)
	if got.HeaderImagePosition != "right" {
		t.Errorf("HeaderImagePosition = %q, want right", got.HeaderImagePosition)
	}

	rec = doRequest(t, mux, http.MethodPatch, "/installation-settings", &admin, map[string]any{"header_image_position": "center"})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("PATCH with an invalid position status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
}

// TestInstallationSettingsManagementForbiddenForPentester: every write route is admin only, the
// image uploads and the position PATCH alike -- this is installation-wide branding, not one
// pentester's call to make.
func TestInstallationSettingsManagementForbiddenForPentester(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	pentester := pentesterActor(nil)

	rec := doLogoUploadRequest(t, mux, "/installation-settings/cover-image", &pentester, "cover.png", "image/png", samplePNGBytes(t, 4, 4))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("PUT cover-image status = %d, want 403", rec.Code)
	}
	rec = doLogoUploadRequest(t, mux, "/installation-settings/header-image", &pentester, "header.png", "image/png", samplePNGBytes(t, 4, 4))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("PUT header-image status = %d, want 403", rec.Code)
	}
	rec = doRequest(t, mux, http.MethodPatch, "/installation-settings", &pentester, map[string]any{"header_image_position": "right"})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("PATCH status = %d, want 403", rec.Code)
	}
	rec = doRequest(t, mux, http.MethodDelete, "/installation-settings/cover-image", &pentester, nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("DELETE cover-image status = %d, want 403", rec.Code)
	}
}

// TestInstallationSettingsReadAllowedForPentester: reading the settings and either image follows
// GET /clients/{clientId}/logo's own reasoning -- display material for the report, not "gestão".
func TestInstallationSettingsReadAllowedForPentester(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()
	pentester := pentesterActor(nil)

	rec := doLogoUploadRequest(t, mux, "/installation-settings/cover-image", &admin, "cover.png", "image/png", samplePNGBytes(t, 4, 4))
	if rec.Code != http.StatusOK {
		t.Fatalf("upload status = %d", rec.Code)
	}

	rec = doRequest(t, mux, http.MethodGet, "/installation-settings", &pentester, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET settings status = %d, want 200", rec.Code)
	}
	rec = doRequest(t, mux, http.MethodGet, "/installation-settings/cover-image", &pentester, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET cover-image status = %d, want 200", rec.Code)
	}
}

// TestInstallationSettingsGetIncludesReportNarrativeDefaults is task 2b's own required proof: GET
// /installation-settings already carries all nine default_<field> fields (task 2a), empty on a
// fresh install -- the same seeded state TestReportNarrativeDefaultsEmptyOnFreshInstall already
// proves at the store layer, proven here at the response an admin's own settings screen reads.
func TestInstallationSettingsGetIncludesReportNarrativeDefaults(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	rec := doRequest(t, mux, http.MethodGet, "/installation-settings", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET status = %d, body = %s", rec.Code, rec.Body.String())
	}
	got := decodeBody[installationSettingsResponse](t, rec)
	fields := map[string]string{
		"default_report_opening_title":   got.DefaultReportOpeningTitle,
		"default_report_opening_text":    got.DefaultReportOpeningText,
		"default_confidentiality_text":   got.DefaultConfidentialityText,
		"default_scope_limitations_text": got.DefaultScopeLimitationsText,
		"default_test_type_notes":        got.DefaultTestTypeNotes,
		"default_objective_text":         got.DefaultObjectiveText,
		"default_legal_notes_text":       got.DefaultLegalNotesText,
		"default_contact_info_text":      got.DefaultContactInfoText,
		"default_conclusion_text":        got.DefaultConclusionText,
	}
	for name, v := range fields {
		if v != "" {
			t.Errorf("%s = %q, want empty on a fresh install", name, v)
		}
	}
}

// reportNarrativeDefaultsRequestBody is the PUT /installation-settings/report-defaults body every
// test below sends: all nine keys always present, matching reportNarrativeDefaultsBody's own full-
// replace semantics -- there is no "omit to leave untouched" in this route.
func reportNarrativeDefaultsRequestBody(
	title, openingText, confidentiality, scopeLimitations, testType, objective, legal, contact, conclusion string,
) map[string]any {
	return map[string]any{
		"default_report_opening_title":   title,
		"default_report_opening_text":    openingText,
		"default_confidentiality_text":   confidentiality,
		"default_scope_limitations_text": scopeLimitations,
		"default_test_type_notes":        testType,
		"default_objective_text":         objective,
		"default_legal_notes_text":       legal,
		"default_contact_info_text":      contact,
		"default_conclusion_text":        conclusion,
	}
}

// TestSetReportNarrativeDefaultsRoundTripsAndClearsOnEmpty is task 2b's own required proof: an
// admin's PUT writes all nine defaults and the GET that follows reflects them (round trip), and a
// second PUT resending the same body but with a subset of fields now empty clears exactly those
// fields -- the full-replace semantics reportNarrativeDefaultsBody's own doc comment describes,
// never a per-field patch that would need to distinguish "empty" from "not sent."
func TestSetReportNarrativeDefaultsRoundTripsAndClearsOnEmpty(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	body := reportNarrativeDefaultsRequestBody(
		"Web Application Penetration Test Report",
		"This report presents the results of the engagement.",
		"This document is confidential and intended solely for the client.",
		"Testing excluded any third-party payment processor.",
		"Grey-box testing performed with valid, low-privilege credentials.",
		"Identify and demonstrate exploitable vulnerabilities.",
		"Testing was authorized in writing ahead of any activity.",
		"Security Team <security@example.com>",
		"Overall security posture is adequate, with the noted exceptions.",
	)
	rec := doRequest(t, mux, http.MethodPut, "/installation-settings/report-defaults", &admin, body)
	if rec.Code != http.StatusOK {
		t.Fatalf("first PUT status = %d, body = %s", rec.Code, rec.Body.String())
	}
	updated := decodeBody[installationSettingsResponse](t, rec)
	if updated.DefaultReportOpeningTitle != body["default_report_opening_title"] {
		t.Errorf("DefaultReportOpeningTitle = %q, want %q",
			updated.DefaultReportOpeningTitle, body["default_report_opening_title"])
	}
	if updated.DefaultConclusionText != body["default_conclusion_text"] {
		t.Errorf("DefaultConclusionText = %q, want %q", updated.DefaultConclusionText, body["default_conclusion_text"])
	}

	rec = doRequest(t, mux, http.MethodGet, "/installation-settings", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET status = %d", rec.Code)
	}
	got := decodeBody[installationSettingsResponse](t, rec)
	if got.DefaultConfidentialityText != body["default_confidentiality_text"] {
		t.Errorf("GET after PUT: DefaultConfidentialityText = %q, want %q",
			got.DefaultConfidentialityText, body["default_confidentiality_text"])
	}
	if got.DefaultContactInfoText != body["default_contact_info_text"] {
		t.Errorf("GET after PUT: DefaultContactInfoText = %q, want %q",
			got.DefaultContactInfoText, body["default_contact_info_text"])
	}

	// Second PUT: confidentiality and contact info go empty, everything else resends its previous
	// value unchanged.
	clearBody := reportNarrativeDefaultsRequestBody(
		body["default_report_opening_title"].(string), body["default_report_opening_text"].(string),
		"", body["default_scope_limitations_text"].(string), body["default_test_type_notes"].(string),
		body["default_objective_text"].(string), body["default_legal_notes_text"].(string),
		"", body["default_conclusion_text"].(string),
	)
	rec = doRequest(t, mux, http.MethodPut, "/installation-settings/report-defaults", &admin, clearBody)
	if rec.Code != http.StatusOK {
		t.Fatalf("second PUT status = %d, body = %s", rec.Code, rec.Body.String())
	}
	cleared := decodeBody[installationSettingsResponse](t, rec)
	if cleared.DefaultConfidentialityText != "" {
		t.Errorf("DefaultConfidentialityText = %q, want empty after clearing it", cleared.DefaultConfidentialityText)
	}
	if cleared.DefaultContactInfoText != "" {
		t.Errorf("DefaultContactInfoText = %q, want empty after clearing it", cleared.DefaultContactInfoText)
	}
	if cleared.DefaultReportOpeningTitle != body["default_report_opening_title"] {
		t.Errorf("DefaultReportOpeningTitle = %q, want it undisturbed by clearing the other two fields",
			cleared.DefaultReportOpeningTitle)
	}
	if cleared.DefaultConclusionText != body["default_conclusion_text"] {
		t.Errorf("DefaultConclusionText = %q, want it undisturbed by clearing the other two fields",
			cleared.DefaultConclusionText)
	}
}

// TestSetReportNarrativeDefaultsForbiddenForPentester matches every other installation-wide write
// in this file: this is a route of its own, but the same AdminOnly() reasoning applies regardless.
func TestSetReportNarrativeDefaultsForbiddenForPentester(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	pentester := pentesterActor(nil)

	body := reportNarrativeDefaultsRequestBody("t", "a", "b", "c", "d", "e", "f", "g", "h")
	rec := doRequest(t, mux, http.MethodPut, "/installation-settings/report-defaults", &pentester, body)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("PUT report-defaults status = %d, want 403, body = %s", rec.Code, rec.Body.String())
	}
}

func TestCoverImageUploadRequiresFile(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()

	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	if err := w.Close(); err != nil {
		t.Fatalf("close multipart writer: %v", err)
	}
	req := httptest.NewRequest(http.MethodPut, "/installation-settings/cover-image", &buf)
	req.Header.Set("Content-Type", w.FormDataContentType())
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req.WithContext(WithActor(req.Context(), admin)))
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
}
