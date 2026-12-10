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
import traceback
from pathlib import Path
from urllib import request

import pytest


def _import_real_weasyprint():
    """Return the real weasyprint module, or the exception that stopped it from being imported.

    A plain import, since task THE-TEST-DOUBLE-DOES-NOT-OUTLIVE-ITS-IMPORT. render/test_app.py and
    render/test_concurrency.py install their stand-in only for as long as their own import of app.py
    lasts and withdraw it afterwards, each with a test of its own saying so, which is what makes
    sys.modules trustworthy here. What stood in this place was a displace-and-reimport whose
    correctness depended on collection order, and that defence is what a leaked effect forces on
    everything downstream of it.

    The exception is returned instead of discarded, and the reason is a measurement rather than a
    preference. This function used to end in `except Exception: return None`, so every failure
    reached the reader as absence, and the CI run of 2026-12-10 failed with "the real weasyprint is
    not importable here" on a runner whose own banner line above it read `weasyprint 70.0` and whose
    Go end-to-end proof had just rendered a PDF against that same renderer. What the function knew
    was that something raised; what it said was that nothing was installed, and those two ask
    different things of whoever reads the red.
    """
    try:
        import weasyprint
        import weasyprint.urls  # noqa: F401 - imported for the attribute access below
        return weasyprint, None
    except Exception as exc:  # noqa: BLE001 - the exception is the subject; see the docstring
        return None, exc


def _describe_import_failure(exc):
    """Return the type, the text and the innermost frame of an exception, on one line.

    The frame is the part that reaches further than type and text alone: a warning that
    render/pytest.ini's `filterwarnings = error` turns into an exception carries the warn() call
    site, not the import statement, so this is what names the library whose absence provoked it.
    Runner paths in CI output are accepted for that; they are paths of a machine that is thrown
    away, and the alternative is another red run that does not say what raised.
    """
    frames = traceback.extract_tb(exc.__traceback__)
    where = f", raised at {frames[-1].filename}:{frames[-1].lineno}" if frames else ""
    return f"{type(exc).__name__}: {exc}{where}"


def _renderer_is_absent(exc):
    """Report whether the exception means no weasyprint is installed, as opposed to a broken one.

    Absence has one shape and only one: the import system could not find the package. Anything else
    -- a native library that will not load, a warning this suite turns into an error, a package
    version that raises on import -- means the renderer is here and unusable, and those two want
    different things done about them.
    """
    if not isinstance(exc, ModuleNotFoundError):
        return False
    name = exc.name or ""
    return name == "weasyprint" or name.startswith("weasyprint.")


weasyprint, _import_failure = _import_real_weasyprint()
if weasyprint is None:
    _detail = _describe_import_failure(_import_failure)
    if _renderer_is_absent(_import_failure):
        _reading = ("the real weasyprint is not installed here, so there is nothing for these "
                    f"assertions to measure layer 2 against ({_detail})")
        _advice = ("`make sidecar-proofs` builds the environment they need, and pango has to be on "
                   "the machine for the import to succeed at all")
    else:
        _reading = ("the real weasyprint is installed here and raised while importing, so the "
                    f"renderer is present and unusable rather than absent ({_detail})")
        _advice = ("an installed renderer that does not import is the native libraries under it, a "
                   "warning this suite turns into an error through render/pytest.ini, or the "
                   "package itself; the type and the frame above say which, and none of the three "
                   "is fixed by building the environment again")
    # Absent renderer is a skip on a contributor's machine and a failure where the switch says the
    # renderer is supposed to be there. Same decision, same variable and the same reason as the Go
    # half in internal/sidecargate, whose package comment carries it; the name is repeated as a
    # literal here because Python cannot import that constant, and nothing verifies the repetition.
    if os.environ.get("PEART_REQUIRE_SIDECAR", ""):
        pytest.fail(
            f"{_reading}, and PEART_REQUIRE_SIDECAR is set, so this run requires it: these are the "
            "only assertions this tree has about defence layer 2 against the real renderer, and a "
            f"module that skips itself reports success without having tested anything. {_advice}",
            pytrace=False,
        )
    pytest.skip(_reading, allow_module_level=True)


def _load_app_with_real_weasyprint():
    """Import render/app.py against the real renderer, under a name test_app.py does not use.

    The install and the restore here are not the displacement that came out of the function above,
    and the difference is what each was for. This one states which weasyprint app.py binds at its
    own import time, which is the entire point of loading it a second time; the other defended
    against a stand-in some other module had left behind. It is a no-op on a tree where nothing
    leaks, and the day it stops being one the failure is this module's own rather than a question of
    who pytest collected first.
    """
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
