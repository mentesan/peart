// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"context"
	"database/sql"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/report"
	"github.com/mentesan/peart/internal/store"
	"github.com/mentesan/peart/internal/storetest"
	"github.com/mentesan/peart/internal/webhook"
)

// fakeDispatcher is task NOTIFICATIONS-3's own required injection point: "os testes injetarem um
// fake sem HTTP de verdade." Every call is recorded; done, when set, receives one signal per
// Dispatch call, exactly what a test waiting on the background goroutine dispatchFindingPublished
// Webhook/dispatchReportReadyWebhook (publish.go, reports.go) runs in needs, without either an
// actual HTTP round trip or a flaky fixed sleep.
type fakeDispatcher struct {
	mu     sync.Mutex
	events []webhook.Event
	err    error
	delay  time.Duration
	done   chan struct{}
}

func (f *fakeDispatcher) Dispatch(ctx context.Context, event webhook.Event) error {
	if f.delay > 0 {
		select {
		case <-time.After(f.delay):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	f.mu.Lock()
	f.events = append(f.events, event)
	f.mu.Unlock()
	if f.done != nil {
		f.done <- struct{}{}
	}
	return f.err
}

func (f *fakeDispatcher) recordedEvents() []webhook.Event {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]webhook.Event(nil), f.events...)
}

// waitDispatched blocks until fake's background Dispatch call has completed, or fails the test
// after 2s: every test using this already trusts the dispatch happens (it is what is under test),
// so a timeout here means the wiring is broken, not that the assertion should be skipped.
func waitDispatched(t *testing.T, done chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("webhook dispatch did not complete within 2s -- background goroutine never ran or is stuck")
	}
}

func countWebhookFailureAudits(t *testing.T, db *sql.DB, subjectID string) int {
	t.Helper()
	var n int
	if err := db.QueryRowContext(context.Background(),
		`SELECT count(*) FROM audit_event WHERE action = 'notification.webhook_failed' AND subject_id = ?`, subjectID,
	).Scan(&n); err != nil {
		t.Fatalf("count webhook failure audit events: %v", err)
	}
	return n
}

