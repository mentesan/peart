# Linking techniques and editing findings

## The editor

A finding is written in the finding editor: title, executive summary, technical description,
recommendation, severity and its CVSS vector, disposition, evidence, and the techniques it covers. The
editor writes a **working copy**; publishing it is a separate, deliberate step (see
[Findings](../concepts/findings.md#publication)).

## Linking techniques is what drives the mappings

Linking a finding to one or more techniques is the single most consequential edit, because the technical
mappings (WSTG, ASVS, CWE) and, through the crosswalk, the related compliance controls are **derived**
from the linked techniques, live. You do not tag mappings by hand; you link the techniques that cover the
finding and the Mappings card fills itself, updating if you change the links or the catalogue. A finding
with no technique linked carries no mappings and no compliance, which the findings list now shows at a
glance so the gaps are visible.

## Compliance controls, derived and curated

The compliance controls on a finding are derived from its CWE codes through the frozen crosswalk. An
expert can add, remove or refine a control on a finding; a curated finding shows a marker, and the
curated overrides freeze while the derived baseline stays live. The report checkpoint at release presents
these for a last review. None of this asks the pentester to tag anything; it rides on the technique links.

## Saving and publishing

Save writes your working copy. Publishing validates the required fields and creates an immutable revision
the client sees; it flushes your pending edits first, so a summary you just typed is considered rather
than refused as missing. Once published, a finding cannot be deleted, only superseded by a new revision.
