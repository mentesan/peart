// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"io"
	"net/http"

	"github.com/mentesan/peart/internal/evidence"
	"github.com/mentesan/peart/internal/store"
)

// RegisterClientLogoRoutes registers task 5.12's client logo routes. root is threaded through
// explicitly rather than stored on *store.Store, the same reasoning RegisterEvidenceRoutes' doc
// comment gives for evidence's own root and master.
//
// Unlike evidence, a logo carries no crypto.MasterIdentity: internal/store/engagement.go's
// SetClientLogo doc comment explains why the file is written plaintext -- a Client sits above
// engagements, each with its own key, and the logo is not confidential pentest material, it is
// exactly what the report cover shows the client.
func RegisterClientLogoRoutes(r *Router, st *store.Store, root string, limits evidence.Limits) {
	r.HandleFunc("PUT /clients/{clientId}/logo", AdminOnly(), uploadClientLogoHandler(st, root, limits))
	r.HandleFunc("GET /clients/{clientId}/logo", Authenticated(), downloadClientLogoHandler(st, root))
	r.HandleFunc("DELETE /clients/{clientId}/logo", AdminOnly(), deleteClientLogoHandler(st, root))
}

// uploadClientLogoHandler streams the request body through http.MaxBytesReader before parsing it
// as multipart, the same discipline createEvidenceHandler (evidence.go) applies and for the same
// reason: docs/security.md section 5 step 1 requires the size limit to be enforced before the body
// is read, not after.
func uploadClientLogoHandler(st *store.Store, root string, limits evidence.Limits) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, prob, ok := requireRole(r); !ok {
			WriteProblem(w, prob)
			return
		}

		clientID := r.PathValue("clientId")
		if _, err := st.GetClient(r.Context(), clientID); err != nil {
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
		for {
			part, err := mr.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				WriteProblem(w, evidenceIngestProblem(err))
				return
			}
			if part.FormName() != "file" {
				_ = part.Close()
				continue
			}
			result, err := evidence.Ingest(part, 0, limits)
			_ = part.Close()
			if err != nil {
				WriteProblem(w, evidenceIngestProblem(err))
				return
			}
			ingested = result
		}

		if ingested == nil {
			WriteProblem(w, ValidationFailed("validation failed", []FieldError{
				{Field: "file", Code: "required", Message: "file is required"},
			}))
			return
		}

		updated, err := st.SetClientLogo(r.Context(), clientID, ingested, root)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		writeJSON(w, http.StatusOK, newClientResponse(updated))
	}
}

// downloadClientLogoHandler serves the stored logo. Unlike getEvidenceContentHandler it does not
// set Content-Disposition: attachment: api/openapi.yaml's own header list for this route names only
// X-Content-Type-Options, because the interface displays a logo inline (the report cover, the
// client list), it does not offer it as a file to save.
func downloadClientLogoHandler(st *store.Store, root string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, prob, ok := requireRole(r); !ok {
			WriteProblem(w, prob)
			return
		}

		clientID := r.PathValue("clientId")
		data, mime, err := st.ReadClientLogo(r.Context(), clientID, root)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Content-Type", mime)
		// G705 false positive: mime came from ReadClientLogo, which reads it back exactly as
		// evidence.Ingest recorded it at upload time -- hardcoded "image/png" after Ingest
		// re-encodes every uploaded image, magic-byte classified, never a client-supplied
		// Content-Type or filename extension. X-Content-Type-Options: nosniff above is the second
		// layer, in case that ever stops being true.
		_, _ = w.Write(data) //nolint:gosec
	}
}

func deleteClientLogoHandler(st *store.Store, root string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, prob, ok := requireRole(r); !ok {
			WriteProblem(w, prob)
			return
		}

		clientID := r.PathValue("clientId")
		if _, err := st.DeleteClientLogo(r.Context(), clientID, root); err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}
