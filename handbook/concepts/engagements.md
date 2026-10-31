# Clients, engagements, assets

## Client

A client is a company you test for. It carries a display name (how it appears in the interface), a legal
name, an active flag, an optional logo, and a set of **contacts**. A contact has a name, role, email and
phone, and can be marked an **authorizer**: authorizers are the people who signed off on the test window
and appear on the report cover. A client cannot be deleted while any engagement still references it.

## Engagement

An engagement is one pentest against a client. Its **code** is assigned by the server in `YEAR-SEQ`
form and never changes. It carries a title, a test window with the timezone those hours are in, an
optional lead, source IPs that appear on the report, its **members** (the accounts allowed to work it),
the **frameworks** adopted for it, and the single **methodology** it is bound to.

The **lead is always one of the members**. That is a rule of the engagement and not of the screen: a save
that would leave an engagement with a lead who is not among its members is refused, and removing the
person who holds the lead without naming another is refused too. The practical consequence is an order of
use, and it runs the other way round from how it reads: mark the members first, then choose the lead among
them.

The **test window is not a pair of instants.** It is wall time as a person declared it,
`2026-07-31T09:00`, carrying no offset, plus the engagement's own **timezone**, an IANA zone identifier
such as `America/Sao_Paulo` or `UTC`, which is what gives those hours their meaning. The zone is checked
against the real IANA database, which the binary carries with it so that an install with no system
zoneinfo still validates, and that check is there because this label is printed beside the window in the
report the client receives: a label nothing ever compared against a real zone can say one thing while the
hours mean another. There is no client zone and no server zone in any of this. There is the one zone
chosen on the engagement.

Storing the window as wall time rather than as an instant is deliberate, and the zone is the reason: the
zone is precisely the field that gets corrected, and correcting it over stored instants would move the
printed hours, while over wall time it re-labels the same hours. The timestamps the system puts on its own
records, by contrast, are instants in UTC, and nothing a person declares is converted anywhere.

The engagement's **status** is an explicit lifecycle: `planning`, `in_progress`, `reporting`, `closed`.
Much of the portfolio view (the Panel) reads this status directly rather than guessing it. Access to an
engagement is scoped: a member sees the engagements they belong to, an administrator sees all, and every
query that touches engagement data enforces that scope rather than trusting a check a screen could
forget.

## Asset

An asset is a system in scope for the engagement, of a kind (web, REST API, and so on). Coverage and
findings are recorded against assets, so an asset with any published finding cannot be deleted without
losing that history, which PEART refuses. Assets are where the methodology meets the real target: you
work each technique against each asset, and record the result as coverage.

**Creating, editing and removing an asset is an administrator's action**, and the server is what refuses
it to anybody else. A pentester's screen does not offer the control, which saves a click into a refusal,
but that is a courtesy of the interface and never the protection: the route decides, whoever calls it and
however they call it.
