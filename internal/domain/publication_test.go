// SPDX-License-Identifier: AGPL-3.0-only

package domain

import "testing"

// TestDerivePublicationState covers all four combinations of the two columns, per
// docs/data-model.md section 4.1, including the one with no real meaning.
func TestDerivePublicationState(t *testing.T) {
	revisionID := "01HQ8Z1J0000000000000000"

	cases := []struct {
		name                string
		publishedRevisionID *string
		hasPendingChanges   bool
		want                PublicationState
	}{
		{
			name:                "never published, no pending changes: the ordinary draft",
			publishedRevisionID: nil,
			hasPendingChanges:   false,
			want:                PublicationDraft,
		},
		{
			name:                "never published, pending changes set: the combination with no real meaning",
			publishedRevisionID: nil,
			hasPendingChanges:   true,
			want:                PublicationDraft,
			// docs/data-model.md section 4.1 resolves this with "qualquer": a finding that has
			// never been published cannot have changes pending relative to a publish that never
			// happened, so it stays draft regardless of what has_pending_changes says.
		},
		{
			name:                "published, no pending changes",
			publishedRevisionID: &revisionID,
			hasPendingChanges:   false,
			want:                PublicationPublished,
		},
		{
			name:                "published, pending changes",
			publishedRevisionID: &revisionID,
			hasPendingChanges:   true,
			want:                PublicationPublishedWithPendingChanges,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := DerivePublicationState(c.publishedRevisionID, c.hasPendingChanges)
			if got != c.want {
				t.Errorf("DerivePublicationState(%v, %v) = %q, want %q",
					c.publishedRevisionID, c.hasPendingChanges, got, c.want)
			}
		})
	}
}
