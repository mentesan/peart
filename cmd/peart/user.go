// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/mentesan/peart/internal/auth"
	"github.com/mentesan/peart/internal/config"
	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/store"
)

// userUsage is what `peart user` prints with no subcommand and what `peart user -h` prints on
// request. This one is a hand-written line rather than a generated list: the four subcommands below
// are a closed set with no flags of their own to summarise, unlike main.go's own table, which
// exists because that list grows.
const userUsage = "usage: peart user <create|list|deactivate|reset-totp> [flags]"

// cmdUser dispatches the "user" subcommands this task requires: create, list, deactivate and
// reset-totp. It exists, per the task's own reasoning, so operation and recovery -- inviting the
// second internal account, deactivating one, recovering from a lost device -- never depend on the
// HTTP interface being reachable at all.
//
// This level has no FlagSet of its own, so -h is answered here rather than by flag.ErrHelp: asking
// for help is not an error, and exiting 2 for it would break `peart user -h && ...` exactly the way
// the subcommands' own -h used to.
func cmdUser(args []string) int {
	if len(args) < 1 {
		fmt.Fprintln(os.Stderr, userUsage)
		return 2
	}
	switch args[0] {
	case "help", "-h", "--help":
		// Discarded like every other write to the process's own streams here: a program that could
		// not print its usage line has nowhere left to report that it could not print it.
		_, _ = fmt.Fprintln(os.Stdout, userUsage)
		return 0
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
	configPath := fs.String("config", "",
		"path to config.yaml, read for internal.public_url to build a real enrollment link (optional)")
	email := fs.String("email", "", "the new account's email (required)")
	displayName := fs.String("name", "", "the new account's display name (required)")
	role := fs.String("role", "", "admin or pentester (required)")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	parsedRole, err := domain.ParseUserRole(*role)
	if err != nil {
		fmt.Fprintf(os.Stderr, "peart user create: %v\n", err)
		return 2
	}

	internalPublicURL, code := resolveInternalPublicURL(*configPath)
	if code != 0 {
		return code
	}

	s, closeFn, code := openUserStore(*dbPath)
	if code != 0 {
		return code
	}
	defer closeFn()

	return runUserCreate(context.Background(), s, *email, *displayName, parsedRole, internalPublicURL, os.Stdout)
}

// resolveInternalPublicURL reads internal.public_url from configPath, the value writeEnrollmentToken
// needs to build a real link (task PUBLIC-URL) -- returning "" when configPath itself is empty is
// not an error: a user subcommand's own -config flag is optional (unlike migrate's -db/-config
// pair, this package never resolves db_path from it), and a caller with no config file at all still
// gets to create the account, just without a link this codebase would otherwise have to invent a
// host for. A configPath that IS given but fails to load or parse, though, is a real usage error --
// nothing here silently falls back to "no link" for a typo'd path the operator would want to know
// about.
func resolveInternalPublicURL(configPath string) (string, int) {
	if configPath == "" {
		return "", 0
	}
	cfg, err := config.Load(configPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "peart user: %v\n", err)
		return "", 2
	}
	return cfg.Internal.PublicURL, 0
}

// writeEnrollmentToken prints the raw token, and, only when internalPublicURL is set, the real
// enrollment link built from it (config.SurfaceConfig.EnrollURL). Task PUBLIC-URL: this used to
// print a hardcoded placeholder host (https://peart.example.com) no real deployment could ever
// reach; the policy now is to never guess one -- an unset internalPublicURL prints the raw token
// alone, with the instruction to set internal.public_url in config and pass -config next time,
// never a link that would 404.
func writeEnrollmentToken(out io.Writer, label, token, internalPublicURL string) {
	writef(out, "%s (single use, shown once, expires in 72h):\n", label)
	writeln(out, token)
	enrollURL, ok := (config.SurfaceConfig{PublicURL: internalPublicURL}).EnrollURL(token)
	if !ok {
		writeln(out, "internal.public_url is not set, so no link can be built. Set it in config and pass")
		writeln(out, "-config next time, or hand this raw token to the person through a channel you already")
		writeln(out, "trust for them to redeem at <your server>/enroll.html?token=<token>.")
		return
	}
	writeln(out, "As a link:")
	writeln(out, enrollURL)
}

