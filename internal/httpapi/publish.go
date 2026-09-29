// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/mentesan/peart/internal/crypto"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
	"github.com/mentesan/peart/internal/webhook"
)

// RegisterPublishRoutes registers task 5.7's three routes: publish the working copy as a new
// revision, list a finding's revisions, and diff one revision against its predecessor. Like the
// finding routes (finding.go), these are Authenticated() rather than AdminOnly(): publishing is
// part of the same "achados... nos engajamentos aos quais está vinculado" grant docs/prd.md gives a
// pentester, and requireFinding is what turns that into "a member of the right engagement," on this
// flat, engagement-independent path exactly as it does for GET and PATCH /findings/{findingId}.
//
// master, evidenceRoot and renditionRoot exist only for the publish route: task 7.4's rendition
// wiring, docs/data-model.md section 6 invariant 9's "finding evidence at publication" half. list
// and diff need none of that.
//
// notifySeverities is task NOTIFICATIONS-1's own config-resolved trigger list
// (config.Config.NotifySeverities), threaded through to store.Publish exactly like master and the
// two roots above: variadic, so every pre-existing caller of this function (test harnesses that
// have nothing to do with notifications) keeps compiling unchanged and simply never notifies.
//
// dispatcher and portalPublicURL are task NOTIFICATIONS-3's own outbound push: dispatcher is never
// invoked, and portalPublicURL never read, unless a publish actually writes a notification row --
// see publishFindingHandler's own doc comment for exactly when that is and how it stays off the
// response path.
func RegisterPublishRoutes(
	r *Router, st *store.Store, master *crypto.MasterIdentity, evidenceRoot, renditionRoot string,
	dispatcher webhook.Dispatcher, portalPublicURL string, notifySeverities ...domain.Severity,
) {
	r.HandleFunc("POST /findings/{findingId}/publish", Authenticated(),
		publishFindingHandler(st, master, evidenceRoot, renditionRoot, dispatcher, portalPublicURL, notifySeverities))
	r.HandleFunc("GET /findings/{findingId}/revisions", Authenticated(), listFindingRevisionsHandler(st))
	r.HandleFunc("GET /findings/{findingId}/revisions/{number}/diff", Authenticated(), diffFindingRevisionHandler(st))
}

// publishRequestBody is the publish route's optional request body: api/openapi.yaml declares the
// whole body optional (no "required: true" on requestBody, and "note" itself is not required
// either), so a caller that sends nothing at all must publish with an empty note, not a validation
// error.
type publishRequestBody struct {
	Note string `json:"note"`
}

// publishResponse is the publish route's response shape: the revision (existing or newly created),
// the diff against whatever was published before, and whether anything was actually created.
type publishResponse struct {
	Revision      findingRevisionResponse `json:"revision"`
	ChangedFields []string                `json:"changed_fields"`
	Unchanged     bool                    `json:"unchanged"`
}

// revisionDiffResponse is GET .../revisions/{number}/diff's response shape. FromNumber is 0 when
// number is a finding's first revision -- there is no revision 0, ever, so 0 unambiguously means
// "no predecessor to diff against," the same case store.Publish itself reports with a nil
// ChangedFields on a first publish (see PublishResult's own doc comment).
type revisionDiffResponse struct {
	FromNumber    int      `json:"from_number"`
	ToNumber      int      `json:"to_number"`
	ChangedFields []string `json:"changed_fields"`
}

func nonNilStrings(fields []string) []string {
	if fields == nil {
		return []string{}
	}
	return fields
}

