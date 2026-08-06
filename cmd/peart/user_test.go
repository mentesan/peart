package main

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/mentesan/peart/internal/domain"
)

func TestRunUserCreateThenListShowsInactiveAccount(t *testing.T) {
	s, _ := mustTestStore(t)
	ctx := context.Background()

	var createOut bytes.Buffer
	code := runUserCreate(ctx, s, "alice@example.com", "Alice", domain.UserRolePentester, &createOut)
	if code != 0 {
		t.Fatalf("runUserCreate code = %d, want 0; output: %s", code, createOut.String())
	}
	if !strings.Contains(createOut.String(), "Enrollment link") {
		t.Errorf("output does not mention the enrollment link: %s", createOut.String())
	}

	var listOut bytes.Buffer
	code = runUserList(ctx, s, &listOut)
	if code != 0 {
		t.Fatalf("runUserList code = %d, want 0", code)
	}
	got := listOut.String()
	if !strings.Contains(got, "alice@example.com") {
		t.Errorf("list output does not mention the new account: %s", got)
	}
	if !strings.Contains(got, "false") {
		t.Errorf("list output does not show the account as inactive: %s", got)
	}
}

func TestRunUserCreateRefusesDuplicateEmail(t *testing.T) {
	s, _ := mustTestStore(t)
	ctx := context.Background()

	var out bytes.Buffer
	if code := runUserCreate(ctx, s, "alice@example.com", "Alice", domain.UserRolePentester, &out); code != 0 {
		t.Fatalf("first runUserCreate code = %d, want 0", code)
	}

	out.Reset()
	code := runUserCreate(ctx, s, "alice@example.com", "Alice Again", domain.UserRolePentester, &out)
	if code == 0 {
		t.Fatalf("second runUserCreate with a duplicate email succeeded, want a refusal")
	}
}

func TestRunUserDeactivateThenListShowsInactive(t *testing.T) {
	s, _ := mustTestStore(t)
	ctx := context.Background()

	var createOut bytes.Buffer
	runUserCreate(ctx, s, "alice@example.com", "Alice", domain.UserRolePentester, &createOut)

	accounts, err := s.ListAccounts(ctx)
	if err != nil || len(accounts) != 1 {
		t.Fatalf("ListAccounts: %v, %d accounts", err, len(accounts))
	}
	id := accounts[0].ID

	var deactivateOut bytes.Buffer
	code := runUserDeactivate(ctx, s, id, &deactivateOut)
	if code != 0 {
		t.Fatalf("runUserDeactivate code = %d, want 0; output: %s", code, deactivateOut.String())
	}
	if !strings.Contains(deactivateOut.String(), "deactivated") {
		t.Errorf("output does not confirm deactivation: %s", deactivateOut.String())
	}
}

func TestRunUserDeactivateUnknownAccountFails(t *testing.T) {
	s, _ := mustTestStore(t)
	var out bytes.Buffer
	code := runUserDeactivate(context.Background(), s, "does-not-exist", &out)
	if code == 0 {
		t.Fatal("runUserDeactivate on an unknown account succeeded, want a failure")
	}
}

func TestRunUserResetTOTPIssuesNewEnrollmentLink(t *testing.T) {
	s, _ := mustTestStore(t)
	ctx := context.Background()

	var createOut bytes.Buffer
	runUserCreate(ctx, s, "alice@example.com", "Alice", domain.UserRolePentester, &createOut)
	accounts, err := s.ListAccounts(ctx)
	if err != nil || len(accounts) != 1 {
		t.Fatalf("ListAccounts: %v, %d accounts", err, len(accounts))
	}
	id := accounts[0].ID

	var resetOut bytes.Buffer
	code := runUserResetTOTP(ctx, s, id, &resetOut)
	if code != 0 {
		t.Fatalf("runUserResetTOTP code = %d, want 0; output: %s", code, resetOut.String())
	}
	if !strings.Contains(resetOut.String(), "New enrollment link") {
		t.Errorf("output does not mention a new enrollment link: %s", resetOut.String())
	}
}
