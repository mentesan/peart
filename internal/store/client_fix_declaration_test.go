// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/mentesan/peart/internal/domain"
)

// declareFixture is a client, an engagement, an asset and one finding to declare about.
func declareFixture(t *testing.T, s *Store) (Client, Engagement, Finding) {
	t.Helper()
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)
	f, err := s.CreateFinding(context.Background(), e.ID, FindingInput{
		AssetID: a.ID, Title: "SQL injection in login", Severity: domain.SeverityHigh,
	}, nil)
	if err != nil {
		t.Fatalf("CreateFinding: %v", err)
	}
	return c, e, f
}

// TestDeclareClientFixKeepsEveryDeclaration is criterion 2 of task THE-CLIENT-DECLARES-WHAT-IT-FIXED.
// Declaring, withdrawing and declaring again leaves three rows: a client cannot quietly take back
// what they said once a retest has gone against it, which is the same reasoning that makes
// finding_revision immutable applied to the other side of the conversation.
func TestDeclareClientFixKeepsEveryDeclaration(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	_, _, f := declareFixture(t, s)

	base := time.Date(2026, 9, 29, 12, 0, 0, 0, time.UTC)
	want := []ClientFixState{ClientFixFixed, ClientFixWithdrawn, ClientFixMitigated}
	for i, state := range want {
		if _, err := s.DeclareClientFix(ctx, ClientFixDeclarationInput{
			FindingID: f.ID, State: state, Note: "round " + string(state),
			DeclaredBy: "portal-user-acme", DeclaredByLabel: "Cliente Acme",
		}, base.Add(time.Duration(i)*time.Minute)); err != nil {
			t.Fatalf("DeclareClientFix(%s): %v", state, err)
		}
	}

	all, err := s.ListClientFixDeclarations(ctx, f.ID)
	if err != nil {
		t.Fatalf("ListClientFixDeclarations: %v", err)
	}
	if len(all) != len(want) {
		t.Fatalf("the finding carries %d declarations, want %d: declaring again must append, never"+
			" replace, or a client can erase what they said after a retest contradicted it",
			len(all), len(want))
	}
	// Newest first, so the reverse of the order they were made in.
	for i := range want {
		got := all[i].State
		expect := want[len(want)-1-i]
		if got != expect {
			t.Errorf("declaration %d is %q, want %q (newest first)", i, got, expect)
		}
	}

	latest, err := s.LatestClientFixDeclaration(ctx, f.ID)
	if err != nil {
		t.Fatalf("LatestClientFixDeclaration: %v", err)
	}
	if latest.State != ClientFixMitigated {
		t.Errorf("the current state reads %q, want %q: it is the newest row and nothing else",
			latest.State, ClientFixMitigated)
	}
	if latest.DeclaredBy != "portal-user-acme" || latest.DeclaredByLabel != "Cliente Acme" {
		t.Errorf("the declaration is attributed to %q/%q, want the portal user that made it",
			latest.DeclaredBy, latest.DeclaredByLabel)
	}
	if latest.DeclaredAt.IsZero() {
		t.Error("the declaration carries no date")
	}
}

// TestLatestClientFixDeclarationIsNotFoundWhenSilent is what separates "the client said nothing"
// from "the client said no": silence is ErrNotFound, and a withdrawal is a row.
func TestLatestClientFixDeclarationIsNotFoundWhenSilent(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	_, _, f := declareFixture(t, s)

	if _, err := s.LatestClientFixDeclaration(ctx, f.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("LatestClientFixDeclaration on a silent finding = %v, want ErrNotFound", err)
	}
}

