// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/mentesan/peart/internal/domain"
	"time"
)

// AuditSurface is which surface produced an audit event. Values match the CHECK on
// audit_event.surface in migrations/0001_init.sql.
type AuditSurface string

const (
	AuditSurfaceInternal AuditSurface = "internal"
	AuditSurfacePortal   AuditSurface = "portal"
	AuditSurfaceCLI      AuditSurface = "cli"
	AuditSurfaceSystem   AuditSurface = "system"
)

// AuditActorKind is what kind of actor caused an audit event. Values match the CHECK on
// audit_event.actor_kind.
type AuditActorKind string

const (
	AuditActorInternal AuditActorKind = "internal"
	AuditActorClient   AuditActorKind = "client"
	AuditActorSystem   AuditActorKind = "system"
)

// AuditResult is the outcome an audit event records. Values match the CHECK on audit_event.result.
type AuditResult string

const (
	AuditResultSuccess AuditResult = "success"
	AuditResultFailure AuditResult = "failure"
	AuditResultDenied  AuditResult = "denied"
)

// AuditEvent is one row of the append-only audit trail. EngagementID, EngagementCode and ClientID
// are deliberately not foreign keys, in the schema and in what this type represents: an expurgo
// (docs/security.md section 10) deletes the engagement and everything under it, and the one thing
// that is supposed to survive that is the record that it happened, naming an engagement that no
// longer exists. See TestAuditEventSurvivesEngagementAndClientPurge.
type AuditEvent struct {
	ID             string
	OccurredAt     string
	Surface        AuditSurface
	ActorUserID    *string
	ActorKind      AuditActorKind
	ActorLabel     string
	Action         string
	SubjectType    string
	SubjectID      string
	EngagementID   *string
	EngagementCode *string
	ClientID       *string
	Result         AuditResult
	IP             string
	UserAgent      string
	// Detail carries identifiers and counters only, per CLAUDE.md's invariant and
	// docs/security.md section 9's own words: "um registro de auditoria que copie o texto do
	// achado transforma a tabela de auditoria em uma segunda cópia não cifrada do ativo mais
	// sensível do sistema." Nothing in this file can enforce that a caller's map values are
	// actually identifiers and not content -- a string is a string to the Go type system -- so
	// every call site in this codebase is the thing actually responsible for holding to it, not
	// this type.
	Detail map[string]any
}

// AuditEventInput is what a caller supplies to record an event: everything in AuditEvent except
// ID and OccurredAt, which this package assigns.
type AuditEventInput struct {
	Surface        AuditSurface
	ActorUserID    *string
	ActorKind      AuditActorKind
	ActorLabel     string
	Action         string
	SubjectType    string
	SubjectID      string
	EngagementID   *string
	EngagementCode *string
	ClientID       *string
	Result         AuditResult
	IP             string
	UserAgent      string
	Detail         map[string]any
}

// RecordAuditEvent writes a single AuditEvent in its own transaction. Use this when the event is
// not already part of another Store method's transaction -- a login attempt, for instance, once a
// later phase adds one, has no other write to ride along with. When an audit record belongs with
// another mutation this package is already making transactionally (finding_lock's reclaim and
// force-release, in lock.go, are the existing examples), that method calls the unexported
// recordAuditEvent directly, on its own *sql.Tx, instead of this one, so the audit row and the
// mutation it documents commit or roll back together.
//
// This is also, by construction, the only way any code writes an audit_event row: there is no
// UpdateAuditEvent or DeleteAuditEvent in this package, and TestAuditEventNeverUpdatedOrDeleted
// checks mechanically that no source file in it issues either kind of statement against the table.
func (s *Store) RecordAuditEvent(ctx context.Context, in AuditEventInput) (AuditEvent, error) {
	var result AuditEvent
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var err error
		result, err = recordAuditEvent(ctx, tx, s, in)
		return err
	})
	if err != nil {
		return AuditEvent{}, fmt.Errorf("store: record audit event: %w", err)
	}
	return result, nil
}

