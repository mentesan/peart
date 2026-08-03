# PDF rendering sidecar.
#
# WeasyPrint is not "pure Python": besides the interpreter it needs native libraries that pip does
# not install, notably Pango and HarfBuzz. That cost is the reason this component is isolated in
# its own image instead of living inside the Go binary. See ADR 0005.
#
# Pin the base image by digest before tagging a release. A floating tag makes the build
# unreproducible and silently changes the runtime under you.
FROM python:3.12-slim

RUN apt-get update && apt-get install --no-install-recommends -y \
        libpango-1.0-0 \
        libpangoft2-1.0-0 \
        libharfbuzz0b \
        fonts-dejavu-core \
    && rm -rf /var/lib/apt/lists/*

WORKDIR /app

COPY requirements.txt .
RUN pip install --no-cache-dir -r requirements.txt

COPY app.py .

# Unprivileged. The container also runs with a read-only root filesystem and no network route;
# see compose.yaml.
RUN useradd --system --uid 10001 --no-create-home render
USER 10001

ENV PEART_RENDER_WORK=/work \
    PEART_RENDER_PORT=8090

EXPOSE 8090

HEALTHCHECK --interval=30s --timeout=5s --retries=3 \
    CMD python -c "import urllib.request;urllib.request.urlopen('http://127.0.0.1:8090/healthz')"

ENTRYPOINT ["python", "app.py"]
