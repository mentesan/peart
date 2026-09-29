// SPDX-License-Identifier: AGPL-3.0-only

package portal

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/mentesan/peart/internal/store"
)

// PortalDeclarationStore is everything this surface may do with the writable connection, and no
// more (ADR 0021, decision 6).
//
// A narrow interface rather than *store.Store, the same shape PortalSessionStore already
// establishes: the portal's read connection stays mode=ro and cannot write at all, and what reaches
// the writable one is this fixed set of methods. Anyone widening the portal's write surface has to
// add a method here, in a file whose whole subject is that boundary, rather than gaining it by
// accident through a handle that can already do everything.
type PortalDeclarationStore interface {
	DeclareClientFix(
		ctx context.Context, in store.ClientFixDeclarationInput, now time.Time,
	) (store.ClientFixDeclaration, error)
	RecordAuditEvent(ctx context.Context, in store.AuditEventInput) (store.AuditEvent, error)
}

var _ PortalDeclarationStore = (*store.Store)(nil)

// DeclareService is the portal's first write of content: a client stating what they fixed.
//
// It holds two connections on purpose. The read-only one resolves the finding against the client's
// own scope, which is a read and must stay a read; the writable one, reached only through
// PortalDeclarationStore, appends the row. Nothing here touches verification_status, disposition or
// finding_revision, and that separation is the whole of ADR 0021.
type DeclareService struct {
	db    *sql.DB
	store PortalDeclarationStore
}

// NewDeclareService wires the read-only connection used to resolve scope and the narrow writable
// store used to append.
func NewDeclareService(db *sql.DB, st PortalDeclarationStore) *DeclareService {
	return &DeclareService{db: db, store: st}
}

// DeclareFixInput is what a client says: which state, and optionally why.
type DeclareFixInput struct {
	State store.ClientFixState
	Note  string
}

// maxDeclarationNoteBytes bounds the free text. A client-facing write with no ceiling is a resource
// problem on the surface that is exposed to the internet, and this is the first one the portal has.
const maxDeclarationNoteBytes = 4000

// ErrNoteTooLong means the declaration's free text is past maxDeclarationNoteBytes.
var ErrNoteTooLong = errors.New("portal: declaration note is too long")

// DeclareFix appends one client declaration about findingID, scoped to actor's client.
//
// The scope check and the existence check are the same query, deliberately, and they resolve
// through the very join every portal read of a finding already uses: a finding of another client's
// engagement and a finding with no published revision are both store.ErrNotFound, indistinguishable
// from a findingID that names nothing at all. A client cannot learn that a finding exists by being
// refused permission to write about it, and a draft does not exist for them to declare on -- that
// is docs/adr/0006's "o portal lê exclusivamente a revisão publicada", applied to writing.
//
// Audited either way, success or denial, with the portal user as the actor.
func (d *DeclareService) DeclareFix(
	ctx context.Context, actor Actor, findingID string, in DeclareFixInput,
) (store.ClientFixDeclaration, error) {
	if !in.State.Valid() {
		return store.ClientFixDeclaration{}, fmt.Errorf("%w: %q", store.ErrInvalidClientFixState, in.State)
	}
	if len(in.Note) > maxDeclarationNoteBytes {
		return store.ClientFixDeclaration{}, ErrNoteTooLong
	}

	var resolvedID string
	err := d.db.QueryRowContext(ctx,
		`SELECT f.id`+findingListJoin+` AND f.id = ?`, actor.ClientID, findingID,
	).Scan(&resolvedID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			d.auditDeclaration(ctx, actor, findingID, store.AuditResultDenied)
		}
		return store.ClientFixDeclaration{}, fmt.Errorf(
			"portal: declare fix on %s: %w", findingID, wrapNotFound(err))
	}

	rec, err := d.store.DeclareClientFix(ctx, store.ClientFixDeclarationInput{
		FindingID: resolvedID,
		State:     in.State,
		Note:      in.Note,
		// Id and label together, because the label is what keeps the record readable once the
		// account is deleted -- see the migration, and criterion 7's own test.
		DeclaredBy:      actor.UserID,
		DeclaredByLabel: actor.DisplayName,
	}, time.Now())
	if err != nil {
		return store.ClientFixDeclaration{}, fmt.Errorf("portal: declare fix on %s: %w", findingID, err)
	}

	d.auditDeclaration(ctx, actor, findingID, store.AuditResultSuccess)
	return rec, nil
}

