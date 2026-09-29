// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"testing"

	"github.com/mentesan/peart/internal/domain"
)

// withdrawalFixture is an engagement with a releaser, plus a way to make released documents of
// either kind, which is all four criteria below need.
type withdrawalFixture struct {
	s          *Store
	engagement string
	other      string
	releaser   string
}

func newWithdrawalFixture(t *testing.T) withdrawalFixture {
	t.Helper()
	s := newTestStoreWithSchema(t)
	client := mustCreateClient(t, s)
	fx := withdrawalFixture{
		s:          s,
		engagement: mustCreateEngagement(t, s, client.ID).ID,
		other:      mustCreateEngagement(t, s, client.ID).ID,
		releaser:   "releaser-1",
	}
	insertRawUser(t, s, fx.releaser)
	return fx
}

// ready makes a report of kind and stops before releasing it.
func (fx withdrawalFixture) ready(t *testing.T, engagementID string, kind domain.ReportDocumentKind) string {
	t.Helper()
	ctx := context.Background()
	r, err := fx.s.CreateGeneratedReport(
		ctx, engagementID, nil, "Perfil", domain.ReportFormatPDF, kind, "pt-BR", nil)
	if err != nil {
		t.Fatalf("CreateGeneratedReport: %v", err)
	}
	if _, err := fx.s.FinalizeGeneratedReport(
		ctx, engagementID, r.ID, []byte("documento"), nil, t.TempDir()); err != nil {
		t.Fatalf("FinalizeGeneratedReport: %v", err)
	}
	return r.ID
}

// released makes a report of kind and releases it.
func (fx withdrawalFixture) released(t *testing.T, engagementID string, kind domain.ReportDocumentKind) string {
	t.Helper()
	id := fx.ready(t, engagementID, kind)
	if _, err := fx.s.ReleaseGeneratedReport(context.Background(), engagementID, id, &fx.releaser, ""); err != nil {
		t.Fatalf("ReleaseGeneratedReport: %v", err)
	}
	return id
}

func (fx withdrawalFixture) isReleased(t *testing.T, engagementID, reportID string) bool {
	t.Helper()
	r, err := fx.s.GetGeneratedReport(context.Background(), engagementID, reportID)
	if err != nil {
		t.Fatalf("GetGeneratedReport: %v", err)
	}
	return r.ReleasedAt != nil
}

// reportEvents returns the lifecycle events recorded for reportID, newest first.
func (fx withdrawalFixture) reportEvents(t *testing.T, engagementID, reportID string) []AuditEvent {
	t.Helper()
	all, err := fx.s.ListAuditEvents(context.Background(), AuditEventFilter{EngagementID: engagementID}, "", 200)
	if err != nil {
		t.Fatalf("ListAuditEvents: %v", err)
	}
	var mine []AuditEvent
	for _, e := range all {
		if e.SubjectID == reportID &&
			(e.Action == auditActionReportReleased || e.Action == auditActionReportWithdrawn) {
			mine = append(mine, e)
		}
	}
	return mine
}

func detailOf(t *testing.T, e AuditEvent) map[string]any {
	t.Helper()
	if e.Detail == nil {
		return map[string]any{}
	}
	return e.Detail
}

