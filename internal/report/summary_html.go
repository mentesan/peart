// SPDX-License-Identifier: AGPL-3.0-only

package report

import (
	"bytes"
	"fmt"
	"html/template"

	"github.com/mentesan/peart/internal/content"
)

// SummaryReference is the full report a retest summary cites, read off the summary's own row and
// printed as-is (ADR 0018, decision 2). Nil when no released full report existed when the summary
// was generated, which the document then says in writing.
//
// SHA256 is the hash of the document PEART generated, never of a copy signed afterwards: signing
// produces a different file with a different hash, and the summary says so beside the number rather
// than leaving a reader to discover the mismatch.
type SummaryReference struct {
	ID          string
	Format      string
	GeneratedAt string
	SHA256      string
}

// GenerateSummaryHTML builds the retest summary: a document a client can hand to a third party to
// say that the test happened and how it ended, without exposing a single finding.
//
// What it carries is closed, and short on purpose: who and what was tested, the scope and its
// limitations, the table crossing severity with verification state, and the reference to the full
// report. No profile section turns any of that on or off -- the optional sections belong to the full
// report, and a summary whose content varied with a profile would be a document whose meaning the
// reader could not know. Nothing here is a finding title, description, evidence or recommendation.
//
// It also never claims a retest that did not happen: with a date it says the states reflect the
// retest of that day, without one that they reflect the initial test.
//
// The scope and limitations come through the same restricted-Markdown renderer the full report uses,
// with no evidence paths at all -- there is no evidence in this document, so an "evidence:" URL has
// nothing to resolve to and is dropped exactly as it would be anywhere else that lacks it.
func GenerateSummaryHTML(doc Document, ref *SummaryReference) (string, error) {
	view, err := buildSummaryView(doc, ref)
	if err != nil {
		return "", err
	}
	var buf bytes.Buffer
	if err := summaryTemplate.Execute(&buf, view); err != nil {
		return "", fmt.Errorf("report: render summary html: %w", err)
	}
	return buf.String(), nil
}

// summaryView is what summaryTemplate walks. The two template.HTML fields are what the restricted
// Markdown renderer produced; everything else is a plain string html/template escapes on its own.
type summaryView struct {
	Locale               string
	ProfileName          string
	Labels               Labels
	CSS                  template.CSS
	Cover                coverView
	ReleaseIdentifier    string
	ScopeWindowSentence  string
	ScopeText            template.HTML
	ScopeLimitationsText template.HTML
	RetestSentence       string
	// The privacy notice travels with the numbers it qualifies, under the same condition the full
	// report prints it (task RETEST-SUMMARY-CARRIES-PRIVACY-LIMITS). A summary circulates alone, so a
	// caveat left behind in the full report is a caveat nobody reading this document ever sees, next
	// to a finding count that would then read as a stronger claim than the test supports.
	PrivacyNoticeActive                       bool
	PrivacyCaveatText, PrivacyLimitationsText string
	FindingsSummaryIntro                      string
	FindingsSummaryRows                       []FindingsSummaryRow
	Reference                                 *SummaryReference
}

func buildSummaryView(doc Document, ref *SummaryReference) (summaryView, error) {
	renderer := content.NewRenderer()
	scopeHTML, err := renderMarkdown(renderer, doc.ScopeText, EvidencePaths{})
	if err != nil {
		return summaryView{}, err
	}
	limitationsHTML, err := renderMarkdown(renderer, doc.ScopeLimitationsText, EvidencePaths{})
	if err != nil {
		return summaryView{}, err
	}

	labels := ResolveLabels(doc.Locale)
	retest := labels.SummaryNoRetest
	if doc.LatestRetestAt != nil && *doc.LatestRetestAt != "" {
		retest = fmt.Sprintf(labels.SummaryRetestedOn, *doc.LatestRetestAt)
	}

	return summaryView{
		Locale:               doc.Locale,
		ProfileName:          doc.ProfileName,
		Labels:               labels,
		CSS:                  themeCSS,
		Cover:                buildCoverView(doc.Cover),
		ReleaseIdentifier:    doc.ReleaseIdentifier,
		ScopeWindowSentence:  doc.ScopeWindowSentence,
		ScopeText:            scopeHTML,
		ScopeLimitationsText: limitationsHTML,
		RetestSentence:       retest,
		// Copied, never re-derived: what decides whether the notice is printed is Resolve's own rule,
		// and a second rule here could disagree with the full report about the same engagement.
		PrivacyNoticeActive:    doc.PrivacyNoticeActive,
		PrivacyCaveatText:      doc.PrivacyCaveatText,
		PrivacyLimitationsText: doc.PrivacyLimitationsText,
		FindingsSummaryIntro:   doc.FindingsSummaryIntro,
		FindingsSummaryRows:    doc.FindingsSummaryRows,
		Reference:              ref,
	}, nil
}

