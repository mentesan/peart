# Audit trail

PEART keeps an audit trail because the product deliberately does not defend against its most privileged
actors, the host operator and the installation administrator. The trail does not stop them; it records
what happened, so an investigation has a truthful account.

## Insert-only

The audit trail is an **insert-only** table: the application never updates or deletes a row in it. An
audit record, once written, is not rewritten by the same system that wrote it, which is what lets it be
trusted as a record rather than a mutable view.

## What is audited, by rule

What gets audited is defined by a generative rule, not a list someone has to remember to extend. Every
event that changes security-relevant state is recorded, so a new action in one of those categories is
audited by construction rather than by someone remembering to add it. Authentication and authorization
decisions, changes to a finding's disposition, report release, and key destruction all land in the
trail.

## Identifiers, never content

The trail records identifiers and never content values. An audit record that copied a finding's text
would turn the audit table into a second, unencrypted copy of the most sensitive asset, so it records
which record changed and by whom, not what the text said. When an engagement is purged, the destruction
of its key is itself recorded, so the erasure leaves a trace even though the data it erased does not.
