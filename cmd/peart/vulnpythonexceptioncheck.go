// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"time"
)

// The sidecar's half of the vulnerability gate, with the same escape hatch as the Go half and for
// the same reasons. The Go side is vuln-exception-check; this is its sibling, not its reuse.
//
// The two are deliberately separate programs. govulncheck reports call paths and reaches symbol
// depth, so there "affected" is a property it computes; pip-audit reads a pinned requirements file
// and reports every advisory against a version, with no notion of whether anything calls it. The
// input schemas have nothing in common, and one checker serving both would have to carry a union of
// two formats that move on their own release cycles, with nothing comparing the two halves.
//
// It fails in four directions. An advisory nobody declared fails, which is the point of the gate. A
// declared id whose date has passed fails, because an exception that never expires is a silence
// with another name, and the red on the expiry date is a request for a new decision rather than an
// invitation to move the date. A declared id pip-audit no longer reports fails too, so the list
// only shrinks: .line-length-allow looks one way and carries ninety signatures matching nothing,
// which is the shape this avoids. And input that does not match the expected schema fails, which is
// the direction that matters most here: pip-audit is not pinned, so a future version changing its
// output must arrive as a red and never as an empty list of findings that reads like a clean tree.
const (
	pipAuditExceptionsDefault = ".pip-audit-exceptions"
	pipAuditExceptionDate     = "2006-01-02"
)

// pipAuditVuln is one advisory pip-audit reports against one pinned distribution. The id is a
// pointer so that an entry carrying no id at all is told apart from one carrying the empty string:
// both are unusable, and both have to be refused rather than counted as zero advisories.
type pipAuditVuln struct {
	ID          *string  `json:"id"`
	FixVersions []string `json:"fix_versions"`
}

// pipAuditDependency is one pinned distribution of the scanned file, with the advisories against it.
type pipAuditDependency struct {
	Name    *string        `json:"name"`
	Version string         `json:"version"`
	Vulns   []pipAuditVuln `json:"vulns"`
}

// pipAuditReport is pip-audit's `-f json` document. Dependencies is a pointer for the same reason
// the id is: a document with no dependencies key is a format this check does not understand, while
// an empty list is a scan that examined nothing, and neither may pass as "no advisory found".
type pipAuditReport struct {
	Dependencies *[]pipAuditDependency `json:"dependencies"`
}

// pipAuditFinding is one advisory, folded across the entries that reported it. pip-audit emits one
// entry per advisory per source, so the same id arrives more than once in the same run, and the
// gate counts advisories rather than entries.
type pipAuditFinding struct {
	id    string
	where []string
	fixes []string
}

// pipAuditException is one declared line, kept with its line number so a refusal can point at it.
type pipAuditException struct {
	id     string
	expiry time.Time
	reason string
	line   int
}

// cmdVulnPythonExceptionCheck parses the vuln-python-exception-check subcommand's flags and runs it.
func cmdVulnPythonExceptionCheck(args []string) int {
	fs := flag.NewFlagSet("vuln-python-exception-check", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	jsonPath := fs.String("json", "", "path to pip-audit -f json output, or - for stdin")
	exceptions := fs.String("exceptions", pipAuditExceptionsDefault, "path to the dated exceptions file")
	today := fs.String("today", "", "date to judge expiry against, YYYY-MM-DD (default: today, UTC)")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	now, err := pipAuditToday(*today)
	if err != nil {
		fmt.Fprintf(os.Stderr, "vuln-python-exception-check: %v\n", err)
		return 2
	}
	if err := runVulnPythonExceptionCheck(*jsonPath, *exceptions, now, os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "vuln-python-exception-check: %v\n", err)
		return 1
	}
	return 0
}

