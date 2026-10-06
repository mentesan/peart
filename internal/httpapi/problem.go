// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"net/http"
)

// Problem is RFC 9457's problem detail object and, per api/openapi.yaml, the single error shape
// this whole API ever returns. Field names and JSON tags match the contract's Problem schema
// exactly.
type Problem struct {
	Type     string       `json:"type"`
	Title    string       `json:"title"`
	Status   int          `json:"status"`
	Detail   string       `json:"detail,omitempty"`
	Instance string       `json:"instance,omitempty"`
	Errors   []FieldError `json:"errors,omitempty"`
}

// FieldError is one entry of Problem.Errors: field level detail for a validation failure.
type FieldError struct {
	Field   string `json:"field,omitempty"`
	Code    string `json:"code,omitempty"`
	Message string `json:"message,omitempty"`
}

// WriteProblem writes p to w as application/problem+json. The body always goes through the
// standard library's JSON encoder, never string concatenation: docs/security.md section 4.2's rule
// for the JSON context applies here as much as anywhere else in this API.
func WriteProblem(w http.ResponseWriter, p Problem) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(p.Status)
	_ = json.NewEncoder(w).Encode(p)
}

// Problem type URIs. RFC 9457 only requires type to be a URI reference identifying the problem
// type, not a resource that actually resolves; these are URNs rather than fabricated URLs on a
// domain this project does not control.
const (
	problemTypeUnauthorized      = "urn:peart:problem:unauthorized"
	problemTypeForbidden         = "urn:peart:problem:forbidden"
	problemTypeNotFound          = "urn:peart:problem:not-found"
	problemTypeStoredFileMissing = "urn:peart:problem:stored-file-missing"
	problemTypeConflict          = "urn:peart:problem:conflict"
	problemTypeValidationFailed  = "urn:peart:problem:validation-failed"
	problemTypePayloadTooLarge   = "urn:peart:problem:payload-too-large"
	problemTypeUnsupportedMedia  = "urn:peart:problem:unsupported-media"
	problemTypeTooManyRequests   = "urn:peart:problem:too-many-requests"
	problemTypeInternal          = "urn:peart:problem:internal"
)

// Unauthorized, Forbidden, NotFound, Conflict, PayloadTooLarge, UnsupportedMedia and
// TooManyRequests each build the named Problem api/openapi.yaml declares as a shared response.
// detail is a short, developer-authored, safe-by-construction string -- "the engagement does not
// exist", never raw error text -- the same trust boundary CLAUDE.md draws around every other
// hand-written message in this codebase. An arbitrary error value, which might carry a file path, a
// driver version or other internal detail, never belongs in detail: that is InternalError's job.

func Unauthorized(detail string) Problem {
	return Problem{Type: problemTypeUnauthorized, Title: "Unauthorized", Status: http.StatusUnauthorized, Detail: detail}
}

func Forbidden(detail string) Problem {
	return Problem{Type: problemTypeForbidden, Title: "Forbidden", Status: http.StatusForbidden, Detail: detail}
}

func NotFound(detail string) Problem {
	return Problem{Type: problemTypeNotFound, Title: "Not Found", Status: http.StatusNotFound, Detail: detail}
}

// StoredFileMissing is the 404 for the one state a plain not-found cannot express: the row is alive
// and the file it names is not on disk. A reader needs the two apart because they ask for different
// reactions, an incomplete restore against a stale link, and because the interface cannot mark
// evidence as unavailable without being able to tell them apart.
//
// 404 and not 410. Gone asserts a deliberate and permanent removal and invites the client to drop
// the link; here the row is alive and a restore brings the file back, so the resource is missing,
// not gone.
//
// One constructor, reached from each handler that knows its own route's meaning, rather than a case
// in storeErrorProblem: a shared translator carrying a vocabulary decision that belongs to two
// routes is what this task exists to undo.
func StoredFileMissing(detail string) Problem {
	return Problem{
		Type: problemTypeStoredFileMissing, Title: "Not Found", Status: http.StatusNotFound, Detail: detail,
	}
}

