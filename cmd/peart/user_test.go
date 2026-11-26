// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"context"
	"regexp"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/mentesan/peart/internal/auth"
	"github.com/mentesan/peart/internal/crypto"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// cliTestPasswordParams is Argon2id at the cheap end, for the fixtures below that have to hash a
// password to reach the state they then assert on. auth.DefaultPasswordParams, what cmd/peart
// itself passes in production, is memory-hard on purpose and costs hundreds of milliseconds per
// hash: the right price for a real account and the wrong one for three fixtures in one test.
var cliTestPasswordParams = auth.PasswordParams{Time: 1, MemoryKiB: 8 * 1024, Threads: 1, KeyLen: 32, SaltLen: 16}

// mustInvitedAccount creates an account the way `peart user create` does and leaves it there:
// invited, never enrolled, is_active 0 and deactivated_at null. Returns its id and the enrollment
// token it was issued.
func mustInvitedAccount(t *testing.T, s *store.Store, email, displayName string) (id, token string) {
	t.Helper()
	id, token, err := auth.CreateAccount(context.Background(), s, cliTestPasswordParams, store.CLIActor(),
		email, displayName, domain.UserRolePentester, time.Now().UTC())
	if err != nil {
		t.Fatalf("CreateAccount(%s): %v", email, err)
	}
	return id, token
}

// mustEnrolledAccount takes an invited account all the way through enrollment, through the same two
// calls the enrollment page makes, so the row it leaves is the one a real activation leaves rather
// than one an UPDATE arranged to look like it.
func mustEnrolledAccount(t *testing.T, s *store.Store, email, displayName string) string {
	t.Helper()
	ctx := context.Background()
	id, token := mustInvitedAccount(t, s, email, displayName)

	_, requiresTOTP, secret, _, err := auth.BeginAccountEnrollment(ctx, s, token, time.Now().UTC())
	if err != nil {
		t.Fatalf("BeginAccountEnrollment(%s): %v", email, err)
	}
	if !requiresTOTP {
		t.Fatalf("BeginAccountEnrollment(%s) requiresTOTP = false, want true for an invited account", email)
	}
	master, err := crypto.GenerateMasterIdentity()
	if err != nil {
		t.Fatalf("GenerateMasterIdentity: %v", err)
	}
	now := time.Now().UTC()
	if _, err := auth.ConfirmAccountEnrollment(ctx, s, master, cliTestPasswordParams, token, id, secret,
		auth.GenerateTOTP(secret, now), "the invitee's own chosen password", now); err != nil {
		t.Fatalf("ConfirmAccountEnrollment(%s): %v", email, err)
	}
	return id
}

// listStateCell reads the state column of the `peart user list` row for email. It locates the
// column by the header's own offset rather than by counting whitespace-separated fields, because
// "DISPLAY NAME" is two words in the header and one column in the row, and by offset rather than by
// a hard-coded index so the implementation stays free to choose where the column sits.
func listStateCell(t *testing.T, out, email string) string {
	t.Helper()
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	offset := strings.Index(lines[0], "STATE")
	if offset < 0 {
		t.Fatalf("list header names no STATE column: %q", lines[0])
	}
	for _, line := range lines[1:] {
		if !strings.Contains(line, email) {
			continue
		}
		if offset >= len(line) {
			t.Fatalf("row for %s is shorter than the header's STATE offset %d: %q", email, offset, line)
		}
		return strings.Fields(line[offset:])[0]
	}
	t.Fatalf("no row for %s in list output:\n%s", email, out)
	return ""
}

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
		t.Errorf("output does not contain the real enrolment link built from internal.public_url: %s", got)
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
		t.Errorf("third output line = %q, does not look like a raw base64url enrolment token", lines[2])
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

