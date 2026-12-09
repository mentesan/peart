// SPDX-License-Identifier: AGPL-3.0-only

package report_test

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/mentesan/peart/internal/sidecargate"
)

// sidecarPython finds an interpreter that can import weasyprint, preferring the deployment's own
// virtualenv. The sidecar is a Python process, and a Go test that pretends otherwise would only be
// testing itself.
//
// Finding none is a skip on a machine without the renderer and a failure where PEART_REQUIRE_SIDECAR
// says the renderer is supposed to be there. The decision and both wordings live in
// internal/sidecargate, with the reason, because render/test_fetcher.py takes the same one for the
// same cause and two places deciding it would be two answers.
func sidecarPython(t *testing.T) string {
	t.Helper()
	root := repoRoot(t)
	candidates := []string{filepath.Join(root, "render", ".venv", "bin", "python"), "python3", "python"}
	for _, candidate := range candidates {
		path, err := exec.LookPath(candidate)
		if err != nil {
			continue
		}
		// #nosec G204 -- the interpreter is one of this test's own three candidates, resolved through
		// LookPath; nothing here comes from outside the test.
		if err := exec.Command(path, "-c", "import weasyprint").Run(); err == nil {
			return path
		}
	}
	message, fatal := sidecargate.Verdict(candidates, sidecargate.Required())
	if fatal {
		t.Fatal(message)
	}
	t.Skip(message)
	return ""
}

// repoRoot walks up from the test's own directory until it finds the module file.
func repoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("working directory: %v", err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatalf("no go.mod above %s", dir)
		}
		dir = parent
	}
}

// sidecarLog collects what the sidecar wrote to stderr while still letting it through to the test's
// own output. Guarded because the process writes from its own goroutine-equivalent and the test reads
// while it runs.
type sidecarLog struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *sidecarLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *sidecarLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

// startSidecar runs render/app.py and stops it when the test ends, handing back what it writes to
// stderr. listener, when not nil, is handed over as the descriptor systemd would pass: LISTEN_PID has
// to name the process that ends up running Python, which is why this goes through a shell that sets it
// to its own pid and then execs -- the pid survives the exec, and nothing else can know it beforehand.
func startSidecar(t *testing.T, python string, listener *os.File, env []string) *sidecarLog {
	t.Helper()
	root := repoRoot(t)
	app := filepath.Join(root, "render", "app.py")

	var cmd *exec.Cmd
	if listener == nil {
		// #nosec G204 -- python is what sidecarPython resolved and app is this repository's own file.
		cmd = exec.Command(python, app)
	} else {
		// #nosec G204 -- same two, handed to a shell only so LISTEN_PID can name the process that
		// ends up being the interpreter, which nothing can know before the exec.
		cmd = exec.Command("/bin/sh", "-c", `LISTEN_PID=$$ exec "$0" "$1"`, python, app)
		cmd.ExtraFiles = []*os.File{listener}
	}
	log := &sidecarLog{}
	cmd.Env = append(os.Environ(), env...)
	cmd.Stderr = io.MultiWriter(os.Stderr, log)
	if err := cmd.Start(); err != nil {
		t.Fatalf("starting the sidecar: %v", err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	})
	return log
}

// healthzWithin asks until the sidecar answers or the deadline passes, and returns the status. The
// retry is for the interpreter's own start-up, not for the socket: with activation the socket is
// listening before the process exists, so a connection is accepted from the first attempt and the
// wait is only for an answer on it.
func healthzWithin(t *testing.T, addr string, limit time.Duration) int {
	t.Helper()
	deadline := time.Now().Add(limit)
	var last error
	for time.Now().Before(deadline) {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+"/healthz", nil)
		if err != nil {
			cancel()
			t.Fatalf("building the request: %v", err)
		}
		resp, err := http.DefaultClient.Do(req)
		cancel()
		if err == nil {
			status := resp.StatusCode
			// Nothing reads the body, and a close that fails on a response already read tells this
			// test nothing it could act on.
			_ = resp.Body.Close()
			return status
		}
		last = err
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("no answer on %s within %s: %v", addr, limit, last)
	return 0
}

// TestSidecarServesOnTheSocketItWasHanded is the sidecar's own half of the fix for a bare-metal
// install where report generation never worked: peart-render.service runs with PrivateNetwork=yes,
// so it has a loopback of its own, and a sidecar that binds 127.0.0.1 there is not the 127.0.0.1 the
// caller dials. The socket is opened outside that namespace and handed over instead, and this is
// what says the process accepts one when it is given one.
//
// What this cannot prove is systemd's side: there is no systemd on this machine. The handover is
// simulated the way systemd performs it -- descriptor 3, LISTEN_FDS, LISTEN_PID -- and the unit
// itself is verified by the operator on the first install.
func TestSidecarServesOnTheSocketItWasHanded(t *testing.T) {
	python := sidecarPython(t)

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("opening the socket to hand over: %v", err)
	}
	addr := listener.Addr().String()
	tcp, ok := listener.(*net.TCPListener)
	if !ok {
		t.Fatalf("listener is %T, want *net.TCPListener", listener)
	}
	handover, err := tcp.File()
	if err != nil {
		t.Fatalf("taking the descriptor to pass on: %v", err)
	}
	// File() hands back a duplicate, and the original has to go: two acceptors on one socket would
	// let this test answer its own request and pass over a sidecar that never started.
	if err := listener.Close(); err != nil {
		t.Fatalf("closing this side of the socket: %v", err)
	}
	// Closed when the test ends; the child holds its own descriptor for the same socket, and a
	// failure to close this side would say nothing about what the child answered.
	defer func() { _ = handover.Close() }()

	_ = startSidecar(t, python, handover, []string{
		"LISTEN_FDS=1",
		"PEART_RENDER_WORK=" + t.TempDir(),
		// Deliberately not the handed-over port: if the process ignored the descriptor and bound this
		// instead, the request below would find nothing answering on the socket this test holds.
		"PEART_RENDER_HOST=127.0.0.1",
		"PEART_RENDER_PORT=0",
	})

	if status := healthzWithin(t, addr, 30*time.Second); status != http.StatusOK {
		t.Errorf("GET /healthz on the handed-over socket = %d, want %d", status, http.StatusOK)
	}
}

// TestSidecarStillBindsItsOwnPortWithoutActivation is the other half: the Compose path, where no
// descriptor is passed and the sidecar opens the port itself. That path is unchanged and has to stay
// so -- the container shares a network with the caller, and there is nothing to hand over.
func TestSidecarStillBindsItsOwnPortWithoutActivation(t *testing.T) {
	python := sidecarPython(t)

	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("finding a free port: %v", err)
	}
	addr := probe.Addr().String()
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatalf("splitting %q: %v", addr, err)
	}
	if err := probe.Close(); err != nil {
		t.Fatalf("releasing the probe port: %v", err)
	}

	_ = startSidecar(t, python, nil, []string{
		"PEART_RENDER_WORK=" + t.TempDir(),
		"PEART_RENDER_HOST=127.0.0.1",
		fmt.Sprintf("PEART_RENDER_PORT=%s", port),
	})

	if status := healthzWithin(t, addr, 30*time.Second); status != http.StatusOK {
		t.Errorf("GET /healthz on the port the sidecar opened itself = %d, want %d", status, http.StatusOK)
	}
}
