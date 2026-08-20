# Container image for cmd/peart and cmd/peart-portal, docs/security.md section 12: binaries built
# with -trimpath so no build-machine path leaks in, landing on a distroless runtime with no shell,
# no package manager and no root user -- nothing an attacker who reaches either process could pivot
# to. compose.yaml's peart-portal service overrides ENTRYPOINT to run the other binary from the
# same image; see its own comment for why one image, not two.
#
# Base images are pinned by digest, not by tag, for the same reason render/Dockerfile's own comment
# gives: a floating tag makes the build unreproducible and silently changes what you run. Refresh
# both with `docker manifest inspect <image>:<tag> -v` (or the registry API, see render/Dockerfile)
# and take the multi-platform index digest, never one architecture's own manifest digest, so
# multi-arch builds keep resolving the right image per platform.

FROM golang:1.26.5-trixie@sha256:87ffdb09b6a2e29ff910748b745395e8a0299aa80b7c0551cdca9b55e3fd2b3e AS build

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download

COPY . .

ARG VERSION=dev

# CGO_ENABLED=0 is not a hardening flag here, it is already true of everything go.mod requires
# (ADR 0004: modernc.org/sqlite is pure Go); GOFLAGS=-mod=readonly refuses to build against a
# go.sum that does not already cover what go.mod requires, instead of silently updating it.
ENV CGO_ENABLED=0 GOFLAGS=-mod=readonly
RUN go build -trimpath -ldflags "-X main.version=${VERSION}" -o /out/peart        ./cmd/peart
RUN go build -trimpath -ldflags "-X main.version=${VERSION}" -o /out/peart-portal ./cmd/peart-portal

# Every directory compose.yaml mounts a fresh named volume onto, pre-created and owned by the
# distroless runtime's own uid 65532. A brand new named Docker volume copies ownership (and any
# content) from whatever the image already has at that exact mount path the first time it is used;
# without this, an empty volume is created root-owned instead, and a distroless, shell-less runtime
# has no chown of its own to fix that after the fact -- the very first os.MkdirAll this codebase
# makes at runtime (Store.Open under db_path, or evidence/rendition/report writes under their own
# roots) fails "permission denied" on a completely fresh install, Docker or Kubernetes alike.
RUN mkdir -p /var/lib/peart/evidence /var/lib/peart/renditions /var/lib/peart/reports /var/lib/peart/logos \
    /var/lib/peart/avatars /var/lib/peart/installation /work \
    && chown -R 65532:65532 /var/lib/peart /work

FROM gcr.io/distroless/static-debian12:nonroot@sha256:f5b485ea962d9bd1186b2f6b3a061191539b905b82ec395de78cbfae51f20e35

COPY --from=build /out/peart /usr/local/bin/peart
COPY --from=build /out/peart-portal /usr/local/bin/peart-portal
COPY --from=build --chown=65532:65532 /var/lib/peart /var/lib/peart
COPY --from=build --chown=65532:65532 /work /work

# Already running as the image's own built in nonroot user (uid 65532); no USER directive needed.
# The internal surface is the default entrypoint, the more commonly run of the two in a plain
# `docker run`; compose.yaml's peart-portal service overrides this to run the other binary.
ENTRYPOINT ["/usr/local/bin/peart"]
CMD ["serve"]