func recordAuditEvent(ctx context.Context, tx *sql.Tx, s *Store, in AuditEventInput) (AuditEvent, error) {
	detailValue := in.Detail
	if detailValue == nil {
		detailValue = map[string]any{}
	}
	detailJSON, err := json.Marshal(detailValue)
	if err != nil {
		return AuditEvent{}, fmt.Errorf("encode audit detail: %w", err)
	}

	now := time.Now().UTC()
	e := AuditEvent{
		ID:             s.ids.NewULID(now),
		OccurredAt:     formatTime(now),
		Surface:        in.Surface,
		ActorUserID:    in.ActorUserID,
		ActorKind:      defaultActorKind(in.ActorKind),
		ActorLabel:     in.ActorLabel,
		Action:         in.Action,
		SubjectType:    in.SubjectType,
		SubjectID:      in.SubjectID,
		EngagementID:   in.EngagementID,
		EngagementCode: in.EngagementCode,
		ClientID:       in.ClientID,
		Result:         defaultResult(in.Result),
		IP:             in.IP,
		UserAgent:      in.UserAgent,
		Detail:         detailValue,
	}

	_, err = tx.ExecContext(ctx, `
		INSERT INTO audit_event (
			id, occurred_at, surface, actor_user_id, actor_kind, actor_label, action,
			subject_type, subject_id, engagement_id, engagement_code, client_id,
			result, ip, user_agent, detail
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		e.ID, e.OccurredAt, e.Surface, e.ActorUserID, e.ActorKind, e.ActorLabel, e.Action,
		e.SubjectType, e.SubjectID, e.EngagementID, e.EngagementCode, e.ClientID,
		e.Result, e.IP, e.UserAgent, string(detailJSON),
	)
	if err != nil {
		return AuditEvent{}, fmt.Errorf("insert audit event: %w", err)
	}
	return e, nil
}

func defaultActorKind(k AuditActorKind) AuditActorKind {
	if k == "" {
		return AuditActorSystem
	}
	return k
}

func defaultResult(r AuditResult) AuditResult {
	if r == "" {
		return AuditResultSuccess
	}
	return r
}

// AuditEventFilter narrows ListAuditEvents. A zero value matches every event. Since matches
// occurred_at >= Since, in the same RFC3339 form formatTime already stores it in, so a caller (the
// HTTP layer's own query parameter decode) can pass a time.Time formatted the same way without this
// package needing to parse it back out.
type AuditEventFilter struct {
	EngagementID string
	ActorUserID  string
	Action       string
	Since        string
}

// ListAuditEvents returns every AuditEvent matching filter, keyset paginated by id (a ULID, so also
// occurrence order) starting strictly after the id named by after, up to limit rows -- the same
// shape ListTestCases and ListFrameworks already use, for the same reason: a fixed, stable sort the
// cursor can key off, not necessarily the display order a caller might otherwise prefer.
func (s *Store) ListAuditEvents(
	ctx context.Context, filter AuditEventFilter, after string, limit int,
) (events []AuditEvent, err error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, occurred_at, surface, actor_user_id, actor_kind, actor_label, action,
		       subject_type, subject_id, engagement_id, engagement_code, client_id,
		       result, ip, user_agent, detail
		FROM audit_event
		WHERE (? = '' OR engagement_id = ?)
		  AND (? = '' OR actor_user_id = ?)
		  AND (? = '' OR action = ?)
		  AND (? = '' OR occurred_at >= ?)
		  AND (? = '' OR id > ?)
		ORDER BY id
		LIMIT ?`,
		filter.EngagementID, filter.EngagementID, filter.ActorUserID, filter.ActorUserID,
		filter.Action, filter.Action, filter.Since, filter.Since, after, after, limit,
	)
	if err != nil {
		return nil, fmt.Errorf("store: list audit events: %w", err)
	}
	defer func() {
		err = errors.Join(err, rows.Close())
	}()

	for rows.Next() {
		var e AuditEvent
		var detailJSON string
		if err := rows.Scan(
			&e.ID, &e.OccurredAt, &e.Surface, &e.ActorUserID, &e.ActorKind, &e.ActorLabel, &e.Action,
			&e.SubjectType, &e.SubjectID, &e.EngagementID, &e.EngagementCode, &e.ClientID,
			&e.Result, &e.IP, &e.UserAgent, &detailJSON,
		); err != nil {
			return nil, fmt.Errorf("store: list audit events: %w", err)
		}
		if err := json.Unmarshal([]byte(detailJSON), &e.Detail); err != nil {
			return nil, fmt.Errorf("store: list audit events: decode detail of event %s: %w", e.ID, err)
		}
		events = append(events, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list audit events: %w", err)
	}
	return events, nil
}

// ---------------------------------------------------------------------------------------------
// Who acted, carried rather than assumed
// ---------------------------------------------------------------------------------------------

// CLIActor is an administrator at a terminal, on the host, with no session: the CLI names itself,
// because there is no user id to name. This is the shape the five transitions below used to write
// unconditionally, and it is correct for exactly one of their two callers.
func CLIActor() domain.AuditActor {
	return domain.AuditActor{
		Surface: string(AuditSurfaceCLI), Kind: string(AuditActorSystem), Label: "cli",
	}
}

// AdminActor is an administrator acting through the internal surface, identified by their own
// account id -- never the id of the account being acted on. That confusion is the one this
// signature invites and the reason it has a test of its own.
func AdminActor(userID string) domain.AuditActor {
	return domain.AuditActor{
		Surface: string(AuditSurfaceInternal), Kind: string(AuditActorInternal), UserID: userID,
	}
}

// applyActor writes an actor onto an audit event input, leaving everything else alone. The
// constructors above are the only intended sources: this accepts any domain.AuditActor because the
// interface in internal/auth has to name the type, and the vocabulary that fills it lives here.
func applyActor(a domain.AuditActor, in AuditEventInput) AuditEventInput {
	in.Surface, in.ActorKind, in.ActorLabel = AuditSurface(a.Surface), AuditActorKind(a.Kind), a.Label
	if a.UserID != "" {
		id := a.UserID
		in.ActorUserID = &id
	}
	return in
}