// waitForWebhookFailureAudit polls for the audit row dispatchFindingPublishedWebhook/
// dispatchReportReadyWebhook write AFTER a failed Dispatch returns -- a later step than fake's own
// done signal (sent from inside Dispatch itself, before that surrounding code even sees the
// error), so waitDispatched alone would race this write. Fails the test after 2s.
func waitForWebhookFailureAudit(t *testing.T, db *sql.DB, subjectID string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if countWebhookFailureAudits(t, db, subjectID) > 0 {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("no notification.webhook_failed audit event for subject %s within 2s", subjectID)
}

// ---------------------------------------------------------------------------------------------
// finding_published (publish.go)
// ---------------------------------------------------------------------------------------------

// newPublishWebhookTestMux is a dedicated router, not the shared newTestMux (whose own
// RegisterPublishRoutes call passes a nil dispatcher on purpose, so every other test in this
// package stays unaffected by this feature) -- the same "dedicated router for wiring proof" shape
// TestPublishOverHTTPWiresNotifySeveritiesThrough already established for NOTIFICATIONS-1.
func newPublishWebhookTestMux(
	t *testing.T, st *store.Store, dispatcher webhook.Dispatcher, portalPublicURL string,
	notifySeverities ...domain.Severity,
) *http.ServeMux {
	t.Helper()
	master := mustGenerateMaster(t)
	evidenceRoot, renditionRoot := t.TempDir(), t.TempDir()
	r := NewRouter()
	RegisterEngagementRoutes(r, st, evidenceRoot, renditionRoot, t.TempDir())
	RegisterFindingRoutes(r, st, evidenceRoot)
	RegisterPublishRoutes(r, st, master, evidenceRoot, renditionRoot, dispatcher, portalPublicURL, notifySeverities...)
	mux, err := r.Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return mux
}

// TestPublishDispatchesWebhookForEligibleSeverity is the ticket's own required proof: "dispatcher é
// chamado após publish bem-sucedido de severidade que notifica." It also confirms the event's own
// fields are wired from real data, not just that some event fired: engagement_code, display_id and
// severity all trace back to what was actually just published, and the url is built from
// portalPublicURL.
func TestPublishDispatchesWebhookForEligibleSeverity(t *testing.T) {
	st := newTestStore(t)
	fake := &fakeDispatcher{done: make(chan struct{}, 1)}
	mux := newPublishWebhookTestMux(t, st, fake, "https://portal.example.com", domain.SeverityCritical)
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

	waitDispatched(t, fake.done)
	events := fake.recordedEvents()
	if len(events) != 1 {
		t.Fatalf("dispatched events = %d, want 1", len(events))
	}
	got := events[0]
	if got.Type != webhook.TypeFindingPublished {
		t.Errorf("Type = %q, want %q", got.Type, webhook.TypeFindingPublished)
	}
	if got.EngagementCode != e.Code {
		t.Errorf("EngagementCode = %q, want %q", got.EngagementCode, e.Code)
	}
	if got.DisplayID == nil || *got.DisplayID != created.DisplayID {
		t.Errorf("DisplayID = %v, want a pointer to %q", got.DisplayID, created.DisplayID)
	}
	if got.Severity == nil || *got.Severity != string(domain.SeverityCritical) {
		t.Errorf("Severity = %v, want a pointer to %q", got.Severity, domain.SeverityCritical)
	}
	if got.ReportID != nil {
		t.Errorf("ReportID = %v, want nil on a finding_published event", got.ReportID)
	}
	wantURL := "https://portal.example.com/finding.html?id=" + created.ID
	if got.URL != wantURL {
		t.Errorf("URL = %q, want %q", got.URL, wantURL)
	}
	if got.OccurredAt == "" {
		t.Error("OccurredAt is empty")
	}
}

// TestPublishDoesNotDispatchWebhookForIneligibleSeverity is the ticket's own other required half:
// "NÃO é chamado quando a severidade não notifica (sem linha, sem webhook)." Low is deliberately
// outside the configured [critical] list.
func TestPublishDoesNotDispatchWebhookForIneligibleSeverity(t *testing.T) {
	st := newTestStore(t)
	fake := &fakeDispatcher{done: make(chan struct{}, 1)}
	mux := newPublishWebhookTestMux(t, st, fake, "https://portal.example.com", domain.SeverityCritical)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	body := completeFindingBody(a.ID)
	body.Severity = string(domain.SeverityLow)
	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+e.ID+"/findings", &admin, body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create finding status = %d, body = %s", rec.Code, rec.Body.String())
	}
	created := decodeBody[findingResponse](t, rec)

	rec = doRequest(t, mux, http.MethodPost, "/findings/"+created.ID+"/publish", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("publish status = %d, body = %s", rec.Code, rec.Body.String())
	}

	// A bounded negative wait, not an immediate check: publish.go's own eligibility check gates
	// whether dispatchFindingPublishedWebhook is even called, and if that gate were ever removed
	// or loosened, the resulting dispatch would happen in a goroutine this test's own call to
	// doRequest does not wait for -- an immediate fake.recordedEvents() read right after it returns
	// would race that goroutine and could observe "no events yet" even when one was in fact about
	// to be recorded, letting exactly that regression slip through. 300ms is generous next to how
	// fast the fake itself completes (single-digit milliseconds in every other test in this file).
	select {
	case <-fake.done:
		t.Fatal("webhook was dispatched for a low-severity publish under [critical], want none")
	case <-time.After(300 * time.Millisecond):
	}
	if events := fake.recordedEvents(); len(events) != 0 {
		t.Errorf("dispatched events = %v, want none for a low-severity publish under [critical]", events)
	}
}

