// SPDX-License-Identifier: AGPL-3.0-only

package report

import (
	"fmt"
	"io/fs"
	"regexp"
	"strings"
	"testing"

	"github.com/mentesan/peart/catalogs"
	"github.com/mentesan/peart/internal/domain"
)

// mitreNoticeTestDetail is a finding classified the way the delivered report prints it: one CWE, whose
// title is reproduced verbatim, beside codes whose titles never are.
func mitreNoticeTestDetail(mappings []domain.FindingMapping) FindingDetail {
	return FindingDetail{
		MatrixRow: MatrixRow{DisplayID: "2026-001-01", Title: "x", Class: "vulnerability", Severity: "high"},
		Mappings:  mappings,
	}
}

// TestMarkdownAndHTMLAgreeOnTheMitreNotice is task REPORT-CARRIES-ITS-MITRE-NOTICE's own central
// rule: the report reproduces MITRE's own titles, so it says where they came from, and it says the
// same thing in every format the client receives. A notice in one document and not the other is the
// same defect as two documents disagreeing about a finding's classification, which is why both are
// held together the same way.
func TestMarkdownAndHTMLAgreeOnTheMitreNotice(t *testing.T) {
	doc := documentWithFinding(mitreNoticeTestDetail([]domain.FindingMapping{
		{Taxonomy: "cwe", Code: "CWE-89", Label: "SQL Injection"},
		{Taxonomy: "owasp", Code: "ASVS V5.3.4", Label: "Verify that data selection uses parameterized queries"},
	}))

	markdown, err := GenerateMarkdown(doc)
	if err != nil {
		t.Fatalf("GenerateMarkdown: %v", err)
	}
	html, err := GenerateHTML(doc, nil)
	if err != nil {
		t.Fatalf("GenerateHTML: %v", err)
	}

	want := fmt.Sprintf(ResolveLabels("en").MitreCWENotice, cweCatalogueVersion)
	for _, format := range []struct{ name, out string }{{"markdown", markdown}, {"HTML", html}} {
		if !strings.Contains(format.out, want) {
			t.Errorf("%s does not carry the MITRE notice %q; it says:\n%s", format.name, want, format.out)
		}
	}
	if !strings.Contains(want, cweCatalogueVersion) {
		t.Errorf("the notice %q does not name the CWE version it reproduces", want)
	}
}

// TestTheMitreNoticeFollowsTheReportLanguage covers the other half of printing it at all: a notice in
// the wrong language, in the middle of a delivered report, reads as carelessness.
func TestTheMitreNoticeFollowsTheReportLanguage(t *testing.T) {
	doc := documentWithFinding(mitreNoticeTestDetail([]domain.FindingMapping{
		{Taxonomy: "cwe", Code: "CWE-89", Label: "SQL Injection"},
	}))
	doc.Locale = "pt-BR"

	out, err := GenerateMarkdown(doc)
	if err != nil {
		t.Fatalf("GenerateMarkdown: %v", err)
	}
	want := fmt.Sprintf(ResolveLabels("pt-BR").MitreCWENotice, cweCatalogueVersion)
	if !strings.Contains(out, want) {
		t.Errorf("a pt-BR report does not carry the pt-BR notice %q; it says:\n%s", want, out)
	}
	if strings.Contains(out, ResolveLabels("en").MitreCWENotice[:40]) {
		t.Error("a pt-BR report carries the English notice as well")
	}
}

// TestNoMitreNoticeWithoutACWE is why the notice is not a frame: a report that reproduces no MITRE
// title says nothing about MITRE. A notice on every document stops being read, and then stops being
// true.
func TestNoMitreNoticeWithoutACWE(t *testing.T) {
	doc := documentWithFinding(mitreNoticeTestDetail([]domain.FindingMapping{
		{Taxonomy: "owasp", Code: "ASVS V5.3.4", Label: "Verify that data selection uses parameterized queries"},
		{Taxonomy: "owasp", Code: "WSTG-INPV-05", Label: "Testing for SQL Injection"},
	}))

	markdown, err := GenerateMarkdown(doc)
	if err != nil {
		t.Fatalf("GenerateMarkdown: %v", err)
	}
	html, err := GenerateHTML(doc, nil)
	if err != nil {
		t.Fatalf("GenerateHTML: %v", err)
	}

	// The sentence's own opening, not the whole composed string: a notice printed with a different
	// version, or with the version left as %s, is still a notice that should not be there.
	fragment := "Common Weakness Enumeration"
	for _, format := range []struct{ name, out string }{{"markdown", markdown}, {"HTML", html}} {
		if strings.Contains(format.out, fragment) {
			t.Errorf("%s carries the MITRE notice although it reproduces no CWE title:\n%s", format.name, format.out)
		}
	}
}

