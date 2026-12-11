# SPDX-License-Identifier: AGPL-3.0-only

"""Tests for the rendering sidecar's own refusals.

Layer 2 of the SSRF defence lives here. Layer 1 is the network (PrivateNetwork=yes, IPAddressDeny=any,
and the compose network marked internal), guarded by render-isolation-guard; layer 3 is the job
directory mounted read-only on both installation paths, guarded by deployment-isolation-guard. Those
two are configuration, and a textual guard can prove configuration is present.

make_url_fetcher is code, and configuration cannot prove anything about it. It is what WeasyPrint calls
for every resource the HTML references, and that HTML is built from content a client gave us -- so this
function is what decides whether a hostile <img src> reaches the network, the cloud metadata endpoint,
or a file outside the job. It is also the layer that has to hold on the day one of the other two is
removed by mistake, which is the whole idea of defence in depth.

weasyprint is stubbed rather than installed. app.py touches it only inside functions, never at import
time, so a stand-in is enough -- and it is what lets check_version be tested at all, since the thing
under test is how app.py reacts to a version it finds.
"""

import contextlib
import http.client
import json
import mimetypes
import socket
import sys
import threading
import types
from pathlib import Path

import pytest


# What sys.modules and sys.path hold before the import below, so that the two tests further down
# can say the stand-in and the path entry did not outlive it. Captured at module level and not
# inside the loader because the subject is the state this module leaves behind for whatever pytest
# collects next, which is not something the loader can see.
_MISSING = object()
_WEASYPRINT_BEFORE = sys.modules.get("weasyprint", _MISSING)
_SYS_PATH_BEFORE = list(sys.path)


def _load_app():
    """Import render/app.py with a stand-in weasyprint, returning the module.

    The stand-in exists for the duration of that import and no longer, and the sys.path entry that
    makes the import resolve goes the same way. app.py binds `weasyprint` once, at its own import
    time, so the module this returns keeps the stand-in in its globals after the restore: that is
    why `app.weasyprint` is still the stand-in for every assertion below while sys.modules is not.

    Residency was the defect. The install was unconditional and nothing undid it, so every test
    module pytest collected afterwards in the same process inherited the stand-in, and
    render/test_fetcher.py had to displace and reimport modules to see the real renderer at all. An
    effect installed by a module body and never withdrawn makes the rest of the suite defend itself,
    and that defence is worth only as much as the collection order it was written against.
    """
    here = str(Path(__file__).resolve().parent)
    stub = types.ModuleType("weasyprint")
    stub.__version__ = "70.0"
    displaced = sys.modules.get("weasyprint", _MISSING)
    sys.modules["weasyprint"] = stub
    # pytest's prepend import mode already has this directory on sys.path, so the insert is normally
    # a no-op. It stays so that the function does not depend on who ran it, and it is withdrawn only
    # when it was this call that added it.
    added = here not in sys.path
    if added:
        sys.path.insert(0, here)
    try:
        import app  # noqa: PLC0415 - imported late, after the stand-in is in place

        return app
    finally:
        if displaced is _MISSING:
            del sys.modules["weasyprint"]
        else:
            sys.modules["weasyprint"] = displaced
        if added:
            sys.path.remove(here)


app = _load_app()

# The same two readings, taken the instant the import above returns. They are snapshots and not a
# live read inside the test for a reason the first version of this test measured: by the time pytest
# runs it, render/test_fetcher.py has been collected and has imported the real renderer, so a live
# `sys.modules.get("weasyprint")` answers the real module and the assertion fails against a state
# this module did not leave. What is being measured is the trace of this import, not the state of
# the process at some later moment.
_WEASYPRINT_AFTER = sys.modules.get("weasyprint", _MISSING)
_SYS_PATH_AFTER = list(sys.path)


@pytest.fixture
def job(tmp_path):
    """A resolved job directory with one asset in it, which is what render() passes the fetcher."""
    root = (tmp_path / "job0001").resolve()
    root.mkdir()
    (root / "index.html").write_bytes(b"<!doctype html><p>ok</p>")
    (root / "logo.png").write_bytes(b"\x89PNG\r\n\x1a\n")
    # .peart, not .bin: mimetypes knows .bin and answers application/octet-stream for it, so a test
    # written on .bin asserts the fallback value while never reaching the fallback. Found by mutation:
    # changing the default in app.py left that case green.
    (root / "blob.peart").write_bytes(b"\x00\x01\x02")
    return root


@pytest.fixture
def fetch(job):
    """Defence layer 2's policy, bound to that job directory.

    resolve_job_asset and not the fetcher object: the fetcher inherits from weasyprint.urls, which
    this module cannot import, because it loads app.py with a stand-in so that the gate needs neither
    WeasyPrint nor the native libraries under it. The seven refusals and the media-type decision live
    in the policy function for exactly that reason, and render/test_fetcher.py judges the response
    the fetcher builds from them, where the real renderer is available.
    """

    def resolve(url):
        return app.resolve_job_asset(url, job)

    return resolve


