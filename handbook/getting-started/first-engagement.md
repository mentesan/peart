# Client, engagement, asset

**Creating the client, the engagement and the assets are all actions only an administrator can
take.** If that is not you, ask for the three to be in place before the work starts: an account
without the role stops at the first step of this path, not the third.

## Create the client

Start from Clients and add the company you are testing for: a display name (how it appears in the
interface) and a legal name. While you are here, add its contacts, and mark the ones who signed off on the
test window as authorizers, since authorizers appear on the report cover. You can come back to contacts
later; they are managed on the client.

## Create the engagement

Create an engagement for that client. It gets a code (`YEAR-SEQ`) assigned by the server, and you give it
a title and a test window. Choose the report locale here too, matching the client who will read the
report.

The window is wall time, as `2026-07-31T09:00`, and the **timezone** beside it is what those hours mean.
Pick the IANA zone the test actually ran in (`America/Sao_Paulo`, `UTC`), because that zone is the label
printed next to the window in the delivered report. Nothing is converted: changing the zone later
re-labels the same hours rather than moving them.

**Mark the members first, then choose the lead among them.** The lead has to be one of the members, so the
lead radio stays disabled on a row until you have checked that person as a member, and the server refuses
a save that would pair them otherwise. Access to the engagement is scoped to its members, so an account
that is not a member simply will not see it.

## Add assets

Add the assets in scope, each with its kind (web, REST API, and so on). Assets are what the methodology is
worked against and what coverage and findings are recorded on. With at least one asset in place, the
engagement is ready to work.

A finding belongs to an asset, so an engagement with none is an engagement where no finding can be
recorded yet. Get the assets in before the testing starts.

## Bind the methodology

Bind the engagement's methodology, one per engagement. This is what fills the cockpit with the steps and
techniques to work through, in execution order. Frameworks are a separate act and a different thing: you
adopt as many as the scope needs, and they are checklists to measure coverage against, not the plan. Next:
[the cockpit](cockpit.md).
