// SPDX-License-Identifier: AGPL-3.0-only

package report

import (
	"fmt"
	"time"

	"github.com/mentesan/peart/internal/domain"
)

// Labels is the report's own translation catalogue: section titles, table headers and the
// severity/class/verification/disposition/coverage captions every writer (html.go, markdown.go,
// xlsx.go) places on the page. docs/prd.md section 16 calls this catalogue independent of the
// interface one (internal/i18n): its language is resolved once, from Document.Locale --
// Engagement.ReportLocale, overridable per ReportProfile.Locale, resolveLocale in model.go -- and
// never from a session, a request header or anything the pentester's own interface happens to be
// set to. This package does not import internal/i18n, and nothing in internal/i18n imports this
// package; see internal/i18n/doc.go for why the two must never be confused.
//
// The manual assembly kit (GenerateKit, markdown.go) is deliberately not translated: it is a
// drafting aid for the pentester's own working copy, not one of docs/prd.md section 12's three
// delivered report formats, and its labels stay in the source language of the code that emits
// them.
type Labels struct {
	SectionEngagement       string
	SubsectionAssets        string
	SectionScope            string
	SectionMethodology      string
	SectionConfidentiality  string
	SectionScopeLimitations string

	// The retest summary's own strings (ADR 0018). It is a document that circulates on its own, with
	// no full report beside it, so every sentence here has to stay true read alone: SummaryPurpose
	// says what the document is and, as plainly, what it does not carry; SummaryRetestedOn (one %s,
	// the retest date) and SummaryNoRetest are the pair that keeps it from claiming a retest that
	// never happened; SummaryReferenceNone is what stands where a reference would be; and
	// SummaryReferenceHashNote says the hash is the generated document's, because a signed copy is a
	// different file.
	SummaryTitle             string
	SummaryPurpose           string
	SummaryRetestedOn        string
	SummaryNoRetest          string
	SummaryReferenceTitle    string
	SummaryReferenceNone     string
	SummaryReferenceHashNote string
	ColumnProfile            string
	// ColumnLocale heads the summary's own language row. The value beside it is the locale code
	// itself, not a human name: a name would need its own per-locale mapping to keep in step, for no
	// gain in a document whose purpose is being checkable against the report it cites.
	ColumnLocale          string
	ColumnFormat          string
	ColumnGeneratedAt     string
	ColumnHash            string
	SectionTestType       string
	SectionObjective      string
	SectionLegalAspects   string
	SectionContactInfo    string
	SectionVersionHistory string
	// ReleaseIdentifierLabel prefixes Document.ReleaseIdentifier on the cover page (task
	// REPORT-SIGNED-IMPORT item 1) -- a caption, not a section title, so it has no matching
	// Section* sibling: the identifier is one line inside the cover section, not a section of its
	// own.
	ReleaseIdentifierLabel string

	// EvidenceUnavailable stands where a piece of image evidence would have been when the report
	// cannot show it: its rendition row is gone from the database, or the file that row names is
	// gone from disk (docs/security-verification.md section 8). One %s, the evidence id, because
	// the id is what the reader hands to whoever can go look for the file. The sentence says the
	// evidence is unavailable and not that something failed to render: a reader who reads it as a
	// defect of the document stops trusting the rest of it.
	EvidenceUnavailable   string
	SectionFindingsMatrix string
	SectionFindingsDetail string
	SectionCoverage       string
	SectionConclusion     string

	ColumnVersionDate, ColumnVersionNumber, ColumnVersionAuthor, ColumnVersionNotes string

	// ScopeWindowSentence and the two FindingsSummarySentence variants are fmt.Sprintf templates for
	// model.go's two auto-composed sentences (buildScopeWindowSentence, buildFindingsSummary):
	// ScopeWindowSentence takes two already-formatted dates (%s, %s); FindingsSummarySentenceOne (a
	// single finding) and FindingsSummarySentence (more than one) each take only the finding count
	// (%d) -- the severity/count breakdown that used to fill a second %s here now renders as its own
	// list, one line per severity, right under this lead sentence (reported directly: a
	// comma-separated inline list read as one dense line next to a matrix table and a version-history
	// table that are both already rows). Two templates, not one pluralized at the number's own call
	// site, because en and pt-BR do not agree on which word in the sentence changes with the count
	// (verb and noun both, in pt-BR; only the noun in en).
	ScopeWindowSentence        string
	FindingsSummarySentenceOne string
	FindingsSummarySentence    string

	// MonthNames and DateSentenceFormat are FormatDate's own locale data: MonthNames is this
	// locale's own casing, index 0 = January; DateSentenceFormat is an fmt template with explicit
	// argument indices (1=day, 2=month name, 3=year), since en and pt-BR disagree on which comes
	// first, not just on punctuation.
	MonthNames         [12]string
	DateSentenceFormat string

	ColumnStart, ColumnEnd, ColumnTestWindow, ColumnSourceIPs string

	ColumnID, ColumnAsset, ColumnTitle              string
	ColumnClass, ColumnSeverity, ColumnVerification string
	// ColumnCount heads the quantity column of the findings summary table (task
	// RETEST-SUMMARY-CROSSES-SEVERITY-AND-VERIFICATION). The other two columns of that table reuse
	// ColumnSeverity and ColumnVerification, the matrix's own headers, so the summary and the table
	// under it name the same things the same way.
	ColumnCount            string
	ColumnSeverityAdjusted string

	ColumnCategory, ColumnTestCase, ColumnStatus, ColumnReason, ColumnStatusCounts string

	HeadingExecutiveSummary, HeadingTechnicalDescription, HeadingRecommendation string
	HeadingRisk                                                                 string
	HeadingSeverityAdjustment, HeadingDefenseNote, HeadingImpactDeepening       string
	HeadingChainNote, HeadingReferencesNote, HeadingEvidence                    string

	RemediationDuePrefix, DispositionPrefix string
	ClassificationPrefix                    string
	NoFindings                              string

	// NISTControlsAffirmed, NISTControlsConditional and NISTProvenanceFormat are
	// buildNISTControlsText/buildNISTProvenance's own fmt.Sprintf templates (task
	// COMPLIANCE-NIST-SLICE section 3): the wording itself is what carries a link's own confidence,
	// so a mitigates/high link's control ids are stated as related (NISTControlsAffirmed, one %s, a
	// comma-joined list), while a conditional link is always softened and names its own condition
	// (NISTControlsConditional, %[1]s the control id, %[2]s the condition) -- never stated with the
	// same firmness as an affirmed one, whatever its relation. NISTProvenanceFormat cites the
	// crosswalk itself along all three axes it depends on (task COMPLIANCE-PROVENANCE-LICENSE):
	// %[1]s the NIST revision, %[2]s the crosswalk's own version, %[3]s the CWE version the
	// crosswalk's own mappings were built against.
	//
	// NISTControlsCurated is buildNISTControlsText's own trailing note (task
	// COMPLIANCE-OVERRIDE-CHECKPOINT section 3), appended whenever at least one of the finding's own
	// composed controls carries compliance.ComposedControl.Curated -- the report's own half of "must
	// be visible that curation happened," the editor's own half being finding-rail.js's curated
	// marker. No placeholder: it names that a specialist reviewed the set, not which control.
	NISTControlsAffirmed, NISTControlsConditional, NISTProvenanceFormat, NISTControlsCurated string

	// PrivacyArticlesAffirmed, PrivacyArticlesConditional and PrivacyProvenanceFormat are
	// buildPrivacyArticlesText/buildPrivacyProvenance's own fmt.Sprintf templates (task
	// PRIVACY-CROSSWALK), LGPD/GDPR's own counterpart to the NISTControls* group above: a nexus is a
	// potential regulatory connection, never a certification, so the wording says "nexo potencial"
	// rather than stating a relation the way a NIST control's own mitigates/supports does. Both
	// PrivacyArticlesAffirmed (%[1]s the law phrase, %[2]s a comma-joined article list) and
	// PrivacyArticlesConditional (%[1]s the law phrase, %[2]s the article, %[3]s the condition) take
	// PrivacyLawLGPD or PrivacyLawGDPR as their own law phrase, never a bare "LGPD"/"GDPR": pt-BR
	// needs its own gendered preposition ("da LGPD" vs. "do GDPR"), which only the phrase itself, not
	// the sentence template, can carry correctly for both laws at once. PrivacyProvenanceFormat cites
	// the crosswalk along its own two axes (%[2]s the crosswalk's own version, %[3]s the CWE version)
	// plus the law's own fixed citation (%[1]s, compliance.LawLGPD or LawGDPR, resolved by framework
	// at render time, never stored per release) -- privacy has no revision axis the way NIST does, so
	// this format takes one fewer placeholder than NISTProvenanceFormat. Unlike NISTControlsCurated,
	// there is no trailing curated-disclosure sentence: LGPD/GDPR have no override route yet (task
	// PRIVACY-CROSSWALK's own explicit boundary), so a privacy block's own controls are never Curated.
	PrivacyArticlesAffirmed, PrivacyArticlesConditional, PrivacyProvenanceFormat string
	// PrivacyLawLGPD and PrivacyLawGDPR are the law phrase PrivacyArticlesAffirmed/Conditional's own
	// %[1]s substitutes, already carrying whatever connector this locale's grammar needs (pt-BR: "da
	// LGPD"/"do GDPR"; en: plain "LGPD"/"GDPR", no connector needed) -- never resolved by the
	// sentence template itself, so a locale with different grammar than pt-BR's own gendered
	// prepositions could still be added without touching either format string.
	PrivacyLawLGPD, PrivacyLawGDPR string
	// MitreCWENotice is the attribution the delivered report carries whenever it reproduces CWE titles
	// (task REPORT-CARRIES-ITS-MITRE-NOTICE). Four things, because MITRE's own terms of use ask for
	// them: where the titles come from, which release, MITRE's own copyright designation, and the
	// trademark. No year range in the designation -- the notice already names the version, which is
	// what fixes the release, and a range is one more thing that ages by itself.
	//
	// One %s: the CWE release those titles were taken from,
	// which mitreNotice fills from cweCatalogueVersion -- never written into this string, so a
	// catalogue update changes one constant and both languages follow. Translated like every other
	// label here, since a notice in the other language in the middle of a delivered report reads as
	// carelessness.
	//
	// No URL in the text, deliberately: assertNoTaxonomyEnum (markdown_test.go, html_test.go) refuses
	// the lowercase storage enum "cwe" anywhere in a delivered document, and cwe.mitre.org carries it.
	// The guard is worth more than the link, and "Common Weakness Enumeration, by The MITRE
	// Corporation" is what a reader needs to find it.
	MitreCWENotice string
	// SectionPrivacyNotice titles the once-per-document privacy notice section (task
	// PRIVACY-CROSSWALK item 7): compliance.PrivacyReadingCaveat and
	// compliance.PrivacyCrosswalkLimitations, DPO-approved fixed pt-BR wording printed verbatim under
	// this heading regardless of Locale, exactly once, whenever Document.PrivacyNoticeActive is true.
	// Unlike every other Section* label, the two paragraphs under it are never translated -- only the
	// heading itself follows Locale, since the caveat text's own legal wording was homologated as-is.
	SectionPrivacyNotice string

	// SectionComplianceProvenance titles the once-per-document section naming which crosswalk release
	// produced the control mappings printed under the findings (task FINDING-BLOCK-READS-AS-ONE). The
	// line itself is NISTProvenanceFormat's or PrivacyProvenanceFormat's own output, unchanged; this
	// is only the heading it now sits under, since it stopped being repeated inside every finding.
	SectionComplianceProvenance string

	Class map[domain.FindingClass]string
	// ClassAbbr is the findings-matrix table's own Class column caption -- OBS/Vuln/BUG, reported
	// directly: the table's column is tight enough that the full word (Class, below) crowded the
	// row, but the finding-detail block right below it keeps the full word, so this is a second,
	// narrower catalogue rather than a mode the shared one switches on. Not locale-varying on
	// purpose: three short, already-terse codes read the same regardless of report language.
	ClassAbbr          map[domain.FindingClass]string
	Severity           map[domain.Severity]string
	VerificationStatus map[domain.VerificationStatus]string
	Disposition        map[domain.Disposition]string
	CoverageStatus     map[domain.CoverageStatus]string
}

