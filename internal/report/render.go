// SPDX-License-Identifier: AGPL-3.0-only

package report

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/mentesan/peart/internal/domain"
	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
)

// sidecarMinVersion is the WeasyPrint version floor ADR 0005 sets, identical to render/app.py's own
// MIN_VERSION. The ADR's 2026-12-09 amendment moved it to 70.0, where PYSEC-2026-3940, a url_fetcher
// bypass through two of write_pdf's own channels, and PYSEC-2026-4311, image bytes handed to Pillow's
// generic format dispatcher, are both fixed; the original floor and the CVE that set it stay in the
// ADR. The two copies cannot share a source, since one is Python and one is Go, and what keeps them
// equal is measurement and not intent: weasyprint-floor-guard reads this declaration, app.py's
// assignment and render/requirements.txt's pin, and fails when the three disagree. Both comments
// still name the ADR, because the ADR is where the number is decided and the guard deliberately does
// not read prose.
const sidecarMinVersion = "70.0"

// Asset is one evidence image a render job stages into its own job directory before invoking the
// sidecar. ID is the id an "evidence:<id>" Markdown image reference names, exactly as
// EvidencePaths documents. MIME must be image/png or image/jpeg, the only two formats
// evidence.Ingest and evidence.Render (rendition flattening) ever produce; Render refuses anything
// else rather than guess a file extension for it. Caption is the evidence item's own caption
// (store.Evidence.Caption); stageAssets never reads it, but loader.go's own loadFindingAssets
// carries it through here rather than a second query, on its way into the lighter FindingImage
// (model.go) a finding's own automatic evidence gallery actually renders from.
type Asset struct {
	ID      string
	MIME    string
	Data    []byte
	Caption string
	// Unavailable marks evidence this report knows about and cannot stage: its rendition row is
	// gone from the database, or the file that row names is gone from disk. Set only by
	// loadFindingAssets, and only for those two absences -- any other read failure is a storage
	// fault and still aborts the whole generation (docs/security-verification.md section 8). Data
	// and MIME are empty on one of these, so stageAssets writes no file and the id never reaches
	// EvidencePaths; what carries the absence to the generator is FindingImage.Unavailable, which
	// loader.go maps across, so the reference renders as a marker instead of vanishing.
	Unavailable bool
}

// Client renders a Document into a PDF by driving the peart-render sidecar described in ADR 0005
// and docs/security.md section 6. It holds no engagement data of its own: every field it needs
// comes in through Render's arguments, and the only state it keeps across calls is the sidecar
// connection details and whether CheckVersion has ever confirmed the sidecar is safe to use.
type Client struct {
	baseURL    string
	token      string
	workRoot   string
	timeout    time.Duration
	httpClient *http.Client
	ids        *domain.IDGenerator
	verified   atomic.Bool
}

