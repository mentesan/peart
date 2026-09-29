// SPDX-License-Identifier: AGPL-3.0-only

package compliance

import "sort"

// DerivedNexus is one privacy nexus DerivePrivacyNexuses resolved for a finding's own set of CWEs --
// PrivacyCrosswalk's own equivalent of DerivedControl, law-agnostic (LGPD and GDPR both start from
// the same derived nexuses; ResolveArticles is what turns one into a law-specific article).
// Confidence and Justification name the strongest link found among every CWE that named this nexus
// (see strongerPrivacyLink for what "strongest" means when two CWEs disagree); Condition is set only
// when Confidence is "conditional". Properties is the union of every contributing link's own
// properties for this nexus, sorted and de-duplicated -- meaningful only when Nexus is NexusIncident,
// always empty otherwise, since no other nexus's own schema carries properties.
type DerivedNexus struct {
	Nexus         string
	Confidence    string
	Condition     string
	Justification string
	Properties    []string
}

// DerivePrivacyNexuses returns the union of privacy nexuses crosswalk maps for cwes: one
// DerivedNexus per distinct nexus id, sorted for a deterministic report, never duplicated even when
// two different CWEs both name it. A CWE the crosswalk has no entry for contributes nothing -- the
// honest-blank coverage this package's own doc comment names, not an error and not a guess. cwes may
// repeat or arrive in any order; the result never depends on either.
//
// When two of the finding's own CWEs both name the same nexus through different links, the STRONGER
// one's Confidence/Condition/Justification wins (high beats conditional, see strongerPrivacyLink),
// the same reasoning DeriveNISTControls already applies to a control two CWEs both name. Properties
// is the one field that does not follow "strongest wins": every contributing link's own properties
// for that nexus are unioned, never replaced, since two links naming NexusIncident with different CIA
// properties are both true at once, not competing claims about the same fact.
func DerivePrivacyNexuses(crosswalk PrivacyCrosswalk, cwes []string) []DerivedNexus {
	wanted := make(map[string]bool, len(cwes))
	for _, c := range cwes {
		wanted[c] = true
	}

	type accum struct {
		link       PrivacyLink
		properties map[string]bool
	}
	byNexus := make(map[string]*accum)
	for _, link := range crosswalk.Mappings {
		if !wanted[link.CWE] {
			continue
		}
		for _, ref := range link.Nexuses {
			existing, ok := byNexus[ref.Nexus]
			if !ok {
				existing = &accum{link: link, properties: make(map[string]bool)}
				byNexus[ref.Nexus] = existing
			} else if strongerPrivacyLink(link, existing.link) {
				existing.link = link
			}
			for _, p := range ref.Properties {
				existing.properties[p] = true
			}
		}
	}

	out := make([]DerivedNexus, 0, len(byNexus))
	for nexus, acc := range byNexus {
		var props []string
		for p := range acc.properties {
			props = append(props, p)
		}
		sort.Strings(props)
		out = append(out, DerivedNexus{
			Nexus: nexus, Confidence: acc.link.Confidence, Condition: acc.link.Condition,
			Justification: acc.link.Justification, Properties: props,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Nexus < out[j].Nexus })
	return out
}

// strongerPrivacyLink reports whether a should replace b as the link a nexus's own wording is built
// from: confidence decides (high beats conditional) -- the same first tie-break DeriveNISTControls'
// own strongerLink applies, minus the relation tie-break NISTLink has and PrivacyLink does not.
func strongerPrivacyLink(a, b PrivacyLink) bool {
	return a.Confidence != b.Confidence && a.Confidence == "high"
}

// DerivedArticle is one law article DerivePrivacyNexuses's own output resolves to for one framework
// (FrameworkLGPD or FrameworkGDPR), via ResolveArticles. Framework and Nexus name where Article came
// from; Confidence, Condition and Justification are copied through unchanged from the DerivedNexus
// that produced it -- an article is only ever as reliable as the nexus behind it. Properties survives
// too, for a future report to cite which CIA aspect an INCIDENT-derived article concerns.
type DerivedArticle struct {
	Framework     string
	Nexus         string
	Article       string
	Confidence    string
	Condition     string
	Justification string
	Properties    []string
}

// ResolveArticles turns nexuses (DerivePrivacyNexuses' own output) into framework's own law-specific
// articles, via table (Artefato A, LoadNexusArticleTable). framework must be FrameworkLGPD or
// FrameworkGDPR; any other value resolves nothing, the same silent-empty shape a CWE outside the
// crosswalk already gets from DerivePrivacyNexuses, since a caller passing a third value is a
// programming error this package has no framework of its own to blame it on. A nexus table has no
// row for (which integrity tests forbid, but this function does not itself trust that) likewise
// resolves nothing for that nexus rather than panicking.
func ResolveArticles(framework string, table NexusArticleTable, nexuses []DerivedNexus) []DerivedArticle {
	articleFor := make(map[string]string, len(table.Rows))
	for _, row := range table.Rows {
		switch framework {
		case FrameworkLGPD:
			articleFor[row.Nexus] = row.LGPDArticle
		case FrameworkGDPR:
			articleFor[row.Nexus] = row.GDPRArticle
		}
	}

	out := make([]DerivedArticle, 0, len(nexuses))
	for _, n := range nexuses {
		article, ok := articleFor[n.Nexus]
		if !ok || article == "" {
			continue
		}
		out = append(out, DerivedArticle{
			Framework: framework, Nexus: n.Nexus, Article: article,
			Confidence: n.Confidence, Condition: n.Condition, Justification: n.Justification,
			Properties: n.Properties,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Nexus < out[j].Nexus })
	return out
}