// auditDeclaration records the attempt with the portal user as the actor. Identifiers and the
// outcome only: CLAUDE.md invariant 12 keeps the client's own words out of the trail, and a
// declaration note is exactly the content field that rule is about.
func (d *DeclareService) auditDeclaration(
	ctx context.Context, actor Actor, findingID string, result store.AuditResult,
) {
	userID, clientID := actor.UserID, actor.ClientID
	_, _ = d.store.RecordAuditEvent(ctx, store.AuditEventInput{
		Surface: store.AuditSurfacePortal, ActorUserID: &userID, ActorKind: store.AuditActorClient,
		ActorLabel: actor.DisplayName,
		Action:     "portal.finding.fix_declaration", SubjectType: "finding", SubjectID: findingID,
		ClientID: &clientID, Result: result,
	})
}

// RegisterDeclarationRoutes registers the portal's first write of content.
//
// Separate from RegisterReadRoutes because the two are different promises: that function's own doc
// comment says "every read-only route", and quietly slipping a write into it would make the comment
// false and hide the boundary this feature crosses. Authenticated and session-wrapped like every
// other route beyond /auth.
func RegisterDeclarationRoutes(r *Router, authSvc *AuthService, declareSvc *DeclareService) {
	wrap := RequireSession(authSvc)
	r.Handle("POST /findings/{findingId}/fix-declaration", Authenticated(),
		wrap(declareFixHandler(declareSvc)))
}

type declareFixRequest struct {
	State string `json:"state"`
	Note  string `json:"note"`
}

type declareFixResponse struct {
	State           string `json:"state"`
	Note            string `json:"note"`
	DeclaredAt      string `json:"declared_at"`
	DeclaredByLabel string `json:"declared_by_label"`
}

// declareFixHandler is POST /findings/{findingId}/fix-declaration.
//
// A finding out of scope, or one never published, answers 404 and not 403: the refusal has to be
// indistinguishable from the finding not existing, or the response becomes a way to enumerate other
// clients' findings one identifier at a time. That is the same rule GET /findings/{findingId}
// already follows, and it matters more here, because this is a write.
func declareFixHandler(declareSvc *DeclareService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, _ := ActorFromContext(r.Context())
		var body declareFixRequest
		if err := decodeJSON(r, &body); err != nil {
			WriteProblem(w, BadRequest("The request body is not a declaration this route can read."))
			return
		}

		rec, err := declareSvc.DeclareFix(r.Context(), actor, r.PathValue("findingId"), DeclareFixInput{
			State: store.ClientFixState(body.State), Note: body.Note,
		})
		switch {
		case err == nil:
			writeJSON(w, http.StatusCreated, declareFixResponse{
				State: string(rec.State), Note: rec.Note,
				DeclaredAt:      rec.DeclaredAt.Format(time.RFC3339),
				DeclaredByLabel: rec.DeclaredByLabel,
			})
		case errors.Is(err, store.ErrInvalidClientFixState):
			WriteProblem(w, BadRequest("That is not one of the states a declaration can carry."))
		case errors.Is(err, ErrNoteTooLong):
			WriteProblem(w, BadRequest("The note is longer than this route accepts."))
		case errors.Is(err, store.ErrNotFound):
			WriteProblem(w, NotFound("no such finding"))
		default:
			WriteProblem(w, InternalError(r.Context(), err))
		}
	}
}
