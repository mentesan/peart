# Authentication and 2FA

There is no default credential. On first access PEART requires you to create the administrator,
including enrolling the second factor, so an installation is never reachable with a shipped password.

## Passwords

Passwords are hashed with **Argon2id**, using the parameters from OWASP's Password Storage Cheat Sheet,
and stored in the standard PHC string format that carries the parameters and a per-password random salt
with the hash. `docs/security.md` states the rule by name: never a SHA of any variant, never a shared
salt.

## Two-factor authentication

The two surfaces treat the second factor differently, by design.

For **internal accounts**, TOTP (RFC 6238) is **mandatory**, and the requirement lives in the database
schema, not only in code: an active internal account without TOTP enabled is refused by the database,
so no CLI, migration or administrative script can create one. Internal TOTP secrets are encrypted at
rest with the installation's master identity, which the internal surface already holds.

For **portal (client) accounts**, the second factor is **optional** and enabled by the user. A
common deployment sits behind an edge that already enforces a second factor (for example Cloudflare
Access), so in-app TOTP is a convenience for deployments without one, not the primary gate. Portal
TOTP secrets are stored in cleartext, for the same architectural reason the database is: the portal
never holds the master identity, and encrypting a secret the verifying surface cannot decrypt would
make the second factor unrecoverable rather than safer. The compensating control is the same
LUKS-on-host boundary that covers the database, and a client account is by definition lower value:
it reads a delivered report, with no internal fields and no exploitation steps behind it.

## Recovery and rate limiting

Recovery codes are stored only as hashes and invalidated on use. Verification is rate-limited per
account. A lost internal device is recovered through the recovery codes or an administrator reset;
because internal TOTP is mandatory, that reset re-enrolls the factor rather than dropping it.

## The enrolment link

There is no default credential and no password set by an administrator on somebody's behalf, so every
way into an account for the first time, and every way back after a reset or a withdrawal, is one
mechanism: a single-use enrolment link. It is the same artefact whether it is called an invitation, a
password reset or a reactivation, and it has four properties.

**Single use.** Redeeming it marks it used in the same write that sets the password, and a used link is
refused for the same reason an unknown one is, with the same message: the refusal never tells the holder
which of the two it was.

**Time-limited.** A link stays redeemable for 72 hours from issuance. Short enough that one left in a
chat channel or an old email is not a standing risk, long enough that the invitee does not have to
coordinate with an administrator to use it the same day.

**Invalidated by a withdrawal of access.** Withdrawing an account's access cancels every link of that
account that has not been redeemed, in the same transaction that closes its sessions. Redeeming a link
activates an account, so a link outstanding at the moment of the withdrawal would have handed its holder
a way to undo the withdrawal with nobody else involved, and the same write would have erased the record
that it ever happened.

**Retired by a new issuance.** Issuing a link invalidates every unredeemed link of that account before
inserting the new one, so an account has at most one live link, the most recent. Somebody issues a second
link precisely when they are no longer sure who is holding the first, and two live credentials for one
account is a state nobody reaches without deciding to.

A link already redeemed keeps the date on which it was redeemed, through all of the above. That date is
when a person came in, and neither a withdrawal nor a later issuance is allowed to rewrite it.

For an account whose access was withdrawn, this link is the only way back: there is no reactivation
verb, and the API refuses one in so many words.

## Sessions

Sessions are shared in shape across both surfaces, with an inactivity timeout and an absolute timeout.
The defaults are one hour of inactivity and twelve hours absolute; both are configurable within bounds,
and the inactivity timeout cannot exceed a fixed maximum.
