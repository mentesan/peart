// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"strings"
	"testing"

	"github.com/mentesan/peart/internal/content"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/evidence"
	"github.com/mentesan/peart/internal/store"
)

// TestEvidenceResponseShapesNeverNull is the mapping this task's addition is about: a nil
// store.Evidence.Shapes -- the ordinary state before SetEvidenceAnnotation is ever called -- must
// serialize as an empty JSON array, matching api/openapi.yaml's array schema, never JSON null.
func TestEvidenceResponseShapesNeverNull(t *testing.T) {
	resp := newEvidenceResponse(store.Evidence{ID: "ev-1", Kind: evidence.KindImage, MIME: "image/png"})
	raw, err := json.Marshal(resp)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	shapes, ok := decoded["shapes"].([]any)
	if !ok {
		t.Fatalf(`"shapes" = %v (%T), want a JSON array, not null`, decoded["shapes"], decoded["shapes"])
	}
	if len(shapes) != 0 {
		t.Errorf("shapes = %v, want empty", shapes)
	}
}

func samplePNGBytes(t *testing.T, width, height int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x), G: uint8(y), B: 128, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode sample png: %v", err)
	}
	return buf.Bytes()
}

// doUploadRequest builds a multipart request by hand, rather than through
// multipart.Writer.CreateFormFile, specifically so the test can set fileContentType and
// fileFilename to whatever it wants, independent of the actual bytes: CreateFormFile always writes
// a fixed "application/octet-stream" part Content-Type, which would not let
// TestEvidenceUploadFollowsMagicBytesNotClientClaims make the part's declared type disagree with
// its content in the first place.
func doUploadRequest(t *testing.T, mux *http.ServeMux, path string, actor *Actor, fileFilename, fileContentType string, fileBytes []byte, fields map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)

	if fileBytes != nil {
		header := make(textproto.MIMEHeader)
		header.Set("Content-Disposition", fmt.Sprintf(`form-data; name="file"; filename=%q`, fileFilename))
		header.Set("Content-Type", fileContentType)
		part, err := w.CreatePart(header)
		if err != nil {
			t.Fatalf("CreatePart: %v", err)
		}
		if _, err := part.Write(fileBytes); err != nil {
			t.Fatalf("write file part: %v", err)
		}
	}
	for k, v := range fields {
		if err := w.WriteField(k, v); err != nil {
			t.Fatalf("WriteField(%s): %v", k, err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatalf("close multipart writer: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, path, &buf)
	req.Header.Set("Content-Type", w.FormDataContentType())
	ctx := req.Context()
	if actor != nil {
		ctx = WithActor(ctx, *actor)
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req.WithContext(ctx))
	return rec
}

// TestEvidenceUploadFollowsMagicBytesNotClientClaims is the test this task names directly: a file
// whose extension and declared Content-Type both lie about its content -- named "evidence.txt",
// declared "text/plain", but actually a valid PNG -- must still be classified, stored and reencoded
// as an image, because docs/security.md section 5 step 2 says the extension and Content-Type are
// consulted for nothing but display metadata.
func TestEvidenceUploadFollowsMagicBytesNotClientClaims(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)
	f := mustCreateTestFinding(t, st, e.ID, a.ID)

	pngBytes := samplePNGBytes(t, 10, 8)
	rec := doUploadRequest(t, mux, "/findings/"+f.ID+"/evidence", &admin,
		"evidence.txt", "text/plain", pngBytes, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	created := decodeBody[evidenceResponse](t, rec)
	if created.Kind != string(evidence.KindImage) {
		t.Errorf("Kind = %q, want image: classification must follow magic bytes, not the .txt extension", created.Kind)
	}
	if created.MIME != "image/png" {
		t.Errorf("MIME = %q, want image/png: the client declared text/plain, magic bytes say otherwise", created.MIME)
	}
	if created.OriginalFilename != "evidence.txt" {
		t.Errorf("OriginalFilename = %q, want evidence.txt: the lying name is still kept as display metadata", created.OriginalFilename)
	}
}

func TestEvidenceUploadRejectsUnsupportedType(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)
	f := mustCreateTestFinding(t, st, e.ID, a.ID)

	garbage := []byte{0x00, 0x01, 0x02, 0x03, 0xFF, 0xFE, 0x80, 0x81}
	rec := doUploadRequest(t, mux, "/findings/"+f.ID+"/evidence", &admin, "mystery.bin", "application/octet-stream", garbage, nil)
	if rec.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("status = %d, want 415, body = %s", rec.Code, rec.Body.String())
	}
}

func TestEvidenceUploadRequiresFile(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)
	f := mustCreateTestFinding(t, st, e.ID, a.ID)

	rec := doUploadRequest(t, mux, "/findings/"+f.ID+"/evidence", &admin, "", "", nil, map[string]string{"caption": "no file here"})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
}