func Conflict(detail string) Problem {
	return Problem{Type: problemTypeConflict, Title: "Conflict", Status: http.StatusConflict, Detail: detail}
}

// ValidationFailed builds the 422 Problem api/openapi.yaml's ValidationFailed response declares,
// carrying field level detail instead of (or alongside) a general detail string.
func ValidationFailed(detail string, errors []FieldError) Problem {
	return Problem{Type: problemTypeValidationFailed, Title: "Validation Failed", Status: http.StatusUnprocessableEntity, Detail: detail, Errors: errors}
}

func PayloadTooLarge(detail string) Problem {
	return Problem{Type: problemTypePayloadTooLarge, Title: "Payload Too Large", Status: http.StatusRequestEntityTooLarge, Detail: detail}
}

func UnsupportedMedia(detail string) Problem {
	return Problem{Type: problemTypeUnsupportedMedia, Title: "Unsupported Media Type", Status: http.StatusUnsupportedMediaType, Detail: detail}
}

func TooManyRequests(detail string) Problem {
	return Problem{Type: problemTypeTooManyRequests, Title: "Too Many Requests", Status: http.StatusTooManyRequests, Detail: detail}
}

// correlationIDContextKey is where a request's correlation identifier lives in its context, set
// once per request by WithCorrelationID -- a later task's request middleware calls it at the very
// start, before any handler runs, so every InternalError raised while handling that request logs
// under the same identifier.
type correlationIDContextKey struct{}

// WithCorrelationID returns a context carrying id as the current request's correlation identifier.
func WithCorrelationID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, correlationIDContextKey{}, id)
}

// correlationIDFrom returns ctx's correlation identifier if one was set by WithCorrelationID, or a
// freshly generated one otherwise -- which keeps InternalError usable on its own, exactly as this
// package's own tests call it, without requiring a full request pipeline to have run first.
func correlationIDFrom(ctx context.Context) string {
	if id, ok := ctx.Value(correlationIDContextKey{}).(string); ok && id != "" {
		return id
	}
	return newCorrelationID()
}

func newCorrelationID() string {
	buf := make([]byte, 8)
	// crypto/rand.Read failing would mean the platform's entropy source is broken, a condition no
	// caller of InternalError could sensibly recover from either; a correlation id is not a secret,
	// so falling back to whatever bytes buf already holds (zero, on failure) costs nothing worth
	// propagating an error for.
	_, _ = rand.Read(buf)
	return hex.EncodeToString(buf)
}

// InternalError turns err -- any internal failure, most dangerously a database error, which can
// carry a raw file path, a driver version string or other detail straight from the underlying
// system -- into a Problem safe to return to a client, and logs the original err server-side via
// log/slog, tagged with the same correlation id the returned Problem carries in Instance.
//
// This is CLAUDE.md invariant 18 ("erro devolvido ao usuário não revela caminho, versão nem
// detalhe interno") and docs/security.md section 4.2's structured-logging row, applied together at
// the one boundary where an arbitrary internal error is about to become an HTTP response: err's
// text goes to the log and nowhere else; Detail is always the same fixed, generic sentence.
// See TestInternalErrorNeverLeaksTheOriginalErrorText.
func InternalError(ctx context.Context, err error) Problem {
	correlationID := correlationIDFrom(ctx)
	slog.ErrorContext(ctx, "internal error", "correlation_id", correlationID, "error", err)
	return internalProblem(correlationID)
}

// internalProblem is the generic 500 Problem both InternalError and Recover (middleware.go) return,
// tagged with correlationID. Kept as one shared constructor so the two call sites -- an ordinary
// Go error and a recovered panic -- can never drift into returning differently worded, differently
// shaped responses for what is, from the client's point of view, the exact same situation.
func internalProblem(correlationID string) Problem {
	return Problem{
		Type:     problemTypeInternal,
		Title:    "Internal Server Error",
		Status:   http.StatusInternalServerError,
		Detail:   "An internal error occurred. Contact support with the correlation id.",
		Instance: correlationID,
	}
}
