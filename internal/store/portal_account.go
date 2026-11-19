// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/mentesan/peart/internal/domain"
)

// PortalAccount is one client's portal account as the client screen needs to see it, and nothing
// else: the facts granting and revoking access turn on. It is deliberately neither
// auth.Account -- which carries role and is internal-shaped -- nor PortalCredential, which carries
// password_hash and totp_secret_enc. A listing type that could hold a secret is one careless
// refactor away from serialising one, so this one cannot hold them at all (task
// CLIENT-PORTAL-ACCESS-HAS-A-LIFECYCLE, contract 3). A date is not credential material and does not
// weaken that rule, which is why DeactivatedAt may live here.
type PortalAccount struct {
	ID          string
	Email       string
	DisplayName string
	IsActive    bool
	TOTPEnabled bool
	// DeactivatedAt answers what IsActive cannot: whether an administrator withdrew this account's
	// access, as opposed to the account having been invited and never enrolled. Both read
	// is_active = 0, and before this column nothing stored told them apart (ADR 0025 for the
	// internal half of the same problem).
	DeactivatedAt *time.Time
	LastLoginAt   *time.Time
}

// portalAccountColumns is the one place these columns are named, shared by the list and the
// single-row read so the two cannot drift into disagreeing about what a portal account is.
const portalAccountColumns = `id, email, display_name, is_active, totp_enabled, deactivated_at, last_login_at`

func scanPortalAccount(scan func(...any) error) (PortalAccount, error) {
	var (
		a             PortalAccount
		deactivatedAt sql.NullString
		lastLoginAt   sql.NullString
	)
	if err := scan(
		&a.ID, &a.Email, &a.DisplayName, &a.IsActive, &a.TOTPEnabled, &deactivatedAt, &lastLoginAt,
	); err != nil {
		return PortalAccount{}, err
	}
	var err error
	if a.DeactivatedAt, err = parseNullableTime(deactivatedAt); err != nil {
		return PortalAccount{}, fmt.Errorf("parse deactivated_at: %w", err)
	}
	if a.LastLoginAt, err = parseNullableTime(lastLoginAt); err != nil {
		return PortalAccount{}, fmt.Errorf("parse last_login_at: %w", err)
	}
	return a, nil
}

// ListPortalAccounts returns every portal account belonging to clientID, active and inactive alike,
// newest first. Inactive ones stay in the list on purpose: a revoked account is exactly what
// somebody auditing the end of an engagement came to see, and hiding it would answer "was access
// revoked?" with silence.
//
// clientID is not optional and there is no unscoped variant, per CLAUDE.md's first invariant. It is
// also what keeps this from becoming a second roster of everybody: ListAccounts is the internal
// one and stays internal-only.
//
// Ordered by created_at then id for the same reason ListAccounts is: created_at has second
// precision, and a ULID's own sortable prefix breaks the tie at finer resolution.
func (s *Store) ListPortalAccounts(ctx context.Context, clientID string) (accounts []PortalAccount, err error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+portalAccountColumns+`
		FROM user_account
		WHERE kind = 'client' AND client_id = ?
		ORDER BY created_at DESC, id DESC`, clientID)
	if err != nil {
		return nil, fmt.Errorf("store: list portal accounts for client %s: %w", clientID, err)
	}
	defer func() {
		err = errors.Join(err, rows.Close())
	}()

	for rows.Next() {
		a, err := scanPortalAccount(rows.Scan)
		if err != nil {
			return nil, fmt.Errorf("store: list portal accounts for client %s: %w", clientID, err)
		}
		accounts = append(accounts, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list portal accounts for client %s: %w", clientID, err)
	}
	return accounts, nil
}