func TestEvidenceUploadTooLarge(t *testing.T) {
	st := newTestStore(t)
	r := NewRouter()
	RegisterEngagementRoutes(r, st, t.TempDir(), t.TempDir(), t.TempDir())
	RegisterFindingRoutes(r, st, t.TempDir())
	RegisterEvidenceRoutes(r, st, mustGenerateMaster(t), t.TempDir(), t.TempDir(),
		evidence.Limits{MaxBytes: 16, MaxPixels: 1000})
	mux, err := r.Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)
	f := mustCreateTestFinding(t, st, e.ID, a.ID)

	rec := doUploadRequest(t, mux, "/findings/"+f.ID+"/evidence", &admin, "big.png", "image/png", samplePNGBytes(t, 50, 50), nil)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413, body = %s", rec.Code, rec.Body.String())
	}
}

func TestEvidenceUploadUnknownMemberGetsNotFoundNotForbidden(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	f := mustCreateTestFinding(t, st, e.ID, a.ID)
	nonMember := pentesterActor(memberOf("some-other-engagement-id"))

	rec := doUploadRequest(t, mux, "/findings/"+f.ID+"/evidence", &nonMember, "a.png", "image/png", samplePNGBytes(t, 4, 4), nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

// ---------------------------------------------------------------------------------------------
// List, download, delete
// ---------------------------------------------------------------------------------------------

func TestEvidenceListDownloadDeleteRoundTrip(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)
	f := mustCreateTestFinding(t, st, e.ID, a.ID)

	rec := doUploadRequest(t, mux, "/findings/"+f.ID+"/evidence", &admin, "screenshot.png", "image/png", samplePNGBytes(t, 12, 9), map[string]string{"caption": "the vulnerable page"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("upload status = %d, body = %s", rec.Code, rec.Body.String())
	}
	created := decodeBody[evidenceResponse](t, rec)
	if created.Caption != "the vulnerable page" {
		t.Errorf("Caption = %q, want %q", created.Caption, "the vulnerable page")
	}

	rec = doRequest(t, mux, http.MethodGet, "/findings/"+f.ID+"/evidence", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("list status = %d", rec.Code)
	}
	list := decodeBody[[]evidenceResponse](t, rec)
	if len(list) != 1 || list[0].ID != created.ID {
		t.Fatalf("list = %+v, want [%s]", list, created.ID)
	}

	rec = doRequest(t, mux, http.MethodGet, "/evidence/"+created.ID+"/content", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("download status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q, want nosniff", got)
	}
	// The portal's rendition delivery has the same assertion in its own test, and this is the other
	// half: the internal surface serves the original bytes, so a viewer that interpreted them would
	// run in the engagement's own origin rather than the client's.
	if got := rec.Header().Get("Content-Security-Policy"); got != "sandbox" {
		t.Errorf("Content-Security-Policy = %q, want sandbox", got)
	}
	if got := rec.Header().Get("Content-Type"); got != "image/png" {
		t.Errorf("Content-Type = %q, want image/png (detected at ingest, not application/octet-stream)", got)
	}
	disposition := rec.Header().Get("Content-Disposition")
	if disposition == "" || !bytes.Contains([]byte(disposition), []byte("attachment")) {
		t.Errorf("Content-Disposition = %q, want an attachment disposition", disposition)
	}
	if !bytes.Contains([]byte(disposition), []byte("screenshot.png")) {
		t.Errorf("Content-Disposition = %q, want it to name screenshot.png", disposition)
	}
	if rec.Body.Len() == 0 {
		t.Error("downloaded body is empty")
	}

	rec = doRequest(t, mux, http.MethodDelete, "/evidence/"+created.ID, &admin, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete status = %d", rec.Code)
	}
	rec = doRequest(t, mux, http.MethodGet, "/evidence/"+created.ID+"/content", &admin, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("download after delete status = %d, want 404", rec.Code)
	}
}

// TestEvidenceDownloadEscapesFilenameInHeader proves a filename containing a double quote -- which
// would break a naively formatted Content-Disposition header, and could inject an unintended
// parameter into it -- is safely encoded by mime.FormatMediaType rather than concatenated raw.
func TestEvidenceDownloadEscapesFilenameInHeader(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)
	f := mustCreateTestFinding(t, st, e.ID, a.ID)

	rec := doUploadRequest(t, mux, "/findings/"+f.ID+"/evidence", &admin, `evil".png`, "image/png", samplePNGBytes(t, 4, 4), nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("upload status = %d, body = %s", rec.Code, rec.Body.String())
	}
	created := decodeBody[evidenceResponse](t, rec)

	rec = doRequest(t, mux, http.MethodGet, "/evidence/"+created.ID+"/content", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("download status = %d", rec.Code)
	}
	_, params, err := mime.ParseMediaType(rec.Header().Get("Content-Disposition"))
	if err != nil {
		t.Fatalf("Content-Disposition %q does not parse as a valid media type: %v", rec.Header().Get("Content-Disposition"), err)
	}
	if params["filename"] != `evil".png` {
		t.Errorf("filename param = %q, want %q", params["filename"], `evil".png`)
	}
}

func TestEvidenceRoutesNonMemberGetsNotFoundNotForbidden(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)
	f := mustCreateTestFinding(t, st, e.ID, a.ID)
	rec := doUploadRequest(t, mux, "/findings/"+f.ID+"/evidence", &admin, "a.png", "image/png", samplePNGBytes(t, 4, 4), nil)
	created := decodeBody[evidenceResponse](t, rec)

	nonMember := pentesterActor(memberOf("some-other-engagement-id"))
	if rec := doRequest(t, mux, http.MethodGet, "/findings/"+f.ID+"/evidence", &nonMember, nil); rec.Code != http.StatusNotFound {
		t.Errorf("list status = %d, want 404", rec.Code)
	}
	if rec := doRequest(t, mux, http.MethodGet, "/evidence/"+created.ID+"/content", &nonMember, nil); rec.Code != http.StatusNotFound {
		t.Errorf("download status = %d, want 404", rec.Code)
	}
	if rec := doRequest(t, mux, http.MethodDelete, "/evidence/"+created.ID, &nonMember, nil); rec.Code != http.StatusNotFound {
		t.Errorf("delete status = %d, want 404", rec.Code)
	}
	if rec := doRequest(t, mux, http.MethodPut, "/evidence/"+created.ID+"/annotation", &nonMember, annotationRequestBody{}); rec.Code != http.StatusNotFound {
		t.Errorf("annotation status = %d, want 404", rec.Code)
	}
	patchBody := evidencePatchBody{Caption: strPtr("hijacked")}
	rec = doRequest(t, mux, http.MethodPatch, "/evidence/"+created.ID, &nonMember, patchBody)
	if rec.Code != http.StatusNotFound {
		t.Errorf("update status = %d, want 404", rec.Code)
	}
}

