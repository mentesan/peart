// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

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

// curatedCodeForms are the taxonomies whose published identifier has a shape this codebase can speak,
// and the shapes each is commonly typed in by hand: bare digits, or the prefix in any case followed
// by a hyphen or a space, capturing the number. The canonical form is the taxonomy in upper case, a
// hyphen and the number, which is how both catalogues publish their own identifiers.
var curatedCodeForms = map[string]*regexp.Regexp{
	"cwe":   regexp.MustCompile(`^(?:(?i:cwe)[- ])?([0-9]+)$`),
	"capec": regexp.MustCompile(`^(?:(?i:capec)[- ])?([0-9]+)$`),
}

// canonicalCuratedCode is the form a curated code is stored in (task CURATED-CODE-CANONICAL-FORM).
// The inherited half of the union comes out of the catalogue as "CWE-602", and the union matches the
// two halves by (taxonomy, code): a curated "602" beside an inherited "CWE-602" was two chips, two
// entries in the published report, for one classification.
//
// cwe and capec, because their published identifiers have a form -- CWE-79, CAPEC-66 -- and the same
// hand-typing habit produces the same collision: two findings carrying "CAPEC-66" and "capec 66" were
// two entries for one mapping, since the union deduplicates on (taxonomy, code). No CAPEC catalogue
// is bundled, and none is being proposed here; what is fixed is the writing of a code typed by hand
// (task HYGIENE-CAPEC-CHECKLOG-DEADCSS, item 1).
//
// The codes under owasp and other have no shape anything here defines, and inventing one would be
// deciding without evidence. A code this does not recognise is kept as typed, without an error: the
// pentester may have a reason for it, and refusing the write would need a list of valid identifiers,
// which is data that ages.
//
// Applied on write, never on read: the stored pair is the key the union deduplicates on and an
// exclusion is recorded against, so a form fixed only for display would leave both disagreeing.
func canonicalCuratedCode(taxonomy, code string) string {
	form, ok := curatedCodeForms[taxonomy]
	if !ok {
		return code
	}
	m := form.FindStringSubmatch(code)
	if m == nil {
		return code
	}
	return strings.ToUpper(taxonomy) + "-" + m[1]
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
// excluded is the finding's own list of inherited codes that do not apply to it (task
// MAPPING-EXCLUSION). Three rules, and they are the whole of it:
//
//   - It filters the inherited set only. A curated mapping is removed by removing it, which
//     PUT /findings/{id}/mappings already does.
//   - Curated beats excluded. A code the pentester wrote by hand stays even with an exclusion
//     recorded for it: curation is an explicit assertion and, in intent, the later one. This falls
//     out of the loop order below rather than being decided again -- curated entries are seen first
//     and mark the key, and the exclusion is only consulted on the inherited pass.
//   - Excluding a code nobody inherits is a no-op, never an error. The row outlives the link that
//     made it relevant, so a technique unlinked and linked again finds its exclusion still standing.
//
// The subtraction lives here, in the one function the read route and publication share, and not in
// the route or the renderer. Anywhere else and the screen and the report could disagree about what
// the finding is classified as, which is the duplication the union route was built to end.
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
	curated []domain.FindingMapping, inherited []TechniqueMapping, excluded []MappingKey,
	titles mappingTitleIndex,
) []domain.FindingMapping {
	var union []domain.FindingMapping
	seen := make(map[MappingKey]bool, len(curated)+len(inherited))
	drop := make(map[MappingKey]bool, len(excluded))
	for _, k := range excluded {
		drop[k] = true
	}

	for _, m := range curated {
		k := MappingKey{m.Taxonomy, m.Code}
		if seen[k] {
			continue
		}
		seen[k] = true
		union = append(union, m)
	}
	for _, m := range inherited {
		normalized := normalizeTechniqueMapping(m, titles)
		k := MappingKey{normalized.Taxonomy, normalized.Code}
		// seen first, so a curated entry has already claimed the key and the exclusion never reaches
		// it: curated beats excluded without that precedence being written down twice.
		if seen[k] || drop[k] {
			continue
		}
		seen[k] = true
		union = append(union, normalized)
	}
	return union
}

// MappingKey is the identity of a mapping wherever one has to be matched against another: the
// normalized (taxonomy, code) pair the union speaks in. An exclusion is recorded against this pair
// rather than against a technique's own row, because the same code can arrive from more than one
// linked technique and the pentester's decision is about the code.
type MappingKey struct {
	Taxonomy string
	Code     string
}

