// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"context"
	"errors"
	"io"
	"mime"
	"net/http"

	"github.com/mentesan/peart/internal/content"
	"github.com/mentesan/peart/internal/crypto"
	"github.com/mentesan/peart/internal/evidence"
	"github.com/mentesan/peart/internal/store"
)

// maxMultipartOverhead is added to limits.MaxBytes when bounding the raw request body: multipart
// encoding adds boundary markers and per-part headers around the file's own bytes, and the "caption"
// field, on top of whatever the file itself weighs. It is not part of the file size limit itself --
// evidence.Ingest enforces that on the file part alone -- only slack for the envelope around it.
const maxMultipartOverhead = 64 << 10

// RegisterEvidenceRoutes registers task 5.10's four routes: list, upload, download and delete
// evidence, and set its annotation. Authenticated() for both roles: docs/prd.md lists "evidências"
// directly among what a pentester may do in an engagement it is linked to, the same grant finding,
// publish, retest and coverage routes already rely on.
//
// master and root are threaded through explicitly to every handler that touches a file or the
// engagement data key, rather than stored on *store.Store: internal/store/evidence.go's own doc
// comment explains why -- no function in that package holds key material or a filesystem root
// longer than a single call.
//
// PATCH /evidence/{evidenceId} (task EVIDENCE-CAPTION-EDIT) closes the one gap spec-diff -strict
// (Makefile's own spec target) flags: it was declared in api/openapi.yaml, with the interface
// already wired for it (web/js/api.js's updateEvidence), but never registered, so
// evidence-annotator.js's own caption field had nowhere to save to and was removed with a comment
// naming exactly this. GET /evidence/{evidenceId}/rendition (client-facing preview) was out of
// scope for the same "declared, not registered yet" reason until task 9.19: no publish path
// generated a rendition yet when this file was first written; GenerateRenditions
// (internal/store/rendition.go) exists now, so this route has something real to preview.
func RegisterEvidenceRoutes(
	r *Router, st *store.Store, master *crypto.MasterIdentity, root, renditionRoot string, limits evidence.Limits,
) {
	r.HandleFunc("GET /findings/{findingId}/evidence", Authenticated(), listEvidenceHandler(st))
	r.HandleFunc("POST /findings/{findingId}/evidence", Authenticated(), createEvidenceHandler(st, master, root, limits))
	r.HandleFunc("PATCH /evidence/{evidenceId}", Authenticated(), updateEvidenceHandler(st))
	r.HandleFunc("GET /evidence/{evidenceId}/content", Authenticated(), getEvidenceContentHandler(st, master, root))
	r.HandleFunc("GET /evidence/{evidenceId}/rendition", Authenticated(), getEvidenceRenditionHandler(st, renditionRoot))
	r.HandleFunc("DELETE /evidence/{evidenceId}", Authenticated(), deleteEvidenceHandler(st, root))
	r.HandleFunc("PUT /evidence/{evidenceId}/annotation", Authenticated(), setEvidenceAnnotationHandler(st, master, root))
}

// requireEvidenceScope resolves evidenceID to its owning engagement and confirms actor may see it --
// the same negation-by-default shape requireFinding and requireRetestScope apply to their own flat
// paths, for /evidence/{evidenceId}.
func requireEvidenceScope(ctx context.Context, st *store.Store, actor Actor, evidenceID string) (engagementID string, err error) {
	engagementID, err = st.EvidenceScope(ctx, evidenceID)
	if err != nil {
		return "", err
	}
	if !actor.CanSeeEngagement(ctx, engagementID) {
		return "", store.ErrNotFound
	}
	return engagementID, nil
}

// evidenceResponse is api/openapi.yaml's Evidence schema.
type evidenceResponse struct {
	ID               string          `json:"id"`
	FindingID        *string         `json:"finding_id"`
	RetestID         *string         `json:"retest_id"`
	Kind             string          `json:"kind"`
	MIME             string          `json:"mime"`
	OriginalFilename string          `json:"original_filename"`
	SizeBytes        int64           `json:"size_bytes"`
	SHA256           string          `json:"sha256"`
	Caption          string          `json:"caption"`
	Position         int             `json:"position"`
	HasAnnotation    bool            `json:"has_annotation"`
	RenditionStale   bool            `json:"rendition_stale"`
	Shapes           evidence.Shapes `json:"shapes"`
	CreatedAt        string          `json:"created_at"`
}