// ---------------------------------------------------------------------------------------------
// Update (caption/position, task EVIDENCE-CAPTION-EDIT)
// ---------------------------------------------------------------------------------------------

// TestEvidenceUpdateCaptionOnlyLeavesPositionUntouched moves position away from its upload-time
// default of 0 first: a caption-only patch that silently reset position to 0 would otherwise be
// indistinguishable from one that correctly leaves it alone, since 0 is where every fresh upload
// already starts.
func TestEvidenceUpdateCaptionOnlyLeavesPositionUntouched(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)
	f := mustCreateTestFinding(t, st, e.ID, a.ID)
	rec := doUploadRequest(t, mux, "/findings/"+f.ID+"/evidence", &admin, "a.png", "image/png", samplePNGBytes(t, 4, 4), nil)
	created := decodeBody[evidenceResponse](t, rec)

	rec = doRequest(t, mux, http.MethodPatch, "/evidence/"+created.ID, &admin, evidencePatchBody{Position: intPtr(7)})
	if rec.Code != http.StatusOK {
		t.Fatalf("set-up position patch status = %d, body = %s", rec.Code, rec.Body.String())
	}

	rec = doRequest(t, mux, http.MethodPatch, "/evidence/"+created.ID, &admin, evidencePatchBody{
		Caption: strPtr("the vulnerable page"),
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	updated := decodeBody[evidenceResponse](t, rec)
	if updated.Caption != "the vulnerable page" {
		t.Errorf("Caption = %q, want %q", updated.Caption, "the vulnerable page")
	}
	if updated.Position != 7 {
		t.Errorf("Position = %d, want it unchanged at 7 (caption-only patch)", updated.Position)
	}
}

func TestEvidenceUpdatePositionOnlyLeavesCaptionUntouched(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)
	f := mustCreateTestFinding(t, st, e.ID, a.ID)
	rec := doUploadRequest(t, mux, "/findings/"+f.ID+"/evidence", &admin, "a.png", "image/png", samplePNGBytes(t, 4, 4),
		map[string]string{"caption": "the vulnerable page"})
	created := decodeBody[evidenceResponse](t, rec)

	rec = doRequest(t, mux, http.MethodPatch, "/evidence/"+created.ID, &admin, evidencePatchBody{
		Position: intPtr(5),
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	updated := decodeBody[evidenceResponse](t, rec)
	if updated.Position != 5 {
		t.Errorf("Position = %d, want 5", updated.Position)
	}
	if updated.Caption != "the vulnerable page" {
		t.Errorf("Caption = %q, want it unchanged at %q (position-only patch)", updated.Caption, "the vulnerable page")
	}
}

func TestEvidenceUpdateBothFieldsTogether(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)
	f := mustCreateTestFinding(t, st, e.ID, a.ID)
	rec := doUploadRequest(t, mux, "/findings/"+f.ID+"/evidence", &admin, "a.png", "image/png", samplePNGBytes(t, 4, 4), nil)
	created := decodeBody[evidenceResponse](t, rec)

	rec = doRequest(t, mux, http.MethodPatch, "/evidence/"+created.ID, &admin, evidencePatchBody{
		Caption: strPtr("both fields"), Position: intPtr(2),
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	updated := decodeBody[evidenceResponse](t, rec)
	if updated.Caption != "both fields" || updated.Position != 2 {
		t.Errorf("updated = %+v, want Caption=%q Position=2", updated, "both fields")
	}
}

// TestEvidenceUpdateRejectsNegativePosition proves the 422 half of api/openapi.yaml's own contract:
// position is declared an integer, but a negative one has no meaning as a display order.
func TestEvidenceUpdateRejectsNegativePosition(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)
	f := mustCreateTestFinding(t, st, e.ID, a.ID)
	rec := doUploadRequest(t, mux, "/findings/"+f.ID+"/evidence", &admin, "a.png", "image/png", samplePNGBytes(t, 4, 4), nil)
	created := decodeBody[evidenceResponse](t, rec)

	rec = doRequest(t, mux, http.MethodPatch, "/evidence/"+created.ID, &admin, evidencePatchBody{Position: intPtr(-1)})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
	problem := decodeBody[Problem](t, rec)
	if len(problem.Errors) != 1 || problem.Errors[0].Field != "position" {
		t.Fatalf("problem.errors = %+v, want one entry naming position", problem.Errors)
	}
}

// TestEvidenceUpdateRejectsOverlongCaption proves the same 422 contract for caption:
// content.Validate refuses anything above content.DefaultMaxFieldBytes, the field size limit every
// content field in this codebase shares. Invalid UTF-8, content.Validate's other refusal ground, has
// no JSON-body equivalent to test here: encoding/json.Marshal already sanitizes invalid UTF-8 bytes
// in a Go string into the replacement character before the request body is ever built, and a raw
// invalid byte sequence embedded straight into JSON text would fail JSON decoding itself (a 400
// invalid-body response, never reaching content.Validate at all) -- so the size limit is the one
// content.Validate refusal an HTTP JSON caller can actually trigger.
func TestEvidenceUpdateRejectsOverlongCaption(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)
	f := mustCreateTestFinding(t, st, e.ID, a.ID)
	rec := doUploadRequest(t, mux, "/findings/"+f.ID+"/evidence", &admin, "a.png", "image/png", samplePNGBytes(t, 4, 4), nil)
	created := decodeBody[evidenceResponse](t, rec)

	overlong := strings.Repeat("x", content.DefaultMaxFieldBytes+1)
	rec = doRequest(t, mux, http.MethodPatch, "/evidence/"+created.ID, &admin, evidencePatchBody{Caption: &overlong})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
	problem := decodeBody[Problem](t, rec)
	if len(problem.Errors) != 1 || problem.Errors[0].Field != "caption" {
		t.Fatalf("problem.errors = %+v, want one entry naming caption", problem.Errors)
	}
}

func TestEvidenceUpdateUnknownIDReturnsNotFound(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	rec := doRequest(t, mux, http.MethodPatch, "/evidence/does-not-exist", &admin, evidencePatchBody{Caption: strPtr("x")})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404, body = %s", rec.Code, rec.Body.String())
	}
}