// NewClient returns a Client that calls the sidecar at baseURL, authenticates with token, stages
// job directories under workRoot -- which must already exist, since it is the mount point of the
// "work" volume compose.yaml shares with peart-render, not a path this constructor should be
// creating on the target's behalf -- and bounds every sidecar call by timeout. ids supplies job
// directory names; internal/domain.NewIDGenerator's monotonic ULIDs are reused here for the same
// reason internal/domain/ids.go gives for every other identifier in this codebase, so this package
// does not roll its own.
//
// The returned Client refuses to render until CheckVersion has confirmed the sidecar's WeasyPrint
// build meets sidecarMinVersion; call it once at startup before handing the Client to a caller that
// will render.
func NewClient(baseURL, token, workRoot string, timeout time.Duration, ids *domain.IDGenerator) (*Client, error) {
	if baseURL == "" {
		return nil, errors.New("report: sidecar base url is required")
	}
	if token == "" {
		return nil, errors.New("report: sidecar token is required")
	}
	info, err := os.Stat(workRoot)
	if err != nil {
		return nil, fmt.Errorf("report: sidecar work root: %w", err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("report: sidecar work root %q is not a directory", workRoot)
	}
	if timeout <= 0 {
		return nil, errors.New("report: sidecar timeout must be positive")
	}
	if ids == nil {
		return nil, errors.New("report: id generator is required")
	}

	return &Client{
		baseURL:    strings.TrimRight(baseURL, "/"),
		token:      token,
		workRoot:   workRoot,
		timeout:    timeout,
		httpClient: &http.Client{},
		ids:        ids,
	}, nil
}

// healthResponse is peart-render's /healthz body, render/app.py's Handler.do_GET.
type healthResponse struct {
	Status     string `json:"status"`
	WeasyPrint string `json:"weasyprint"`
}

// CheckVersion queries the sidecar's health endpoint and records whether its reported WeasyPrint
// version meets ADR 0005's minimum -- the fail-closed check docs/security.md asks of every control
// in this codebase, applied here: an unverified sidecar never renders anything, quietly or
// otherwise. cmd/peart's own serve command calls this once at startup (best effort there, not
// fatal: a sidecar not yet reachable must not refuse every other route this process serves); Render
// calls it again itself, lazily, the first time a real generation is attempted while unverified, so
// a sidecar that came up after the process did still recovers on its own rather than needing a
// restart. Either caller's own result is what Render checks, so a Client no caller ever verified
// refuses to render instead of quietly trusting a build nobody confirmed.
//
// It is once per process and not once per render: render only calls this while c.verified is false,
// so a sidecar downgraded after a success keeps rendering as far as this check is concerned. What
// covers that is the other half of the defence, render/app.py's own check_version at startup, which
// exits rather than serve below MIN_VERSION, so a downgraded build does not come back up at all.
// Paying an HTTP round trip per render to re-ask would buy nothing that boot does not already
// refuse. The trade rests on two things staying true: that the sidecar keeps refusing its own boot,
// which is a decision to revisit here if it ever changes, and that the two floors agree, which
// weasyprint-floor-guard measures.
func (c *Client) CheckVersion(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/healthz", nil)
	if err != nil {
		return fmt.Errorf("report: build sidecar health request: %w", err)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		c.verified.Store(false)
		return fmt.Errorf("report: sidecar health check: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		c.verified.Store(false)
		return fmt.Errorf("report: sidecar health check returned status %d", resp.StatusCode)
	}

	var health healthResponse
	if err := json.NewDecoder(resp.Body).Decode(&health); err != nil {
		c.verified.Store(false)
		return fmt.Errorf("report: decode sidecar health response: %w", err)
	}

	if !meetsMinVersion(health.WeasyPrint) {
		c.verified.Store(false)
		return fmt.Errorf(
			"report: sidecar weasyprint %q is older than the %s ADR 0005 requires",
			health.WeasyPrint, sidecarMinVersion,
		)
	}

	c.verified.Store(true)
	return nil
}

// meetsMinVersion reports whether raw, a dotted version string such as "70.0" or "70.1.2", is at
// least sidecarMinVersion. Comparison is component-wise on the leading digits of each dot-separated
// part, the same rule render/app.py's own parse_version applies, so a suffix like "70.0rc1" still
// compares as 70.0 instead of failing to parse.
//
// The comparison itself has to match Python's tuple ordering exactly, not just its digits: app.py
// compares two tuples of that shape with Python's own "<", where a tuple that runs out of elements
// while otherwise equal to a longer one counts as the smaller of the two -- (70,) < (70, 0) is true
// in Python. A naive "pad the shorter one with zeros" comparison in Go would treat those as equal
// instead, which would make this function accept a sidecar version string app.py's own check would
// have refused to start on. compareVersions reproduces the Python rule so the two independent
// checks -- this one at Go startup, app.py's at sidecar startup -- can never disagree.
func meetsMinVersion(raw string) bool {
	return compareVersions(parseVersion(raw), parseVersion(sidecarMinVersion)) >= 0
}

// compareVersions returns -1, 0 or 1 as a compares less than, equal to or greater than b, applying
// Python's tuple-ordering rule: once every shared index compares equal, the shorter slice is the
// smaller of the two, and only a longer slice with no difference so far is the larger one.
func compareVersions(a, b []int) int {
	for i := 0; i < len(a) || i < len(b); i++ {
		hasA, hasB := i < len(a), i < len(b)
		switch {
		case hasA && !hasB:
			return 1
		case !hasA && hasB:
			return -1
		case a[i] < b[i]:
			return -1
		case a[i] > b[i]:
			return 1
		}
	}
	return 0
}

// parseVersion returns the leading numeric components of raw, stopping at the first
// dot-separated part that does not begin with a digit.
func parseVersion(raw string) []int {
	parts := strings.Split(raw, ".")
	out := make([]int, 0, len(parts))
	for _, p := range parts {
		end := 0
		for end < len(p) && p[end] >= '0' && p[end] <= '9' {
			end++
		}
		if end == 0 {
			break
		}
		n, err := strconv.Atoi(p[:end])
		if err != nil {
			break
		}
		out = append(out, n)
	}
	return out
}

// Render turns doc into a finished PDF. It creates a job directory under the Client's work root,
// writes doc's HTML and every asset into it, calls the sidecar to render it, reads back the
// resulting PDF, and destroys the job directory -- on every return path, including an error one,
// because a job directory that outlives a failed render is exactly the leftover evidence a failed
// render must not leave on disk. The PDF's own metadata is normalised before it is returned; see
// normalizeMetadata.
//
// Render refuses to run at all until CheckVersion has confirmed the sidecar's WeasyPrint build
// meets ADR 0005's minimum. If the Client was never verified -- cmdServe's own startup check is
// best effort, not fatal (serve.go's own doc comment: refusing every other route because the
// sidecar happened to still be starting would be a worse availability tradeoff than report
// generation itself failing until it succeeds), so a sidecar that was not yet reachable at process
// start previously left every later Render permanently refusing, for the rest of that process's
// life, with no way to recover short of restarting it -- Render retries CheckVersion once here,
// lazily, the moment a real generation is actually attempted. Reported directly: "deu falha ao
// gerar o PDF, o serviço está no ar" is exactly this -- the sidecar came up after cmd/peart, or
// after cmd/peart's own single startup attempt happened to run.
func (c *Client) Render(ctx context.Context, doc Document, assets []Asset) (pdf []byte, err error) {
	return c.render(ctx, doc, assets, GenerateHTML)
}

// RenderSummary produces the retest summary's PDF: the same sidecar, the same job directory, the
// same metadata normalisation, and a different HTML document with a different cut of the same data
// (ADR 0018). No assets are staged because the summary carries no finding content at all, so there
// is no evidence for it to embed -- which is also why its own generator takes no EvidencePaths.
func (c *Client) RenderSummary(ctx context.Context, doc Document, ref *SummaryReference) (pdf []byte, err error) {
	return c.render(ctx, doc, nil, func(d Document, _ EvidencePaths) (string, error) {
		return GenerateSummaryHTML(d, ref)
	})
}

// render is what Render and RenderSummary share: everything about driving the sidecar, with the
// document's own HTML left to build.
func (c *Client) render(
	ctx context.Context, doc Document, assets []Asset, build func(Document, EvidencePaths) (string, error),
) (pdf []byte, err error) {
	if !c.verified.Load() {
		if checkErr := c.CheckVersion(ctx); checkErr != nil {
			return nil, fmt.Errorf("report: sidecar version not verified: %w", checkErr)
		}
	}

	jobID := c.ids.NewULID(time.Now().UTC())
	jobDir := filepath.Join(c.workRoot, jobID)
	if mkErr := mkdirJob(jobDir); mkErr != nil {
		return nil, fmt.Errorf("report: create job directory: %w", mkErr)
	}
	defer func() {
		if rmErr := os.RemoveAll(jobDir); rmErr != nil && err == nil {
			pdf, err = nil, fmt.Errorf("report: destroy job directory: %w", rmErr)
		}
	}()
	if shareErr := checkJobDirShared(c.workRoot, jobDir); shareErr != nil {
		return nil, shareErr
	}

	evidencePaths, err := stageAssets(jobDir, assets)
	if err != nil {
		return nil, fmt.Errorf("report: stage assets: %w", err)
	}

	html, err := build(doc, evidencePaths)
	if err != nil {
		return nil, err
	}
	if err = writeJob(filepath.Join(jobDir, "index.html"), []byte(html)); err != nil {
		return nil, fmt.Errorf("report: write job html: %w", err)
	}

	raw, err := c.callSidecar(ctx, jobID)
	if err != nil {
		return nil, err
	}

	normalized, err := normalizeMetadata(ctx, raw, doc.Cover.EngagementTitle)
	if err != nil {
		return nil, fmt.Errorf("report: normalize pdf metadata: %w", err)
	}

	return normalized, nil
}

// The job directory is where peart hands the renderer something to read, and nothing more. peart writes
// the HTML and the assets; peart-render opens them and answers with the PDF over the same connection
// that asked for it, so it writes nowhere under the data tree at all.
//
// That is why nothing here chmods. The modes are what MkdirAll and WriteFile produce through the
// process umask -- 0750 and 0640 under systemd's own 0022 -- and group read is all the renderer needs.
// The directory used to be forced to 0770 with the setgid bit so the renderer could create out.pdf in
// it, and that chmod is exactly what RestrictSUIDSGID=yes denies by seccomp: asking the kernel for the
// setgid bit is a syscall the hardened unit refuses, which failed every generation on a real install.
// Removing the reason to ask is what fixes it; widening the process umask would have worked too and
// would have widened the database, the renditions and the reports along with it.
//
// The group still arrives, because the work root carries setgid and the kernel propagates the group to
// everything created under it. checkJobDirShared is what says so afterwards.
const (
	jobDirMode  = 0o770
	jobFileMode = 0o660
)

// mkdirJob creates the job directory, and nothing else: see the comment above for why there is no
// chmod here any more.
func mkdirJob(dir string) error {
	return os.MkdirAll(dir, jobDirMode)
}

// jobDirGroupBits and jobFileGroupBits are what the renderer needs from the group on each side of the
// handover: r-x to list the job directory and walk into it, r-- to open what was staged there.
const (
	jobDirGroupBits  = 0o050
	jobFileGroupBits = 0o040
)

// dirShare is what a stat says about a directory's half of the sharing arrangement: the group that owns
// it, and what that group is allowed to do.
type dirShare struct {
	gid  uint32
	perm os.FileMode
}

// checkDirShare says why jobDir cannot be the meeting point between peart and peart-render, or nil when
// it can. Two misconfigurations produce the same symptom and neither announces itself: a work root
// created without the setgid bit leaves the job directory in this process's own primary group, which the
// renderer is not in; and a peart that is not a member of peart-work loses the bit silently, because the
// kernel drops S_ISGID on a chmod by a caller outside the file's group and without CAP_FSETID, after
// which out.pdf comes back in the renderer's group instead. Either way the failure lands later, in the
// sidecar or in the read back, far from the cause.
//
// It compares stat results rather than reading the filesystem so that it can be tested without a second
// group existing on the machine running the tests, which no test host is entitled to assume.
func checkDirShare(workRoot, jobDir string, root, job dirShare) error {
	if job.gid != root.gid {
		return fmt.Errorf(
			"report: job directory %s is group %d, want group %d, the group of %s: the work root was "+
				"created without the setgid bit, so the group the renderer reads as is not being handed "+
				"down to the directories created under it",
			jobDir, job.gid, root.gid, workRoot,
		)
	}
	if job.perm&jobDirGroupBits != jobDirGroupBits {
		return fmt.Errorf(
			"report: job directory %s is mode %04o, and the group needs at least %04o to list it and "+
				"walk into it: nothing here chmods, so this is the umask this process runs under -- a "+
				"UMask= on the unit tighter than 0027 takes exactly these bits away",
			jobDir, job.perm, jobDirGroupBits,
		)
	}
	return nil
}

// checkJobFileShared says whether the group can read a file just staged for the renderer.
//
// It sits beside the directory's own check for the same reason: the mode comes from the umask and
// nothing here chmods, so a unit that tightened UMask= would produce files the renderer cannot open
// while the group and the directory both look right. Without this the failure lands as a permission
// error inside the sidecar, on a path this process chose, instead of being named where it was caused.
func checkJobFileShared(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("report: stat staged file: %w", err)
	}
	if info.Mode().Perm()&jobFileGroupBits == 0 {
		return fmt.Errorf(
			"report: staged file %s is mode %04o, and the group needs at least %04o to read it: nothing "+
				"here chmods, so this is the umask this process runs under -- a UMask= on the unit "+
				"tighter than 0027 takes exactly these bits away",
			path, info.Mode().Perm(), jobFileGroupBits,
		)
	}
	return nil
}

// statDirShare reads the two facts checkDirShare compares.
func statDirShare(path string) (dirShare, error) {
	info, err := os.Stat(path)
	if err != nil {
		return dirShare{}, err
	}
	sys, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return dirShare{}, fmt.Errorf("%s: no unix ownership available", path)
	}
	return dirShare{gid: sys.Gid, perm: info.Mode().Perm()}, nil
}

