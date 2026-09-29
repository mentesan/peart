// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"

	"github.com/mentesan/peart/catalogs"
	"github.com/mentesan/peart/internal/framework"
	"github.com/mentesan/peart/internal/i18n"
)

// TechniqueSummary is ListTechniques' own row: the frozen-spine fields a library listing needs,
// nothing more -- GetTechnique is where the seven translatable fields, references and mappings
// live.
type TechniqueSummary struct {
	ID         string
	ExternalID string
	Title      string
	AppliesTo  []string
	// Keywords lists acronyms and synonyms this technique is also known by (task TECHNIQUE-
	// KEYWORDS), absent from both ID and Title -- the cockpit's own live technique filter matches
	// against this alongside ID, Title and AppliesTo. Empty for a technique with none authored.
	Keywords []string
}

// ListTechniques returns every technique the installation has, ordered by external_id. locale is
// accepted for symmetry with GetTechnique's own signature, but does not filter or change anything
// here: title, applies_to and keywords are the frozen spine, identical across every locale that
// translates a technique (migrations/0017_execution_plane.sql's own header comment), so there is
// nothing about this listing for a locale to affect.
func (s *Store) ListTechniques(ctx context.Context, locale string) (list []TechniqueSummary, err error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, external_id, title, applies_to, keywords FROM technique ORDER BY external_id`,
	)
	if err != nil {
		return nil, fmt.Errorf("store: list techniques: %w", err)
	}
	defer func() {
		err = errors.Join(err, rows.Close())
	}()

	for rows.Next() {
		var t TechniqueSummary
		var appliesTo, keywords string
		if err := rows.Scan(&t.ID, &t.ExternalID, &t.Title, &appliesTo, &keywords); err != nil {
			return nil, fmt.Errorf("store: list techniques: scan: %w", err)
		}
		if err := json.Unmarshal([]byte(appliesTo), &t.AppliesTo); err != nil {
			return nil, fmt.Errorf("store: list techniques: decode applies_to of %s: %w", t.ExternalID, err)
		}
		if err := json.Unmarshal([]byte(keywords), &t.Keywords); err != nil {
			return nil, fmt.Errorf("store: list techniques: decode keywords of %s: %w", t.ExternalID, err)
		}
		list = append(list, t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: list techniques: %w", err)
	}
	return list, nil
}

// TechniqueMappingView is one entry of TechniqueDetail.Mappings: a TechniqueMapping plus its own
// resolved DisplayTitle.
type TechniqueMappingView struct {
	TechniqueMapping
	// DisplayTitle is this mapping's own human-readable title: resolved from the matching bundled
	// WSTG or ASVS framework catalogue by code for those two frameworks, or the stored Title for
	// CWE. Falls back to Code itself rather than failing when a WSTG/ASVS code does not resolve --
	// internal/techniques' own TestMappingsResolveAgainstFrameworkCatalogues should make that
	// unreachable in practice, but a read path has no business failing over a display label.
	DisplayTitle string `json:"display_title"`
	// Taxonomy and NormalizedCode are this mapping said in the vocabulary a finding's own mappings
	// speak, from normalizeTechniqueMapping -- the same function publication and
	// FindingMappingUnion use. They are here so the creation form, which has no finding to ask the
	// union route about until a draft exists, can still show what the technique it was seeded from
	// will contribute, without a second normalization living in JavaScript. See
	// finding_mapping_union.go's own normalizeTechniqueMapping for the rule and why there is only
	// one copy of it.
	Taxonomy       string `json:"taxonomy"`
	NormalizedCode string `json:"normalized_code"`
}

// TechniqueDetail is GetTechnique's own result: the frozen spine, the seven fields of whichever
// locale was actually served, and the technique's own references and mappings. JSON tags exist so
// this type serializes cleanly into finding.technique_snapshot (CreateFindingFromTechnique), the
// same snake_case convention domain.FindingSnapshot already uses for its own canonical JSON.
type TechniqueDetail struct {
	ID         string   `json:"id"`
	ExternalID string   `json:"external_id"`
	Title      string   `json:"title"`
	AppliesTo  []string `json:"applies_to"`
	Origin     string   `json:"origin"`

	// ServedLocale is the locale TechniqueDetail's own seven fields below actually come from: the
	// locale GetTechnique was asked for, when technique_locale has a row for it, or
	// i18n.DefaultLocale when it does not -- reported rather than left for the caller to guess, so
	// a caller can tell "translated" apart from "fell back."
	ServedLocale string `json:"served_locale"`

	Objective      string   `json:"objective"`
	Requirements   []string `json:"requirements"`
	Procedure      []string `json:"procedure"`
	SecureBehavior string   `json:"secure_behavior"`
	Evidence       []string `json:"evidence"`
	Safety         string   `json:"safety"`
	Remediation    string   `json:"remediation"`

	References []TechniqueReference   `json:"references"`
	Mappings   []TechniqueMappingView `json:"mappings"`
}

// GetTechnique returns the technique identified by ref -- either its ULID id or its external_id,
// tried together in one query so a caller never has to know which kind of string it is holding --
// with its seven translatable fields resolved for locale, falling back to i18n.DefaultLocale when
// technique_locale has no row for locale itself (TechniqueDetail.ServedLocale names which one was
// actually served). Returns ErrNotFound when ref does not name a technique, or when neither locale
// nor the fallback has a technique_locale row for it.
func (s *Store) GetTechnique(ctx context.Context, ref, locale string) (TechniqueDetail, error) {
	return getTechniqueDetail(ctx, s.db, s, ref, locale)
}

// getTechniqueDetail is GetTechnique's own tx-agnostic core, taking a querier so
// CreateFindingFromTechnique (finding_from_technique.go) can resolve a technique's content inside
// its own transaction -- the same snapshot the rest of that transaction commits or rolls back with,
// rather than a read through a separate connection that could theoretically observe a technique
// edited concurrently with the finding's own creation.
func getTechniqueDetail(ctx context.Context, q querier, s *Store, ref, locale string) (TechniqueDetail, error) {
	var t TechniqueDetail
	var appliesTo string
	err := q.QueryRowContext(ctx, `
		SELECT id, external_id, title, applies_to, origin FROM technique WHERE id = ? OR external_id = ?`,
		ref, ref,
	).Scan(&t.ID, &t.ExternalID, &t.Title, &appliesTo, &t.Origin)
	if err != nil {
		return TechniqueDetail{}, fmt.Errorf("store: get technique %s: %w", ref, wrapNotFound(err))
	}
	if err := json.Unmarshal([]byte(appliesTo), &t.AppliesTo); err != nil {
		return TechniqueDetail{}, fmt.Errorf("store: get technique %s: decode applies_to: %w", ref, err)
	}

	served := locale
	lc, ok, err := queryTechniqueLocale(ctx, q, t.ID, served)
	if err != nil {
		return TechniqueDetail{}, fmt.Errorf("store: get technique %s: %w", ref, err)
	}
	if !ok {
		served = i18n.DefaultLocale
		lc, ok, err = queryTechniqueLocale(ctx, q, t.ID, served)
		if err != nil {
			return TechniqueDetail{}, fmt.Errorf("store: get technique %s: %w", ref, err)
		}
		if !ok {
			return TechniqueDetail{}, fmt.Errorf(
				"store: get technique %s: no content for locale %q or fallback %q: %w",
				ref, locale, served, ErrNotFound)
		}
	}
	t.ServedLocale = served
	t.Objective, t.Requirements, t.Procedure = lc.Objective, lc.Requirements, lc.Procedure
	t.SecureBehavior, t.Evidence, t.Safety, t.Remediation = lc.SecureBehavior, lc.Evidence, lc.Safety, lc.Remediation

	refs, err := listTechniqueReferences(ctx, q, t.ID)
	if err != nil {
		return TechniqueDetail{}, fmt.Errorf("store: get technique %s: %w", ref, err)
	}
	t.References = refs

	mappings, err := listTechniqueMappings(ctx, q, t.ID)
	if err != nil {
		return TechniqueDetail{}, fmt.Errorf("store: get technique %s: %w", ref, err)
	}
	titles, err := s.mappingTitleIndex()
	if err != nil {
		return TechniqueDetail{}, fmt.Errorf("store: get technique %s: %w", ref, err)
	}
	t.Mappings = make([]TechniqueMappingView, len(mappings))
	for i, m := range mappings {
		normalized := normalizeTechniqueMapping(m, titles)
		t.Mappings[i] = TechniqueMappingView{
			TechniqueMapping: m, DisplayTitle: resolveMappingTitle(m, titles),
			Taxonomy: normalized.Taxonomy, NormalizedCode: normalized.Code,
		}
	}

	return t, nil
}

// techniqueLocaleContent is queryTechniqueLocale's own result: technique_locale's seven
// translatable fields, JSON lists already decoded.
type techniqueLocaleContent struct {
	Objective      string
	Requirements   []string
	Procedure      []string
	SecureBehavior string
	Evidence       []string
	Safety         string
	Remediation    string
}

// queryTechniqueLocale reads techniqueID's own technique_locale row for locale, reporting false
// rather than ErrNotFound when it does not exist: GetTechnique's own fallback needs to distinguish
// "not there, try the fallback" from a real error, which a wrapped ErrNotFound would not let it do
// without a fragile errors.Is check against a value this function would have to invent.
//
// The locale comparison is COLLATE NOCASE because a BCP 47 tag is case-insensitive by specification
// (RFC 5646 section 2.1.1: the case conventions are a readability recommendation, never identity).
// The interface resolves and sends "pt-BR", the form locales/pt-BR.json is named for, while the
// bundled technique catalogue declared "pt-br"; an exact string match found no row for either
// spelling of the other and sent all seven fields of every technique to the English fallback, which
// is what the cockpit was showing. Matching case-insensitively fixes an installation that already
// has "pt-br" rows without a reimport, and keeps working for whichever spelling a future catalogue
// or query happens to use.
//
// The ORDER BY exists because idx_technique_locale_unique is case-sensitive, so the two spellings
// can coexist as two rows: an installation that imported the catalogue before it was corrected to
// "pt-BR" and reimports afterwards gets a second row rather than an update, since the upsert's own
// conflict target is that same case-sensitive index. NOCASE would then match both and QueryRow
// would take whichever came first, which is how a stale translation outlives the reimport meant to
// replace it. The row whose locale matches exactly wins, and locale breaks any remaining tie, so
// the answer is the requested spelling's own content and it is the same answer every time.
func queryTechniqueLocale(ctx context.Context, q querier, techniqueID, locale string) (techniqueLocaleContent, bool, error) {
	var lc techniqueLocaleContent
	var reqJSON, procJSON, evJSON string
	err := q.QueryRowContext(ctx, `
		SELECT objective, requirements, procedure, secure_behavior, evidence, safety, remediation
		FROM technique_locale
		WHERE technique_id = ? AND locale = ? COLLATE NOCASE
		ORDER BY (locale = ?) DESC, locale
		LIMIT 1`, techniqueID, locale, locale,
	).Scan(&lc.Objective, &reqJSON, &procJSON, &lc.SecureBehavior, &evJSON, &lc.Safety, &lc.Remediation)
	if errors.Is(err, sql.ErrNoRows) {
		return techniqueLocaleContent{}, false, nil
	}
	if err != nil {
		return techniqueLocaleContent{}, false, fmt.Errorf("query locale %s of technique %s: %w", locale, techniqueID, err)
	}
	if err := json.Unmarshal([]byte(reqJSON), &lc.Requirements); err != nil {
		return techniqueLocaleContent{}, false, fmt.Errorf("decode requirements of technique %s locale %s: %w", techniqueID, locale, err)
	}
	if err := json.Unmarshal([]byte(procJSON), &lc.Procedure); err != nil {
		return techniqueLocaleContent{}, false, fmt.Errorf("decode procedure of technique %s locale %s: %w", techniqueID, locale, err)
	}
	if err := json.Unmarshal([]byte(evJSON), &lc.Evidence); err != nil {
		return techniqueLocaleContent{}, false, fmt.Errorf("decode evidence of technique %s locale %s: %w", techniqueID, locale, err)
	}
	return lc, true, nil
}

func listTechniqueMappings(ctx context.Context, q querier, techniqueID string) (mappings []TechniqueMapping, err error) {
	rows, err := q.QueryContext(ctx, `
		SELECT id, framework, code, coalesce(version, ''), coalesce(title, '')
		FROM technique_mapping WHERE technique_id = ? ORDER BY framework, code`, techniqueID,
	)
	if err != nil {
		return nil, fmt.Errorf("list mappings of technique %s: %w", techniqueID, err)
	}
	defer func() {
		err = errors.Join(err, rows.Close())
	}()
	for rows.Next() {
		var m TechniqueMapping
		if err := rows.Scan(&m.ID, &m.Framework, &m.Code, &m.Version, &m.Title); err != nil {
			return nil, fmt.Errorf("scan mapping of technique %s: %w", techniqueID, err)
		}
		mappings = append(mappings, m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list mappings of technique %s: %w", techniqueID, err)
	}
	return mappings, nil
}

func listTechniqueReferences(ctx context.Context, q querier, techniqueID string) (refs []TechniqueReference, err error) {
	rows, err := q.QueryContext(ctx, `
		SELECT id, title, publisher, type, url FROM technique_reference WHERE technique_id = ? ORDER BY id`, techniqueID,
	)
	if err != nil {
		return nil, fmt.Errorf("list references of technique %s: %w", techniqueID, err)
	}
	defer func() {
		err = errors.Join(err, rows.Close())
	}()
	for rows.Next() {
		var r TechniqueReference
		if err := rows.Scan(&r.ID, &r.Title, &r.Publisher, &r.Type, &r.URL); err != nil {
			return nil, fmt.Errorf("scan reference of technique %s: %w", techniqueID, err)
		}
		refs = append(refs, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list references of technique %s: %w", techniqueID, err)
	}
	return refs, nil
}

// resolveMappingTitle is GetTechnique's own answer to a mapping's DisplayTitle: the stored Title
// for CWE (falling back to Code if a CWE mapping was somehow written with none), or titles' own
// code->title lookup for WSTG/ASVS, falling back to Code when the lookup has nothing for it --
// which internal/techniques' own TestMappingsResolveAgainstFrameworkCatalogues should make
// unreachable for the bundled catalogue, but this is a read path, and a missing display label is
// not worth failing the whole request over.
func resolveMappingTitle(m TechniqueMapping, titles mappingTitleIndex) string {
	if m.Framework == "CWE" {
		if m.Title != "" {
			return m.Title
		}
		return m.Code
	}
	if byCode, ok := titles[m.Framework]; ok {
		if title, ok := byCode[m.Code]; ok {
			return title
		}
	}
	return m.Code
}

// mappingTitleIndex maps a technique_mapping framework name ("WSTG" or "ASVS") to a map of
// code -> title, resolved from the matching bundled framework catalogue (catalogs.FS) --
// independent of whether an administrator has ever imported that framework into the database.
type mappingTitleIndex map[string]map[string]string

// wantedMappingCatalogues names, for each framework technique_mapping can reference by code alone
// (CWE carries its own title and needs no catalogue lookup), which bundled catalogue file resolves
// it: family and version together identify it the same way idx_framework_identity does for an
// imported one.
var wantedMappingCatalogues = map[string]struct{ family, version string }{
	"WSTG": {family: "owasp-wstg", version: "4.2"},
	"ASVS": {family: "owasp-asvs", version: "5.0.0"},
}

// mappingTitleIndex returns s's own cached code->title index, building it on first use with
// buildMappingTitleIndex and caching the result (or the error) for the lifetime of s: catalogs.FS
// is embedded and unchanging for the life of the process, so there is nothing to gain by re-parsing
// it on every GetTechnique call.
func (s *Store) mappingTitleIndex() (mappingTitleIndex, error) {
	s.mappingTitlesOnce.Do(func() {
		s.mappingTitles, s.mappingTitlesErr = buildMappingTitleIndex()
	})
	return s.mappingTitles, s.mappingTitlesErr
}

// buildMappingTitleIndex parses every catalogue catalogs.FS carries with framework.Import -- the
// same parser internal/techniques' own TestMappingsResolveAgainstFrameworkCatalogues already uses
// to check every WSTG/ASVS mapping in the bundled techniques resolve -- and keeps only the code and
// title of each test case in the WSTG 4.2 and ASVS 5.0.0 catalogues wantedMappingCatalogues names,
// discarding everything else a catalogue carries (categories, descriptions, other versions).
func buildMappingTitleIndex() (mappingTitleIndex, error) {
	index := make(mappingTitleIndex, len(wantedMappingCatalogues))

	entries, err := fs.ReadDir(catalogs.FS, ".")
	if err != nil {
		return nil, fmt.Errorf("read bundled framework catalogues: %w", err)
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		data, err := fs.ReadFile(catalogs.FS, entry.Name())
		if err != nil {
			return nil, fmt.Errorf("read bundled framework catalogue %s: %w", entry.Name(), err)
		}
		cat, err := framework.Import(data)
		if err != nil {
			return nil, fmt.Errorf("parse bundled framework catalogue %s: %w", entry.Name(), err)
		}
		for mappingFramework, want := range wantedMappingCatalogues {
			if cat.Family != want.family || cat.Version != want.version {
				continue
			}
			byCode := make(map[string]string)
			for _, category := range cat.Categories {
				for _, tc := range category.Tests {
					byCode[tc.Code] = tc.Title
				}
			}
			index[mappingFramework] = byCode
		}
	}
	return index, nil
}