// ---------------------------------------------------------------------------------------------
// Annotation
// ---------------------------------------------------------------------------------------------

func TestEvidenceAnnotationRoundTrip(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)
	f := mustCreateTestFinding(t, st, e.ID, a.ID)
	rec := doUploadRequest(t, mux, "/findings/"+f.ID+"/evidence", &admin, "a.png", "image/png", samplePNGBytes(t, 20, 15), nil)
	created := decodeBody[evidenceResponse](t, rec)
	if created.HasAnnotation {
		t.Fatal("HasAnnotation = true before any annotation was set")
	}

	rec = doRequest(t, mux, http.MethodPut, "/evidence/"+created.ID+"/annotation", &admin, annotationRequestBody{
		Shapes: evidence.Shapes{{Type: evidence.ShapeRedaction, X: 0, Y: 0, Width: 10, Height: 10}},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	updated := decodeBody[evidenceResponse](t, rec)
	if !updated.HasAnnotation {
		t.Error("HasAnnotation = false after setting a redaction shape")
	}
}

func TestEvidenceAnnotationRejectsShapeOutsideImageBounds(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)
	f := mustCreateTestFinding(t, st, e.ID, a.ID)
	rec := doUploadRequest(t, mux, "/findings/"+f.ID+"/evidence", &admin, "a.png", "image/png", samplePNGBytes(t, 20, 15), nil)
	created := decodeBody[evidenceResponse](t, rec)

	rec = doRequest(t, mux, http.MethodPut, "/evidence/"+created.ID+"/annotation", &admin, annotationRequestBody{
		Shapes: evidence.Shapes{{Type: evidence.ShapeRect, X: 0, Y: 0, Width: 9999, Height: 9999}},
	})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
	// Reported directly (the sibling publish leak, same class of bug): this used to carry
	// SetEvidenceAnnotation's own wrap chain verbatim ("store: set annotation of evidence <id> in
	// engagement <id>: ..."), leaking both ids (CLAUDE.md invariant 18).
	problem := decodeBody[Problem](t, rec)
	if strings.Contains(problem.Detail, "store:") || strings.Contains(problem.Detail, created.ID) || strings.Contains(problem.Detail, e.ID) {
		t.Errorf("problem.detail = %q, leaks internal wrapping or an id", problem.Detail)
	}
	for _, fe := range problem.Errors {
		if strings.Contains(fe.Message, "store:") || strings.Contains(fe.Message, created.ID) || strings.Contains(fe.Message, e.ID) {
			t.Errorf("problem.errors field %q message = %q, leaks internal wrapping or an id", fe.Field, fe.Message)
		}
	}
}