// TestPublishRespondsBeforeSlowWebhookCompletes is the ticket's own required proof that dispatch
// is off the response path: "um endpoint lento não atrasa o 200 do publish." fake.delay (500ms)
// comfortably exceeds any reasonable request latency; the response must return long before that.
func TestPublishRespondsBeforeSlowWebhookCompletes(t *testing.T) {
	st := newTestStore(t)
	fake := &fakeDispatcher{delay: 500 * time.Millisecond, done: make(chan struct{}, 1)}
	mux := newPublishWebhookTestMux(t, st, fake, "https://portal.example.com", domain.SeverityCritical)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+e.ID+"/findings", &admin, completeFindingBody(a.ID))
	created := decodeBody[findingResponse](t, rec)

	start := time.Now()
	rec = doRequest(t, mux, http.MethodPost, "/findings/"+created.ID+"/publish", &admin, nil)
	elapsed := time.Since(start)
	if rec.Code != http.StatusOK {
		t.Fatalf("publish status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if elapsed >= fake.delay {
		t.Errorf("publish took %v to respond, want well under the fake webhook's own %v delay -- the response waited on it",
			elapsed, fake.delay)
	}

	// Let the background dispatch actually finish before the test (and its *testing.T) exits, so a
	// late write into fake from a leaked goroutine can never race the next test.
	waitDispatched(t, fake.done)
}

// TestPublishWebhookFailureDoesNotFailPublishAndIsAudited is the ticket's own required proof of the
// failure half: "webhook que falha... NÃO reprova o Publish... o erro é logado e auditado."
func TestPublishWebhookFailureDoesNotFailPublishAndIsAudited(t *testing.T) {
	db := storetest.DB(t)
	st := store.New(db)
	fake := &fakeDispatcher{err: errWebhookTest, done: make(chan struct{}, 1)}
	mux := newPublishWebhookTestMux(t, st, fake, "https://portal.example.com", domain.SeverityCritical)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+e.ID+"/findings", &admin, completeFindingBody(a.ID))
	created := decodeBody[findingResponse](t, rec)

	rec = doRequest(t, mux, http.MethodPost, "/findings/"+created.ID+"/publish", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("publish status = %d, body = %s, want 200 even though the webhook itself fails", rec.Code, rec.Body.String())
	}

	waitForWebhookFailureAudit(t, db, created.ID)
}

// TestPublishWithNilDispatcherNeverPanics is the ticket's own "desconfigurado: nenhum disparo,
// nenhum erro" -- RegisterPublishRoutes(r, ..., nil, ...) is exactly what AllRoutePatterns' own
// registration-only path already passes (routes.go), and what newTestMux passes for every other
// test in this package; this is the one test that actually calls the handler with it, over a real
// eligible-severity publish, to prove that path never dereferences a nil interface.
func TestPublishWithNilDispatcherNeverPanics(t *testing.T) {
	st := newTestStore(t)
	mux := newPublishWebhookTestMux(t, st, nil, "https://portal.example.com", domain.SeverityCritical)
	e := mustCreateTestEngagement(t, st)
	a := mustCreateTestAsset(t, st, e.ID)
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+e.ID+"/findings", &admin, completeFindingBody(a.ID))
	created := decodeBody[findingResponse](t, rec)

	rec = doRequest(t, mux, http.MethodPost, "/findings/"+created.ID+"/publish", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("publish status = %d, body = %s, want 200 with an unconfigured (nil) dispatcher",
			rec.Code, rec.Body.String())
	}
}

var errWebhookTest = &webhookTestError{}

type webhookTestError struct{}

func (*webhookTestError) Error() string { return "fake webhook endpoint refused the request" }

// ---------------------------------------------------------------------------------------------
// report_ready (reports.go)
// ---------------------------------------------------------------------------------------------

func newReleaseWebhookTestMux(
	t *testing.T, st *store.Store, q *report.Queue, root string, dispatcher webhook.Dispatcher, portalPublicURL string,
) *http.ServeMux {
	t.Helper()
	r := NewRouter()
	RegisterEngagementRoutes(r, st, t.TempDir(), t.TempDir(), t.TempDir())
	RegisterFindingRoutes(r, st, t.TempDir())
	RegisterReportRoutes(r, st, q, root, dispatcher, portalPublicURL)
	mux, err := r.Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return mux
}

