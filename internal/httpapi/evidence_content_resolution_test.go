// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/mentesan/peart/internal/crypto"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/evidence"
	"github.com/mentesan/peart/internal/store"
)

// newEvidenceOnlyMux registers just the evidence routes, against roots this test holds, because
// what it needs and newTestMux cannot give is the evidence root itself: every case below works by
// doing something to the file on disk before asking for it over HTTP.
func newEvidenceOnlyMux(t *testing.T, st *store.Store) (*http.ServeMux, *crypto.MasterIdentity, string) {
	t.Helper()
	master := mustGenerateMaster(t)
	evidenceRoot, renditionRoot := t.TempDir(), t.TempDir()
	r := NewRouter()
	RegisterEvidenceRoutes(r, st, master, evidenceRoot, renditionRoot, evidence.DefaultLimits)
	mux, err := r.Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return mux, master, evidenceRoot
}

// contentHeaders are three of the four headers getEvidenceContentHandler commits for a successful
// download. Content-Type is left out on purpose: on a failed response it is set, to
// application/problem+json, and the assertions below check it by that name instead.
// None of them may appear on a response that failed, which is the point of the whole handler: a
// header is a promise about a body, and a failed request has no body to promise anything about.
var contentHeaders = []string{"Content-Disposition", "X-Content-Type-Options", "Content-Security-Policy"}

// TestEvidenceContentResolvesBeforeItCommits is the proof that the commit point moved rather than
// the status being patched over the old order. The missing-file row is the one that fails against
// the code this task replaced: that request used to answer 200, with Content-Disposition set and
// an empty body, and no client could tell it from a download that got cut off.
//
// The success row is here as the control the other three need. Without it, a handler that refused
// everything would satisfy them all.
func TestEvidenceContentResolvesBeforeItCommits(t *testing.T) {
	for _, tt := range []struct {
		name       string
		breakIt    func(t *testing.T, path string)
		wantStatus int
		wantBody   bool
	}{
		{
			name:       "the file is there",
			breakIt:    func(*testing.T, string) {},
			wantStatus: http.StatusOK,
			wantBody:   true,
		},
		{
			name: "the file is gone from disk",
			breakIt: func(t *testing.T, path string) {
				if err := os.Remove(path); err != nil {
					t.Fatalf("remove: %v", err)
				}
			},
			wantStatus: http.StatusNotFound,
		},
		{
			name: "the file cannot be read",
			breakIt: func(t *testing.T, path string) {
				if os.Geteuid() == 0 {
					t.Skip("running as root: a mode 0 file is still readable")
				}
				if err := os.Chmod(path, 0); err != nil {
					t.Fatalf("chmod 0: %v", err)
				}
			},
			wantStatus: http.StatusInternalServerError,
		},
		{
			name: "a directory stands where the file should be",
			breakIt: func(t *testing.T, path string) {
				if err := os.Remove(path); err != nil {
					t.Fatalf("remove: %v", err)
				}
				if err := os.Mkdir(path, 0o700); err != nil {
					t.Fatalf("mkdir in its place: %v", err)
				}
			},
			wantStatus: http.StatusInternalServerError,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			st := newTestStore(t)
			mux, _, evidenceRoot := newEvidenceOnlyMux(t, st)
			e := mustCreateTestEngagement(t, st)
			a := mustCreateTestAsset(t, st, e.ID)
			admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)
			f := mustCreateTestFinding(t, st, e.ID, a.ID)

			rec := doUploadRequest(t, mux, "/findings/"+f.ID+"/evidence", &admin,
				"screenshot.png", "image/png", samplePNGBytes(t, 12, 9), nil)
			if rec.Code != http.StatusCreated {
				t.Fatalf("upload status = %d, body = %s", rec.Code, rec.Body.String())
			}
			created := decodeBody[evidenceResponse](t, rec)

			stored, err := st.GetEvidence(context.Background(), e.ID, created.ID)
			if err != nil {
				t.Fatalf("GetEvidence: %v", err)
			}
			tt.breakIt(t, filepath.Join(evidenceRoot, filepath.FromSlash(stored.StoragePath)))

			rec = doRequest(t, mux, http.MethodGet, "/evidence/"+created.ID+"/content", &admin, nil)

			if tt.wantStatus == http.StatusOK {
				if rec.Code != tt.wantStatus {
					t.Fatalf("status = %d, want %d, body = %s", rec.Code, tt.wantStatus, rec.Body.String())
				}
				if rec.Body.Len() == 0 {
					t.Error("a successful download has an empty body")
				}
				for _, h := range contentHeaders {
					if rec.Header().Get(h) == "" {
						t.Errorf("a successful download is missing %s", h)
					}
				}
				return
			}

			// The assertion this task exists for, and it comes before the status on purpose: a
			// failed request carrying Content-Disposition is a handler that decided what the body
			// would be before it knew whether there was one, and checking the status first would
			// let a wrong status hide that from the failure output.
			for _, h := range contentHeaders {
				if got := rec.Header().Get(h); got != "" {
					t.Errorf("the response carries %s = %q: headers were committed before the file"+
						" was known to be readable", h, got)
				}
			}
			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d, body = %s", rec.Code, tt.wantStatus, rec.Body.String())
			}
			if got := rec.Header().Get("Content-Type"); got != "application/problem+json" {
				t.Errorf("Content-Type = %q, want application/problem+json", got)
			}
			problem := decodeBody[Problem](t, rec)
			if problem.Status != tt.wantStatus || problem.Type == "" {
				t.Errorf("problem = %+v, want a problem body with status %d and a type", problem, tt.wantStatus)
			}
		})
	}
}