// TestRunUserCreateThenListShowsItAwaitingEnrollment covers the CLI's own create verb end to end,
// which the fixtures elsewhere in this file deliberately do not: they call auth.CreateAccount with
// cheap Argon2 parameters, while runUserCreate passes the production ones. The assertion is a
// comparison against an enrolled account in the same output rather than equality with an expected
// word, for the reason TestRunUserListTellsTheThreeAccountStatesApart gives.
func TestRunUserCreateThenListShowsItAwaitingEnrollment(t *testing.T) {
	s, _ := mustTestStore(t)
	ctx := context.Background()

	var createOut bytes.Buffer
	code := runUserCreate(ctx, s, "alice@example.com", "Alice", domain.UserRolePentester, "", &createOut)
	if code != 0 {
		t.Fatalf("runUserCreate code = %d, want 0; output: %s", code, createOut.String())
	}
	if !strings.Contains(createOut.String(), "Enrolment link") {
		t.Errorf("output does not mention the enrolment link: %s", createOut.String())
	}
	mustEnrolledAccount(t, s, "enrolled@acme.test", "Enrolled")

	var listOut bytes.Buffer
	if code := runUserList(ctx, s, &listOut); code != 0 {
		t.Fatalf("runUserList code = %d, want 0", code)
	}
	got := listOut.String()
	if !strings.Contains(got, "alice@example.com") {
		t.Errorf("list output does not mention the new account: %s", got)
	}
	created := listStateCell(t, got, "alice@example.com")
	if enrolled := listStateCell(t, got, "enrolled@acme.test"); created == enrolled {
		t.Errorf("the account peart user create just made reads %q in the state column, the same as"+
			" an enrolled one: the list is not reporting that it still has to enrol", created)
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
	if !strings.Contains(resetOut.String(), "New enrolment link") {
		t.Errorf("output does not mention a new enrolment link: %s", resetOut.String())
	}
}

// TestRunUserListTellsTheThreeAccountStatesApart is criterion 3 of
// THE-CLI-SAYS-AS-MUCH-AS-THE-WRITE-DOES: three accounts, one in each of the three situations ADR
// 0025 measured, each built through the verb that actually produces it and never by a hand-written
// UPDATE, because what this asserts is what those verbs leave behind.
func TestRunUserListTellsTheThreeAccountStatesApart(t *testing.T) {
	s, _ := mustTestStore(t)
	ctx := context.Background()

	mustInvitedAccount(t, s, "invited@acme.test", "Invited")
	mustEnrolledAccount(t, s, "enrolled@acme.test", "Enrolled")
	withdrawnID := mustEnrolledAccount(t, s, "withdrawn@acme.test", "Withdrawn")
	if err := auth.DeactivateAccount(ctx, s, store.CLIActor(), withdrawnID); err != nil {
		t.Fatalf("DeactivateAccount: %v", err)
	}

	var out bytes.Buffer
	if code := runUserList(ctx, s, &out); code != 0 {
		t.Fatalf("runUserList code = %d, want 0; output: %s", code, out.String())
	}
	got := out.String()

	invited := listStateCell(t, got, "invited@acme.test")
	enrolled := listStateCell(t, got, "enrolled@acme.test")
	withdrawn := listStateCell(t, got, "withdrawn@acme.test")

	// Criterion 4, the one that judges the conflation: the account that is merely waiting to enrol
	// must not read like the account whose access somebody withdrew. Asserted by comparing the two
	// cells, not by equality with an expected word, so it keeps judging the distinction rather than
	// the vocabulary chosen to express it.
	if invited == withdrawn {
		t.Errorf("the invited account and the account whose access was withdrawn both read %q in the"+
			" state column: the column is reporting \"can open a session now\" and not which of the"+
			" three states the account is in (ADR 0025, and auth.Account.DeactivatedAt is already"+
			" read by ListAccounts)", invited)
	}
	if invited == enrolled || enrolled == withdrawn {
		t.Errorf("the three states do not read as three: invited=%q enrolled=%q withdrawn=%q",
			invited, enrolled, withdrawn)
	}
}

// TestRunUserListKeepsEveryRowAlignedWithItsHeader is what readability reduces to once the state
// column carries a word instead of a boolean: a pad too narrow for the longest value pushes every
// column after it out of line, and "deactivated" is five characters longer than "false". The
// fixtures include a withdrawn account on purpose, because it is the one that prints that value.
func TestRunUserListKeepsEveryRowAlignedWithItsHeader(t *testing.T) {
	s, _ := mustTestStore(t)
	ctx := context.Background()

	mustInvitedAccount(t, s, "invited@acme.test", "Invited")
	mustEnrolledAccount(t, s, "enrolled@acme.test", "Enrolled")
	withdrawnID := mustEnrolledAccount(t, s, "withdrawn@acme.test", "Withdrawn")
	if err := auth.DeactivateAccount(ctx, s, store.CLIActor(), withdrawnID); err != nil {
		t.Fatalf("DeactivateAccount: %v", err)
	}

	var out bytes.Buffer
	if code := runUserList(ctx, s, &out); code != 0 {
		t.Fatalf("runUserList code = %d, want 0; output: %s", code, out.String())
	}
	lines := strings.Split(strings.TrimRight(out.String(), "\n"), "\n")
	if len(lines) != 4 {
		t.Fatalf("list printed %d lines, want a header and three rows:\n%s", len(lines), out.String())
	}
	for _, line := range lines[1:] {
		if len(line) != len(lines[0]) {
			t.Errorf("row is %d columns wide and the header is %d: a value overflowed its pad and the"+
				" columns after it no longer line up\nheader: %q\nrow:    %q",
				len(line), len(lines[0]), lines[0], line)
		}
	}
}

// TestRunUserDeactivateNamesEveryConsequenceOfTheWrite is criterion 1. DeactivateAccount does three
// things in one transaction (internal/store/account.go) and the line used to name two of them: an
// operator told that the sessions ended, but not that the invitation sitting in somebody's inbox
// just died, does not know what they did.
func TestRunUserDeactivateNamesEveryConsequenceOfTheWrite(t *testing.T) {
	s, _ := mustTestStore(t)
	ctx := context.Background()
	id, _ := mustInvitedAccount(t, s, "withdrawn@acme.test", "Withdrawn")

	var out bytes.Buffer
	if code := runUserDeactivate(ctx, s, id, &out); code != 0 {
		t.Fatalf("runUserDeactivate code = %d, want 0; output: %s", code, out.String())
	}
	got := out.String()

	for _, want := range []struct{ consequence, phrase string }{
		{"the sessions it revoked", "session"},
		{"the enrolment link it invalidated", "link"},
		{"that the link stopped working, rather than merely that one existed", "redeemed"},
		{"the row it keeps", "kept, not deleted"},
	} {
		if !strings.Contains(got, want.phrase) {
			t.Errorf("deactivate output does not name %s: no %q in %q",
				want.consequence, want.phrase, got)
		}
	}
}

// TestRunUserResetTOTPSaysThePreviousLinkStoppedWorking is criterion 2. It reads the first line
// only, deliberately: the link block below it always contains the word "link", so an assertion over
// the whole output would be satisfied by the new link's own label and would never notice the
// sentence failing to mention the one it just retired.
func TestRunUserResetTOTPSaysThePreviousLinkStoppedWorking(t *testing.T) {
	s, _ := mustTestStore(t)
	ctx := context.Background()
	id := mustEnrolledAccount(t, s, "enrolled@acme.test", "Enrolled")

	var out bytes.Buffer
	if code := runUserResetTOTP(ctx, s, id, "", &out); code != 0 {
		t.Fatalf("runUserResetTOTP code = %d, want 0; output: %s", code, out.String())
	}
	sentence := strings.SplitN(out.String(), "\n", 2)[0]

	for _, want := range []struct{ what, phrase string }{
		{"the link issued before this one", "link"},
		{"that it stopped working", "no longer works"},
	} {
		if !strings.Contains(sentence, want.phrase) {
			t.Errorf("reset-totp does not say %s: no %q in its first line %q",
				want.what, want.phrase, sentence)
		}
	}
}

// TestRunUserResetTOTPDoesNotCallTheAccountDeactivated guards the wording against the distinction
// ADR 0025 drew. ResetSecondFactor clears is_active and never writes deactivated_at
// (internal/store/account.go), and that absence is the whole point: nobody withdrew this person's
// access, they lost a phone. The line said "deactivated" anyway, in the one tool an operator
// reaches for during recovery. The second half of this test reads the row back, so the assertion
// about the wording is anchored to a state the write really does not produce.
func TestRunUserResetTOTPDoesNotCallTheAccountDeactivated(t *testing.T) {
	s, _ := mustTestStore(t)
	ctx := context.Background()
	id := mustEnrolledAccount(t, s, "enrolled@acme.test", "Enrolled")

	var out bytes.Buffer
	if code := runUserResetTOTP(ctx, s, id, "", &out); code != 0 {
		t.Fatalf("runUserResetTOTP code = %d, want 0; output: %s", code, out.String())
	}
	if sentence := strings.SplitN(out.String(), "\n", 2)[0]; strings.Contains(sentence, "deactivat") {
		t.Errorf("reset-totp calls the account deactivated: %q. Withdrawing access is a different"+
			" write, with its own column and its own audit action; this one leaves the account"+
			" awaiting enrolment", sentence)
	}

	accounts, err := s.ListAccounts(ctx)
	if err != nil {
		t.Fatalf("ListAccounts: %v", err)
	}
	for _, a := range accounts {
		if a.ID == id && a.DeactivatedAt != nil {
			t.Fatalf("ResetSecondFactor set deactivated_at to %v: the wording assertion above is"+
				" judging a distinction the write no longer makes", *a.DeactivatedAt)
		}
	}
}

// The five display names the terminal sanitisation is judged against. The first three are the
// attack, one per control the sink cannot carry: a CSI that clears the screen and homes the cursor,
// a newline that forges what reads as another row of the table, and a carriage return that sends
// the cursor back over what was already printed. The last two are the cost control, because a
// sanitiser that also ate them would be mutilating text rather than neutralising control sequences,
// and nothing in a name makes an accent or a double-width rune less legitimate than an ASCII
// letter.
//
// Each one is short enough to fit the display name column once escaped, because overflowing a pad
// is what a long name does with or without a control sequence in it, and that is the subject of
// TestRunUserListKeepsEveryRowAlignedWithItsHeader, not of this test.
const (
	escapeDisplayName   = "\x1b[2JFake"
	newlineDisplayName  = "Nina\nFake row"
	returnDisplayName   = "Omar\rOops"
	accentedDisplayName = "José Peçanha"
	doubleWidthName     = "山田太郎"
)

// escapedDisplayNames maps each payload to what the operator must actually read: the control
// neutralised into visible characters, and every other byte of the name still there. Escaping
// rather than deleting is the deliberate half of the choice (cmd/peart/output.go), and asserting
// the escaped form rather than the absence of the raw one is what makes the difference measurable:
// a deleting sanitiser passes "no ESC in the output" while quietly shortening the name.
var escapedDisplayNames = map[string]string{
	escapeDisplayName:   `\e[2JFake`,
	newlineDisplayName:  `Nina\nFake row`,
	returnDisplayName:   `Omar\rOops`,
	accentedDisplayName: accentedDisplayName,
	doubleWidthName:     doubleWidthName,
}

// TestRunUserListEscapesEveryControlIntoOneLineAndKeepsTheNameReadable is what task
// THE-TERMINAL-DEFENCE-GETS-INSTALLED started and THE-VALUE-AND-THE-LINE-GET-DIFFERENT-SINKS
// finished. The first installed content.Terminal, which exists for escape sequences and leaves
// newline and carriage return alone on purpose, because deleting those from a rendered line would
// destroy the layout the format string just built. That is the right choice for the line and the
// wrong one for the value interpolated into it: a terminal table is one record per line, exactly
// like a log, so a newline inside a value forges a record. The value now goes through
// content.LogValue instead.
//
// The assertions are on runUserList's own output rather than on either function, because neither
// was ever the thing in doubt: the path was. display_name is written only at account creation
// (POST /users, role:admin, or `peart user create`), and no UPDATE in internal/store touches it, so
// planting any of these takes an admin or shell access. That sets the priority, not the verdict:
// the operator reading the table is the one deceived, and it is the operator who holds everything
// else.
func TestRunUserListEscapesEveryControlIntoOneLineAndKeepsTheNameReadable(t *testing.T) {
	s, _ := mustTestStore(t)
	ctx := context.Background()

	mustInvitedAccount(t, s, "escape@acme.test", escapeDisplayName)
	mustInvitedAccount(t, s, "newline@acme.test", newlineDisplayName)
	mustInvitedAccount(t, s, "return@acme.test", returnDisplayName)
	mustInvitedAccount(t, s, "accent@acme.test", accentedDisplayName)
	mustInvitedAccount(t, s, "wide@acme.test", doubleWidthName)

	var out bytes.Buffer
	if code := runUserList(ctx, s, &out); code != 0 {
		t.Fatalf("runUserList code = %d, want 0; output: %s", code, out.String())
	}
	got := out.String()

	// One direction: no control reaches the terminal raw. The newline count is the assertion that
	// catches a forged row, and it is counted rather than searched because the row separators are
	// themselves newlines: six lines is a header and five accounts, and a seventh is a row the
	// program never wrote.
	for _, r := range []struct {
		name string
		char rune
	}{{"ESC", 0x1b}, {"carriage return", '\r'}, {"tab", '\t'}} {
		if strings.ContainsRune(got, r.char) {
			t.Errorf("the list output still carries a raw %s, so a display name can act on the"+
				" terminal of whoever ran the command: %q", r.name, got)
		}
	}
	lines := strings.Split(strings.TrimRight(got, "\n"), "\n")
	if len(lines) != 6 {
		t.Fatalf("list printed %d lines, want a header and five rows: a newline inside a display name"+
			" forged a row, which is the same vector content.LogValue's own comment names for a log"+
			" line\n%s", len(lines), got)
	}

	// The other direction: what the operator reads is the whole name with the control made visible.
	// Nothing is dropped, because silencing a payload is as wrong as executing it (invariant 4).
	for raw, want := range escapedDisplayNames {
		if !strings.Contains(got, want) {
			t.Errorf("the display name %q does not appear as %q in the output, so it was dropped,"+
				" shortened or escaped some other way\n%s", raw, want, got)
		}
	}

	// Alignment, counted in runes because fmt pads %-20s by rune width and two of these names spend
	// more than one byte per rune. This is the assertion that fails if the escaping is moved after
	// the formatting: the row comes out a different width than the pad was counted for, and every
	// column after the display name shifts on the operator's screen.
	header := utf8.RuneCountInString(lines[0])
	for _, line := range lines[1:] {
		if width := utf8.RuneCountInString(line); width != header {
			t.Errorf("row is %d runes wide and the header is %d: the escaping ran on a different"+
				" string than the padding was computed from\nheader: %q\nrow:    %q",
				width, header, lines[0], line)
		}
	}
}
