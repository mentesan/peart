// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"net/http"
	"strings"
	"testing"

	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
	"github.com/mentesan/peart/internal/storetest"
)

// completeFindingBody is a findingBody with every field docs/prd.md section 4.2 marks Obrigatório
// filled in -- the shape Publish's own snapshot.Validate() requires before it will create a
// revision. See internal/store/publish_test.go's completeFindingInput, the store-level equivalent.
func completeFindingBody(assetID string) findingBody {
	return findingBody{
		AssetID:              assetID,
		Title:                "SQL injection in login",
		Severity:             string(domain.SeverityCritical),
		ExecutiveSummary:     "The login endpoint is vulnerable to SQL injection.",
		TechnicalDescription: "The password parameter is concatenated directly into the query.",
		Recommendation:       "Use parameterized queries throughout.",
	}
}

// TestFindingPublishFullCycleViaHTTP is the round trip the task names directly: create, publish,
// edit, confirm a read through the published revision still shows the previous content, publish
// again, confirm the changed fields. It is the one test in this file that walks every route
// task 5.7 adds, in the order a pentester would actually use them.
func TestFindingPublishFullCycleViaHTTP(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	// Create.
	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+e.ID+"/findings", &admin, completeFindingBody(a.ID))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d, body = %s", rec.Code, rec.Body.String())
	}
	created := decodeBody[findingResponse](t, rec)
	if created.PublicationState != string(domain.PublicationDraft) {
		t.Fatalf("PublicationState = %q before any publish, want draft", created.PublicationState)
	}
	if created.PublishedRevision != nil {
		t.Fatalf("PublishedRevision = %+v before any publish, want nil", created.PublishedRevision)
	}

	// Publish: first revision.
	rec = doRequest(t, mux, http.MethodPost, "/findings/"+created.ID+"/publish", &admin, map[string]any{"note": "initial publication"})
	if rec.Code != http.StatusOK {
		t.Fatalf("first publish status = %d, body = %s", rec.Code, rec.Body.String())
	}
	firstPublish := decodeBody[publishResponse](t, rec)
	if firstPublish.Unchanged {
		t.Error("first publish reported Unchanged = true, want false: this is the first revision")
	}
	if firstPublish.Revision.Number != 1 {
		t.Errorf("first Revision.Number = %d, want 1", firstPublish.Revision.Number)
	}
	if len(firstPublish.ChangedFields) != 0 {
		t.Errorf("first publish ChangedFields = %v, want empty: nothing to diff against yet", firstPublish.ChangedFields)
	}
	if firstPublish.Revision.Note != "initial publication" {
		t.Errorf("Revision.Note = %q, want %q", firstPublish.Revision.Note, "initial publication")
	}

	// Edit the working copy without republishing.
	rec = doRequest(t, mux, http.MethodPatch, "/findings/"+created.ID, &admin, map[string]any{"title": "SQL injection in login (confirmed)"})
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH status = %d, body = %s", rec.Code, rec.Body.String())
	}
	edited := decodeBody[findingResponse](t, rec)
	if edited.PublicationState != string(domain.PublicationPublishedWithPendingChanges) {
		t.Errorf("PublicationState = %q after an unpublished edit, want published_with_pending_changes", edited.PublicationState)
	}
	if edited.Title != "SQL injection in login (confirmed)" {
		t.Errorf("working copy Title = %q, want the edited value", edited.Title)
	}

	// The public read (store.GetPublishedSnapshot, the function docs/adr/0006 names as the only one
	// the portal ever reads through) must still show the previous title: publishing is what moves
	// this pointer, not editing the working copy.
	stillPublished, err := st.GetPublishedSnapshot(t.Context(), e.ID, created.ID)
	if err != nil {
		t.Fatalf("GetPublishedSnapshot: %v", err)
	}
	if stillPublished.Title != "SQL injection in login" {
		t.Errorf("GetPublishedSnapshot title = %q while an edit is pending, want the original %q",
			stillPublished.Title, "SQL injection in login")
	}

	// Publish again: second revision, only title changed.
	rec = doRequest(t, mux, http.MethodPost, "/findings/"+created.ID+"/publish", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("second publish status = %d, body = %s", rec.Code, rec.Body.String())
	}
	secondPublish := decodeBody[publishResponse](t, rec)
	if secondPublish.Unchanged {
		t.Error("second publish reported Unchanged = true, want false: the title changed")
	}
	if secondPublish.Revision.Number != 2 {
		t.Errorf("second Revision.Number = %d, want 2", secondPublish.Revision.Number)
	}
	if len(secondPublish.ChangedFields) != 1 || secondPublish.ChangedFields[0] != "title" {
		t.Errorf("second publish ChangedFields = %v, want [title]", secondPublish.ChangedFields)
	}

	// Now the public read reflects the newly published content.
	nowPublished, err := st.GetPublishedSnapshot(t.Context(), e.ID, created.ID)
	if err != nil {
		t.Fatalf("GetPublishedSnapshot: %v", err)
	}
	if nowPublished.Title != "SQL injection in login (confirmed)" {
		t.Errorf("GetPublishedSnapshot title after the second publish = %q, want the confirmed title", nowPublished.Title)
	}

	// List revisions: newest first.
	rec = doRequest(t, mux, http.MethodGet, "/findings/"+created.ID+"/revisions", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("list revisions status = %d, body = %s", rec.Code, rec.Body.String())
	}
	revisions := decodeBody[[]findingRevisionResponse](t, rec)
	if len(revisions) != 2 || revisions[0].Number != 2 || revisions[1].Number != 1 {
		t.Fatalf("revisions = %+v, want [number 2, number 1]", revisions)
	}

	// Diff revision 2 against its predecessor.
	rec = doRequest(t, mux, http.MethodGet, "/findings/"+created.ID+"/revisions/2/diff", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("diff status = %d, body = %s", rec.Code, rec.Body.String())
	}
	diff := decodeBody[revisionDiffResponse](t, rec)
	if diff.FromNumber != 1 || diff.ToNumber != 2 {
		t.Errorf("diff numbers = %d -> %d, want 1 -> 2", diff.FromNumber, diff.ToNumber)
	}
	if len(diff.ChangedFields) != 1 || diff.ChangedFields[0] != "title" {
		t.Errorf("diff ChangedFields = %v, want [title]", diff.ChangedFields)
	}

	// The Finding response's own published_revision now names the second revision.
	rec = doRequest(t, mux, http.MethodGet, "/findings/"+created.ID, &admin, nil)
	final := decodeBody[findingResponse](t, rec)
	if final.PublishedRevision == nil || final.PublishedRevision.Number != 2 {
		t.Fatalf("PublishedRevision = %+v, want number 2", final.PublishedRevision)
	}
	if final.PublicationState != string(domain.PublicationPublished) {
		t.Errorf("PublicationState = %q, want published: the pending edit was just published", final.PublicationState)
	}
}

