// SPDX-License-Identifier: AGPL-3.0-only

package report_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mentesan/peart/internal/domain"
	"github.com/mentesan/peart/internal/report"
)

// The job directory is the one place two users meet: peart writes the HTML and the assets, and
// peart-render, a different user, reads them and writes out.pdf back. Every test in this file is about
// that meeting.
//
// What none of them prove is the separation itself. They run as a single user, so they say the shared
// path works and that the modes are the ones declared; they do not say that peart-render can see what
// peart wrote. That is verified by the operator on the first install, which is what the verifying page
// now asks for.
const sidecarTestToken = "job-dir-token"

// startRealSidecar hands a listening socket to render/app.py and returns the address it answers on and
// the log it writes. It is the real process, not a double: the defect this file exists for survived
// every green run precisely because the sidecar was always an httptest stand-in.
func startRealSidecar(t *testing.T, workRoot string) (string, *sidecarLog) {
	t.Helper()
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
	if err := listener.Close(); err != nil {
		t.Fatalf("closing this side of the socket: %v", err)
	}
	t.Cleanup(func() { _ = handover.Close() })

	log := startSidecar(t, python, handover, []string{
		"LISTEN_FDS=1",
		"PEART_RENDER_WORK=" + workRoot,
		"PEART_RENDER_TOKEN=" + sidecarTestToken,
	})
	if status := healthzWithin(t, addr, 30*time.Second); status != http.StatusOK {
		t.Fatalf("the sidecar never became healthy: /healthz = %d", status)
	}
	return addr, log
}

// renderableDocument is the smallest document that still exercises an asset, because the asset is half
// of what the shared directory carries.
func renderableDocument() report.Document {
	return report.Document{
		Sections: []report.SectionKey{report.SectionCover, report.SectionFindingsDetail},
		Cover: report.Cover{
			ClientName:      "Cliente",
			EngagementTitle: "Engajamento",
			Assets:          []report.AssetRef{{ID: "asset-1", Name: "alvo", Kind: "web_app"}},
		},
		AssetGroups: []report.AssetGroup{{
			Matrix: []report.MatrixRow{{DisplayID: "2026-001-01", Title: "Achado", Class: "vulnerability", Severity: "high"}},
			Details: []report.FindingDetail{{
				MatrixRow: report.MatrixRow{
					DisplayID: "2026-001-01", Title: "Achado", Class: "vulnerability", Severity: "high",
				},
				ExecutiveSummary: "Resumo.",
				Images:           []report.FindingImage{{ID: "evidence-1", Caption: "Print"}},
			}},
		}},
	}
}

// onePixelPNG is a real PNG, because the sidecar's own url_fetcher and WeasyPrint both look at it.
func onePixelPNG(t *testing.T) []byte {
	t.Helper()
	const raw = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="
	data, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		t.Fatalf("decoding the test png: %v", err)
	}
	return data
}

// TestSidecarRendersARealJobThroughTheSharedDirectory is the end-to-end this repository never had. The
// client stages an HTML and an asset in the work root, the real app.py renders from that same
// directory, and the client reads a PDF back out of it.
func TestSidecarRendersARealJobThroughTheSharedDirectory(t *testing.T) {
	work := t.TempDir()
	addr, _ := startRealSidecar(t, work)

	client, err := report.NewClient("http://"+addr, sidecarTestToken, work, 60*time.Second, domain.NewIDGenerator())
	if err != nil {
		t.Fatalf("report.NewClient: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	pdf, err := client.Render(ctx, renderableDocument(), []report.Asset{
		{ID: "evidence-1", MIME: "image/png", Data: onePixelPNG(t), Caption: "Print"},
	})
	if err != nil {
		t.Fatalf("Render through the real sidecar: %v", err)
	}
	if !bytes.HasPrefix(pdf, []byte("%PDF")) {
		t.Errorf("rendered bytes start with %q, want a PDF", string(pdf[:8]))
	}
}

