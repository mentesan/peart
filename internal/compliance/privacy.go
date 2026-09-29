// SPDX-License-Identifier: AGPL-3.0-only

package compliance

import (
	"fmt"

	"github.com/mentesan/peart/catalogs"
	"gopkg.in/yaml.v3"
)

// privacyCrosswalkFile is the embedded CWE -> LGPD/GDPR privacy-nexus crosswalk's own file name
// under catalogs/crosswalks/ (task COMPLIANCE-LGPD-GDPR-CROSSWALK, mirroring nistCrosswalkFile).
const privacyCrosswalkFile = "cwe-lgpd-gdpr-nexus-1.0.yaml"

// nexusArticleFile is the embedded nexus -> article table's own file name under
// catalogs/crosswalks/, PrivacyCrosswalk's own sibling: it never changes with the CWE crosswalk's
// own edits, so it is versioned and loaded separately (Artefato A vs. Artefato B in the ticket's own
// words).
const nexusArticleFile = "lgpd-gdpr-nexus-articles-1.0.yaml"

// FrameworkLGPD and FrameworkGDPR are the framework identifiers this codebase writes wherever a
// compliance control needs to be tagged by which framework it belongs to -- the same role
// FrameworkNIST80053 plays for Override.Framework, ComposedControl.Framework and
// compliance_control_override.framework. Both derive from the same PrivacyCrosswalk (one CWE ->
// nexus relation, law-agnostic); only the nexus -> article resolution differs per law.
const (
	FrameworkLGPD = "LGPD"
	FrameworkGDPR = "GDPR"
)

// LawLGPD and LawGDPR are the citable law references PrivacyProvenance's own LawReference axis
// carries -- fixed here, in code, rather than duplicated in every caller, so a future correction
// (e.g. a GDPR amendment) has exactly one place to change.
const (
	LawLGPD = "Lei 13.709/2018"
	LawGDPR = "Regulamento (UE) 2016/679"
)

// Privacy nexus identifiers: the closed set every PrivacyLink.Nexuses entry and every
// NexusArticleRow.Nexus draws from. SEC, CONF, MIN and STOR name a data-protection concern a
// technical weakness can plausibly touch (security, confidentiality, minimization, storage
// limitation); NexusIncident is the one nexus that also carries IncidentProperties, naming which
// CIA property of a personal-data incident the weakness concerns.
//
// Four "posture" dimensions the ticket's own DPO review named -- ERASURE, RECORDS, INTL-TRANSFER,
// PRIVACY-BY-DESIGN -- are deliberately absent: they describe an installation's own practice, never
// derivable from a finding's CWE, and belong to the DPO's own handbook page instead.
const (
	NexusSEC      = "SEC"
	NexusCONF     = "CONF"
	NexusMIN      = "MIN"
	NexusSTOR     = "STOR"
	NexusIncident = "INCIDENT"
)

// Incident properties: the closed set NexusIncident's own Properties draws from, the CIA triad
// spelled out for the one nexus that needs to say which of the three a personal-data incident
// concerns (a future report renders this alongside the incident-notification article, LGPD Art. 48
// / GDPR Arts. 33-34).
const (
	IncidentConfidentiality = "confidentiality"
	IncidentIntegrity       = "integrity"
	IncidentAvailability    = "availability"
)

// PrivacyNexusRef is one nexus a PrivacyLink names. Properties is set only when Nexus is
// NexusIncident -- the one nexus with its own sub-structure, matching
// cwe-lgpd-gdpr-nexus-1.0.yaml's own per-link schema.
type PrivacyNexusRef struct {
	Nexus      string   `yaml:"nexus"`
	Properties []string `yaml:"properties,omitempty"`
}

// PrivacyLink is one entry of PrivacyCrosswalk.Mappings: one CWE related to one or more privacy
// nexuses -- a potential regulatory connection, never a certification (this package's own doc
// comment, and cwe-lgpd-gdpr-nexus-1.0.yaml's own header). Confidence is "high" or "conditional";
// Condition is set only when Confidence is "conditional", the same rule NISTLink follows. Unlike
// NISTLink, there is no Relation: a nexus is a potential connection a report must hedge, never a
// control that "mitigates" or "supports" the weakness the way a NIST control does.
type PrivacyLink struct {
	CWE           string            `yaml:"cwe"`
	Nexuses       []PrivacyNexusRef `yaml:"nexos"`
	Confidence    string            `yaml:"confidence"`
	Condition     string            `yaml:"condition,omitempty"`
	Justification string            `yaml:"justification"`
}

