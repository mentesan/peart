// SPDX-License-Identifier: AGPL-3.0-only

package portal

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"net/http"
)

// Problem is RFC 9457's problem detail object and, per api/openapi-portal.yaml's own Problem
// schema, the single error shape this surface ever returns. Unlike internal/httpapi's Problem,
// there is no Errors/FieldError field: the portal has no route that accepts a multi-field payload
// needing per-field validation detail, and the contract does not declare one.
type Problem struct {
	Type     string `json:"type"`
	Title    string `json:"title"`
	Status   int    `json:"status"`
	Detail   string `json:"detail,omitempty"`
	Instance string `json:"instance,omitempty"`
}

// WriteProblem writes p to w as application/problem+json, always through the standard library's
// JSON encoder, never string concatenation.
func WriteProblem(w http.ResponseWriter, p Problem) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(p.Status)
	_ = json.NewEncoder(w).Encode(p)
}

const (
	problemTypeBadRequest      = "urn:peart:problem:bad-request"
	problemTypeUnauthorized    = "urn:peart:problem:unauthorized"
	problemTypeForbidden       = "urn:peart:problem:forbidden"
	problemTypeNotFound        = "urn:peart:problem:not-found"
	problemTypeTooManyRequests = "urn:peart:problem:too-many-requests"
	problemTypeInternal        = "urn:peart:problem:internal"
)

// BadRequest, Unauthorized, Forbidden, NotFound and TooManyRequests each build the named Problem.
// detail is a short, developer-authored, safe-by-construction string, never raw error text: the
// same trust boundary CLAUDE.md draws around every hand-written message elsewhere in this codebase.

// BadRequest builds the 400 Problem, for a request this surface can read but cannot honour as
// written. It exists because refusing loudly is the only alternative to answering something
// plausible and wrong: a continuation token that does not belong to the request it arrived with
// has no correct page to return, and starting the list over in silence would hand the caller a
// well-formed answer to a question they did not ask.
func BadRequest(detail string) Problem {
	return Problem{Type: problemTypeBadRequest, Title: "Bad Request", Status: http.StatusBadRequest, Detail: detail}
}

func Unauthorized(detail string) Problem {
	return Problem{Type: problemTypeUnauthorized, Title: "Unauthorized", Status: http.StatusUnauthorized, Detail: detail}
}

func Forbidden(detail string) Problem {
	return Problem{Type: problemTypeForbidden, Title: "Forbidden", Status: http.StatusForbidden, Detail: detail}
}

// NotFound builds the 404 Problem. docs/ux-flows.md section 9's own error rule -- an engagement
// belonging to another client answers "não encontrado," never "proibido" -- means this is also
// what every cross-client access attempt on this surface returns; there is no separate Forbidden
// path for that case by design.
func NotFound(detail string) Problem {
	return Problem{Type: problemTypeNotFound, Title: "Not Found", Status: http.StatusNotFound, Detail: detail}
}

func TooManyRequests(detail string) Problem {
	return Problem{Type: problemTypeTooManyRequests, Title: "Too Many Requests", Status: http.StatusTooManyRequests, Detail: detail}
}

type correlationIDContextKey struct{}

// WithCorrelationID returns a context carrying id as the current request's correlation identifier.
func WithCorrelationID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, correlationIDContextKey{}, id)
}

func correlationIDFrom(ctx context.Context) string {
	if id, ok := ctx.Value(correlationIDContextKey{}).(string); ok && id != "" {
		return id
	}
	return newCorrelationID()
}

func newCorrelationID() string {
	buf := make([]byte, 8)
	// crypto/rand.Read failing would mean the platform's entropy source is broken, a condition no
	// caller could sensibly recover from either; a correlation id is not a secret, so falling back
	// to whatever bytes buf already holds (zero, on failure) costs nothing worth propagating an
	// error for.
	_, _ = rand.Read(buf)
	return hex.EncodeToString(buf)
}

// InternalError turns err into a Problem safe to return to a client and logs the original err
// server-side via log/slog, tagged with the same correlation id the returned Problem carries in
// Instance. CLAUDE.md invariant 18: an error returned to the user never reveals path, version or
// internal detail.
func InternalError(ctx context.Context, err error) Problem {
	correlationID := correlationIDFrom(ctx)
	slog.ErrorContext(ctx, "internal error", "correlation_id", correlationID, "error", err)
	return internalProblem(correlationID)
}

// internalProblem is the generic 500 Problem both InternalError and Recover (middleware.go)
// return, tagged with correlationID, so an ordinary error and a recovered panic can never drift
// into differently worded responses for what is, from the client's point of view, the same
// situation.
func internalProblem(correlationID string) Problem {
	return Problem{
		Type:     problemTypeInternal,
		Title:    "Internal Server Error",
		Status:   http.StatusInternalServerError,
		Detail:   "An internal error occurred. Contact support with the correlation id.",
		Instance: correlationID,
	}
}
