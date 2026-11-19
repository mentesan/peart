# Behind an edge that authenticates

The deployment this handbook assumes for the portal is a tunnel with an identity edge: an edge
provider terminates TLS, authenticates the person against its own list of authorized identities, and
only then reaches the portal on the host's loopback port. The internal surface is not published that
way at all, and is reached over the consultancy's own restricted network.

[TLS and reverse proxy](tls.md) covers the mechanics: why a tunnel is a legitimate front for the
portal and not for the internal surface, and the two keys that tell PEART which address is the
client's. This page is about what the model changes once it is standing, which is four things, none of
them visible in a diff of a configuration file.

One sentence first, because the rest reads wrong without it. An edge that authenticates does not make
PEART's own second factor redundant. The edge decides who reaches the application; the application
decides who gets in. Somebody who reaches without getting in is still nobody. The two decisions also
answer to different people: the edge's list is administered by whoever runs the tunnel, the portal's
accounts by whoever runs the engagement, and those are not always the same person on the same day.

## Two access lists, and withdrawal is in both

An identity edge keeps its own list of who may pass. PEART keeps its own list of who has an account.
Deactivating the portal account does not remove the address from the edge, and removing it from the
edge does not deactivate the account. Each half answers a different question, and neither answers the
other's.

Withdrawing access at the end of an engagement is therefore two acts, not one. The order matters less
than the certainty that the second one did not get left for later.

The bad case is quiet, which is why it is worth writing down. Revoke the account and the person
disappears from the client's portal access list, so the screen an auditor looks at says access is
gone. The address is still on the edge's list, where nothing in PEART can see it or report it. Nobody
is being let into the application, because the account is revoked, but the half that was done is the
half that is visible, and the half that was not is the one that would have to be undone by hand on
the day somebody re-invites that address.

[Users, roles, permissions](../guide/users.md) covers the PEART half: where a client account is
administered, and the difference between revoking it and removing it.

## The invitation has an order

The enrolment link is redeemed on the portal, which is behind the edge. A person who is not on the
edge's list receives a valid link, follows it, and lands on the edge's own authentication screen.
They will report that the link is broken, and they will be right about everything except the cause.

The edge first, then the invitation. This is the one ordering in the model that produces a support
conversation rather than an error message, so it is the one worth knowing before the first client is
invited rather than after.

## The door the edge does not cover

A tunnel reaches the service from inside, so the portal does not need to listen anywhere a stranger
can reach. `config.example.yaml` ships `listen_addr: ":8081"`, which binds every interface, and that
is the right default for a host behind a local proxy. Behind a tunnel it is a second door: if the host
is reachable from a private network, a cloud VPC or the office LAN, there is a path to the portal that
never passes the edge, and the edge's authentication stops being a door and becomes a door and a half.
Bind the portal to the loopback address in this model, and let the tunnel be the only way in.

The scope of the edge's own policy is the same question asked at the other end. A policy defined for a
whole hostname covers everything served under it, including anything added later. A policy defined
path by path covers what it names, and whatever it does not name is reachable with no authentication
at all. That is not a hypothetical about the portal: it publishes six routes that need no session of
their own, because a person who cannot sign in yet still has to be able to try.

- `GET /healthz`
- `POST /auth/login`
- `POST /auth/totp`
- `POST /auth/enroll`
- `POST /auth/enroll/confirm`
- `DELETE /auth/session`

Each of those is rate limited by PEART and none of them leaks an engagement's content, so a path-based
policy that misses them is not an immediate disclosure. It is still the edge not covering the surface
it was put in front of, and the whole-hostname policy costs nothing extra.

## Trusted proxy is not optional in this model

Behind a tunnel the request reaches the service from the loopback, so the TCP peer is the same for
every client in the world. Without `trusted_proxies` and `trusted_proxy_header` configured, the
address PEART knows is that loopback address, for everybody.

That is not only a thinner audit trail. The portal's sign-in consults the per-account lockout and the
per-origin lockout before it checks the password, and the progressive delay starts at one second and
doubles with each consecutive failure, capped at fifteen minutes. With one origin shared by every
client, one client mistyping their password repeatedly locks out the others. It is not an attack and
it does not look like one: it is configuration that was never switched on, and the symptom arrives at
the consultancy as "the portal is down for us" from a client who did nothing.

So in this model the two keys are a requirement and not a refinement. [TLS and reverse
proxy](tls.md) has what they do, the exact shape, and the warning about what belongs on the list.
That warning is part of the instruction and not a footnote to it: anything on `trusted_proxies` can
name any client address it likes, so listing a peer you do not control hands that power to whoever
does.

The per-account limit on the second factor does not degrade the same way, because it is keyed by the
account's address and not by the network one. That is a reason to configure the keys, not a reason to
think half the limiting survives without them: the sign-in is the step a client reaches first.