// PrivacyCrosswalk is the parsed CWE -> LGPD/GDPR privacy-nexus crosswalk, law-agnostic: the same
// Mappings feed both LGPD's and GDPR's own derivation, since a nexus (not an article) is what a CWE
// actually relates to; ResolveArticles is what turns a derived nexus into a law-specific article.
// Version is this crosswalk's own citable version; CWEVersion names which MITRE CWE version
// Mappings' own cwe ids were checked against -- the same two of NISTCrosswalk's three axes that
// depend on this file (the third, the law itself with its own citation date, is
// PrivacyProvenance's own LawReference, fixed by LawLGPD/LawGDPR instead, since it has nothing to
// do with this crosswalk's own CWE content).
type PrivacyCrosswalk struct {
	Version    string        `yaml:"version"`
	CWEVersion string        `yaml:"cwe_version"`
	Mappings   []PrivacyLink `yaml:"mappings"`
}

// LoadPrivacyCrosswalk parses the embedded CWE -> LGPD/GDPR privacy-nexus crosswalk. Mirrors
// LoadNISTCrosswalk's own split: parse and a non-empty check here, deeper validation (every CWE and
// nexus well-formed, every conditional link carries a condition, every CWE the technique catalogue
// uses is either mapped or named as a deliberate blank, and CWE-set parity with the NIST crosswalk)
// belongs to privacy_test.go, run once against known, checked-in content.
func LoadPrivacyCrosswalk() (PrivacyCrosswalk, error) {
	data, err := catalogs.CrosswalksFS.ReadFile("crosswalks/" + privacyCrosswalkFile)
	if err != nil {
		return PrivacyCrosswalk{}, fmt.Errorf("compliance: read %s: %w", privacyCrosswalkFile, err)
	}
	var cw PrivacyCrosswalk
	if err := yaml.Unmarshal(data, &cw); err != nil {
		return PrivacyCrosswalk{}, fmt.Errorf("compliance: parse %s: %w", privacyCrosswalkFile, err)
	}
	if len(cw.Mappings) == 0 {
		return PrivacyCrosswalk{}, fmt.Errorf("compliance: %s has no mappings", privacyCrosswalkFile)
	}
	return cw, nil
}

// NexusArticleRow is one row of NexusArticleTable: one nexus, resolved to its own LGPD and GDPR
// article citation.
type NexusArticleRow struct {
	Nexus       string `yaml:"nexus"`
	LGPDArticle string `yaml:"lgpd_article"`
	GDPRArticle string `yaml:"gdpr_article"`
}

// NexusArticleTable is the parsed nexus -> article table (Artefato A): the DPO-reviewed, fixed
// mapping from a nexus id to the LGPD and GDPR article it potentially relates to. Versioned
// separately from PrivacyCrosswalk (Version here, not shared with the crosswalk's own Version)
// because the two evolve on independent schedules: a new CWE link never changes an article
// citation, and a law amendment never changes which CWEs relate to which nexus.
type NexusArticleTable struct {
	Version string            `yaml:"version"`
	LGPDLaw string            `yaml:"lgpd_law"`
	GDPRLaw string            `yaml:"gdpr_law"`
	Rows    []NexusArticleRow `yaml:"nexus_articles"`
}

// LoadNexusArticleTable parses the embedded nexus -> article table. Mirrors LoadPrivacyCrosswalk's
// own split: parse and a non-empty check here, deeper validation belongs to privacy_test.go.
func LoadNexusArticleTable() (NexusArticleTable, error) {
	data, err := catalogs.CrosswalksFS.ReadFile("crosswalks/" + nexusArticleFile)
	if err != nil {
		return NexusArticleTable{}, fmt.Errorf("compliance: read %s: %w", nexusArticleFile, err)
	}
	var t NexusArticleTable
	if err := yaml.Unmarshal(data, &t); err != nil {
		return NexusArticleTable{}, fmt.Errorf("compliance: parse %s: %w", nexusArticleFile, err)
	}
	if len(t.Rows) == 0 {
		return NexusArticleTable{}, fmt.Errorf("compliance: %s has no rows", nexusArticleFile)
	}
	return t, nil
}

