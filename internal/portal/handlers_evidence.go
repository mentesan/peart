// SPDX-License-Identifier: AGPL-3.0-only

package portal

import (
	"errors"
	"mime"
	"net/http"

	"github.com/mentesan/peart/internal/store"
)

// RegisterDownloadRoutes registers the two routes that serve file bytes: GET /evidence/{renditionId}
// and GET /reports/{reportId}/download. Both are Authenticated() and wrapped in RequireSession, the
// same as every route in handlers_read.go.
func RegisterDownloadRoutes(r *Router, authSvc *AuthService, readSvc *ReadService) {
	wrap := RequireSession(authSvc)
	r.Handle("GET /evidence/{renditionId}", Authenticated(), wrap(getRenditionHandler(readSvc)))
	r.Handle("GET /reports/{reportId}/download", Authenticated(), wrap(getReportDownloadHandler(readSvc)))
}

// writeDownloadHeaders sets the fixed set of headers every file download on this surface carries:
// forced attachment with a safely escaped filename, no browser MIME sniffing, and a sandboxed CSP
// as defense in depth against a browser somehow rendering the body directly despite the
// Content-Disposition -- the same set internal/httpapi's own evidence download handler uses.
func writeDownloadHeaders(w http.ResponseWriter, filename, contentType string) {
	h := w.Header()
	h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filename}))
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "sandbox")
	h.Set("Content-Type", contentType)
}

// writeDownloadError maps a download error to the Problem this file's two handlers return.
// ErrArtifactEncrypted is deliberately not treated as NotFound: the caller is entitled to this
// artifact, the process is simply, by ADR 0007's own design, unable to decrypt it -- a server-side
// operational condition, not a scope refusal, so it goes through InternalError like any other
// failure this process cannot recover from, logged server-side for whoever needs to notice that an
// artifact was written with the wrong enc_scheme for this surface to ever serve.
func writeDownloadError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, store.ErrNotFound) {
		WriteProblem(w, NotFound("no such resource"))
		return
	}
	WriteProblem(w, InternalError(r.Context(), err))
}

func getRenditionHandler(readSvc *ReadService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, _ := ActorFromContext(r.Context())
		content, err := readSvc.GetRenditionContent(r.Context(), actor, r.PathValue("renditionId"))
		if err != nil {
			writeDownloadError(w, r, err)
			return
		}
		writeDownloadHeaders(w, content.Filename, content.MIME)
		_, _ = w.Write(content.Data)
	}
}

func getReportDownloadHandler(readSvc *ReadService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, _ := ActorFromContext(r.Context())
		content, err := readSvc.GetReportContent(r.Context(), actor, r.PathValue("reportId"))
		if err != nil {
			writeDownloadError(w, r, err)
			return
		}
		writeDownloadHeaders(w, content.Filename, "application/octet-stream")
		_, _ = w.Write(content.Data)
	}
}
