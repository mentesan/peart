package httpapi

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/mentesan/peart/internal/crypto"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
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
func RegisterPublishRoutes(
	r *Router, st *store.Store, master *crypto.MasterIdentity, evidenceRoot, renditionRoot string,
	notifySeverities ...domain.Severity,
) {
	r.HandleFunc("POST /findings/{findingId}/publish", Authenticated(),
		publishFindingHandler(st, master, evidenceRoot, renditionRoot, notifySeverities))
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
	st *store.Store, master *crypto.MasterIdentity, evidenceRoot, renditionRoot string, notifySeverities []domain.Severity,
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

		writeJSON(w, http.StatusOK, publishResponse{
			Revision:      newFindingRevisionResponse(result.Revision),
			ChangedFields: nonNilStrings(result.ChangedFields),
			Unchanged:     !result.Created,
		})
	}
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