// checkJobDirShared states the group contract against what the filesystem actually did, right after the
// directory is created and while this process still holds every fact needed to name the cause. Failing
// here fails one report generation; it deliberately does not run at start-up, for the reason
// CheckVersion already gives -- the renderer's problems must not take down the routes that do not need
// it.
func checkJobDirShared(workRoot, jobDir string) error {
	root, err := statDirShare(workRoot)
	if err != nil {
		return fmt.Errorf("report: stat work root: %w", err)
	}
	job, err := statDirShare(jobDir)
	if err != nil {
		return fmt.Errorf("report: stat job directory: %w", err)
	}
	return checkDirShare(workRoot, jobDir, root, job)
}

// writeJob writes one of the files the renderer reads, for the same reason as mkdirJob: group read is
// the whole contract, and the umask narrowing 0660 to 0640 takes away only a write nobody needs.
func writeJob(path string, data []byte) error {
	if err := os.WriteFile(path, data, jobFileMode); err != nil {
		return err
	}
	return checkJobFileShared(path)
}

// stageAssets writes every asset into jobDir/assets and returns the EvidencePaths map GenerateHTML
// needs to resolve each "evidence:<id>" reference to the file it just wrote. Filenames are the
// asset's position in assets, not anything derived from ID, matching CLAUDE.md's "nenhum caminho de
// arquivo derivado de dado do usuário": ID is not attacker-controlled here (evidence ids are
// ULIDs this codebase assigns), but a fixed, index-based naming scheme needs no such argument in
// the first place.
func stageAssets(jobDir string, assets []Asset) (EvidencePaths, error) {
	if len(assets) == 0 {
		return EvidencePaths{}, nil
	}

	assetsDir := filepath.Join(jobDir, "assets")
	if err := mkdirJob(assetsDir); err != nil {
		return nil, fmt.Errorf("create assets directory: %w", err)
	}

	paths := make(EvidencePaths, len(assets))
	for i, a := range assets {
		// An unavailable asset has no bytes and no MIME to guess an extension from, and must not
		// reach EvidencePaths: an id absent from that map is an id GenerateHTML never resolves to
		// an image. FindingImage.Unavailable is what carries it to the marker instead.
		if a.Unavailable {
			continue
		}
		ext, err := extensionForMIME(a.MIME)
		if err != nil {
			return nil, fmt.Errorf("asset %q: %w", a.ID, err)
		}
		name := fmt.Sprintf("%04d%s", i, ext)
		if err := writeJob(filepath.Join(assetsDir, name), a.Data); err != nil {
			return nil, fmt.Errorf("asset %q: write: %w", a.ID, err)
		}
		paths[a.ID] = "assets/" + name
	}
	return paths, nil
}