// reportDefaultLocale is this catalogue's own default and fallback, matching the interface
// catalogue's default (docs/prd.md section 16, "idioma padrão inglês") -- the two happen to agree,
// not because one derives from the other.
const reportDefaultLocale = "en"

// reportCatalogues holds every locale this package ships a full Labels value for. Unlike the
// interface catalogue (internal/i18n), a report locale is never partially translated from a
// versioned JSON file a translator PRs in: docs/prd.md section 16 draws that "arquivo versionado,
// PR de tradução" requirement around the interface catalogue specifically, and every key here is a
// compiled Go value this package's own tests already prove complete for every locale in this map.
var reportCatalogues = map[string]Labels{
	reportDefaultLocale: enLabels,
	"pt-BR":             ptBRLabels,
}

// ResolveLabels returns locale's own Labels, falling back to English (reportDefaultLocale) for any
// locale this package does not ship a full catalogue for -- the same "chave ausente cai para o
// inglês" fallback docs/prd.md section 16 states for the interface catalogue, applied here at the
// whole-catalogue level since a report locale is never partially translated.
func ResolveLabels(locale string) Labels {
	if l, ok := reportCatalogues[locale]; ok {
		return l
	}
	return enLabels
}

var enLabels = Labels{
	SectionEngagement:       "Engagement",
	SubsectionAssets:        "Assets",
	SectionScope:            "Scope",
	SectionMethodology:      "Methodology",
	SectionConfidentiality:  "Confidentiality",
	SectionScopeLimitations: "Scope limitations",
	SummaryTitle:            "Retest summary",
	SummaryPurpose: "This document states that the security test described below took place and how " +
		"it ended. It carries no finding titles, descriptions, evidence or recommendations.",
	SummaryRetestedOn: "The verification states below reflect the retest performed on %s.",
	SummaryNoRetest: "No retest has been recorded for this engagement: the verification states below " +
		"reflect the initial test.",
	SummaryReferenceTitle: "Full report referenced",
	SummaryReferenceNone: "No full report had been released for this engagement when this summary was " +
		"generated, so there is none to reference.",
	SummaryReferenceHashNote: "The hash above is of the document PEART generated. A copy signed afterwards " +
		"is a different file and carries its own hash.",
	ColumnProfile:          "Profile",
	ColumnLocale:           "Language",
	ColumnFormat:           "Format",
	ColumnGeneratedAt:      "Generated at",
	ColumnHash:             "Hash (SHA-256)",
	SectionTestType:        "Test type",
	SectionObjective:       "Objective",
	SectionLegalAspects:    "Legal aspects",
	SectionContactInfo:     "Contact information",
	SectionVersionHistory:  "Version history",
	ReleaseIdentifierLabel: "Release identifier",
	EvidenceUnavailable:    "Evidence %s is unavailable: its stored file could not be found.",
	SectionFindingsMatrix:  "Findings matrix",
	SectionFindingsDetail:  "Findings",
	SectionCoverage:        "Coverage",
	SectionConclusion:      "Conclusion",

	ColumnVersionDate: "Date", ColumnVersionNumber: "Version", ColumnVersionAuthor: "Author", ColumnVersionNotes: "Changes",

	MitreCWENotice: "The CWE titles printed in the classification lines above are reproduced from the " +
		"Common Weakness Enumeration, version %s, by The MITRE Corporation. Copyright © The MITRE " +
		"Corporation. CWE is a trademark of The MITRE Corporation. Used with permission.",

	ScopeWindowSentence:        "Between %s and %s, security testing procedures were carried out under the scope described below.",
	FindingsSummarySentenceOne: "%d finding was identified, distributed across severities:",
	FindingsSummarySentence:    "%d findings were identified, distributed across severities:",

	MonthNames: [12]string{
		"January", "February", "March", "April", "May", "June",
		"July", "August", "September", "October", "November", "December",
	},
	DateSentenceFormat: "%[2]s %[1]d, %[3]d",

	ColumnStart: "Start", ColumnEnd: "End", ColumnTestWindow: "Test window", ColumnSourceIPs: "Source IPs",

	ColumnID: "ID", ColumnAsset: "Asset", ColumnTitle: "Title",
	ColumnClass: "Class", ColumnSeverity: "Severity", ColumnVerification: "Verification",
	ColumnCount:            "Findings",
	ColumnSeverityAdjusted: "Severity Adjusted",

	ColumnCategory: "Category", ColumnTestCase: "Test case", ColumnStatus: "Status",
	ColumnReason: "Reason", ColumnStatusCounts: "Status counts",

	HeadingExecutiveSummary: "Executive summary", HeadingTechnicalDescription: "Technical description",
	HeadingRecommendation: "Recommendation", HeadingRisk: "Risks", HeadingSeverityAdjustment: "Severity adjustment",
	HeadingReferencesNote: "References", HeadingEvidence: "Evidence",
	HeadingDefenseNote: "Defense note", HeadingImpactDeepening: "Impact deepening", HeadingChainNote: "Chain note",

	RemediationDuePrefix: "Remediation due", DispositionPrefix: "Disposition",
	ClassificationPrefix: "Classification",
	NoFindings:           "No relevant findings.",

	NISTControlsAffirmed:    "Related NIST 800-53 controls: %s.",
	NISTControlsConditional: "Conditionally related to %[1]s (%[2]s).",
	NISTProvenanceFormat:    "NIST 800-53 rev%[1]s, PEART crosswalk v%[2]s, CWE %[3]s",
	NISTControlsCurated:     "This mapping was reviewed and curated by a specialist.",

	PrivacyArticlesAffirmed:    "Potential nexus with %[2]s under %[1]s.",
	PrivacyArticlesConditional: "Conditional nexus with %[2]s under %[1]s (%[3]s).",
	PrivacyProvenanceFormat:    "%[1]s, PEART crosswalk v%[2]s, CWE %[3]s",
	PrivacyLawLGPD:             "LGPD", PrivacyLawGDPR: "GDPR",
	SectionPrivacyNotice:        "Privacy compliance notice",
	SectionComplianceProvenance: "Provenance of the compliance mappings",

	Class: map[domain.FindingClass]string{
		domain.FindingClassVulnerability: "Vulnerability",
		domain.FindingClassObservation:   "Observation",
		domain.FindingClassDefect:        "Defect",
	},
	ClassAbbr: map[domain.FindingClass]string{
		domain.FindingClassVulnerability: "Vuln",
		domain.FindingClassObservation:   "OBS",
		domain.FindingClassDefect:        "BUG",
	},
	Severity: map[domain.Severity]string{
		domain.SeverityCritical: "Critical", domain.SeverityHigh: "High", domain.SeverityMedium: "Medium",
		domain.SeverityLow: "Low", domain.SeverityInfo: "Info",
	},
	VerificationStatus: map[domain.VerificationStatus]string{
		domain.VerificationOpen: "Open", domain.VerificationPartiallyFixed: "Partially fixed",
		domain.VerificationFixed: "Fixed", domain.VerificationReopened: "Reopened",
	},
	Disposition: map[domain.Disposition]string{
		domain.DispositionNone: "None", domain.DispositionRiskAccepted: "Risk accepted",
		domain.DispositionFalsePositive: "False positive", domain.DispositionOutOfScope: "Out of scope",
	},
	CoverageStatus: map[domain.CoverageStatus]string{
		domain.CoverageTestedNoFinding: "Tested, no finding", domain.CoverageTestedWithFinding: "Tested, with finding",
		domain.CoverageNotTested: "Not tested", domain.CoverageNotApplicable: "Not applicable",
	},
}