func TestPublishFirstRevisionDiffHasNoPredecessor(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+e.ID+"/findings", &admin, completeFindingBody(a.ID))
	created := decodeBody[findingResponse](t, rec)
	doRequest(t, mux, http.MethodPost, "/findings/"+created.ID+"/publish", &admin, nil)

	rec = doRequest(t, mux, http.MethodGet, "/findings/"+created.ID+"/revisions/1/diff", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	diff := decodeBody[revisionDiffResponse](t, rec)
	if diff.FromNumber != 0 || diff.ToNumber != 1 {
		t.Errorf("diff numbers = %d -> %d, want 0 -> 1", diff.FromNumber, diff.ToNumber)
	}
	if len(diff.ChangedFields) != 0 {
		t.Errorf("ChangedFields = %v, want empty: no predecessor to diff against", diff.ChangedFields)
	}
}

func TestPublishTwiceWithoutEditingReportsUnchanged(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+e.ID+"/findings", &admin, completeFindingBody(a.ID))
	created := decodeBody[findingResponse](t, rec)
	doRequest(t, mux, http.MethodPost, "/findings/"+created.ID+"/publish", &admin, nil)

	rec = doRequest(t, mux, http.MethodPost, "/findings/"+created.ID+"/publish", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	second := decodeBody[publishResponse](t, rec)
	if !second.Unchanged {
		t.Error("Unchanged = false, want true: nothing was edited between the two publishes")
	}
	if second.Revision.Number != 1 {
		t.Errorf("Revision.Number = %d, want 1: no new revision should have been created", second.Revision.Number)
	}
}

