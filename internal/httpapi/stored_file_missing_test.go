// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/evidence"
	"github.com/mentesan/peart/internal/store"
)

// storedFileScene is one published finding with one image evidence whose rendition was generated,
// so both files exist on disk and a test can take either away. It returns everything the three
// routes under test need to be driven and broken.
type storedFileScene struct {
	mux           *http.ServeMux
	admin         Actor
	evidenceID    string
	engagementID  string
	evidencePath  string
	renditionPath string
	store         *store.Store
}

func newStoredFileScene(t *testing.T) storedFileScene {
	t.Helper()
	ctx := context.Background()
	st := newTestStore(t)
	master := mustGenerateMaster(t)
	evidenceRoot, renditionRoot := t.TempDir(), t.TempDir()
	r := NewRouter()
	RegisterEvidenceRoutes(r, st, master, evidenceRoot, renditionRoot, evidence.DefaultLimits)
	mux, err := r.Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)
	f := mustCreateTestFinding(t, st, e.ID, a.ID)
	// Publish refuses a snapshot missing the three narrative fields, and this scene needs a real
	// publication so GenerateRenditions has a revision to write against.
	if _, err := st.UpdateFinding(ctx, e.ID, f.ID, store.FindingInput{
		AssetID: a.ID, Title: f.Title, Severity: f.Severity,
		ExecutiveSummary: "resumo", TechnicalDescription: "descricao", Recommendation: "recomendacao",
	}); err != nil {
		t.Fatalf("UpdateFinding: %v", err)
	}

	rec := doUploadRequest(t, mux, "/findings/"+f.ID+"/evidence", &admin,
		"screenshot.png", "image/png", samplePNGBytes(t, 24, 18), nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("upload status = %d, body = %s", rec.Code, rec.Body.String())
	}
	created := decodeBody[evidenceResponse](t, rec)

	pub, err := st.Publish(ctx, e.ID, f.ID, "", nil)
	if err != nil {
		t.Fatalf("Publish: %v", err)
	}
	if err := st.GenerateRenditions(ctx, e.ID, f.ID, pub.Revision.ID, master, evidenceRoot, renditionRoot); err != nil {
		t.Fatalf("GenerateRenditions: %v", err)
	}

	stored, err := st.GetEvidence(ctx, e.ID, created.ID)
	if err != nil {
		t.Fatalf("GetEvidence: %v", err)
	}
	rendition, err := st.GetEvidenceRendition(ctx, e.ID, created.ID)
	if err != nil {
		t.Fatalf("GetEvidenceRendition: %v", err)
	}
	scene := storedFileScene{
		mux: mux, admin: admin, evidenceID: created.ID, engagementID: e.ID, store: st,
		evidencePath:  filepath.Join(evidenceRoot, filepath.FromSlash(stored.StoragePath)),
		renditionPath: filepath.Join(renditionRoot, filepath.FromSlash(rendition.StoragePath)),
	}
	for _, path := range []string{scene.evidencePath, scene.renditionPath} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("the scene must start with both files present: %v", err)
		}
	}
	return scene
}

// problemFor drives one request and returns the Problem body, failing when the status is not want.
func (s storedFileScene) problemFor(t *testing.T, method, path string, body any, want int) Problem {
	t.Helper()
	rec := doRequest(t, s.mux, method, path, &s.admin, body)
	if rec.Code != want {
		t.Fatalf("%s %s: status = %d, want %d, body = %s", method, path, rec.Code, want, rec.Body.String())
	}
	for _, h := range contentHeaders {
		if got := rec.Header().Get(h); got != "" {
			t.Errorf("%s %s: the failure response carries %s = %q", method, path, h, got)
		}
	}
	return decodeBody[Problem](t, rec)
}

// TestTheLostFileAndTheMissingResourceSayDifferentWords is what this task creates: a file that went
// missing and a resource that never existed both answer 404, and until now with the same word. They
// ask for different reactions, an incomplete restore against a stale link, and the interface cannot
// mark evidence unavailable without being able to tell them apart.
func TestTheLostFileAndTheMissingResourceSayDifferentWords(t *testing.T) {
	scene := newStoredFileScene(t)
	if err := os.Remove(scene.evidencePath); err != nil {
		t.Fatalf("remove the evidence file: %v", err)
	}

	lost := scene.problemFor(t, http.MethodGet, "/evidence/"+scene.evidenceID+"/content", nil, http.StatusNotFound)
	never := scene.problemFor(t, http.MethodGet, "/evidence/01HQ8Z1J0000000000000000/content", nil, http.StatusNotFound)

	if lost.Type != problemTypeStoredFileMissing {
		t.Errorf("a lost file answers type %q, want %q", lost.Type, problemTypeStoredFileMissing)
	}
	if never.Type != problemTypeNotFound {
		t.Errorf("an evidence that never existed answers type %q, want %q", never.Type, problemTypeNotFound)
	}
	if lost.Type == never.Type {
		t.Error("both answer the same type: no client can tell an incomplete restore from a stale link")
	}
}

