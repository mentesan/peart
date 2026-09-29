// SPDX-License-Identifier: AGPL-3.0-only

package domain

import (
	"errors"
	"fmt"
)

// ChainMode is how a report profile shows attack chains, matching the CHECK on
// report_profile.chain_mode. docs/prd.md section 10: "se a cadeia não for seção ativa, nenhum dos
// modos aparece" -- ChainMode alone never decides whether the section renders at all, only how,
// once ReportProfileSection says it is active.
type ChainMode string

const (
	ChainModeNone    ChainMode = "none"
	ChainModeSummary ChainMode = "summary"
	ChainModeFull    ChainMode = "full"
)

// ErrInvalidChainMode means a value is not one of the three chain modes the schema allows.
var ErrInvalidChainMode = errors.New("domain: invalid chain mode")

// ParseChainMode validates s against the CHECK constraint on report_profile.chain_mode.
func ParseChainMode(s string) (ChainMode, error) {
	v := ChainMode(s)
	if !v.Valid() {
		return "", fmt.Errorf("%w: %q", ErrInvalidChainMode, s)
	}
	return v, nil
}

// Valid reports whether m is one of the three defined chain modes.
func (m ChainMode) Valid() bool {
	switch m {
	case ChainModeNone, ChainModeSummary, ChainModeFull:
		return true
	}
	return false
}

// CoverageDetail is how much of the coverage matrix a report profile's coverage annex shows,
// matching the CHECK on report_profile.coverage_detail.
type CoverageDetail string

const (
	CoverageDetailNone     CoverageDetail = "none"
	CoverageDetailCategory CoverageDetail = "category"
	CoverageDetailItem     CoverageDetail = "item"
)

// ErrInvalidCoverageDetail means a value is not one of the three coverage details the schema
// allows.
var ErrInvalidCoverageDetail = errors.New("domain: invalid coverage detail")

// ParseCoverageDetail validates s against the CHECK constraint on report_profile.coverage_detail.
func ParseCoverageDetail(s string) (CoverageDetail, error) {
	v := CoverageDetail(s)
	if !v.Valid() {
		return "", fmt.Errorf("%w: %q", ErrInvalidCoverageDetail, s)
	}
	return v, nil
}

// Valid reports whether d is one of the three defined coverage details.
func (d CoverageDetail) Valid() bool {
	switch d {
	case CoverageDetailNone, CoverageDetailCategory, CoverageDetailItem:
		return true
	}
	return false
}

// FieldVisibility resolves whether one field of one finding appears in a report profile's output.
// Precedence, per docs/prd.md section 10: the profile's own default applies, overridden by the
// per-finding exception when one exists for that field. A field neither map mentions is not
// visible: negação por padrão (docs/security.md section 3.4) applies here as much as to a route.
//
// profileDefaults and findingOverrides are exactly the rows internal/store already loaded for
// this profile and this finding -- report_profile_field and report_profile_field_override -- so
// this function does no I/O of its own and knows nothing about how to fetch either. Both maps are
// naturally sparse: report_profile_field_override by design (docs/data-model.md section 8, "Sparse
// by design" in the migration), and profileDefaults whenever the caller has not configured every
// field, which this function treats the same way a missing override does.
//
// One rule sits above both maps and neither can override it: an internal_only field is never
// visible, full stop. Nothing in report_profile_field or report_profile_field_override is
// constrained by a CHECK to keep an internal_only key out, so a malformed or malicious row setting
// exploitation_steps to visible is exactly the case this function has to refuse, not merely the
// case the application layer is expected to prevent. See FindingSnapshot in revision.go for the
// same exclusion made at the content layer, for the same fields, for the same reason.
func FieldVisibility(fieldKey string, profileDefaults, findingOverrides map[string]bool) bool {
	if internalOnlyFieldKeys[fieldKey] {
		return false
	}
	if visible, ok := findingOverrides[fieldKey]; ok {
		return visible
	}
	if enabled, ok := profileDefaults[fieldKey]; ok {
		return enabled
	}
	return false
}

// internalOnlyFieldKeys is fixed at compile time, not read from any table. docs/prd.md section 4.2
// classifies exactly these five as internal_only; the migration's own column comments name the
// same set (0001_init.sql, the finding table).
var internalOnlyFieldKeys = map[string]bool{
	"exploitation_steps":     true,
	"reproduction_checklist": true,
	"objection_draft":        true,
	"presentation_notes":     true,
	"origin_test_case_id":    true,
}
