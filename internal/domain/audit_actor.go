// SPDX-License-Identifier: AGPL-3.0-only

package domain

// AuditActor is who a state transition is attributed to, and from where.
//
// It exists because five transitions in the account store used to write the surface and the actor
// kind as literals -- "cli", "system" -- while being reachable from an administrator's HTTP
// request: the trail said the CLI had acted, as the system, with no actor at all. In a product
// whose audit trail is a selling point and has its own handbook page, that is a human action
// attributed to a machine (task THE-TRAIL-NAMES-WHO-ACTED).
//
// It is a type rather than two loose string parameters on purpose. The risk this change creates is
// passing the wrong id -- the affected account's instead of the administrator's -- and two adjacent
// strings of the same shape is exactly the signature that invites it. Going through a constructor
// makes the intent explicit at the call site and makes the CLI case impossible to express by
// accident.
//
// It lives here, and not beside the audit constants in the store, because the store's own interface
// in internal/auth has to name it and internal/auth cannot import the store -- the store already
// imports auth. domain sits below both, which is what makes this the only place the two can agree.
// The constructors that fill it belong to the store, where the vocabulary they use is defined.
type AuditActor struct {
	Surface string
	Kind    string
	// UserID is empty for a system actor, and an empty one is stored as NULL rather than as the
	// empty string: "no human did this" has to be distinguishable from "a human with no id".
	UserID string
	Label  string
}
