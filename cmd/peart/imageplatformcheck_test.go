// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// platformFixture writes one Dockerfile and returns its path.
func platformFixture(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "Dockerfile")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write Dockerfile: %v", err)
	}
	return path
}

// treeShape is the arrangement this repository's own Dockerfile has, reduced to what the three
// assertions read: the pin, the two arguments after the module download, both compilations split by a
// backslash continuation, and a second stage that copies out of the first. The leading comment names
// the pin and the target on purpose, so that a check reading comments would pass the cases below for
// the wrong reason.
const treeShape = `# The build stage is pinned with --platform=$BUILDPLATFORM and compiles with GOARCH="$TARGETARCH".
FROM --platform=$BUILDPLATFORM golang:1.26.5-trixie@sha256:abc AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
ARG TARGETOS TARGETARCH
RUN if [ -z "$TARGETOS" ] || [ -z "$TARGETARCH" ]; then exit 1; fi
ENV CGO_ENABLED=0
RUN GOOS="$TARGETOS" GOARCH="$TARGETARCH" \
    go build -trimpath -o /out/peart        ./cmd/peart
RUN GOOS="$TARGETOS" GOARCH="$TARGETARCH" \
    go build -trimpath -o /out/peart-portal ./cmd/peart-portal

FROM gcr.io/distroless/static-debian12:nonroot@sha256:def
COPY --from=build /out/peart /usr/local/bin/peart
COPY --from=build /out/peart-portal /usr/local/bin/peart-portal
`

