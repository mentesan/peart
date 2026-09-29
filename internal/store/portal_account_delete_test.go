// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/mentesan/peart/internal/domain"
)

// TestDeletePortalAccountRemovesTheRow is criterion 1 at the store: the account is gone from
// user_account, not merely flagged.
func TestDeletePortalAccountRemovesTheRow(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	admin := mustCreateActiveAccount(t, s, "admin@peart.example", domain.UserRoleAdmin)
	c := mustCreateClient(t, s)
	userID := mustInvitePortalAccount(t, s, c.ID, "ana@acme.example", "Ana", "tok-remove-1")

	before, err := s.ListPortalAccounts(ctx, c.ID)
	if err != nil {
		t.Fatalf("ListPortalAccounts before: %v", err)
	}
	if len(before) != 1 {
		t.Fatalf("the client has %d portal account(s) before the removal, want 1", len(before))
	}

	if err := s.DeletePortalAccount(ctx, AdminActor(admin), c.ID, userID); err != nil {
		t.Fatalf("DeletePortalAccount: %v", err)
	}

	after, err := s.ListPortalAccounts(ctx, c.ID)
	if err != nil {
		t.Fatalf("ListPortalAccounts after: %v", err)
	}
	if len(after) != 0 {
		t.Errorf("the client still has %d portal account(s) after the removal: %v", len(after), after)
	}
	// The listing could in principle be filtering rather than reporting. The row itself is what the
	// task is about, and what makes the client deletable again.
	var rows int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM user_account WHERE id = ?`, userID).Scan(&rows); err != nil {
		t.Fatalf("count the account row: %v", err)
	}
	if rows != 0 {
		t.Errorf("user_account still holds %d row(s) for the removed account", rows)
	}
}

// TestDeletePortalAccountLeavesTheTrailStanding is criterion 2, and it is what the design revision
// in this task rests on. CLIENT-PORTAL-ACCESS-HAS-A-LIFECYCLE chose deactivation over removal so the
// audit trail would keep pointing at an account that existed; the schema does not need that.
//
// audit_event.actor_user_id is a plain TEXT column with no foreign key and actor_label carries the
// readable name beside it, so a removed account stays legible in the trail as an id and a label that
// no longer name a row. Without this test the revision would rest on my reading of the schema alone.
//
// There is no mutation that makes this fail from the code under test -- nothing in DeletePortalAccount
// touches audit_event -- so it is declared here as a positive control: it fails only if the schema
// grows a foreign key or a cascade that silently takes the trail with the account.
func TestDeletePortalAccountLeavesTheTrailStanding(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	admin := mustCreateActiveAccount(t, s, "admin@peart.example", domain.UserRoleAdmin)
	c := mustCreateClient(t, s)
	userID := mustInvitePortalAccount(t, s, c.ID, "ana@acme.example", "Ana", "tok-remove-2")

	// An audit row with the portal account itself as the actor, which is the shape that would be
	// lost if removing the account took its trail with it.
	if err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		_, err := recordAuditEvent(ctx, tx, s, AuditEventInput{
			Surface: AuditSurfacePortal, ActorUserID: &userID, ActorKind: AuditActorClient,
			ActorLabel: "Ana", Action: "portal.signed_in", SubjectType: "user_account", SubjectID: userID,
		})
		return err
	}); err != nil {
		t.Fatalf("record an audit row acted by the portal account: %v", err)
	}

	if err := s.DeletePortalAccount(ctx, AdminActor(admin), c.ID, userID); err != nil {
		t.Fatalf("DeletePortalAccount: %v", err)
	}

	var actorID, label string
	err := s.db.QueryRowContext(ctx, `
		SELECT actor_user_id, actor_label FROM audit_event
		WHERE action = 'portal.signed_in' AND subject_id = ?`, userID,
	).Scan(&actorID, &label)
	if err != nil {
		t.Fatalf("the audit row is gone with the account it named: %v", err)
	}
	if actorID != userID {
		t.Errorf("actor_user_id = %q, want the removed account's own id %q", actorID, userID)
	}
	if label != "Ana" {
		t.Errorf("actor_label = %q, want the readable name kept beside the id", label)
	}
}

// TestDeletePortalAccountRefusesAnInternalAccount is criterion 4. An internal account reached
// through this path would undo the separation of the two populations that the lifecycle task drew,
// and the clause is what keeps it.
func TestDeletePortalAccountRefusesAnInternalAccount(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	admin := mustCreateActiveAccount(t, s, "admin@peart.example", domain.UserRoleAdmin)
	internal := mustCreateActiveAccount(t, s, "pentester@peart.example", domain.UserRolePentester)
	c := mustCreateClient(t, s)

	err := s.DeletePortalAccount(ctx, AdminActor(admin), c.ID, internal)
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("DeletePortalAccount on an internal account = %v, want ErrNotFound", err)
	}

	var rows int
	if err := s.db.QueryRowContext(ctx,
		`SELECT count(*) FROM user_account WHERE id = ?`, internal).Scan(&rows); err != nil {
		t.Fatalf("count the internal account: %v", err)
	}
	if rows != 1 {
		t.Errorf("the internal account row count is %d, want it untouched at 1", rows)
	}
}

// TestTheClientDeletionDeadEndIsWalkedThrough is criterion 5: the whole cul-de-sac, end to end.
// Create the client, give it portal access, find the client undeletable with a refusal that names
// the account, remove the account, and delete the client.
//
// Each step asserts its own thing, because a mutation only proves the step it reaches: if the
// refusal stopped naming the account, step two would fail and steps three and four would never run.
func TestTheClientDeletionDeadEndIsWalkedThrough(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	admin := mustCreateActiveAccount(t, s, "admin@peart.example", domain.UserRoleAdmin)
	c := mustCreateClient(t, s)
	userID := mustInvitePortalAccount(t, s, c.ID, "ana@acme.example", "Ana", "tok-deadend")

	// 1. The client cannot be deleted, and the refusal names what holds it.
	if err := s.DeleteClient(ctx, c.ID); !errors.Is(err, ErrClientHasPortalAccounts) {
		t.Fatalf("DeleteClient with a portal account = %v, want ErrClientHasPortalAccounts", err)
	}

	// 2. The account can be removed.
	if err := s.DeletePortalAccount(ctx, AdminActor(admin), c.ID, userID); err != nil {
		t.Fatalf("DeletePortalAccount: %v", err)
	}

	// 3. And now the client goes, which is the whole point: before this task it never could.
	if err := s.DeleteClient(ctx, c.ID); err != nil {
		t.Fatalf("DeleteClient after removing the account: %v", err)
	}
	if _, err := s.GetClient(ctx, c.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetClient after the delete = %v, want ErrNotFound", err)
	}
}

// TestDeletePortalAccountTakesTheOpenSessionWithIt is criterion 3. session.user_id is ON DELETE
// CASCADE, so the row goes with the account; what this asserts is the consequence that matters,
// which is that a client holding a live session stops being able to use it.
func TestDeletePortalAccountTakesTheOpenSessionWithIt(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	admin := mustCreateActiveAccount(t, s, "admin@peart.example", domain.UserRoleAdmin)
	c := mustCreateClient(t, s)
	userID := mustInvitePortalAccount(t, s, c.ID, "ana@acme.example", "Ana", "tok-session")

	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO session (id, user_id, surface, token_hash, created_at, expires_at, last_seen_at)
		VALUES ('sess-live', ?, 'portal', 'hash', ?, ?, ?)`,
		userID, formatTime(time.Now().UTC()), formatTime(time.Now().UTC().Add(time.Hour)),
		formatTime(time.Now().UTC()),
	); err != nil {
		t.Fatalf("insert a live session: %v", err)
	}

	if err := s.DeletePortalAccount(ctx, AdminActor(admin), c.ID, userID); err != nil {
		t.Fatalf("DeletePortalAccount: %v", err)
	}

	var sessions int
	err := s.db.QueryRowContext(ctx,
		`SELECT count(*) FROM session WHERE user_id = ?`, userID).Scan(&sessions)
	if err != nil {
		t.Fatalf("count sessions: %v", err)
	}
	if sessions != 0 {
		t.Errorf("%d session row(s) survived the account they belonged to: the next request with that"+
			" cookie would still find one", sessions)
	}
}

// TestDeletePortalAccountNamesTheAdministrator is criterion 6, and it exists separately because the
// removal succeeding says nothing about who the trail says did it. THE-TRAIL-NAMES-WHO-ACTED found
// five transitions recording a person's action as the machine's; this is the sixth and it starts
// right.
func TestDeletePortalAccountNamesTheAdministrator(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	admin := mustCreateActiveAccount(t, s, "admin@peart.example", domain.UserRoleAdmin)
	c := mustCreateClient(t, s)
	userID := mustInvitePortalAccount(t, s, c.ID, "ana@acme.example", "Ana", "tok-audited")

	if err := s.DeletePortalAccount(ctx, AdminActor(admin), c.ID, userID); err != nil {
		t.Fatalf("DeletePortalAccount: %v", err)
	}

	surface, kind, actorID := auditEntryFor(t, s, "account.portal_removed", userID)
	if surface != "internal" || kind != "internal" {
		t.Errorf("surface/kind = %q/%q, want internal/internal", surface, kind)
	}
	if !actorID.Valid || actorID.String != admin {
		t.Errorf("actor_user_id = %v, want the administrator %q who removed it, never the machine and"+
			" never the account that was removed", actorID, admin)
	}
}
