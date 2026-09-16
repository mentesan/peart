package store

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/mentesan/peart/internal/domain"
)

// inheritedTechniqueMappings returns the technique_mapping rows of every technique linked to
// findingID, in the order the finding's own links carry (finding_technique.position) and, within one
// technique, the same framework/code order listTechniqueMappings uses. The order is fixed rather
// than left to the query planner because this feeds a snapshot whose content hash must not move
// between two publishes of unchanged content -- domain.FindingSnapshot.Canonical sorts mappings
// before encoding, so the hash does not actually depend on this, but a caller reading the slice
// directly would otherwise see a different order run to run for no reason.
func inheritedTechniqueMappings(ctx context.Context, q querier, findingID string) (
	mappings []TechniqueMapping, err error,
) {
	rows, err := q.QueryContext(ctx, `
		SELECT tm.id, tm.framework, tm.code, coalesce(tm.version, ''), coalesce(tm.title, '')
		FROM finding_technique ft
		JOIN technique_mapping tm ON tm.technique_id = ft.technique_id
		WHERE ft.finding_id = ?
		ORDER BY ft.position, tm.framework, tm.code`, findingID)
	if err != nil {
		return nil, fmt.Errorf("list inherited mappings of finding %s: %w", findingID, err)
	}
	defer func() {
		err = errors.Join(err, rows.Close())
	}()

	for rows.Next() {
		var m TechniqueMapping
		if err := rows.Scan(&m.ID, &m.Framework, &m.Code, &m.Version, &m.Title); err != nil {
			return nil, fmt.Errorf("scan inherited mapping of finding %s: %w", findingID, err)
		}
		mappings = append(mappings, m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list inherited mappings of finding %s: %w", findingID, err)
	}
	return mappings, nil
}

// normalizeTechniqueMapping converts one technique_mapping into the vocabulary a finding's own
// mappings speak. The two tables were designed apart and do not agree: technique_mapping carries a
// Framework of "CWE", "ASVS", "WSTG" or "APISEC", while finding_mapping carries a Taxonomy the API
// restricts to cwe, owasp, capec or other (httpapi's own validMappingTaxonomies). Everything OWASP
// publishes -- the three checklists among those frameworks -- lands under "owasp", and the framework
// name moves into the code, which is the only place left that can still say which checklist a bare
// "V1.2.1" came from.
//
// The prefix is added only when the code does not already carry it, compared without case, so
// "WSTG-INPV-02" is left alone while "V1.2.1" becomes "ASVS V1.2.1". That is the whole heuristic;
// there is deliberately no attempt to recognise other shapes a code might take.
func normalizeTechniqueMapping(m TechniqueMapping, titles mappingTitleIndex) domain.FindingMapping {
	if m.Framework == "CWE" {
		return domain.FindingMapping{Taxonomy: "cwe", Code: m.Code, Label: mappingLabel(m, titles, m.Code)}
	}
	code := m.Code
	if !strings.HasPrefix(strings.ToUpper(code), strings.ToUpper(m.Framework)) {
		code = m.Framework + " " + code
	}
	return domain.FindingMapping{Taxonomy: "owasp", Code: code, Label: mappingLabel(m, titles, code)}
}

// mappingLabel resolves the human-readable half of a normalized mapping: the bundled catalogue's
// own title first, since that is what the editor's mappings card already shows on screen and the
// report should not disagree with it, then whatever title the row itself stored, and normalizedCode
// as the last resort so a mapping is never printed with an empty label.
//
// This is deliberately not resolveMappingTitle (technique_read.go): that one answers the read path's
// DisplayTitle and falls straight from a catalogue miss to the code, dropping a stored title that
// exists. Here the stored title is the better answer, so the order of the fallbacks differs, and the
// last resort is the code as the reader will see it rather than the bare one out of the row.
func mappingLabel(m TechniqueMapping, titles mappingTitleIndex, normalizedCode string) string {
	if byCode, ok := titles[m.Framework]; ok {
		if title, ok := byCode[m.Code]; ok && title != "" {
			return title
		}
	}
	if m.Title != "" {
		return m.Title
	}
	return normalizedCode
}

// unionFindingMappings is what publication freezes as a finding's classification: what the pentester
// curated on the finding itself, plus what every technique linked to it maps to, normalized into one
// vocabulary and deduplicated by (Taxonomy, Code).
//
// The two sets existed side by side and never met. technique_mapping is read live and is what the
// editor's "Mappings" card shows; finding_mapping is the finding's own, and it is the only one the
// snapshot ever carried -- so a finding created from a technique, which starts with none of its own,
// was published with no classification at all while the screen showed ASVS, WSTG and CWE.
//
// Curated wins a tie: the pentester wrote that label on purpose, and an inherited one carrying the
// same code should not overwrite their wording. Inherited entries are also deduplicated against each
// other, since two techniques on one finding commonly map to the same CWE.
//
// Nothing here sorts. domain.FindingSnapshot.Canonical already sorts by (Taxonomy, Code) before
// encoding, which is what keeps the content hash stable; sorting here as well would create a second
// place for that order to be decided, and therefore a second place for it to drift.
//
// A finding with nothing on either side gets nil, not an empty slice. Canonical encodes both as
// "mappings": null, so the content hash is the same either way -- but a revision read back out of
// the database decodes that null into nil, and an in-memory revision holding an empty slice would
// then not compare equal to the same revision re-read, which is what
// TestPublishNeverMutatesAnExistingRevision checks byte for byte.
func unionFindingMappings(
	curated []domain.FindingMapping, inherited []TechniqueMapping, titles mappingTitleIndex,
) []domain.FindingMapping {
	type key struct{ taxonomy, code string }

	var union []domain.FindingMapping
	seen := make(map[key]bool, len(curated)+len(inherited))

	for _, m := range curated {
		k := key{m.Taxonomy, m.Code}
		if seen[k] {
			continue
		}
		seen[k] = true
		union = append(union, m)
	}
	for _, m := range inherited {
		normalized := normalizeTechniqueMapping(m, titles)
		k := key{normalized.Taxonomy, normalized.Code}
		if seen[k] {
			continue
		}
		seen[k] = true
		union = append(union, normalized)
	}
	return union
}

// MappingOrigin says where one entry of a finding's classification came from, which is what the
// editor's card needs to badge a chip and what a later explicit-exclusion feature will need to know
// whether the entry can be removed at all.
type MappingOrigin string

const (
	// MappingOriginCurated is a mapping the pentester wrote on the finding itself.
	MappingOriginCurated MappingOrigin = "curated"
	// MappingOriginTechnique is a mapping inherited from a technique the finding links.
	MappingOriginTechnique MappingOrigin = "technique"
)

// FindingMappingEntry is one entry of the union, already normalized into the finding's own
// vocabulary, with the origin that produced it.
type FindingMappingEntry struct {
	domain.FindingMapping
	Origin MappingOrigin `json:"origin"`
}

// FindingMappingUnion is the classification of findingID as a reader should see it right now: the
// pentester's own mappings plus those of every technique the finding links, normalized into one
// vocabulary and deduplicated by (Taxonomy, Code) -- the same list publication freezes, read live.
//
// It calls unionFindingMappings, the function publication itself calls, rather than reproducing the
// rule. That is the entire point of this method existing: the union used to be computed twice, once
// here in Go for the snapshot and once in JavaScript for the card, agreeing only because two people
// had written the same normalization. They already disagreed on labels. An explicit exclusion is
// recorded against a normalized key, so the day the two drifted, an exclusion would silently stop
// matching and a code the pentester had removed by hand would come back in the published report.
//
// Origin is read off the curated set rather than decided a second time inside the union: an entry is
// the pentester's exactly when its (Taxonomy, Code) is one they wrote, which is also why curated
// wins a tie in unionFindingMappings. No second rule, no second place to drift.
//
// Live, not frozen: a mapping belongs to the technique, so the card shows what the catalogue says
// today, and freezing stays where it belongs, in publication.
func (s *Store) FindingMappingUnion(ctx context.Context, engagementID, findingID string) (
	[]FindingMappingEntry, error,
) {
	finding, err := s.GetFinding(ctx, engagementID, findingID)
	if err != nil {
		return nil, err
	}
	inherited, err := inheritedTechniqueMappings(ctx, s.db, findingID)
	if err != nil {
		return nil, err
	}
	titles, err := s.mappingTitleIndex()
	if err != nil {
		return nil, fmt.Errorf("resolve mapping titles: %w", err)
	}

	type key struct{ taxonomy, code string }
	curated := make(map[key]bool, len(finding.Mappings))
	for _, m := range finding.Mappings {
		curated[key{m.Taxonomy, m.Code}] = true
	}

	union := unionFindingMappings(finding.Mappings, inherited, titles)
	entries := make([]FindingMappingEntry, 0, len(union))
	for _, m := range union {
		origin := MappingOriginTechnique
		if curated[key{m.Taxonomy, m.Code}] {
			origin = MappingOriginCurated
		}
		entries = append(entries, FindingMappingEntry{FindingMapping: m, Origin: origin})
	}
	return entries, nil
}