// newEvidenceResponse never lets Shapes marshal as JSON null: evidence.Shapes is a slice, and a nil
// one -- the ordinary state before SetEvidenceAnnotation is ever called -- would otherwise encode
// that way, when api/openapi.yaml's array schema means an empty list, the same reasoning
// newFindingResponse (finding.go) already applies to Mappings.
func newEvidenceResponse(e store.Evidence) evidenceResponse {
	shapes := e.Shapes
	if shapes == nil {
		shapes = evidence.Shapes{}
	}
	return evidenceResponse{
		ID: e.ID, FindingID: e.FindingID, RetestID: e.RetestID, Kind: string(e.Kind), MIME: e.MIME,
		OriginalFilename: e.OriginalFilename, SizeBytes: e.SizeBytes, SHA256: e.SHA256,
		Caption: e.Caption, Position: e.Position, HasAnnotation: e.HasAnnotation,
		RenditionStale: e.RenditionStale, Shapes: shapes, CreatedAt: e.CreatedAt,
	}
}

func listEvidenceHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, prob, ok := requireRole(r)
		if !ok {
			WriteProblem(w, prob)
			return
		}

		findingID := r.PathValue("findingId")
		f, err := requireFinding(r.Context(), st, actor, findingID)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		items, err := st.ListEvidence(r.Context(), f.EngagementID, findingID)
		if err != nil {
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}
		resp := make([]evidenceResponse, len(items))
		for i, e := range items {
			resp[i] = newEvidenceResponse(e)
		}
		writeJSON(w, http.StatusOK, resp)
	}
}

// evidenceIngestProblem maps an error from evidence.Ingest, or the request body's own size cap
// being exceeded, to the Problem api/openapi.yaml declares for it: PayloadTooLarge for anything
// size related (the declared or actual byte limit, or an oversized image canvas -- a
// decompression-bomb defense that is still fundamentally about size), UnsupportedMedia for a type
// the allowlist refuses, ValidationFailed for anything else Ingest reports.
func evidenceIngestProblem(err error) Problem {
	var maxBytesErr *http.MaxBytesError
	switch {
	case errors.As(err, &maxBytesErr),
		errors.Is(err, evidence.ErrTooLarge),
		errors.Is(err, evidence.ErrDimensionsTooLarge):
		return PayloadTooLarge("upload exceeds the configured size limit")
	case errors.Is(err, evidence.ErrUnsupportedType),
		errors.Is(err, evidence.ErrVideoNotSupported):
		return UnsupportedMedia("file type is not accepted")
	default:
		return ValidationFailed("invalid upload", nil)
	}
}

// createEvidenceHandler streams the request body through http.MaxBytesReader before ever parsing
// it as multipart, and streams each multipart part straight into evidence.Ingest without Go's own
// multipart form buffering to a temp file first: docs/security.md section 5 step 1's "limite de
// tamanho aplicado antes de ler o corpo" and this task's own instruction, applied literally rather
// than by reading a fully-buffered body and checking its length afterward.
func createEvidenceHandler(st *store.Store, master *crypto.MasterIdentity, root string, limits evidence.Limits) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, prob, ok := requireRole(r)
		if !ok {
			WriteProblem(w, prob)
			return
		}

		findingID := r.PathValue("findingId")
		f, err := requireFinding(r.Context(), st, actor, findingID)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		r.Body = http.MaxBytesReader(w, r.Body, limits.MaxBytes+maxMultipartOverhead)
		mr, err := r.MultipartReader()
		if err != nil {
			WriteProblem(w, ValidationFailed("invalid multipart body", nil))
			return
		}

		var ingested *evidence.Result
		var originalFilename, caption string
		for {
			part, err := mr.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				WriteProblem(w, evidenceIngestProblem(err))
				return
			}

			switch part.FormName() {
			case "file":
				originalFilename = part.FileName()
				result, err := evidence.Ingest(part, 0, limits)
				_ = part.Close()
				if err != nil {
					WriteProblem(w, evidenceIngestProblem(err))
					return
				}
				ingested = result
			case "caption":
				b, err := io.ReadAll(part)
				_ = part.Close()
				if err != nil {
					WriteProblem(w, evidenceIngestProblem(err))
					return
				}
				caption = string(b)
			default:
				_ = part.Close()
			}
		}

		if ingested == nil {
			WriteProblem(w, ValidationFailed("validation failed", []FieldError{
				{Field: "file", Code: "required", Message: "file is required"},
			}))
			return
		}

		userID := actor.UserID
		ev, err := st.CreateEvidence(r.Context(), f.EngagementID, findingID, ingested, originalFilename, caption, &userID, master, root)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		writeJSON(w, http.StatusCreated, newEvidenceResponse(ev))
	}
}

