// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/mentesan/peart/internal/domain"
)

// auditEntryFor reads the one audit row for action on subject, and returns the two fields this task
// is about plus the actor id as it is really stored -- NULL included, because "no human did this"
// has to be distinguishable from "a human with no id".
//
// Reading the row is the whole point. The audit entry is written in the same transaction as the
// state change, so a test that asserts only "the account is inactive now" stays green with the
// label wrong: the effect beside the entry proves nothing about the entry.
func auditEntryFor(t *testing.T, s *Store, action, subjectID string) (surface, kind string, actorID sql.NullString) {
	t.Helper()
	err := s.db.QueryRowContext(context.Background(), `
		SELECT surface, actor_kind, actor_user_id FROM audit_event
		WHERE action = ? AND subject_id = ?`, action, subjectID,
	).Scan(&surface, &kind, &actorID)
	if err != nil {
		t.Fatalf("read the %s entry for %s: %v", action, subjectID, err)
	}
	return surface, kind, actorID
}

// TestTheTrailNamesWhoDeactivated is criterion 1: the same transition, reached two ways, recorded
// two ways. Before this task both wrote surface cli / actor system with no actor id at all, so an
// administrator deactivating somebody else's account over HTTP was recorded as the machine having
// done it by itself.
func TestTheTrailNamesWhoDeactivated(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	admin := mustCreateActiveAccount(t, s, "admin@peart.example", domain.UserRoleAdmin)
	viaHTTP := mustCreateActiveAccount(t, s, "one@peart.example", domain.UserRolePentester)
	viaCLI := mustCreateActiveAccount(t, s, "two@peart.example", domain.UserRolePentester)

	if err := s.DeactivateAccount(ctx, AdminActor(admin), viaHTTP); err != nil {
		t.Fatalf("DeactivateAccount over HTTP: %v", err)
	}
	if err := s.DeactivateAccount(ctx, CLIActor(), viaCLI); err != nil {
		t.Fatalf("DeactivateAccount from the CLI: %v", err)
	}

	surface, kind, actorID := auditEntryFor(t, s, "account.deactivated", viaHTTP)
	if surface != "internal" || kind != "internal" {
		t.Errorf("over HTTP: surface/kind = %q/%q, want internal/internal", surface, kind)
	}
	if !actorID.Valid || actorID.String != admin {
		t.Errorf("over HTTP: actor_user_id = %v, want the administrator %q; a human action recorded"+
			" with no actor is a human action attributed to the machine", actorID, admin)
	}

	surface, kind, actorID = auditEntryFor(t, s, "account.deactivated", viaCLI)
	if surface != "cli" || kind != "system" {
		t.Errorf("from the CLI: surface/kind = %q/%q, want cli/system", surface, kind)
	}
	if actorID.Valid {
		t.Errorf("from the CLI: actor_user_id = %q, want NULL: there is no session and no user id to"+
			" name, and inventing one would be worse than leaving it empty", actorID.String)
	}
}

// TestTheTrailNamesTheAdministratorAndNotTheAffectedAccount is criterion 2, and it exists separately
// from criterion 1 because the mistake it catches is the one the signature invites: two user ids of
// the same type, next to each other, one the administrator and one the subject.
//
// Criterion 1 would pass with them swapped -- an id would be there, and it would be an internal
// account's. Only comparing against the right one catches it.
func TestTheTrailNamesTheAdministratorAndNotTheAffectedAccount(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	admin := mustCreateActiveAccount(t, s, "admin@peart.example", domain.UserRoleAdmin)
	subject := mustCreateActiveAccount(t, s, "subject@peart.example", domain.UserRolePentester)

	if err := s.DeactivateAccount(ctx, AdminActor(admin), subject); err != nil {
		t.Fatalf("DeactivateAccount: %v", err)
	}

	_, _, actorID := auditEntryFor(t, s, "account.deactivated", subject)
	if !actorID.Valid {
		t.Fatal("actor_user_id is NULL for an administrator's action")
	}
	if actorID.String == subject {
		t.Errorf("actor_user_id = %q, which is the account that was DEACTIVATED, not the administrator"+
			" who deactivated it (%q). The trail would say the account revoked itself", actorID.String, admin)
	}
	if actorID.String != admin {
		t.Errorf("actor_user_id = %q, want the administrator %q", actorID.String, admin)
	}
}

