# SPDX-License-Identifier: AGPL-3.0-only

"""The sidecar's own ceiling on how much it renders at once.

Its own file, and not an addition to test_app.py, for a merge reason worth stating: the branch for
task THE-SIDECAR-STARTS-WITHOUT-ASKING-DNS appends its own server-construction helpers to the end of
that file, and appending a second block there would have produced either a textual conflict or two
definitions of the same helpers once both land.

What is proved here is the bound docs/security-verification.md now claims: POST /engagements/{id}/
reports is synchronous in the request, so a flood of authenticated submissions would be a flood of
renders if nothing capped them. _slots caps them, and this measures the cap instead of trusting the
constant.

app.render is replaced rather than driven for real: the subject is the semaphore around it, not
WeasyPrint. A real render would make this slow, and slow is what makes a test like this get deleted.
"""

import http.client
import json
import sys
import threading
import time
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

# How many submissions to fire: comfortably more than the ceiling, so that what settles inside is the
# ceiling and not the number asked for.
SUBMISSIONS = 6

# How long to let the count settle, and how long to wait for it to. Generous on purpose: too short
# reads a number that had not finished growing, which is the one way this test could pass while the
# cap was broken.
SETTLE = 0.3
PATIENCE = 10.0


class deepBacklogServer(app.Server):
    """app.Server with a listen backlog larger than the number of submissions fired at once.

    socketserver's default is five and this test fires six connections simultaneously, so under CPU
    contention the accept loop drains the queue slower than the callers fill it, the backlog
    overflows, and the kernel resets a connection. That lands in statuses as a ConnectionResetError
    and reads as "not every submission was served", which blames the ceiling for an artefact of the
    harness.

    Measured, not guessed: socketserver.TCPServer.request_queue_size is 5 and SUBMISSIONS is 6.

    The teardown was blamed first and disproved, and that is written here because ConnectionResetError
    in this test sends anyone to look at the shutdown before anything else, it being the intuitive
    cause. The first hypothesis was that tearing the server down after an expired join reset a request
    still in flight. It was implemented and it measured worse: one failure in eight runs before it,
    three in sixteen after it, under the same deliberate load. What ruled it out was not the rate but
    the evidence, which is cheaper to reread than to rediscover: the caller threads had already
    finished, carrying the reset as their result, so the server was still up when the reset happened.
    With the backlog raised instead, none in forty runs under that same load.

    The backlog is not the subject of the test, so it is raised here, in a subclass that lives in this
    file, rather than worked around in an assertion or changed in app.Server.

    Not changed in app.Server because of what the deployment paths actually do, and the distinction
    matters: under socket activation the sidecar is handed a listening socket and never binds, so the
    standard library's backlog never applies; under Compose there is no activation, app.py binds for
    itself (see its own server_bind, and TestSidecarStillBindsItsOwnPortWithoutActivation), and the
    five is live in production. What keeps five enough there is the ceiling on the calling side:
    report generation goes through report.Queue, whose workers parameter bounds how many renders run
    at once, and cmd/peart/serve.go fixes reportQueueWorkers = 2. Two against five, on both paths.
    Raising that constant above five is what would make this a production problem on the Compose path.
    """

    request_queue_size = SUBMISSIONS * 4


class renderGate:
    """Counts how many renders are inside at once and holds every one of them until released."""

    def __init__(self):
        self.lock = threading.Lock()
        self.active = 0
        self.peak = 0
        self.release = threading.Event()
        self.completed = 0

    def render(self, job_id):
        with self.lock:
            self.active += 1
            self.peak = max(self.peak, self.active)
        # Held until the test has read a settled count. Bounded, so a broken cap fails the assertion
        # rather than hanging the suite.
        self.release.wait(timeout=PATIENCE)
        with self.lock:
            self.active -= 1
            self.completed += 1
        return b"%PDF-1.4 stub"

    def settled_active(self):
        """The number inside once it has stopped changing, or whatever it was when patience ran out."""
        deadline = time.monotonic() + PATIENCE
        last, stable_since = None, time.monotonic()
        while time.monotonic() < deadline:
            with self.lock:
                now = self.active
            if now != last:
                last, stable_since = now, time.monotonic()
            elif time.monotonic() - stable_since >= SETTLE:
                return now
            time.sleep(0.01)
        return last


def submit(port, job_id, statuses, index):
    """One POST /render, recording its status by position."""
    connection = http.client.HTTPConnection("127.0.0.1", port, timeout=PATIENCE * 3)
    try:
        connection.request("POST", "/render", body=json.dumps({"job_id": job_id}),
                           headers={"Content-Type": "application/json"})
        statuses[index] = connection.getresponse().status
    except Exception as exc:  # noqa: BLE001 - recorded, so a failed thread reads as a failed assertion
        statuses[index] = repr(exc)
    finally:
        connection.close()