func TestEvidenceAnnotationRequiresImageKind(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)
	f := mustCreateTestFinding(t, st, e.ID, a.ID)
	rec := doUploadRequest(t, mux, "/findings/"+f.ID+"/evidence", &admin, "log.txt", "text/plain", []byte("plain text evidence"), nil)
	created := decodeBody[evidenceResponse](t, rec)

	rec = doRequest(t, mux, http.MethodPut, "/evidence/"+created.ID+"/annotation", &admin, annotationRequestBody{
		Shapes: evidence.Shapes{{Type: evidence.ShapeText, X: 0, Y: 0, Text: "note"}},
	})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}
	problem := decodeBody[Problem](t, rec)
	if strings.Contains(problem.Detail, "store:") || strings.Contains(problem.Detail, created.ID) || strings.Contains(problem.Detail, e.ID) {
		t.Errorf("problem.detail = %q, leaks internal wrapping or an id", problem.Detail)
	}
	for _, fe := range problem.Errors {
		if strings.Contains(fe.Message, "store:") || strings.Contains(fe.Message, created.ID) || strings.Contains(fe.Message, e.ID) {
			t.Errorf("problem.errors field %q message = %q, leaks internal wrapping or an id", fe.Field, fe.Message)
		}
	}
}

// ---------------------------------------------------------------------------------------------
// Rendition (task 9.19)
// ---------------------------------------------------------------------------------------------