// evidencePatchBody is api/openapi.yaml's PATCH /evidence/{evidenceId} request body: both fields
// optional, so a caller can update either one alone -- sending only caption must never zero
// position, and vice versa.
type evidencePatchBody struct {
	Caption  *string `json:"caption"`
	Position *int    `json:"position"`
}

// updateEvidenceHandler reads the current row, applies whatever the request body actually carried
// on top of it, and writes the merged result -- the same "read current, merge the patch, call a
// full-column UPDATE" shape updateEngagementHandler (engagement.go) already uses, so
// store.UpdateEvidence never needs its own notion of "field absent from the request." caption goes
// through content.Validate, the same encoding-only check (valid UTF-8, no NUL byte, within the
// field size limit) every other content field in this codebase is meant to respect -- see that
// package's own doc comment for why hostile meaning is never itself a reason to refuse.
func updateEvidenceHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, prob, ok := requireRole(r)
		if !ok {
			WriteProblem(w, prob)
			return
		}

		evidenceID := r.PathValue("evidenceId")
		engagementID, err := requireEvidenceScope(r.Context(), st, actor, evidenceID)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		current, err := st.GetEvidence(r.Context(), engagementID, evidenceID)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		var body evidencePatchBody
		if err := decodeJSON(r, &body); err != nil {
			WriteProblem(w, ValidationFailed("invalid request body", nil))
			return
		}

		caption := current.Caption
		if body.Caption != nil {
			caption = *body.Caption
		}
		position := current.Position
		if body.Position != nil {
			position = *body.Position
		}

		var errs []FieldError
		if err := content.Validate(caption, 0); err != nil {
			errs = append(errs, FieldError{
				Field: "caption", Code: "invalid", Message: "caption must be valid UTF-8 text within the field size limit",
			})
		}
		if position < 0 {
			errs = append(errs, FieldError{Field: "position", Code: "invalid", Message: "position must not be negative"})
		}
		if len(errs) > 0 {
			WriteProblem(w, ValidationFailed("validation failed", errs))
			return
		}

		updated, err := st.UpdateEvidence(r.Context(), engagementID, evidenceID, caption, position)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		writeJSON(w, http.StatusOK, newEvidenceResponse(updated))
	}
}

// getEvidenceContentHandler serves the original file, always as an attachment: docs/security.md
// section 5's "todo arquivo é servido... com Content-Disposition: attachment,
// X-Content-Type-Options: nosniff, Content-Security-Policy: sandbox e tipo MIME fixo, derivado da
// detecção feita no ingest e nunca de dado do cliente." OriginalFilename, user-supplied content
// this codebase stores raw per invariant 3, is escaped here, at the one output context that matters
// for it: mime.FormatMediaType quotes and encodes it safely into the header value, the same
// discipline every other output context in this codebase applies at the point of use, not on the
// way in.
func getEvidenceContentHandler(st *store.Store, master *crypto.MasterIdentity, root string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, prob, ok := requireRole(r)
		if !ok {
			WriteProblem(w, prob)
			return
		}

		evidenceID := r.PathValue("evidenceId")
		engagementID, err := requireEvidenceScope(r.Context(), st, actor, evidenceID)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		// Resolved before a single header is set, which is the whole shape of this handler: the
		// row, the engagement identity and the open file are all failures that can still become a
		// clean Problem, and none of them can once the response has started. A file that is not on
		// disk used to arrive here as 200 with an empty body and an attachment header, which no
		// client could tell from a truncated download.
		content, err := st.OpenEvidenceContent(r.Context(), engagementID, evidenceID, master, root)
		if err != nil {
			// Decided here and not in storeErrorProblem: the translator is shared by every handler,
			// and a missing stored file means something to this route that it does not mean to the
			// annotation route next door, which answers a server error for the same fact because
			// nothing it was asked to do can be done without that file.
			if errors.Is(err, store.ErrEvidenceFileMissing) {
				WriteProblem(w, StoredFileMissing("the stored file for this evidence is not on disk"))
				return
			}
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		defer func() { _ = content.Close() }()
		ev := content.Evidence

		h := w.Header()
		h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": ev.OriginalFilename}))
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Content-Security-Policy", "sandbox")
		h.Set("Content-Type", ev.MIME)

		// Headers, and likely the first bytes of the body, are committed to the wire the moment
		// Stream's first Write call reaches w: a decryption failure discovered partway
		// through cannot be turned into a clean Problem response at that point, the same limitation
		// Recover's own doc comment (middleware.go) already documents for a panic after a response
		// has started. It is still logged, via InternalError, so the failure is not silent server-side.
		// This is the one failure the split above cannot reach, and it stays documented because it
		// stays true.
		if err := content.Stream(w); err != nil {
			InternalError(r.Context(), err)
		}
	}
}