var ptBRLabels = Labels{
	SectionEngagement:       "Engajamento",
	SubsectionAssets:        "Ativos",
	SectionScope:            "Escopo",
	SectionMethodology:      "Metodologia",
	SectionConfidentiality:  "Confidencialidade",
	SectionScopeLimitations: "Limitações do escopo",
	SummaryTitle:            "Resumo de reteste",
	SummaryPurpose: "Este documento declara que o teste de segurança descrito abaixo aconteceu e como " +
		"terminou. Ele não contém título, descrição, evidência nem recomendação de achado.",
	SummaryRetestedOn: "Os estados de verificação abaixo refletem o reteste realizado em %s.",
	SummaryNoRetest: "Nenhum reteste foi registrado neste engajamento: os estados de verificação abaixo " +
		"refletem o teste inicial.",
	SummaryReferenceTitle: "Relatório completo referenciado",
	SummaryReferenceNone: "Não havia relatório completo liberado neste engajamento quando este resumo foi " +
		"gerado, portanto não há o que referenciar.",
	SummaryReferenceHashNote: "O hash acima é o do documento gerado pelo PEART. Uma cópia assinada depois é " +
		"outro arquivo e tem hash próprio.",
	ColumnProfile:          "Perfil",
	ColumnLocale:           "Idioma",
	ColumnFormat:           "Formato",
	ColumnGeneratedAt:      "Gerado em",
	ColumnHash:             "Hash (SHA-256)",
	SectionTestType:        "Tipo de teste",
	SectionObjective:       "Objetivo",
	SectionLegalAspects:    "Aspectos legais",
	SectionContactInfo:     "Informações de contato",
	SectionVersionHistory:  "Controle de versões",
	ReleaseIdentifierLabel: "Identificador de liberação",
	EvidenceUnavailable:    "Evidência %s indisponível: o arquivo armazenado não foi encontrado.",
	SectionFindingsMatrix:  "Matriz de achados",
	SectionFindingsDetail:  "Achados",
	SectionCoverage:        "Cobertura",
	SectionConclusion:      "Conclusão",

	ColumnVersionDate: "Data", ColumnVersionNumber: "Versão", ColumnVersionAuthor: "Autor", ColumnVersionNotes: "Alterações",

	MitreCWENotice: "Os títulos de CWE impressos nas linhas de classificação acima são reproduzidos da " +
		"Common Weakness Enumeration, versão %s, da The MITRE Corporation. Copyright © The MITRE " +
		"Corporation. CWE é marca registrada da The MITRE Corporation. Usado com permissão.",

	ScopeWindowSentence:        "Entre os dias %s e %s, foram executados os procedimentos de teste de segurança descritos no escopo abaixo.",
	FindingsSummarySentenceOne: "Foi identificado %d achado, distribuído entre as severidades:",
	FindingsSummarySentence:    "Foram identificados %d achados, distribuídos entre as severidades:",

	MonthNames: [12]string{
		"janeiro", "fevereiro", "março", "abril", "maio", "junho",
		"julho", "agosto", "setembro", "outubro", "novembro", "dezembro",
	},
	DateSentenceFormat: "%02[1]d de %[2]s de %[3]d",

	ColumnStart: "Início", ColumnEnd: "Fim", ColumnTestWindow: "Janela de teste", ColumnSourceIPs: "IPs de origem",

	ColumnID: "ID", ColumnAsset: "Ativo", ColumnTitle: "Título",
	ColumnClass: "Classe", ColumnSeverity: "Severidade", ColumnVerification: "Verificação",
	ColumnCount:            "Achados",
	ColumnSeverityAdjusted: "Severidade Ajustada",

	ColumnCategory: "Categoria", ColumnTestCase: "Caso de teste", ColumnStatus: "Status",
	ColumnReason: "Motivo", ColumnStatusCounts: "Contagem por status",

	HeadingExecutiveSummary: "Resumo executivo", HeadingTechnicalDescription: "Descrição técnica",
	HeadingRecommendation: "Recomendação", HeadingRisk: "Riscos", HeadingSeverityAdjustment: "Ajuste de severidade",
	HeadingReferencesNote: "Referências", HeadingEvidence: "Evidência",
	HeadingDefenseNote: "Nota de defesa", HeadingImpactDeepening: "Aprofundamento de impacto",
	HeadingChainNote: "Nota de encadeamento",

	RemediationDuePrefix: "Prazo de remediação", DispositionPrefix: "Disposição",
	ClassificationPrefix: "Classificação",
	NoFindings:           "Nenhum achado relevante.",

	NISTControlsAffirmed:    "Controles NIST 800-53 relacionados: %s.",
	NISTControlsConditional: "Relacionado condicionalmente a %[1]s (%[2]s).",
	NISTProvenanceFormat:    "NIST 800-53 rev%[1]s, crosswalk PEART v%[2]s, CWE %[3]s",
	NISTControlsCurated:     "Este mapeamento foi revisado e curado por um especialista.",

	PrivacyArticlesAffirmed:    "Nexo potencial com %[2]s %[1]s.",
	PrivacyArticlesConditional: "Nexo condicional com %[2]s %[1]s (%[3]s).",
	PrivacyProvenanceFormat:    "%[1]s, crosswalk PEART v%[2]s, CWE %[3]s",
	PrivacyLawLGPD:             "da LGPD", PrivacyLawGDPR: "do GDPR",
	SectionPrivacyNotice:        "Aviso de conformidade de privacidade",
	SectionComplianceProvenance: "Procedência dos mapeamentos de conformidade",

	Class: map[domain.FindingClass]string{
		domain.FindingClassVulnerability: "Vulnerabilidade",
		domain.FindingClassObservation:   "Observação",
		domain.FindingClassDefect:        "Defeito",
	},
	ClassAbbr: map[domain.FindingClass]string{
		domain.FindingClassVulnerability: "Vuln",
		domain.FindingClassObservation:   "OBS",
		domain.FindingClassDefect:        "BUG",
	},
	Severity: map[domain.Severity]string{
		domain.SeverityCritical: "Crítica", domain.SeverityHigh: "Alta", domain.SeverityMedium: "Média",
		domain.SeverityLow: "Baixa", domain.SeverityInfo: "Informativa",
	},
	VerificationStatus: map[domain.VerificationStatus]string{
		domain.VerificationOpen: "Aberto", domain.VerificationPartiallyFixed: "Parcialmente corrigido",
		domain.VerificationFixed: "Corrigido", domain.VerificationReopened: "Reaberto",
	},
	Disposition: map[domain.Disposition]string{
		domain.DispositionNone: "Nenhuma", domain.DispositionRiskAccepted: "Risco aceito",
		domain.DispositionFalsePositive: "Falso positivo", domain.DispositionOutOfScope: "Fora de escopo",
	},
	CoverageStatus: map[domain.CoverageStatus]string{
		domain.CoverageTestedNoFinding: "Testado, sem achado", domain.CoverageTestedWithFinding: "Testado, com achado",
		domain.CoverageNotTested: "Não testado", domain.CoverageNotApplicable: "Não aplicável",
	},
}