// TestReleaseAndWithdrawAreAudited is contract 1, for every report: until now a release left its
// trace on the row itself and a withdrawal cleared that trace and left nothing, so "who un-published
// the document the client had already downloaded" had no answer anywhere.
func TestReleaseAndWithdrawAreAudited(t *testing.T) {
	fx := newWithdrawalFixture(t)
	full := fx.released(t, fx.engagement, domain.ReportDocumentKindFull)

	events := fx.reportEvents(t, fx.engagement, full)
	if len(events) != 1 || events[0].Action != auditActionReportReleased {
		t.Fatalf("after releasing, events = %+v, want exactly one %s", events, auditActionReportReleased)
	}
	if events[0].ActorUserID == nil || *events[0].ActorUserID != fx.releaser {
		t.Errorf("release event actor = %v, want the user who released (%s)", events[0].ActorUserID, fx.releaser)
	}
	if events[0].SubjectType != "generated_report" {
		t.Errorf("release event subject type = %q, want generated_report", events[0].SubjectType)
	}

	withdrawer := "withdrawer-1"
	insertRawUser(t, fx.s, withdrawer)
	if _, err := fx.s.WithdrawGeneratedReport(
		context.Background(), fx.engagement, full, &withdrawer); err != nil {
		t.Fatalf("WithdrawGeneratedReport: %v", err)
	}

	events = fx.reportEvents(t, fx.engagement, full)
	if len(events) != 2 {
		t.Fatalf("after withdrawing, events = %+v, want two", events)
	}
	var withdrawal *AuditEvent
	for i := range events {
		if events[i].Action == auditActionReportWithdrawn {
			withdrawal = &events[i]
		}
	}
	if withdrawal == nil {
		t.Fatalf("no %s event was recorded", auditActionReportWithdrawn)
	}
	if withdrawal.ActorUserID == nil || *withdrawal.ActorUserID != withdrawer {
		t.Errorf("withdrawal actor = %v, want %s", withdrawal.ActorUserID, withdrawer)
	}
	if got := detailOf(t, *withdrawal)["caused_by_report_id"]; got != nil {
		t.Errorf("a withdrawal someone actually performed names a cause (%v): that field is what tells "+
			"a gesture from a consequence", got)
	}
}

// TestWithdrawingAFullReportTakesReleasedSummariesWithIt is contract 2, with one case per thing the
// cascade must and must not touch. The case that decides is the first: a report withdrawn because a
// finding was wrong, with a summary still circulating that says how many were fixed.
func TestWithdrawingAFullReportTakesReleasedSummariesWithIt(t *testing.T) {
	fx := newWithdrawalFixture(t)

	full := fx.released(t, fx.engagement, domain.ReportDocumentKindFull)
	releasedSummary := fx.released(t, fx.engagement, domain.ReportDocumentKindRetestSummary)
	secondSummary := fx.released(t, fx.engagement, domain.ReportDocumentKindRetestSummary)
	unreleasedSummary := fx.ready(t, fx.engagement, domain.ReportDocumentKindRetestSummary)
	otherEngagementSummary := fx.released(t, fx.other, domain.ReportDocumentKindRetestSummary)
	otherFull := fx.released(t, fx.engagement, domain.ReportDocumentKindFull)

	withdrawer := "withdrawer-1"
	insertRawUser(t, fx.s, withdrawer)
	if _, err := fx.s.WithdrawGeneratedReport(
		context.Background(), fx.engagement, full, &withdrawer); err != nil {
		t.Fatalf("WithdrawGeneratedReport: %v", err)
	}

	for _, tc := range []struct {
		name, engagementID, reportID string
		wantReleased                 bool
	}{
		{"the full report withdrawn", fx.engagement, full, false},
		{"a released summary of the same engagement", fx.engagement, releasedSummary, false},
		{"a second released summary", fx.engagement, secondSummary, false},
		{"a summary nobody released", fx.engagement, unreleasedSummary, false},
		{"a released summary of another engagement", fx.other, otherEngagementSummary, true},
		{"another full report of the same engagement", fx.engagement, otherFull, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := fx.isReleased(t, tc.engagementID, tc.reportID); got != tc.wantReleased {
				t.Errorf("released = %v, want %v", got, tc.wantReleased)
			}
		})
	}

	// Contract 3: each cascaded withdrawal has its own event, naming what caused it.
	for _, id := range []string{releasedSummary, secondSummary} {
		events := fx.reportEvents(t, fx.engagement, id)
		var withdrawal *AuditEvent
		for i := range events {
			if events[i].Action == auditActionReportWithdrawn {
				withdrawal = &events[i]
			}
		}
		if withdrawal == nil {
			t.Fatalf("summary %s was withdrawn with no event of its own", id)
		}
		if got := detailOf(t, *withdrawal)["caused_by_report_id"]; got != full {
			t.Errorf("cascaded withdrawal of %s names cause %v, want %s: reading the trail afterwards, "+
				"that is the difference between a gesture and a consequence", id, got, full)
		}
	}

	// And the summary nobody released was never withdrawn, so it has no withdrawal event either.
	for _, e := range fx.reportEvents(t, fx.engagement, unreleasedSummary) {
		if e.Action == auditActionReportWithdrawn {
			t.Error("a summary that was never released produced a withdrawal event")
		}
	}
}