// pipAuditToday turns the -today flag into the date expiry is judged against, defaulting to UTC now.
func pipAuditToday(flagValue string) (time.Time, error) {
	if flagValue == "" {
		n := time.Now().UTC()
		return time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, time.UTC), nil
	}
	d, err := time.ParseInLocation(pipAuditExceptionDate, flagValue, time.UTC)
	if err != nil {
		return time.Time{}, fmt.Errorf("-today %q is not a %s date: %w", flagValue, pipAuditExceptionDate, err)
	}
	return d, nil
}

// runVulnPythonExceptionCheck reports the gate's verdict, writing what is honoured to out on success.
func runVulnPythonExceptionCheck(jsonPath, exceptionsPath string, today time.Time, out io.Writer) error {
	if jsonPath == "" {
		return errors.New("-json is required: this check reads pip-audit's own JSON output")
	}
	stream, closeStream, err := pipAuditOpen(jsonPath)
	if err != nil {
		return err
	}
	defer closeStream()

	found, scanned, err := pipAuditParse(stream)
	if err != nil {
		return err
	}
	declared, err := pipAuditReadExceptions(exceptionsPath)
	if err != nil {
		return err
	}
	return pipAuditVerdict(found, scanned, declared, today, out)
}

// pipAuditOpen returns the JSON stream and the function that releases it. "-" reads stdin, whose
// closer is a no-op because this process does not own that descriptor.
func pipAuditOpen(path string) (io.Reader, func(), error) {
	if path == "-" {
		return os.Stdin, func() {}, nil
	}
	f, err := os.Open(path) //nolint:gosec // G304: the path is this subcommand's own -json flag
	if err != nil {
		return nil, nil, fmt.Errorf("read pip-audit output: %w", err)
	}
	return f, func() { _ = f.Close() }, nil
}

// pipAuditParse returns the advisories pip-audit reported and how many distributions it examined.
//
// This is the fail-closed half, and it refuses four ways of reading nothing and calling it clean: a
// document that is not JSON, a document carrying no dependencies key, a dependencies list that is
// empty, and an entry whose name or advisory id is missing. The empty list is the one worth
// spelling out: it is schema-valid and means the scan examined no distribution at all, which is
// exactly the conclusion a vulnerability gate must never reach by accident.
func pipAuditParse(r io.Reader) (map[string]pipAuditFinding, int, error) {
	dec := json.NewDecoder(r)
	var report pipAuditReport
	if err := dec.Decode(&report); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, 0, errors.New("pip-audit wrote no output, so there is no scan to judge; a gate" +
				" cannot pass on a scan it did not read")
		}
		return nil, 0, fmt.Errorf("parse pip-audit output: %w", err)
	}
	if dec.More() {
		return nil, 0, errors.New("pip-audit output carries more than one JSON document, which is not the" +
			" shape this check knows; the format may have changed")
	}
	if report.Dependencies == nil {
		return nil, 0, errors.New("pip-audit output has no dependencies key, so the format is not the one" +
			" this check reads; a gate cannot pass on output it does not understand")
	}
	deps := *report.Dependencies
	if len(deps) == 0 {
		return nil, 0, errors.New("pip-audit examined no distribution, so no advisory could have been" +
			" found; that is not the same as a clean tree")
	}
	found := make(map[string]pipAuditFinding)
	for i, dep := range deps {
		if dep.Name == nil || *dep.Name == "" {
			return nil, 0, fmt.Errorf("pip-audit dependency %d has no name, so its advisories cannot be"+
				" attributed; the format may have changed", i)
		}
		for j, v := range dep.Vulns {
			if v.ID == nil || *v.ID == "" {
				return nil, 0, fmt.Errorf("pip-audit reports an advisory against %s with no id (entry %d),"+
					" so it can neither be excused nor named; the format may have changed", *dep.Name, j)
			}
			f := found[*v.ID]
			f.id = *v.ID
			f.where = pipAuditAppendOnce(f.where, strings.TrimSpace(*dep.Name+" "+dep.Version))
			for _, fix := range v.FixVersions {
				f.fixes = pipAuditAppendOnce(f.fixes, fix)
			}
			found[*v.ID] = f
		}
	}
	return found, len(deps), nil
}