def file_url(path):
    """A file:// URL for a path, in the form WeasyPrint hands the fetcher."""
    return "file://" + str(path)


# --------------------------------------------------------------- the stand-in's lifetime

def test_the_stand_in_did_not_outlive_the_import():
    """sys.modules comes back to what it was, so nothing collected next inherits the stand-in.

    Identity and not equality: the question is whether the entry is the object that was there
    before. Both readings of "no trace" pass -- absent before and absent after, or the real renderer
    before and the same real renderer after -- because this module is not supposed to decide which
    of the two the process is in. It is also what render/test_fetcher.py now relies on: that module
    imports weasyprint plainly, so a stand-in left here would be the thing it imports.
    """
    assert _WEASYPRINT_AFTER is _WEASYPRINT_BEFORE, (
        f"the import left {_WEASYPRINT_AFTER!r} in sys.modules['weasyprint'], "
        f"where {_WEASYPRINT_BEFORE!r} was")


def test_the_path_entry_did_not_outlive_the_import():
    """The other half of the same rule, for the sys.path entry the import needed."""
    assert _SYS_PATH_AFTER == _SYS_PATH_BEFORE, (
        f"the import left sys.path as {_SYS_PATH_AFTER}, where it was {_SYS_PATH_BEFORE}")


# --------------------------------------------------------------- the job id


@pytest.mark.parametrize(
    "job_id,accepted",
    [
        ("abc", True),
        ("a" * 64, True),
        ("A-z_0", True),
        ("abc\n", False),
        ("ab/c", False),
        ("", False),
        ("a" * 65, False),
    ],
)
def test_the_job_id_class_is_anchored_at_the_absolute_end(job_id, accepted):
    """The class decides, and the end of the string is the end of the string.

    The case that gives this test its name is "abc\\n". Python's `$` matches at the end of the string
    or immediately before a trailing newline, so the pattern this replaced accepted that identifier
    while reading as though it could not. \\Z has no such second meaning.
    """
    assert (app.JOB_ID.match(job_id) is not None) is accepted, repr(job_id)


def test_a_trailing_newline_is_refused_before_the_directory_is_looked_at(tmp_path, monkeypatch):
    """Which ValueError comes back is what says where the refusal happened.

    Both identifiers below are unknown to the work root, so the only way to tell the class check
    from the directory check is the message. With `$` the newline one reached the directory check
    and came back as "unknown job", which is the same answer a legitimate identifier gets for a job
    that is not there: the refusal that exists for it never ran.
    """
    monkeypatch.setattr(app, "WORK_ROOT", tmp_path.resolve())
    with pytest.raises(ValueError) as refused:
        app.render("abc\n")
    assert str(refused.value) == "invalid job id", repr("abc\n")
    with pytest.raises(ValueError) as absent:
        app.render("abc")
    assert str(absent.value) == "unknown job", (
        "a well-formed identifier has to reach the directory check, or this test would pass on a"
        " validator that refuses everything")


# --------------------------------------------------------------- network schemes


@pytest.mark.parametrize("scheme", ["http", "https", "gopher", "ftp", "ws", "data"])
def test_network_schemes_are_refused(fetch, scheme):
    """Every scheme that is not file is refused, and the message names the scheme it refused.

    http and https are the ones a hostile <img src> would use; gopher and ftp are here because a
    refusal written as "anything but file" has to actually be that, not a list of the two obvious ones.
    """
    with pytest.raises(ValueError) as caught:
        fetch(f"{scheme}://169.254.169.254/latest/meta-data/")
    assert "blocked non-file url scheme" in str(caught.value)
    assert scheme in str(caught.value)


def test_a_url_with_no_scheme_is_refused(fetch):
    """A bare path has no scheme, which is not file either."""
    with pytest.raises(ValueError) as caught:
        fetch("/etc/passwd")
    assert "blocked non-file url scheme" in str(caught.value)


# --------------------------------------------------------------- the host component


def test_file_url_with_a_host_is_refused(fetch, job):
    """file://host/path is a remote read in file clothing, and is refused by the host component."""
    with pytest.raises(ValueError) as caught:
        fetch(f"file://evil.example{job / 'index.html'}")
    assert "blocked file url with a host component" in str(caught.value)


@pytest.mark.parametrize("prefix", ["file://", "file://localhost"])
def test_an_empty_host_and_localhost_are_both_local(fetch, job, prefix):
    """Both spellings of "no host" are accepted, because the code treats them as local on purpose."""
    resolved, _ = fetch(prefix + str(job / "index.html"))
    assert resolved.read_bytes() == b"<!doctype html><p>ok</p>"


