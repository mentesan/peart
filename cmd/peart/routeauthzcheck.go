// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"github.com/mentesan/peart/internal/httpapi"
)

// The authorization every route declares, against the list a person reviewed.
//
// This answers a different question from TestEveryDeclaredAuthorizationIsEnforced, and the two are
// deliberately not wired together. That test reads the route's own declaration and proves the
// implementation obeys it, which is consistency; mutating a declaration moves its oracle along with
// it, so it cannot refuse a route that was quietly weakened. This compares the declaration against
// a file, which does not move when someone edits Go, and that is the only way the question "is the
// declaration the one we agreed on" can be asked at all.
//
// It is the answer to the 2026-10-14 pentest, whose finding was of that second kind: the client hid
// an offer and the server served it. A route changed from AdminOnly() to Authenticated() now needs
// a line changed in a file whose only subject is who may call what, and that line is the artefact a
// security review reads.
//
// Both directions are compared, and the counts are printed, because a baseline check that looks one
// way is how emdash-guard came to measure nothing in silence on 2026-10-05: it computed only
// comm -23 and stopped noticing the signatures that no longer matched anything.
//
// Regenerating is deliberate and is one command, `make route-authorization-baseline`. The risk this
// carries is someone regenerating by reflex to quiet a red, and there is no mechanism against that,
// only this paragraph: the diff of that file is the review.
const routeAuthzBaselinePath = "api/route-authorization-baseline.txt"

const routeAuthzBaselineHeader = "" +
	`# Every route of the internal API surface and the authorization it declares, one per line, sorted by
# pattern (task EVERY-DECLARED-AUTHORIZATION-IS-PROVEN-ENFORCED, addendum).
#
# This file is the oracle that does not move when someone edits Go. internal/httpapi's own
# TestEveryDeclaredAuthorizationIsEnforced proves the implementation obeys whatever a route
# declares; it cannot prove the declaration is right, because mutating the declaration moves its
# reference too. This can, and a route weakened from role:admin to authenticated shows up here as a
# one-line diff in a file whose only subject is who may call what.
#
# Changing a line here is a security review, not bookkeeping. Regenerate with
# 'make route-authorization-baseline' only after deciding the new authorization is correct, and
# expect the diff to be read.
#
# Format: <METHOD> <path><TAB><authorization>, where authorization is public, authenticated, or
# role:<role>.
`

func cmdRouteAuthzCheck(args []string) int {
	fs := flag.NewFlagSet("route-authz-check", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	path := fs.String("baseline", routeAuthzBaselinePath, "the baseline file to compare against")
	write := fs.Bool("write", false, "regenerate the baseline from the registry instead of checking it")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	routes := httpapi.AllRouteAuthorizations()
	run := checkRouteAuthzBaseline
	if *write {
		run = writeRouteAuthzBaseline
	}
	if err := run(*path, routes, os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "route-authz-check: %v\n", err)
		return 1
	}
	return 0
}

func writeRouteAuthzBaseline(path string, routes []httpapi.RouteAuthorization, out io.Writer) error {
	var b strings.Builder
	b.WriteString(routeAuthzBaselineHeader)
	for _, r := range routes {
		fmt.Fprintf(&b, "%s\t%s\n", r.Pattern, r.Authorization)
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	_, _ = fmt.Fprintf(out, "route-authz-check: wrote %d route(s) to %s\n", len(routes), path)
	return nil
}

// readRouteAuthzBaseline returns the baseline as pattern to authorization, and the order it was
// read in, so a duplicate line can be named rather than silently collapsed.
func readRouteAuthzBaseline(path string) (map[string]string, error) {
	f, err := os.Open(path) //nolint:gosec // G304: the path is this file's own constant or a flag a developer typed.
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	defer func() { _ = f.Close() }()

	listed := map[string]string{}
	scanner := bufio.NewScanner(f)
	for line := 1; scanner.Scan(); line++ {
		text := strings.TrimRight(scanner.Text(), " \t")
		if text == "" || strings.HasPrefix(text, "#") {
			continue
		}
		pattern, authz, ok := strings.Cut(text, "\t")
		if !ok {
			return nil, fmt.Errorf("%s:%d: %q is not \"<METHOD> <path>\" followed by a tab and the authorization",
				path, line, text)
		}
		if _, duplicate := listed[pattern]; duplicate {
			return nil, fmt.Errorf("%s:%d: %s is listed more than once", path, line, pattern)
		}
		listed[pattern] = authz
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	return listed, nil
}

var errRouteAuthzBaseline = errors.New("the baseline and the registry disagree")

func checkRouteAuthzBaseline(path string, routes []httpapi.RouteAuthorization, out io.Writer) error {
	listed, err := readRouteAuthzBaseline(path)
	if err != nil {
		return err
	}

	registered := make(map[string]string, len(routes))
	for _, r := range routes {
		registered[r.Pattern] = r.Authorization
	}

	var unlisted, unregistered, changed []string
	for _, r := range routes {
		want, ok := listed[r.Pattern]
		switch {
		case !ok:
			unlisted = append(unlisted, fmt.Sprintf("  %s declares %s and is in no line of the baseline",
				r.Pattern, r.Authorization))
		case want != r.Authorization:
			changed = append(changed, fmt.Sprintf("  %s declares %s and the baseline says %s",
				r.Pattern, r.Authorization, want))
		}
	}
	for pattern, authz := range listed {
		if _, ok := registered[pattern]; !ok {
			unregistered = append(unregistered, fmt.Sprintf("  %s is in the baseline as %s and no route registers it",
				pattern, authz))
		}
	}
	sort.Strings(unlisted)
	sort.Strings(unregistered)
	sort.Strings(changed)

	_, _ = fmt.Fprintf(out, "route-authz-check: %d route(s) registered, %d line(s) in %s;"+
		" %d unlisted, %d unregistered, %d with a different authorization\n",
		len(routes), len(listed), path, len(unlisted), len(unregistered), len(changed))

	if len(unlisted)+len(unregistered)+len(changed) == 0 {
		return nil
	}
	if len(changed) > 0 {
		_, _ = fmt.Fprintf(out, "\nA route declares an authorization the baseline does not. This is the one a\n"+
			"security review has to read: a route weakened here is the 2026-10-14 pentest's own finding.\n")
		printRouteAuthzLines(out, changed)
	}
	if len(unlisted) > 0 {
		_, _ = fmt.Fprintf(out, "\nA route is registered and absent from the baseline. A route is born with a line\n"+
			"saying who may call it, reviewed in the same diff that adds the route.\n")
		printRouteAuthzLines(out, unlisted)
	}
	if len(unregistered) > 0 {
		_, _ = fmt.Fprintf(out, "\nThe baseline names a route nothing registers. Either the route was removed and the\n"+
			"line has to go with it, or the pattern is misspelled and the check above is not watching\n"+
			"the route somebody thought it was.\n")
		printRouteAuthzLines(out, unregistered)
	}
	_, _ = fmt.Fprintf(out, "\nAfter deciding each of these is correct, regenerate with"+
		" 'make route-authorization-baseline'.\n")
	return errRouteAuthzBaseline
}

func printRouteAuthzLines(out io.Writer, lines []string) {
	for _, l := range lines {
		_, _ = fmt.Fprintln(out, l)
	}
}