// TestJobPreparationCarriesTheSharedModes states the contract the installation depends on: the job
// directory is group-writable and so is everything the client stages in it.
//
// The measurement happens in a proxy that sits between the client and the real sidecar, because the
// job directory is destroyed the moment a render returns: it stats what the client staged and then
// forwards the request on, so the render is still the real one and the PDF that comes back is real too.
//
// This asserts the contract and does not prove that a second uid can read it, which this machine
// cannot do without root.
func TestJobPreparationCarriesTheSharedModes(t *testing.T) {
	work := t.TempDir()
	addr, _ := startRealSidecar(t, work)

	var dirMode, htmlMode, assetMode fs.FileMode
	var measured bool
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("reading the forwarded body: %v", err)
			return
		}
		if r.URL.Path == "/render" {
			var req struct {
				JobID string `json:"job_id"`
			}
			if err := json.Unmarshal(body, &req); err != nil {
				t.Errorf("decode render request: %v", err)
				return
			}
			jobDir := filepath.Join(work, req.JobID)
			dirMode = statMode(t, jobDir)
			htmlMode = statMode(t, filepath.Join(jobDir, "index.html"))
			assetMode = statMode(t, filepath.Join(jobDir, "assets", "0000.png"))
			measured = true
		}
		// #nosec G704 -- addr is this test's own sidecar, bound on 127.0.0.1 a few lines above, and the
		// path is whatever the client under test asked for. Nothing here comes from outside the test.
		forwarded, err := http.NewRequestWithContext(r.Context(), r.Method,
			"http://"+addr+r.URL.Path, bytes.NewReader(body))
		if err != nil {
			t.Errorf("building the forwarded request: %v", err)
			return
		}
		forwarded.Header = r.Header.Clone()
		// #nosec G704 -- same request, built just above from this test's own address.
		resp, err := http.DefaultClient.Do(forwarded)
		if err != nil {
			t.Errorf("forwarding to the sidecar: %v", err)
			return
		}
		defer func() { _ = resp.Body.Close() }()
		w.WriteHeader(resp.StatusCode)
		if _, err := io.Copy(w, resp.Body); err != nil {
			t.Errorf("copying the sidecar's answer: %v", err)
		}
	}))
	t.Cleanup(proxy.Close)

	client, err := report.NewClient(proxy.URL, sidecarTestToken, work, 60*time.Second, domain.NewIDGenerator())
	if err != nil {
		t.Fatalf("report.NewClient: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	if _, err := client.Render(ctx, renderableDocument(), []report.Asset{
		{ID: "evidence-1", MIME: "image/png", Data: onePixelPNG(t), Caption: "Print"},
	}); err != nil {
		t.Fatalf("Render through the measuring proxy: %v", err)
	}
	if !measured {
		t.Fatal("the proxy never saw a render, so nothing was measured")
	}

	// Group read, and no more. Nothing here is chmodded any more, so what is asserted is what
	// MkdirAll and WriteFile produce through the umask this process happens to run under -- 0750 and
	// 0640 under systemd's 0022, wider under a permissive one. What must hold on any umask is that the
	// group can read, because that is the whole of what the renderer needs now that it writes nothing.
	if dirMode.Perm()&0o050 != 0o050 {
		t.Errorf("job directory mode = %o, want the group to read and traverse it", dirMode.Perm())
	}
	if dirMode.Perm()&0o007 != 0 {
		t.Errorf("job directory mode = %o, want nothing for others", dirMode.Perm())
	}
	if htmlMode.Perm()&0o040 == 0 {
		t.Errorf("index.html mode = %o, want the group to read it", htmlMode.Perm())
	}
	if assetMode.Perm()&0o040 == 0 {
		t.Errorf("staged asset mode = %o, want the group to read it, as index.html", assetMode.Perm())
	}
	for _, m := range []struct {
		what string
		mode fs.FileMode
	}{{"the job directory", dirMode}, {"index.html", htmlMode}, {"the staged asset", assetMode}} {
		if m.mode&fs.ModeSetgid != 0 {
			t.Errorf("%s carries the setgid bit in its own mode, which nothing asks the kernel for any "+
				"more: %v", m.what, m.mode)
		}
	}
}