// TestReleaseDispatchesWebhookUnconditionally is the ticket's own required proof for report_ready:
// "report_ready dispara também" -- unconditionally, unlike finding_published's own severity gate,
// matching store.ReleaseGeneratedReport's own doc comment.
func TestReleaseDispatchesWebhookUnconditionally(t *testing.T) {
	st, db := newReportsTestStore(t)
	fx := newReportsTestFixture(t, st, db)
	q := report.NewQueue(st, fakeRenderSidecar(t), t.TempDir(), fx.root, t.TempDir(), 2, 4)
	fake := &fakeDispatcher{done: make(chan struct{}, 1)}
	mux := newReleaseWebhookTestMux(t, st, q, fx.root, fake, "https://portal.example.com")
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+fx.engagement.ID+"/reports", &admin,
		map[string]any{"profile_id": fx.profileID, "format": "pdf"})
	if rec.Code != http.StatusAccepted {
		t.Fatalf("submit status = %d, body = %s", rec.Code, rec.Body.String())
	}
	submitted := decodeBody[generatedReportResponse](t, rec)
	q.Close() // waits for the one submitted job to finish, the same convention every other report test uses

	rec = doRequest(t, mux, http.MethodPost, "/reports/"+submitted.ID+"/release", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("release status = %d, body = %s", rec.Code, rec.Body.String())
	}

	waitDispatched(t, fake.done)
	events := fake.recordedEvents()
	if len(events) != 1 {
		t.Fatalf("dispatched events = %d, want 1", len(events))
	}
	got := events[0]
	if got.Type != webhook.TypeReportReady {
		t.Errorf("Type = %q, want %q", got.Type, webhook.TypeReportReady)
	}
	if got.EngagementCode != fx.engagement.Code {
		t.Errorf("EngagementCode = %q, want %q", got.EngagementCode, fx.engagement.Code)
	}
	if got.ReportID == nil || *got.ReportID != submitted.ID {
		t.Errorf("ReportID = %v, want a pointer to %q", got.ReportID, submitted.ID)
	}
	if got.DisplayID != nil || got.Severity != nil {
		t.Errorf("DisplayID = %v, Severity = %v, want both nil on a report_ready event", got.DisplayID, got.Severity)
	}
	wantURL := "https://portal.example.com/engagement.html?id=" + fx.engagement.ID
	if got.URL != wantURL {
		t.Errorf("URL = %q, want %q", got.URL, wantURL)
	}
}

// TestReleaseWebhookFailureDoesNotFailReleaseAndIsAudited mirrors
// TestPublishWebhookFailureDoesNotFailPublishAndIsAudited for the report_ready path.
func TestReleaseWebhookFailureDoesNotFailReleaseAndIsAudited(t *testing.T) {
	st, db := newReportsTestStore(t)
	fx := newReportsTestFixture(t, st, db)
	q := report.NewQueue(st, fakeRenderSidecar(t), t.TempDir(), fx.root, t.TempDir(), 2, 4)
	fake := &fakeDispatcher{err: errWebhookTest, done: make(chan struct{}, 1)}
	mux := newReleaseWebhookTestMux(t, st, q, fx.root, fake, "https://portal.example.com")
	admin := mustCreateActorWithAccount(t, st, domain.UserRoleAdmin, nil)

	rec := doRequest(t, mux, http.MethodPost, "/engagements/"+fx.engagement.ID+"/reports", &admin,
		map[string]any{"profile_id": fx.profileID, "format": "pdf"})
	submitted := decodeBody[generatedReportResponse](t, rec)
	q.Close()

	rec = doRequest(t, mux, http.MethodPost, "/reports/"+submitted.ID+"/release", &admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("release status = %d, body = %s, want 200 even though the webhook itself fails", rec.Code, rec.Body.String())
	}

	waitForWebhookFailureAudit(t, db, submitted.ID)
}
