# SPDX-License-Identifier: AGPL-3.0-only
"""Defence layer 2 against the real WeasyPrint, which is the only place these can be judged.

render/test_app.py loads app.py with a stand-in weasyprint, so the gate needs neither the renderer
nor the native libraries under it, and that is a deliberate decision this file does not reverse. It
also means that module cannot say anything about the base class the fetcher now inherits from, about
the response it builds, or about what the renderer's own fetch() does with a refusal. Those are the
properties this file measures, and it skips where the real renderer is absent.

Importing weasyprint.urls runs weasyprint/__init__.py, which imports the text layer and so needs
pango: there is no way to reach the real urls module without a full install. Hence the skip, and
hence `make check-render` does not run this file. It runs where render/.venv is, which is where
internal/report's own end-to-end runs too.
"""

import importlib.util
import os
import sys
from pathlib import Path
from urllib import request

import pytest


def _import_real_weasyprint():
    """Return the real weasyprint module, or None.

    sys.modules is cleared of any weasyprint first and restored afterwards, because test_app.py
    installs a stand-in there at import time and collection order decides who runs first. The module
    objects this returns keep working after the restore: urls.py binds __version__ and LOGGER at
    import, so it does not read sys.modules again.
    """
    displaced = {name: mod for name, mod in sys.modules.items()
                 if name == "weasyprint" or name.startswith("weasyprint.")}
    for name in displaced:
        del sys.modules[name]
    try:
        import weasyprint
        import weasyprint.urls  # noqa: F401 - imported for the attribute access below
        return weasyprint
    except Exception:
        return None
    finally:
        for name, mod in displaced.items():
            sys.modules[name] = mod


weasyprint = _import_real_weasyprint()
if weasyprint is None:
    # Absent renderer is a skip on a contributor's machine and a failure where the switch says the
    # renderer is supposed to be there. Same decision, same variable and the same reason as the Go
    # half in internal/sidecargate, whose package comment carries it; the name is repeated as a
    # literal here because Python cannot import that constant, and nothing verifies the repetition.
    if os.environ.get("PEART_REQUIRE_SIDECAR", ""):
        pytest.fail(
            "the real weasyprint is not importable here and PEART_REQUIRE_SIDECAR is set, so this "
            "run requires it: these are the only assertions this tree has about defence layer 2 "
            "against the real renderer, and a module that skips itself reports success without "
            "having tested anything. `make sidecar-proofs` builds the environment they need, and "
            "pango has to be on the machine for the import to succeed at all",
            pytrace=False,
        )
    pytest.skip("the real weasyprint is not importable here", allow_module_level=True)


def _load_app_with_real_weasyprint():
    """Import render/app.py against the real renderer, under a name test_app.py does not use."""
    saved = {name: mod for name, mod in sys.modules.items()
             if name == "weasyprint" or name.startswith("weasyprint.")}
    sys.modules["weasyprint"] = weasyprint
    sys.modules["weasyprint.urls"] = weasyprint.urls
    try:
        spec = importlib.util.spec_from_file_location(
            "app_against_real_weasyprint", Path(__file__).resolve().parent / "app.py")
        module = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(module)
        return module
    finally:
        for name in ("weasyprint", "weasyprint.urls"):
            if name in saved:
                sys.modules[name] = saved[name]
            else:
                del sys.modules[name]


app = _load_app_with_real_weasyprint()


@pytest.fixture
def job(tmp_path):
    """A resolved job directory with one asset, which is what render() passes the fetcher."""
    root = (tmp_path / "job0001").resolve()
    root.mkdir()
    (root / "index.html").write_bytes(b"<!doctype html><p>ok</p>")
    (root / "logo.png").write_bytes(b"\x89PNG\r\n\x1a\n")
    (root / "blob.peart").write_bytes(b"\x00\x01\x02")
    return root


@pytest.fixture
def fetcher(job):
    """The fetcher object itself, built the way render() builds it."""
    return app.make_url_fetcher(job)


def file_url(path):
    """A file:// URL for a path, in the form WeasyPrint hands the fetcher."""
    return "file://" + str(path)


BLOCKED_URL = "http://169.254.169.254/latest/meta-data/"


# --------------------------------------------------------------- what the object is

def test_the_fetcher_declares_the_three_constructor_decisions(fetcher):
    """The three arguments this layer is built with are contract, so they are measured and not read.

    allowed_protocols and fail_on_errors are only observable as the attributes the base class stores
    from them, because the code paths that consult them are the base class's own: the first in the
    fetch this class overrides, the second in the renderer's module-level fetch, which has its own
    test below. allow_redirects is different and is checked by its effect, since the base class only
    installs the redirect handler when it is true.
    """
    assert isinstance(fetcher, weasyprint.urls.URLFetcher)
    assert fetcher._allowed_protocols == ["file"]
    assert fetcher._fail_on_errors is True
    installed = [type(h).__name__ for h in fetcher.handlers]
    assert "HTTPRedirectHandler" not in installed, (
        f"allow_redirects must stay False, and the base class installed a redirect handler: {installed}")


# --------------------------------------------------------------- the inherited doors

def test_the_inherited_open_lands_in_this_layer_and_not_on_the_network(fetcher):
    """The door the base class adds, and the reason a class is acceptable where a closure was safe.

    URLFetcher is a urllib OpenerDirector with HTTP, HTTPS, FTP and data handlers installed on it, so
    the object carries machinery the closure did not. open() is one of the two public ways in, and it
    delegates to self.fetch, which is overridden here: the refusal that comes back is this layer's
    own message, which is only possible if the override and not the base class answered.
    """
    with pytest.raises(ValueError) as caught:
        fetcher.open(BLOCKED_URL)
    assert "blocked non-file url scheme" in str(caught.value)
    assert "http" in str(caught.value)