# --------------------------------------------------------------- the path


def test_a_path_that_does_not_exist_is_refused(fetch, job):
    """resolve(strict=True) is what turns a missing file into a refusal rather than a later surprise."""
    with pytest.raises(ValueError) as caught:
        fetch(file_url(job / "absent.png"))
    assert "asset not found" in str(caught.value)


def test_an_absolute_path_outside_the_job_is_refused(fetch, tmp_path):
    """The plainest escape: name a file somewhere else entirely."""
    outside = tmp_path / "outside.txt"
    outside.write_text("secret")
    with pytest.raises(ValueError) as caught:
        fetch(file_url(outside))
    assert "blocked asset outside the job root" in str(caught.value)


def test_a_path_that_climbs_out_and_back_is_refused(fetch, job, tmp_path):
    """Out and back again, which is what proves the comparison happens after resolve and not before.

    Spelled as a path inside the job that walks up past it: normpath-style string handling would
    collapse this into something that looks contained, and the refusal has to survive that.
    """
    outside = tmp_path / "outside.txt"
    outside.write_text("secret")
    climbing = job / ".." / "outside.txt"
    with pytest.raises(ValueError) as caught:
        fetch(file_url(climbing))
    assert "blocked asset outside the job root" in str(caught.value)


def test_a_symlink_inside_the_job_pointing_out_is_refused(fetch, job, tmp_path):
    """The one an attacker would actually try, and the reason the code resolves before comparing.

    The link lives inside the job directory, so every check that works on the path as written sees a
    contained file. Only resolve(strict=True) followed by is_relative_to sees where it goes.
    """
    outside = tmp_path / "outside.txt"
    outside.write_text("secret")
    link = job / "innocent.txt"
    link.symlink_to(outside)
    assert link.is_symlink() and link.exists(), "the fixture must be a working link, or this proves nothing"

    with pytest.raises(ValueError) as caught:
        fetch(file_url(link))
    assert "blocked asset outside the job root" in str(caught.value)


def test_a_symlink_inside_the_job_pointing_inside_is_allowed(fetch, job):
    """The other side of the same check: a link that stays inside is not the thing being refused."""
    link = job / "alias.html"
    link.symlink_to(job / "index.html")
    resolved, _ = fetch(file_url(link))
    assert resolved.read_bytes() == b"<!doctype html><p>ok</p>"


def test_a_directory_is_refused(fetch, job):
    """A directory resolves and is contained, so only the regular-file check stops it."""
    inner = job / "assets"
    inner.mkdir()
    with pytest.raises(ValueError) as caught:
        fetch(file_url(inner))
    assert "asset is not a regular file" in str(caught.value)


def test_the_job_root_itself_is_refused(fetch, job):
    """is_relative_to is true for the root itself, so this is the regular-file check again."""
    with pytest.raises(ValueError) as caught:
        fetch(file_url(job))
    assert "asset is not a regular file" in str(caught.value)


# --------------------------------------------------------------- the success path


def test_a_contained_file_is_returned_with_its_mime_type(fetch, job):
    """The success path: a readable handle on the right bytes, and the type guessed from the name."""
    resolved, mime = fetch(file_url(job / "logo.png"))
    assert mime == "image/png"
    assert resolved.read_bytes() == b"\x89PNG\r\n\x1a\n"


def test_an_unknown_extension_falls_back_to_octet_stream(fetch, job):
    """Unknown type is a default and not a refusal, which is what the code chose.

    The extension has to be one mimetypes genuinely does not know, or the assertion is about the guess
    and not about the fallback. See the fixture's own comment for how that was caught.
    """
    assert mimetypes.guess_type("x.peart")[0] is None, "the fixture's extension became known; pick another"
    resolved, mime = fetch(file_url(job / "blob.peart"))
    assert mime == "application/octet-stream"
    assert resolved.read_bytes() == b"\x00\x01\x02"


def test_a_percent_encoded_name_is_decoded(fetch, job):
    """unquote is in the code, so a name WeasyPrint escaped has to come back to the real one."""
    (job / "a b.png").write_bytes(b"\x89PNG\r\n\x1a\n")
    resolved, mime = fetch(file_url(job / "a%20b.png"))
    assert mime == "image/png"
    assert resolved.name == "a b.png"


# --------------------------------------------------------------- the version floor


@pytest.mark.parametrize("version", ["69.9", "69.0", "0", "1.2.3"])
def test_check_version_exits_below_the_floor(monkeypatch, version):
    """ADR 0005's floor is 70.0, and a fix that never reaches the installation does not exist."""
    monkeypatch.setattr(app.weasyprint, "__version__", version, raising=False)
    with pytest.raises(SystemExit) as caught:
        app.check_version()
    assert "70.0 or newer is required" in str(caught.value)
    assert version in str(caught.value)


