// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
)

// The image platform check asserts three things about the root Dockerfile's build stage, which
// together are what makes a published multi-platform image carry the right binary per architecture:
//
//  1. the stage's FROM carries --platform=$BUILDPLATFORM, so the Go compiler runs natively on the
//     build platform instead of under QEMU on the destination's;
//  2. the stage declares TARGETOS and TARGETARCH as ARG and with no default, which is the form that
//     brings BuildKit's per-destination arguments into it rather than overriding them;
//  3. every go build in the stage takes GOOS from the first and GOARCH from the second.
//
// What the property protects against is a failure that arrives after signing: a binary for the
// build platform copied into the image of another architecture, signed and published with its
// digest in a public transparency log, failing with "exec format error" on the machine that pulled
// it and nowhere earlier.
//
// This reads the input and never the result. A wrong binary produced by any other cause -- a
// variable overwritten further down, a new stage that recompiles, a toolchain defect -- passes
// here. Only an inspection of the published image proves the image, and that belongs to the
// release, not to the gate; the green line says so too, so that nobody reads it as a guarantee.
//
// Unrecognised shape fails and never contributes zero: no stage named build, more than one, no go
// build inside it, or a file that cannot be read are refusals that name the reading which failed,
// because absence of reading and absence of defect are opposite facts. It is the coupling to this
// file's shape that group-contract-guard already took, with the same cure.
const (
	// dockerfileDefault is the image this check is about: the root Dockerfile, never render's own,
	// which builds a Python sidecar and has no Go compilation to place.
	dockerfileDefault = "Dockerfile"
	// dockerfileBuildStage is the stage name the three assertions are read from. Finding the stage by
	// name is what lets a rename be a refusal rather than a silent pass over nothing.
	dockerfileBuildStage = "build"
)

// dockerfileFrom matches an instruction that opens a stage, anchored so that `COPY --from=build` in a
// later stage is not mistaken for one.
var dockerfileFrom = regexp.MustCompile(`(?i)^FROM\s`)

// dockerfileStageName captures the name a FROM declares, which is the only thing that ties the
// assertions to a stage rather than to a position in the file.
var dockerfileStageName = regexp.MustCompile(`(?i)\sAS\s+(\S+)\s*$`)

// dockerfileArg captures everything an ARG declares, one or more names per instruction.
var dockerfileArg = regexp.MustCompile(`(?i)^ARG\s+(.*)$`)

// buildPlatformPin matches the pin in both spellings BuildKit accepts, `$BUILDPLATFORM` and
// `${BUILDPLATFORM}`, because they mean the same thing and a guard about the property must not become
// a guard about which of the two somebody typed.
var buildPlatformPin = regexp.MustCompile(`--platform=\$\{?BUILDPLATFORM\}?(\s|$)`)

// goBuildInvocation matches the compilation itself. Plain `go`, with no $(GO) spelling: inside the
// image the toolchain is the one the base image ships, never a Makefile variable.
var goBuildInvocation = regexp.MustCompile(`\bgo\s+build\b`)

// goosFromTarget and goarchFromTarget match the target coming from the stage's own arguments, quoted
// or bare and braced or not. A literal (`GOARCH=arm64`) does not match, which is the point: it would
// pin every destination to one architecture.
var (
	goosFromTarget   = regexp.MustCompile(`\bGOOS=["']?\$\{?TARGETOS\}?["']?`)
	goarchFromTarget = regexp.MustCompile(`\bGOARCH=["']?\$\{?TARGETARCH\}?["']?`)
)

// dockerfileStage is one FROM and everything until the next one.
type dockerfileStage struct {
	name  string
	from  string
	lines []string
}

func cmdImagePlatformCheck(args []string) int {
	fs := flag.NewFlagSet("image-platform-check", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	path := fs.String("dockerfile", dockerfileDefault, "path to the Dockerfile whose build stage carries the property")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if err := runImagePlatformCheck(*path, os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "image-platform-check: %v\n", err)
		return 1
	}
	return 0
}

// runImagePlatformCheck fails when the build stage stops compiling natively for the destination, and
// equally when it cannot be read well enough to say.
func runImagePlatformCheck(path string, out io.Writer) error {
	raw, err := os.ReadFile(path) //nolint:gosec // path is this subcommand's own -dockerfile flag
	if err != nil {
		return fmt.Errorf("cannot read %s, so nothing about the build stage was measured: %w", path, err)
	}
	stages := dockerfileStages(dockerfileLines(raw))
	var named []dockerfileStage
	for _, stage := range stages {
		if strings.EqualFold(stage.name, dockerfileBuildStage) {
			named = append(named, stage)
		}
	}
	switch len(named) {
	case 1:
	case 0:
		return fmt.Errorf("%s names no stage %q among its %d stage(s), so the three assertions had nothing to "+
			"read; this check finds the compiling stage by that name", path, dockerfileBuildStage, len(stages))
	default:
		return fmt.Errorf("%s names %d stages %q and this check cannot tell which one compiles; the property "+
			"belongs to one stage", path, len(named), dockerfileBuildStage)
	}
	stage := named[0]

	failures := stage.platformFailures()
	builds, buildFailures := stage.targetFailures()
	if builds == 0 {
		return fmt.Errorf("the %q stage of %s runs no `go build`, so assertion 3 had nothing to read; a "+
			"compilation moved out of this stage is a shape change to be decided, not discovered",
			stage.name, path)
	}
	failures = append(failures, buildFailures...)
	if len(failures) > 0 {
		var b strings.Builder
		fmt.Fprintf(&b, "the %q stage of %s no longer carries the platform property:", stage.name, path)
		for _, failure := range failures {
			fmt.Fprintf(&b, "\n  %s", failure)
		}
		b.WriteString("\n  What the property protects: a binary for the build platform copied into the image of " +
			"another architecture, signed and published, failing with \"exec format error\" on the machine that " +
			"pulled it.")
		return errors.New(b.String())
	}
	// Discarded deliberately, as the sibling checks do: a failed write to the gate's own stdout has no
	// repair available here, and the verdict this check exists to deliver is the exit status.
	_, _ = fmt.Fprintf(out, "image-platform-check: the %q stage of %s is pinned to $BUILDPLATFORM, declares "+
		"TARGETOS and TARGETARCH with no default, and all %d `go build` line(s) take their target from them. "+
		"This reads the "+
		"input: only an inspection of the published image proves the binary matches the architecture it ships "+
		"under.\n", stage.name, path, builds)
	return nil
}