// TestWithdrawingASummaryTouchesNothingElse is contract 3's other half, and the one that keeps the
// cascade from being a rule about withdrawals in general.
func TestWithdrawingASummaryTouchesNothingElse(t *testing.T) {
	fx := newWithdrawalFixture(t)
	full := fx.released(t, fx.engagement, domain.ReportDocumentKindFull)
	summaryA := fx.released(t, fx.engagement, domain.ReportDocumentKindRetestSummary)
	summaryB := fx.released(t, fx.engagement, domain.ReportDocumentKindRetestSummary)

	if _, err := fx.s.WithdrawGeneratedReport(
		context.Background(), fx.engagement, summaryA, &fx.releaser); err != nil {
		t.Fatalf("WithdrawGeneratedReport: %v", err)
	}

	if fx.isReleased(t, fx.engagement, summaryA) {
		t.Error("the summary asked for was not withdrawn")
	}
	if !fx.isReleased(t, fx.engagement, full) {
		t.Error("withdrawing a summary withdrew the full report: nothing propagates upwards")
	}
	if !fx.isReleased(t, fx.engagement, summaryB) {
		t.Error("withdrawing a summary withdrew another summary")
	}

	// Releasing never propagates either, in any direction.
	if _, err := fx.s.ReleaseGeneratedReport(
		context.Background(), fx.engagement, summaryA, &fx.releaser, ""); err != nil {
		t.Fatalf("re-release: %v", err)
	}
	newSummary := fx.ready(t, fx.engagement, domain.ReportDocumentKindRetestSummary)
	if _, err := fx.s.ReleaseGeneratedReport(
		context.Background(), fx.engagement, full, &fx.releaser, ""); err != nil {
		t.Fatalf("re-release full: %v", err)
	}
	if fx.isReleased(t, fx.engagement, newSummary) {
		t.Error("releasing the full report released a summary nobody released")
	}
}

// TestCascadeIsAllOrNothing is contract 4. The cascade turns one gesture into several state changes,
// so a partial one is the worst outcome available: a full report withdrawn while a summary quoting
// its numbers stays up, or the reverse, with nothing in the trail to say which happened.
//
// The failure is forced at the audit write of the second summary -- in the middle of the cascade,
// after two documents have already been updated -- by a trigger this test installs on audit_event.
// No seam in the product: what is being asserted is that the transaction is the unit, and a trigger
// makes the database refuse one write exactly the way a real constraint would.
func TestCascadeIsAllOrNothing(t *testing.T) {
	ctx := context.Background()
	fx := newWithdrawalFixture(t)

	full := fx.released(t, fx.engagement, domain.ReportDocumentKindFull)
	summaryA := fx.released(t, fx.engagement, domain.ReportDocumentKindRetestSummary)
	summaryB := fx.released(t, fx.engagement, domain.ReportDocumentKindRetestSummary)

	// Ordered by id in the cascade, so the later of the two is the one that fails, and the earlier one
	// has already been written by then.
	later := summaryB
	if summaryA > summaryB {
		later = summaryA
	}
	// G202: the id is spelled into the statement because SQLite refuses a bound parameter inside a
	// trigger body. It is a ULID this test created three lines up, never input.
	//nolint:gosec
	trigger := `CREATE TRIGGER refuse_one_audit_write BEFORE INSERT ON audit_event
		WHEN NEW.subject_id = '` + later + `'
		BEGIN SELECT RAISE(ABORT, 'forced audit failure'); END`
	if _, err := fx.s.db.ExecContext(ctx, trigger); err != nil {
		t.Fatalf("install the trigger: %v", err)
	}

	// Reported, not fatal: what the failure has to say is both that the call lied and what it left
	// behind, and stopping here would hide the second half -- which is the half about rollback.
	if _, err := fx.s.WithdrawGeneratedReport(ctx, fx.engagement, full, &fx.releaser); err == nil {
		t.Error("the withdrawal reported success although one of its own audit writes was refused")
	}

	for _, tc := range []struct{ name, id string }{
		{"the full report", full},
		{"the first summary", summaryA},
		{"the second summary", summaryB},
	} {
		if !fx.isReleased(t, fx.engagement, tc.id) {
			t.Errorf("%s was withdrawn although the transaction failed: a half-done cascade leaves a "+
				"document contradicting another with nothing in the trail to say so", tc.name)
		}
	}

	// And no trace of a withdrawal that did not happen.
	for _, id := range []string{full, summaryA, summaryB} {
		for _, e := range fx.reportEvents(t, fx.engagement, id) {
			if e.Action == auditActionReportWithdrawn {
				t.Errorf("a withdrawal event survived the rolled-back transaction for %s", id)
			}
		}
	}
}

