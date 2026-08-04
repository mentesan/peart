package domain

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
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
type FindingSnapshot struct {
	DisplayID string
	AssetID   string

	Title    string
	Class    FindingClass
	Severity Severity

	SeverityAdjusted     *Severity
	SeverityAdjustReason string

	CVSSVector *string
	CVSSScore  *float64

	ExecutiveSummary     string
	TechnicalDescription string
	Recommendation       string
	DefenseNote          string
	DeepeningImpact      string
	ChainNote            string

	// RemediationDueOn is YYYY-MM-DD, matching the TEXT date convention in docs/data-model.md
	// section 1, rather than time.Time: this field is a date without a time of day, and giving it
	// a type that carries a time and a location would invite exactly the kind of ambiguity a
	// canonical representation exists to remove.
	RemediationDueOn *string

	Mappings []FindingMapping
}

// FindingMapping is one CWE, OWASP, CAPEC or other taxonomy entry attached to a finding, matching
// a row of finding_mapping. It is client_facing per docs/prd.md section 4.2.
type FindingMapping struct {
	Taxonomy string
	Code     string
	Label    string
}

// Canonical returns the deterministic JSON encoding of s. The same semantic content always
// produces the same bytes:
//
//   - Mappings is sorted by (Taxonomy, Code) before encoding, regardless of the order the caller
//     assembled it in or the order a query without an explicit ORDER BY happened to return.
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
	sorted := s
	sorted.Mappings = append([]FindingMapping(nil), s.Mappings...)
	sort.Slice(sorted.Mappings, func(i, j int) bool {
		a, b := sorted.Mappings[i], sorted.Mappings[j]
		if a.Taxonomy != b.Taxonomy {
			return a.Taxonomy < b.Taxonomy
		}
		return a.Code < b.Code
	})

	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(sorted); err != nil {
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
