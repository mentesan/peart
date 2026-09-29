// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// cmdPortalFieldCheck parses the portal-fieldcheck subcommand's flags and runs
// runPortalFieldCheck against -portal-spec and -allowlist. `make portal-guard`'s own field-name
// half (task PORTAL-ALLOWLIST) calls this instead of the denylist grep it used to run: see
// runPortalFieldCheck's own doc comment for why the two are not equivalent.
//
// -list is `make portal-allowlist`'s own review aid: every field name -portal-spec currently
// declares, one per line, sorted, with no allowlist comparison at all -- deliberately not folded
// into a "regenerate the allowlist" mode. A person diffs this output against the committed file by
// eye and edits it themselves; nothing here ever writes to -allowlist, unlike vendor-guard-baseline
// accepting a byte-integrity manifest back unread, because unlike that manifest this one is the
// fail-closed boundary itself, not a record of what already exists.
func cmdPortalFieldCheck(args []string) int {
	fs := flag.NewFlagSet("portal-fieldcheck", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	portalSpecPath := fs.String("portal-spec", "api/openapi-portal.yaml", "path to the portal OpenAPI contract to check")
	allowlistPath := fs.String(
		"allowlist", "api/portal-field-allowlist.txt",
		"path to the reviewed allowlist of field names the portal contract may expose",
	)
	list := fs.Bool(
		"list", false, "list every field name -portal-spec declares, one per line, and exit -- no allowlist comparison",
	)
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	if *list {
		if err := runPortalFieldList(*portalSpecPath, os.Stdout); err != nil {
			fmt.Fprintf(os.Stderr, "portal-fieldcheck: %v\n", err)
			return 1
		}
		return 0
	}

	if err := runPortalFieldCheck(*portalSpecPath, *allowlistPath, os.Stdout, os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "portal-fieldcheck: %v\n", err)
		return 1
	}
	return 0
}

// runPortalFieldList writes every field name portalSpecPath declares to out, one per line, sorted.
func runPortalFieldList(portalSpecPath string, out io.Writer) error {
	doc, err := loadYAMLDoc(portalSpecPath)
	if err != nil {
		return fmt.Errorf("read %s: %w", portalSpecPath, err)
	}
	names := collectPropertyNames(doc)
	sorted := make([]string, 0, len(names))
	for name := range names {
		sorted = append(sorted, name)
	}
	sort.Strings(sorted)
	for _, name := range sorted {
		writeln(out, name)
	}
	return nil
}

// loadYAMLDoc reads path and decodes it generically, with no fixed Go shape imposed on it: this
// check needs to walk the whole document (paths' own inline response and request schemas included,
// not only components.schemas), so nothing here can afford to be typed as narrowly as
// specdiff.go's specDoc or nullcheck.go's specSchemasDoc.
func loadYAMLDoc(path string) (map[string]any, error) {
	// G304 false positive: path is always this subcommand's own -portal-spec CLI flag, process-
	// startup only, the same reasoning loadSpecRoutes' own suppression documents.
	data, err := os.ReadFile(path) //nolint:gosec
	if err != nil {
		return nil, err
	}
	var doc map[string]any
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	return doc, nil
}

// loadFieldAllowlist reads path, one field name per line (blank lines and "#" comments ignored) --
// the same parser shape locales/COMPLETE's own loadRequiredCompleteLocales (i18ncheck.go) uses for
// its reviewed-manifest file, applied here to a different manifest with the same purpose: a name
// earns a place on it only once a person looks at it and decides it is safe for the portal to
// expose, never by inference from the contract itself.
func loadFieldAllowlist(path string) (map[string]bool, error) {
	// G304 false positive: path is always this subcommand's own -allowlist CLI flag, process-
	// startup only.
	data, err := os.ReadFile(path) //nolint:gosec
	if err != nil {
		return nil, err
	}
	allowed := map[string]bool{}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		allowed[line] = true
	}
	return allowed, nil
}

