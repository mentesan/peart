// SPDX-License-Identifier: AGPL-3.0-only

package domain

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
)

// FindingSnapshot is the immutable content a publication freezes into finding_revision.snapshot:
// exactly the client_facing fields, per docs/prd.md section 4.2, that move through the
// draft-then-publish lifecycle described in docs/data-model.md section 4.1. If a field belongs
// here, it is because editing it in the working copy requires a publish before the portal sees the
// change; if a field does not belong here, it is because either it never reaches the portal at
// all, or it reaches it immediately and independent of publishing.
//
// Deliberately excluded, and why:
//
//   - exploitation_steps, reproduction_checklist, objection_draft, presentation_notes,
//     origin_test_case_id: internal_only per docs/prd.md section 4.2. If any of these end up here,
//     they leak to the portal the moment this snapshot is read back, because the portal trusts
//     that everything in a revision snapshot is safe to serve without a second filter.
//   - verification_status: the migration's own comment says it is written only by the retest
//     service, and docs/data-model.md section 8 documents that registering a retest makes it
//     visible to the client immediately, decoupled from publication. Freezing it into a revision
//     would let it lag behind what the portal actually shows.
//   - disposition and its reason/actor/date: declared through its own route
//     (PUT /findings/{id}/disposition), separate from the working copy PATCH that requires a
//     publish. Same reasoning as verification_status.
//   - severity_adjusted_by, severity_adjusted_at: audit metadata. docs/prd.md section 4.1 confirms
//     the report shows the original and adjusted severity with the reason; it does not confirm the
//     report shows who made the adjustment or when, and the conservative reading wins when the
//     document does not say.
//   - library_item_id, library_item_version: recorded for statistics and optional update offers
//     per docs/data-model.md invariant 7, never documented as client_facing.
//   - remediation_due_on: task 16.7 makes this derived and write-once, by ReleaseGeneratedReport, at
//     the finding's first release -- completely decoupled from publication, the same reasoning
//     verification_status and disposition are excluded for. A finding published before its first
//     release would freeze a nil value that could never update, exactly the "lag behind what the
//     portal actually shows" bug this list already warns against for those two fields.
//
// Every field carries a json tag matching its name in the Finding schema of api/openapi.yaml, not
// a casing convention this file invented: Canonical and Diff both read those tags, so the two
// functions can never disagree with each other, or with the API, about what a field is called.
type FindingSnapshot struct {
	DisplayID string `json:"display_id"`
	AssetID   string `json:"asset_id"`

	Title    string       `json:"title"`
	Class    FindingClass `json:"class"`
	Severity Severity     `json:"severity"`

	SeverityAdjusted     *Severity `json:"severity_adjusted"`
	SeverityAdjustReason string    `json:"severity_adjust_reason"`

	CVSSVector *string  `json:"cvss_vector"`
	CVSSScore  *float64 `json:"cvss_score"`

	ExecutiveSummary     string `json:"executive_summary"`
	TechnicalDescription string `json:"technical_description"`
	Recommendation       string `json:"recommendation"`
	// Risk is the business exposure this finding creates -- what the organization stands to lose --
	// distinct from TechnicalDescription (the "what") and from DeepeningImpact (an occasional
	// elaboration of the technical consequence). Optional and client-facing: rendered only when
	// non-empty, never part of Validate below, unlike the three required content fields above.
	Risk            string `json:"risk"`
	ReferencesNote  string `json:"references_note"`
	DefenseNote     string `json:"defense_note"`
	DeepeningImpact string `json:"deepening_impact"`
	ChainNote       string `json:"chain_note"`

	Mappings []FindingMapping `json:"mappings"`
}

// ErrIncompleteSnapshot means a FindingSnapshot is missing a field docs/prd.md section 4.2 marks
// Obrigatório: title, executive summary, technical description, or recommendation. DisplayID,
// AssetID, Class and Severity are Obrigatório too, but each is already guaranteed non-empty by a
// schema constraint (a NOT NULL foreign key, or a CHECK enumerating the valid values) before a
// FindingSnapshot is ever built from a stored row, so checking them again here could never catch
// anything a caller's data could actually trigger.
var ErrIncompleteSnapshot = errors.New("domain: finding snapshot is missing a required field")

// IncompleteSnapshotError is ErrIncompleteSnapshot with the actual field names attached, returned
// by Validate below. errors.Is(err, ErrIncompleteSnapshot) still works unchanged (Unwrap); a caller
// that wants the field names uses errors.As to reach Missing directly, rather than parsing Error()'s
// own text -- store.Publish wraps this several layers deep ("store: publish finding %s in
// engagement %s: store: transaction: %w"), which makes that full text unsafe to show a user
// verbatim (CLAUDE.md invariant 18: no internal detail in a user-facing error), while Missing alone
// names nothing but the finding's own content, safe by construction.
type IncompleteSnapshotError struct {
	Missing []string
}

func (e *IncompleteSnapshotError) Error() string {
	return fmt.Sprintf("%s: %s", ErrIncompleteSnapshot, strings.Join(e.Missing, ", "))
}