func publishFindingHandler(
	st *store.Store, master *crypto.MasterIdentity, evidenceRoot, renditionRoot string,
	dispatcher webhook.Dispatcher, portalPublicURL string, notifySeverities []domain.Severity,
) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, prob, ok := requireRole(r)
		if !ok {
			WriteProblem(w, prob)
			return
		}

		findingID := r.PathValue("findingId")
		f, err := requireFinding(r.Context(), st, actor, findingID)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		var body publishRequestBody
		if err := decodeJSON(r, &body); err != nil && !errors.Is(err, io.EOF) {
			WriteProblem(w, ValidationFailed("invalid request body", nil))
			return
		}

		userID := actor.UserID
		result, err := st.Publish(r.Context(), f.EngagementID, findingID, body.Note, &userID, notifySeverities...)
		if err != nil {
			if errors.Is(err, domain.ErrIncompleteSnapshot) {
				// err.Error() here would be store.Publish's own wrap chain ("store: publish finding
				// <id> in engagement <id>: store: transaction: ..."), an internal-detail leak
				// CLAUDE.md invariant 18 forbids -- errors.As reaches the safe field list directly,
				// domain.IncompleteSnapshotError's own doc comment explains why that split exists.
				var incomplete *domain.IncompleteSnapshotError
				var fields []FieldError
				if errors.As(err, &incomplete) {
					for _, field := range incomplete.Missing {
						fields = append(fields, FieldError{
							Field: field, Code: "required", Message: field + " is required to publish this finding",
						})
					}
				}
				WriteProblem(w, ValidationFailed("finding is missing required content", fields))
				return
			}
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		// Renditions refresh on every successful publish, not only when Created is true: an
		// annotation-only edit (shapes are not part of the snapshot hash Publish compares) can
		// leave a finding's text unchanged while still making its evidence images stale. This runs
		// after Publish has already committed and never undoes it -- see GenerateRenditions' own
		// doc comment for why -- so a failure here is logged, not returned to the caller, who
		// already has the publish they asked for.
		if err := st.GenerateRenditions(
			r.Context(), f.EngagementID, findingID, result.Revision.ID, master, evidenceRoot, renditionRoot,
		); err != nil {
			slog.ErrorContext(r.Context(), "generate renditions after publish",
				"engagement_id", f.EngagementID, "finding_id", findingID, "error", err)
		}

		// Task NOTIFICATIONS-3: the same condition store.Publish already checked, inside its own
		// transaction, before deciding whether to write a notification row (severityNotifies,
		// notification.go) -- recomputed here from result.Finding, the row Publish itself just
		// returned, rather than adding a second return value to PublishResult for it. Created false
		// means an unchanged republish wrote no new revision and so no notification either (Publish's
		// own doc comment); Created true with a severity outside notifySeverities is a real publish
		// that simply does not meet the configured bar. Fired only when both hold.
		if result.Created && severityEligibleForWebhook(effectivePublishSeverity(result.Finding), notifySeverities) {
			dispatchFindingPublishedWebhook(
				r.Context(), st, dispatcher, f.EngagementID, findingID, result.Finding.DisplayID,
				effectivePublishSeverity(result.Finding), portalPublicURL,
			)
		}

		writeJSON(w, http.StatusOK, publishResponse{
			Revision:      newFindingRevisionResponse(result.Revision),
			ChangedFields: nonNilStrings(result.ChangedFields),
			Unchanged:     !result.Created,
		})
	}
}

// effectivePublishSeverity mirrors internal/store's own unexported effectiveSeverity
// (notification.go): severity_adjusted when the pentester has set one, else the finding's own
// severity -- the same value store.Publish itself already checked, inside its own transaction,
// against notifySeverities before deciding whether to write a notification row. Recomputed here
// rather than exported from store: the two computations read the exact same inputs (result.Finding,
// the same notifySeverities list this handler already has), so duplicating three lines is simpler
// than adding a second return value to PublishResult only this one caller would ever read.
func effectivePublishSeverity(f store.Finding) domain.Severity {
	if f.SeverityAdjusted != nil {
		return *f.SeverityAdjusted
	}
	return f.Severity
}

// severityEligibleForWebhook mirrors internal/store's own unexported severityNotifies
// (notification.go): whether sev is in notifySeverities. See effectivePublishSeverity's own doc
// comment for why this is a small, deliberate duplication rather than an exported store function.
func severityEligibleForWebhook(sev domain.Severity, notifySeverities []domain.Severity) bool {
	for _, s := range notifySeverities {
		if s == sev {
			return true
		}
	}
	return false
}