// TestVersionHistoryListsOnlyFullReports is contract 7's first half. ListReleasedReportVersions
// feeds the version-history table printed inside the full report, and a released summary would walk
// in there as a version of the report -- a document telling a client it is version 3 of something
// whose version 2 was a different document entirely.
//
// The summary is not a version of the report. That it circulated at all is in the audit trail this
// task adds, which is where that belongs.
func TestVersionHistoryListsOnlyFullReports(t *testing.T) {
	fx := newWithdrawalFixture(t)
	fx.released(t, fx.engagement, domain.ReportDocumentKindFull)
	fx.released(t, fx.engagement, domain.ReportDocumentKindRetestSummary)
	fx.released(t, fx.engagement, domain.ReportDocumentKindFull)

	versions, err := fx.s.ListReleasedReportVersions(context.Background(), fx.engagement)
	if err != nil {
		t.Fatalf("ListReleasedReportVersions: %v", err)
	}
	if len(versions) != 2 {
		t.Errorf("version history has %d entries, want 2: the released summary is not a version of the "+
			"report, and a client reading \"version 3\" would be counting a document they were never "+
			"told about", len(versions))
	}
}

// TestWithdrawingSomethingNeverReleasedDoesNothing is task WITHDRAW-ONLY-WHAT-WAS-RELEASED.
//
// Before the cascade existed, withdrawing a report nobody had released was an UPDATE nulling two
// already-null columns: harmless, and never tested for that reason. With the cascade it became a
// gesture that withdraws every released summary of the engagement and writes a withdrawal event for
// a document that was never in circulation -- and DELETE on a release is exactly the kind of route a
// script or a re-sent request calls twice.
func TestWithdrawingSomethingNeverReleasedDoesNothing(t *testing.T) {
	ctx := context.Background()
	fx := newWithdrawalFixture(t)

	neverReleased := fx.ready(t, fx.engagement, domain.ReportDocumentKindFull)
	summaryA := fx.released(t, fx.engagement, domain.ReportDocumentKindRetestSummary)
	summaryB := fx.released(t, fx.engagement, domain.ReportDocumentKindRetestSummary)

	withdrawer := "withdrawer-1"
	insertRawUser(t, fx.s, withdrawer)
	if _, err := fx.s.WithdrawGeneratedReport(ctx, fx.engagement, neverReleased, &withdrawer); err != nil {
		t.Fatalf("WithdrawGeneratedReport: %v", err)
	}

	for _, tc := range []struct{ name, id string }{
		{"the first summary", summaryA},
		{"the second summary", summaryB},
	} {
		if !fx.isReleased(t, fx.engagement, tc.id) {
			t.Errorf("%s was withdrawn by a gesture on a report that was never released: the cascade "+
				"fired for a document nobody had put in circulation", tc.name)
		}
	}
	for _, id := range []string{neverReleased, summaryA, summaryB} {
		for _, e := range fx.reportEvents(t, fx.engagement, id) {
			if e.Action == auditActionReportWithdrawn {
				t.Errorf("a withdrawal event was recorded for %s although nothing was withdrawn: on a "+
					"trail that exists to say who took what out of circulation, that is a false entry", id)
			}
		}
	}
}