// TestMitreNoticeNamesTheEmbeddedCatalogueVersion is what keeps the notice from becoming a lie. The
// titles it attributes come from the embedded technique catalogue, whose header declares which CWE
// release they were taken from; cweCatalogueVersion is what the notice prints. Two places, one fact,
// and this is the check that refuses to let them drift: updating the catalogue to a new CWE release
// without updating the constant fails make check instead of shipping a report that names the wrong
// one.
//
// Read from catalogs.TechniquesFS, the same bytes a real installation imports, and asserted for every
// locale file, since each carries its own copy of that header.
func TestMitreNoticeNamesTheEmbeddedCatalogueVersion(t *testing.T) {
	entries, err := fs.ReadDir(catalogs.TechniquesFS, "techniques")
	if err != nil {
		t.Fatalf("read the embedded technique catalogues: %v", err)
	}
	declared := regexp.MustCompile(`MITRE CWE ([0-9]+(?:\.[0-9]+)*)`)

	checked := 0
	for _, entry := range entries {
		raw, err := catalogs.TechniquesFS.ReadFile("techniques/" + entry.Name())
		if err != nil {
			t.Fatalf("read %s: %v", entry.Name(), err)
		}
		found := declared.FindStringSubmatch(string(raw))
		if found == nil {
			t.Errorf("%s declares no MITRE CWE version in its own attribution: the notice this report "+
				"prints has nothing to be checked against", entry.Name())
			continue
		}
		checked++
		if found[1] != cweCatalogueVersion {
			t.Errorf("%s was built from CWE %s and the report's notice says %s: update cweCatalogueVersion "+
				"(mapping_line.go) with the catalogue, or the delivered report attributes the titles to a "+
				"release they did not come from", entry.Name(), found[1], cweCatalogueVersion)
		}
	}
	if checked == 0 {
		t.Fatal("no embedded technique catalogue was checked: a binding over nothing binds nothing")
	}
}

// TestMitreNoticeCarriesTheCopyrightDesignation covers what MITRE's own terms of use name literally:
// a copy reproduces their copyright designation. Attribution and the trademark sentence were already
// there; the designation is the item the terms ask for by name, and it has to be in the notice of
// every language the report is delivered in, since a reader only ever sees one of them.
func TestMitreNoticeCarriesTheCopyrightDesignation(t *testing.T) {
	for _, locale := range []string{"en", "pt-BR"} {
		notice := fmt.Sprintf(ResolveLabels(locale).MitreCWENotice, cweCatalogueVersion)
		for _, required := range []string{"Copyright", "The MITRE Corporation", cweCatalogueVersion} {
			if !strings.Contains(notice, required) {
				t.Errorf("the %s notice does not carry %q: %s", locale, required, notice)
			}
		}
	}
}

// TestNoMitreNoticeForACWEWithoutATitle is the other half of "emitted only when there is something to
// attribute": a curated cwe with no title of its own prints as the bare code, reproduces nothing of
// MITRE's, and owes no notice. The pentester typing a code and leaving the title blank is the real
// case this is about.
func TestNoMitreNoticeForACWEWithoutATitle(t *testing.T) {
	doc := documentWithFinding(mitreNoticeTestDetail([]domain.FindingMapping{
		{Taxonomy: "cwe", Code: "CWE-79"},
		{Taxonomy: "cwe", Code: "CWE-89", Label: "CWE-89"},
	}))

	markdown, err := GenerateMarkdown(doc)
	if err != nil {
		t.Fatalf("GenerateMarkdown: %v", err)
	}
	html, err := GenerateHTML(doc, nil)
	if err != nil {
		t.Fatalf("GenerateHTML: %v", err)
	}

	for _, format := range []struct{ name, out string }{{"markdown", markdown}, {"HTML", html}} {
		if strings.Contains(format.out, "Common Weakness Enumeration") {
			t.Errorf("%s carries the MITRE notice although every CWE it prints is a bare code:\n%s",
				format.name, format.out)
		}
		// The line itself is the proof that the case is the one described: codes on the page, no titles.
		if !strings.Contains(format.out, "CWE-79") {
			t.Errorf("%s does not print the untitled CWE at all, so the case proves nothing:\n%s",
				format.name, format.out)
		}
	}
}

// TestMitreNoticeWhenOnlyOneCWECarriesATitle is the boundary on the other side: one title reproduced
// is text reproduced. The condition is "at least one entry prints a title", never "every entry does",
// and this is the case that tells those two apart.
func TestMitreNoticeWhenOnlyOneCWECarriesATitle(t *testing.T) {
	doc := documentWithFinding(mitreNoticeTestDetail([]domain.FindingMapping{
		{Taxonomy: "cwe", Code: "CWE-79"},
		{Taxonomy: "cwe", Code: "CWE-89", Label: "SQL Injection"},
	}))

	markdown, err := GenerateMarkdown(doc)
	if err != nil {
		t.Fatalf("GenerateMarkdown: %v", err)
	}
	html, err := GenerateHTML(doc, nil)
	if err != nil {
		t.Fatalf("GenerateHTML: %v", err)
	}

	want := fmt.Sprintf(ResolveLabels("en").MitreCWENotice, cweCatalogueVersion)
	for _, format := range []struct{ name, out string }{{"markdown", markdown}, {"HTML", html}} {
		if !strings.Contains(format.out, want) {
			t.Errorf("%s does not carry the MITRE notice although it reproduces one title:\n%s",
				format.name, format.out)
		}
	}
}