@pytest.fixture
def gate(monkeypatch):
    """app.render replaced by the counting gate, undone by monkeypatch however the test ends."""
    instrument = renderGate()
    monkeypatch.setattr(app, "render", instrument.render)
    return instrument


class submissionRun:
    """The server under test and the callers fired at it, so one teardown owns both."""

    def __init__(self, server):
        self.server = server
        self.callers = []
        self.statuses = []

    def fire(self, count):
        """Start count concurrent submissions, each recording its own status by position."""
        self.statuses = [None] * count
        self.callers = [
            threading.Thread(target=submit, args=(self.server.server_port, f"job{i:04d}", self.statuses, i))
            for i in range(count)
        ]
        for caller in self.callers:
            caller.start()


@pytest.fixture
def serving(gate):
    """A running server, and the one place that takes it down, however the test ends.

    A fixture rather than a `try` inside the test, because the guarantee is structural: pytest runs
    this teardown whether the test returns, fails an assertion, or raises. It had been positional,
    and the position was wrong -- an assertion failing on the ceiling propagated past the joins, the
    shutdown and the close, which were all in a later block. What that left behind is a listener
    still open and a thread alive for the rest of the process, and app.render's semaphore is module
    scope in a single pytest process, so the next test could start while the previous renders were
    still leaving. A real ceiling failure could then drag an unrelated second failure after it, which
    is the same confusion, from the other side, that this file was fixed for once already.

    The order in teardown is the order the property needs: release the gate first, so the renders
    being held can finish and the callers can come back; then join them; only then take the listener
    down. Doing it the other way resets whatever is still in flight.
    """
    server = deepBacklogServer(("127.0.0.1", 0), app.Handler)
    thread = threading.Thread(target=server.serve_forever, daemon=True)
    thread.start()
    run = submissionRun(server)
    try:
        yield run
    finally:
        gate.release.set()

        # A caller that never comes back is said as itself, which was the gain of the fix that
        # raised the backlog and is not given up here. The join is generous and nothing can hang
        # behind it for ever: the gate's own wait is bounded by PATIENCE and each connection carries
        # a timeout. Reported after the shutdown, so the shutdown is unconditional.
        stuck = []
        for i, caller in enumerate(run.callers):
            caller.join(timeout=PATIENCE * 6)
            if caller.is_alive():
                stuck.append(i)

        server.shutdown()
        server.server_close()
        thread.join(timeout=PATIENCE)

        assert not stuck, (
            f"submissions {stuck} never came back, so the server could not be taken down without "
            f"resetting them. This is about this test's own shutdown, not about the ceiling: the "
            f"statuses were {run.statuses}"
        )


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


def test_the_ceiling_is_two(gate):
    """The number docs/security-verification.md states, pinned so the sentence cannot drift from it.

    Separate from the measurement below on purpose: the measurement asserts that the semaphore binds
    at whatever MAX_CONCURRENCY says, and would stay green if someone raised it. This is what fails
    when the value and the document disagree.
    """
    assert app.MAX_CONCURRENCY == 2


def test_no_more_than_the_ceiling_renders_at_once(gate, serving):
    """Six submissions, and only MAX_CONCURRENCY of them are ever inside render at the same time.

    The count is read after it stops changing rather than at an instant: a cap of two and a cap of
    four both pass through two on the way up, so a peak sampled early proves nothing. What settles is
    the cap, because every render inside is held and the rest are blocked on the semaphore.

    The server's whole lifetime belongs to the `serving` fixture, including the release of the gate,
    so this body is only the measurement. An assertion failing here leaves nothing behind.
    """
    serving.fire(SUBMISSIONS)

    settled = gate.settled_active()
    assert settled == app.MAX_CONCURRENCY, (
        f"{settled} renders were inside at once with {SUBMISSIONS} submitted and a ceiling of "
        f"{app.MAX_CONCURRENCY}: the semaphore is not bounding what the document says it bounds"
    )

    gate.release.set()
    for caller in serving.callers:
        caller.join(timeout=PATIENCE * 6)

    assert gate.peak <= app.MAX_CONCURRENCY, (
        f"the peak was {gate.peak}, above the ceiling of {app.MAX_CONCURRENCY}"
    )
    assert serving.statuses == [200] * SUBMISSIONS, (
        f"not every submission was served: {serving.statuses}. The third submission is meant to wait "
        f"for a slot, not to be refused: a queue, not a rejection"
    )
    assert gate.completed == SUBMISSIONS