// extensionForMIME returns the file extension peart-render's own mimetypes.guess_type lookup needs
// to recognise a staged asset. Only the two formats evidence.Ingest and evidence.Render ever
// produce are accepted; anything else is refused instead of guessed.
func extensionForMIME(mime string) (string, error) {
	switch mime {
	case "image/png":
		return ".png", nil
	case "image/jpeg":
		return ".jpg", nil
	default:
		return "", fmt.Errorf("unsupported mime %q", mime)
	}
}

// renderRequest is peart-render's /render request body, render/app.py's Handler.do_POST.
type renderRequest struct {
	JobID string `json:"job_id"`
}

// callSidecar posts jobID to the sidecar's /render endpoint and returns once it answers 200. The
// context deadline is the Client's own timeout applied fresh for this call -- "timeout aplicado do
// lado do cliente" -- not whatever remained on ctx when Render was called, so one slow render
// cannot silently borrow time budget meant for another.
// callSidecar asks the sidecar to render jobID and returns the PDF it answers with.
//
// The document comes back in the response body rather than through a file in the job directory. That
// is what lets the renderer hold no write permission anywhere under the data tree: the only reason it
// ever wrote there was to hand this back, and the process that interprets HTML derived from hostile
// content now writes nowhere the caller reads.
//
// Read whole rather than streamed, because the next thing that happens to these bytes is
// normalizeMetadata, which rewrites the document in memory. Streaming here would buy nothing and cost
// a second copy.
func (c *Client) callSidecar(ctx context.Context, jobID string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	body, err := json.Marshal(renderRequest{JobID: jobID})
	if err != nil {
		return nil, fmt.Errorf("report: encode render request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/render", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("report: build render request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Peart-Token", c.token)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("report: sidecar render timed out: %w", ctx.Err())
		}
		return nil, fmt.Errorf("report: call sidecar: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("report: sidecar render failed with status %d", resp.StatusCode)
	}

	pdf, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("report: read rendered pdf from the sidecar: %w", err)
	}
	return pdf, nil
}