// TestTheRenditionRouteSaysTheSameWordForTheSameFact closes the divergence the content route's own
// fix opened: the two routes answered differently, 404 and 500, for the one fact about the disk.
func TestTheRenditionRouteSaysTheSameWordForTheSameFact(t *testing.T) {
	scene := newStoredFileScene(t)
	if err := os.Remove(scene.renditionPath); err != nil {
		t.Fatalf("remove the rendition file: %v", err)
	}

	lost := scene.problemFor(t, http.MethodGet, "/evidence/"+scene.evidenceID+"/rendition", nil, http.StatusNotFound)
	if lost.Type != problemTypeStoredFileMissing {
		t.Errorf("a lost rendition file answers type %q, want %q", lost.Type, problemTypeStoredFileMissing)
	}
}

// TestARenditionNeverRenderedKeepsTheOldWord is the pair of the test above, and the one that stops
// the new term from swallowing the old case. No rendition row at all is not a lost file; it is a
// finding whose evidence was never published.
func TestARenditionNeverRenderedKeepsTheOldWord(t *testing.T) {
	st := newTestStore(t)
	master := mustGenerateMaster(t)
	evidenceRoot, renditionRoot := t.TempDir(), t.TempDir()
	r := NewRouter()
	RegisterEvidenceRoutes(r, st, master, evidenceRoot, renditionRoot, evidence.DefaultLimits)
	mux, err := r.Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)
	f := mustCreateTestFinding(t, st, e.ID, a.ID)
	rec := doUploadRequest(t, mux, "/findings/"+f.ID+"/evidence", &admin,
		"screenshot.png", "image/png", samplePNGBytes(t, 24, 18), nil)
	created := decodeBody[evidenceResponse](t, rec)

	// Never published, so GenerateRenditions never ran and there is no rendition row at all.
	rec = doRequest(t, mux, http.MethodGet, "/evidence/"+created.ID+"/rendition", &admin, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404, body = %s", rec.Code, rec.Body.String())
	}
	if got := decodeBody[Problem](t, rec).Type; got != problemTypeNotFound {
		t.Errorf("a rendition that was never made answers type %q, want %q", got, problemTypeNotFound)
	}
}

// TestAnnotatingEvidenceWhoseFileIsGoneIsAServerError is the route nothing covered in either state,
// before this task or after the one that changed it by accident. Annotating needs the real image to
// read its dimensions from, so a file that is not there is not a 404 about the evidence: the
// evidence is right where it was, and the installation cannot do what it was asked.
// annotationFixtureBody is the one body both annotation cases send: a rectangle with the geometry
// evidence.Shape actually declares. Shared so that the success case and the failure case cannot
// drift into sending different shapes, which is how the fixture below came to send w and h for as
// long as it did.
func annotationFixtureBody() map[string]any {
	return map[string]any{"shapes": []map[string]any{
		{"type": "rect", "x": 1, "y": 1, "width": 4, "height": 4, "color": "#ff0000"},
	}}
}

// TestAnnotatingEvidenceWhoseFileIsPresentSucceeds is the control for the case below, and it is
// what says where that 500 comes from. Without it, a fixture whose body the route refused for any
// other reason would still produce a non-200 and the failure case would read as proved.
//
// It exists because the fixture used to send w and h, which evidence.Shape does not declare: they
// were dropped, the rectangle arrived with zero geometry, and the 500 came from the missing file
// regardless. Task THE-BODY-IS-REFUSED-WHEN-IT-CARRIES-WHAT-NOBODY-DECLARED turned that silent drop
// into a refusal and made the mistake visible.
func TestAnnotatingEvidenceWhoseFileIsPresentSucceeds(t *testing.T) {
	scene := newStoredFileScene(t)

	rec := doRequest(t, scene.mux, http.MethodPut,
		"/evidence/"+scene.evidenceID+"/annotation", &scene.admin, annotationFixtureBody())
	if rec.Code != http.StatusOK {
		t.Fatalf("annotating evidence whose file is right there answered %d, want 200: body = %s."+
			" The failure case below only means what its name says if this one succeeds",
			rec.Code, rec.Body.String())
	}
}

func TestAnnotatingEvidenceWhoseFileIsGoneIsAServerError(t *testing.T) {
	scene := newStoredFileScene(t)
	if err := os.Remove(scene.evidencePath); err != nil {
		t.Fatalf("remove the evidence file: %v", err)
	}

	body := annotationFixtureBody()
	problem := scene.problemFor(t, http.MethodPut,
		"/evidence/"+scene.evidenceID+"/annotation", body, http.StatusInternalServerError)
	if problem.Type != problemTypeInternal {
		t.Errorf("annotating over a lost file answers type %q, want %q."+
			" A 404 here would say the evidence is gone, and it is not: the installation is.",
			problem.Type, problemTypeInternal)
	}
}
