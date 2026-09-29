// SPDX-License-Identifier: AGPL-3.0-only

package domain

import "testing"

// TestFieldVisibilityPrecedence covers the four combinations of "does a profile default exist"
// and "does a per-finding override exist" for an ordinary, non-internal field key. Two of the
// four are split further, since "override present" alone does not prove precedence: the override
// has to win in both directions, not just when it happens to agree with a true default.
func TestFieldVisibilityPrecedence(t *testing.T) {
	const field = "technical_description"

	cases := []struct {
		name      string
		defaults  map[string]bool
		overrides map[string]bool
		want      bool
	}{
		{
			name:      "no default, no override: hidden by default",
			defaults:  map[string]bool{},
			overrides: map[string]bool{},
			want:      false,
		},
		{
			name:      "default only, enabled",
			defaults:  map[string]bool{field: true},
			overrides: map[string]bool{},
			want:      true,
		},
		{
			name:      "default only, disabled",
			defaults:  map[string]bool{field: false},
			overrides: map[string]bool{},
			want:      false,
		},
		{
			name:      "override only, no default: override still applies",
			defaults:  map[string]bool{},
			overrides: map[string]bool{field: true},
			want:      true,
		},
		{
			name:      "default true, override false: override wins",
			defaults:  map[string]bool{field: true},
			overrides: map[string]bool{field: false},
			want:      false,
		},
		{
			name:      "default false, override true: override wins the other direction",
			defaults:  map[string]bool{field: false},
			overrides: map[string]bool{field: true},
			want:      true,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := FieldVisibility(field, c.defaults, c.overrides)
			if got != c.want {
				t.Errorf("FieldVisibility(%q, %v, %v) = %v, want %v",
					field, c.defaults, c.overrides, got, c.want)
			}
		})
	}
}

// TestFieldVisibilityInternalOnlyNeverVisible is the requirement stated in the strongest terms:
// no combination of profile default and per-finding override may expose an internal_only field.
// Both maps here actively try to turn every internal_only field on, which is exactly the
// malformed-or-malicious database row the task describes -- report_profile_field and
// report_profile_field_override carry no CHECK stopping an internal_only key from being inserted
// with a true value.
//
// The loop walks internalOnlyFieldKeys itself rather than a copied list, so a fifth field added to
// that set later is covered automatically instead of waiting for someone to remember this test.
func TestFieldVisibilityInternalOnlyNeverVisible(t *testing.T) {
	for field := range internalOnlyFieldKeys {
		t.Run(field, func(t *testing.T) {
			defaults := map[string]bool{field: true}
			overrides := map[string]bool{field: true}
			if got := FieldVisibility(field, defaults, overrides); got {
				t.Errorf("FieldVisibility(%q, ...) = true, want false: "+
					"internal_only fields must never be visible", field)
			}
		})
	}
}

// TestFieldVisibilityInternalOnlyIgnoresAbsentMaps checks the same rule holds when neither map
// mentions the field at all, so the internal_only block is not accidentally implemented as "the
// override check catches it" -- it has to be the first thing this function looks at.
func TestFieldVisibilityInternalOnlyIgnoresAbsentMaps(t *testing.T) {
	for field := range internalOnlyFieldKeys {
		if got := FieldVisibility(field, nil, nil); got {
			t.Errorf("FieldVisibility(%q, nil, nil) = true, want false", field)
		}
	}
}
