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

Client accounts reach only the portal, where they read what has been published and released to their
own client and write exactly one thing, that client's fix declaration. They are password-based. The
intended deployment sits behind an edge that can enforce a second factor (for example Cloudflare
Access), so a portal account is a lower-value credential by design: no internal fields, no exploitation
steps, and no reach into the internal surface at all.

They are administered on the client they belong to, not on this screen. A portal account cannot exist
without a client, and revoking one is something you do at the end of an engagement, on that client -- so
the client's own edit drawer is where you invite one, see the ones that exist, revoke access, restore it,
and send a fresh activation link. This screen is internal accounts from end to end.

What the client's list shows is what revoking and reviewing turn on: the address, the name, whether
access is active, whether the person enrolled a second factor, and when they last signed in. A revoked
account stays in that list, marked revoked, because "was this client's access revoked?" is a question an
audit has to be able to answer, and an account that vanished answers it the same way as an account that
never existed.

**Revoking takes effect immediately, not at the person's next sign-in.** The portal checks the account on
every request and the revocation closes the sessions that are already open, so a browser signed in a
minute ago is signed out on its next click. You can revoke at the end of a meeting and close the laptop.

Re-sending the activation link closes that account's open sessions too, and the old link stops working.
That is deliberate: somebody re-sends a link precisely when they are no longer sure who is holding the
old one.

## Inviting an account

There is no default credential. You invite an account, and PEART issues a single-use enrollment link the
person redeems to set their password and, for an internal account, enrol TOTP. The link is built from the
configured public URL of the right surface (the internal surface for an internal account, the portal for
a client), so it points where the person will actually reach the system. If that public URL is not
configured, PEART refuses to fabricate a link and hands you the raw token with an instruction, rather than
printing a host that would not resolve.

## What the account list shows

An account is in one of **three** states, not two: active, awaiting enrolment, or deactivated. The screen
reads two columns to decide which, and the order is the contract: deactivated is the withdrawal date,
never the "can sign in" flag. That flag answers only whether the account can open a session right now,
and three different writes clear it -- inviting an account, resetting a lost second factor, and
withdrawing access. Two of those three are the ordinary path, so a screen that labelled on that flag
alone would call every new hire deactivated.

"Awaiting enrolment" covers both the person who has never enrolled and the person whose second factor an
administrator has just reset, and it covers both because nothing in the data tells them apart: the reset
clears the second factor and its secret, which leaves that account identical to one that never enrolled.
That is why the label is not "invitation pending", which would be true of the first and false of the
second.

Every row carries one button that issues an enrolment link, and it wears three names, because what
redeeming the link does depends on the state it is redeemed from. **Reset password**, on an active
account, sets a new password and leaves the second factor and the recovery codes alone. **Resend
invitation**, on an account awaiting enrolment, enrols it from scratch: password, a fresh second factor
and a new batch of recovery codes. **Reactivate**, on a deactivated account, is that same enrolment, and
it is the only way back in there is. In all three the account's open sessions end the moment the link is
issued, not when somebody redeems it, and issuing a link retires the one issued before it: an account has
at most one live link, the most recent.

Resetting the second factor is a separate button, for the person who lost the device rather than the
password, and it issues a link the same way -- so it too retires whatever link was outstanding.

Each row also shows what the account has to its name: the findings it created, broken down by class and
by effective severity rather than totalled into a score. Only a published finding whose engagement has a
released report is counted, and a finding declared a false positive or out of scope is not counted at
all, so the figure describes what held up rather than what was filed. It is derived on every read, which
is why a severity lowered next year lowers last year's figure, and why withdrawing a report takes its
findings back out with no bookkeeping anywhere. A deactivated account keeps its record.

## Withdrawing access and deleting

An account can have its access withdrawn, or be deleted outright. Withdrawing is the ordinary action, and
it does three things at once: every open session ends, every invitation or reset link already sent stops
working, and the account keeps its row, so everything it authored still names it.

There is no reactivation verb. The API refuses to set the "can sign in" flag back to true in so many
words, and the way back is the **Reactivate** button: a fresh enrolment link, issued after the
withdrawal, which the person redeems to set a new password, enrol a new second factor and receive a new
batch of recovery codes. A link issued before the withdrawal is not a way back, because the withdrawal
cancelled it.

**Withdrawing access is not taking somebody off an engagement.** They are two different actions, and the
withdrawal does not touch participation at all: the person stays a member of every engagement they were
on, and stays its lead if they were one, and that engagement's own roster shows them marked as
deactivated instead of hiding them. Taking somebody off an engagement is a change to that engagement's
members, made there.

The interface asks before withdrawing, and the confirmation says what else stops working. That is there
because a stray click costs a re-invitation: the link sitting in somebody's inbox stops working whether
or not it was the reason for the click.

The protection against locking the installation out of its last administrator lives on the server, which
refuses the operation rather than relying on the interface to predict it. Deleting an account is refused
when it has history that must be preserved (a lead assignment, finding authorship), so the interface
offers the action and the server decides.