// normalizeMetadata rewrites raw's PDF metadata to a fixed, PEART-controlled shape before the
// document ever leaves this function -- docs/security.md section 6.3's "os metadados do PDF gerado
// são definidos explicitamente e nunca herdados" -- so that no caller downstream has to remember to
// do it, and it is done exactly once, in the one place task 7.3 asks for.
//
// ctx is the caller's own context, and every pdfcpu entry point below takes it: since v0.16.x the
// library checks it before each stage, so cancelling the render now aborts the normalisation partway
// instead of running it to completion and throwing the result away. That is what a queue worker
// wants, and it was not possible before. pdfDoc, not ctx, is pdfcpu's own *model.Context -- the
// parsed document and its cross-reference table -- which the library's own examples confusingly also
// call ctx.
//
// The nil last argument to ReadValidateAndOptimize is its *api.ProgressOptions, and nil is what its
// documentation says disables progress reporting. There is nobody to report to here: this runs in a
// report queue worker, and a callback writing to standard output from a service process is noise
// nobody asked for.
//
// The configuration is loaded stateless, and that is load-bearing rather than tidy. pdfcpu's
// model.NewDefaultConfiguration asks os.UserConfigDir and creates a directory under it, which on a
// hardened systemd install is $HOME for a system user with no home and ProtectHome=yes: the MkdirAll
// gets EPERM and the library answers with fault.Fail, which panics, and every PDF generation took
// the whole internal surface down with it. The container path never showed it, because there the
// user has a writable HOME. ConfigurationModeStateless returns the built-in configuration before any
// root is resolved, so nothing on disk is read or created at all. There is no pdfcpu configuration
// this codebase wants to carry between runs, and depending on state in $HOME is the defect, not a
// feature to restore. Do not "fix" this back; TestNormalizeMetadataWithoutAWritableHome is what
// catches it if someone does.
//
// This replaces api.DisableConfigDir, which v0.16.4 deprecates in favour of exactly this call, and
// the shape is better for a queue worker than the one it replaces: the old call mutated a global in
// the dependency and needed a sync.Once to be safe across the report queue's workers, while this one
// returns a configuration value and shares nothing.
//
// Author, Subject, Keywords and Trapped are removed outright: WeasyPrint has no reason to set them
// from anything but page content this function was never told to trust for that purpose. Title
// becomes the report's own engagement title, and Creator becomes the literal "PEART".
//
// Producer, CreationDate and ModDate are a deliberate exception. pdfcpu -- github.com/pdfcpu/pdfcpu,
// Apache-2.0, the pure Go PDF library that performs this rewrite -- stamps its own name, version and
// the current time into those three fields on every write, unconditionally, with no public option to
// override them: pkg/pdfcpu/info.go's ensureInfoDict runs on every call to api.Write. What survives
// is "pdfcpu vX.Y.Z" and a timestamp, never WeasyPrint's own version -- the fingerprint
// CVE-2025-68616 makes worth hiding, since it names the exact sidecar component that CVE affects --
// and never a filesystem path or OS username. Patching those three fields byte by byte after
// pdfcpu's own write would reintroduce the hand-rolled binary parsing this dependency exists to
// avoid, for a residual leak that names an unrelated open-source library, not this installation's
// rendering pipeline; see the task's own PR discussion for the fuller tradeoff.
func normalizeMetadata(ctx context.Context, raw []byte, title string) ([]byte, error) {
	conf, err := api.LoadConfiguration(api.ConfigurationOptions{Mode: api.ConfigurationModeStateless})
	if err != nil {
		return nil, fmt.Errorf("load stateless pdf configuration: %w", err)
	}
	conf.ValidationMode = model.ValidationRelaxed
	conf.Cmd = model.ADDPROPERTIES

	pdfDoc, err := api.ReadValidateAndOptimize(ctx, bytes.NewReader(raw), conf, nil)
	if err != nil {
		return nil, fmt.Errorf("read rendered pdf: %w", err)
	}

	strip := []string{"Author", "Subject", "Keywords", "Trapped"}
	if title == "" {
		strip = append(strip, "Title")
	}
	if _, err := pdfcpu.PropertiesRemove(ctx, pdfDoc, strip); err != nil {
		return nil, fmt.Errorf("strip pdf metadata: %w", err)
	}

	set := map[string]string{"Creator": "PEART"}
	if title != "" {
		set["Title"] = title
	}
	if err := pdfcpu.PropertiesAdd(ctx, pdfDoc, set); err != nil {
		return nil, fmt.Errorf("set pdf metadata: %w", err)
	}

	root, err := pdfDoc.Catalog()
	if err != nil {
		return nil, fmt.Errorf("read document catalog: %w", err)
	}
	root.Delete("Metadata")

	var buf bytes.Buffer
	if err := api.Write(ctx, pdfDoc, &buf, conf); err != nil {
		return nil, fmt.Errorf("write normalized pdf: %w", err)
	}
	return buf.Bytes(), nil
}