// TestEveryAccountTransitionCarriesItsActor is the contract 3 sweep turned into a test, so that a
// sixth transition added later cannot quietly go back to a literal label.
//
// Two of these were never reachable from the CLI at all -- DeleteAccount and
// DowngradePortalSecondFactor are called only from HTTP handlers -- so for them the old cli/system
// label was not half wrong, it was always wrong.
func TestEveryAccountTransitionCarriesItsActor(t *testing.T) {
	ctx := context.Background()

	tests := []struct {
		name, action string
		run          func(t *testing.T, s *Store, actor domain.AuditActor, subject string)
	}{
		{
			name: "deactivate", action: "account.deactivated",
			run: func(t *testing.T, s *Store, actor domain.AuditActor, subject string) {
				if err := s.DeactivateAccount(ctx, actor, subject); err != nil {
					t.Fatalf("DeactivateAccount: %v", err)
				}
			},
		},
		{
			name: "delete", action: "account.deleted",
			run: func(t *testing.T, s *Store, actor domain.AuditActor, subject string) {
				if err := s.DeleteAccount(ctx, actor, subject); err != nil {
					t.Fatalf("DeleteAccount: %v", err)
				}
			},
		},
		{
			name: "reset second factor", action: "account.second_factor_reset",
			run: func(t *testing.T, s *Store, actor domain.AuditActor, subject string) {
				err := s.ResetSecondFactor(ctx, actor, subject, "fresh-token-"+subject, time.Now().UTC().Add(time.Hour))
				if err != nil {
					t.Fatalf("ResetSecondFactor: %v", err)
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newTestStoreWithSchema(t)
			admin := mustCreateActiveAccount(t, s, "admin@peart.example", domain.UserRoleAdmin)
			// A second administrator, so DeleteAccount and DeactivateAccount are not refused for
			// being about to remove the installation's last one.
			subject := mustCreateActiveAccount(t, s, "subject@peart.example", domain.UserRoleAdmin)

			tt.run(t, s, AdminActor(admin), subject)

			surface, kind, actorID := auditEntryFor(t, s, tt.action, subject)
			if surface != "internal" || kind != "internal" {
				t.Errorf("surface/kind = %q/%q, want internal/internal", surface, kind)
			}
			if !actorID.Valid || actorID.String != admin {
				t.Errorf("actor_user_id = %v, want the administrator %q", actorID, admin)
			}
		})
	}
}

// TestCreateInternalAccountNamesItsActor covers the fifth transition, which needs its own shape
// because the subject does not exist before the call.
func TestCreateInternalAccountNamesItsActor(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	admin := mustCreateActiveAccount(t, s, "admin@peart.example", domain.UserRoleAdmin)

	created, err := s.CreateInternalAccount(
		ctx, AdminActor(admin), "new@peart.example", "New", domain.UserRolePentester,
		"hash", "create-token", time.Now().UTC().Add(time.Hour),
	)
	if err != nil {
		t.Fatalf("CreateInternalAccount: %v", err)
	}

	surface, kind, actorID := auditEntryFor(t, s, "account.created", created)
	if surface != "internal" || kind != "internal" {
		t.Errorf("surface/kind = %q/%q, want internal/internal", surface, kind)
	}
	if !actorID.Valid || actorID.String != admin {
		t.Errorf("actor_user_id = %v, want the administrator %q who invited them", actorID, admin)
	}
}

// TestDowngradePortalSecondFactorNamesItsActor is the fifth of the swept set, and the other one that
// was never reachable from the CLI: it exists only for a client account, through an administrator's
// own HTTP request.
func TestDowngradePortalSecondFactorNamesItsActor(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	admin := mustCreateActiveAccount(t, s, "admin@peart.example", domain.UserRoleAdmin)
	c := mustCreateClient(t, s)
	subject := mustInvitePortalAccount(t, s, c.ID, "ana@acme.example", "Ana", "tok-downgrade")

	if err := s.DowngradePortalSecondFactor(ctx, AdminActor(admin), subject); err != nil {
		t.Fatalf("DowngradePortalSecondFactor: %v", err)
	}

	surface, kind, actorID := auditEntryFor(t, s, "account.second_factor_downgraded", subject)
	if surface != "internal" || kind != "internal" {
		t.Errorf("surface/kind = %q/%q, want internal/internal", surface, kind)
	}
	if !actorID.Valid || actorID.String != admin {
		t.Errorf("actor_user_id = %v, want the administrator %q", actorID, admin)
	}
}
