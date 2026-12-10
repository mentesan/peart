# PDF rendering sidecar.
#
# WeasyPrint is not "pure Python": besides the interpreter it needs native libraries that pip does
# not install, notably Pango and HarfBuzz. That cost is the reason this component is isolated in
# its own image instead of living inside the Go binary. See ADR 0005.
#
# Pinned by digest, not by tag, docs/security.md section 12: a floating tag makes the build
# unreproducible and silently changes the runtime under you. This is the multi-platform index
# digest for python:3.12-slim, not one architecture's own manifest digest, so a multi-arch build
# still resolves the right image per platform. Refresh it with the registry API's own
# docker-content-digest response header, which names the index, not any one platform inside it:
#
#   scope='repository:library/python:pull'
#   token=$(curl -s "https://auth.docker.io/token?service=registry.docker.io&scope=$scope" | jq -r .token)
#   accept='application/vnd.oci.image.index.v1+json,application/vnd.docker.distribution.manifest.list.v2+json'
#   curl -sI -H "Authorization: Bearer $token" -H "Accept: $accept" \
#       "https://registry-1.docker.io/v2/library/python/manifests/3.12-slim" | grep -i docker-content-digest
FROM python:3.12-slim@sha256:229a2c5bfa27522db7815ea81f9bed70af17ccb9de9fc7ad142b1877b5830d36

# libharfbuzz-subset0 is loaded with allow_fail=True, so its absence does not raise: weasyprint's
# text/ffi.py warns instead, in a DeprecationWarning saying the library "will be required by future
# versions of WeasyPrint". Two reasons it is installed rather than left to that fallback. The warning
# is an exception wherever warnings are errors, which is how the sidecar's own suite reads it, so the
# optional library decides whether the renderer imports at all there. And when upstream makes it
# mandatory the fallback becomes a hard import error, which is the shape of surprise the move from
# the 68.0 floor to 70.0 already cost once.
RUN apt-get update && apt-get install --no-install-recommends -y \
        libpango-1.0-0 \
        libpangoft2-1.0-0 \
        libharfbuzz0b \
        libharfbuzz-subset0 \
        fonts-dejavu-core \
    && rm -rf /var/lib/apt/lists/*

WORKDIR /app

# --require-hashes refuses to install anything not listed by hash in requirements.txt, so a
# compromised index or a silently swapped wheel is rejected instead of installed. It also demands
# every dependency be hash-pinned, not only the one this file names directly, which is why
# requirements.txt carries the full resolved tree, not only weasyprint itself.
#
# --only-binary :all: is what makes that refusal reach the wheel, and the reason is measured, not
# inferred. requirements.txt lists the sdist's hash alongside every wheel's, because pip-compile
# resolves one entry per distribution. With a wheel hash rejected, pip does not stop: it falls back
# to the sdist, whose own hash in the same list is intact, and builds from source. Measured on
# 2026-12-09 against this very file with one character of the pillow wheel hash flipped: without the
# option the install exits 0 having downloaded pillow-13.0.0.tar.gz and compiled it; with the option
# it exits 1 naming the hash it got against the hashes it expected. So the control docs/security.md
# section 12 describes is the pair, and --require-hashes alone states a property it does not hold.
COPY requirements.txt .
RUN pip install --no-cache-dir --require-hashes --only-binary :all: -r requirements.txt

COPY app.py .

# Unprivileged. The container also runs with a read-only root filesystem and no network route;
# see compose.yaml.
#
# peart-work, gid 10001, is the shared group over the `work` volume, and it is this user's primary
# group rather than a supplementary one. Two reasons: everything this process creates in the job
# directory is then group-owned by the group the caller reads as, without depending on out.pdf
# inheriting it; and a numeric USER makes Docker skip the /etc/group lookup that would be the only
# way a supplementary group here took effect. The peart service joins the same gid through
# `group_add` in compose.yaml, since its image is distroless and has no shell to create a group with.
# The gid, not the name, is the contract: nothing resolves names across the two images.
RUN groupadd --system --gid 10001 peart-work \
    && useradd --system --uid 10001 --gid 10001 --no-create-home render
USER 10001:10001

ENV PEART_RENDER_WORK=/work \
    PEART_RENDER_PORT=8090

EXPOSE 8090

HEALTHCHECK --interval=30s --timeout=5s --retries=3 \
    CMD python -c "import urllib.request;urllib.request.urlopen('http://127.0.0.1:8090/healthz')"

ENTRYPOINT ["python", "app.py"]
