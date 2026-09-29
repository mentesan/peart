// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"io"
	"net/http"

	"github.com/mentesan/peart/internal/store"
)

// maxSignedReportBytes bounds the externally-signed artefact an admin uploads (task
// REPORT-SIGNED-IMPORT item 3): generous headroom over a real PDF report carrying many embedded
// screenshots, still bounded -- docs/security.md section 5 step 1's "limite de tamanho aplicado
// antes de ler o corpo," applied the same way importFrameworkHandler and ingestImagePart already
// apply their own limits before ever reading a request body.
const maxSignedReportBytes = 100 << 20 // 100 MiB

// maxSignatureFieldBytes bounds each of the three metadata form fields (provider, signed_at,
// reference): short, human-typed strings, never anything close to this, but a caller sending
// megabytes into one of them must not be able to hold this handler's memory hostage while
// maxSignedReportBytes is reserved for the one part that actually needs it.
const maxSignatureFieldBytes = 4 << 10

// RegisterGeneratedReportSignatureRoutes registers task REPORT-SIGNED-IMPORT item 3's own route:
// importing the artefact an admin got back from an external signing provider (ICP-Brasil, eIDAS,
// ...) for a milestone (a generated_report) already released through PEART. AdminOnly, unlike every
// other route in reports.go: generating and releasing a report is part of the ordinary engagement
// membership grant, but attaching a legally-signed document to PEART's own record of that release is
// deliberately narrower, the same "engagement management is admin only" reasoning
// RegisterEngagementImageRoutes' own doc comment gives for a cover image.
//
// GET is Authenticated(), not AdminOnly(): reading whether a report has a signed artefact (and its
// metadata) is the same "achados... nos engajamentos aos quais está vinculado" grant every other
// engagement-scoped read in this file already carries, and generatedReportResponse's own Signature
// field (reports.go) already exposes the same data inline, so this route exists for a caller that
// wants it on its own, not as the only way to reach it.
func RegisterGeneratedReportSignatureRoutes(r *Router, st *store.Store, root string) {
	r.HandleFunc("POST /reports/{reportId}/signature", AdminOnly(), importGeneratedReportSignatureHandler(st, root))
	r.HandleFunc("GET /reports/{reportId}/signature", Authenticated(), getGeneratedReportSignatureHandler(st))
}

// generatedReportSignatureResponse is api/openapi.yaml's GeneratedReportSignature schema.
type generatedReportSignatureResponse struct {
	ID                string  `json:"id"`
	GeneratedReportID string  `json:"generated_report_id"`
	SHA256            string  `json:"sha256"`
	SizeBytes         int64   `json:"size_bytes"`
	Provider          string  `json:"provider"`
	SignedAt          string  `json:"signed_at"`
	Reference         string  `json:"reference"`
	ImportedBy        *string `json:"imported_by"`
	ImportedAt        string  `json:"imported_at"`
}

func newGeneratedReportSignatureResponse(sig store.GeneratedReportSignature) generatedReportSignatureResponse {
	return generatedReportSignatureResponse{
		ID: sig.ID, GeneratedReportID: sig.GeneratedReportID, SHA256: sig.SHA256, SizeBytes: sig.SizeBytes,
		Provider: sig.Provider, SignedAt: sig.SignedAt, Reference: sig.Reference,
		ImportedBy: sig.ImportedBy, ImportedAt: sig.ImportedAt,
	}
}

// importGeneratedReportSignatureHandler reads a multipart body carrying one file part ("file", the
// signed artefact's raw bytes -- never parsed, recoded or executed, the same "blob opaco" rule the
// ticket names, since recoding a signed PDF would break its own signature) and three text parts
// ("provider", "signed_at" required; "reference" optional), the same shape ingestImagePart already
// reads for an image upload, except the file part's bytes are stored exactly as received instead of
// being run through evidence.Ingest's own re-encoding -- there is no equivalent step for an opaque
// signed document, and running one would defeat the whole point of importing it.
func importGeneratedReportSignatureHandler(st *store.Store, root string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, prob, ok := requireRole(r)
		if !ok {
			WriteProblem(w, prob)
			return
		}
		reportID := r.PathValue("reportId")
		engagementID, err := requireReportScope(r.Context(), st, actor, reportID)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		file, provider, signedAt, reference, multipartProb := readSignatureMultipart(w, r)
		if multipartProb != nil {
			WriteProblem(w, *multipartProb)
			return
		}

		userID := actor.UserID
		sig, err := st.ImportGeneratedReportSignature(
			r.Context(), engagementID, reportID, file, provider, signedAt, reference, &userID, root)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		writeJSON(w, http.StatusCreated, newGeneratedReportSignatureResponse(sig))
	}
}

// readSignatureMultipart parses the request body, bounded before any of it is read (maxSignedReport-
// Bytes for the file part, plus a small allowance for the surrounding multipart framing and the
// three metadata fields). Returns a ValidationFailed Problem naming every missing required field at
// once, the same "collect every FieldError, not just the first" shape submitReportHandler's own
// validation already follows.
func readSignatureMultipart(
	w http.ResponseWriter, r *http.Request,
) (file []byte, provider, signedAt, reference string, prob *Problem) {
	r.Body = http.MaxBytesReader(w, r.Body, maxSignedReportBytes+maxMultipartOverhead)
	mr, err := r.MultipartReader()
	if err != nil {
		p := ValidationFailed("invalid multipart body", nil)
		return nil, "", "", "", &p
	}

	var haveFile bool
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			p := ValidationFailed("request body too large or unreadable", nil)
			return nil, "", "", "", &p
		}
		switch part.FormName() {
		case "file":
			data, err := io.ReadAll(part)
			_ = part.Close()
			if err != nil {
				p := ValidationFailed("request body too large or unreadable", nil)
				return nil, "", "", "", &p
			}
			file, haveFile = data, true
		case "provider":
			data, _ := io.ReadAll(io.LimitReader(part, maxSignatureFieldBytes))
			_ = part.Close()
			provider = string(data)
		case "signed_at":
			data, _ := io.ReadAll(io.LimitReader(part, maxSignatureFieldBytes))
			_ = part.Close()
			signedAt = string(data)
		case "reference":
			data, _ := io.ReadAll(io.LimitReader(part, maxSignatureFieldBytes))
			_ = part.Close()
			reference = string(data)
		default:
			_ = part.Close()
		}
	}

	var fields []FieldError
	if !haveFile || len(file) == 0 {
		fields = append(fields, FieldError{Field: "file", Code: "required", Message: "file is required"})
	}
	if provider == "" {
		fields = append(fields, FieldError{Field: "provider", Code: "required", Message: "provider is required"})
	}
	if signedAt == "" {
		fields = append(fields, FieldError{Field: "signed_at", Code: "required", Message: "signed_at is required"})
	}
	if len(fields) > 0 {
		p := ValidationFailed("validation failed", fields)
		return nil, "", "", "", &p
	}
	return file, provider, signedAt, reference, nil
}

func getGeneratedReportSignatureHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, prob, ok := requireRole(r)
		if !ok {
			WriteProblem(w, prob)
			return
		}
		reportID := r.PathValue("reportId")
		engagementID, err := requireReportScope(r.Context(), st, actor, reportID)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		sig, err := st.GetGeneratedReportSignature(r.Context(), engagementID, reportID)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		writeJSON(w, http.StatusOK, newGeneratedReportSignatureResponse(sig))
	}
}
