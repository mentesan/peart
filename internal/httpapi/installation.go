package httpapi

import (
	"io"
	"net/http"

	"github.com/mentesan/peart/internal/evidence"
	"github.com/mentesan/peart/internal/store"
)

// RegisterInstallationSettingsRoutes registers the consultancy's own report-branding routes: a
// cover image, a header image, and which side the header image renders on
// (internal/store/installation.go's own InstallationSettings, migrations/0013). Reading the
// settings or either image is Authenticated(): any pentester composing a report benefits from
// seeing the installation's own current branding, the same "read is not gestão" reasoning
// RegisterEngagementRoutes' own doc comment gives for a client. Every write is AdminOnly(): this is
// installation-wide, shown on every engagement's report cover unless overridden, not one pentester's
// call to make alone.
func RegisterInstallationSettingsRoutes(r *Router, st *store.Store, root string, limits evidence.Limits) {
	r.HandleFunc("GET /installation-settings", Authenticated(), getInstallationSettingsHandler(st))
	r.HandleFunc("PATCH /installation-settings", AdminOnly(), updateInstallationSettingsHandler(st))

	r.HandleFunc("PUT /installation-settings/cover-image", AdminOnly(), uploadCoverImageHandler(st, root, limits))
	r.HandleFunc("GET /installation-settings/cover-image", Authenticated(), downloadCoverImageHandler(st, root))
	r.HandleFunc("DELETE /installation-settings/cover-image", AdminOnly(), deleteCoverImageHandler(st, root))

	r.HandleFunc("PUT /installation-settings/header-image", AdminOnly(), uploadHeaderImageHandler(st, root, limits))
	r.HandleFunc("GET /installation-settings/header-image", Authenticated(), downloadHeaderImageHandler(st, root))
	r.HandleFunc("DELETE /installation-settings/header-image", AdminOnly(), deleteHeaderImageHandler(st, root))
}

// installationSettingsResponse is api/openapi.yaml's InstallationSettings schema. HasCoverImage and
// HasHeaderImage report only whether an image is stored, the same reasoning clientResponse's own
// HasLogo already established: the bytes themselves are served, not embedded, by the dedicated
// GET .../cover-image and .../header-image routes.
type installationSettingsResponse struct {
	HasCoverImage       bool   `json:"has_cover_image"`
	HasHeaderImage      bool   `json:"has_header_image"`
	HeaderImagePosition string `json:"header_image_position"`
	UpdatedAt           string `json:"updated_at"`
}

func newInstallationSettingsResponse(s store.InstallationSettings) installationSettingsResponse {
	return installationSettingsResponse{
		HasCoverImage: s.CoverImagePath != nil, HasHeaderImage: s.HeaderImagePath != nil,
		HeaderImagePosition: s.HeaderImagePosition, UpdatedAt: s.UpdatedAt,
	}
}

func getInstallationSettingsHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, prob, ok := requireRole(r); !ok {
			WriteProblem(w, prob)
			return
		}

		settings, err := st.GetInstallationSettings(r.Context())
		if err != nil {
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}
		writeJSON(w, http.StatusOK, newInstallationSettingsResponse(settings))
	}
}

// installationSettingsPatchBody is api/openapi.yaml's InstallationSettingsPatch: header_image_
// position is the only field this route can change, everything else about InstallationSettings
// changes through the dedicated image upload/delete routes instead.
type installationSettingsPatchBody struct {
	HeaderImagePosition string `json:"header_image_position"`
}

func updateInstallationSettingsHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, prob, ok := requireRole(r); !ok {
			WriteProblem(w, prob)
			return
		}

		var body installationSettingsPatchBody
		if err := decodeJSON(r, &body); err != nil {
			WriteProblem(w, ValidationFailed("invalid request body", nil))
			return
		}

		settings, err := st.SetHeaderImagePosition(r.Context(), body.HeaderImagePosition)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		writeJSON(w, http.StatusOK, newInstallationSettingsResponse(settings))
	}
}

// uploadCoverImageHandler streams the request body through http.MaxBytesReader before parsing it as
// multipart, the same discipline uploadClientLogoHandler applies and for the same reason:
// docs/security.md section 5 step 1 requires the size limit to be enforced before the body is read,
// not after.
func uploadCoverImageHandler(st *store.Store, root string, limits evidence.Limits) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, prob, ok := requireRole(r); !ok {
			WriteProblem(w, prob)
			return
		}

		ingested, prob := ingestImagePart(w, r, limits)
		if prob != nil {
			WriteProblem(w, *prob)
			return
		}

		updated, err := st.SetCoverImage(r.Context(), ingested, root)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		writeJSON(w, http.StatusOK, newInstallationSettingsResponse(updated))
	}
}

func downloadCoverImageHandler(st *store.Store, root string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, prob, ok := requireRole(r); !ok {
			WriteProblem(w, prob)
			return
		}

		data, mime, err := st.ReadCoverImage(r.Context(), root)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Content-Type", mime)
		_, _ = w.Write(data)
	}
}

func deleteCoverImageHandler(st *store.Store, root string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, prob, ok := requireRole(r); !ok {
			WriteProblem(w, prob)
			return
		}

		if _, err := st.DeleteCoverImage(r.Context(), root); err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func uploadHeaderImageHandler(st *store.Store, root string, limits evidence.Limits) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, prob, ok := requireRole(r); !ok {
			WriteProblem(w, prob)
			return
		}

		ingested, prob := ingestImagePart(w, r, limits)
		if prob != nil {
			WriteProblem(w, *prob)
			return
		}

		updated, err := st.SetHeaderImage(r.Context(), ingested, root)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		writeJSON(w, http.StatusOK, newInstallationSettingsResponse(updated))
	}
}

func downloadHeaderImageHandler(st *store.Store, root string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, prob, ok := requireRole(r); !ok {
			WriteProblem(w, prob)
			return
		}

		data, mime, err := st.ReadHeaderImage(r.Context(), root)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Content-Type", mime)
		_, _ = w.Write(data)
	}
}

func deleteHeaderImageHandler(st *store.Store, root string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, prob, ok := requireRole(r); !ok {
			WriteProblem(w, prob)
			return
		}

		if _, err := st.DeleteHeaderImage(r.Context(), root); err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// ingestImagePart is the multipart-parse-and-Ingest sequence uploadCoverImageHandler and
// uploadHeaderImageHandler both need, factored out once the same six lines started appearing twice
// verbatim: unlike uploadClientLogoHandler and uploadUserAvatarHandler (each the only upload route
// in its own file), this file has two image uploads of its own to keep in step with each other.
func ingestImagePart(w http.ResponseWriter, r *http.Request, limits evidence.Limits) (*evidence.Result, *Problem) {
	r.Body = http.MaxBytesReader(w, r.Body, limits.MaxBytes+maxMultipartOverhead)
	mr, err := r.MultipartReader()
	if err != nil {
		prob := ValidationFailed("invalid multipart body", nil)
		return nil, &prob
	}

	var ingested *evidence.Result
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			prob := evidenceIngestProblem(err)
			return nil, &prob
		}
		if part.FormName() != "file" {
			_ = part.Close()
			continue
		}
		result, err := evidence.Ingest(part, 0, limits)
		_ = part.Close()
		if err != nil {
			prob := evidenceIngestProblem(err)
			return nil, &prob
		}
		ingested = result
	}

	if ingested == nil {
		prob := ValidationFailed("validation failed", []FieldError{
			{Field: "file", Code: "required", Message: "file is required"},
		})
		return nil, &prob
	}
	return ingested, nil
}