func TestGetEvidenceRenditionOverHTTP(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+e.ID+"/findings", &admin, completeFindingBody(a.ID))
	created := decodeBody[findingResponse](t, rec)

	rec = doUploadRequest(t, mux, "/findings/"+created.ID+"/evidence", &admin,
		"screenshot.png", "image/png", samplePNGBytes(t, 12, 9), nil)
	uploaded := decodeBody[evidenceResponse](t, rec)

	rec = doRequest(t, mux, http.MethodPost, "/findings/"+created.ID+"/publish", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("publish status = %d, body = %s", rec.Code, rec.Body.String())
	}

	rec = doRequest(t, mux, http.MethodGet, "/evidence/"+uploaded.ID+"/rendition", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Error("X-Content-Type-Options is not nosniff")
	}
	if rec.Body.Len() == 0 {
		t.Error("rendition body is empty, want the rendered bytes")
	}
}

func TestGetEvidenceRenditionNotFoundBeforePublish(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)
	f := mustCreateTestFinding(t, st, e.ID, a.ID)

	rec := doUploadRequest(t, mux, "/findings/"+f.ID+"/evidence", &admin,
		"screenshot.png", "image/png", samplePNGBytes(t, 12, 9), nil)
	uploaded := decodeBody[evidenceResponse](t, rec)

	rec = doRequest(t, mux, http.MethodGet, "/evidence/"+uploaded.ID+"/rendition", &admin, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (never published, no rendition yet), body = %s", rec.Code, rec.Body.String())
	}
}

func TestGetEvidenceRenditionNonMemberGetsNotFoundNotForbidden(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+e.ID+"/findings", &admin, completeFindingBody(a.ID))
	created := decodeBody[findingResponse](t, rec)
	rec = doUploadRequest(t, mux, "/findings/"+created.ID+"/evidence", &admin,
		"screenshot.png", "image/png", samplePNGBytes(t, 12, 9), nil)
	uploaded := decodeBody[evidenceResponse](t, rec)
	doRequest(t, mux, http.MethodPost, "/findings/"+created.ID+"/publish", &admin, nil)

	nonMember := pentesterActor(memberOf("some-other-engagement-id"))
	rec = doRequest(t, mux, http.MethodGet, "/evidence/"+uploaded.ID+"/rendition", &nonMember, nil)
	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", rec.Code)
	}
}
