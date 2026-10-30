# Methodologies and techniques

## Technique

A technique is one thing you test for, with an objective, a procedure, the evidence it expects, a
statement of secure behaviour, and remediation guidance. Techniques are **global to the installation**:
they live in a catalogue shared across engagements, not copied into each one. Each technique carries
**mappings** to external standards (OWASP WSTG, OWASP ASVS, MITRE CWE), and those mappings are what let
a finding inherit CWE codes and, through the compliance crosswalk, related control frameworks. A
technique that carries no mapping contributes nothing to compliance, which is a signal worth seeing.

## Methodology

A methodology is an ordered set of **steps**, and each step links a set of techniques in position order.
It is the plan of what to test and in what sequence. An engagement binds **at most one** methodology, and
the cockpit renders its steps and techniques in that execution order. Binding another replaces it: an
engagement has one plan at a time, the way a pentest has one.

## A methodology is not a framework

The two words run together easily, and the product keeps them apart. A framework is a taxonomy of test
cases, published by somebody else (OWASP WSTG, OWASP ASVS) or derived from one for this installation. An
engagement adopts the frameworks its scope needs, several at a time, and what adopting one buys is the
coverage matrix: what the checklist expects, against what was actually covered here. A methodology is the
ordered plan this engagement executes, bound in the cockpit, and there is one of it.

The technique is what joins the two without making them the same thing. A technique carries its own
mappings to the external standards, so a methodology whose steps run techniques mapped to WSTG is a plan
aligned with WSTG; the plan is still not the checklist, and binding a different plan does not change
which standards a finding cites.

## Coverage

Coverage is the record of what you actually tested. For each technique against each asset, coverage
carries a status: `not_tested`, `tested_no_finding`, `tested_with_finding`, or `not_applicable`. Marking
something `not_tested` or `not_applicable` other than by default requires a reason, so a gap in coverage
is always explained rather than silent. Coverage is what the cockpit drives and what the engagement's
progress is measured against.

## Why techniques are the hinge

Because techniques carry the mappings, and coverage and findings are recorded against them, the
technique is the hinge between execution and reporting. Working a technique produces coverage; a finding
links to techniques; the links carry the mappings; the mappings drive the compliance controls in the
report. Get the technique links right and the rest derives itself.
