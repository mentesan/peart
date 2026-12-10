// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"
)

// The vendored front-end read as machine input, which is what task
// THE-VENDORED-FRONT-END-HAS-AN-ADVISORY-FEED turns the two MANIFEST.md tables into.
//
// Those tables were documentation, and the version they record was duplicated by hand into
// sbomfrontend.go's own list, which is where a front-end version came to have two declarants and
// nothing comparing them. Reading the tables is what lets the advisory feed and that list answer to
// one record; the feed consumes this directly, and the list is checked against it by
// sbomfrontend_test.go rather than replaced, because the licence a component carries into the
// published SBOM is a decision the tables do not record at all.
//
// The row is recognised by its third cell and not by a header or a position, and that is the whole
// reason this is parseable without changing the files: the integrity column holds an npm
// `dist.integrity` value, whose form is unmistakable, so the header row and the `|---|` separator
// fail to match without having to be enumerated, and a table added elsewhere in either file for
// another purpose is not mistaken for this one.
//
// It fails closed in five directions, each of them a way of reading nothing and calling it an
// inventory: a file it cannot read, a file in which no row matched, a row whose integrity cell says
// this is one of these tables while its name or version cell does not parse, the same package
// declared twice at different versions inside one file, and an empty result over all the files. The
// third is the one that earns its place: without it, a version mutated into something unparseable
// would drop that package out of the scan, and a feed that silently stops asking about a package is
// worse than no feed, because the green still arrives.

// frontendManifestPaths are the two records of what is vendored, the internal surface's and the
// portal's. They are separate trees by ADR 0007 and the portal's own task, each shipping its own
// copy, so both are read and a package is kept once per name and version with every file that
// declares it named alongside.
var frontendManifestPaths = []string{
	"web/vendor/MANIFEST.md",
	"web/portal/vendor/MANIFEST.md",
}

// frontendPackage is one npm package at one version, as a manifest table declares it.
type frontendPackage struct {
	Name    string
	Version string
	Sources []string
}

// frontendManifestRow matches a table row of three cells. The cells are judged separately, so a row
// of the right arity with the wrong contents is refused rather than skipped.
var frontendManifestRow = regexp.MustCompile(`^\|([^|]*)\|([^|]*)\|([^|]*)\|$`)

// frontendIntegrity is an npm dist.integrity value, the cell that says a row belongs to one of these
// tables. The algorithms are the ones npm itself emits; a row carrying something else is not one of
// these rows, which is how the header and the separator are skipped without naming them.
var frontendIntegrity = regexp.MustCompile(`^sha(256|384|512)-[A-Za-z0-9+/]+={0,2}$`)

// frontendPackageName is an npm package name, scope included.
var frontendPackageName = regexp.MustCompile(`^(@[a-z0-9][a-z0-9._-]*/)?[a-z0-9][a-z0-9._-]*$`)

// frontendVersion is the version form these tables carry, which is an exact npm release.
var frontendVersion = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$`)

// PURL returns p's package URL in the npm form both CycloneDX and OSV read. A scope is a purl
// namespace and its own leading @ is percent-encoded, which is why this is a method and not a
// Sprintf at each call site: `pkg:npm/@lit/reactive-element@2.1.2` is not the same string and OSV
// does not resolve it.
func (p frontendPackage) PURL() string {
	name := p.Name
	if scope, rest, found := strings.Cut(strings.TrimPrefix(name, "@"), "/"); found {
		name = "%40" + scope + "/" + rest
	}
	return "pkg:npm/" + name + "@" + p.Version
}

// String names p the way a census line and a refusal both want it.
func (p frontendPackage) String() string { return p.Name + " " + p.Version }

// readFrontendManifests returns every package the given manifests declare, once per name and
// version, sorted by name and then version so that output is stable across runs.
func readFrontendManifests(paths []string) ([]frontendPackage, error) {
	if len(paths) == 0 {
		return nil, fmt.Errorf("no manifest was named, so there is no inventory to read")
	}
	index := make(map[string]int)
	var packages []frontendPackage
	for _, path := range paths {
		rows, err := readFrontendManifest(path)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			key := row.Name + "@" + row.Version
			if at, seen := index[key]; seen {
				packages[at].Sources = appendOnceString(packages[at].Sources, path)
				continue
			}
			index[key] = len(packages)
			packages = append(packages, frontendPackage{
				Name: row.Name, Version: row.Version, Sources: []string{path},
			})
		}
	}
	if len(packages) == 0 {
		return nil, fmt.Errorf("the %d manifest(s) named declare no package at all, so there is nothing"+
			" to ask about; an advisory feed over an empty inventory reports a green it did not earn",
			len(paths))
	}
	sort.Slice(packages, func(i, j int) bool {
		if packages[i].Name != packages[j].Name {
			return packages[i].Name < packages[j].Name
		}
		return packages[i].Version < packages[j].Version
	})
	return packages, nil
}

// readFrontendManifest returns the rows of one manifest, refusing a file in which none matched.
func readFrontendManifest(path string) ([]frontendPackage, error) {
	raw, err := os.ReadFile(path) //nolint:gosec // G304: the path comes from this binary's own flag
	if err != nil {
		return nil, fmt.Errorf("read vendor manifest: %w", err)
	}
	var rows []frontendPackage
	versions := make(map[string]string)
	for i, line := range strings.Split(string(raw), "\n") {
		n := i + 1
		cells := frontendManifestRow.FindStringSubmatch(strings.TrimSpace(line))
		if cells == nil {
			continue
		}
		name := strings.Trim(strings.TrimSpace(cells[1]), "`")
		version := strings.Trim(strings.TrimSpace(cells[2]), "`")
		integrity := strings.Trim(strings.TrimSpace(cells[3]), "`")
		if !frontendIntegrity.MatchString(integrity) {
			continue
		}
		if !frontendPackageName.MatchString(name) {
			return nil, fmt.Errorf("%s:%d: %q is not an npm package name, and the row carries an"+
				" integrity value, so this is one of the vendored tables and its first cell cannot be"+
				" read", path, n, name)
		}
		if !frontendVersion.MatchString(version) {
			return nil, fmt.Errorf("%s:%d: %q is not a version for %s, and the row carries an integrity"+
				" value, so this is one of the vendored tables and the package it declares cannot be"+
				" asked about", path, n, version, name)
		}
		if had, seen := versions[name]; seen && had != version {
			return nil, fmt.Errorf("%s:%d: %s is declared at %s and at %s in the same manifest, so this"+
				" file does not say which version is vendored", path, n, name, had, version)
		}
		versions[name] = version
		rows = append(rows, frontendPackage{Name: name, Version: version})
	}
	if len(rows) == 0 {
		return nil, fmt.Errorf("%s declares no vendored package: no row of it carries a name, a version"+
			" and an npm integrity value. Either the file moved or the table changed shape, and both"+
			" mean this inventory is reading nothing", path)
	}
	return rows, nil
}

// appendOnceString appends v unless it is already there, so a package vendored by both surfaces
// names each manifest once.
func appendOnceString(list []string, v string) []string {
	for _, have := range list {
		if have == v {
			return list
		}
	}
	return append(list, v)
}