// runUserCreate is cmdUserCreate's testable core: everything but flag parsing and opening the real
// database file, the same split cmdFsck/runFsck already establishes for this package.
func runUserCreate(
	ctx context.Context, s *store.Store, email, displayName string, role domain.UserRole,
	internalPublicURL string, out io.Writer,
) int {
	_, token, err := auth.CreateAccount(
		ctx, s, auth.DefaultPasswordParams, store.CLIActor(), email, displayName, role, time.Now().UTC())
	if err != nil {
		writef(out, "peart user create: %v\n", err)
		return 2
	}

	writef(out, "Account created for %s (%s).\n", email, role)
	writeEnrollmentToken(out, "Enrollment link", token, internalPublicURL)
	writeln(out, "Hand this to the person through a channel you already trust. The account stays inactive until they complete it.")
	return 0
}

func cmdUserList(args []string) int {
	fs := flag.NewFlagSet("user list", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	dbPath := fs.String("db", "", "path to the SQLite database (required)")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	s, closeFn, code := openUserStore(*dbPath)
	if code != 0 {
		return code
	}
	defer closeFn()

	return runUserList(context.Background(), s, os.Stdout)
}

// accountState names which of the three situations an account is in, for the state column of
// `peart user list`. The order of the two reads is the contract and not a style: a withdrawn
// account also has is_active false, so asking that flag first would file it under awaiting
// enrollment, which is the conflation ADR 0025 measured and ended for the account screen. The CLI
// reports the state and never the verb that would change it, because there is no button here to
// label.
//
// "awaiting" covers both the account that has never enrolled and the account whose second factor an
// administrator just reset, and it covers both because nothing in the row tells them apart:
// ResetSecondFactor clears is_active, totp_enabled and the secret together, leaving a lost-device
// account identical to one that was only ever invited.
func accountState(a auth.Account) string {
	if a.DeactivatedAt != nil {
		return "deactivated"
	}
	if a.IsActive {
		return "active"
	}
	return "awaiting"
}

func runUserList(ctx context.Context, s *store.Store, out io.Writer) int {
	accounts, err := s.ListAccounts(ctx)
	if err != nil {
		writef(out, "peart user list: %v\n", err)
		return 2
	}

	writef(out, "%-26s %-30s %-20s %-10s %-11s %-6s\n",
		"ID", "EMAIL", "DISPLAY NAME", "ROLE", "STATE", "TOTP")
	for _, a := range accounts {
		writef(out, "%-26s %-30s %-20s %-10s %-11s %-6t\n",
			a.ID, a.Email, a.DisplayName, a.Role, accountState(a), a.TOTPEnabled)
	}
	return 0
}

func cmdUserDeactivate(args []string) int {
	fs := flag.NewFlagSet("user deactivate", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	dbPath := fs.String("db", "", "path to the SQLite database (required)")
	id := fs.String("id", "", "the account id to deactivate (required)")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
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
	if err := auth.DeactivateAccount(ctx, s, store.CLIActor(), id); err != nil {
		writef(out, "peart user deactivate: %v\n", err)
		return 2
	}
	writef(out, "Account %s deactivated. Every session was revoked, every enrollment or reset link"+
		" issued to it and not yet redeemed stopped working, and the row is kept, not deleted.\n", id)
	return 0
}

func cmdUserResetTOTP(args []string) int {
	fs := flag.NewFlagSet("user reset-totp", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	dbPath := fs.String("db", "", "path to the SQLite database (required)")
	configPath := fs.String("config", "",
		"path to config.yaml, read for internal.public_url to build a real enrollment link (optional)")
	id := fs.String("id", "", "the account id to reset (required)")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if *id == "" {
		fmt.Fprintln(os.Stderr, "peart user reset-totp: -id is required")
		return 2
	}

	internalPublicURL, code := resolveInternalPublicURL(*configPath)
	if code != 0 {
		return code
	}

	s, closeFn, code := openUserStore(*dbPath)
	if code != 0 {
		return code
	}
	defer closeFn()

	return runUserResetTOTP(context.Background(), s, *id, internalPublicURL, os.Stdout)
}

func runUserResetTOTP(ctx context.Context, s *store.Store, id, internalPublicURL string, out io.Writer) int {
	token, err := auth.ResetSecondFactor(ctx, s, store.CLIActor(), id, time.Now().UTC())
	if err != nil {
		writef(out, "peart user reset-totp: %v\n", err)
		return 2
	}

	writef(out, "Second factor reset for account %s. It is awaiting enrollment until somebody redeems"+
		" the link below; its access was not withdrawn, and any enrollment or reset link issued to it"+
		" earlier no longer works.\n", id)
	writeEnrollmentToken(out, "New enrollment link", token, internalPublicURL)
	return 0
}