// pipAuditAppendOnce appends v unless it is already there, because the same advisory arrives once
// per source and the message should name a distribution once.
func pipAuditAppendOnce(list []string, v string) []string {
	if v == "" {
		return list
	}
	for _, have := range list {
		if have == v {
			return list
		}
	}
	return append(list, v)
}

// pipAuditReadExceptions parses the exceptions file. A file that is not there is no exceptions at
// all, which is safe: every advisory then falls through to the undeclared branch and fails. A file
// that exists and cannot be read or parsed is an error, because that is ambiguity, not absence.
//
// The id is not matched against a prefix allowlist, and that is a decision rather than an omission.
// govulncheck emits one namespace and its sibling check can demand GO-; pip-audit's namespace
// depends on the vulnerability service it was asked for, so an allowlist here would refuse a
// legitimate line the day somebody passes --vulnerability-service. The refusal that catches a
// mistyped id is the orphan one: an id that names nothing is reported as an exception without a
// finding, which is the same red, arrived at without guessing the namespace.
func pipAuditReadExceptions(path string) ([]pipAuditException, error) {
	raw, err := os.ReadFile(path) //nolint:gosec // G304: the path is this subcommand's own -exceptions flag
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read exceptions: %w", err)
	}
	var out []pipAuditException
	seen := make(map[string]int)
	for i, line := range strings.Split(string(raw), "\n") {
		n := i + 1
		text := strings.TrimSpace(line)
		if text == "" || strings.HasPrefix(text, "#") {
			continue
		}
		fields := strings.Fields(text)
		if len(fields) < 3 {
			return nil, fmt.Errorf("%s:%d: want '<id> <YYYY-MM-DD> <reason>', got %q", path, n, text)
		}
		id, date := fields[0], fields[1]
		expiry, err := time.ParseInLocation(pipAuditExceptionDate, date, time.UTC)
		if err != nil {
			return nil, fmt.Errorf("%s:%d: %q is not a %s date: %w", path, n, date, pipAuditExceptionDate, err)
		}
		reason := strings.TrimSpace(text[strings.Index(text, date)+len(date):])
		if reason == "" {
			return nil, fmt.Errorf("%s:%d: %s has no reason, which is the only part worth reading", path, n, id)
		}
		if first, dup := seen[id]; dup {
			return nil, fmt.Errorf("%s:%d: %s is declared twice, first at line %d", path, n, id, first)
		}
		seen[id] = n
		out = append(out, pipAuditException{id: id, expiry: expiry, reason: reason, line: n})
	}
	return out, nil
}

// pipAuditVerdict applies the three refusals and, when none fires, prints what is being honoured.
func pipAuditVerdict(found map[string]pipAuditFinding, scanned int, declared []pipAuditException,
	today time.Time, out io.Writer) error {
	var expired, orphan, honoured []pipAuditException
	for _, e := range declared {
		switch {
		case found[e.id].id == "":
			orphan = append(orphan, e)
		case today.After(e.expiry):
			expired = append(expired, e)
		default:
			honoured = append(honoured, e)
		}
	}
	excused := make(map[string]bool, len(honoured))
	for _, e := range honoured {
		excused[e.id] = true
	}
	var undeclared []string
	for id := range found {
		if !excused[id] {
			undeclared = append(undeclared, id)
		}
	}
	sort.Strings(undeclared)

	var b strings.Builder
	pipAuditReportExpired(&b, expired, today)
	pipAuditReportOrphan(&b, orphan)
	pipAuditReportUndeclared(&b, found, undeclared, expired)
	if b.Len() > 0 {
		return errors.New(strings.TrimRight(b.String(), "\n"))
	}
	pipAuditReportHonoured(out, honoured, scanned, today)
	return nil
}