def test_the_inherited_open_refuses_a_request_object_too(fetcher):
    """open() has a second shape: a urllib Request, which the base class unpacks before delegating."""
    with pytest.raises(ValueError) as caught:
        fetcher.open(request.Request(BLOCKED_URL))
    assert "blocked non-file url scheme" in str(caught.value)


def test_calling_the_object_lands_in_this_layer_too(fetcher):
    """__call__ is the other public door, and it is the one WeasyPrint itself uses."""
    with pytest.raises(ValueError) as caught:
        fetcher(BLOCKED_URL)
    assert "blocked non-file url scheme" in str(caught.value)


def test_no_door_of_the_object_produced_a_request(fetcher, monkeypatch):
    """Refusing is not the same as refusing without trying, and this is the half that says so.

    The base class's route to the network is super().open, which reaches the installed handlers. If
    any path here reached it, this counter would move: the assertion is that all three doors refuse
    before a handler is ever asked to open anything.
    """
    reached = []
    monkeypatch.setattr(weasyprint.urls.request.OpenerDirector, "open",
                        lambda self, *a, **kw: reached.append(a))
    for call in (lambda: fetcher(BLOCKED_URL),
                 lambda: fetcher.fetch(BLOCKED_URL),
                 lambda: fetcher.fetch(file_url("/etc/passwd"))):
        with pytest.raises(ValueError):
            call()
    assert reached == [], f"the object reached the base class's opener {len(reached)} time(s)"


# --------------------------------------------------------------- the response

def test_a_contained_file_comes_back_as_a_response_with_its_media_type(fetcher, job):
    """The success path, in the type WeasyPrint 70.0 requires and 68.0 already accepted."""
    response = fetcher(file_url(job / "logo.png"))
    assert isinstance(response, weasyprint.urls.URLFetcherResponse)
    assert response.content_type == "image/png"
    try:
        assert response.read() == b"\x89PNG\r\n\x1a\n"
    finally:
        response.close()


def test_an_unknown_extension_falls_back_to_octet_stream_in_the_response(fetcher, job):
    """The media-type fallback survives the move into the response's headers."""
    response = fetcher(file_url(job / "blob.peart"))
    try:
        assert response.content_type == "application/octet-stream"
        assert response.read() == b"\x00\x01\x02"
    finally:
        response.close()


def test_the_headers_parameter_of_the_parent_signature_is_ignored(fetcher, job):
    """The parent's fetch carries headers for HTTP requests; this layer never leaves the machine.

    This is what the old test about timeout and ssl_context judged: those two moved to the
    constructor when the closure became a class, and headers is the parameter the signature carries
    now. Passing something a request would use has to change nothing.
    """
    response = fetcher.fetch(file_url(job / "index.html"), headers={"Range": "bytes=0-1"})
    try:
        assert response.read() == b"<!doctype html><p>ok</p>"
    finally:
        response.close()


# --------------------------------------------------------------- refusal is fatal

def test_a_refusal_through_the_renderers_own_fetch_is_fatal(fetcher):
    """fail_on_errors=True is only observable here, inside the function the renderer calls.

    With it false, weasyprint.urls.fetch turns a refusal into URLFetchingError, which the renderer
    catches to warn and carry on, and the report comes out with the resource missing. With it true
    the refusal becomes FatalURLFetchingError, which derives from BaseException and stops the render.
    ADR 0005 makes layer 1 the primary defence, so a refusal here means layer 1 failed, and a client
    report missing an image after a security control fired is worse than one that does not arrive.
    """
    with pytest.raises(weasyprint.urls.FatalURLFetchingError) as caught:
        with weasyprint.urls.fetch(fetcher, BLOCKED_URL):
            pass
    assert "Error fetching" in str(caught.value)
    assert not isinstance(caught.value, weasyprint.urls.URLFetchingError), (
        "a fatal refusal must not be the warning class, which is what lets the render continue")


def test_a_successful_fetch_through_the_renderers_own_fetch_is_accepted(fetcher, job):
    """The other half: the renderer's assertion about the return type has to pass.

    This is the assertion that refuses the dict form in 70.0, and the reason this ticket exists.
    """
    with weasyprint.urls.fetch(fetcher, file_url(job / "logo.png")) as response:
        assert response.read() == b"\x89PNG\r\n\x1a\n"


def test_render_converts_a_fatal_refusal_into_the_sidecars_own_failure(tmp_path, monkeypatch):
    """A fatal refusal has to arrive at the handler as something `except Exception` can see.

    FatalURLFetchingError derives from BaseException, so without the conversion in render() the
    refusal escapes do_POST, skips log_render_failure and leaves the caller with a closed connection
    instead of the 500 it knows how to read. The message carries no URL on purpose: that is
    caller-influenced content, and log_render_failure writes what it is given.
    """
    work = (tmp_path / "work").resolve()
    job_id = "01M9DZM3A27YQMG7K158BNAE81"
    job_dir = work / job_id
    job_dir.mkdir(parents=True)
    (job_dir / "index.html").write_bytes(
        b'<!doctype html><img src="' + BLOCKED_URL.encode() + b'">')
    monkeypatch.setattr(app, "WORK_ROOT", work)

    with pytest.raises(app.BlockedResource) as caught:
        app.render(job_id)
    assert "refused by the fetcher allowlist" in str(caught.value)
    assert "169.254.169.254" not in str(caught.value), "the refused URL must not reach the log line"
    assert isinstance(caught.value, Exception), "the handler's own except Exception has to see it"