// FormatDate renders t the way this locale's report prose expects a bare calendar date to read
// inside a sentence, e.g. "01 de julho de 2026" (pt-BR) or "July 1, 2026" (en).
func (l Labels) FormatDate(t time.Time) string {
	return fmt.Sprintf(l.DateSentenceFormat, t.Day(), l.MonthNames[t.Month()-1], t.Year())
}

// ClassLabel returns c's caption in l, or c itself when l.Class has no entry for it -- the same
// fallback web/js/labels.js's own severityLabels() ?? pattern uses, so an enum value this
// catalogue has not caught up with still renders as something, never a blank cell.
func (l Labels) ClassLabel(c string) string {
	if v, ok := l.Class[domain.FindingClass(c)]; ok {
		return v
	}
	return c
}

// ClassAbbrLabel is ClassLabel's own short form, for the findings-matrix table's Class column
// specifically -- every other place a finding's class appears (the detail block) still uses
// ClassLabel's full word. Falls back to ClassLabel itself for an enum value ClassAbbr has not
// caught up with, the same "never a blank cell" reasoning ClassLabel's own fallback follows.
func (l Labels) ClassAbbrLabel(c string) string {
	if v, ok := l.ClassAbbr[domain.FindingClass(c)]; ok {
		return v
	}
	return l.ClassLabel(c)
}

// SeverityLabel returns s's caption in l, or s itself when unmapped.
func (l Labels) SeverityLabel(s string) string {
	if v, ok := l.Severity[domain.Severity(s)]; ok {
		return v
	}
	return s
}

// VerificationLabel returns v's caption in l, or v itself when unmapped.
func (l Labels) VerificationLabel(v string) string {
	if lbl, ok := l.VerificationStatus[domain.VerificationStatus(v)]; ok {
		return lbl
	}
	return v
}

// DispositionLabel returns d's caption in l, or d itself when unmapped. domain.DispositionNone's
// own caption ("None" / "Nenhuma") is a real translation, not a special case: a writer that only
// calls this when Disposition != "" (html.go and markdown.go both do, matching FindingDetail's own
// convention that DispositionNone renders as no line at all) never reaches it.
func (l Labels) DispositionLabel(d string) string {
	if v, ok := l.Disposition[domain.Disposition(d)]; ok {
		return v
	}
	return d
}

// CoverageStatusLabel returns s's caption in l, or s itself when unmapped.
func (l Labels) CoverageStatusLabel(s string) string {
	if v, ok := l.CoverageStatus[domain.CoverageStatus(s)]; ok {
		return v
	}
	return s
}
