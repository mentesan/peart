// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/mentesan/peart/internal/domain"
)

// TestCreatePortalAccountNamesWhatFailed is criteria 1 and 2. The insert can violate two things --
// the unique index on email and the foreign key on client_id -- and the driver reports the class of
// the violation, never which one it was. Mapping both to "that email already exists" sent an
// operator to check an email that was free, for a client that did not exist.
//
// Every case asserts WHICH error. A test asserting that creation was refused would have been green
// throughout the defect, because the refusal was always right about refusing.
func TestCreatePortalAccountNamesWhatFailed(t *testing.T) {
	ctx := context.Background()
	expiresAt := time.Now().UTC().Add(time.Hour)

	t.Run("a duplicate email is a duplicate email", func(t *testing.T) {
		s := newTestStoreWithSchema(t)
		admin := mustCreateActiveAccount(t, s, "admin@peart.example", domain.UserRoleAdmin)
		c := mustCreateClient(t, s)

		if _, err := s.CreatePortalAccount(
			ctx, AdminActor(admin), "ana@acme.example", "Ana", c.ID, "hash", "tok-1", expiresAt,
		); err != nil {
			t.Fatalf("first CreatePortalAccount: %v", err)
		}
		_, err := s.CreatePortalAccount(
			ctx, AdminActor(admin), "ana@acme.example", "Ana de Novo", c.ID, "hash", "tok-2", expiresAt)
		if !errors.Is(err, ErrEmailAlreadyExists) {
			t.Fatalf("CreatePortalAccount with a taken email = %v, want ErrEmailAlreadyExists", err)
		}
	})

	t.Run("a client that does not exist is not a duplicate email", func(t *testing.T) {
		s := newTestStoreWithSchema(t)
		admin := mustCreateActiveAccount(t, s, "admin@peart.example", domain.UserRoleAdmin)

		// The email is free and the client id names nothing. This is the case that used to answer
		// "an account with this email already exists".
		_, err := s.CreatePortalAccount(
			ctx, AdminActor(admin), "livre@acme.example", "Ana", "01ZZZZZZZZZZZZZZZZZZZZZZZZ", "hash", "tok-3", expiresAt)
		if !errors.Is(err, ErrClientNotFound) {
			t.Fatalf("CreatePortalAccount for a client that does not exist = %v, want ErrClientNotFound", err)
		}
		if errors.Is(err, ErrEmailAlreadyExists) {
			t.Error("the refusal still says the email is taken, for an email nothing is using")
		}
	})
}

// TestCreatePortalAccountNamesTheAdministrator is criterion 3. Creating a client's access to the
// portal is exactly the kind of act the trail exists to attribute, and this was the last place in
// internal/store writing an audit row with a literal label and no actor at all.
func TestCreatePortalAccountNamesTheAdministrator(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	admin := mustCreateActiveAccount(t, s, "admin@peart.example", domain.UserRoleAdmin)
	c := mustCreateClient(t, s)

	userID, err := s.CreatePortalAccount(
		ctx, AdminActor(admin), "ana@acme.example", "Ana", c.ID, "hash", "tok-audited",
		time.Now().UTC().Add(time.Hour))
	if err != nil {
		t.Fatalf("CreatePortalAccount: %v", err)
	}

	surface, kind, actorID := auditEntryFor(t, s, "account.portal_created", userID)
	if surface != "internal" || kind != "internal" {
		t.Errorf("surface/kind = %q/%q, want internal/internal", surface, kind)
	}
	if !actorID.Valid || actorID.String != admin {
		t.Errorf("actor_user_id = %v, want the administrator %q who created it; an action with no"+
			" actor is a person's action recorded as the machine's", actorID, admin)
	}
}

// TestCreatePortalAccountNamesTheCreatorAndNotTheCreated is criterion 4, and it is separate from
// criterion 3 because criterion 3 would pass with the two swapped: there would be an id, and it
// would belong to a real account. Only comparing against the right one catches it, and the signature
// invites the mistake by carrying two user ids.
func TestCreatePortalAccountNamesTheCreatorAndNotTheCreated(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	admin := mustCreateActiveAccount(t, s, "admin@peart.example", domain.UserRoleAdmin)
	c := mustCreateClient(t, s)

	userID, err := s.CreatePortalAccount(
		ctx, AdminActor(admin), "ana@acme.example", "Ana", c.ID, "hash", "tok-who",
		time.Now().UTC().Add(time.Hour))
	if err != nil {
		t.Fatalf("CreatePortalAccount: %v", err)
	}

	_, _, actorID := auditEntryFor(t, s, "account.portal_created", userID)
	if !actorID.Valid {
		t.Fatal("actor_user_id is NULL for an administrator's action")
	}
	if actorID.String == userID {
		t.Errorf("actor_user_id = %q, which is the account that was CREATED, not the administrator"+
			" who created it (%q). The trail would say the account invited itself", actorID.String, admin)
	}
	if actorID.String != admin {
		t.Errorf("actor_user_id = %q, want the administrator %q", actorID.String, admin)
	}
}
