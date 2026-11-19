// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"github.com/mentesan/peart/internal/httpapi"
	"github.com/mentesan/peart/internal/portal"
	"gopkg.in/yaml.v3"
)

// cmdSpecDiff parses the spec-diff subcommand's flags and runs comparisons against -spec and
// -portal-spec: runSpecDiff, once for each surface's own real registered routes
// (httpapi.AllRoutePatterns and, since task 8.12, portal.AllRoutePatterns), and, task 5.13,
// runNullabilityCheck, against -schema-map's declared field-to-column pairs and the schema every
// embedded migration actually produces -- internal surface only, since the portal's own contract
// has no writable route for that check to apply to. Flag parsing and process-level concerns live
// here so both comparisons stay plain functions of their inputs, testable without a subprocess --
// the same split cmdFsck and runFsck use.
//
// runNullableFormCheck runs over both specs, and that is the one of these that is not surface
// specific: it reads no code and no database, only whether a document uses a keyword the version it
// declares has removed. The portal's contract carries none today, which is a fact about today and
// not a reason to leave it unchecked -- the ten in the internal spec also carried none once (task
// THE-SPEC-SAYS-NULL-THE-WAY-3.1-SAYS-IT).
func cmdSpecDiff(args []string) int {
	fs := flag.NewFlagSet("spec-diff", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	specPath := fs.String("spec", "api/openapi.yaml", "path to the OpenAPI contract to compare the internal surface against")
	portalSpecPath := fs.String("portal-spec", "api/openapi-portal.yaml", "path to the OpenAPI contract to compare the portal surface against")
	schemaMapPath := fs.String("schema-map", "api/schema-map.yaml", "path to the OpenAPI-to-SQL nullability mapping")
	strict := fs.Bool("strict", false,
		"also fail when a spec route has no matching registration yet, not just when code diverges from an already-declared route")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	specRoutes, err := loadSpecRoutes(*specPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "spec-diff: %v\n", err)
		return 2
	}
	portalSpecRoutes, err := loadSpecRoutes(*portalSpecPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "spec-diff: %v\n", err)
		return 2
	}

	writeln(os.Stdout, "internal surface:")
	routeCode := runSpecDiff(httpapi.AllRoutePatterns(), specRoutes, *strict, os.Stdout, os.Stderr)
	writeln(os.Stdout, "portal surface:")
	portalRouteCode := runSpecDiff(portal.AllRoutePatterns(), portalSpecRoutes, *strict, os.Stdout, os.Stderr)
	nullCode := runNullabilityCheck(context.Background(), *specPath, *schemaMapPath, os.Stdout, os.Stderr)
	formCode := runNullableFormCheck(*specPath, os.Stdout, os.Stderr)
	portalFormCode := runNullableFormCheck(*portalSpecPath, os.Stdout, os.Stderr)
	if routeCode != 0 || portalRouteCode != 0 || nullCode != 0 || formCode != 0 || portalFormCode != 0 {
		return 1
	}
	return 0
}

// specDoc is the minimal shape spec-diff reads out of an OpenAPI document: just enough of the
// paths object to name every (method, path) pair it declares. Every other field -- schemas,
// parameters, security requirements -- is irrelevant to this comparison and deliberately left
// unparsed, so this stays correct across schema changes elsewhere in the document.
type specDoc struct {
	Paths map[string]map[string]any `yaml:"paths"`
}

// specHTTPMethods are the path-item keys that name an operation, per the OpenAPI spec itself. Any
// other key a path item carries -- "parameters", "summary", "description" and so on, all siblings
// of the method keys at the same nesting level -- is ignored by construction: it is simply not in
// this list, not filtered out by name.
var specHTTPMethods = []string{"get", "post", "put", "patch", "delete", "head", "options"}

// loadSpecRoutes reads path from disk and returns every (method, path) pair it declares, formatted
// as "METHOD /path" -- the exact shape httpapi.Router.Patterns() already returns for the registered
// side, since api/openapi.yaml's own paths are written relative to servers.url the same way every
// Register*Routes function in this codebase registers its patterns, with no /api/v1 prefix on
// either side to reconcile.
func loadSpecRoutes(path string) ([]string, error) {
	// G304 false positive: path is always -spec or -portal-spec, cmdSpecDiff's own CLI flags,
	// process-startup only.
	data, err := os.ReadFile(path) //nolint:gosec
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	var doc specDoc
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}

	var routes []string
	for p, methods := range doc.Paths {
		for _, m := range specHTTPMethods {
			if _, ok := methods[m]; ok {
				routes = append(routes, strings.ToUpper(m)+" "+p)
			}
		}
	}
	return routes, nil
}

