// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path"
	"strings"

	"gopkg.in/yaml.v3"
)

// The boundary this checks, written once here and declared twice in the repository: as
// InaccessiblePaths= in deploy/systemd/peart-portal.service, and as the absence of two mounts in
// compose.yaml. Two declarations of one rule, because the two deployment artefacts have no common
// language -- not two rules.
//
// Why these two and nothing else: the portal is the surface exposed to the internet, and
// compromising it must not reach the original evidence a client gave us, nor the key that decrypts
// it. Renditions and generated reports are not encrypted with that key in the first place, which is
// why they are mounted and these are not.
const (
	composePortalService = "peart-portal"
	evidenceDir          = "/var/lib/peart/evidence"
	evidenceVolume       = "evidence"
	masterKeyInContainer = "/etc/peart/master.key"
	masterKeyFile        = "master.key"
)

// cmdComposeIsolationCheck parses the compose-isolation-check subcommand's flags and runs it.
//
// It is the compose half of a boundary whose systemd half portal-isolation-guard already defends.
// A separate target from that one on purpose: they read different artefacts, and one red naming one
// file is easier to act on than a combined message a reader has to take apart.
func cmdComposeIsolationCheck(args []string) int {
	fs := flag.NewFlagSet("compose-isolation-check", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	composePath := fs.String("compose", "compose.yaml", "path to the compose file")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if err := runComposeIsolationCheck(*composePath, os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "compose-isolation-check: %v\n", err)
		return 1
	}
	return 0
}

// composeDoc is the only part of a compose file this check reads.
type composeDoc struct {
	Services map[string]composeService `yaml:"services"`
}

type composeService struct {
	// Nodes rather than strings, because a volume entry has two spellings: the short "src:dst:mode"
	// scalar and the long mapping with type/source/target. Reading it as a node lets both be
	// understood instead of one being silently skipped.
	Volumes []yaml.Node `yaml:"volumes"`
}

// composeMount is one volume entry, reduced to the two sides that decide this question.
type composeMount struct {
	source string
	target string
	raw    string
}

// runComposeIsolationCheck fails when the compose file's portal service mounts the original
// evidence or the master key.
//
// Read with the YAML parser and not with grep, deliberately: a textual check over YAML is fooled by
// reordering, an anchor, a quoted block or a map written inline, and a guard over a security
// boundary that formatting can fool is worse than none.
//
// What it does not and cannot see, said plainly rather than left to be assumed: a mount whose source
// is some host directory that happens to be where the evidence volume's data lives, or a differently
// named volume an operator has pointed at the same storage. The file cannot tell, and neither can
// this. It governs what this repository publishes.
func runComposeIsolationCheck(composePath string, out io.Writer) error {
	raw, err := os.ReadFile(composePath) //nolint:gosec // path is this subcommand's own -compose flag
	switch {
	case errors.Is(err, os.ErrNotExist):
		return fmt.Errorf("%s is missing: it is one of the two deployment artefacts this repository"+
			" publishes, and the portal's isolation is declared in it by the absence of two mounts."+
			" Restore it rather than removing this check", composePath)
	case err != nil:
		return fmt.Errorf("read %s: %w", composePath, err)
	}

	var doc composeDoc
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return fmt.Errorf("%s is not valid YAML, so what it mounts cannot be read and must not be"+
			" assumed: %w", composePath, err)
	}

	service, ok := doc.Services[composePortalService]
	if !ok {
		return fmt.Errorf("%s declares no %q service: a service that is gone is not a service that is"+
			" isolated, and this check has nothing left to confirm. If the portal moved, move this"+
			" check with it", composePath, composePortalService)
	}
	if len(service.Volumes) == 0 {
		return fmt.Errorf("the %q service in %s lists no volumes: that may be correct, and it is also"+
			" exactly what an unreadable or restructured file looks like from here, so it fails rather"+
			" than reporting success having read nothing", composePortalService, composePath)
	}

	var reasons []string
	for _, node := range service.Volumes {
		mount, err := readMount(node)
		if err != nil {
			return fmt.Errorf("the %q service in %s has a volume entry this check cannot read (%v):"+
				" failing rather than passing over an entry nobody understood", composePortalService,
				composePath, err)
		}
		if why := mountCrossesTheBoundary(mount); why != "" {
			reasons = append(reasons, fmt.Sprintf("  %s\n      %s", mount.raw, why))
		}
	}

	if len(reasons) > 0 {
		return fmt.Errorf("the %q service in %s reaches past the boundary it is supposed to keep:\n%s\n"+
			"the same boundary is declared for the other deployment path as InaccessiblePaths= in"+
			" deploy/systemd/peart-portal.service, which portal-isolation-guard checks. Two"+
			" declarations of one rule: the portal is the surface exposed to the internet, and"+
			" compromising it must not reach original evidence or the key that decrypts it",
			composePortalService, composePath, strings.Join(reasons, "\n"))
	}

	_, _ = fmt.Fprintf(out, "compose-isolation-check: the %q service mounts %d volume(s), none of them"+
		" the evidence or the master key\n", composePortalService, len(service.Volumes))
	return nil
}

// readMount reduces one volume entry to its source and target, understanding both spellings.
func readMount(node yaml.Node) (composeMount, error) {
	switch node.Kind {
	case yaml.ScalarNode:
		return shortMount(node.Value), nil
	case yaml.MappingNode:
		var long struct {
			Source string `yaml:"source"`
			Target string `yaml:"target"`
		}
		if err := node.Decode(&long); err != nil {
			return composeMount{}, err
		}
		return composeMount{
			source: long.Source, target: long.Target,
			raw: fmt.Sprintf("source: %s, target: %s", long.Source, long.Target),
		}, nil
	default:
		return composeMount{}, fmt.Errorf("a volume entry is neither a string nor a mapping")
	}
}

// shortMount splits the "source:target:mode" spelling. One field is an anonymous volume, which has a
// target and no source.
func shortMount(value string) composeMount {
	parts := strings.Split(value, ":")
	switch len(parts) {
	case 1:
		return composeMount{target: parts[0], raw: value}
	default:
		return composeMount{source: parts[0], target: parts[1], raw: value}
	}
}

// mountCrossesTheBoundary returns why a mount reaches evidence or the key, or "" when it does not.
//
// Both sides are judged, because either one is enough. The source side catches the evidence volume
// mounted anywhere at all, under any name inside the container. The target side catches any other
// source mounted at or inside the evidence directory, or at the key's own path.
//
// An ancestor on the target side is deliberately not a finding: data:/var/lib/peart is the directory
// above the evidence one and is correct, because what a mount exposes is the content of its source,
// and that source is the database volume. Flagging it would fail the file as it stands, which is the
// definition of a guard nobody can keep.
func mountCrossesTheBoundary(m composeMount) string {
	if m.source == evidenceVolume {
		return "its source is the evidence volume, which is the original evidence a client gave us"
	}
	if m.source != "" && path.Base(path.Clean(m.source)) == masterKeyFile {
		return "its source is the master key file, which decrypts that evidence"
	}
	if target := path.Clean(m.target); target == evidenceDir || strings.HasPrefix(target, evidenceDir+"/") {
		return "its target is the evidence directory, or a path inside it"
	}
	if path.Clean(m.target) == masterKeyInContainer {
		return "its target is the path the master key is read from"
	}
	return ""
}
