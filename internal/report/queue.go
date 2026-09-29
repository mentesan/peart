// SPDX-License-Identifier: AGPL-3.0-only

package report

import (
	"context"
	"fmt"
	"log/slog"
	"runtime/debug"
	"sync"

	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// job is everything a worker needs to run one generation end to end, so it never has to look
// anything up beyond what Submit already resolved.
type job struct {
	EngagementID string
	ReportID     string
	ProfileID    string
	Format       domain.ReportFormat
	// Kind is what the job produces: the engagement's report, or the retest summary. Separate from
	// Format because they answer different questions (ADR 0018) -- the summary is a PDF too.
	Kind domain.ReportDocumentKind
	// SummaryOfReportID is the full report the summary cites, resolved once when the row was created
	// and carried here so the generator prints exactly what was stored, never a second decision.
	SummaryOfReportID *string
	// Locale is whatever Submit's own caller requested, already resolved against the engagement's
	// own ReportLocale fallback by the time CreateGeneratedReport stored it -- reported directly:
	// this field did not exist before, so the request-chosen locale reached generated_report.locale
	// (visible in the API/UI) but never reached the render job itself, which resolved a language
	// from Profile.Locale/Engagement.ReportLocale alone (resolveLocale, model.go) as if nobody had
	// asked for anything in particular.
	Locale string
}

// Queue runs report generation asynchronously, bounded to a fixed number of concurrent renders:
// "a geração é a operação mais cara do sistema e um alvo natural de exaustão de recursos" is this
// task's own requirement, not an optimisation to add later. jobs is a bounded channel, not an
// unbounded goroutine per Submit call: a request that arrives once the backlog is already full does
// not block the caller and does not grow the backlog without limit -- the row Submit already created
// is marked failed immediately instead, with a reason safe to show as-is. Two separate limits are at
// work: workers (passed to NewQueue) bounds how many renders run at once, the expensive part;
// queueDepth bounds how many accepted-but-not-yet-started jobs may wait behind them.
type Queue struct {
	store            *store.Store
	render           *Client
	renditionRoot    string
	reportRoot       string
	installationRoot string
	jobs             chan job
	wg               sync.WaitGroup
}

// NewQueue starts workers goroutines, each pulling from a channel of depth queueDepth until Close is
// called. st persists state, render drives the sidecar (task 7.3's Client), renditionRoot and
// reportRoot are what LoadInput reads evidence renditions from and FinalizeGeneratedReport writes
// the finished artefact to -- both plaintext, both under a root the portal process can eventually
// read from too; see FinalizeGeneratedReport's own doc comment for why the report itself is never
// encrypted. installationRoot is the same root RegisterInstallationSettingsRoutes and
// RegisterEngagementImageRoutes write cover/header images under -- LoadInput's own Part C3 addition,
// reading whichever one this document resolves to.
func NewQueue(st *store.Store, render *Client, renditionRoot, reportRoot, installationRoot string, workers, queueDepth int) *Queue {
	q := &Queue{
		store: st, render: render,
		renditionRoot: renditionRoot, reportRoot: reportRoot, installationRoot: installationRoot,
		jobs: make(chan job, queueDepth),
	}
	for i := 0; i < workers; i++ {
		q.wg.Add(1)
		go q.worker()
	}
	return q
}

// reasonInterrupted is what a report left mid-generation by a process that died says afterwards. It
// names what happened and what to do, and nothing else: the process coming up has no idea whether the
// previous one ended in a panic, a systemctl restart or a power cut, and guessing would put a cause in
// front of a pentester that nobody established.
const reasonInterrupted = "a geração foi interrompida antes de terminar; gere o relatório novamente"

// FailInterruptedReports marks every report still pending as failed, and returns how many it moved.
//
// The queue lives in memory, so at the instant a process starts there is no job running anywhere by
// construction: every pending row in the database belongs to an execution that no longer exists.
// Without this they stay pending forever, which the interface shows as "generating" -- observed in
// production, where a report interrupted by a crash went on generating for good while new ones
// completed beside it.
//
// It has to run before the queue accepts work. A report submitted afterwards is a legitimate pending
// one and must never be reached by this; the caller ordering, not a timestamp, is what keeps that
// true, which is why this is its own call and not something NewQueue does on the way up.
//
// Interrupted is not resumed, only reported. Resuming would need the job to be rebuildable from the
// database, which is a different decision.
//
// Not audited, because the transition it makes is not: FinalizeGeneratedReport records
// generated_report.ready, and MarkReportFailed records nothing at all. Auditing this one failure while
// every ordinary generation failure goes unrecorded would make the trail say something untrue about
// which failures it knows.
func FailInterruptedReports(ctx context.Context, st *store.Store) (int, error) {
	return st.FailPendingReports(ctx, reasonInterrupted)
}

func (q *Queue) worker() {
	defer q.wg.Done()
	for j := range q.jobs {
		q.runGuarded(context.Background(), j)
	}
}

// runGuarded is run with a panic of its own contained to the one job that caused it.
//
// A panic inside run climbs out of this goroutine and ends the process, taking the internal surface
// down with it -- every route, for every engagement, because of one report. That is what a hardened
// install met: pdfcpu panicked on a home directory it could not create, and the surface restarted on
// every attempt (task PDF-FAILURE-DOES-NOT-TAKE-THE-PROCESS). The commit before this one removed that
// particular panic; this exists because it will not be the last. A corrupt piece of evidence or an
// HTML shape nobody anticipated would reach the same end through the same path.
//
// It recovers, records the panic with its stack in the local log, marks that report failed, and
// returns so the worker takes the next job. It does not retry and it does not continue the job: a
// recover that carries on runs the rest of a function whose invariants were just violated, which is
// how a crash becomes silent corruption.
//
// The reason the client is given is the same generic one every other failure uses. The panic value
// and the stack name the library, the file and the line, and none of that belongs in a message a
// pentester reads -- docs/ux-flows.md section 8, and the same split the render sidecar already makes
// between what it answers and what it logs.
func (q *Queue) runGuarded(ctx context.Context, j job) {
	defer func() {
		r := recover()
		if r == nil {
			return
		}
		slog.ErrorContext(ctx, "report generation panicked",
			"report_id", j.ReportID, "engagement_id", j.EngagementID,
			"panic", fmt.Sprint(r), "stack", string(debug.Stack()))
		if markErr := q.store.MarkReportFailed(ctx, j.EngagementID, j.ReportID, reasonGenerationFailed); markErr != nil {
			slog.ErrorContext(ctx, "mark report failed after panic",
				"report_id", j.ReportID, "engagement_id", j.EngagementID, "error", markErr)
		}
	}()
	q.run(ctx, j)
}

// reasonGenerationFailed is what a pentester reads when a report generation ended in a panic. It says
// no more than the other reasons in this file do, on purpose: a panic's value and stack name a
// library, a path and a line, and the report list is not where those belong.
const reasonGenerationFailed = "falha ao gerar o relatório"

// Close stops accepting new jobs and waits for every already-admitted one to finish running. It
// does not cancel a render already in progress.
func (q *Queue) Close() {
	close(q.jobs)
	q.wg.Wait()
}

// Submit accepts a new generation request. It validates profileID by loading it -- a caller naming
// a profile that does not exist gets an error before anything is written, the 422 api/openapi.yaml
// declares for this route -- then creates the pending row docs/ux-flows.md section 8's polling loop
// needs to exist from the instant the route answers 202, and hands the job to a worker if one is
// free.
//
// A full backlog does not block Submit's caller: the row already created is marked failed
// immediately, with a reason the caller can show to a pentester as-is, rather than leaving a pending
// row that would never actually run.
func (q *Queue) Submit(
	ctx context.Context, engagementID, profileID string, format domain.ReportFormat,
	kind domain.ReportDocumentKind, locale string, requestedBy *string,
) (store.GeneratedReport, error) {
	profile, err := q.store.GetReportProfile(ctx, profileID)
	if err != nil {
		return store.GeneratedReport{}, fmt.Errorf("report: submit: %w", err)
	}

	report, err := q.store.CreateGeneratedReport(
		ctx, engagementID, &profileID, profile.Name, format, kind, locale, requestedBy)
	if err != nil {
		return store.GeneratedReport{}, fmt.Errorf("report: submit: %w", err)
	}

	select {
	case q.jobs <- job{
		EngagementID: engagementID, ReportID: report.ID, ProfileID: profileID, Format: format,
		Kind: report.DocumentKind, SummaryOfReportID: report.SummaryOfReportID, Locale: report.Locale,
	}:
	default:
		const reason = "fila de geração cheia, tente novamente em alguns minutos"
		if err := q.store.MarkReportFailed(ctx, engagementID, report.ID, reason); err != nil {
			return store.GeneratedReport{}, fmt.Errorf("report: submit: mark queue-full failure: %w", err)
		}
		report.Status, report.Error = domain.ReportStatusFailed, reason
	}

	return report, nil
}

// summaryReference turns the id frozen on the summary's own row into what the document prints. It
// reads the referenced report rather than deciding anything: the choice was made once, inside the
// transaction that created the row (CreateGeneratedReport), and this is the same report by
// construction -- which is what ADR 0018 means by the stored reference and the printed one being the
// same. Nil id, nil reference, and the document says so in writing.
func (q *Queue) summaryReference(ctx context.Context, j job) (*SummaryReference, error) {
	if j.SummaryOfReportID == nil {
		return nil, nil
	}
	referenced, err := q.store.GetGeneratedReport(ctx, j.EngagementID, *j.SummaryOfReportID)
	if err != nil {
		return nil, fmt.Errorf("report: load the referenced full report %s: %w", *j.SummaryOfReportID, err)
	}
	ref := &SummaryReference{
		ID:          referenced.ID,
		Format:      string(referenced.Format),
		GeneratedAt: referenced.GeneratedAt,
	}
	if referenced.SHA256 != nil {
		ref.SHA256 = *referenced.SHA256
	}
	return ref, nil
}

// run executes one job end to end: load, resolve, render, persist. Every failure path ends in
// MarkReportFailed with a reason safe to show a pentester -- docs/ux-flows.md section 8, "sem expor
// caminho de arquivo, versão de ferramenta ou detalhe interno" -- while the real error goes to the
// server log, the same split publish.go's own rendition-generation error handling already uses.
func (q *Queue) run(ctx context.Context, j job) {
	fail := func(reason string, err error) {
		slog.ErrorContext(ctx, "report generation failed",
			"report_id", j.ReportID, "engagement_id", j.EngagementID, "error", err)
		if markErr := q.store.MarkReportFailed(ctx, j.EngagementID, j.ReportID, reason); markErr != nil {
			slog.ErrorContext(ctx, "mark report failed",
				"report_id", j.ReportID, "engagement_id", j.EngagementID, "error", markErr)
		}
	}

	in, assets, revisionIDs, err :=
		LoadInput(ctx, q.store, j.EngagementID, j.ProfileID, j.ReportID, q.renditionRoot, q.installationRoot)
	if err != nil {
		fail("não foi possível carregar os dados do engajamento", err)
		return
	}
	in.RequestLocale = j.Locale

	doc := Resolve(in)

	// assets (staged evidence renditions) is only ever consumed by the PDF path, the one format
	// whose output actually embeds images; the other three are text or a spreadsheet, and LoadInput
	// loading it regardless is a deliberately simple, single code path rather than a parameter that
	// would only ever be conditionally populated for one of four formats.
	var artifact []byte
	switch {
	// The kind is asked before the format, because it is the kind that decides what document this is
	// (ADR 0018): the summary is a PDF as well, so a switch on format alone would render the full
	// report for it. Its reference comes off the row, decided when the job was accepted, so nothing
	// here chooses it a second time.
	case j.Kind == domain.ReportDocumentKindRetestSummary:
		var ref *SummaryReference
		ref, err = q.summaryReference(ctx, j)
		if err != nil {
			fail("não foi possível resolver o relatório completo referenciado", err)
			return
		}
		artifact, err = q.render.RenderSummary(ctx, doc, ref)
		if err != nil {
			fail("falha ao gerar o PDF", err)
			return
		}
	case j.Format == domain.ReportFormatPDF:
		artifact, err = q.render.Render(ctx, doc, assets)
		if err != nil {
			fail("falha ao gerar o PDF", err)
			return
		}
	case j.Format == domain.ReportFormatXLSX:
		artifact, err = GenerateXLSX(doc)
		if err != nil {
			fail("falha ao gerar a planilha", err)
			return
		}
	case j.Format == domain.ReportFormatMarkdown:
		text, genErr := GenerateMarkdown(doc)
		if genErr != nil {
			fail("falha ao gerar o markdown", genErr)
			return
		}
		artifact = []byte(text)
	case j.Format == domain.ReportFormatKit:
		text, genErr := GenerateKit(doc)
		if genErr != nil {
			fail("falha ao gerar o kit de montagem", genErr)
			return
		}
		artifact = []byte(text)
	default:
		fail("este formato ainda não é suportado", fmt.Errorf("report: format %q not implemented", j.Format))
		return
	}

	if _, err := q.store.FinalizeGeneratedReport(ctx, j.EngagementID, j.ReportID, artifact, revisionIDs, q.reportRoot); err != nil {
		fail("falha ao salvar o relatório gerado", err)
		return
	}
}