// findingMappingExclusions returns the (taxonomy, code) pairs findingID has recorded as not
// applying to it, in a stable order so a caller reading the slice directly sees the same list run
// to run.
func findingMappingExclusions(ctx context.Context, q querier, findingID string) (
	keys []MappingKey, err error,
) {
	rows, err := q.QueryContext(ctx, `
		SELECT taxonomy, code FROM finding_mapping_exclusion
		WHERE finding_id = ? ORDER BY taxonomy, code`, findingID)
	if err != nil {
		return nil, fmt.Errorf("list mapping exclusions of finding %s: %w", findingID, err)
	}
	defer func() {
		err = errors.Join(err, rows.Close())
	}()

	for rows.Next() {
		var k MappingKey
		if err := rows.Scan(&k.Taxonomy, &k.Code); err != nil {
			return nil, fmt.Errorf("scan mapping exclusion of finding %s: %w", findingID, err)
		}
		keys = append(keys, k)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list mapping exclusions of finding %s: %w", findingID, err)
	}
	return keys, nil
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
	union, err := findingUnionMappings(ctx, s.db, s, findingID)
	if err != nil {
		return nil, err
	}

	type key struct{ taxonomy, code string }
	curated := make(map[key]bool, len(finding.Mappings))
	for _, m := range finding.Mappings {
		curated[key{m.Taxonomy, m.Code}] = true
	}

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

// findingUnionMappings assembles a finding's classification: what the pentester curated, what its
// linked techniques map, less what it excludes, normalized and deduplicated by unionFindingMappings
// -- the one function publication freezes from and the mappings route answers with.
//
// Tx-agnostic, taking a querier, because its callers span both: the route reads it outside a
// transaction, publication computes the same union inside its own, and compliance derivation reaches
// it from both (live reads and the release-time freeze). No caller assembles these three parts
// itself; there is one place where "what this finding is classified as" is decided.
func findingUnionMappings(ctx context.Context, q querier, s *Store, findingID string) (
	[]domain.FindingMapping, error,
) {
	curated, err := listFindingMappings(ctx, q, findingID)
	if err != nil {
		return nil, err
	}
	inherited, err := inheritedTechniqueMappings(ctx, q, findingID)
	if err != nil {
		return nil, err
	}
	excluded, err := findingMappingExclusions(ctx, q, findingID)
	if err != nil {
		return nil, err
	}
	titles, err := s.mappingTitleIndex()
	if err != nil {
		return nil, fmt.Errorf("resolve mapping titles: %w", err)
	}
	return unionFindingMappings(curated, inherited, excluded, titles), nil
}

// SetFindingMappingExclusions replaces findingID's whole set of excluded codes, scoped to
// engagementID -- the same wholesale shape SetFindingMappings has, so the two halves of curation
// behave alike and the editor's own lock is what keeps two writers from clobbering each other.
//
// Nothing is validated against what the finding currently inherits. Excluding a code no linked
// technique carries is inert rather than wrong, and has to stay recordable: a technique unlinked and
// linked again must find its exclusion still standing.
func (s *Store) SetFindingMappingExclusions(
	ctx context.Context, engagementID, findingID string, keys []MappingKey,
) ([]MappingKey, error) {
	var result []MappingKey
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := requireFindingInEngagement(ctx, tx, engagementID, findingID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			`DELETE FROM finding_mapping_exclusion WHERE finding_id = ?`, findingID,
		); err != nil {
			return fmt.Errorf("clear mapping exclusions of finding %s: %w", findingID, err)
		}
		seen := make(map[MappingKey]bool, len(keys))
		for _, k := range keys {
			// Deduplicated here rather than left to the unique index: the caller sends a whole set, and
			// the same pair arriving twice in one request is its own list being sloppy, not a conflict
			// worth a 409.
			if seen[k] {
				continue
			}
			seen[k] = true
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO finding_mapping_exclusion (id, finding_id, taxonomy, code) VALUES (?, ?, ?, ?)`,
				s.ids.NewULID(time.Now().UTC()), findingID, k.Taxonomy, k.Code,
			); err != nil {
				return fmt.Errorf("insert mapping exclusion of finding %s: %w", findingID, err)
			}
		}

		// Exclusions change the published union as surely as curation does.
		if err := markPendingChanges(ctx, tx, findingID); err != nil {
			return err
		}

		var err error
		result, err = findingMappingExclusions(ctx, tx, findingID)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("store: set mapping exclusions of finding %s in engagement %s: %w",
			findingID, engagementID, err)
	}
	return result, nil
}

// ListFindingMappingExclusions is what the editor reads to show the excluded codes it lets the
// pentester restore. Separate from FindingMappingUnion because the union is what the finding IS
// classified as, and an exclusion is deliberately not part of that.
func (s *Store) ListFindingMappingExclusions(ctx context.Context, engagementID, findingID string) (
	[]MappingKey, error,
) {
	if err := requireFindingInEngagement(ctx, s.db, engagementID, findingID); err != nil {
		return nil, fmt.Errorf("store: list mapping exclusions of finding %s in engagement %s: %w",
			findingID, engagementID, err)
	}
	return findingMappingExclusions(ctx, s.db, findingID)
}