// PrivacyProvenance is the three citable axes a report's own LGPD or GDPR provenance line would
// cite, the privacy pair's own equivalent of NISTCrosswalkVersion/NISTRevision/NISTCWEVersion in
// internal/report's own model.go: CrosswalkVersion is PrivacyCrosswalk.Version, the mapping's own
// citable revision; LawReference is the law itself, cited with its own enactment/adoption
// identifier (LawLGPD or LawGDPR); CWEVersion is PrivacyCrosswalk.CWEVersion, which MITRE CWE
// release the crosswalk's own cwe ids were checked against. Not wired into any report writer yet
// (task COMPLIANCE-LGPD-GDPR-CROSSWALK is deliberately silent in report/UI); the next ticket, which
// adds engagement-level framework selection, is what composes this into a printed line.
type PrivacyProvenance struct {
	CrosswalkVersion string
	LawReference     string
	CWEVersion       string
}

// LGPDProvenance returns crosswalk's own three provenance axes for LGPD.
func LGPDProvenance(crosswalk PrivacyCrosswalk) PrivacyProvenance {
	return PrivacyProvenance{CrosswalkVersion: crosswalk.Version, LawReference: LawLGPD, CWEVersion: crosswalk.CWEVersion}
}

// GDPRProvenance returns crosswalk's own three provenance axes for GDPR.
func GDPRProvenance(crosswalk PrivacyCrosswalk) PrivacyProvenance {
	return PrivacyProvenance{CrosswalkVersion: crosswalk.Version, LawReference: LawGDPR, CWEVersion: crosswalk.CWEVersion}
}

// PrivacyReadingCaveat is the disclaimer a report must print once, verbatim, wherever it shows a
// derived LGPD or GDPR nexus (task COMPLIANCE-LGPD-GDPR-CROSSWALK item 5, DPO-approved wording).
// Not wired into any report writer yet -- LGPD/GDPR are not displayed until the next ticket adds
// engagement-level framework selection (this ticket's own explicit boundary) -- kept here, ready,
// so that ticket only has to cite it, not compose it.
const PrivacyReadingCaveat = "As associações representam efeitos plausíveis da exploração de uma fraqueza. " +
	"Não demonstram que houve exploração, que dados pessoais estavam envolvidos, que ocorreu violação " +
	"normativa, nem que existe dever de comunicação. A incidência concreta depende do contexto do " +
	"tratamento, dos dados afetados, das salvaguardas existentes e da avaliação jurídica e de risco. A " +
	"comunicação de incidente (LGPD Art. 48, GDPR Arts. 33–34, Resolução CD/ANPD nº 15/2024) é avaliada " +
	"somente após a confirmação do incidente e a análise de risco; nenhuma marca determina comunicação " +
	"obrigatória."

// PrivacyCrosswalkLimitations is the scope disclaimer a report must print once, verbatim, alongside
// PrivacyReadingCaveat wherever a derived LGPD or GDPR nexus is shown (task
// COMPLIANCE-LGPD-GDPR-CROSSWALK item 5, DPO-approved wording). Same not-wired-yet status as
// PrivacyReadingCaveat.
const PrivacyCrosswalkLimitations = "Este crosswalk relaciona fraquezas técnicas (CWE) a possíveis " +
	"consequências regulatórias de privacidade. Ele não substitui a classificação jurídica do incidente, " +
	"a avaliação de risco, a análise de impacto à proteção de dados (DPIA/RIPD), a determinação de " +
	"controlador, operador ou corresponsáveis, nem a análise de obrigação de comunicação a titulares ou " +
	"autoridades. A presença de uma associação indica apenas plausibilidade técnica de impacto, não " +
	"materialidade regulatória."
