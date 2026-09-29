// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mentesan/peart/internal/store"
)

// withCapturedLog points the default slog logger at buf for the duration of fn, then restores
// whatever logger was previously installed. slog.SetDefault is process-global; this package's tests
// do not run in parallel, which is what makes swapping it safe here.
func withCapturedLog(t *testing.T, fn func(buf *bytes.Buffer)) {
	t.Helper()
	var buf bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	defer slog.SetDefault(previous)
	fn(&buf)
}

// realisticDBError returns a real error from internal/store, the same shape a handler calling into
// the store package would actually receive: opening a database at a path that cannot exist embeds
// that literal path in the driver's own error text, exactly the kind of internal detail
// InternalError must never let reach a client.
func realisticDBError(t *testing.T) error {
	t.Helper()
	_, err := store.Open("/definitely/does/not/exist/peart.db")
	if err == nil {
		t.Fatal("test fixture assumption broken: opening a nonexistent path did not fail")
	}
	return err
}

// TestInternalErrorNeverLeaksTheOriginalErrorText is the task's required test: a realistic database
// error, and proof that what comes back to the client does not contain the original error's text --
// while the full text still reaches the structured log, tagged with the same correlation id the
// client sees, so an operator can actually find it.
func TestInternalErrorNeverLeaksTheOriginalErrorText(t *testing.T) {
	dbErr := realisticDBError(t)
	if !strings.Contains(dbErr.Error(), "/definitely/does/not/exist") {
		t.Fatalf("test fixture assumption broken: dbErr does not contain the path it should: %v", dbErr)
	}

	var problem Problem
	withCapturedLog(t, func(buf *bytes.Buffer) {
		problem = InternalError(context.Background(), dbErr)

		logged := buf.String()
		if !strings.Contains(logged, "/definitely/does/not/exist") {
			t.Errorf("log output does not contain the original error's path: %s", logged)
		}
		if !strings.Contains(logged, problem.Instance) {
			t.Errorf("log output does not contain the correlation id %q returned to the client: %s", problem.Instance, logged)
		}
	})

	responseJSON, err := json.Marshal(problem)
	if err != nil {
		t.Fatalf("marshal problem: %v", err)
	}
	body := string(responseJSON)

	if strings.Contains(body, "/definitely/does/not/exist") {
		t.Fatalf("response body leaks the file path from the original error: %s", body)
	}
	if strings.Contains(body, "unable to open database file") {
		t.Fatalf("response body leaks the driver's own error text: %s", body)
	}
	if strings.Contains(body, dbErr.Error()) {
		t.Fatalf("response body contains the original error's full text verbatim: %s", body)
	}
	if problem.Status != 500 {
		t.Errorf("Status = %d, want 500", problem.Status)
	}
	if problem.Instance == "" {
		t.Error("Instance (the correlation id) is empty")
	}
}

func TestCorrelationIDReusesContextValue(t *testing.T) {
	ctx := WithCorrelationID(context.Background(), "fixed-correlation-id")

	withCapturedLog(t, func(buf *bytes.Buffer) {
		problem := InternalError(ctx, realisticDBError(t))
		if problem.Instance != "fixed-correlation-id" {
			t.Fatalf("Instance = %q, want the id set on the context", problem.Instance)
		}
		if !strings.Contains(buf.String(), "fixed-correlation-id") {
			t.Errorf("log output does not contain the context's correlation id: %s", buf.String())
		}
	})
}

func TestCorrelationIDGeneratesDistinctFreshIDsWhenAbsent(t *testing.T) {
	withCapturedLog(t, func(*bytes.Buffer) {
		a := InternalError(context.Background(), realisticDBError(t))
		b := InternalError(context.Background(), realisticDBError(t))
		if a.Instance == "" || b.Instance == "" {
			t.Fatal("a generated correlation id is empty")
		}
		if a.Instance == b.Instance {
			t.Fatalf("two InternalError calls with no context id produced the same id %q, want distinct", a.Instance)
		}
	})
}

func TestWriteProblemSetsContentTypeAndStatus(t *testing.T) {
	rec := httptest.NewRecorder()
	WriteProblem(rec, NotFound("the engagement does not exist"))

	if got := rec.Header().Get("Content-Type"); got != "application/problem+json" {
		t.Errorf("Content-Type = %q, want application/problem+json", got)
	}
	if rec.Code != 404 {
		t.Errorf("status = %d, want 404", rec.Code)
	}

	var decoded Problem
	if err := json.NewDecoder(rec.Body).Decode(&decoded); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if decoded.Title != "Not Found" || decoded.Status != 404 {
		t.Errorf("decoded = %+v, want Title=Not Found Status=404", decoded)
	}
}

func TestNamedProblemConstructorsMatchExpectedStatus(t *testing.T) {
	cases := []struct {
		name       string
		problem    Problem
		wantStatus int
	}{
		{"Unauthorized", Unauthorized("x"), 401},
		{"Forbidden", Forbidden("x"), 403},
		{"NotFound", NotFound("x"), 404},
		{"Conflict", Conflict("x"), 409},
		{"ValidationFailed", ValidationFailed("x", nil), 422},
		{"PayloadTooLarge", PayloadTooLarge("x"), 413},
		{"UnsupportedMedia", UnsupportedMedia("x"), 415},
		{"TooManyRequests", TooManyRequests("x"), 429},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if c.problem.Status != c.wantStatus {
				t.Errorf("%s status = %d, want %d", c.name, c.problem.Status, c.wantStatus)
			}
			if c.problem.Type == "" || c.problem.Title == "" {
				t.Errorf("%s has an empty Type or Title: %+v", c.name, c.problem)
			}
		})
	}
}
