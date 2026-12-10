// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// prWorkflowDir writes the given workflow files into a throwaway directory. The files are read from
// disk and not from git, so no repository is needed here, unlike the guards that sweep tracked
// pages.
func prWorkflowDir(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	return dir
}

// A workflow answering a pull request with no filter on it, which is what the fixtures that are
// about something else need next to them: with no such file the sweep refuses for having measured
// nothing, and every case would fail on that instead of on its own subject.
const prReachingWorkflow = `name: gate
on:
  push:
    branches: [main]
  pull_request:
jobs:
  go:
    runs-on: ubuntu-latest
    steps:
      - run: make check-go
`

// TestPullRequestReachCheck covers the two refused keys, the asymmetry that lets push keep its
// filter, and the trigger forms that cannot carry a filter at all.
func TestPullRequestReachCheck(t *testing.T) {
	cases := []struct {
		name    string
		files   map[string]string
		wantErr []string
	}{
		{
			name:  "a pull_request trigger with no filter",
			files: map[string]string{"ci.yml": prReachingWorkflow},
		},
		{
			// The form ci.yml carried: a denylist, which skipped the gate on a documentation-only
			// pull request.
			name: "paths-ignore on pull_request",
			files: map[string]string{"ci.yml": `name: ci
on:
  push:
    branches: [main]
  pull_request:
    paths-ignore:
      - '**/*.md'
jobs:
  go:
    runs-on: ubuntu-latest
    steps:
      - run: make check-go
`},
			wantErr: []string{
				"ci.yml:7", "pull_request declares paths-ignore", "filters its pull_request trigger",
			},
		},
		{
			// The form docs.yml carried: an allowlist, which skipped the handbook gate on a
			// code-only pull request. Opposite instruction, same consequence.
			name: "paths on pull_request",
			files: map[string]string{
				"ci.yml": prReachingWorkflow,
				"docs.yml": `name: docs
on:
  push:
    branches: [main]
    paths:
      - '**/*.md'
  pull_request:
    paths:
      - '**/*.md'
jobs:
  handbook:
    runs-on: ubuntu-latest
    steps:
      - run: make check-docs
`},
			wantErr: []string{"docs.yml:9", "pull_request declares paths"},
		},
		{
			name: "push keeps its filter and pull_request has none",
			files: map[string]string{"ci.yml": `name: ci
on:
  push:
    branches: [main]
    paths-ignore:
      - '**/*.md'
  pull_request:
jobs:
  go:
    runs-on: ubuntu-latest
    steps:
      - run: make check-go
`},
		},
		{
			name: "the trigger list written as a sequence",
			files: map[string]string{"ci.yml": `name: ci
on: [push, pull_request]
jobs:
  go:
    runs-on: ubuntu-latest
    steps:
      - run: make check-go
`},
		},
		{
			name: "the trigger list written as a single name",
			files: map[string]string{"ci.yml": `name: ci
on: pull_request
jobs:
  go:
    runs-on: ubuntu-latest
    steps:
      - run: make check-go
`},
		},
		{
			// `on` is the YAML 1.1 boolean true, so the key is reached by its written value. Quoting
			// it is the same key and has to read the same way.
			name: "the trigger key quoted",
			files: map[string]string{"ci.yml": `name: ci
"on":
  pull_request:
    paths:
      - '**/*.md'
jobs:
  go:
    runs-on: ubuntu-latest
    steps:
      - run: make check-go
`},
			wantErr: []string{"pull_request declares paths"},
		},
		{
			// Parsed and not swept: this tree writes YAML keys inside comments and inside run: block
			// scalars, and both are refused by a text sweep that has no parser.
			name: "a filter named inside a comment and inside a run block",
			files: map[string]string{"ci.yml": `name: ci
on:
  push:
    branches: [main]
  # paths-ignore on pull_request is what pull-request-reach-guard refuses
  pull_request:
jobs:
  go:
    runs-on: ubuntu-latest
    steps:
      - run: |
          echo "paths-ignore:"
          echo "  - '**/*.md'"
          make check-go
`},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := prWorkflowDir(t, tc.files)
			err := runPullRequestReachCheck(io.Discard, dir)
			if len(tc.wantErr) == 0 {
				if err != nil {
					t.Fatalf("want no error, got %v", err)
				}
				return
			}
			if err == nil {
				t.Fatal("want an error, got none")
			}
			for _, want := range tc.wantErr {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error does not mention %q:\n%v", want, err)
				}
			}
		})
	}
}

// TestPullRequestReachCheckFailsClosed covers every way of reading nothing and calling it
// agreement. Each of these would otherwise print a verdict about the state of required checks
// without having measured one.
func TestPullRequestReachCheckFailsClosed(t *testing.T) {
	cases := []struct {
		name    string
		files   map[string]string
		dir     string
		wantErr string
	}{
		{
			name:    "an empty directory",
			files:   map[string]string{},
			wantErr: "no workflow file was read",
		},
		{
			name:    "a directory that is not there",
			dir:     "nowhere",
			wantErr: "no workflow file was read",
		},
		{
			name: "no workflow answers a pull request",
			files: map[string]string{"release.yml": `name: release
on:
  push:
    tags:
      - 'v*.*.*'
jobs:
  binaries:
    runs-on: ubuntu-latest
    steps:
      - run: make build
`},
			wantErr: "no workflow under",
		},
		{
			name:    "a workflow with no trigger list",
			files:   map[string]string{"ci.yml": "name: ci\njobs:\n  go:\n    runs-on: ubuntu-latest\n"},
			wantErr: "declares no `on:` key",
		},
		{
			name:    "a file holding no document",
			files:   map[string]string{"ci.yml": "# only a comment\n"},
			wantErr: "holds no YAML document",
		},
		{
			name:    "a file whose top level is not a mapping",
			files:   map[string]string{"ci.yml": "- push\n- pull_request\n"},
			wantErr: "is not a mapping at the top level",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := tc.dir
			if dir == "" {
				dir = prWorkflowDir(t, tc.files)
			} else {
				dir = filepath.Join(prWorkflowDir(t, tc.files), dir)
			}
			err := runPullRequestReachCheck(io.Discard, dir)
			if err == nil {
				t.Fatal("want an error, got none")
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("error does not mention %q:\n%v", tc.wantErr, err)
			}
		})
	}
}

// TestPullRequestReachCheckReadsThisTree runs the check against the repository's own workflows,
// which is the assertion the gate makes and the one a fixture cannot make: the fixtures prove the
// guard bites, and this proves the tree it is pointed at passes.
func TestPullRequestReachCheckReadsThisTree(t *testing.T) {
	var out strings.Builder
	if err := runPullRequestReachCheck(&out, filepath.Join("..", "..", pullRequestWorkflowDir)); err != nil {
		t.Fatalf("this tree's workflows do not pass: %v", err)
	}
	if !strings.Contains(out.String(), "declaring pull_request") {
		t.Errorf("the census line does not say how many workflows answer a pull request: %q", out.String())
	}
}
