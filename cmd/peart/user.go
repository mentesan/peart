package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/mentesan/peart/internal/auth"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// cmdUser dispatches the "user" subcommands this task requires: create, list, deactivate and
// reset-totp. It exists, per the task's own reasoning, so operation and recovery -- inviting the
// second internal account, deactivating one, recovering from a lost device -- never depend on the
// HTTP interface being reachable at all.
func cmdUser(args []string) int {
	if len(args) < 1 {
		fmt.Fprintln(os.Stderr, "usage: peart user <create|list|deactivate|reset-totp> [flags]")
		return 2
	}
	switch args[0] {
	case "create":
		return cmdUserCreate(args[1:])
	case "list":
		return cmdUserList(args[1:])
	case "deactivate":
		return cmdUserDeactivate(args[1:])
	case "reset-totp":
		return cmdUserResetTOTP(args[1:])
	default:
		fmt.Fprintf(os.Stderr, "peart user: unknown subcommand %q\n", args[0])
		return 2
	}
}

// openUserStore opens dbPath, the one process-level concern every user subcommand shares.
func openUserStore(dbPath string) (*store.Store, func(), int) {
	if dbPath == "" {
		fmt.Fprintln(os.Stderr, "peart user: -db is required")
		return nil, nil, 2
	}
	db, err := store.Open(dbPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "peart user: %v\n", err)
		return nil, nil, 2
	}
	closeFn := func() {
		if err := db.Close(); err != nil {
			fmt.Fprintf(os.Stderr, "peart user: close database: %v\n", err)
		}
	}
	return store.New(db), closeFn, 0
}

func cmdUserCreate(args []string) int {
	fs := flag.NewFlagSet("user create", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	dbPath := fs.String("db", "", "path to the SQLite database (required)")
	email := fs.String("email", "", "the new account's email (required)")
	displayName := fs.String("name", "", "the new account's display name (required)")
	role := fs.String("role", "", "admin or pentester (required)")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	parsedRole, err := domain.ParseUserRole(*role)
	if err != nil {
		fmt.Fprintf(os.Stderr, "peart user create: %v\n", err)
		return 2
	}

	s, closeFn, code := openUserStore(*dbPath)
	if code != 0 {
		return code
	}
	defer closeFn()

	return runUserCreate(context.Background(), s, *email, *displayName, parsedRole, os.Stdout)
}

// writeEnrollmentToken prints the raw token plus a filled-in example URL. openUserStore only ever
// has a database path, never an HTTP request, so it cannot know this server's own externally
// reachable host to build a real link; a bare token invites pasting it straight into the address
// bar as a path segment, which 404s, instead of into enroll.html's own query string.
func writeEnrollmentToken(out io.Writer, label, token string) {
	writef(out, "%s (single use, shown once, expires in 72h):\n", label)
	writeln(out, token)
	writeln(out, "Build the link with this server's own externally reachable URL, e.g.:")
	writef(out, "  https://peart.example.com/enroll.html?token=%s\n", token)
}

// runUserCreate is cmdUserCreate's testable core: everything but flag parsing and opening the real
// database file, the same split cmdFsck/runFsck already establishes for this package.
func runUserCreate(ctx context.Context, s *store.Store, email, displayName string, role domain.UserRole, out io.Writer) int {
	_, token, err := auth.CreateAccount(ctx, s, auth.DefaultPasswordParams, email, displayName, role, time.Now().UTC())
	if err != nil {
		writef(out, "peart user create: %v\n", err)
		return 2
	}

	writef(out, "Account created for %s (%s).\n", email, role)
	writeEnrollmentToken(out, "Enrollment link", token)
	writeln(out, "Hand this to the person through a channel you already trust. The account stays inactive until they complete it.")
	return 0
}

func cmdUserList(args []string) int {
	fs := flag.NewFlagSet("user list", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	dbPath := fs.String("db", "", "path to the SQLite database (required)")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	s, closeFn, code := openUserStore(*dbPath)
	if code != 0 {
		return code
	}
	defer closeFn()

	return runUserList(context.Background(), s, os.Stdout)
}

func runUserList(ctx context.Context, s *store.Store, out io.Writer) int {
	accounts, err := s.ListAccounts(ctx)
	if err != nil {
		writef(out, "peart user list: %v\n", err)
		return 2
	}

	writef(out, "%-26s %-30s %-20s %-10s %-6s %-6s\n", "ID", "EMAIL", "DISPLAY NAME", "ROLE", "ACTIVE", "TOTP")
	for _, a := range accounts {
		writef(out, "%-26s %-30s %-20s %-10s %-6t %-6t\n", a.ID, a.Email, a.DisplayName, a.Role, a.IsActive, a.TOTPEnabled)
	}
	return 0
}

func cmdUserDeactivate(args []string) int {
	fs := flag.NewFlagSet("user deactivate", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	dbPath := fs.String("db", "", "path to the SQLite database (required)")
	id := fs.String("id", "", "the account id to deactivate (required)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *id == "" {
		fmt.Fprintln(os.Stderr, "peart user deactivate: -id is required")
		return 2
	}

	s, closeFn, code := openUserStore(*dbPath)
	if code != 0 {
		return code
	}
	defer closeFn()

	return runUserDeactivate(context.Background(), s, *id, os.Stdout)
}

func runUserDeactivate(ctx context.Context, s *store.Store, id string, out io.Writer) int {
	if err := auth.DeactivateAccount(ctx, s, id); err != nil {
		writef(out, "peart user deactivate: %v\n", err)
		return 2
	}
	writef(out, "Account %s deactivated. Every session was revoked. The row is kept, not deleted.\n", id)
	return 0
}

func cmdUserResetTOTP(args []string) int {
	fs := flag.NewFlagSet("user reset-totp", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	dbPath := fs.String("db", "", "path to the SQLite database (required)")
	id := fs.String("id", "", "the account id to reset (required)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *id == "" {
		fmt.Fprintln(os.Stderr, "peart user reset-totp: -id is required")
		return 2
	}

	s, closeFn, code := openUserStore(*dbPath)
	if code != 0 {
		return code
	}
	defer closeFn()

	return runUserResetTOTP(context.Background(), s, *id, os.Stdout)
}

func runUserResetTOTP(ctx context.Context, s *store.Store, id string, out io.Writer) int {
	token, err := auth.ResetSecondFactor(ctx, s, id, time.Now().UTC())
	if err != nil {
		writef(out, "peart user reset-totp: %v\n", err)
		return 2
	}

	writef(out, "Second factor reset for account %s. The account is deactivated until re-enrolled.\n", id)
	writeEnrollmentToken(out, "New enrollment link", token)
	return 0
}
