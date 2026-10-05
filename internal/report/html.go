// SPDX-License-Identifier: AGPL-3.0-only

package report

import (
	"bytes"
	"fmt"
	"html/template"
	"net/url"
	"strconv"
	"strings"

	"github.com/mentesan/peart/internal/content"
	gohtml "golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// EvidencePaths is the allowlist GenerateHTML resolves evidence:<id> image references against,
// keyed by evidence id exactly as a Markdown image destination names it (see content.EvidenceScheme
// and content's own allowedImageURL). It is built by the caller, from whatever renditions this
// render job staged into its own working directory: GenerateHTML has no I/O of its own and does not
// decide what belongs in the map, only refuses to reference anything the map does not name.
type EvidencePaths map[string]string

// evidenceRefs is what every builder below carries instead of the bare path allowlist: the staged
// files an evidence:<id> reference can resolve to, and the ids this document knows about and could
// not stage. One value rather than two parameters on purpose, because an id belongs to exactly one
// of three outcomes -- a staged image, an unavailability marker, or nothing at all -- and two
// parameters would let a caller describe two of them at once.
//
// The unavailable half never comes from the caller. It is read off the document itself, from the
// FindingImage.Unavailable that loader.go set, so there is no way to generate a report whose
// unavailable evidence is known to the model and invisible to the writer.
type evidenceRefs struct {
	paths       EvidencePaths
	unavailable map[string]bool
	// markerFormat is Labels.EvidenceUnavailable for this document's own locale, carried here
	// because the node walk that rewrites a manually typed reference is far from the view that
	// holds Labels, and a marker in the reader's language is the whole point of marking.
	markerFormat string
}

// newEvidenceRefs pairs the caller's staged paths with every evidence id the document itself
// reports as unavailable.
func newEvidenceRefs(doc Document, paths EvidencePaths) evidenceRefs {
	refs := evidenceRefs{paths: paths, markerFormat: ResolveLabels(doc.Locale).EvidenceUnavailable}
	for _, group := range doc.AssetGroups {
		for _, d := range group.Details {
			for _, img := range d.Images {
				if !img.Unavailable {
					continue
				}
				if refs.unavailable == nil {
					refs.unavailable = map[string]bool{}
				}
				refs.unavailable[img.ID] = true
			}
		}
	}
	return refs
}

// markerText is the sentence that stands where the evidence would have been, naming the id so a
// reader can take it to the operator who ran the restore.
func (e evidenceRefs) markerText(id string) string {
	return fmt.Sprintf(e.markerFormat, id)
}

// resolve answers the one question every reference asks: the staged path when there is one, else
// whether this id is evidence the report knows about and cannot show.
func (e evidenceRefs) resolve(id string) (path string, unavailable bool) {
	if p, ok := e.paths[id]; ok {
		return p, false
	}
	return "", e.unavailable[id]
}

// GenerateHTML renders doc into the complete HTML document the PDF sidecar (a later task) consumes.
// This is layer one of docs/security.md section 6.2's three-layer PDF rendering defence, and the
// primary one: the custom url_fetcher (layer two) and the render process's own lack of network
// access (layer three) both exist because this layer might fail, but if it holds, neither of them
// ever sees an attacker-controlled URL to begin with. The returned string carries no href, src or
// other reference attribute pointing anywhere but a local, allowlisted asset path.
//
// The narrative content fields docs/security.md section 4.3 defines the restricted Markdown subset
// for -- executive summary, technical description, recommendation, defense note, deepening impact,
// chain note, the severity-adjustment and disposition reasons, scope and methodology text, and a
// coverage row's reason -- are rendered through content.Renderer, which already keeps a link or
// image outside its own allowlist (http/https/mailto for links, evidence:<id> for images) from
// becoming a live reference. This function then goes further than content.Renderer, on top of that:
// docs/security.md section 4.2 lists the PDF-intermediate context as the same rules as the regular
// HTML one "plus the guarantee that no external reference can be emitted," with no carve-out for a
// link a human would only ever click, not something the renderer fetches. So every surviving
// evidence:<id> image is resolved to the local path evidence names, or dropped outright when its id
// is not in evidence -- a dangling evidence: URL must never survive, since nothing downstream
// understands that scheme -- and every surviving <a href> is unwrapped into its own visible text,
// the destination appended in parentheses so it stays readable without ever being a live reference.
//
// Every other piece of text this function places on the page -- titles, names, identifiers, dates,
// labels -- is short, single line, and nowhere documented as accepting Markdown syntax; it goes
// through html/template's own contextual escaping instead of content.Renderer, which is enough to
// keep it from introducing a tag or attribute of its own and does not wrap a title in the
// block-level markup content.Renderer would produce.
//
// Sections docs/prd.md section 11 lists as Opcionais but that have no data source yet anywhere in
// this codebase -- attack_chains, strategic_recommendations, remediation_matrix,
// technical_attachments, glossary, residual_risks, per task 7.1's own documented scope cut -- are
// not rendered at all here, even when Document.Sections marks them active: emitting an empty
// placeholder for content that does not exist would invent presentation for a feature the codebase
// does not have yet, which docs/prd.md's own discipline on speculative work rules out.
func GenerateHTML(doc Document, evidence EvidencePaths) (string, error) {
	renderer := content.NewRenderer()
	view, err := buildPageView(doc, renderer, newEvidenceRefs(doc, evidence))
	if err != nil {
		return "", err
	}

	var buf bytes.Buffer
	if err := pageTemplate.Execute(&buf, view); err != nil {
		return "", fmt.Errorf("report: render html: %w", err)
	}
	return buf.String(), nil
}

// pageView is what pageTemplate actually walks. Every field content.Renderer touched is
// template.HTML, already safe to emit unescaped; every other field is a plain string or a slice of
// plain strings, left to html/template's own contextual escaping.
type pageView struct {
	ProfileName, Locale, WatermarkText, ConfidentialityLabel string
	// MitreNotice is the attribution for the CWE titles this document reproduces, already composed by
	// mitreNotice -- the same string markdown.go prints, empty when there is nothing to attribute.
	MitreNotice string
	// ComplianceProvenance is the crosswalk provenance stated once for the document, one line per
	// framework it mapped something to, already composed by complianceProvenanceLines -- the same
	// slice markdown.go prints, nil when there is nothing mapped. The template prints no heading for
	// an empty one.
	ComplianceProvenance []string
	ActiveSections       map[string]bool
	Labels               Labels
	CSS                  template.CSS

	Cover coverView

	// ReleaseIdentifier is Document.ReleaseIdentifier verbatim -- plain text (engagement code, a
	// ULID, an RFC3339 timestamp), never markdown, so it stays a plain string and goes through
	// html/template's own default auto-escaping like every other plain field here, not the
	// restricted-markdown-then-template.HTML path ScopeText and its siblings use.
	ReleaseIdentifier string

	// CoverImageSrc/HeaderImageSrc are already-resolved local paths (resolveDocImage), the same
	// EvidencePaths lookup every other image reference in this file goes through -- empty means no
	// image applies. HeaderImagePosition is "left" or "right", meaningless when HeaderImageSrc is
	// empty; the template picks a fixed, page-property CSS class from it (theme.css's own
	// header-image-left/header-image-right), never per-document CSS of its own (ADR 0011).
	CoverImageSrc, HeaderImageSrc string
	HeaderImagePosition           string

	// RestPageClass selects one of theme.css's own two fixed named pages (header-image-left,
	// header-image-right) via one of its own fixed classes -- never per-document CSS (ADR 0011) --
	// for the wrapper div around everything that follows the cover section. Empty is today's
	// original, unchanged behaviour: no header image configured, nothing named, the plain default
	// @page rule throughout. Never applied to the cover section itself: see theme.css's own
	// @page :first doc comment for why naming the very first box in the document is off limits.
	RestPageClass string

	ScopeText, MethodologyText template.HTML

	ReportOpeningTitle   string
	ReportOpeningText    template.HTML
	ConfidentialityText  template.HTML
	ScopeLimitationsText template.HTML
	TestTypeNotes        template.HTML
	ObjectiveText        template.HTML
	LegalNotesText       template.HTML
	ContactInfoText      template.HTML

	// ScopeWindowSentence and FindingsSummaryIntro are already fully composed by model.go's own
	// Resolve, from fixed labels and formatted numbers/dates only -- no user-controlled content --
	// so a plain string is enough; html/template's own contextual escaping still applies to them
	// like any other plain field. FindingsSummaryRows is Document's own []FindingsSummaryRow, used
	// directly here for the same reason VersionHistory is: no restricted-Markdown field, no
	// separate view type needed.
	ScopeWindowSentence  string
	FindingsSummaryIntro string
	FindingsSummaryRows  []FindingsSummaryRow

	// VersionHistory carries no restricted-Markdown field (Notes is the pentester's own plain
	// release-time text, not content the restricted subset applies to), so Document's own
	// []VersionEntry is used directly here -- no separate view type, no renderMarkdown pass.
	VersionHistory []VersionEntry

	// PrivacyNoticeActive/PrivacyCaveatText/PrivacyLimitationsText mirror Document's own fields
	// verbatim (task PRIVACY-CROSSWALK): both texts are already-fixed DPO-approved prose, never
	// markdown, so plain strings are enough -- html/template's own default escaping still applies,
	// the same reasoning ScopeWindowSentence above already documents for an auto-composed sentence.
	PrivacyNoticeActive                       bool
	PrivacyCaveatText, PrivacyLimitationsText string

	GroupByAsset bool
	AssetGroups  []assetGroupView

	Conclusion string

	CoverageRows              []coverageRowView
	CoverageCategorySummaries []CoverageCategorySummary
}

// Active reports whether key is one of doc.Sections. Exported so pageTemplate can call it directly
// as a method on the pipeline value; text/template cannot see ActiveSections' unexported use inside
// a closure, only exported fields and methods.
func (v pageView) Active(key string) bool {
	return v.ActiveSections[key]
}

type coverView struct {
	ClientName                                                 string
	Authorizers                                                []Authorizer
	EngagementCode, EngagementTitle                            string
	StartsOn, EndsOn, TestWindowStart, TestWindowEnd, Timezone string
	SourceIPs                                                  []string
	Assets                                                     []AssetRef
}

type matrixRowView struct {
	DisplayID, Title, Class, Severity, SeverityAdjusted, VerificationStatus string
}

type assetGroupView struct {
	Asset   AssetRef
	Matrix  []matrixRowView
	Details []findingDetailView
}

type findingDetailView struct {
	matrixRowView
	AssetID string
	Images  []findingImageView

	ExecutiveSummary, TechnicalDescription, Recommendation template.HTML
	Risk                                                   template.HTML
	SeverityAdjustReason                                   template.HTML
	CVSSScore                                              string
	ReferencesNote                                         template.HTML
	DefenseNote, DeepeningImpact, ChainNote                template.HTML
	RemediationDueOn                                       string
	// Classification is the finding's mappings already composed into the one line both formats
	// print, by classificationLine -- not the raw slice, so this template cannot compose a second,
	// differently-worded version of it.
	Classification    string
	Disposition       string
	DispositionReason template.HTML

	// ComplianceBlocks mirrors FindingDetail.ComplianceBlocks verbatim (model.go's own
	// buildComplianceText/buildComplianceProvenance already produce already-composed,
	// locale-resolved plain text -- never markdown, so never template.HTML: html/template's own
	// default escaping is exactly right here, the same reason CVSSScore and RemediationDueOn above
	// are plain string too).
	ComplianceBlocks []RenderedComplianceBlock
}

type coverageRowView struct {
	CategoryID, TestCaseCode, Status string
	Reason                           template.HTML
}

// findingImageView is one already-resolved image evidence reference: Src is the local, staged path
// evidence[image.ID] names, never the id itself, so the template never has to repeat resolveImg's
// own allowlist lookup (or its own "drop what cannot be vouched for" rule) a second time.
type findingImageView struct {
	ID, Src, Caption string
	// Unavailable means Src is empty on purpose: the evidence exists and the report cannot show
	// it, so the template prints the marker instead of an <img> it has no file for.
	Unavailable bool
}

// resolveFindingImages mirrors resolveImg's own rule for a manually typed evidence:<id> reference:
// an image whose id is not in evidence is dropped outright, never left as a dangling reference for
// something downstream to misinterpret.
func resolveFindingImages(images []FindingImage, evidence evidenceRefs) []findingImageView {
	var out []findingImageView
	for _, img := range images {
		path, unavailable := evidence.resolve(img.ID)
		if path == "" && !unavailable {
			continue
		}
		out = append(out, findingImageView{ID: img.ID, Src: path, Caption: img.Caption, Unavailable: unavailable})
	}
	return out
}

// restPageClass picks which of theme.css's own two fixed named pages (the "page" property, not the
// @page at-rule -- see that file's own doc comment) the wrapper div around everything after the
// cover section should carry: empty when there is no header image at all, else whichever of the two
// corners headerImagePosition names. Never applied to the cover section itself -- reported directly
// against the real WeasyPrint pipeline before this was considered done, naming the very first box in
// the whole document forces an unwanted blank leading page, so the cover always uses the plain,
// unconditional @page :first suppression instead, regardless of whether a header image exists.
func restPageClass(headerImageSrc, headerImagePosition string) string {
	if headerImageSrc == "" {
		return ""
	}
	if headerImagePosition == "right" {
		return "header-image-right"
	}
	return "header-image-left"
}

// resolveDocImage looks up id against evidence, the same "drop what cannot be vouched for" rule
// resolveFindingImages already applies, singular here since a document has at most one cover and
// one header image rather than a list. Empty id (no image resolved for this document at all) is not
// an error, simply nothing to look up.
func resolveDocImage(id string, evidence evidenceRefs) string {
	if id == "" {
		return ""
	}
	path, _ := evidence.resolve(id)
	return path
}

func buildPageView(doc Document, renderer *content.Renderer, evidence evidenceRefs) (pageView, error) {
	scopeHTML, err := renderMarkdown(renderer, doc.ScopeText, evidence)
	if err != nil {
		return pageView{}, err
	}
	methodologyHTML, err := renderMarkdown(renderer, doc.MethodologyText, evidence)
	if err != nil {
		return pageView{}, err
	}
	reportOpeningHTML, err := renderMarkdown(renderer, doc.ReportOpeningText, evidence)
	if err != nil {
		return pageView{}, err
	}
	confidentialityHTML, err := renderMarkdown(renderer, doc.ConfidentialityText, evidence)
	if err != nil {
		return pageView{}, err
	}
	scopeLimitationsHTML, err := renderMarkdown(renderer, doc.ScopeLimitationsText, evidence)
	if err != nil {
		return pageView{}, err
	}
	testTypeNotesHTML, err := renderMarkdown(renderer, doc.TestTypeNotes, evidence)
	if err != nil {
		return pageView{}, err
	}
	objectiveHTML, err := renderMarkdown(renderer, doc.ObjectiveText, evidence)
	if err != nil {
		return pageView{}, err
	}
	legalNotesHTML, err := renderMarkdown(renderer, doc.LegalNotesText, evidence)
	if err != nil {
		return pageView{}, err
	}
	contactInfoHTML, err := renderMarkdown(renderer, doc.ContactInfoText, evidence)
	if err != nil {
		return pageView{}, err
	}

	groups := make([]assetGroupView, 0, len(doc.AssetGroups))
	for _, g := range doc.AssetGroups {
		gv, err := buildAssetGroupView(g, renderer, evidence)
		if err != nil {
			return pageView{}, err
		}
		groups = append(groups, gv)
	}

	coverageRows := make([]coverageRowView, 0, len(doc.CoverageRows))
	for _, r := range doc.CoverageRows {
		reasonHTML, err := renderMarkdown(renderer, r.Reason, evidence)
		if err != nil {
			return pageView{}, err
		}
		coverageRows = append(coverageRows, coverageRowView{
			CategoryID: r.CategoryID, TestCaseCode: r.TestCaseCode, Status: r.Status, Reason: reasonHTML,
		})
	}

	active := make(map[string]bool, len(doc.Sections))
	for _, s := range doc.Sections {
		active[string(s)] = true
	}

	coverImageSrc := resolveDocImage(doc.CoverImageID, evidence)
	headerImageSrc := resolveDocImage(doc.HeaderImageID, evidence)

	return pageView{
		ProfileName: doc.ProfileName, Locale: doc.Locale,
		WatermarkText: doc.WatermarkText, ConfidentialityLabel: doc.ConfidentialityLabel,
		ActiveSections: active, Labels: ResolveLabels(doc.Locale), CSS: themeCSS,
		MitreNotice:          mitreNotice(doc, ResolveLabels(doc.Locale)),
		ComplianceProvenance: complianceProvenanceLines(doc),
		Cover:                buildCoverView(doc.Cover),
		ReleaseIdentifier:    doc.ReleaseIdentifier,
		CoverImageSrc:        coverImageSrc,
		HeaderImageSrc:       headerImageSrc,
		HeaderImagePosition:  doc.HeaderImagePosition,
		RestPageClass:        restPageClass(headerImageSrc, doc.HeaderImagePosition),
		ScopeText:            scopeHTML, MethodologyText: methodologyHTML,
		ReportOpeningTitle: doc.ReportOpeningTitle, ReportOpeningText: reportOpeningHTML,
		ConfidentialityText: confidentialityHTML, ScopeLimitationsText: scopeLimitationsHTML,
		TestTypeNotes: testTypeNotesHTML, ObjectiveText: objectiveHTML,
		LegalNotesText: legalNotesHTML, ContactInfoText: contactInfoHTML,
		ScopeWindowSentence: doc.ScopeWindowSentence, FindingsSummaryIntro: doc.FindingsSummaryIntro,
		FindingsSummaryRows: doc.FindingsSummaryRows,
		VersionHistory:      doc.VersionHistory,
		PrivacyNoticeActive: doc.PrivacyNoticeActive,
		PrivacyCaveatText:   doc.PrivacyCaveatText, PrivacyLimitationsText: doc.PrivacyLimitationsText,
		GroupByAsset: doc.GroupByAsset, AssetGroups: groups,
		Conclusion:                doc.Conclusion,
		CoverageRows:              coverageRows,
		CoverageCategorySummaries: doc.CoverageCategorySummaries,
	}, nil
}

func buildCoverView(c Cover) coverView {
	return coverView{
		ClientName:      c.ClientName,
		Authorizers:     c.Authorizers,
		EngagementCode:  c.EngagementCode,
		EngagementTitle: c.EngagementTitle,
		StartsOn:        derefString(c.StartsOn),
		EndsOn:          derefString(c.EndsOn),
		TestWindowStart: derefString(c.TestWindowStart),
		TestWindowEnd:   derefString(c.TestWindowEnd),
		Timezone:        c.Timezone,
		SourceIPs:       c.SourceIPs,
		Assets:          c.Assets,
	}
}

func buildAssetGroupView(g AssetGroup, renderer *content.Renderer, evidence evidenceRefs) (assetGroupView, error) {
	matrix := make([]matrixRowView, 0, len(g.Matrix))
	for _, r := range g.Matrix {
		matrix = append(matrix, buildMatrixRowView(r))
	}

	details := make([]findingDetailView, 0, len(g.Details))
	for _, d := range g.Details {
		dv, err := buildFindingDetailView(d, renderer, evidence)
		if err != nil {
			return assetGroupView{}, err
		}
		details = append(details, dv)
	}

	return assetGroupView{Asset: g.Asset, Matrix: matrix, Details: details}, nil
}

func buildMatrixRowView(r MatrixRow) matrixRowView {
	return matrixRowView{
		DisplayID: r.DisplayID, Title: r.Title, Class: r.Class, Severity: r.Severity,
		SeverityAdjusted: derefString(r.SeverityAdjusted), VerificationStatus: r.VerificationStatus,
	}
}

func buildFindingDetailView(
	d FindingDetail, renderer *content.Renderer, evidence evidenceRefs,
) (findingDetailView, error) {
	executive, err := renderMarkdown(renderer, d.ExecutiveSummary, evidence)
	if err != nil {
		return findingDetailView{}, err
	}
	technical, err := renderMarkdown(renderer, d.TechnicalDescription, evidence)
	if err != nil {
		return findingDetailView{}, err
	}
	recommendation, err := renderMarkdown(renderer, d.Recommendation, evidence)
	if err != nil {
		return findingDetailView{}, err
	}
	risk, err := renderMarkdown(renderer, d.Risk, evidence)
	if err != nil {
		return findingDetailView{}, err
	}
	severityReason, err := renderMarkdown(renderer, d.SeverityAdjustReason, evidence)
	if err != nil {
		return findingDetailView{}, err
	}
	referencesNote, err := renderMarkdown(renderer, d.ReferencesNote, evidence)
	if err != nil {
		return findingDetailView{}, err
	}
	defenseNote, err := renderMarkdown(renderer, d.DefenseNote, evidence)
	if err != nil {
		return findingDetailView{}, err
	}
	deepeningImpact, err := renderMarkdown(renderer, d.DeepeningImpact, evidence)
	if err != nil {
		return findingDetailView{}, err
	}
	chainNote, err := renderMarkdown(renderer, d.ChainNote, evidence)
	if err != nil {
		return findingDetailView{}, err
	}
	dispositionReason, err := renderMarkdown(renderer, d.DispositionReason, evidence)
	if err != nil {
		return findingDetailView{}, err
	}

	return findingDetailView{
		matrixRowView: buildMatrixRowView(d.MatrixRow),
		AssetID:       d.AssetID,
		Images:        resolveFindingImages(d.Images, evidence),

		ExecutiveSummary: executive, TechnicalDescription: technical, Recommendation: recommendation,
		Risk:                 risk,
		SeverityAdjustReason: severityReason,
		CVSSScore:            formatScore(d.CVSSScore),
		ReferencesNote:       referencesNote,
		DefenseNote:          defenseNote, DeepeningImpact: deepeningImpact, ChainNote: chainNote,
		RemediationDueOn: derefString(d.RemediationDueOn), Classification: classificationLine(d.Mappings),
		Disposition: d.Disposition, DispositionReason: dispositionReason,
		ComplianceBlocks: d.ComplianceBlocks,
	}, nil
}

func derefString(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func formatScore(p *float64) string {
	if p == nil {
		return ""
	}
	return strconv.FormatFloat(*p, 'f', -1, 64)
}

// renderMarkdown turns raw restricted Markdown into a safe HTML fragment: content.Renderer applies
// docs/security.md section 4.3's subset, then resolveEvidenceImages resolves what survived as an
// evidence:<id> image reference against evidence, or drops the image. The result is marked
// template.HTML deliberately: it has already been through goldmark's own entity escaping and this
// function's own evidence-path substitution, and passing it through html/template's escaper again
// would double-encode entities in the visible text.
func renderMarkdown(renderer *content.Renderer, raw string, evidence evidenceRefs) (template.HTML, error) {
	if raw == "" {
		return "", nil
	}
	rendered, err := renderer.ToHTML(raw)
	if err != nil {
		return "", fmt.Errorf("report: render content: %w", err)
	}
	resolved, err := resolveEvidenceImages(rendered, evidence)
	if err != nil {
		return "", err
	}
	// G203 false positive: this is exactly the mechanism this function's own doc comment names --
	// resolved has already been through content.Renderer's own docs/security.md section 4.3
	// restricted-subset escaping, and casting it to template.HTML tells html/template not to
	// escape it a second time (which would double-encode entities in legitimate output, not add
	// safety). The invariant this depends on, "never raw user HTML reaches here unescaped," is
	// content.Renderer's own job, verified by its own dedicated payload corpus
	// (testdata/payloads/), not this cast's.
	return template.HTML(resolved), nil //nolint:gosec
}

// resolveEvidenceImages walks fragment, an already-rendered content.Renderer.ToHTML output, and
// applies the two neutralisations docs/security.md section 6.2's layer one needs on top of what
// content.Renderer already guarantees:
//
//   - every <img src="evidence:<id>"> becomes the local path evidence[id] names, or is removed
//     entirely when id is not in evidence -- the image references a rendition this render job
//     never staged, and the only safe fallback for a reference this function cannot vouch for is
//     no image, not a guess;
//   - every <a href="..."> is unwrapped into its own visible text, the href appended in
//     parentheses when it differs from the label. content.Renderer's own allowlist (http, https,
//     mailto) is correct for the regular in-app HTML context docs/security.md section 4.2 also
//     names, where a human clicks a link; the PDF-intermediate HTML context in the same table adds
//     "a guarantee that no external reference can be emitted" on top of that allowlist, with no
//     carve-out for an inert href. Unwrapping instead of stripping keeps the destination visible,
//     which is what section 4.1's preservation rule asks for even when the link itself cannot
//     survive as a live reference.
func resolveEvidenceImages(fragment string, evidence evidenceRefs) (string, error) {
	nodes, err := gohtml.ParseFragment(strings.NewReader(fragment), &gohtml.Node{
		Type: gohtml.ElementNode, Data: "body", DataAtom: atom.Body,
	})
	if err != nil {
		return "", fmt.Errorf("report: parse rendered content: %w", err)
	}

	for _, n := range nodes {
		sanitizeReferences(n, evidence)
	}

	var buf bytes.Buffer
	for _, n := range nodes {
		if err := gohtml.Render(&buf, n); err != nil {
			return "", fmt.Errorf("report: render resolved content: %w", err)
		}
	}
	return buf.String(), nil
}

// sanitizeReferences mutates every <img> and <a> under n in place. Children are collected before
// mutation, since removing or replacing a node while iterating its siblings by NextSibling would
// skip whatever followed it.
func sanitizeReferences(n *gohtml.Node, evidence evidenceRefs) {
	children := make([]*gohtml.Node, 0)
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		children = append(children, c)
	}

	for _, c := range children {
		switch {
		case c.Type == gohtml.ElementNode && c.Data == "img":
			resolveImg(n, c, evidence)
		case c.Type == gohtml.ElementNode && c.Data == "a":
			unwrapLink(n, c)
		default:
			sanitizeReferences(c, evidence)
		}
	}
}

func resolveImg(parent, img *gohtml.Node, evidence evidenceRefs) {
	id, ok := evidenceID(img)
	if !ok {
		parent.RemoveChild(img)
		return
	}
	path, unavailable := evidence.resolve(id)
	if unavailable {
		replaceWithMarker(parent, img, evidence.markerText(id))
		return
	}
	if path == "" {
		parent.RemoveChild(img)
		return
	}
	for i, a := range img.Attr {
		if a.Key == "src" {
			img.Attr[i].Val = path
		}
	}
}

// replaceWithMarker puts the unavailability marker where a manually typed evidence:<id> image
// stood. The same three absences a finding's own gallery marks are marked here, for the same
// reason: a reference that simply vanished leaves the sentence around it pointing at nothing, and
// a reader has no way to tell a deliberate omission from a lost file.
//
// The marker is PEART's own output, not user content: a span with a fixed class and a text node
// built from the document's own label and the evidence id. No attribute carries a reference, so
// the no-network-reference guarantee of docs/security.md section 6.2 layer one is untouched.
func replaceWithMarker(parent, img *gohtml.Node, text string) {
	span := &gohtml.Node{
		Type: gohtml.ElementNode, Data: "span", DataAtom: atom.Span,
		Attr: []gohtml.Attribute{{Key: "class", Val: "evidence-unavailable"}},
	}
	span.AppendChild(&gohtml.Node{Type: gohtml.TextNode, Data: text})
	parent.InsertBefore(span, img)
	parent.RemoveChild(img)
}

// unwrapLink replaces an <a> element with a single text node: its own visible text, followed by
// its href in parentheses when the two differ. An autolink, where goldmark set the label to the
// same string as the destination, collapses to just that string instead of repeating it.
func unwrapLink(parent, a *gohtml.Node) {
	href := attrValue(a, "href")
	text := collectText(a)

	replacement := text
	if href != "" && href != text {
		replacement = text + " (" + href + ")"
	}

	parent.InsertBefore(&gohtml.Node{Type: gohtml.TextNode, Data: replacement}, a)
	parent.RemoveChild(a)
}

func attrValue(n *gohtml.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

// collectText concatenates every text node under n, depth first.
func collectText(n *gohtml.Node) string {
	var buf strings.Builder
	var walk func(*gohtml.Node)
	walk = func(node *gohtml.Node) {
		if node.Type == gohtml.TextNode {
			buf.WriteString(node.Data)
		}
		for c := node.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return buf.String()
}

// evidenceID extracts the id from an <img> whose src is an evidence:<id> reference, matching
// exactly how content's own allowedImageURL recognised it as one in the first place.
func evidenceID(img *gohtml.Node) (string, bool) {
	for _, a := range img.Attr {
		if a.Key != "src" {
			continue
		}
		parsed, err := url.Parse(a.Val)
		if err != nil || !strings.EqualFold(parsed.Scheme, content.EvidenceScheme) {
			return "", false
		}
		if parsed.Opaque != "" {
			return parsed.Opaque, true
		}
		return strings.TrimPrefix(parsed.Path, "/"), true
	}
	return "", false
}

var pageTemplate = template.Must(template.New("report").Parse(pageTemplateSource))

const pageTemplateSource = `<!DOCTYPE html>
<html lang="{{.Locale}}">
<head>
<meta charset="utf-8">
<title>{{.Cover.EngagementTitle}}</title>
<style>{{.CSS}}</style>
</head>
<body>
{{if .HeaderImageSrc}}<img class="running-header-image" src="{{.HeaderImageSrc}}" alt="">{{end}}
{{if .WatermarkText}}<div class="watermark">{{.WatermarkText}}</div>{{end}}
{{if .ConfidentialityLabel}}<p class="confidentiality">{{.ConfidentialityLabel}}</p>{{end}}

{{if .Active "cover"}}
<section id="cover"{{if .CoverImageSrc}} class="cover-with-image"{{end}}>
{{if .CoverImageSrc}}<img class="cover-image" src="{{.CoverImageSrc}}" alt="">{{end}}
<h1>{{.Cover.ClientName}}</h1>
<p>{{.Cover.EngagementTitle}} ({{.Cover.EngagementCode}})</p>
<ul class="authorizers">
{{range .Cover.Authorizers}}<li>{{.Name}} — {{.Role}}</li>
{{end}}</ul>
{{if .ReleaseIdentifier}}<p class="release-identifier">{{.Labels.ReleaseIdentifierLabel}}:
{{.ReleaseIdentifier}}</p>{{end}}
</section>
{{end}}

<div class="{{.RestPageClass}}">
{{if .Active "engagement_info"}}
<section id="engagement-info">
<h2>{{.Labels.SectionEngagement}}</h2>
{{if or .Cover.StartsOn .Cover.EndsOn .Cover.TestWindowStart .Cover.TestWindowEnd}}<table>
{{if .Cover.StartsOn}}<tr><th>{{.Labels.ColumnStart}}</th><td>{{.Cover.StartsOn}}</td></tr>{{end}}
{{if .Cover.EndsOn}}<tr><th>{{.Labels.ColumnEnd}}</th><td>{{.Cover.EndsOn}}</td></tr>{{end}}
{{if or .Cover.TestWindowStart .Cover.TestWindowEnd}}<tr><th>{{.Labels.ColumnTestWindow}}</th><td>{{.Cover.TestWindowStart}} – {{.Cover.TestWindowEnd}} ({{.Cover.Timezone}})</td></tr>{{end}}
</table>{{end}}
<h3>{{.Labels.SubsectionAssets}}</h3>
<ul>
{{range .Cover.Assets}}<li>{{.Name}} ({{.Kind}})</li>
{{end}}</ul>
</section>
{{end}}

{{if .Active "scope_methodology"}}
{{if .ReportOpeningTitle}}
<section id="report-opening">
<h1>{{.ReportOpeningTitle}}</h1>
{{.ReportOpeningText}}
</section>
{{end}}

{{if .ConfidentialityText}}
<section id="confidentiality">
<h2>{{.Labels.SectionConfidentiality}}</h2>
{{.ConfidentialityText}}
</section>
{{end}}

<section id="scope">
<h2>{{.Labels.SectionScope}}</h2>
{{if .ScopeWindowSentence}}<p>{{.ScopeWindowSentence}}</p>{{end}}
{{.ScopeText}}
</section>

{{if .ScopeLimitationsText}}
<section id="scope-limitations">
<h2>{{.Labels.SectionScopeLimitations}}</h2>
{{.ScopeLimitationsText}}
</section>
{{end}}

{{if .TestTypeNotes}}
<section id="test-type">
<h2>{{.Labels.SectionTestType}}</h2>
{{.TestTypeNotes}}
</section>
{{end}}

{{if .ObjectiveText}}
<section id="objective">
<h2>{{.Labels.SectionObjective}}</h2>
{{.ObjectiveText}}
</section>
{{end}}

{{if .LegalNotesText}}
<section id="legal-aspects">
<h2>{{.Labels.SectionLegalAspects}}</h2>
{{.LegalNotesText}}
</section>
{{end}}

<section id="methodology">
<h2>{{.Labels.SectionMethodology}}</h2>
{{.MethodologyText}}
</section>

{{if .VersionHistory}}
<section id="version-history">
<h2>{{.Labels.SectionVersionHistory}}</h2>
<table class="matrix">
<thead><tr><th>{{.Labels.ColumnVersionDate}}</th><th>{{.Labels.ColumnVersionNumber}}</th><th>{{.Labels.ColumnVersionAuthor}}</th><th>{{.Labels.ColumnVersionNotes}}</th></tr></thead>
<tbody>
{{range .VersionHistory}}<tr><td>{{.Date}}</td><td>{{.Version}}</td><td>{{.Author}}</td><td>{{.Notes}}</td></tr>
{{end}}</tbody>
</table>
</section>
{{end}}

{{if .ContactInfoText}}
<section id="contact-info">
<h2>{{.Labels.SectionContactInfo}}</h2>
{{.ContactInfoText}}
</section>
{{end}}
{{end}}

{{if .Active "findings_matrix"}}
<section id="findings-matrix">
<h2>{{.Labels.SectionFindingsMatrix}}</h2>
{{if .FindingsSummaryIntro}}<p>{{.FindingsSummaryIntro}}</p>
<table class="findings-summary">
<thead><tr><th>{{.Labels.ColumnSeverity}}</th><th>{{.Labels.ColumnCount}}</th>
<th>{{.Labels.ColumnVerification}}</th></tr></thead>
<tbody>
{{range .FindingsSummaryRows}}<tr><td>{{.Severity}}</td><td>{{.Count}}</td><td>{{.Verification}}</td></tr>
{{end}}</tbody>
</table>{{end}}
{{range .AssetGroups}}
{{if $.GroupByAsset}}<h3>{{.Asset.Name}}</h3>{{end}}
{{if .Matrix}}
<table class="matrix">
<thead><tr><th>{{$.Labels.ColumnID}}</th><th>{{$.Labels.ColumnTitle}}</th><th>{{$.Labels.ColumnClass}}</th><th>{{$.Labels.ColumnSeverity}}</th><th>{{$.Labels.ColumnVerification}}</th></tr></thead>
<tbody>
{{range .Matrix}}<tr class="sev-{{if .SeverityAdjusted}}{{.SeverityAdjusted}}{{else}}{{.Severity}}{{end}}">
<td>{{.DisplayID}}</td><td>{{.Title}}</td><td>{{$.Labels.ClassAbbrLabel .Class}}</td>
<td>{{$.Labels.SeverityLabel .Severity}}{{if .SeverityAdjusted}} → {{$.Labels.SeverityLabel .SeverityAdjusted}}{{end}}</td>
<td>{{$.Labels.VerificationLabel .VerificationStatus}}</td>
</tr>
{{end}}</tbody>
</table>
{{else}}
<p>{{$.Labels.NoFindings}}</p>
{{end}}
{{end}}
</section>
{{end}}

{{with .ComplianceProvenance}}
<section id="compliance-provenance">
<h2>{{$.Labels.SectionComplianceProvenance}}</h2>
{{range .}}<p class="nist-provenance">{{.}}</p>
{{end}}</section>
{{end}}

{{if .Active "findings_detail"}}
<section id="findings-detail">
<h2>{{.Labels.SectionFindingsDetail}}</h2>
{{range .AssetGroups}}
{{if $.GroupByAsset}}<h3>{{.Asset.Name}}</h3>{{end}}
{{range .Details}}
<article id="finding-{{.DisplayID}}" class="finding">
<h4 class="sev-{{if .SeverityAdjusted}}{{.SeverityAdjusted}}{{else}}{{.Severity}}{{end}}">{{.DisplayID}} — {{.Title}}</h4>
<p>{{$.Labels.ClassLabel .Class}} · {{$.Labels.SeverityLabel .Severity}}{{if .SeverityAdjusted}} → {{$.Labels.SeverityLabel .SeverityAdjusted}}{{end}} · {{$.Labels.VerificationLabel .VerificationStatus}}</p>
{{range .ComplianceBlocks}}<p class="nist-controls">{{.ControlsText}}</p>{{end}}
<h5>{{$.Labels.HeadingExecutiveSummary}}</h5>
{{.ExecutiveSummary}}
<h5>{{$.Labels.HeadingTechnicalDescription}}</h5>
{{.TechnicalDescription}}
{{if .Risk}}<h5>{{$.Labels.HeadingRisk}}</h5>{{.Risk}}{{end}}
<h5>{{$.Labels.HeadingRecommendation}}</h5>
{{.Recommendation}}
{{if .SeverityAdjustReason}}<h5>{{$.Labels.HeadingSeverityAdjustment}}</h5>{{.SeverityAdjustReason}}{{end}}
{{if .CVSSScore}}<p>CVSS <span class="badge badge-{{if .SeverityAdjusted}}{{.SeverityAdjusted}}{{else}}{{.Severity}}{{end}}">{{.CVSSScore}}</span></p>{{end}}
{{if .ReferencesNote}}<h5>{{$.Labels.HeadingReferencesNote}}</h5>{{.ReferencesNote}}{{end}}
{{if .DefenseNote}}<h5>{{$.Labels.HeadingDefenseNote}}</h5>{{.DefenseNote}}{{end}}
{{if .DeepeningImpact}}<h5>{{$.Labels.HeadingImpactDeepening}}</h5>{{.DeepeningImpact}}{{end}}
{{if .ChainNote}}<h5>{{$.Labels.HeadingChainNote}}</h5>{{.ChainNote}}{{end}}
{{if .RemediationDueOn}}<p>{{$.Labels.RemediationDuePrefix}} {{.RemediationDueOn}}</p>{{end}}
{{with .Classification}}<p class="mappings">{{$.Labels.ClassificationPrefix}}: {{.}}</p>{{end}}
{{if .Disposition}}<p>{{$.Labels.DispositionPrefix}}: {{$.Labels.DispositionLabel .Disposition}}
{{if .DispositionReason}} — {{.DispositionReason}}{{end}}</p>{{end}}
{{if .Images}}<h5>{{$.Labels.HeadingEvidence}}</h5>
{{range .Images}}<figure class="finding-evidence">
{{- if .Unavailable}}<p class="evidence-unavailable">{{printf $.Labels.EvidenceUnavailable .ID}}</p>
{{- else}}<img src="{{.Src}}">{{end}}
{{- if .Caption}}<figcaption>{{.Caption}}</figcaption>{{end}}</figure>
{{end}}{{end}}
</article>
{{end}}
{{end}}
{{with .MitreNotice}}<p class="mitre-notice">{{.}}</p>{{end}}
</section>
{{end}}

{{if .PrivacyNoticeActive}}
<section id="privacy-notice">
<h2>{{.Labels.SectionPrivacyNotice}}</h2>
<p>{{.PrivacyCaveatText}}</p>
<p>{{.PrivacyLimitationsText}}</p>
</section>
{{end}}

{{if and (.Active "coverage_annex") (or .CoverageRows .CoverageCategorySummaries)}}
<section id="coverage-annex">
<h2>{{.Labels.SectionCoverage}}</h2>
{{if .CoverageRows}}<table>
<tr><th>{{$.Labels.ColumnCategory}}</th><th>{{$.Labels.ColumnTestCase}}</th><th>{{$.Labels.ColumnStatus}}</th><th>{{$.Labels.ColumnReason}}</th></tr>
{{range .CoverageRows}}<tr>
<td>{{.CategoryID}}</td><td>{{.TestCaseCode}}</td><td>{{$.Labels.CoverageStatusLabel .Status}}</td><td>{{.Reason}}</td>
</tr>
{{end}}</table>{{end}}
{{if .CoverageCategorySummaries}}<table>
<tr><th>{{$.Labels.ColumnCategory}}</th><th>{{$.Labels.ColumnStatusCounts}}</th></tr>
{{range .CoverageCategorySummaries}}<tr>
<td>{{.CategoryID}}</td>
<td>{{range $status, $count := .StatusCounts}}{{$.Labels.CoverageStatusLabel $status}}: {{$count}} {{end}}</td>
</tr>
{{end}}</table>{{end}}
</section>
{{end}}

{{if and (.Active "conclusion") .Conclusion}}
<section id="conclusion">
<h2>{{.Labels.SectionConclusion}}</h2>
<p>{{.Conclusion}}</p>
</section>
{{end}}
</div>
</body>
</html>
`
