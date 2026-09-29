// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"reflect"

	"github.com/mentesan/peart/internal/techniques"
)

// TechniqueImportResult is ImportBundledTechniques' own return: how many of the catalogue's
// techniques were inserted, updated in place from the seed, or skipped because provenance says an
// installation's own copy takes precedence.
type TechniqueImportResult struct {
	Inserted int
	Updated  int
	Skipped  int
}

// techniqueLocaleEntry pairs one technique file's own locale with the technique it parsed, before
// grouping by external id.
type techniqueLocaleEntry struct {
	locale string
	tc     techniques.Technique
}

// ImportBundledTechniques loads every technique file catalogs.TechniquesFS carries
// (internal/techniques.Load), groups them by external id -- a technique's frozen spine (title,
// applies_to, keywords, mappings, references) is identical across every locale translating it, guaranteed by
// internal/techniques' own TestFrozenSpineMatchesAcrossLocales, and asserted again here
// defensively before a single row is written, since this importer has no way to know a future
// caller will always hand it files that passed that test -- and writes each group's spine,
// mappings, references and every locale, governed by the provenance rule UpsertTechnique applies:
// absent, insert as origin=system, edited=false; present, origin=system, edited=false, overwrite
// from the seed (an idempotent reimport); present, origin=user or edited=true, skip entirely,
// preserving the installation's own customisation untouched.
//
// Every technique group is its own transaction, not one transaction for the whole catalogue: a
// catalogue with dozens of techniques should not lose every earlier write because one later group
// fails, and a caller retrying after a partial failure finds the already-written groups idempotent,
// not duplicated.
func ImportBundledTechniques(ctx context.Context, s *Store) (TechniqueImportResult, error) {
	files, err := techniques.Load()
	if err != nil {
		return TechniqueImportResult{}, fmt.Errorf("store: import bundled techniques: %w", err)
	}

	groups := make(map[string][]techniqueLocaleEntry)
	var order []string
	for _, f := range files {
		for _, tc := range f.Techniques {
			if _, seen := groups[tc.ID]; !seen {
				order = append(order, tc.ID)
			}
			groups[tc.ID] = append(groups[tc.ID], techniqueLocaleEntry{locale: f.Locale, tc: tc})
		}
	}

	var result TechniqueImportResult
	for _, externalID := range order {
		outcome, err := importTechniqueGroup(ctx, s, externalID, groups[externalID])
		if err != nil {
			return result, fmt.Errorf("store: import bundled techniques: technique %s: %w", externalID, err)
		}
		switch outcome {
		case TechniqueInserted:
			result.Inserted++
		case TechniqueUpdated:
			result.Updated++
		case TechniqueSkipped:
			result.Skipped++
		}
	}

	slog.InfoContext(ctx, "imported bundled techniques",
		"inserted", result.Inserted, "updated", result.Updated, "skipped", result.Skipped)
	return result, nil
}

// importTechniqueGroup writes one technique's own spine, mappings, references and every locale
// entry in group, all inside one transaction.
func importTechniqueGroup(ctx context.Context, s *Store, externalID string, group []techniqueLocaleEntry) (TechniqueWriteOutcome, error) {
	if len(group) == 0 {
		return "", fmt.Errorf("technique %s: empty group", externalID)
	}
	spine := group[0].tc
	for _, g := range group[1:] {
		if !sameSpine(spine, g.tc) {
			return "", fmt.Errorf("technique %s: frozen spine differs between locale %q and %q",
				externalID, group[0].locale, g.locale)
		}
	}

	var outcome TechniqueWriteOutcome
	err := s.WithTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		tech, o, err := upsertTechniqueSpine(ctx, tx, s, TechniqueUpsertInput{
			ExternalID: externalID, Title: spine.Title, AppliesTo: spine.AppliesTo, Keywords: spine.Keywords,
		})
		if err != nil {
			return err
		}
		outcome = o
		if outcome == TechniqueSkipped {
			return nil
		}

		if err := replaceTechniqueMappings(ctx, tx, s, tech.ID, toTechniqueMappings(spine.Mappings)); err != nil {
			return err
		}
		if err := replaceTechniqueReferences(ctx, tx, s, tech.ID, toTechniqueReferences(spine.References)); err != nil {
			return err
		}
		for _, g := range group {
			if err := upsertTechniqueLocale(ctx, tx, s, tech.ID, TechniqueLocaleInput{
				Locale: g.locale, Objective: g.tc.Objective, Requirements: g.tc.Requirements,
				Procedure: g.tc.Procedure, SecureBehavior: g.tc.SecureBehavior, Evidence: g.tc.Evidence,
				Safety: g.tc.Safety, Remediation: g.tc.Remediation,
			}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return outcome, nil
}

// sameSpine reports whether a and b share the same frozen spine (id, title, applies_to, keywords,
// references, mappings) -- the same fields internal/techniques' own frozenTechnique projects,
// mirrored here since that type is a test-only helper, unexported to its own package.
func sameSpine(a, b techniques.Technique) bool {
	return a.ID == b.ID && a.Title == b.Title &&
		reflect.DeepEqual(a.AppliesTo, b.AppliesTo) &&
		reflect.DeepEqual(a.Keywords, b.Keywords) &&
		reflect.DeepEqual(a.References, b.References) &&
		reflect.DeepEqual(a.Mappings, b.Mappings)
}

func toTechniqueMappings(in []techniques.Mapping) []TechniqueMapping {
	out := make([]TechniqueMapping, len(in))
	for i, m := range in {
		out[i] = TechniqueMapping{Framework: m.Framework, Code: m.ID, Version: m.Version, Title: m.Title}
	}
	return out
}

func toTechniqueReferences(in []techniques.Reference) []TechniqueReference {
	out := make([]TechniqueReference, len(in))
	for i, r := range in {
		out[i] = TechniqueReference{Title: r.Title, Publisher: r.Publisher, Type: r.Type, URL: r.URL}
	}
	return out
}
