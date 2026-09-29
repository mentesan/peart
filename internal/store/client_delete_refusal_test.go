// SPDX-License-Identifier: AGPL-3.0-only

package store

import (
	"context"
	"errors"
	"testing"
)

// TestDeleteClientNamesWhatIsHoldingIt is task THE-REFUSAL-NAMES-WHAT-IS-HOLDING-THE-CLIENT's own
// proof. Two foreign keys point at client with ON DELETE RESTRICT, and the refusal used to report
// both as "has engagements": SQLite reports the class of the violated constraint, never which key
// failed, so the old code was guessing and guessed the same way every time.
//
// Every case asserts WHICH error, never merely that there was one. A test that asserted "the delete
// was refused" would have been green throughout the defect, which is precisely how the defect
// survived: the refusal was always correct about refusing and wrong about why.
func TestDeleteClientNamesWhatIsHoldingIt(t *testing.T) {
	ctx := context.Background()

	tests := []struct {
		name    string
		arrange func(t *testing.T, s *Store, clientID string)
		want    error
	}{
		{
			name: "an engagement holds it",
			arrange: func(t *testing.T, s *Store, clientID string) {
				mustCreateEngagement(t, s, clientID)
			},
			want: ErrClientHasEngagements,
		},
		{
			// The case that used to lie. No engagement exists at all, and the operator was told to
			// go and look for engagements.
			name: "a portal account holds it, and there is no engagement anywhere",
			arrange: func(t *testing.T, s *Store, clientID string) {
				mustInvitePortalAccount(t, s, clientID, "ana@acme.example", "Ana", "tok-holds-1")
			},
			want: ErrClientHasPortalAccounts,
		},
		{
			name: "both hold it, engagement created first",
			arrange: func(t *testing.T, s *Store, clientID string) {
				mustCreateEngagement(t, s, clientID)
				mustInvitePortalAccount(t, s, clientID, "ana@acme.example", "Ana", "tok-holds-2")
			},
			want: ErrClientHasEngagements,
		},
		{
			// The same arrangement, built the other way round. The answer must not depend on the
			// order things were created in, which is what it would do if it came from whichever
			// constraint SQLite reached first.
			name: "both hold it, portal account created first",
			arrange: func(t *testing.T, s *Store, clientID string) {
				mustInvitePortalAccount(t, s, clientID, "ana@acme.example", "Ana", "tok-holds-3")
				mustCreateEngagement(t, s, clientID)
			},
			want: ErrClientHasEngagements,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newTestStoreWithSchema(t)
			c := mustCreateClient(t, s)
			tt.arrange(t, s, c.ID)

			err := s.DeleteClient(ctx, c.ID)
			if !errors.Is(err, tt.want) {
				t.Fatalf("DeleteClient error = %v, want %v", err, tt.want)
			}
			if _, err := s.GetClient(ctx, c.ID); err != nil {
				t.Errorf("the client is gone despite the refused delete: GetClient: %v", err)
			}
		})
	}
}

// TestDeleteClientWithNothingHoldingItSucceeds is the positive control, and it is declared here as
// one: without it, an implementation that refused every delete would pass every case above.
func TestDeleteClientWithNothingHoldingItSucceeds(t *testing.T) {
	ctx := context.Background()
	s := newTestStoreWithSchema(t)
	c := mustCreateClient(t, s)

	if err := s.DeleteClient(ctx, c.ID); err != nil {
		t.Fatalf("DeleteClient on a client nothing holds: %v", err)
	}
	if _, err := s.GetClient(ctx, c.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetClient after the delete = %v, want ErrNotFound", err)
	}
}
