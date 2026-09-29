// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"net/http"
	"testing"
)

// TestEngagementCoverImageUploadDownloadDelete mirrors client_logo_test.go's own
// TestClientLogoUploadDownloadDelete round trip, for an engagement's own cover-image override.
func TestEngagementCoverImageUploadDownloadDelete(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()
	e := mustCreateTestEngagement(t, st)

	rec := doRequest(t, mux, http.MethodGet, "/engagements/"+e.ID+"/cover-image", &admin, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET before upload status = %d, want 404", rec.Code)
	}

	rec = doLogoUploadRequest(t, mux, "/engagements/"+e.ID+"/cover-image", &admin, "cover.txt", "text/plain", samplePNGBytes(t, 10, 8))
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT status = %d, body = %s", rec.Code, rec.Body.String())
	}
	updated := decodeBody[engagementResponse](t, rec)
	if !updated.HasCoverImage {
		t.Fatal("has_cover_image = false right after a successful upload")
	}

	rec = doRequest(t, mux, http.MethodGet, "/engagements/"+e.ID, &admin, nil)
	got := decodeBody[engagementResponse](t, rec)
	if !got.HasCoverImage {
		t.Fatal("GET /engagements/{id} has_cover_image = false after upload")
	}

	rec = doRequest(t, mux, http.MethodGet, "/engagements/"+e.ID+"/cover-image", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "image/png" {
		t.Errorf("Content-Type = %q, want image/png (detected by magic bytes)", ct)
	}

	rec = doRequest(t, mux, http.MethodDelete, "/engagements/"+e.ID+"/cover-image", &admin, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE status = %d", rec.Code)
	}
	rec = doRequest(t, mux, http.MethodGet, "/engagements/"+e.ID+"/cover-image", &admin, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET after delete status = %d, want 404", rec.Code)
	}
}

// TestEngagementHeaderImagePositionAcceptsExplicitNull proves the whole point of this route's own
// nullable body: an explicit JSON null clears the override back to "inherit," distinguished from
// the field simply never having been set.
func TestEngagementHeaderImagePositionAcceptsExplicitNull(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()
	e := mustCreateTestEngagement(t, st)

	rec := doRequest(t, mux, http.MethodPatch, "/engagements/"+e.ID+"/header-image-position", &admin,
		map[string]any{"header_image_position": "right"})
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH status = %d, body = %s", rec.Code, rec.Body.String())
	}
	got := decodeBody[engagementResponse](t, rec)
	if got.HeaderImagePosition == nil || *got.HeaderImagePosition != "right" {
		t.Fatalf("HeaderImagePosition = %v, want right", got.HeaderImagePosition)
	}

	rec = doRequest(t, mux, http.MethodPatch, "/engagements/"+e.ID+"/header-image-position", &admin,
		map[string]any{"header_image_position": nil})
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH (null) status = %d, body = %s", rec.Code, rec.Body.String())
	}
	got = decodeBody[engagementResponse](t, rec)
	if got.HeaderImagePosition != nil {
		t.Errorf("HeaderImagePosition = %v after explicit null, want nil (inherit)", got.HeaderImagePosition)
	}

	rec = doRequest(t, mux, http.MethodPatch, "/engagements/"+e.ID+"/header-image-position", &admin,
		map[string]any{"header_image_position": "center"})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("PATCH with an invalid position status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
}

// TestEngagementImageManagementForbiddenForPentester: engagement management is admin only, the
// image uploads and the position PATCH alike -- RegisterEngagementRoutes' own reasoning for every
// other engagement-scoped write.
func TestEngagementImageManagementForbiddenForPentester(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	pentester := pentesterActor(memberOf(e.ID))

	rec := doLogoUploadRequest(t, mux, "/engagements/"+e.ID+"/cover-image", &pentester, "cover.png", "image/png", samplePNGBytes(t, 4, 4))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("PUT cover-image status = %d, want 403", rec.Code)
	}
	rec = doRequest(t, mux, http.MethodPatch, "/engagements/"+e.ID+"/header-image-position", &pentester,
		map[string]any{"header_image_position": "right"})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("PATCH status = %d, want 403", rec.Code)
	}
}

// TestEngagementImageReadFollowsEngagementScope: a pentester who is a member sees it, one who is
// not gets the same 404 a nonexistent engagement would -- requireEngagement's own negation-by-
// default guarantee (docs/security.md section 3.4), applied here exactly like every other
// engagement-scoped GET.
func TestEngagementImageReadFollowsEngagementScope(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := adminActor()
	e := mustCreateTestEngagement(t, st)

	rec := doLogoUploadRequest(t, mux, "/engagements/"+e.ID+"/cover-image", &admin, "cover.png", "image/png", samplePNGBytes(t, 4, 4))
	if rec.Code != http.StatusOK {
		t.Fatalf("upload status = %d", rec.Code)
	}

	member := pentesterActor(memberOf(e.ID))
	rec = doRequest(t, mux, http.MethodGet, "/engagements/"+e.ID+"/cover-image", &member, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("member GET status = %d, want 200", rec.Code)
	}

	nonMember := pentesterActor(memberOf("some-other-engagement"))
	rec = doRequest(t, mux, http.MethodGet, "/engagements/"+e.ID+"/cover-image", &nonMember, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("non-member GET status = %d, want 404 (not 403: membership is invisible, not just forbidden)", rec.Code)
	}
}