func TestPublishRefusedWithIncompleteFindingCreatesNoRevision(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	body := completeFindingBody(a.ID)
	body.ExecutiveSummary = ""
	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+e.ID+"/findings", &admin, body)
	created := decodeBody[findingResponse](t, rec)

	rec = doRequest(t, mux, http.MethodPost, "/findings/"+created.ID+"/publish", &admin, nil)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body = %s", rec.Code, rec.Body.String())
	}

	// Reported directly: this 422 used to carry store.Publish's own wrap chain verbatim ("store:
	// publish finding <id> in engagement <id>: store: transaction: domain: ..."), leaking both ids
	// and every internal layer name (CLAUDE.md invariant 18). The response must name the missing
	// field, useful and intended (docs/ux-flows.md section 5: "indica o que falta"), and nothing else.
	problem := decodeBody[Problem](t, rec)
	if strings.Contains(problem.Detail, "store:") || strings.Contains(problem.Detail, created.ID) || strings.Contains(problem.Detail, e.ID) {
		t.Errorf("problem.detail = %q, leaks internal wrapping or an id", problem.Detail)
	}
	foundMissingExecutiveSummary := false
	for _, fe := range problem.Errors {
		if strings.Contains(fe.Message, "store:") || strings.Contains(fe.Message, created.ID) || strings.Contains(fe.Message, e.ID) {
			t.Errorf("problem.errors field %q message = %q, leaks internal wrapping or an id", fe.Field, fe.Message)
		}
		if fe.Field == "executive_summary" {
			foundMissingExecutiveSummary = true
		}
	}
	if !foundMissingExecutiveSummary {
		t.Errorf("problem.errors = %+v, want an entry naming executive_summary as missing", problem.Errors)
	}

	rec = doRequest(t, mux, http.MethodGet, "/findings/"+created.ID+"/revisions", &admin, nil)
	revisions := decodeBody[[]findingRevisionResponse](t, rec)
	if len(revisions) != 0 {
		t.Errorf("revisions = %+v, want none: the refused publish must not create one", revisions)
	}
}

func TestPublishNonMemberGetsNotFoundNotForbidden(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+e.ID+"/findings", &admin, completeFindingBody(a.ID))
	created := decodeBody[findingResponse](t, rec)

	nonMember := pentesterActor(memberOf("some-other-engagement-id"))
	rec = doRequest(t, mux, http.MethodPost, "/findings/"+created.ID+"/publish", &nonMember, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("publish status = %d, want 404", rec.Code)
	}
	rec = doRequest(t, mux, http.MethodGet, "/findings/"+created.ID+"/revisions", &nonMember, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("list revisions status = %d, want 404", rec.Code)
	}
}

// TestPublishGeneratesRendition confirms the wiring task 7.4 adds: a successful publish leaves a
// readable evidence_rendition behind for every image attached to the finding, not just a new
// finding_revision row. The route itself never exposes a rendition; this asserts at the store level,
// the same way TestFindingPublishFullCycleViaHTTP above already reaches into st for
// GetPublishedSnapshot.
func TestPublishGeneratesRendition(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+e.ID+"/findings", &admin, completeFindingBody(a.ID))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create finding status = %d, body = %s", rec.Code, rec.Body.String())
	}
	created := decodeBody[findingResponse](t, rec)

	rec = doUploadRequest(t, mux, "/findings/"+created.ID+"/evidence", &admin,
		"screenshot.png", "image/png", samplePNGBytes(t, 12, 9), nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("upload status = %d, body = %s", rec.Code, rec.Body.String())
	}
	uploaded := decodeBody[evidenceResponse](t, rec)

	rec = doRequest(t, mux, http.MethodPost, "/findings/"+created.ID+"/publish", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("publish status = %d, body = %s", rec.Code, rec.Body.String())
	}
	published := decodeBody[publishResponse](t, rec)

	rendition, err := st.GetEvidenceRendition(t.Context(), e.ID, uploaded.ID)
	if err != nil {
		t.Fatalf("GetEvidenceRendition after publish: %v", err)
	}
	if rendition.RevisionID == nil || *rendition.RevisionID != published.Revision.ID {
		t.Errorf("rendition RevisionID = %v, want a pointer to the just-published revision %q",
			rendition.RevisionID, published.Revision.ID)
	}
	if rendition.EncScheme != "none" {
		t.Errorf("rendition EncScheme = %q, want %q", rendition.EncScheme, "none")
	}
}

