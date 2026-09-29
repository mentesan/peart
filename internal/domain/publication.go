// SPDX-License-Identifier: AGPL-3.0-only

package domain

// DerivePublicationState computes a finding's publication state from the two columns that decide
// it, exactly per the table in docs/data-model.md section 4.1. There is no state column: adding
// one would introduce a value that could disagree with these two, and the two are already the
// facts a publish transaction commits atomically together.
//
// publishedRevisionID is finding.published_revision_id, nil when the finding has never been
// published. Only its nilness matters here; the function has no use for which revision it is.
//
// The combination publishedRevisionID == nil, hasPendingChanges == true has no real meaning:
// "pending changes" describes drift from the last publish, and a finding that has never been
// published has no publish to have drifted from. docs/data-model.md section 4.1 already resolves
// this, with "qualquer" in the has_pending_changes column of the row where published_revision_id
// is NULL: the result is draft, the same as when has_pending_changes is 0.
//
// That combination is worth naming rather than treating as impossible, because it is not
// hypothetical: a working copy update handler that sets has_pending_changes on any edit, without
// separately checking whether the finding has ever been published, produces exactly this row on a
// brand new finding's first edit, before task 2.6 exists to prevent it. Resolving it as
// PublicationPublishedWithPendingChanges would be worse than merely wrong: it would claim a
// finding nobody has ever published has changes pending relative to something the client has never
// seen.
func DerivePublicationState(publishedRevisionID *string, hasPendingChanges bool) PublicationState {
	if publishedRevisionID == nil {
		return PublicationDraft
	}
	if hasPendingChanges {
		return PublicationPublishedWithPendingChanges
	}
	return PublicationPublished
}
