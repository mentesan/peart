// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// cmdSeverityRankCheck parses the severity-rank-check subcommand's flags and runs
// runSeverityRankCheck against -portal-spec and -component.
//
// `make severity-rank-guard` calls this. It exists because the portal's findings table is now
// ordered by the browser from the moment it loads (task NOTHING-MOVES-THAT-THE-READER-DID-NOT-MOVE),
// so the gravity table in the component and the severities the contract declares have to be the same
// set, not merely overlap. A severity the component does not know sorts to the end of the list with
// nothing on the screen saying so, and the client then reads an order the report does not have.
func cmdSeverityRankCheck(args []string) int {
	fs := flag.NewFlagSet("severity-rank-check", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	specPath := fs.String("portal-spec", "api/openapi-portal.yaml", "path to the portal OpenAPI contract")
	componentPath := fs.String(
		"component", "web/portal/js/components/engagement-detail.js",
		"path to the component declaring the client-side gravity table",
	)
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if err := runSeverityRankCheck(*specPath, *componentPath, os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "severity-rank-check: %v\n", err)
		return 1
	}
	return 0
}

// severityRankPattern finds the component's own static SEVERITY_RANK initialiser and captures its
// body. It is anchored on the declaration rather than on any key, so a table renamed or moved fails
// to match and is reported as missing instead of silently comparing an empty set -- the shape of
// check that passes because it found nothing is the one worth refusing to write.
var severityRankPattern = regexp.MustCompile(`(?s)static\s+SEVERITY_RANK\s*=\s*\{(.*?)\}`)

// severityRankKeyPattern reads one key of that initialiser, quoted or bare.
var severityRankKeyPattern = regexp.MustCompile(`(?m)["']?([A-Za-z_][A-Za-z0-9_]*)["']?\s*:`)

// runSeverityRankCheck fails unless the severities the portal contract declares and the ones the
// component ranks are exactly the same set, and says which side each difference is on.
func runSeverityRankCheck(specPath, componentPath string, out io.Writer) error {
	declared, err := severityEnumFromSpec(specPath)
	if err != nil {
		return err
	}
	ranked, err := severityKeysFromComponent(componentPath)
	if err != nil {
		return err
	}

	missing := difference(declared, ranked)
	extra := difference(ranked, declared)
	if len(missing) == 0 && len(extra) == 0 {
		// The success line is progress output, not a result: a failed write to it cannot change the
		// verdict this function returns, and swallowing it keeps a closed stdout from turning a
		// passing gate into a failing one.
		_, _ = fmt.Fprintf(out, "severity-rank-check: %d severities, and %s ranks all of them\n",
			len(declared), componentPath)
		return nil
	}

	var b strings.Builder
	if len(missing) > 0 {
		fmt.Fprintf(&b, "declared in %s and not ranked in %s: %s. A severity with no rank sorts to"+
			" the end of the list with nothing on the screen saying so",
			specPath, componentPath, strings.Join(missing, ", "))
	}
	if len(extra) > 0 {
		if b.Len() > 0 {
			b.WriteString("; ")
		}
		fmt.Fprintf(&b, "ranked in %s and not declared in %s: %s. A rank for a severity the contract"+
			" cannot return is dead weight that reads as coverage",
			componentPath, specPath, strings.Join(extra, ", "))
	}
	return errors.New(b.String())
}

// severityEnumFromSpec reads components.schemas.Severity.enum.
func severityEnumFromSpec(path string) ([]string, error) {
	// G304 false positive: path is always this subcommand's own -portal-spec CLI flag, process-
	// startup only, the same reasoning portal-fieldcheck's own suppressions document.
	raw, err := os.ReadFile(path) //nolint:gosec
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	var doc struct {
		Components struct {
			Schemas struct {
				Severity struct {
					Enum []string `yaml:"enum"`
				} `yaml:"Severity"`
			} `yaml:"schemas"`
		} `yaml:"components"`
	}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	enum := doc.Components.Schemas.Severity.Enum
	if len(enum) == 0 {
		return nil, fmt.Errorf("%s declares no components.schemas.Severity.enum: with nothing to"+
			" compare against, this check would pass over any component at all", path)
	}
	return enum, nil
}

// severityKeysFromComponent reads the keys of the component's own static SEVERITY_RANK.
func severityKeysFromComponent(path string) ([]string, error) {
	// G304 false positive: path is always this subcommand's own -component CLI flag, process-startup
	// only.
	raw, err := os.ReadFile(path) //nolint:gosec
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	m := severityRankPattern.FindSubmatch(raw)
	if m == nil {
		return nil, fmt.Errorf("%s declares no static SEVERITY_RANK: the table this check exists to"+
			" compare is gone or renamed, which is a finding and not an empty comparison", path)
	}
	var keys []string
	for _, k := range severityRankKeyPattern.FindAllSubmatch(m[1], -1) {
		keys = append(keys, string(k[1]))
	}
	if len(keys) == 0 {
		return nil, fmt.Errorf("%s declares an empty SEVERITY_RANK", path)
	}
	return keys, nil
}

// difference returns the members of a that are not in b, sorted so the message is stable.
func difference(a, b []string) []string {
	in := make(map[string]bool, len(b))
	for _, s := range b {
		in[s] = true
	}
	var out []string
	for _, s := range a {
		if !in[s] {
			out = append(out, s)
		}
	}
	sort.Strings(out)
	return out
}