// platformFailures reports assertions 1 and 2, the pin and the two arguments.
func (s dockerfileStage) platformFailures() []string {
	var failures []string
	if !buildPlatformPin.MatchString(s.from) {
		failures = append(failures, fmt.Sprintf("assertion 1, the pin: the FROM of the %q stage carries no "+
			"--platform=$BUILDPLATFORM, so BuildKit instantiates the stage once per destination and the "+
			"compiler runs under emulation: %s", s.name, shortenDockerfileLine(s.from)))
	}
	declared := map[string]string{}
	for _, line := range s.lines {
		match := dockerfileArg.FindStringSubmatch(line)
		if match == nil {
			continue
		}
		for _, token := range strings.Fields(match[1]) {
			name := token
			if i := strings.IndexByte(token, '='); i >= 0 {
				name = token[:i]
			}
			declared[strings.ToUpper(name)] = token
		}
	}
	for _, name := range []string{"TARGETOS", "TARGETARCH"} {
		token, ok := declared[name]
		switch {
		case !ok:
			failures = append(failures, fmt.Sprintf("assertion 2, the arguments: the %q stage declares no ARG "+
				"%s. A predefined platform argument the stage does not declare expands empty inside it, and "+
				"`GOOS= GOARCH= go build` does not fail, it builds for the build platform", s.name, name))
		case strings.Contains(token, "="):
			failures = append(failures, fmt.Sprintf("assertion 2, the arguments: the %q stage declares %q with "+
				"a default, which overrides what BuildKit passes per destination instead of importing it; "+
				"`ARG %s` on its own is the form that brings the destination's value in", s.name, token, name))
		}
	}
	return failures
}

// targetFailures reports assertion 3, and the count of compilations it judged.
func (s dockerfileStage) targetFailures() (int, []string) {
	builds := 0
	var failures []string
	for _, line := range s.lines {
		if !goBuildInvocation.MatchString(line) {
			continue
		}
		builds++
		var missing []string
		if !goosFromTarget.MatchString(line) {
			missing = append(missing, "GOOS from TARGETOS")
		}
		if !goarchFromTarget.MatchString(line) {
			missing = append(missing, "GOARCH from TARGETARCH")
		}
		if len(missing) == 0 {
			continue
		}
		failures = append(failures, fmt.Sprintf("assertion 3, the target: a `go build` in the %q stage takes no "+
			"%s, so it compiles for whatever the stage's own platform is: %s",
			s.name, strings.Join(missing, " and no "), shortenDockerfileLine(line)))
	}
	return builds, failures
}

// dockerfileLines turns a Dockerfile into logical lines: comment lines go first, then backslash
// continuations are joined. The order is the Dockerfile parser's own, which removes a comment line
// sitting inside a continued instruction, so joining first would splice a comment into the middle of
// an instruction. Both halves earn their place here: both `go build` lines in this tree are
// continued, so a check judging physical lines would read neither, and the pin and the target are
// exactly the kind of thing a comment names while explaining why it is there.
func dockerfileLines(raw []byte) []string {
	var logical []string
	var current strings.Builder
	for _, line := range strings.Split(string(raw), "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		trimmed := strings.TrimRight(line, " \t")
		if strings.HasSuffix(trimmed, `\`) {
			current.WriteString(strings.TrimSuffix(trimmed, `\`))
			current.WriteString(" ")
			continue
		}
		current.WriteString(line)
		if joined := strings.TrimSpace(current.String()); joined != "" {
			logical = append(logical, joined)
		}
		current.Reset()
	}
	if rest := strings.TrimSpace(current.String()); rest != "" {
		logical = append(logical, rest)
	}
	return logical
}

// dockerfileStages splits logical lines at each FROM, keeping the stage name the FROM declares.
func dockerfileStages(lines []string) []dockerfileStage {
	var stages []dockerfileStage
	for _, line := range lines {
		if !dockerfileFrom.MatchString(line) {
			if len(stages) > 0 {
				stages[len(stages)-1].lines = append(stages[len(stages)-1].lines, line)
			}
			continue
		}
		name := ""
		if as := dockerfileStageName.FindStringSubmatch(line); as != nil {
			name = as[1]
		}
		stages = append(stages, dockerfileStage{name: name, from: line})
	}
	return stages
}

// shortenDockerfileLine keeps a quoted line short enough to read in a failure message.
func shortenDockerfileLine(line string) string {
	const limit = 110
	runes := []rune(line)
	if len(runes) <= limit {
		return line
	}
	return string(runes[:limit]) + "..."
}