// TestWithdrawingTwiceRecordsOneEvent is the repeated call, which is the shape that actually reaches
// this code: the same DELETE arriving twice must not make the second one a second withdrawal.
func TestWithdrawingTwiceRecordsOneEvent(t *testing.T) {
	ctx := context.Background()
	fx := newWithdrawalFixture(t)

	full := fx.released(t, fx.engagement, domain.ReportDocumentKindFull)
	summary := fx.released(t, fx.engagement, domain.ReportDocumentKindRetestSummary)

	withdrawer := "withdrawer-1"
	insertRawUser(t, fx.s, withdrawer)
	for i := 0; i < 2; i++ {
		if _, err := fx.s.WithdrawGeneratedReport(ctx, fx.engagement, full, &withdrawer); err != nil {
			t.Fatalf("WithdrawGeneratedReport (call %d): %v", i+1, err)
		}
	}

	countWithdrawals := func(id string) int {
		n := 0
		for _, e := range fx.reportEvents(t, fx.engagement, id) {
			if e.Action == auditActionReportWithdrawn {
				n++
			}
		}
		return n
	}
	if got := countWithdrawals(full); got != 1 {
		t.Errorf("the full report has %d withdrawal events after two calls, want 1: the second call "+
			"asked for a state that was already true", got)
	}
	if got := countWithdrawals(summary); got != 1 {
		t.Errorf("the summary has %d withdrawal events after two calls on the report, want 1", got)
	}
}

// derefOrNil prints what a nullable column holds, never the address of the pointer holding it -- a
// failure message reading "released_by = 0x6fa13f1ae130" says nothing about what went wrong, which is
// what this one said before it was read.
func derefOrNil(v *string) string {
	if v == nil {
		return "<nil>"
	}
	return *v
}

// countRowsIn is these tests' own counter for the two tables a release writes into besides the
// report row itself.
func countRowsIn(t *testing.T, s *Store, query string, args ...any) int {
	t.Helper()
	var n int
	if err := s.db.QueryRowContext(context.Background(), query, args...).Scan(&n); err != nil {
		t.Fatalf("count: %v", err)
	}
	return n
}