// TestDeclareClientFixRefusesAnUnknownState covers both halves of the refusal: Go rejects the value
// before the insert, and the schema would reject it too. Two layers on purpose, checked separately,
// because a CHECK that is never reached is a CHECK nobody knows is broken.
func TestDeclareClientFixRefusesAnUnknownState(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	_, _, f := declareFixture(t, s)

	_, err := s.DeclareClientFix(ctx, ClientFixDeclarationInput{
		FindingID: f.ID, State: ClientFixState("resolvido_talvez"),
	}, time.Now())
	if !errors.Is(err, ErrInvalidClientFixState) {
		t.Errorf("DeclareClientFix with an unknown state = %v, want ErrInvalidClientFixState", err)
	}

	// The schema's own refusal, reached by going around the Go check.
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO client_fix_declaration (id, finding_id, state, declared_at)
		VALUES ('x', ?, 'resolvido_talvez', '2026-09-29T12:00:00Z')`, f.ID)
	if err == nil {
		t.Error("the schema accepted a state outside its own CHECK; the database is the layer that" +
			" has to hold when a future caller bypasses the Go validation")
	}
}

// TestClientFixDeclarationOutlivesTheAccountThatMadeIt is criterion 7, and the reason the author is
// a plain column rather than a foreign key.
//
// disposition_by references user_account with RESTRICT. A RESTRICT here would make the portal account
// that declared impossible to remove, rebuilding the dead end that
// A-PORTAL-ACCOUNT-CAN-BE-REMOVED-NOT-ONLY-SILENCED closed -- on a feature whose whole premise is
// that the client relationship ends one day.
func TestClientFixDeclarationOutlivesTheAccountThatMadeIt(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c, _, f := declareFixture(t, s)

	userID, err := s.CreatePortalAccount(ctx, AdminActor("admin-1"),
		"quem-declarou@example.com", "Quem Declarou", c.ID, "x", "token-hash",
		time.Now().Add(24*time.Hour))
	if err != nil {
		t.Fatalf("CreatePortalAccount: %v", err)
	}

	if _, err := s.DeclareClientFix(ctx, ClientFixDeclarationInput{
		FindingID: f.ID, State: ClientFixFixed, Note: "patched in release 4.2",
		DeclaredBy: userID, DeclaredByLabel: "Quem Declarou",
	}, time.Now()); err != nil {
		t.Fatalf("DeclareClientFix: %v", err)
	}

	if err := s.DeletePortalAccount(ctx, AdminActor("admin-1"), c.ID, userID); err != nil {
		t.Fatalf("DeletePortalAccount: %v", err)
	}

	latest, err := s.LatestClientFixDeclaration(ctx, f.ID)
	if err != nil {
		t.Fatalf("the declaration did not survive the account that made it: %v", err)
	}
	if latest.DeclaredBy != userID {
		t.Errorf("declared_by = %q after the account was removed, want the id it was made with (%q)",
			latest.DeclaredBy, userID)
	}
	if latest.DeclaredByLabel != "Quem Declarou" {
		t.Errorf("declared_by_label = %q after the account was removed, want the label stored with"+
			" the row: the label is what keeps the record readable once the account is gone",
			latest.DeclaredByLabel)
	}
	if latest.Note != "patched in release 4.2" {
		t.Errorf("note = %q, want it intact", latest.Note)
	}
}

// TestCountClientFixDeclaredFindingsFollowsTheNewestRow is what the engagement dashboard shows, and
// the case that matters is the withdrawal: a count built on "has any declaration" would leave a
// finding counted forever after the client took the claim back.
func TestCountClientFixDeclaredFindingsFollowsTheNewestRow(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)
	e := mustCreateEngagement(t, s, c.ID)
	a := mustCreateAsset(t, s, e.ID)

	newFinding := func(title string) Finding {
		f, err := s.CreateFinding(ctx, e.ID, FindingInput{
			AssetID: a.ID, Title: title, Severity: domain.SeverityMedium,
		}, nil)
		if err != nil {
			t.Fatalf("CreateFinding(%s): %v", title, err)
		}
		return f
	}
	declare := func(f Finding, state ClientFixState, at time.Time) {
		if _, err := s.DeclareClientFix(ctx, ClientFixDeclarationInput{
			FindingID: f.ID, State: state,
		}, at); err != nil {
			t.Fatalf("DeclareClientFix(%s): %v", state, err)
		}
	}

	base := time.Date(2026, 9, 29, 12, 0, 0, 0, time.UTC)
	fixed := newFinding("declared fixed")
	mitigated := newFinding("declared mitigated")
	takenBack := newFinding("declared then withdrawn")
	silent := newFinding("never declared")
	_ = silent

	declare(fixed, ClientFixFixed, base)
	declare(mitigated, ClientFixMitigated, base)
	declare(takenBack, ClientFixFixed, base)
	declare(takenBack, ClientFixWithdrawn, base.Add(time.Minute))

	n, err := s.CountClientFixDeclaredFindings(ctx, e.ID)
	if err != nil {
		t.Fatalf("CountClientFixDeclaredFindings: %v", err)
	}
	if n != 2 {
		t.Errorf("the engagement counts %d declared findings, want 2. The withdrawn one still has"+
			" rows, so a count that asks whether any declaration exists would report 3 and keep"+
			" reporting it forever after the client took the claim back", n)
	}
}