// collectPropertyNames walks doc -- openapi-portal.yaml, decoded generically by loadYAMLDoc -- and
// returns every distinct property name declared anywhere in it: inside components.schemas, inside
// a response or request body's own inline schema under paths, at any nesting depth (a nested
// object's own "properties", an array's own "items"), and across every "$ref" a schema composes
// with. Deliberately not OpenAPI-structure-aware beyond "properties" and "$ref": walkForProperties
// walks every value in the parsed tree unconditionally, so it needs no separate case for "items",
// "allOf", "content", "responses" or "paths" to still find a property name reachable through any of
// them, and cannot miss a shape neither this function nor its author anticipated -- the same
// robustness argument the ticket that added this gave for parsing the real YAML instead of awk over
// it, applied one level deeper: even a narrower, OpenAPI-aware walker (nullcheck.go's own
// resolveSchema/resolveNode, built for a different, top-level-only need) would have missed the
// inline response schemas paths declares straight in the document (e.g. /healthz, /auth/login),
// since neither of those goes through components.schemas or $ref at all.
func collectPropertyNames(doc map[string]any) map[string]bool {
	var schemas map[string]any
	if components, ok := doc["components"].(map[string]any); ok {
		schemas, _ = components["schemas"].(map[string]any)
	}
	names := map[string]bool{}
	walkForProperties(doc, schemas, names, map[string]bool{})
	return names
}

// walkForProperties is collectPropertyNames' own recursive step. schemas is components.schemas,
// needed only to resolve a "$ref" target; seenRefs guards against a schema that, directly or
// through allOf, ends up referring back to itself or another already-visited schema -- revisiting
// one would only ever re-add names already collected, but without the guard a genuine cycle
// (schemas map[string]any never enforces one cannot exist) would recurse forever.
func walkForProperties(node any, schemas map[string]any, names, seenRefs map[string]bool) {
	switch v := node.(type) {
	case map[string]any:
		if ref, ok := v["$ref"].(string); ok {
			name := refName(ref)
			if !seenRefs[name] {
				seenRefs[name] = true
				walkForProperties(schemas[name], schemas, names, seenRefs)
			}
		}
		if props, ok := v["properties"].(map[string]any); ok {
			for k, pv := range props {
				names[k] = true
				walkForProperties(pv, schemas, names, seenRefs)
			}
		}
		for k, vv := range v {
			if k == "properties" || k == "$ref" {
				continue
			}
			walkForProperties(vv, schemas, names, seenRefs)
		}
	case []any:
		for _, item := range v {
			walkForProperties(item, schemas, names, seenRefs)
		}
	}
}

// runPortalFieldCheck loads portalSpecPath's full document and allowlistPath's own reviewed list,
// and fails when any property name declared anywhere in the contract is not on that list. Task
// PORTAL-ALLOWLIST inverts what was a denylist of specific already-known internal field names
// (exploitation_steps, storage_path, token_hash, ...): that only ever caught a leak already given a
// name, so a brand-new internal field could enter api/openapi-portal.yaml, under any name nobody
// had thought to list, without the guard ever noticing. Fail-closed reverses the default: a name
// nobody has reviewed is blocked, not allowed, the same "lista conferida por pessoa"
// api/schema-map.yaml's own header already argues for and for the same reason -- deriving the
// allowlist automatically from the internal schema would just reintroduce false positives for a
// denormalised or computed field with no dangerous internal-only meaning at all.
func runPortalFieldCheck(portalSpecPath, allowlistPath string, out, errOut io.Writer) error {
	doc, err := loadYAMLDoc(portalSpecPath)
	if err != nil {
		return fmt.Errorf("read %s: %w", portalSpecPath, err)
	}
	allowed, err := loadFieldAllowlist(allowlistPath)
	if err != nil {
		return fmt.Errorf("read %s: %w", allowlistPath, err)
	}

	names := collectPropertyNames(doc)
	var bad []string
	for name := range names {
		if !allowed[name] {
			bad = append(bad, name)
		}
	}
	sort.Strings(bad)

	writeln(out, fmt.Sprintf("portal-fieldcheck: %d field name(s) declared in %s, %d allowed by %s",
		len(names), portalSpecPath, len(allowed), allowlistPath))
	if len(bad) == 0 {
		return nil
	}

	writeln(errOut, "field name(s) in the portal contract not in the reviewed allowlist:")
	for _, name := range bad {
		writeln(errOut, "  "+name)
	}
	writeln(errOut, fmt.Sprintf(
		"if this is legitimate client-facing data, add it to %s in this same PR; if it is an "+
			"internal field, remove it from %s instead.", allowlistPath, portalSpecPath))
	return fmt.Errorf("%d field name(s) not in the allowlist", len(bad))
}
