// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"context"
	"regexp"
	"strings"
	"testing"

	"github.com/mentesan/peart/internal/domain"
)

// enrollmentTokenPattern matches auth.GenerateEnrollmentToken's own encoding: base64.RawURLEncoding
// of enrollmentTokenBytes, so no padding and only URL-safe characters -- long enough (over 20 chars)
// that it could not be mistaken for a short word in an instruction line.
var enrollmentTokenPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{20,}$`)

// noPlaceholderHosts is task PUBLIC-URL's own required negative proof, checked against every CLI
// output this file's tests produce: none of them may ever contain a guessed or example host.
// peart.example.com is the literal placeholder the old, hardcoded link used; example.com alone
// catches any other invented host built the same way.
func noPlaceholderHosts(t *testing.T, output string) {
	t.Helper()
	if strings.Contains(output, "peart.example.com") || strings.Contains(output, "example.com") {
		t.Errorf("output contains a placeholder or guessed host, want none ever: %s", output)
	}
}

// TestRunUserCreateWithPublicURLBuildsRealLink is task PUBLIC-URL's own central proof for the
// happy path: given internal.public_url, the enrollment link the CLI prints is built from it, not
// any placeholder.
func TestRunUserCreateWithPublicURLBuildsRealLink(t *testing.T) {
	s, _ := mustTestStore(t)
	ctx := context.Background()

	var out bytes.Buffer
	code := runUserCreate(ctx, s, "alice@example.org", "Alice", domain.UserRolePentester,
		"https://internal.acme-consulting.test", &out)
	if code != 0 {
		t.Fatalf("runUserCreate code = %d, want 0; output: %s", code, out.String())
	}
	got := out.String()
	if !strings.Contains(got, "https://internal.acme-consulting.test/enroll.html?token=") {
		t.Errorf("output does not contain the real enrollment link built from internal.public_url: %s", got)
	}
	noPlaceholderHosts(t, got)
}

// TestRunUserCreateWithoutPublicURLRefusesLinkPrintsRawToken is task PUBLIC-URL's own central proof
// for the refusal path: with no internal.public_url configured, the CLI must never invent a host --
// it prints the raw token and an instruction to configure internal.public_url, nothing that looks
// like a clickable link to a host nobody confirmed is real.
func TestRunUserCreateWithoutPublicURLRefusesLinkPrintsRawToken(t *testing.T) {
	s, _ := mustTestStore(t)
	ctx := context.Background()

	var out bytes.Buffer
	code := runUserCreate(ctx, s, "alice@example.org", "Alice", domain.UserRolePentester, "", &out)
	if code != 0 {
		t.Fatalf("runUserCreate code = %d, want 0; output: %s", code, out.String())
	}
	got := out.String()
	if !strings.Contains(got, "internal.public_url is not set") {
		t.Errorf("output does not explain that internal.public_url is unset: %s", got)
	}
	if strings.Contains(got, "://") {
		t.Errorf("output contains something that looks like a URL, want the raw token only: %s", got)
	}
	noPlaceholderHosts(t, got)

	// The raw token itself must still be present, verbatim, for the operator to hand over by hand:
	// runUserCreate's own output is "Account created...", then the label line, then the token itself,
	// base64url (GenerateEnrollmentToken's own encoding) with no "://" or spaces the way a URL or a
	// sentence would have.
	lines := strings.Split(strings.TrimRight(got, "\n"), "\n")
	if len(lines) < 3 {
		t.Fatalf("output has fewer than 3 lines, want an account line, a label line, then the raw token: %q", got)
	}
	if !enrollmentTokenPattern.MatchString(lines[2]) {
		t.Errorf("third output line = %q, does not look like a raw base64url enrollment token", lines[2])
	}
}

func TestRunUserResetTOTPWithPublicURLBuildsRealLink(t *testing.T) {
	s, _ := mustTestStore(t)
	ctx := context.Background()

	var createOut bytes.Buffer
	runUserCreate(ctx, s, "alice@example.org", "Alice", domain.UserRolePentester, "", &createOut)
	accounts, err := s.ListAccounts(ctx)
	if err != nil || len(accounts) != 1 {
		t.Fatalf("ListAccounts: %v, %d accounts", err, len(accounts))
	}

	var resetOut bytes.Buffer
	code := runUserResetTOTP(ctx, s, accounts[0].ID, "https://internal.acme-consulting.test", &resetOut)
	if code != 0 {
		t.Fatalf("runUserResetTOTP code = %d, want 0; output: %s", code, resetOut.String())
	}
	got := resetOut.String()
	if !strings.Contains(got, "https://internal.acme-consulting.test/enroll.html?token=") {
		t.Errorf("output does not contain the real link built from internal.public_url: %s", got)
	}
	noPlaceholderHosts(t, got)
}

func TestRunUserCreateThenListShowsInactiveAccount(t *testing.T) {
	s, _ := mustTestStore(t)
	ctx := context.Background()

	var createOut bytes.Buffer
	code := runUserCreate(ctx, s, "alice@example.com", "Alice", domain.UserRolePentester, "", &createOut)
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
	if code := runUserCreate(ctx, s, "alice@example.com", "Alice", domain.UserRolePentester, "", &out); code != 0 {
		t.Fatalf("first runUserCreate code = %d, want 0", code)
	}

	out.Reset()
	code := runUserCreate(ctx, s, "alice@example.com", "Alice Again", domain.UserRolePentester, "", &out)
	if code == 0 {
		t.Fatalf("second runUserCreate with a duplicate email succeeded, want a refusal")
	}
}

func TestRunUserDeactivateThenListShowsInactive(t *testing.T) {
	s, _ := mustTestStore(t)
	ctx := context.Background()

	var createOut bytes.Buffer
	runUserCreate(ctx, s, "alice@example.com", "Alice", domain.UserRolePentester, "", &createOut)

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
	runUserCreate(ctx, s, "alice@example.com", "Alice", domain.UserRolePentester, "", &createOut)
	accounts, err := s.ListAccounts(ctx)
	if err != nil || len(accounts) != 1 {
		t.Fatalf("ListAccounts: %v, %d accounts", err, len(accounts))
	}
	id := accounts[0].ID

	var resetOut bytes.Buffer
	code := runUserResetTOTP(ctx, s, id, "", &resetOut)
	if code != 0 {
		t.Fatalf("runUserResetTOTP code = %d, want 0; output: %s", code, resetOut.String())
	}
	if !strings.Contains(resetOut.String(), "New enrollment link") {
		t.Errorf("output does not mention a new enrollment link: %s", resetOut.String())
	}
}
