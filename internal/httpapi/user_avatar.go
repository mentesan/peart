// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"io"
	"net/http"

	"github.com/mentesan/peart/internal/evidence"
	"github.com/mentesan/peart/internal/store"
)

// RegisterUserAvatarRoutes registers task 11.6's internal account avatar routes: upload, read and
// remove, the same three-route shape RegisterClientLogoRoutes already established for a client
// logo. root is threaded through explicitly rather than stored on *store.Store, the same reasoning
// that file's own doc comment gives for its own root.
//
// Unlike evidence, an avatar carries no crypto.MasterIdentity: internal/store/account.go's
// SetAccountAvatar doc comment explains why the file is written plaintext -- an internal account
// has no engagement data key to encrypt to in the first place, and an avatar is not confidential
// pentest material.
// PUT /auth/avatar and DELETE /auth/avatar (new) are self-service: the caller's own account only,
// userId taken from the session actor rather than a path parameter, the same self-only shape
// PATCH /auth/password and PATCH /auth/locale already have. Added because the admin-only routes
// above left a pentester -- any non-admin session -- with no way to set an avatar for themselves at
// all, not even their own: AdminOnly() refuses the request before the handler ever looks at whose
// id is in the path.
func RegisterUserAvatarRoutes(r *Router, st *store.Store, root string, limits evidence.Limits) {
	r.HandleFunc("PUT /users/{userId}/avatar", AdminOnly(), uploadUserAvatarHandler(st, root, limits))
	r.HandleFunc("GET /users/{userId}/avatar", Authenticated(), downloadUserAvatarHandler(st, root))
	r.HandleFunc("DELETE /users/{userId}/avatar", AdminOnly(), deleteUserAvatarHandler(st, root))
	r.HandleFunc("PUT /auth/avatar", Authenticated(), uploadOwnAvatarHandler(st, root, limits))
	r.HandleFunc("DELETE /auth/avatar", Authenticated(), deleteOwnAvatarHandler(st, root))
}

// uploadUserAvatarHandler streams the request body through http.MaxBytesReader before parsing it
// as multipart, the same discipline uploadClientLogoHandler applies and for the same reason:
// docs/security.md section 5 step 1 requires the size limit to be enforced before the body is read,
// not after.
func uploadUserAvatarHandler(st *store.Store, root string, limits evidence.Limits) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, prob, ok := requireRole(r); !ok {
			WriteProblem(w, prob)
			return
		}

		userID := r.PathValue("userId")
		if _, err := st.GetAccount(r.Context(), userID); err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		setAccountAvatarFromMultipart(w, r, st, root, limits, userID)
	}
}

// uploadOwnAvatarHandler is PUT /auth/avatar: the same upload, self-service. userID comes from the
// session actor, never a path parameter naming someone else -- there is no admin route that sets
// another account's avatar under /auth. Skips the GetAccount existence check
// uploadUserAvatarHandler makes for a path-supplied id: the actor's own id already names a real,
// authenticated account by construction.
func uploadOwnAvatarHandler(st *store.Store, root string, limits evidence.Limits) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, prob, ok := requireRole(r)
		if !ok {
			WriteProblem(w, prob)
			return
		}
		setAccountAvatarFromMultipart(w, r, st, root, limits, actor.UserID)
	}
}

// setAccountAvatarFromMultipart is uploadUserAvatarHandler's and uploadOwnAvatarHandler's shared
// body: parse the multipart upload, ingest it through the same pipeline evidence and client logos
// already use, and write it as userID's own avatar.
func setAccountAvatarFromMultipart(w http.ResponseWriter, r *http.Request, st *store.Store, root string, limits evidence.Limits, userID string) {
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

	updated, err := st.SetAccountAvatar(r.Context(), userID, ingested, root)
	if err != nil {
		WriteProblem(w, storeErrorProblem(r.Context(), err))
		return
	}
	writeJSON(w, http.StatusOK, newUserResponse(updated))
}

// downloadUserAvatarHandler serves the stored avatar. Unlike getEvidenceContentHandler it does not
// set Content-Disposition: attachment, the same reasoning downloadClientLogoHandler's own doc
// comment gives: the interface displays an avatar inline, it does not offer it as a file to save.
func downloadUserAvatarHandler(st *store.Store, root string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, prob, ok := requireRole(r); !ok {
			WriteProblem(w, prob)
			return
		}

		userID := r.PathValue("userId")
		data, mime, err := st.ReadAccountAvatar(r.Context(), userID, root)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Content-Type", mime)
		// G705 false positive: same pattern as client_logo.go's own downloadClientLogoHandler --
		// mime is server-determined by evidence.Ingest's own re-encoding at upload time, never a
		// client-supplied Content-Type, and nosniff is the second layer.
		_, _ = w.Write(data) //nolint:gosec
	}
}

func deleteUserAvatarHandler(st *store.Store, root string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, prob, ok := requireRole(r); !ok {
			WriteProblem(w, prob)
			return
		}

		userID := r.PathValue("userId")
		if _, err := st.DeleteAccountAvatar(r.Context(), userID, root); err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// deleteOwnAvatarHandler is DELETE /auth/avatar: the same removal, self-service, the same
// self-only shape uploadOwnAvatarHandler already has.
func deleteOwnAvatarHandler(st *store.Store, root string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, prob, ok := requireRole(r)
		if !ok {
			WriteProblem(w, prob)
			return
		}

		if _, err := st.DeleteAccountAvatar(r.Context(), actor.UserID, root); err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}
