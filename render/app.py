"""PEART PDF rendering sidecar.

Stateless WeasyPrint wrapper. It has no database access, no encryption key and, by deployment, no
route to the network. See docs/security.md section 6 and docs/adr/0005-weasyprint-em-sidecar-
isolado.md.

Why a service and not the WeasyPrint CLI: the CLI offers no injection point for a custom
url_fetcher, and the fetcher allowlist is one of the three defence layers required for this
component.

Three layers, none of them sufficient alone:

  1. The HTML handed to this process cannot contain an external reference at all, because the
     content is restricted Markdown with raw HTML disabled and images limited to internal
     references. This is the primary defence.
  2. The url_fetcher below rejects everything outside the job directory. It is NOT the primary
     defence: CVE-2025-68616 showed this layer failing silently once already, through an HTTP
     redirect that the custom fetcher never revalidated.
  3. The process has no network route, enforced by compose.yaml and by the systemd unit.

PDF metadata normalisation is deliberately not done here. It happens once on the Go side after the
PDF is received, so that there is a single tested place responsible for it.
"""

import http.server
import json
import mimetypes
import os
import re
import socketserver
import sys
import threading
from pathlib import Path
from urllib.parse import unquote, urlparse

import weasyprint

MIN_VERSION = (68, 0)

WORK_ROOT = Path(os.environ.get("PEART_RENDER_WORK", "/work")).resolve()
LISTEN_HOST = os.environ.get("PEART_RENDER_HOST", "0.0.0.0")
LISTEN_PORT = int(os.environ.get("PEART_RENDER_PORT", "8090"))
AUTH_TOKEN = os.environ.get("PEART_RENDER_TOKEN", "")
MAX_CONCURRENCY = int(os.environ.get("PEART_RENDER_CONCURRENCY", "2"))

# Job identifiers come from the application, never from a user. Validated anyway: this is the only
# path component we accept, and a traversal here would reach outside the work root.
JOB_ID = re.compile(r"^[A-Za-z0-9_-]{1,64}$")

_slots = threading.BoundedSemaphore(MAX_CONCURRENCY)


def parse_version(raw: str) -> tuple:
    """Return the leading numeric components of a version string."""
    parts = []
    for chunk in raw.split("."):
        match = re.match(r"^\d+", chunk)
        if not match:
            break
        parts.append(int(match.group()))
    return tuple(parts)


def check_version() -> None:
    """Refuse to start on a WeasyPrint older than the minimum required by ADR 0005.

    An upstream security fix that never reaches the installation is a fix that does not exist,
    so this is enforced at runtime and not merely declared in requirements.txt.
    """
    raw = getattr(weasyprint, "__version__", "0")
    current = parse_version(raw)
    if current < MIN_VERSION:
        want = ".".join(str(n) for n in MIN_VERSION)
        sys.exit(f"weasyprint {want} or newer is required, found {raw}")


def make_url_fetcher(job_root: Path):
    """Build a fetcher that can only read files inside the current job directory.

    Every network scheme is refused. file:// outside the job root is refused. No redirect can be
    followed because no request ever leaves this function.
    """

    def fetcher(url, timeout=10, ssl_context=None):  # noqa: ARG001 - WeasyPrint's signature
        parsed = urlparse(url)
        if parsed.scheme != "file":
            raise ValueError(f"blocked non-file url scheme: {parsed.scheme!r}")
        if parsed.netloc not in ("", "localhost"):
            raise ValueError("blocked file url with a host component")

        target = Path(unquote(parsed.path))
        try:
            resolved = target.resolve(strict=True)
        except OSError as exc:
            raise ValueError("asset not found") from exc
        if not resolved.is_relative_to(job_root):
            raise ValueError("blocked asset outside the job root")
        if not resolved.is_file():
            raise ValueError("asset is not a regular file")

        mime, _ = mimetypes.guess_type(resolved.name)
        return {"file_obj": resolved.open("rb"), "mime_type": mime or "application/octet-stream"}

    return fetcher


def render(job_id: str) -> Path:
    """Render <work>/<job_id>/index.html into <work>/<job_id>/out.pdf and return the output path."""
    if not JOB_ID.match(job_id):
        raise ValueError("invalid job id")

    job_root = (WORK_ROOT / job_id).resolve()
    if not job_root.is_relative_to(WORK_ROOT) or not job_root.is_dir():
        raise ValueError("unknown job")

    source = job_root / "index.html"
    if not source.is_file():
        raise ValueError("job has no index.html")

    output = job_root / "out.pdf"
    document = weasyprint.HTML(
        filename=str(source),
        base_url=job_root.as_uri() + "/",
        url_fetcher=make_url_fetcher(job_root),
    )
    document.write_pdf(target=str(output))
    return output


class Handler(http.server.BaseHTTPRequestHandler):
    """Minimal JSON endpoint. No framework on purpose: fewer dependencies, smaller attack surface."""

    server_version = "peart-render"
    sys_version = ""

    def log_message(self, fmt, *args):
        """Log to stderr without echoing request content."""
        sys.stderr.write("render %s %s\n" % (self.command, self.path))

    def _reply(self, status: int, payload: dict) -> None:
        body = json.dumps(payload).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.send_header("X-Content-Type-Options", "nosniff")
        self.end_headers()
        self.wfile.write(body)

    def do_GET(self):
        if self.path == "/healthz":
            self._reply(200, {"status": "ok", "weasyprint": weasyprint.__version__})
            return
        self._reply(404, {"error": "not found"})

    def do_POST(self):
        if self.path != "/render":
            self._reply(404, {"error": "not found"})
            return
        if AUTH_TOKEN and self.headers.get("X-Peart-Token") != AUTH_TOKEN:
            self._reply(401, {"error": "unauthorized"})
            return

        length = int(self.headers.get("Content-Length") or 0)
        if length <= 0 or length > 4096:
            self._reply(400, {"error": "bad request body"})
            return

        try:
            request = json.loads(self.rfile.read(length))
            job_id = str(request["job_id"])
        except (ValueError, KeyError, TypeError):
            self._reply(400, {"error": "bad request body"})
            return

        with _slots:
            try:
                output = render(job_id)
            except ValueError as exc:
                self._reply(400, {"error": str(exc)})
                return
            except Exception:
                # The detail stays in the container log. The caller gets a generic failure so that
                # nothing about the filesystem or the toolchain leaks upward.
                self.log_error("render failed for job %s", job_id)
                self._reply(500, {"error": "render failed"})
                return

        self._reply(200, {"job_id": job_id, "size_bytes": output.stat().st_size})


class Server(socketserver.ThreadingMixIn, http.server.HTTPServer):
    daemon_threads = True


def main() -> None:
    check_version()
    WORK_ROOT.mkdir(parents=True, exist_ok=True)
    server = Server((LISTEN_HOST, LISTEN_PORT), Handler)
    sys.stderr.write(
        f"peart-render listening on {LISTEN_HOST}:{LISTEN_PORT} "
        f"weasyprint={weasyprint.__version__} work={WORK_ROOT}\n"
    )
    server.serve_forever()


if __name__ == "__main__":
    main()