// TestImagePlatformCheck covers one case per assertion, the two spellings of the pin, the literal that
// looks like a target and is not, and every shape the check refuses to guess about.
//
// The table does not replace the mutations run against the real Dockerfile, and cannot: a fixture
// proves the code refuses what the fixture says, while a mutation proves it refuses the file the
// release actually builds from. The two answer different questions and the task does both.
func TestImagePlatformCheck(t *testing.T) {
	cases := []struct {
		name    string
		body    string
		wantErr string
		wantOut string
	}{
		{
			name:    "the shape this tree has",
			body:    treeShape,
			wantOut: "all 2 `go build` line(s) take their target from them",
		},
		{
			name:    "the shape this tree has, and the green line names the four",
			body:    treeShape,
			wantOut: "four assertions on",
		},
		{
			name:    "the pin spelled with braces",
			body:    strings.Replace(treeShape, "--platform=$BUILDPLATFORM", "--platform=${BUILDPLATFORM}", 1),
			wantOut: "is pinned to $BUILDPLATFORM",
		},
		{
			name:    "a stage name in another case",
			body:    strings.Replace(treeShape, "AS build", "AS Build", 1),
			wantOut: `The "Build" stage is pinned`,
		},
		{
			name:    "no pin on the stage that compiles",
			body:    strings.Replace(treeShape, "FROM --platform=$BUILDPLATFORM golang", "FROM golang", 1),
			wantErr: "assertion 1, the pin",
		},
		{
			// Anchored on the instruction and not on the pin alone: the first `--platform=$BUILDPLATFORM`
			// in this fixture is the one inside the leading comment, and replacing that one leaves the
			// real FROM intact. Which is itself a small proof that comments are dropped.
			name: "a pin to one literal platform",
			body: strings.Replace(treeShape,
				"FROM --platform=$BUILDPLATFORM golang", "FROM --platform=linux/amd64 golang", 1),
			wantErr: "assertion 1, the pin",
		},
		{
			name: "the pin only in a comment",
			body: strings.Replace(
				strings.Replace(treeShape, "FROM --platform=$BUILDPLATFORM golang", "FROM golang", 1),
				"WORKDIR /src", "# FROM --platform=$BUILDPLATFORM golang AS build\nWORKDIR /src", 1),
			wantErr: "assertion 1, the pin",
		},
		{
			// The trap the sibling check measured in a workflow, in this file's language: a comment that
			// names a compilation with no target. Dropped, it changes nothing; counted, it is a third
			// `go build` that takes neither variable, and the verdict flips. Nothing else in the table
			// depends on comments being dropped, which is how the first version of it passed with the
			// dropping disabled.
			name: "a comment naming a compilation with no target",
			body: strings.Replace(treeShape, "ENV CGO_ENABLED=0",
				"# `go build` used to run here with no GOOS and no GOARCH.\nENV CGO_ENABLED=0", 1),
			wantOut: "all 2 `go build` line(s) take their target from them",
		},
		{
			// The other half of the same order: the Dockerfile parser removes a comment sitting inside a
			// continued instruction, so the comment goes before the join. Joined first, this comment
			// would end the instruction early and leave `go build` alone on a line of its own, with the
			// target on the line above it.
			name: "a comment inside a continued instruction",
			body: strings.Replace(treeShape, "    go build -trimpath -o /out/peart        ./cmd/peart",
				"# the target is on the line above\n    go build -trimpath -o /out/peart ./cmd/peart", 1),
			wantOut: "all 2 `go build` line(s) take their target from them",
		},
		{
			name:    "no ARG for the target",
			body:    strings.Replace(treeShape, "ARG TARGETOS TARGETARCH\n", "", 1),
			wantErr: "declares no ARG TARGETOS",
		},
		{
			name:    "one of the two arguments missing",
			body:    strings.Replace(treeShape, "ARG TARGETOS TARGETARCH", "ARG TARGETOS", 1),
			wantErr: "declares no ARG TARGETARCH",
		},
		{
			name:    "an argument declared with a default",
			body:    strings.Replace(treeShape, "ARG TARGETOS TARGETARCH", "ARG TARGETOS\nARG TARGETARCH=amd64", 1),
			wantErr: `declares "TARGETARCH=amd64" with a value`,
		},
		{
			name:    "the arguments declared in the other stage",
			body:    strings.Replace(treeShape, "ARG TARGETOS TARGETARCH\n", "", 1) + "ARG TARGETOS TARGETARCH\n",
			wantErr: "declares no ARG TARGETOS",
		},
		{
			name:    "a compilation that takes no GOARCH",
			body:    strings.Replace(treeShape, ` GOARCH="$TARGETARCH" \`+"\n", " \\\n", 1),
			wantErr: "takes no GOARCH from TARGETARCH",
		},
		{
			name: "a compilation pinned to a literal architecture",
			body: strings.Replace(treeShape,
				`RUN GOOS="$TARGETOS" GOARCH="$TARGETARCH" \`, `RUN GOOS="$TARGETOS" GOARCH=arm64 \`, 1),
			wantErr: "takes no GOARCH from TARGETARCH",
		},
		{
			name:    "a compilation that takes neither",
			body:    strings.Replace(treeShape, `GOOS="$TARGETOS" GOARCH="$TARGETARCH" \`+"\n", " \\\n", 1),
			wantErr: "takes no GOOS from TARGETOS and no GOARCH from TARGETARCH",
		},
		{
			name: "the target spread over two continuations",
			body: strings.Replace(treeShape, `RUN GOOS="$TARGETOS" GOARCH="$TARGETARCH" \`+"\n",
				"RUN GOOS=\"$TARGETOS\" \\\n    GOARCH=\"$TARGETARCH\" \\\n", 1),
			wantOut: "take their target from them",
		},
		{
			name: "a pin on the final stage",
			body: strings.Replace(treeShape, "FROM gcr.io/distroless",
				"FROM --platform=$BUILDPLATFORM gcr.io/distroless", 1),
			wantErr: "assertion 4, the destinations: the unnamed stage opened by",
		},
		{
			name: "a literal pin on the final stage",
			body: strings.Replace(treeShape, "FROM gcr.io/distroless",
				"FROM --platform=linux/amd64 gcr.io/distroless", 1),
			wantErr: "assertion 4, the destinations",
		},
		{
			name:    "a pin on a third, named stage",
			body:    treeShape + "\nFROM --platform=$BUILDPLATFORM alpine:3 AS tools\nRUN true\n",
			wantErr: `assertion 4, the destinations: the "tools" stage carries --platform`,
		},
		{
			name:    "the escape directive",
			body:    "# escape=`\n" + treeShape,
			wantErr: "line-continuation",
		},
		{
			name:    "the escape directive in capitals and spaced out",
			body:    "#  ESCAPE = `\n" + treeShape,
			wantErr: "line-continuation",
		},
		{
			// Docker stops looking for directives once an instruction has been processed, so one written
			// after the build stage is an ordinary comment and the backslash still joins.
			name:    "an escape directive after the first instruction",
			body:    strings.Replace(treeShape, "WORKDIR /src", "# escape=`\nWORKDIR /src", 1),
			wantOut: "four assertions on",
		},
		{
			name:    "no stage by that name",
			body:    strings.Replace(treeShape, "AS build", "AS compile", 1),
			wantErr: `names no stage "build" among its 2 stage(s)`,
		},
		{
			name:    "two stages by that name",
			body:    treeShape + "\nFROM golang:1.26.5-trixie@sha256:abc AS build\nRUN go build -o /out/x ./cmd/x\n",
			wantErr: `names 2 stages "build"`,
		},
		{
			name: "a build stage that compiles nothing",
			body: strings.Replace(
				strings.Replace(treeShape, "    go build -trimpath -o /out/peart        ./cmd/peart", "    true", 1),
				"    go build -trimpath -o /out/peart-portal ./cmd/peart-portal", "    true", 1),
			wantErr: "runs no `go build`",
		},
		{
			name:    "a file with no instruction in it at all",
			body:    "# only a comment\n",
			wantErr: `names no stage "build" among its 0 stage(s)`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var out strings.Builder
			err := runImagePlatformCheck(platformFixture(t, tc.body), &out)
			switch {
			case tc.wantErr == "" && err != nil:
				t.Fatalf("want no error, got: %v", err)
			case tc.wantErr != "" && err == nil:
				t.Fatalf("want an error saying %q, got none; output: %s", tc.wantErr, out.String())
			case tc.wantErr != "" && !strings.Contains(err.Error(), tc.wantErr):
				t.Fatalf("want an error saying %q, got: %v", tc.wantErr, err)
			}
			if tc.wantOut != "" && !strings.Contains(out.String(), tc.wantOut) {
				t.Fatalf("want output saying %q, got: %s", tc.wantOut, out.String())
			}
			if tc.wantErr != "" && !strings.Contains(err.Error(), "exec format error") &&
				!strings.Contains(err.Error(), "nothing to read") &&
				!strings.Contains(err.Error(), "cannot tell which one") &&
				!strings.Contains(err.Error(), "was not judged") &&
				!strings.Contains(err.Error(), "under both tags") &&
				!strings.Contains(err.Error(), "shape change") {
				t.Fatalf("a red has to say what it protects or which reading failed, got: %v", err)
			}
		})
	}
}

// TestImagePlatformCheckRefusesAFileItCannotRead keeps absence of reading and absence of defect
// apart: a missing Dockerfile is the state where nothing was measured, and reporting it as a pass
// would be the whole failure mode of this family of checks.
func TestImagePlatformCheckRefusesAFileItCannotRead(t *testing.T) {
	err := runImagePlatformCheck(filepath.Join(t.TempDir(), "absent"), io.Discard)
	if err == nil {
		t.Fatal("want an error for a Dockerfile that is not there, got none")
	}
	if !strings.Contains(err.Error(), "cannot read") {
		t.Fatalf("want the error to name the reading that failed, got: %v", err)
	}
}
