// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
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
	// composeInternalService is the other end of the same boundary, in the same file. The portal
	// mounting data:/var/lib/peart read-write is safe only because this service mounts the evidence
	// volume on top of /var/lib/peart/evidence, which keeps the evidence content out of the data
	// volume the portal reads. Delete that one line and the portal reaches original evidence without a
	// single mount of its own changing.
	composeInternalService = "peart"
	evidenceDir            = "/var/lib/peart/evidence"
	evidenceVolume         = "evidence"
	masterKeyInContainer   = "/etc/peart/master.key"
	masterKeyFile          = "master.key"
)

// The second boundary in the same two artefacts: the render sidecar is the process that opens HTML
// derived from hostile content, and it must not be able to write the job directory that feeds it.
// render/app.py reads index.html and the assets and writes the PDF into a buffer that becomes the
// response body; the only call under the work root is a mkdir at startup, which writes nothing when
// the directory already exists, as it does on both installation paths because the volume is mounted
// there. peart stages the job, peart-render reads it, and the shared group exists for that reading.
const (
	composeRenderService = "peart-render"
	jobVolume            = "work"
	renderUnitPath       = "deploy/systemd/peart-render.service"
	jobReadOnlyDirective = "ReadOnlyPaths=/var/lib/peart/work"
)

// overrideNames are the files Docker Compose merges into the project with no flag asked for and
// nothing in the compose file pointing at them: their presence in the project directory is enough.
// That is the include hole with no key to refuse, so the refusal has to come from the filesystem.
var overrideNames = []string{
	"compose.override.yaml",
	"compose.override.yml",
	"docker-compose.override.yaml",
	"docker-compose.override.yml",
}

// cmdDeploymentIsolationCheck parses the deployment-isolation-check subcommand's flags and runs it.
//
// It is the compose half of a boundary whose systemd half portal-isolation-guard already defends.
// A separate target from that one on purpose: they read different artefacts, and one red naming one
// file is easier to act on than a combined message a reader has to take apart.
func cmdDeploymentIsolationCheck(args []string) int {
	fs := flag.NewFlagSet("deployment-isolation-check", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	composePath := fs.String("compose", "compose.yaml", "path to the compose file")
	renderUnit := fs.String("render-unit", renderUnitPath, "path to the render sidecar's systemd unit")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if err := runDeploymentIsolationCheck(*composePath, *renderUnit, os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "deployment-isolation-check: %v\n", err)
		return 1
	}
	return 0
}

// composeDoc is the only part of a compose file this check reads.
type composeDoc struct {
	// Include merges whole other compose files into this one, so a service this check believes it has
	// read could be assembled somewhere it never looked.
	Include  yaml.Node                 `yaml:"include"`
	Services map[string]composeService `yaml:"services"`
}

type composeService struct {
	// Nodes rather than strings, because a volume entry has two spellings: the short "src:dst:mode"
	// scalar and the long mapping with type/source/target. Reading it as a node lets both be
	// understood instead of one being silently skipped.
	Volumes []yaml.Node `yaml:"volumes"`
	// The four other ways compose puts a file inside a container. None is in use today and none is
	// modelled here; their presence is a refusal, not something to skip. A yaml.Node left at its zero
	// value is a key the file did not declare, which is how presence is told from emptiness.
	Secrets     yaml.Node `yaml:"secrets"`
	Configs     yaml.Node `yaml:"configs"`
	VolumesFrom yaml.Node `yaml:"volumes_from"`
	Extends     yaml.Node `yaml:"extends"`
}

// unmodelledKeys names the ways into the container this check does not read, in a fixed order so a
// failure reads the same twice.
func (s composeService) unmodelledKeys() []string {
	var keys []string
	for _, k := range []struct {
		name string
		node yaml.Node
	}{
		{"secrets", s.Secrets},
		{"configs", s.Configs},
		{"volumes_from", s.VolumesFrom},
		{"extends", s.Extends},
	} {
		if k.node.Kind != 0 {
			keys = append(keys, k.name)
		}
	}
	return keys
}

// composeMount is one volume entry, reduced to the two sides that decide this question.
type composeMount struct {
	source   string
	target   string
	readOnly bool
	raw      string
}

// refuseOverrideFiles refuses an override file sitting next to the compose file.
//
// This is the one part of the check that looks at the filesystem rather than at the content of the
// file it was given, and the directory it looks in is the directory of that file -- never the working
// directory. That is deliberate in both directions: a test with a temporary directory must not be
// failed by the repository's own files, and the repository must not be judged by a test's leftovers.
//
// Why a filesystem check at all: include is refused by name because the compose file declares it, and
// these four are not declared anywhere. Compose merges them because they exist, so existing is the
// only thing there is to refuse.
func refuseOverrideFiles(composePath string) error {
	dir := path.Dir(filepath.ToSlash(composePath))
	for _, name := range overrideNames {
		found := filepath.Join(filepath.FromSlash(dir), name)
		if _, err := os.Stat(found); err == nil {
			return fmt.Errorf("%s exists beside %s: Docker Compose merges that file into the project"+
				" with no flag and no mention in the compose file, just for being there, so every"+
				" service this check read may be something else by the time it runs. Three ways out,"+
				" and the middle one is probably what you want: this check learns to read the override;"+
				" or the file is named something outside the four Compose merges on its own and is"+
				" passed explicitly, as in `docker compose -f compose.yaml -f local.yaml up`, which"+
				" Compose supports and this check does not have to know about; or the file does not"+
				" exist", found, composePath)
		}
	}
	return nil
}

