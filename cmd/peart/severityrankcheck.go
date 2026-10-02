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
	"strconv"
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

// severityRankEntryPattern reads one entry of that initialiser: the key, quoted or bare, and the raw
// text of its value up to the next comma or the end of the table.
//
// The value is captured as text and parsed afterwards rather than matched as a number, so a value
// this check cannot read is reported as unreadable instead of making its key vanish from the set. A
// key that silently disappeared would be reported as "declared and not ranked", which names the
// wrong file and sends whoever reads it to look for a missing entry that is right there.
var severityRankEntryPattern = regexp.MustCompile(`(?m)["']?([A-Za-z_][A-Za-z0-9_]*)["']?\s*:\s*([^,}\n]+)`)

// severityRank is one entry of the component's table.
type severityRank struct {
	name string
	rank int
}

// runSeverityRankCheck holds the portal's gravity table to the portal contract in three ways.
//
// Same set, which is what this check first did and says which side each difference is on. Then the
// two the set comparison never reached (task THE-GUARD-READS-THE-ORDER-NOT-THE-SET): ordering the
// component's severities by their rank value has to reproduce the enum's own order, and the rank
// values have to be exactly 0..n-1.
//
// Comparing sets approved any permutation of the ranks, including the exact reversal, which is the
// one thing the property this guard exists for forbids: the client's table is sorted by these ranks
// from the moment it loads, so the order is what the reader sees. A guard that measured only the set
// agreed with the truth by accident.
func runSeverityRankCheck(specPath, componentPath string, out io.Writer) error {
	declared, err := severityEnumFromSpec(specPath)
	if err != nil {
		return err
	}
	entries, err := severityRanksFromComponent(componentPath)
	if err != nil {
		return err
	}
	ranked := make([]string, 0, len(entries))
	for _, e := range entries {
		ranked = append(ranked, e.name)
	}

	missing := difference(declared, ranked)
	extra := difference(ranked, declared)
	if len(missing) == 0 && len(extra) == 0 {
		return checkSeverityRankOrder(declared, entries, specPath, componentPath, out)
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

// checkSeverityRankOrder is the half a set comparison cannot do: the ranks in gravity order, and the
// ranks being contiguous from zero.
//
// Both are checked and both are reported, rather than returning at the first: they fail for different
// reasons and someone who fixed one would otherwise run the gate again to discover the other.
func checkSeverityRankOrder(
	declared []string, entries []severityRank, specPath, componentPath string, out io.Writer,
) error {
	byRank := make([]severityRank, len(entries))
	copy(byRank, entries)
	sort.Slice(byRank, func(i, j int) bool { return byRank[i].rank < byRank[j].rank })
	inRankOrder := make([]string, 0, len(byRank))
	ranks := make([]int, 0, len(byRank))
	for _, e := range byRank {
		inRankOrder = append(inRankOrder, e.name)
		ranks = append(ranks, e.rank)
	}

	var b strings.Builder
	if strings.Join(inRankOrder, ",") != strings.Join(declared, ",") {
		fmt.Fprintf(&b, "%s ranks the severities in the order %s and %s declares them %s. The"+
			" client's table is sorted by these ranks from the moment it loads, so a disagreement here"+
			" is the reader seeing an order the report does not have, with nothing on the screen saying"+
			" so. Note that the order compared is the rank values, not the order the keys happen to"+
			" appear in the file, and that the order of components.schemas.Severity.enum is therefore"+
			" load bearing",
			componentPath, strings.Join(inRankOrder, ", "), specPath, strings.Join(declared, ", "))
	}
	if !contiguousFromZero(ranks) {
		if b.Len() > 0 {
			b.WriteString("; ")
		}
		fmt.Fprintf(&b, "the ranks in %s are %s, which is not 0..%d. This is about the handling of a"+
			" severity the table does not know, not about the tidiness of the numbering: the component"+
			" falls back to Object.keys(SEVERITY_RANK).length for one, and that value only sorts last"+
			" while the valid ranks run contiguously from zero. With a gap, an unknown severity lands"+
			" among the valid ones instead of after them",
			componentPath, formatRanks(ranks), len(ranks)-1)
	}
	if b.Len() > 0 {
		return errors.New(b.String())
	}

	// The success line is progress output, not a result: a failed write to it cannot change the
	// verdict this function returns, and swallowing it keeps a closed stdout from turning a passing
	// gate into a failing one.
	_, _ = fmt.Fprintf(out, "severity-rank-check: %d severities, and %s ranks them 0..%d in the order"+
		" %s declares\n", len(declared), componentPath, len(ranks)-1, specPath)
	return nil
}

// contiguousFromZero reports whether sorted holds exactly 0..len(sorted)-1. Duplicates fail it, which
// is wanted: two severities sharing a rank sort against each other arbitrarily.
func contiguousFromZero(sorted []int) bool {
	for i, r := range sorted {
		if r != i {
			return false
		}
	}
	return true
}

// formatRanks renders ranks for a message.
func formatRanks(ranks []int) string {
	parts := make([]string, 0, len(ranks))
	for _, r := range ranks {
		parts = append(parts, strconv.Itoa(r))
	}
	return strings.Join(parts, ", ")
}

// severityRanksFromComponent reads the entries of the component's own static SEVERITY_RANK, in the
// order they appear in the file.
func severityRanksFromComponent(path string) ([]severityRank, error) {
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
	var entries []severityRank
	for _, e := range severityRankEntryPattern.FindAllSubmatch(m[1], -1) {
		name, raw := string(e[1]), strings.TrimSpace(string(e[2]))
		rank, convErr := strconv.Atoi(raw)
		if convErr != nil {
			return nil, fmt.Errorf("%s ranks %q as %q, which is not a whole number: this check compares"+
				" rank values, so a value it cannot read is a value it cannot compare", path, name, raw)
		}
		entries = append(entries, severityRank{name: name, rank: rank})
	}
	if len(entries) == 0 {
		return nil, fmt.Errorf("%s declares an empty SEVERITY_RANK", path)
	}
	return entries, nil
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