// TestReleasingTwiceChangesNothingTheSecondTime is task RELEASE-ONLY-WHAT-IS-NOT-RELEASED, the
// mirror of the withdrawal one.
//
// Four separate things went wrong on a second release, and the test asserts all four because they
// fail independently: the delivery date of a document the client already holds became the date of
// the second call, the release notes were overwritten (with empty, when the second call carried
// none), the client was notified of a document that is not new, and the trail showed two releases of
// one delivery. The notification is the one that leaves the system.
func TestReleasingTwiceChangesNothingTheSecondTime(t *testing.T) {
	ctx := context.Background()
	fx := newWithdrawalFixture(t)
	report := fx.ready(t, fx.engagement, domain.ReportDocumentKindFull)

	first, err := fx.s.ReleaseGeneratedReport(ctx, fx.engagement, report, &fx.releaser, "Primeira entrega.")
	if err != nil {
		t.Fatalf("ReleaseGeneratedReport: %v", err)
	}

	other := "releaser-2"
	insertRawUser(t, fx.s, other)
	second, err := fx.s.ReleaseGeneratedReport(ctx, fx.engagement, report, &other, "")
	if err != nil {
		t.Fatalf("ReleaseGeneratedReport (second): %v", err)
	}

	// released_at cannot fail on its own here, and saying so is the point: both calls land inside the
	// same second, so a rewritten timestamp is identical to the original one. It stays because it
	// would catch a rewrite that moved the date further, and because the two assertions beside it --
	// the releaser and the notes, which change with the second call whatever the clock does -- are
	// what actually prove the row was not touched. Measured: with the guard removed, these two fail
	// and this one does not.
	if second.ReleasedAt == nil || *second.ReleasedAt != *first.ReleasedAt {
		t.Errorf("released_at after the second call = %s, want the first release's own %s: that date is "+
			"when the client got the document", derefOrNil(second.ReleasedAt), derefOrNil(first.ReleasedAt))
	}
	if second.ReleasedBy == nil || *second.ReleasedBy != fx.releaser {
		t.Errorf("released_by = %s, want the first releaser %q", derefOrNil(second.ReleasedBy), fx.releaser)
	}
	if second.ReleaseNotes != "Primeira entrega." {
		t.Errorf("release_notes = %q, want the first call's own: a second call with no notes must not "+
			"erase what was written about the delivery", second.ReleaseNotes)
	}

	notifications := countRowsIn(t, fx.s,
		`SELECT count(*) FROM notification WHERE type = ? AND subject_id = ?`,
		NotificationTypeReportReady, report)
	if notifications != 1 {
		t.Errorf("report_ready notifications = %d, want 1: the second call would reach the client as a "+
			"document that is not new", notifications)
	}

	releases := 0
	for _, e := range fx.reportEvents(t, fx.engagement, report) {
		if e.Action == auditActionReportReleased {
			releases++
		}
	}
	if releases != 1 {
		t.Errorf("release events = %d, want 1: one delivery, one release", releases)
	}
}

// TestReleasingAgainAfterAWithdrawalIsARealRelease is the other side, and the one that keeps the
// guard from being "never release twice": a document put back into circulation is a real delivery,
// with its own date, its own notification and its own event.
func TestReleasingAgainAfterAWithdrawalIsARealRelease(t *testing.T) {
	ctx := context.Background()
	fx := newWithdrawalFixture(t)
	report := fx.ready(t, fx.engagement, domain.ReportDocumentKindFull)

	first, err := fx.s.ReleaseGeneratedReport(ctx, fx.engagement, report, &fx.releaser, "Primeira entrega.")
	if err != nil {
		t.Fatalf("ReleaseGeneratedReport: %v", err)
	}
	if _, err := fx.s.WithdrawGeneratedReport(ctx, fx.engagement, report, &fx.releaser); err != nil {
		t.Fatalf("WithdrawGeneratedReport: %v", err)
	}
	again, err := fx.s.ReleaseGeneratedReport(ctx, fx.engagement, report, &fx.releaser, "Segunda entrega.")
	if err != nil {
		t.Fatalf("ReleaseGeneratedReport (after withdrawal): %v", err)
	}

	if again.ReleasedAt == nil {
		t.Fatal("the report was not released again after being withdrawn")
	}
	if *again.ReleasedAt < *first.ReleasedAt {
		t.Errorf("released_at after re-release = %v, want at or after the first one (%v)",
			*again.ReleasedAt, *first.ReleasedAt)
	}
	if again.ReleaseNotes != "Segunda entrega." {
		t.Errorf("release_notes = %q, want the re-release's own", again.ReleaseNotes)
	}

	if got := countRowsIn(t, fx.s,
		`SELECT count(*) FROM notification WHERE type = ? AND subject_id = ?`,
		NotificationTypeReportReady, report); got != 2 {
		t.Errorf("report_ready notifications = %d, want 2: a document put back into circulation is news "+
			"the client is meant to hear", got)
	}
	releases := 0
	for _, e := range fx.reportEvents(t, fx.engagement, report) {
		if e.Action == auditActionReportReleased {
			releases++
		}
	}
	if releases != 2 {
		t.Errorf("release events = %d, want 2", releases)
	}
}