func (e *IncompleteSnapshotError) Unwrap() error {
	return ErrIncompleteSnapshot
}

// Validate reports an *IncompleteSnapshotError, naming which fields are empty, if s is missing
// content docs/prd.md section 4.2 requires before a finding may be published. Publish
// (internal/store) runs this before computing the canonical hash or writing anything, per
// docs/ux-flows.md section 5: "a validação roda antes de qualquer escrita." An incomplete draft is
// refused and whatever revision already existed is left exactly as it was.
func (s FindingSnapshot) Validate() error {
	var missing []string
	if s.Title == "" {
		missing = append(missing, "title")
	}
	if s.ExecutiveSummary == "" {
		missing = append(missing, "executive_summary")
	}
	if s.TechnicalDescription == "" {
		missing = append(missing, "technical_description")
	}
	if s.Recommendation == "" {
		missing = append(missing, "recommendation")
	}
	if len(missing) == 0 {
		return nil
	}
	return &IncompleteSnapshotError{Missing: missing}
}

// FindingMapping is one CWE, OWASP, CAPEC or other taxonomy entry attached to a finding, matching
// a row of finding_mapping. It is client_facing per docs/prd.md section 4.2.
type FindingMapping struct {
	Taxonomy string `json:"taxonomy"`
	Code     string `json:"code"`
	Label    string `json:"label"`
}

// sortedMappings returns a copy of s with Mappings sorted by (Taxonomy, Code), leaving s itself
// untouched. Canonical and Diff both call this, so the two can never disagree about what counts
// as "the same set of mappings in a different order": a database query without an explicit
// ORDER BY is not guaranteed to return rows the same way twice, and neither function may treat
// that as a content change.
func (s FindingSnapshot) sortedMappings() FindingSnapshot {
	sorted := s
	sorted.Mappings = append([]FindingMapping(nil), s.Mappings...)
	sort.Slice(sorted.Mappings, func(i, j int) bool {
		a, b := sorted.Mappings[i], sorted.Mappings[j]
		if a.Taxonomy != b.Taxonomy {
			return a.Taxonomy < b.Taxonomy
		}
		return a.Code < b.Code
	})
	return sorted
}

// Canonical returns the deterministic JSON encoding of s. The same semantic content always
// produces the same bytes:
//
//   - Mappings is sorted by (Taxonomy, Code) before encoding; see sortedMappings.
//   - Struct field order is fixed at compile time, so encoding never depends on map iteration
//     order; there is no map anywhere in this type for exactly that reason.
//   - HTML escaping is off. The default would rewrite "<" to "<", which round-trips
//     correctly but makes the stored snapshot harder to read directly, cutting against the
//     project's general rule that content stays inspectable rather than obfuscated.
//
// This is what finding_revision.content_hash hashes, and what a publish that changed nothing
// compares against the previous revision to decide whether to skip creating a new one; see
// docs/data-model.md section 4.1. Instability here is a duplicate revision in production.
func (s FindingSnapshot) Canonical() ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(s.sortedMappings()); err != nil {
		return nil, fmt.Errorf("domain: canonicalize finding snapshot: %w", err)
	}
	// Encode always appends a trailing newline; trim it so Canonical is exactly the represented
	// bytes, not the bytes plus an encoder implementation detail that json.Marshal would not add.
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

// Hash returns the lowercase hex SHA-256 of s.Canonical(). This is the value stored as
// finding_revision.content_hash.
func (s FindingSnapshot) Hash() (string, error) {
	canonical, err := s.Canonical()
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(canonical)
	return hex.EncodeToString(sum[:]), nil
}

// Diff returns the sorted API field names, per the Finding schema of api/openapi.yaml, of every
// field that differs between the previous revision's snapshot and the new one. This is what the
// interface shows after a publish; nobody types this summary, because docs/prd.md section 5.2 is
// explicit that a hand-written one degrades to "adjustments" within weeks under deadline pressure.
//
// Mappings order alone is never a difference, matching Canonical: two snapshots whose mappings
// differ only in the order a query happened to return them describe the same content.
func Diff(previous, next FindingSnapshot) []string {
	a := previous.sortedMappings()
	b := next.sortedMappings()

	va, vb := reflect.ValueOf(a), reflect.ValueOf(b)
	t := va.Type()

	var changed []string
	for i := 0; i < t.NumField(); i++ {
		if !reflect.DeepEqual(va.Field(i).Interface(), vb.Field(i).Interface()) {
			changed = append(changed, jsonFieldName(t.Field(i)))
		}
	}

	sort.Strings(changed)
	return changed
}

// jsonFieldName returns the name from f's json tag. FindingSnapshot's own tests verify every
// field carries one; this only panics if that ever stops being true, which is a bug in this file
// caught by a compile-time-fixed struct definition, never a condition a caller's data can trigger.
func jsonFieldName(f reflect.StructField) string {
	tag, _, _ := strings.Cut(f.Tag.Get("json"), ",")
	if tag == "" {
		panic(fmt.Sprintf("domain: field %s of FindingSnapshot has no json tag", f.Name))
	}
	return tag
}
