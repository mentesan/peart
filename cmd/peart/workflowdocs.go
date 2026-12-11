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

// workflowOn returns the node of a workflow's `on:` key, where every question about when a workflow
// runs begins.
//
// The key is reached by walking the mapping's own content and comparing the key node's written value,
// never by decoding the document into a Go map. Under YAML 1.1, which is what GitHub Actions files are
// read as and what gopkg.in/yaml.v3 resolves, the bare key `on` is the boolean true: a decoded map
// holds it under a key that is not the string "on", and a lookup for "on" finds nothing in a file that
// plainly has it.
//
// Every way of having nothing to read earns its own refusal, so that none of them arrives as the shape
// of a file that has no shape. Shared by pull-request-reach-check, which asks what a trigger filters,
// and scheduled-group-check, which asks which triggers a file declares: two questions that begin at
// the same node, and a second copy of this would be a second place for it to drift.
func workflowOn(d workflowDoc) (*yaml.Node, error) {
	root := d.doc
	// A file of nothing but comments parses to a node of no kind at all rather than to an empty
	// document, so the two readings of "there is nothing here" are both this refusal and neither is
	// allowed to arrive as "not a mapping", which would send whoever reads it looking at the shape of a
	// file that has none.
	if root == nil || root.Kind == 0 {
		return nil, fmt.Errorf("%s holds no YAML document, so its triggers cannot be read", d.file)
	}
	if root.Kind == yaml.DocumentNode {
		if len(root.Content) == 0 {
			return nil, fmt.Errorf("%s holds no YAML document, so its triggers cannot be read", d.file)
		}
		root = root.Content[0]
	}
	if root == nil || root.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("%s is not a mapping at the top level, so its triggers cannot be read",
			d.file)
	}
	on := workflowMapValue(root, "on")
	if on == nil {
		return nil, fmt.Errorf("%s declares no `on:` key, so there is no trigger list to judge: a"+
			" workflow with no trigger never runs, and either way this cannot conclude anything about"+
			" it", d.file)
	}
	return on, nil
}

// workflowTrigger returns the node of one named trigger, or nil when the file declares no such
// trigger.
//
// Three forms of the trigger list are accepted because GitHub accepts three: a mapping of triggers, a
// sequence of names, and a single name. Only the mapping form can carry anything under a trigger, and
// the other two are answered all the same, because the count of files answering a given event is what
// makes a caller's own emptiness visible.
func workflowTrigger(d workflowDoc, trigger string) (*yaml.Node, error) {
	on, err := workflowOn(d)
	if err != nil {
		return nil, err
	}
	switch on.Kind {
	case yaml.MappingNode:
		return workflowMapValue(on, trigger), nil
	case yaml.SequenceNode:
		for _, item := range on.Content {
			if item.Value == trigger {
				return item, nil
			}
		}
		return nil, nil
	case yaml.ScalarNode:
		if on.Value == trigger {
			return on, nil
		}
		return nil, nil
	default:
		return nil, fmt.Errorf("%s declares `on:` in a form this cannot read (%v), so its %s trigger"+
			" cannot be judged", d.file, on.Kind, trigger)
	}
}

// workflowMapValue returns the value node held under key in a mapping node, or nil.
//
// The key node's written value is compared and never a decoded one, for the reason workflowOn sets out
// about `on`. A node that is not a mapping has no keys and yields nil, which is what lets a trigger
// written as `pull_request:` with nothing under it be asked for its filters without a special case.
func workflowMapValue(node *yaml.Node, key string) *yaml.Node {
	if node == nil || node.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value == key {
			return node.Content[i+1]
		}
	}
	return nil
}