// refuseUnmodelledKeys refuses a service that opens a door this check cannot read.
//
// Applied to every service this check draws a conclusion from, and not only to the portal: it reads
// peart's volumes to confirm the evidence is pinned and peart-render's to confirm the job directory is
// read-only, and a conclusion from volumes alone is wrong the moment another key moves files in. The
// concrete case is not hypothetical: volumes_from: [peart] on peart-render, with the :ro entry left in
// place, imports the writable job mount while the loop finds the read-only one and returns satisfied.
//
// The rule is about what the check does not read, never about the direction the omission happens to
// fall in. peart's own omission would fail closed today, because an unpinned evidence volume is a
// refusal; that is luck, not a reason to leave it out.
func refuseUnmodelledKeys(name string, service composeService, composePath string) error {
	keys := service.unmodelledKeys()
	if len(keys) == 0 {
		return nil
	}
	return fmt.Errorf("the %q service in %s declares %s, which puts content inside the container by a"+
		" route this check does not read: it judges volumes and nothing else. Teaching it to read that"+
		" key, or not using it on %q, is the decision to make -- a guard that skips what it does not"+
		" understand is the same as no guard, only more expensive to find out",
		name, composePath, strings.Join(keys, ", "), name)
}

// runDeploymentIsolationCheck fails when the compose file's portal service mounts the original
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
func runDeploymentIsolationCheck(composePath, renderUnit string, out io.Writer) error {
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

	if doc.Include.Kind != 0 {
		return fmt.Errorf("%s declares include at the top level: that merges other compose files into"+
			" this one, so the service this check reads may be assembled somewhere it never looked."+
			" Teaching this check to follow include, or not using it, is the decision to make",
			composePath)
	}

	if err := refuseOverrideFiles(composePath); err != nil {
		return err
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
	if err := refuseUnmodelledKeys(composePortalService, service, composePath); err != nil {
		return err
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

	internal, ok := doc.Services[composeInternalService]
	if !ok {
		return fmt.Errorf("%s declares no %q service: it is the other end of this boundary, and without"+
			" it there is nothing keeping the evidence out of the volume the portal reads. A service"+
			" that is gone is not a service whose mounts can be confirmed", composePath,
			composeInternalService)
	}
	if err := refuseUnmodelledKeys(composeInternalService, internal, composePath); err != nil {
		return err
	}
	if !pinsEvidence(internal) {
		return fmt.Errorf("the %q service in %s declares no mount of the %q volume at %s, and that one"+
			" line is what makes the portal safe: the portal mounts the data volume read-write at the"+
			" directory above, so with the evidence not pinned on top of it, %q writes original evidence"+
			" into the volume the internet-facing process reads. The boundary has two ends in this file"+
			" -- what the portal does not mount, and what this service mounts so that what the portal"+
			" does mount stays safe", composeInternalService, composePath, evidenceVolume, evidenceDir,
			composeInternalService)
	}

	if err := checkJobDirectoryIsReadOnly(doc, composePath, renderUnit); err != nil {
		return err
	}

	_, _ = fmt.Fprintf(out, "deployment-isolation-check: the %q service mounts %d volume(s), none of them"+
		" the evidence or the master key, %q pins the evidence volume at %s, and the %q job mount is"+
		" read-only in both deployment paths\n",
		composePortalService, len(service.Volumes), composeInternalService, evidenceDir, jobVolume)
	return nil
}

// checkJobDirectoryIsReadOnly judges the second boundary at both of its ends: the systemd unit's
// ReadOnlyPaths directive and the compose mount of the job volume into the sidecar.
//
// Both, and not whichever one is convenient, because hardening one leaves the asymmetry pointing the
// other way: the two installations disagreed on exactly this for as long as the compose file existed,
// and the unit's directive would become decoration the first time somebody decided the container
// already covered it.
//
// The compose end goes through the parser, never a grep: a mount is read-only in short syntax with a
// mode field and in long syntax with read_only, and a grep for "work:/work:ro" approves the long
// spelling without looking at it.
func checkJobDirectoryIsReadOnly(doc composeDoc, composePath, renderUnit string) error {
	unit, err := os.ReadFile(renderUnit) //nolint:gosec // path is this subcommand's own -render-unit flag
	switch {
	case errors.Is(err, os.ErrNotExist):
		return fmt.Errorf("%s is missing: it is the systemd end of the job-directory boundary, and"+
			" without it there is nothing to confirm. Restore it rather than removing this check",
			renderUnit)
	case err != nil:
		return fmt.Errorf("read %s: %w", renderUnit, err)
	}
	if !declaresDirective(unit, jobReadOnlyDirective) {
		return fmt.Errorf("%s declares no %s: that directive is what keeps the sidecar -- the process"+
			" that opens HTML derived from hostile content -- from writing the job directory that feeds"+
			" it. The compose path declares the same thing as a read-only mount, and the two installing"+
			" paths must not disagree about it, because they already did once", renderUnit,
			jobReadOnlyDirective)
	}

	render, ok := doc.Services[composeRenderService]
	if !ok {
		return fmt.Errorf("%s declares no %q service: it is the compose end of the job-directory"+
			" boundary, and a service that is gone is not a service whose mounts can be confirmed",
			composePath, composeRenderService)
	}
	if err := refuseUnmodelledKeys(composeRenderService, render, composePath); err != nil {
		return err
	}
	for _, node := range render.Volumes {
		mount, err := readMount(node)
		if err != nil {
			return fmt.Errorf("the %q service in %s has a volume entry this check cannot read (%v):"+
				" failing rather than passing over an entry nobody understood", composeRenderService,
				composePath, err)
		}
		if mount.source != jobVolume {
			continue
		}
		if !mount.readOnly {
			return fmt.Errorf("the %q service in %s mounts the %q volume writable (%s): the sidecar"+
				" opens HTML derived from hostile content and must only read the job directory. %s"+
				" already declares %s for the other installation path; add :ro to the short form, or"+
				" read_only: true to the long one", composeRenderService, composePath, jobVolume,
				mount.raw, renderUnit, jobReadOnlyDirective)
		}
		return nil
	}
	return fmt.Errorf("the %q service in %s mounts no %q volume: approval by absence is the one thing"+
		" this must never give, because a mount that is not there today is a mount somebody adds"+
		" tomorrow without this check having an opinion", composeRenderService, composePath, jobVolume)
}

// declaresDirective reports whether the unit carries the directive as a line of its own, so a mention
// inside a comment is not mistaken for a declaration.
func declaresDirective(unit []byte, directive string) bool {
	for _, line := range strings.Split(string(unit), "\n") {
		if strings.TrimSpace(line) == directive {
			return true
		}
	}
	return false
}

// pinsEvidence reports whether the service mounts the evidence volume at the evidence directory.
//
// Target cleaned before comparing, the same way the boundary check cleans it, so the same path
// written two ways is the same path. An entry this check cannot read counts as not pinning: that is
// the fail-closed direction, and the portal's own loop refuses the file for such an entry anyway.
func pinsEvidence(service composeService) bool {
	for _, node := range service.Volumes {
		mount, err := readMount(node)
		if err != nil {
			continue
		}
		if mount.source == evidenceVolume && path.Clean(mount.target) == evidenceDir {
			return true
		}
	}
	return false
}

// readMount reduces one volume entry to its source and target, understanding both spellings.
func readMount(node yaml.Node) (composeMount, error) {
	switch node.Kind {
	case yaml.ScalarNode:
		return shortMount(node.Value), nil
	case yaml.MappingNode:
		var long struct {
			Source   string `yaml:"source"`
			Target   string `yaml:"target"`
			ReadOnly bool   `yaml:"read_only"`
		}
		if err := node.Decode(&long); err != nil {
			return composeMount{}, err
		}
		return composeMount{
			source: long.Source, target: long.Target, readOnly: long.ReadOnly,
			raw: fmt.Sprintf("source: %s, target: %s, read_only: %t",
				long.Source, long.Target, long.ReadOnly),
		}, nil
	default:
		return composeMount{}, fmt.Errorf("a volume entry is neither a string nor a mapping")
	}
}

// shortMount splits the "source:target:mode" spelling. One field is an anonymous volume, which has a
// target and no source.
//
// The mode field carries a comma-separated list, so "ro" is looked for among options rather than
// compared to the whole field: "ro,z" is read-only just as much as "ro" is.
func shortMount(value string) composeMount {
	parts := strings.Split(value, ":")
	switch len(parts) {
	case 1:
		return composeMount{target: parts[0], raw: value}
	case 2:
		return composeMount{source: parts[0], target: parts[1], raw: value}
	default:
		return composeMount{
			source: parts[0], target: parts[1], readOnly: hasReadOnlyOption(parts[2]), raw: value,
		}
	}
}

// hasReadOnlyOption reports whether a short-syntax mode field asks for a read-only mount.
func hasReadOnlyOption(mode string) bool {
	for _, option := range strings.Split(mode, ",") {
		if strings.TrimSpace(option) == "ro" {
			return true
		}
	}
	return false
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