// TestEvidenceFileMissingIsNotTheSameErrorAsAMisconfiguredStore pins the distinction at the layer
// that makes it, so the handler's two outcomes cannot quietly collapse into one. An absent file is
// ErrEvidenceFileMissing and answers 404; anything else about the open is itself, and answers 500
// through storeErrorProblem's default. The two are different facts and a client that sees only the
// status must still be able to tell them apart.
func TestEvidenceFileMissingIsNotTheSameErrorAsAMisconfiguredStore(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("running as root: a mode 0 file is still readable")
	}
	ctx := context.Background()
	st := newTestStore(t)
	mux, master, evidenceRoot := newEvidenceOnlyMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)
	f := mustCreateTestFinding(t, st, e.ID, a.ID)

	rec := doUploadRequest(t, mux, "/findings/"+f.ID+"/evidence", &admin,
		"screenshot.png", "image/png", samplePNGBytes(t, 12, 9), nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("upload status = %d, body = %s", rec.Code, rec.Body.String())
	}
	created := decodeBody[evidenceResponse](t, rec)
	stored, err := st.GetEvidence(ctx, e.ID, created.ID)
	if err != nil {
		t.Fatalf("GetEvidence: %v", err)
	}
	path := filepath.Join(evidenceRoot, filepath.FromSlash(stored.StoragePath))

	if err := os.Chmod(path, 0); err != nil {
		t.Fatalf("chmod 0: %v", err)
	}
	_, unreadable := st.OpenEvidenceContent(ctx, e.ID, created.ID, master, evidenceRoot)
	if unreadable == nil {
		t.Fatal("OpenEvidenceContent succeeded on an unreadable file")
	}
	if errors.Is(unreadable, store.ErrEvidenceFileMissing) {
		t.Errorf("an unreadable file reports as ErrEvidenceFileMissing: %v."+
			" A misconfigured installation would then answer 404 and read as lost data.", unreadable)
	}

	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatalf("chmod back: %v", err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatalf("remove: %v", err)
	}
	_, missing := st.OpenEvidenceContent(ctx, e.ID, created.ID, master, evidenceRoot)
	if !errors.Is(missing, store.ErrEvidenceFileMissing) {
		t.Errorf("a missing file reports as %v, want store.ErrEvidenceFileMissing", missing)
	}
}