// pipAuditReportExpired writes the refusal for a line whose date has passed.
func pipAuditReportExpired(b *strings.Builder, expired []pipAuditException, today time.Time) {
	if len(expired) == 0 {
		return
	}
	fmt.Fprintf(b, "exception expired, as of %s:\n", today.Format(pipAuditExceptionDate))
	for _, e := range expired {
		fmt.Fprintf(b, "  %s expired on %s (%s:%d)\n", e.id, e.expiry.Format(pipAuditExceptionDate),
			pipAuditExceptionsDefault, e.line)
	}
	fmt.Fprint(b, "  The date is the decision asking to be made again, not a field to move forward.\n"+
		"  Upgrade the pin, or write a new line whose reason is argued on today's facts.\n")
}

// pipAuditReportOrphan writes the refusal for a line pip-audit no longer reports.
func pipAuditReportOrphan(b *strings.Builder, orphan []pipAuditException) {
	if len(orphan) == 0 {
		return
	}
	fmt.Fprint(b, "exception for an advisory pip-audit no longer reports:\n")
	for _, e := range orphan {
		fmt.Fprintf(b, "  %s (%s:%d)\n", e.id, pipAuditExceptionsDefault, e.line)
	}
	fmt.Fprint(b, "  The line can go, or the id is mistyped. A list that outlives what it excuses stops\n"+
		"  being read, and then stops being revised, which is how a dated exception turns permanent.\n")
}

// pipAuditReportUndeclared writes the refusal for an advisory nobody excused, naming where it sits
// and the version that fixes it, because those two are what the next decision is made on.
func pipAuditReportUndeclared(b *strings.Builder, found map[string]pipAuditFinding, undeclared []string,
	expired []pipAuditException) {
	expiredIDs := make(map[string]bool, len(expired))
	for _, e := range expired {
		expiredIDs[e.id] = true
	}
	// An expired exception already put its id here, and pipAuditReportExpired said the useful thing
	// about it. Reporting it twice, once with the date and once as if nobody had ever looked at it,
	// would send the reader to write a line that is already there.
	var fresh []string
	for _, id := range undeclared {
		if !expiredIDs[id] {
			fresh = append(fresh, id)
		}
	}
	if len(fresh) == 0 {
		return
	}
	fmt.Fprint(b, "pip-audit reports an advisory that is not excused:\n")
	for _, id := range fresh {
		f := found[id]
		fix := "no fixed version is published"
		if len(f.fixes) > 0 {
			fix = "fixed in " + strings.Join(f.fixes, ", ")
		}
		fmt.Fprintf(b, "  %s against %s (%s)\n", id, strings.Join(f.where, ", "), fix)
	}
	fmt.Fprintf(b, "  Move the pin, or declare it in %s with an expiry date and the reason it cannot be\n"+
		"  reached here. The reason is anchored in the call that never happens or the value that never\n"+
		"  arrives, never in a general statement about the product, which would keep reading as true\n"+
		"  after somebody changes it.\n", pipAuditExceptionsDefault)
}

// pipAuditReportHonoured writes the green line, naming the scanner, how much it read, and every
// exception the run stood on.
func pipAuditReportHonoured(out io.Writer, honoured []pipAuditException, scanned int, today time.Time) {
	if len(honoured) == 0 {
		_, _ = fmt.Fprintf(out, "vuln-python-exception-check: pip-audit reports no advisory against the %d"+
			" pinned distribution(s) it read, and no exception is declared\n", scanned)
		return
	}
	_, _ = fmt.Fprintf(out, "vuln-python-exception-check: pip-audit read %d pinned distribution(s); %d"+
		" advisory(ies) excused by a dated exception, judged against %s:\n",
		scanned, len(honoured), today.Format(pipAuditExceptionDate))
	for _, e := range honoured {
		days := int(e.expiry.Sub(today).Hours() / 24)
		_, _ = fmt.Fprintf(out, "  %s until %s (%d day(s) left): %s\n",
			e.id, e.expiry.Format(pipAuditExceptionDate), days, e.reason)
	}
}
