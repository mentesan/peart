# Methodologies and catalogs

## Catalogs are global

Techniques, methodologies and frameworks live in a catalogue that is global to the installation, not
per-engagement. You import a catalogue once and every engagement can adopt from it. This is why editing
a technique's mapping in the catalogue flows through to every finding that links it: there is one source,
not a copy per engagement.

## Importing a catalogue

A catalogue is imported from a file in the format the tooling under `tools/` produces (the technique and
methodology catalogues, and the framework provenance they declare). The import records the catalogue's
own provenance and licence, so a report can cite which version of each external standard the codes come
from. Because techniques carry mappings to WSTG, ASVS and CWE, a well-formed catalogue is what makes the
compliance derivation possible downstream.

## Binding a methodology, adopting frameworks

Two different acts, on two different screens, over two different kinds of thing in the catalogue.

An engagement binds one methodology, in the cockpit. That is what populates the cockpit's methodology
navigator with its steps and techniques, in execution order, so the pentester has a plan to work
through. Binding another replaces it; there is one plan at a time.

An engagement adopts frameworks, and can carry more than one when the scope needs it (for example a web
baseline plus an API-specific set). A framework is a checklist of test cases, and what it buys is the
coverage matrix rather than an order of work. [Methodologies and techniques](../concepts/methodologies.md)
is where the difference is set out.

## Keeping the catalogue honest

The catalogue is data, versioned, with declared provenance. When you propose a new technique or
methodology, it goes through the same discipline as any catalogue content: see
[Proposing a technique or methodology](../contributing/catalogs.md). The point is that what drives a
report is a citable, versioned catalogue, not ad-hoc text typed into one engagement.
