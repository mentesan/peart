// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// workflowDoc is one parsed workflow file, with its path so a refusal can name the site.
type workflowDoc struct {
	file string
	doc  *yaml.Node
}

// readWorkflowDocs parses every YAML file directly under dir and returns one entry per file, so that
// len() is the number of files read.
//
// A missing directory is zero files and not an error of its own, because the refusal that belongs to
// having read nothing is the caller's: each check that reads workflows says, in its own words, what it
// could not conclude. Shared by action-pin-check and checkout-credential-check, which ask different
// questions of the same tree and agree on this one decision; a second copy of it would be a second
// place for it to drift.
//
// Parsing rather than sweeping text is the decision the pin check's own comment argues at length, and
// it holds for every question asked of these files: two of this tree's workflows write `uses:` inside
// a YAML comment, and a key written inside a `run:` block scalar is part of a string.
func readWorkflowDocs(dir string) ([]workflowDoc, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("read %s: %w", dir, err)
	}
	var docs []workflowDoc
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || (!strings.HasSuffix(name, ".yml") && !strings.HasSuffix(name, ".yaml")) {
			continue
		}
		path := filepath.Join(dir, name)
		data, err := os.ReadFile(path) //nolint:gosec // path comes from walking the directory given
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", path, err)
		}
		var doc yaml.Node
		if err := yaml.Unmarshal(data, &doc); err != nil {
			return nil, fmt.Errorf("parse %s: %w", path, err)
		}
		docs = append(docs, workflowDoc{file: path, doc: &doc})
	}
	return docs, nil
}