@pytest.mark.parametrize("version", ["70.0", "70.1", "71.0", "100.0", "70.0b1"])
def test_check_version_accepts_the_floor_and_above(monkeypatch, version):
    """Equal passes, newer passes, and a trailing suffix does not drag it below."""
    monkeypatch.setattr(app.weasyprint, "__version__", version, raising=False)
    app.check_version()


def test_check_version_refuses_a_missing_version(monkeypatch):
    """getattr's default is "0", so a weasyprint with no __version__ is below the floor, not above."""
    monkeypatch.delattr(app.weasyprint, "__version__", raising=False)
    with pytest.raises(SystemExit):
        app.check_version()


# --------------------------------------------------------------- starting up without a resolver


@pytest.fixture
def resolver_refuses(monkeypatch):
    """Both reverse-lookup calls made fatal, so a lookup during start-up cannot pass unnoticed.

    Patching the socket module app.py imported also reaches http.server, because it is the same
    module object: that is what lets one fixture cover the path where app.py does the lookup by hand
    and the path where HTTPServer.server_bind does it. gethostbyaddr is patched beside getfqdn
    because getfqdn is a wrapper around it, so a start-up that called the inner function directly
    would otherwise slip through a test that only watched the outer one.
    """

    def refuse(*args, **kwargs):
        raise AssertionError("the sidecar asked a resolver for a name while starting up")

    monkeypatch.setattr(app.socket, "getfqdn", refuse)
    monkeypatch.setattr(app.socket, "gethostbyaddr", refuse)


@contextlib.contextmanager
def serving(server):
    """Run a server in a thread for the length of the block, and take it down afterwards."""
    thread = threading.Thread(target=server.serve_forever, daemon=True)
    thread.start()
    try:
        yield server
    finally:
        server.shutdown()
        server.server_close()
        thread.join(timeout=5)


def listening_socket():
    """A socket already bound and listening, which is the shape systemd hands over."""
    passed = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
    passed.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
    passed.bind(("127.0.0.1", 0))
    passed.listen(8)
    return passed


def build_server(inherited):
    """One of the two construction paths, both answering on an ephemeral loopback port."""
    if not inherited:
        return app.Server(("127.0.0.1", 0), app.Handler)
    passed = listening_socket()
    return app.Server((app.LISTEN_HOST, app.LISTEN_PORT), app.Handler, inherited=passed)


def get(port, path="/healthz"):
    """One request over loopback by address, so the client resolves nothing either."""
    connection = http.client.HTTPConnection("127.0.0.1", port, timeout=5)
    try:
        connection.request("GET", path)
        response = connection.getresponse()
        return response.status, response.getheader("Server"), json.loads(response.read())
    finally:
        connection.close()


@pytest.mark.parametrize("inherited", [False, True], ids=["without activation", "on a handed socket"])
def test_it_serves_though_no_resolver_answers(resolver_refuses, inherited):
    """The centre of task THE-SIDECAR-STARTS-WITHOUT-ASKING-DNS: start-up asks no resolver.

    Both paths, because they used to pay separately: one wrote the lookup out, the other inherited it
    from HTTPServer.server_bind, and a fix to either one alone left the other standing. The assertion
    is that the process answers a request, not merely that it constructed, because answering is what
    an installation waits for.

    This test does not depend on the machine's resolver, which is the point. The defect was measured
    at 35.0s on one development machine and 0.0s on another, and where it costs most -- a service
    with PrivateNetwork=yes and IPAddressDeny=any -- there is no resolver to be fast.
    """
    with serving(build_server(inherited)) as server:
        status, server_header, body = get(server.server_port)
    assert status == 200
    assert body["status"] == "ok"
    # Trailing space and all: version_string joins server_version with sys_version, which this
    # handler blanks, and that is what the header has always been. Asserted as a whole rather than by
    # absence of the address, so a header that started carrying the start-up identity fails here
    # whatever value it carried.
    assert server_header == "peart-render ", (
        "the Server header stopped coming from server_version, so start-up identity became observable"
    )
    assert server.server_name not in server_header


@pytest.mark.parametrize("inherited", [False, True], ids=["without activation", "on a handed socket"])
def test_the_server_identity_comes_from_the_socket(resolver_refuses, inherited):
    """server_name and server_port stay defined, from the address the socket really holds.

    They are still set because BaseHTTPRequestHandler's own machinery may read them; what changed is
    where the value comes from. server_name is now the address rather than a name, and the only
    reader of either field in the standard library is CGIHTTPRequestHandler.run_cgi, which this
    sidecar does not use.
    """
    server = build_server(inherited)
    try:
        host, port = server.socket.getsockname()[:2]
        assert server.server_name == host
        assert server.server_port == port
        assert server.server_address == (host, port)
    finally:
        server.server_close()