// getEvidenceRenditionHandler serves the client-facing rendition, api/openapi.yaml's own preview
// route: what a pentester needs to check before publishing is exactly what the portal will later
// hand the client, not the original. store.ErrNotFound maps to 404 through storeErrorProblem the
// same way it already does for "no such evidence," per GetEvidenceRenditionContent's own doc
// comment: this route cannot distinguish that from "not rendered yet." No crypto.MasterIdentity,
// unlike getEvidenceContentHandler: a rendition is written unencrypted by GenerateRenditions, for
// the same reason the portal itself can read one directly.
func getEvidenceRenditionHandler(st *store.Store, renditionRoot string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, prob, ok := requireRole(r)
		if !ok {
			WriteProblem(w, prob)
			return
		}

		evidenceID := r.PathValue("evidenceId")
		engagementID, err := requireEvidenceScope(r.Context(), st, actor, evidenceID)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		_, data, err := st.GetEvidenceRenditionContent(r.Context(), engagementID, evidenceID, renditionRoot)
		if err != nil {
			// The same word as the content route for the same fact about the disk. A rendition row
			// that does not exist at all stays ErrNotFound and keeps answering not-found: "never
			// rendered yet" and "rendered and then lost" are different, and only the second is what
			// the term above is for.
			if errors.Is(err, store.ErrRenditionFileMissing) {
				WriteProblem(w, StoredFileMissing("the stored file for this rendition is not on disk"))
				return
			}
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		h := w.Header()
		h.Set("Content-Type", "application/octet-stream")
		h.Set("X-Content-Type-Options", "nosniff")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
	}
}

func deleteEvidenceHandler(st *store.Store, root string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, prob, ok := requireRole(r)
		if !ok {
			WriteProblem(w, prob)
			return
		}

		evidenceID := r.PathValue("evidenceId")
		engagementID, err := requireEvidenceScope(r.Context(), st, actor, evidenceID)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		if err := st.DeleteEvidence(r.Context(), engagementID, evidenceID, root); err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// annotationRequestBody is PUT .../annotation's request body. evidence.Shapes decodes directly:
// evidence.Shape's own json tags already mirror api/openapi.yaml's AnnotationShape field for field
// (see that type's doc comment), so no separate DTO exists here to drift out of sync with it.
type annotationRequestBody struct {
	Shapes evidence.Shapes `json:"shapes"`
}

func setEvidenceAnnotationHandler(st *store.Store, master *crypto.MasterIdentity, root string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, prob, ok := requireRole(r)
		if !ok {
			WriteProblem(w, prob)
			return
		}

		evidenceID := r.PathValue("evidenceId")
		engagementID, err := requireEvidenceScope(r.Context(), st, actor, evidenceID)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		var body annotationRequestBody
		if err := decodeJSON(r, &body); err != nil {
			WriteProblem(w, ValidationFailed("invalid request body", nil))
			return
		}

		userID := actor.UserID
		updated, err := st.SetEvidenceAnnotation(r.Context(), engagementID, evidenceID, body.Shapes, &userID, master, root)
		if err != nil {
			// err.Error() here would be SetEvidenceAnnotation's own wrap chain ("store: set
			// annotation of evidence <id> in engagement <id>: ..."), an internal-detail leak
			// CLAUDE.md invariant 18 forbids -- a hand-written message per case, the same shape
			// every other entry in storeErrorProblem already uses, is what stays safe.
			switch {
			case errors.Is(err, store.ErrAnnotationRequiresImage):
				WriteProblem(w, ValidationFailed("validation failed", []FieldError{
					{Field: "evidenceId", Code: "not_image", Message: "only image evidence can be annotated"},
				}))
				return
			case errors.Is(err, evidence.ErrInvalidShape):
				WriteProblem(w, ValidationFailed("validation failed", []FieldError{
					{Field: "shapes", Code: "invalid", Message: "one or more annotation shapes are invalid"},
				}))
				return
			}
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		writeJSON(w, http.StatusOK, newEvidenceResponse(updated))
	}
}