// dispatchFindingPublishedWebhook fires the outbound notification webhook (task NOTIFICATIONS-3)
// for a finding_published event, entirely inside its own background goroutine on a context
// detached from the request that triggered it (context.WithoutCancel) -- including the engagement
// lookup this event's own engagement_code field needs, not only the HTTP call itself, so nothing
// this function does can ever add latency to, or fail, publishFindingHandler's own response. A
// failure at either step -- resolving the engagement, or the dispatch itself -- is logged; only a
// failed dispatch is also audited (Action "notification.webhook_failed"), matching the ticket's own
// "a falha é logada e auditada, nunca propagada": the notification row already committed inside
// store.Publish's own transaction is the durable record, so nothing here is lost either way.
// dispatcher == nil (only ever AllRoutePatterns' registration-only path, never a real server -- see
// RegisterPublishRoutes' own doc comment) is a no-op, the same as webhook.Noop.
func dispatchFindingPublishedWebhook(
	ctx context.Context, st *store.Store, dispatcher webhook.Dispatcher,
	engagementID, findingID, displayID string, severity domain.Severity, portalPublicURL string,
) {
	if dispatcher == nil {
		return
	}
	bg := context.WithoutCancel(ctx)
	go func() {
		eng, err := st.GetEngagement(bg, engagementID)
		if err != nil {
			slog.ErrorContext(bg, "webhook: resolve engagement for finding_published event",
				"engagement_id", engagementID, "finding_id", findingID, "error", err)
			return
		}

		sevStr := string(severity)
		displayIDCopy := displayID
		event := webhook.Event{
			Type: webhook.TypeFindingPublished, EngagementCode: eng.Code,
			DisplayID: &displayIDCopy, Severity: &sevStr,
			OccurredAt: time.Now().UTC().Format(time.RFC3339),
			URL:        portalFindingURL(portalPublicURL, findingID),
		}
		if err := dispatcher.Dispatch(bg, event); err != nil {
			slog.ErrorContext(bg, "webhook: dispatch finding_published event failed",
				"engagement_id", engagementID, "finding_id", findingID, "error", err)
			_, _ = st.RecordAuditEvent(bg, store.AuditEventInput{
				Surface: store.AuditSurfaceInternal, ActorKind: store.AuditActorSystem,
				Action: "notification.webhook_failed", SubjectType: "finding", SubjectID: findingID,
				EngagementID: &engagementID, EngagementCode: &eng.Code,
				Result: store.AuditResultFailure,
				Detail: map[string]any{"type": webhook.TypeFindingPublished},
			})
		}
	}()
}

// portalFindingURL builds the client portal's own link to findingID, the same
// "PublicURL + a fixed page + query" shape config.SurfaceConfig.EnrollURL already establishes for
// an enrollment link -- "" when portalPublicURL is unconfigured, exactly like EnrollURL's own
// ok == false case, so an unconfigured portal.public_url degrades to an event with no link rather
// than refusing to dispatch at all.
func portalFindingURL(portalPublicURL, findingID string) string {
	if portalPublicURL == "" {
		return ""
	}
	return portalPublicURL + "/finding.html?" + url.Values{"id": {findingID}}.Encode()
}

func listFindingRevisionsHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, prob, ok := requireRole(r)
		if !ok {
			WriteProblem(w, prob)
			return
		}

		findingID := r.PathValue("findingId")
		f, err := requireFinding(r.Context(), st, actor, findingID)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		revs, err := st.ListFindingRevisions(r.Context(), f.EngagementID, findingID)
		if err != nil {
			WriteProblem(w, InternalError(r.Context(), err))
			return
		}

		items := make([]findingRevisionResponse, len(revs))
		for i, rev := range revs {
			items[i] = newFindingRevisionResponse(rev)
		}
		writeJSON(w, http.StatusOK, items)
	}
}

// diffFindingRevisionHandler diffs the revision numbered {number} against number-1, both already
// scoped to the finding and engagement requireFinding resolved -- neither GetFindingRevisionByNumber
// call takes anything from the path beyond the finding id and the number itself, so there is no way
// for a caller to name a revision belonging to a different finding.
func diffFindingRevisionHandler(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, prob, ok := requireRole(r)
		if !ok {
			WriteProblem(w, prob)
			return
		}

		findingID := r.PathValue("findingId")
		f, err := requireFinding(r.Context(), st, actor, findingID)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		number, err := strconv.Atoi(r.PathValue("number"))
		if err != nil || number < 1 {
			WriteProblem(w, ValidationFailed("number must be a positive integer", []FieldError{
				{Field: "number", Code: "invalid", Message: "number must be a positive integer"},
			}))
			return
		}

		to, err := st.GetFindingRevisionByNumber(r.Context(), f.EngagementID, findingID, number)
		if err != nil {
			WriteProblem(w, storeErrorProblem(r.Context(), err))
			return
		}

		fromNumber := 0
		var changed []string
		if number > 1 {
			from, err := st.GetFindingRevisionByNumber(r.Context(), f.EngagementID, findingID, number-1)
			if err != nil {
				WriteProblem(w, storeErrorProblem(r.Context(), err))
				return
			}
			fromNumber = from.Number
			changed = domain.Diff(from.Snapshot, to.Snapshot)
		}

		writeJSON(w, http.StatusOK, revisionDiffResponse{
			FromNumber: fromNumber, ToNumber: to.Number, ChangedFields: nonNilStrings(changed),
		})
	}
}