// specDiffResult is diffRoutes' output, split by direction rather than literally into the task's
// three named categories, because "método diferente" turns out to have the same two-way split as
// path-level divergence once a path is registered on both sides: code answering to a method the
// spec never declared for that path is exactly as dangerous as a whole ghost route (an undocumented
// capability, full stop), while the spec declaring a method code does not answer to yet is exactly
// as ordinary as a whole route not built yet -- a contract "escrita antes da implementação"
// (docs/prd.md section 17) is expected to be ahead of the code for most of this project's life.
//
// ExtraInCode (whole ghost routes plus ghost methods on an otherwise-known path) and its narrower
// cousin are always bugs, so runSpecDiff fails on them unconditionally. MissingInCode (whole routes
// and individual methods the spec names but nothing registers yet) is only ever informational unless
// -strict asks for the stricter reading a fully-built API would want.
type specDiffResult struct {
	// ExtraPaths are whole paths registered in code with no entry in the spec at all: a route the
	// contract never promised.
	ExtraPaths []string
	// ExtraMethods are individual methods registered in code for a path the spec does declare, but
	// not for that method: the path is known, the verb is not.
	ExtraMethods []string
	// MissingPaths are whole paths the spec declares with no registration anywhere in code.
	MissingPaths []string
	// MissingMethods are individual methods the spec declares for a path code does register, just
	// not that particular method yet.
	MissingMethods []string
}

// groupByPath splits each "METHOD /path" entry in routes and collects the methods seen per path.
func groupByPath(routes []string) map[string][]string {
	m := make(map[string][]string)
	for _, r := range routes {
		method, path, ok := strings.Cut(r, " ")
		if !ok {
			continue
		}
		m[path] = append(m[path], method)
	}
	return m
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// diffRoutes compares registered against spec, grouped by path first so a path present on both
// sides with a differing method set is reported per missing or extra method, not folded into the
// same bucket as a path entirely absent from one side.
func diffRoutes(registered, spec []string) specDiffResult {
	var result specDiffResult
	regByPath := groupByPath(registered)
	specByPath := groupByPath(spec)

	for path, methods := range regByPath {
		specMethods, inSpec := specByPath[path]
		if !inSpec {
			for _, m := range methods {
				result.ExtraPaths = append(result.ExtraPaths, m+" "+path)
			}
			continue
		}
		for _, m := range methods {
			if !containsString(specMethods, m) {
				result.ExtraMethods = append(result.ExtraMethods, fmt.Sprintf(
					"%s %s: registered in code, not declared in the spec (spec has %s for this path)",
					m, path, strings.Join(specMethods, ", ")))
			}
		}
	}
	for path, methods := range specByPath {
		regMethods, inCode := regByPath[path]
		if !inCode {
			for _, m := range methods {
				result.MissingPaths = append(result.MissingPaths, m+" "+path)
			}
			continue
		}
		for _, m := range methods {
			if !containsString(regMethods, m) {
				result.MissingMethods = append(result.MissingMethods, fmt.Sprintf(
					"%s %s: declared in the spec, not registered in code (code has %s for this path)",
					m, path, strings.Join(regMethods, ", ")))
			}
		}
	}

	sort.Strings(result.ExtraPaths)
	sort.Strings(result.ExtraMethods)
	sort.Strings(result.MissingPaths)
	sort.Strings(result.MissingMethods)
	return result
}

// runSpecDiff runs the comparison and writes a human-readable report to out (informational
// findings) and errOut (blocking findings), returning the process exit code: 0 clean (under
// whichever categories are blocking for this call), 1 if any blocking category is non-empty.
func runSpecDiff(registered, spec []string, strict bool, out, errOut io.Writer) int {
	result := diffRoutes(registered, spec)
	blocking := false

	if len(result.ExtraPaths) > 0 {
		blocking = true
		writeln(errOut, "routes registered in code but not declared in the spec:")
		for _, r := range result.ExtraPaths {
			writeln(errOut, "  "+r)
		}
	}
	if len(result.ExtraMethods) > 0 {
		blocking = true
		writeln(errOut, "methods registered in code for a known path, but not declared in the spec:")
		for _, r := range result.ExtraMethods {
			writeln(errOut, "  "+r)
		}
	}

	missingLabel := "informational; pass -strict to make this fail too"
	if strict {
		missingLabel = "-strict"
	}
	if len(result.MissingPaths) > 0 {
		if strict {
			blocking = true
		}
		writeln(out, "spec routes not yet registered in code ("+missingLabel+"):")
		for _, r := range result.MissingPaths {
			writeln(out, "  "+r)
		}
	}
	if len(result.MissingMethods) > 0 {
		if strict {
			blocking = true
		}
		writeln(out, "spec methods not yet registered for an otherwise known path ("+missingLabel+"):")
		for _, r := range result.MissingMethods {
			writeln(out, "  "+r)
		}
	}

	if blocking {
		return 1
	}
	writeln(out, "spec-diff: no blocking divergence")
	return 0
}