var summaryTemplate = template.Must(template.New("summary").Parse(summaryTemplateSource))

const summaryTemplateSource = `<!DOCTYPE html>
<html lang="{{.Locale}}">
<head>
<meta charset="utf-8">
<title>{{.Labels.SummaryTitle}} — {{.Cover.EngagementTitle}}</title>
<style>{{.CSS}}</style>
</head>
<body>

<section id="summary-identification">
<h1>{{.Labels.SummaryTitle}}</h1>
<p>{{.Labels.SummaryPurpose}}</p>
<p>{{.Cover.ClientName}}</p>
<p>{{.Cover.EngagementTitle}} ({{.Cover.EngagementCode}})</p>
<dl>
{{if .Cover.StartsOn}}<dt>{{.Labels.ColumnStart}}</dt><dd>{{.Cover.StartsOn}}</dd>{{end}}
{{if .Cover.EndsOn}}<dt>{{.Labels.ColumnEnd}}</dt><dd>{{.Cover.EndsOn}}</dd>{{end}}
<dt>{{.Labels.ReleaseIdentifierLabel}}</dt><dd>{{.ReleaseIdentifier}}</dd>
<dt>{{.Labels.ColumnProfile}}</dt><dd>{{.ProfileName}}</dd>
<dt>{{.Labels.ColumnLocale}}</dt><dd>{{.Locale}}</dd>
</dl>
</section>

<section id="summary-scope">
<h2>{{.Labels.SectionScope}}</h2>
{{if .ScopeWindowSentence}}<p>{{.ScopeWindowSentence}}</p>{{end}}
{{.ScopeText}}
</section>

{{if .ScopeLimitationsText}}
<section id="summary-scope-limitations">
<h2>{{.Labels.SectionScopeLimitations}}</h2>
{{.ScopeLimitationsText}}
</section>
{{end}}

{{if .PrivacyNoticeActive}}
<section id="summary-privacy-notice">
<h2>{{.Labels.SectionPrivacyNotice}}</h2>
<p>{{.PrivacyCaveatText}}</p>
<p>{{.PrivacyLimitationsText}}</p>
</section>
{{end}}

<section id="summary-findings">
<h2>{{.Labels.SectionFindingsMatrix}}</h2>
<p>{{.RetestSentence}}</p>
{{if .FindingsSummaryIntro}}<p>{{.FindingsSummaryIntro}}</p>{{end}}
<table>
<thead><tr><th>{{.Labels.ColumnSeverity}}</th><th>{{.Labels.ColumnCount}}</th>
<th>{{.Labels.ColumnVerification}}</th></tr></thead>
<tbody>
{{range .FindingsSummaryRows}}<tr><td>{{.Severity}}</td><td>{{.Count}}</td><td>{{.Verification}}</td></tr>
{{end}}</tbody>
</table>
</section>

<section id="summary-reference">
<h2>{{.Labels.SummaryReferenceTitle}}</h2>
{{if .Reference}}
<dl>
<dt>{{.Labels.ReleaseIdentifierLabel}}</dt><dd>{{.Reference.ID}}</dd>
<dt>{{.Labels.ColumnFormat}}</dt><dd>{{.Reference.Format}}</dd>
<dt>{{.Labels.ColumnGeneratedAt}}</dt><dd>{{.Reference.GeneratedAt}}</dd>
<dt>{{.Labels.ColumnHash}}</dt><dd>{{.Reference.SHA256}}</dd>
</dl>
<p>{{.Labels.SummaryReferenceHashNote}}</p>
{{else}}
<p>{{.Labels.SummaryReferenceNone}}</p>
{{end}}
</section>

</body>
</html>
`