// GetPortalAccount returns one portal account, or ErrNotFound. Scoped by clientID as well as by
// userID: the caller reached it through a client, and an id that belongs to another client is not
// found here rather than readable by anyone who guesses it.
func (s *Store) GetPortalAccount(ctx context.Context, clientID, userID string) (PortalAccount, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT `+portalAccountColumns+`
		FROM user_account
		WHERE id = ? AND client_id = ? AND kind = 'client'`, userID, clientID)
	a, err := scanPortalAccount(row.Scan)
	if err != nil {
		return PortalAccount{}, fmt.Errorf("store: get portal account %s: %w", userID, wrapNotFound(err))
	}
	return a, nil
}

// SetPortalAccountActive is the revocation, and its reverse. Deactivating writes is_active = 0 and
// revokes every open session of that account in the same transaction, which is what makes the
// revocation immediate: portal.Authenticate reads is_active on every request, so the next one after
// this commit is refused, not the next login.
//
// Reactivation exists because deactivating at the end of an engagement that still had a loose end
// is a predictable mistake, and the alternative to a button is an UPDATE by hand.
//
// The audit event names the administrator who acted, on the internal surface, rather than copying
// DeactivateAccount's own record, which labels itself surface cli / actor system even when a PATCH
// over HTTP is what called it. For revoking a client's access to their own findings, who revoked it
// is the point of writing it down at all.
//
// deactivated_at travels in the same statement as is_active, and that is the point rather than a
// convenience: the two must never disagree about whether access was withdrawn, and a second write
// is a second chance for them to. Deactivating stamps it with the same instant updated_at gets --
// one time.Now per call, so the row cannot claim it was changed at one moment and revoked at
// another -- and reactivating clears it, so the value never outlives the access it describes. That
// is migration 0033's rule, now obeyed on the client side of the same table too.
func (s *Store) SetPortalAccountActive(ctx context.Context, clientID, userID, actorUserID string, active bool) error {
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		now := time.Now().UTC()

		// nil, not the empty string: the column means "no administrator has withdrawn access" by
		// being NULL, and "" would be a value that every later reader would have to special-case.
		var deactivatedAt any
		if !active {
			deactivatedAt = formatTime(now)
		}
		res, err := tx.ExecContext(ctx, `
			UPDATE user_account SET is_active = ?, deactivated_at = ?, updated_at = ?
			WHERE id = ? AND client_id = ? AND kind = 'client'`,
			active, deactivatedAt, formatTime(now), userID, clientID,
		)
		if err != nil {
			return fmt.Errorf("update is_active: %w", err)
		}
		if err := requireRowsAffected(res); err != nil {
			return err
		}

		action := "account.portal_reactivated"
		if !active {
			action = "account.portal_deactivated"
			if _, err := tx.ExecContext(ctx, `
				UPDATE session SET revoked_at = ? WHERE user_id = ? AND revoked_at IS NULL`,
				formatTime(now), userID,
			); err != nil {
				return fmt.Errorf("revoke sessions: %w", err)
			}
		}

		_, err = recordAuditEvent(ctx, tx, s, AuditEventInput{
			Surface: AuditSurfaceInternal, ActorUserID: &actorUserID, ActorKind: AuditActorInternal,
			Action: action, SubjectType: "user_account", SubjectID: userID,
			Detail: map[string]any{"client_id": clientID},
		})
		return err
	})
	if err != nil {
		return fmt.Errorf("store: set portal account %s active=%t: %w", userID, active, err)
	}
	return nil
}

// ErrPortalAccountHasHistory means DeletePortalAccount was refused because something declared ON
// DELETE RESTRICT still points at the account.
//
// By construction nothing should: every RESTRICT reference to user_account is an artefact of the
// internal surface (engagement, finding, evidence, retest, generated_report and the rest), and the
// portal writes only sessions, audit rows, its own credential and its enrolment -- none of which
// restricts. The refusal exists anyway because the alternative is trusting that survey to stay true
// for every table anyone adds later, and trusting a survey is exactly how DeleteClient came to tell
// operators that a client with no engagements had engagements
// (task THE-REFUSAL-NAMES-WHAT-IS-HOLDING-THE-CLIENT).
var ErrPortalAccountHasHistory = errors.New("store: portal account still has history and cannot be removed")

// DeletePortalAccount hard-deletes the client account identified by userID under clientID.
//
// Removing is the rare and explicit operation; deactivating stays the everyday one. Revoking access
// at the end of an engagement should not erase who had it, and a client cadastre created by mistake
// should be able to leave (task A-PORTAL-ACCOUNT-CAN-BE-REMOVED-NOT-ONLY-SILENCED).
//
// The audit trail survives it, and that is a property of the schema rather than a hope:
// audit_event.actor_user_id is a plain TEXT column with no foreign key, and actor_label carries the
// readable name beside it -- the same design that lets an engagement purge leave its trail standing.
// A removed account therefore stays legible in the trail as an id and a label that no longer name a
// row, which is intended and is what internal/store/purge.go already does for its own siblings.
//
// The clause carries kind = 'client' for the same reason DeleteAccount carries kind = 'internal':
// the two populations are administered on different screens, and a route that could reach across
// would undo that separation silently.
func (s *Store) DeletePortalAccount(ctx context.Context, actor domain.AuditActor, clientID, userID string) error {
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx,
			`DELETE FROM user_account WHERE id = ? AND client_id = ? AND kind = 'client'`,
			userID, clientID,
		)
		if err != nil {
			if isConstraintViolation(err) {
				return ErrPortalAccountHasHistory
			}
			return fmt.Errorf("delete user_account: %w", err)
		}
		if err := requireRowsAffected(res); err != nil {
			return err
		}

		_, err = recordAuditEvent(ctx, tx, s, applyActor(actor, AuditEventInput{
			Action:      "account.portal_removed",
			SubjectType: "user_account",
			SubjectID:   userID,
			Detail:      map[string]any{"client_id": clientID},
		}))
		return err
	})
	if err != nil {
		for _, sentinel := range []error{ErrPortalAccountHasHistory, ErrNotFound} {
			if errors.Is(err, sentinel) {
				return sentinel
			}
		}
		return fmt.Errorf("store: delete portal account %s: %w", userID, err)
	}
	return nil
}
