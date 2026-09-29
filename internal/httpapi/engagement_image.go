// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"net/http"

	"github.com/mentesan/peart/internal/evidence"
	"github.com/mentesan/peart/internal/store"
)

// RegisterEngagementImageRoutes registers an engagement's own cover/header image override
// (internal/store/engagement.go, migrations/0014): each independently overrides the installation's
// own default (RegisterInstallationSettingsRoutes) for this one engagement's report, null meaning
// inherit. Reading follows requireEngagement's own scope check -- a pentester sees this only for an
// engagement they are a member of, an admin sees every engagement's -- the same authorization every
// other engagement-scoped GET in this file already carries. Every write is AdminOnly(), the same
// "engagement management is admin only" reasoning RegisterEngagementRoutes' own doc comment gives
// for an asset.
//
// root is the same cfg.InstallationRoot RegisterInstallationSettingsRoutes writes under, not a
// dedicated root of its own: unlike LogoRoot/AvatarRoot's own "never share a directory by accident"
// split (config.go), an engagement's cover/header override and the installation's own default are
// the exact same kind of data -- unencrypted branding, ULID-named, no evidence or report semantics
// to keep separate -- so this is a deliberate choice, not an accident, and every filename is a
// fresh ULID regardless of which owner it belongs to, collision-free either way.
func RegisterEngagementImageRoutes(r *Router, st *store.Store, root string, limits evidence.Limits) {
	r.HandleFunc("PUT /engagements/{engagementId}/cover-image", AdminOnly(), uploadEngagementCoverImageHandler(st, root, limits))
	r.HandleFunc("GET /engagements/{engagementId}/cover-image", Authenticated(), downloadEngagementCoverImageHandler(st, root))
	r.HandleFunc("DELETE /engagements/{engagementId}/cover-image", AdminOnly(), deleteEngagementCoverImageHandler(st, root))

	r.HandleFunc("PUT /engagements/{engagementId}/header-image", AdminOnly(), uploadEngagementHeaderImageHandler(st, root, limits))
	r.HandleFunc("GET /engagements/{engagementId}/header-image", Authenticated(), downloadEngagementHeaderImageHandler(st, root))
	r.HandleFunc("DELETE /engagements/{engagementId}/header-image", AdminOnly(), deleteEngagementHeaderImageHandler(st, root))

	r.HandleFunc("PATCH /engagements/{engagementId}/header-image-position", AdminOnly(), updateEngagementHeaderImagePositionHandler(st))
}

func uploadEngagementCoverImageHandler(st *store.Store, root string, limits evidence.Limits) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, prob, ok := requireRole(r)
		if !ok {
			WriteProblem(w, prob)
			return
		}
		engagementID := r.PathValue("engagementId")
		if _, err := requireEngagement(r.Context(), st, actor, engagementID); err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		ingested, ingestProb := ingestImagePart(w, r, limits)
		if ingestProb != nil {
			WriteProblem(w, *ingestProb)
			return
		}

		updated, err := st.SetEngagementCoverImage(r.Context(), engagementID, ingested, root)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		writeJSON(w, http.StatusOK, newEngagementResponse(updated))
	}
}

func downloadEngagementCoverImageHandler(st *store.Store, root string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, prob, ok := requireRole(r)
		if !ok {
			WriteProblem(w, prob)
			return
		}
		engagementID := r.PathValue("engagementId")
		if _, err := requireEngagement(r.Context(), st, actor, engagementID); err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		data, mimeType, err := st.ReadEngagementCoverImage(r.Context(), engagementID, root)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Content-Type", mimeType)
		// G705 false positive: mimeType is server-determined by evidence.Ingest's own magic-byte
		// classification and re-encoding at upload time (see client_logo.go's own downloadClient-
		// LogoHandler for the same pattern spelled out), never a client-supplied Content-Type or
		// filename extension. X-Content-Type-Options: nosniff above is the second layer.
		_, _ = w.Write(data) //nolint:gosec
	}
}

func deleteEngagementCoverImageHandler(st *store.Store, root string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, prob, ok := requireRole(r)
		if !ok {
			WriteProblem(w, prob)
			return
		}
		engagementID := r.PathValue("engagementId")
		if _, err := requireEngagement(r.Context(), st, actor, engagementID); err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		if _, err := st.DeleteEngagementCoverImage(r.Context(), engagementID, root); err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func uploadEngagementHeaderImageHandler(st *store.Store, root string, limits evidence.Limits) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, prob, ok := requireRole(r)
		if !ok {
			WriteProblem(w, prob)
			return
		}
		engagementID := r.PathValue("engagementId")
		if _, err := requireEngagement(r.Context(), st, actor, engagementID); err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		ingested, ingestProb := ingestImagePart(w, r, limits)
		if ingestProb != nil {
			WriteProblem(w, *ingestProb)
			return
		}

		updated, err := st.SetEngagementHeaderImage(r.Context(), engagementID, ingested, root)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		writeJSON(w, http.StatusOK, newEngagementResponse(updated))
	}
}

func downloadEngagementHeaderImageHandler(st *store.Store, root string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, prob, ok := requireRole(r)
		if !ok {
			WriteProblem(w, prob)
			return
		}
		engagementID := r.PathValue("engagementId")
		if _, err := requireEngagement(r.Context(), st, actor, engagementID); err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		data, mimeType, err := st.ReadEngagementHeaderImage(r.Context(), engagementID, root)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Content-Type", mimeType)
		// G705 false positive: mimeType is server-determined by evidence.Ingest's own magic-byte
		// classification and re-encoding at upload time (see client_logo.go's own downloadClient-
		// LogoHandler for the same pattern spelled out), never a client-supplied Content-Type or
		// filename extension. X-Content-Type-Options: nosniff above is the second layer.
		_, _ = w.Write(data) //nolint:gosec
	}
}

func deleteEngagementHeaderImageHandler(st *store.Store, root string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, prob, ok := requireRole(r)
		if !ok {
			WriteProblem(w, prob)
			return
		}
		engagementID := r.PathValue("engagementId")
		if _, err := requireEngagement(r.Context(), st, actor, engagementID); err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		if _, err := st.DeleteEngagementHeaderImage(r.Context(), engagementID, root); err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// engagementHeaderImagePositionBody is api/openapi.yaml's EngagementHeaderImagePositionInput: the
// whole body is this one nullable field, so unlike engagementPatch (many fields, where a pointer
// cannot tell "absent" from "explicit null" -- see that type's own doc comment) there is no
// ambiguity here. A caller of this route always means to set the position to exactly what the body
// says, null included: null is "inherit the installation's own side."
type engagementHeaderImagePositionBody struct {
	HeaderImagePosition *string `json:"header_image_position"`
}

func updateEngagementHeaderImagePositionHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, prob, ok := requireRole(r)
		if !ok {
			WriteProblem(w, prob)
			return
		}
		engagementID := r.PathValue("engagementId")
		if _, err := requireEngagement(r.Context(), st, actor, engagementID); err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		var body engagementHeaderImagePositionBody
		if err := decodeJSON(r, &body); err != nil {
			WriteProblem(w, ValidationFailed("invalid request body", nil))
			return
		}

		updated, err := st.SetEngagementHeaderImagePosition(r.Context(), engagementID, body.HeaderImagePosition)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		writeJSON(w, http.StatusOK, newEngagementResponse(updated))
	}
}
