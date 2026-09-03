# Releasing a report and its language

## Generate, then release

Producing a deliverable is two steps, on purpose. First you **generate** a report for a milestone, which
runs a job and produces the file (through the isolated rendering sidecar). Then you **release** it, which
is the moment it becomes visible to the client through the portal. A generated report that is not
released is internal; only released reports reach the client, scoped to the client they belong to.

## The release checkpoint

Releasing runs a short review of the report's compliance mappings, finding by finding, before you
confirm. It is a review, not a gate: the DPO or lead passes an eye over the composed map and proceeds.
On release the report **freezes**, capturing the published finding revisions, the compliance mappings and
their provenance, and the remediation due dates as they stand, so the delivered report keeps stating what
it stated even as the findings keep evolving (see [Reports](../concepts/reports.md#what-release-freezes)).
Withdrawing and releasing again re-freezes from the current state.

## Language

A report is generated in the engagement's report locale (for example Portuguese or English). The locale
governs the report's own wording, including the compliance line and its provenance. Choose the locale to
match the client who reads it.

## Delivering to the client

The client reaches released reports through the portal, over an authenticated, scoped, TLS channel,
rather than by email. A report profile governs what the client's view shows. Each released milestone
(the official report, interim retest reports, the final report) is downloadable there, so the whole set
of deliverables lives in one controlled place instead of scattered attachments.