// TestPublishOverHTTPWiresNotifySeveritiesThrough is task NOTIFICATIONS-1's own wiring proof: not
// store.Publish's own trigger logic (internal/store/notification_test.go covers that in depth),
// but that RegisterPublishRoutes actually threads a real notifySeverities list from the route
// registration all the way into the store call a live HTTP request makes -- the same "plumbing,
// not logic" gap TestRegisterAPIRoutesCoversAllRoutePatterns (cmd/peart/serve_test.go) exists to
// catch for route registration in general. A dedicated router here, not the shared newTestMux
// (whose own RegisterPublishRoutes call passes no severities at all, on purpose, so every other
// test in this package stays unaffected by this feature): critical is in the list, so publishing a
// critical finding through the real route must leave a notification row behind.
func TestPublishOverHTTPWiresNotifySeveritiesThrough(t *testing.T) {
	db := storetest.DB(t)
	st := store.New(db)
	master := mustGenerateMaster(t)
	evidenceRoot, renditionRoot, reportRoot := t.TempDir(), t.TempDir(), t.TempDir()
	r := NewRouter()
	RegisterEngagementRoutes(r, st, evidenceRoot, renditionRoot, reportRoot)
	RegisterFindingRoutes(r, st, evidenceRoot)
	RegisterPublishRoutes(
		r, st, master, evidenceRoot, renditionRoot, nil, "", domain.SeverityCritical, domain.SeverityHigh,
	)
	mux, err := r.Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+e.ID+"/findings", &admin, completeFindingBody(a.ID))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create finding status = %d, body = %s", rec.Code, rec.Body.String())
	}
	created := decodeBody[findingResponse](t, rec)

	rec = doRequest(t, mux, http.MethodPost, "/findings/"+created.ID+"/publish", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("publish status = %d, body = %s", rec.Code, rec.Body.String())
	}

	var count int
	if err := db.QueryRowContext(t.Context(),
		`SELECT count(*) FROM notification WHERE subject_id = ? AND type = 'finding_published'`, created.ID,
	).Scan(&count); err != nil {
		t.Fatalf("count notification rows: %v", err)
	}
	if count != 1 {
		t.Errorf("notification rows = %d, want 1: notifySeverities never reached store.Publish", count)
	}
}

// TestPublishingWithEvidenceLeavesTheFindingSettled is the trap of task
// THE-EVIDENCE-COUNTS-AS-A-CHANGE, measured at the one place it would appear. Evidence writes now
// mark a published finding as carrying changes, and GenerateRenditions writes about evidence and
// runs immediately after Publish, which has just cleared that flag. If it marked too, every
// finding would be pending the instant it was published and the portal's own badge would never go
// away again.
//
// Driven through the publish route rather than the store, because it is the handler that calls
// GenerateRenditions, and the whole question is what the sequence leaves behind.
func TestPublishingWithEvidenceLeavesTheFindingSettled(t *testing.T) {
	st := newTestStore(t)
	mux := newTestMux(t, st)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+e.ID+"/findings", &admin, completeFindingBody(a.ID))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create finding status = %d, body = %s", rec.Code, rec.Body.String())
	}
	created := decodeBody[findingResponse](t, rec)

	rec = doUploadRequest(t, mux, "/findings/"+created.ID+"/evidence", &admin,
		"screenshot.png", "image/png", samplePNGBytes(t, 12, 9), nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("upload status = %d, body = %s", rec.Code, rec.Body.String())
	}

	rec = doRequest(t, mux, http.MethodPost, "/findings/"+created.ID+"/publish", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("publish status = %d, body = %s", rec.Code, rec.Body.String())
	}

	rec = doRequest(t, mux, http.MethodGet, "/findings/"+created.ID, &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("get finding status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if got := decodeBody[findingResponse](t, rec).PublicationState; got != string(domain.PublicationPublished) {
		t.Errorf("right after publishing a finding with evidence the state is %q, want %q."+
			" GenerateRenditions runs after Publish cleared the flag; if it marks, nothing is ever"+
			" settled again.", got, domain.PublicationPublished)
	}
}
