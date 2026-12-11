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
  2. The url_fetcher below rejects everything outside the job directory, and a refusal stops the
     render instead of dropping the resource. It is NOT the primary defence: CVE-2025-68616 showed
     this layer failing silently once already, through an HTTP redirect that the custom fetcher
     never revalidated.
  3. The process has no network route, enforced by compose.yaml and by the systemd unit.

PDF metadata normalisation is deliberately not done here. It happens once on the Go side after the
PDF is received, so that there is a single tested place responsible for it.
"""

import http.server
import io
import json
import mimetypes
import os
import re
import socket
import socketserver
import sys
import threading
from pathlib import Path
from urllib.parse import unquote, urlparse

import weasyprint

MIN_VERSION = (70, 0)

WORK_ROOT = Path(os.environ.get("PEART_RENDER_WORK", "/work")).resolve()
LISTEN_HOST = os.environ.get("PEART_RENDER_HOST", "0.0.0.0")
LISTEN_PORT = int(os.environ.get("PEART_RENDER_PORT", "8090"))
AUTH_TOKEN = os.environ.get("PEART_RENDER_TOKEN", "")
MAX_CONCURRENCY = int(os.environ.get("PEART_RENDER_CONCURRENCY", "2"))

# Job identifiers come from the application, never from a user. Validated anyway: this is the only
# path component we accept, and a traversal here would reach outside the work root.
#
# Anchored with \A and \Z, never with ^ and $, and that is the difference between an invariant this
# file declares and one it imposes. In Python `$` matches at the end of the string OR immediately
# before a trailing newline, so `^...$` accepted an identifier ending in one: the value passed the
# check written to reject it and reached log_render_failure, whose one line of stderr then held a
# newline nobody put there. The pair also means the same thing under any flag, where ^ and $ change
# meaning under re.MULTILINE. An invariant that holds almost always is worse than a narrow one that
# holds, because the next reader trusts it somewhere else.
JOB_ID = re.compile(r"\A[A-Za-z0-9_-]{1,64}\Z")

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


class BlockedResource(Exception):
    """Raised when defence layer 2 refused a resource and the render stopped because of it."""


def resolve_job_asset(url: str, job_root: Path):
    """Decide whether url names a readable regular file inside job_root, and with which media type.

    This is the whole policy of defence layer 2, and it lives outside the fetcher class on purpose:
    it depends on nothing but the standard library, so every refusal below is judged by the sidecar's
    own test suite with no renderer present. That is what lets render/requirements-test.txt stay free
    of WeasyPrint and of the native libraries underneath it.

    Every refusal raises ValueError, and the caller turns that into whatever the renderer expects.
    Returns the resolved path and the media type, the fallback included.
    """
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
    return resolved, mime or "application/octet-stream"


def make_url_fetcher(job_root: Path):
    """Build defence layer 2 as the extension point WeasyPrint documents.

    A class, and no longer a closure returning a dict. WeasyPrint 70.0 removed the dict form and,
    with it, the tolerant getattr on _fail_on_errors, so a plain function breaks on both paths: the
    success path on an assertion about the return type, and the refusal path inside the renderer's own
    handler block, which raises AttributeError and replaces the exception layer 2 meant to produce.
    Inheriting is what the upstream docstring points at, and it is also what makes the fatal-error
    flag a documented constructor parameter instead of a private attribute set by hand here, which is
    the thing that broke.

    The base class is a urllib OpenerDirector and installs proxy, HTTP, HTTPS, FTP, file and data
    handlers on itself. The route to any of them is super().open, reached only from inside the base
    class's own fetch, and nothing here calls either, so both public doors of the object, __call__ and
    open, land in the fetch below. allowed_protocols and allow_redirects narrow what the base class
    would open if that ever stopped being true, and layer 3 stays the one that guarantees there is no
    route at all.

    fail_on_errors=True makes a refusal stop the render instead of dropping the resource. ADR 0005
    makes layer 1 the primary defence and forbids any external reference in the HTML handed over, so
    a refusal here means layer 1 failed, and a client report missing an image after a security
    control fired is worse than a report that does not arrive.

    The class is declared inside this function and not at module level because that is what keeps
    every mention of weasyprint inside a function body: render/test_app.py imports this module with a
    stand-in, and a base class resolved at import time would demand the real renderer, and the native
    libraries under it, from the gate. Caching it in a module variable would be the other way to get
    there and is not worth a mutable global for one class object per render.
    """

    class JobURLFetcher(weasyprint.urls.URLFetcher):
        """Reads only regular files inside one job directory."""

        def fetch(self, url, headers=None):  # noqa: ARG002 - headers is the parent's signature
            resolved, mime = resolve_job_asset(url, job_root)
            return weasyprint.urls.URLFetcherResponse(
                url, body=resolved.open("rb"), headers={"Content-Type": mime}
            )

    return JobURLFetcher(allowed_protocols=["file"], allow_redirects=False, fail_on_errors=True)


def render(job_id: str) -> bytes:
    """Render <work>/<job_id>/index.html and return the PDF bytes.

    Nothing is written into the job directory. The caller prepared it and reads nothing back out of
    it, so this process needs no write permission anywhere under the data tree -- the deployment can
    mount the work root read-only, and the one process that interprets HTML derived from hostile
    content ends up with its own PrivateTmp as the only thing it can write to.

    That is also what removes the setgid the job directory used to need: a directory only this
    process reads needs group read, which the caller's own umask already produces, and no chmod
    asking the kernel for a bit RestrictSUIDSGID=yes denies.

    write_pdf is given a file object rather than a path so WeasyPrint streams into memory instead of
    a temporary file nobody would read twice. A report is a document, not an archive: the caller
    already held the whole thing in memory to normalise its metadata, so the ceiling here is the one
    that already existed, now paid on this side of the connection as well.
    """
    if not JOB_ID.match(job_id):
        raise ValueError("invalid job id")

    job_root = (WORK_ROOT / job_id).resolve()
    if not job_root.is_relative_to(WORK_ROOT) or not job_root.is_dir():
        raise ValueError("unknown job")

    source = job_root / "index.html"
    if not source.is_file():
        raise ValueError("job has no index.html")

    document = weasyprint.HTML(
        filename=str(source),
        base_url=job_root.as_uri() + "/",
        url_fetcher=make_url_fetcher(job_root),
    )
    buf = io.BytesIO()
    try:
        document.write_pdf(target=buf)
    except weasyprint.urls.FatalURLFetchingError as exc:
        # FatalURLFetchingError derives from BaseException, so do_POST's own `except Exception` never
        # sees it: the refusal would escape the handler, skip log_render_failure, and leave the caller
        # with a closed connection instead of the 500 it knows how to read. Converted here, and
        # deliberately without the renderer's message, which carries the refused URL and so carries
        # caller-influenced content this process writes nowhere (see log_message). The job id on the
        # log line is what an operator needs to find the staged HTML.
        raise BlockedResource("a resource was refused by the fetcher allowlist") from exc
    return buf.getvalue()


def log_render_failure(job_id: str, exc: BaseException) -> None:
    """Write the one line an operator needs when a render fails.

    Not through log_error, which this handler routes into a content-free line on purpose (see
    log_message). What goes out here is this process's own words: a job id already validated against
    JOB_ID, the exception's class, and its message. For the failure most likely on a fresh install,
    a PermissionError inside the shared job directory, that message carries the path -- which is the
    point, and is the sidecar's own state rather than anything the caller sent.
    """
    sys.stderr.write(f"render failed for job {job_id}: {type(exc).__name__}: {exc}\n")
    sys.stderr.flush()


class Handler(http.server.BaseHTTPRequestHandler):
    """Minimal JSON endpoint. No framework on purpose: fewer dependencies, smaller attack surface."""

    server_version = "peart-render"
    sys_version = ""

    def log_message(self, fmt, *args):
        """Log to stderr without echoing request content.

        Deliberately drops the format and its arguments: BaseHTTPRequestHandler calls log_error with
        the offending request line for a malformed request, and that is caller-controlled text this
        process has no reason to write anywhere. A render failure says what happened through
        log_render_failure below, which composes its own line instead of passing content through.
        """
        sys.stderr.write("render %s %s\n" % (self.command, self.path))

    def _reply_pdf(self, pdf: bytes) -> None:
        """Answer with the rendered document itself, which is what the caller asked for."""
        self.send_response(200)
        self.send_header("Content-Type", "application/pdf")
        self.send_header("Content-Length", str(len(pdf)))
        self.send_header("X-Content-Type-Options", "nosniff")
        self.end_headers()
        self.wfile.write(pdf)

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
                pdf = render(job_id)
            except ValueError as exc:
                self._reply(400, {"error": str(exc)})
                return
            except Exception as exc:
                # The caller still gets a generic failure: nothing about the filesystem or the
                # toolchain leaks upward. What changed is the local record, which named neither the
                # failure nor where it happened -- a PermissionError on the shared job directory, the
                # one an operator most needs to see, was indistinguishable from any other fault.
                log_render_failure(job_id, exc)
                self._reply(500, {"error": "render failed"})
                return

        self._reply_pdf(pdf)


# systemd hands the first passed descriptor in at 3, after stdin, stdout and stderr.
SD_LISTEN_FDS_START = 3


def inherited_socket():
    """Return the listening socket systemd passed in, or None when it passed none.

    Socket activation is what lets this process keep PrivateNetwork=yes and still be reachable. The
    socket is opened in the host's network namespace by peart-render.socket and handed over already
    listening; this process never binds, so its own namespace having a separate loopback stops
    mattering. Without it, the sidecar listens on its private loopback and the caller's connection to
    127.0.0.1 never arrives -- report generation fails on every bare-metal install.

    LISTEN_PID is checked because the variables are inherited by children too: a descriptor meant for
    this pid says nothing about a process it was not addressed to. Absent, the caller is not systemd
    (a test's own harness, say) and the descriptor is taken at its word.

    The family is stated rather than detected: auto-detection from a descriptor needs SO_DOMAIN,
    which Linux has and macOS does not, and the tests run here. peart-render.socket's own
    ListenStream is an IPv4 address, so this is what it passes.
    """
    listen_pid = os.environ.get("LISTEN_PID")
    if listen_pid is not None and listen_pid != str(os.getpid()):
        return None
    try:
        passed = int(os.environ.get("LISTEN_FDS", "0"))
    except ValueError:
        return None
    if passed < 1:
        return None
    return socket.socket(
        family=socket.AF_INET, type=socket.SOCK_STREAM, fileno=SD_LISTEN_FDS_START
    )


class Server(socketserver.ThreadingMixIn, http.server.HTTPServer):
    daemon_threads = True

    def __init__(self, address, handler, inherited=None):
        if inherited is None:
            super().__init__(address, handler)
            return
        # bind_and_activate=False so the base class neither binds nor listens: the descriptor handed
        # over is already doing both. The socket it creates anyway is closed and replaced.
        super().__init__(address, handler, bind_and_activate=False)
        self.socket.close()
        self.socket = inherited
        self._adopt_socket_address()

    def server_bind(self):
        """Bind, then set the same fields HTTPServer.server_bind sets, without its reverse lookup."""
        socketserver.TCPServer.server_bind(self)
        self._adopt_socket_address()

    def _adopt_socket_address(self):
        """Take server_address, server_name and server_port from the socket, asking no resolver.

        Both construction paths come through here, because both used to pay for the same lookup:
        HTTPServer.server_bind calls socket.getfqdn, and the socket-activation path, which never
        binds, wrote the call out by hand. Fixing either one alone left the other standing.

        No resolver, because this runs before the process answers anything, so a slow lookup is a
        slow render. Measured at 35.0s on one development machine and 0.0s on another: the first
        defect here that appears where the product is installed and not where it is written. It is
        worst exactly where it costs most, since the hardening that protects this sidecar
        (PrivateNetwork=yes, IPAddressDeny=any, a compose network marked internal) leaves a reverse
        lookup nowhere to go and nothing to do but wait out the resolver. The address the socket
        already holds needs nobody's answer.

        server_name becomes an address rather than a name, and nothing here reads it: the only
        reader in the standard library is CGIHTTPRequestHandler.run_cgi, filling SERVER_NAME for a
        CGI script. This sidecar serves from BaseHTTPRequestHandler, whose Server header comes from
        server_version, so no response changes.
        """
        host, port = self.socket.getsockname()[:2]
        self.server_address = (host, port)
        self.server_name = host
        self.server_port = port


def main() -> None:
    check_version()
    WORK_ROOT.mkdir(parents=True, exist_ok=True)
    inherited = inherited_socket()
    server = Server((LISTEN_HOST, LISTEN_PORT), Handler, inherited=inherited)
    where = (
        f"the socket systemd passed ({server.server_address[0]}:{server.server_port})"
        if inherited is not None
        else f"{LISTEN_HOST}:{LISTEN_PORT}"
    )
    sys.stderr.write(
        f"peart-render listening on {where} "
        f"weasyprint={weasyprint.__version__} work={WORK_ROOT}\n"
    )
    server.serve_forever()


if __name__ == "__main__":
    main()
