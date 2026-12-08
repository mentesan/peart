# Security policy

PEART is a security tool that hosts third-party vulnerability data. We take reports seriously and
respond quickly.

## How to report

Use GitHub's private security advisory channel, under **Security, Report a vulnerability**, in this
repository. If you prefer email, write to `<mentesan@gmail.com>`.

**Do not open a public issue for a vulnerability.** Reports are not discussed publicly before a fix
is available.

Include, as far as you can: the affected version, a description of the impact, reproduction steps,
and what you consider the worst realistic consequence. A proof of concept helps, but is not
required.

## What to expect

| Stage                                 | Target time                     |
| ------------------------------------- | ------------------------------- |
| Acknowledgement of receipt            | 3 business days                 |
| Initial assessment and triage         | 10 business days                |
| Fix, or a fix plan with a date        | 45 calendar days                |
| Coordinated public disclosure         | Once the fix is available       |

If there is no answer within the acknowledgement window, try the other channel before considering
unilateral disclosure.

## Disclosure and credit

We publish a security advisory for every fixed vulnerability that affects a released version, with a
description, the affected versions, the fixed version, and a temporary mitigation where one exists.

We request a CVE for vulnerabilities that affect released versions and have real security impact.

The reporter is credited in the advisory, unless they ask otherwise.

## Scope

In scope is any flaw in this repository's code, in the deployment artefacts published here, or in
the default configuration the project ships.

Out of scope, and declared as limitations in `docs/security.md`, section 13:

- the database being in cleartext, with disk encryption on the host being the operator's
  recommendation;
- the system not defending against the host operator or the installation's administrator;
- the absence of protection against volumetric denial of service, which is the reverse proxy's and
  the infrastructure's responsibility;
- operating system hardening, TLS, firewall and network segmentation;
- the behaviour of an installation that disabled default controls through explicit configuration.

A report pointing out that one of these limitations exists will be closed with a reference to this
document. A report showing that one of them is worse than we declare is welcome and will be treated
as a documentation failure, at the very least.

## Supported versions

Only the latest released version receives security fixes.

## Dependencies

The project follows its own dependencies' security advisories, the rendering sidecar's included. A
vulnerability in a dependency that affects PEART is treated as a PEART vulnerability: we publish an
advisory and release a version with the fixed dependency.

The minimum WeasyPrint version is verified at run time, and not merely declared, because an upstream
fix that does not reach the installation is a fix that does not exist.