// TestRendererWritesNothingInTheJobDirectory is the return leg, and the whole point of the change: the
// PDF comes back in the response body, so the one directory the two processes share stops being a place
// the renderer writes to. The job directory is built here rather than by the client, because the client
// destroys it the moment a render returns and there would be nothing left to list.
func TestRendererWritesNothingInTheJobDirectory(t *testing.T) {
	work := t.TempDir()
	addr, _ := startRealSidecar(t, work)

	jobID := "01JOBDIRMODETEST0000000000"
	jobDir := filepath.Join(work, jobID)
	if err := os.MkdirAll(jobDir, 0o750); err != nil {
		t.Fatalf("create the job directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(jobDir, "index.html"),
		[]byte("<html><body><p>ok</p></body></html>"), 0o640); err != nil {
		t.Fatalf("write the job html: %v", err)
	}

	status, body := postRender(t, addr, jobID)
	if status != http.StatusOK {
		t.Fatalf("POST /render = %d, want 200", status)
	}
	if !strings.HasPrefix(body, "%PDF") {
		t.Errorf("the answer does not start with %%PDF, so the document did not come back in the body: %.40q", body)
	}

	entries, err := os.ReadDir(jobDir)
	if err != nil {
		t.Fatalf("list the job directory: %v", err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if len(names) != 1 || names[0] != "index.html" {
		t.Errorf("the job directory holds %v, want only what the caller staged: the renderer must write "+
			"nothing here", names)
	}
}

// TestRenderFailureNamesItselfInTheLog is the operator's side of the same contract. When the shared
// directory is wrong, the answer to the caller stays generic -- nothing about the filesystem leaks --
// and the local record has to say what happened, or the one failure most likely on a fresh install is
// indistinguishable from any other.
func TestRenderFailureNamesItselfInTheLog(t *testing.T) {
	work := t.TempDir()
	addr, log := startRealSidecar(t, work)

	jobID := "01JOBDIRFAILTEST0000000000"
	jobDir := filepath.Join(work, jobID)
	if err := os.MkdirAll(jobDir, 0o770); err != nil {
		t.Fatalf("create the job directory: %v", err)
	}
	source := filepath.Join(jobDir, "index.html")
	if err := os.WriteFile(source, []byte("<html><body><p>ok</p></body></html>"), 0o660); err != nil {
		t.Fatalf("write the job html: %v", err)
	}
	// Unreadable to its own owner, which needs no second user and no root.
	if err := os.Chmod(source, 0o000); err != nil {
		t.Fatalf("making the html unreadable: %v", err)
	}

	status, body := postRender(t, addr, jobID)
	if status != http.StatusInternalServerError {
		t.Fatalf("POST /render = %d, want 500", status)
	}
	if strings.Contains(body, work) || strings.Contains(body, "Permission") {
		t.Errorf("the answer to the caller reads %q: it must say nothing about the filesystem", body)
	}

	deadline := time.Now().Add(10 * time.Second)
	var written string
	for time.Now().Before(deadline) {
		written = log.String()
		if strings.Contains(written, "PermissionError") {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !strings.Contains(written, "PermissionError") {
		t.Errorf("the sidecar's log never named PermissionError; it said: %s", written)
	}
	if !strings.Contains(written, source) {
		t.Errorf("the sidecar's log never named the path %s; it said: %s", source, written)
	}
}

// postRender asks the sidecar to render jobID and returns the status and the body it answered with.
func postRender(t *testing.T, addr, jobID string) (int, string) {
	t.Helper()
	payload, err := json.Marshal(map[string]string{"job_id": jobID})
	if err != nil {
		t.Fatalf("building the render request: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+addr+"/render", bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("building the render request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Peart-Token", sidecarTestToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST /render: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("reading the render answer: %v", err)
	}
	return resp.StatusCode, string(body)
}

// statMode is a stat that fails the test rather than the caller's next line.
func statMode(t *testing.T, path string) fs.FileMode {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	return info.Mode()
}
