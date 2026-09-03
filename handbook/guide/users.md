# Users, roles, permissions

User management is administrator-only. There are two kinds of account, and the difference is a trust
boundary, not a preference.

## Internal accounts

Internal accounts are the pentesters and leads who work on the internal surface. An internal account has
a role (administrator or pentester), and **TOTP is mandatory**: the requirement lives in the database
schema, so no route, script or migration can create an active internal account without a second factor.
Recovery codes are issued for the second factor, stored only as hashes and invalidated on use; a lost
device is recovered through them or an administrator reset.

## Client accounts

Client accounts reach only the portal, read-only, to download their released reports. They are
password-based. The intended deployment sits behind an edge that can enforce a second factor
(for example Cloudflare Access), so a portal account is a lower-value credential by design: no internal
fields, no exploitation steps, read only.

## Inviting an account

There is no default credential. You invite an account, and PEART issues a single-use enrollment link the
person redeems to set their password and, for an internal account, enrol TOTP. The link is built from the
configured public URL of the right surface (the internal surface for an internal account, the portal for
a client), so it points where the person will actually reach the system. If that public URL is not
configured, PEART refuses to fabricate a link and hands you the raw token with an instruction, rather than
printing a host that would not resolve.

## Deactivating and deleting

An account can be deactivated (kept, but unable to sign in) or deleted. The protection against locking the
installation out of its last administrator lives on the server, which refuses the operation rather than
relying on the interface to predict it. Deleting an account is refused when it has history that must be
preserved (a lead assignment, finding authorship), so the interface offers the action and the server
decides.
