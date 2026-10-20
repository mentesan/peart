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

// The vulnerability gate's one escape hatch, and the shape that keeps it from becoming a drawer.
//
// govulncheck reports three depths, and only the deepest one means "your code is affected": a
// finding whose first trace entry names a function was reached through a real call path, while one
// that stops at a package or a module was merely imported or required. This check reads the JSON
// stream, keeps the symbol-level ids, and compares that set against a versioned file of dated
// exceptions.
//
// It fails in three directions, not one. An id nobody declared fails, which is the behaviour the
// plain govulncheck call already had. A declared id whose date has passed fails, because an
// exception that never expires is a silence, and the red on the expiry date is the request for a
// new decision rather than a prompt to move the date. A declared id govulncheck no longer reports
// also fails, so the list shrinks when the reason for a line is gone; .line-length-allow looks only
// one way and carries ninety signatures that match nothing, which is the shape this avoids.
const (
	vulnExceptionsDefault = ".govulncheck-exceptions"
	vulnExceptionDate     = "2006-01-02"
)

// vulnFinding is the part of a govulncheck finding this check reads. The first trace entry is the
// vulnerable symbol itself, so a Function there is what separates "called" from "imported".
type vulnFinding struct {
	OSV   string `json:"osv"`
	Trace []struct {
		Module   string `json:"module"`
		Package  string `json:"package"`
		Function string `json:"function"`
	} `json:"trace"`
}

// vulnMessage is one object of govulncheck's JSON stream. Only two of its fields matter here: a
// finding to classify, and the config that proves the stream really came from govulncheck.
type vulnMessage struct {
	Config  json.RawMessage `json:"config"`
	Finding *vulnFinding    `json:"finding"`
}

// vulnException is one declared line, kept with its line number so a complaint can point at it.
type vulnException struct {
	id     string
	expiry time.Time
	reason string
	line   int
}

// cmdVulnExceptionCheck parses the vuln-exception-check subcommand's flags and runs it.
func cmdVulnExceptionCheck(args []string) int {
	fs := flag.NewFlagSet("vuln-exception-check", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	jsonPath := fs.String("json", "", "path to govulncheck -format json output, or - for stdin")
	exceptions := fs.String("exceptions", vulnExceptionsDefault, "path to the dated exceptions file")
	today := fs.String("today", "", "date to judge expiry against, YYYY-MM-DD (default: today, UTC)")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	now, err := vulnToday(*today)
	if err != nil {
		fmt.Fprintf(os.Stderr, "vuln-exception-check: %v\n", err)
		return 2
	}
	if err := runVulnExceptionCheck(*jsonPath, *exceptions, now, os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "vuln-exception-check: %v\n", err)
		return 1
	}
	return 0
}

// vulnToday turns the -today flag into the date expiry is judged against, defaulting to UTC now.
func vulnToday(flagValue string) (time.Time, error) {
	if flagValue == "" {
		n := time.Now().UTC()
		return time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, time.UTC), nil
	}
	d, err := time.ParseInLocation(vulnExceptionDate, flagValue, time.UTC)
	if err != nil {
		return time.Time{}, fmt.Errorf("-today %q is not a %s date: %w", flagValue, vulnExceptionDate, err)
	}
	return d, nil
}

// runVulnExceptionCheck reports the gate's verdict, writing the honoured lines to out on success.
func runVulnExceptionCheck(jsonPath, exceptionsPath string, today time.Time, out io.Writer) error {
	if jsonPath == "" {
		return errors.New("-json is required: this check reads govulncheck's own JSON stream")
	}
	stream, closeStream, err := vulnOpen(jsonPath)
	if err != nil {
		return err
	}
	defer closeStream()

	affected, err := vulnAffectedIDs(stream)
	if err != nil {
		return err
	}
	declared, err := vulnReadExceptions(exceptionsPath)
	if err != nil {
		return err
	}
	return vulnVerdict(affected, declared, today, out)
}

// vulnOpen returns the JSON stream and the function that releases it. "-" reads stdin, whose
// closer is a no-op because this process does not own that descriptor.
func vulnOpen(path string) (io.Reader, func(), error) {
	if path == "-" {
		return os.Stdin, func() {}, nil
	}
	f, err := os.Open(path) //nolint:gosec // G304: the path is this subcommand's own -json flag
	if err != nil {
		return nil, nil, fmt.Errorf("read govulncheck output: %w", err)
	}
	return f, func() { _ = f.Close() }, nil
}

// vulnAffectedIDs returns the ids govulncheck reached through a call path, which is the set its own
// text output counts under "Your code is affected by".
//
// Fail-closed on a stream that is not govulncheck's: a truncated, empty or unrelated file decodes
// into no findings, which would read as "nothing is wrong" and quietly turn the gate green. The
// config object every run emits first is the evidence that the scan happened, so its absence is an
// error and not an empty result.
func vulnAffectedIDs(r io.Reader) (map[string]bool, error) {
	dec := json.NewDecoder(r)
	affected := make(map[string]bool)
	sawConfig := false
	for {
		var msg vulnMessage
		if err := dec.Decode(&msg); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return nil, fmt.Errorf("parse govulncheck output: %w", err)
		}
		if len(msg.Config) > 0 {
			sawConfig = true
		}
		if msg.Finding == nil || len(msg.Finding.Trace) == 0 {
			continue
		}
		if msg.Finding.Trace[0].Function != "" {
			affected[msg.Finding.OSV] = true
		}
	}
	if !sawConfig {
		return nil, errors.New("govulncheck output carried no config object, so the scan cannot be" +
			" shown to have run; a gate cannot pass on a scan it did not read")
	}
	return affected, nil
}

// vulnReadExceptions parses the exceptions file. A file that is not there is no exceptions at all,
// which is safe: every affected id then falls through to the undeclared branch and fails. A file
// that exists and cannot be read or parsed is an error, because that is ambiguity, not absence.
func vulnReadExceptions(path string) ([]vulnException, error) {
	raw, err := os.ReadFile(path) //nolint:gosec // G304: the path is this subcommand's own -exceptions flag
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read exceptions: %w", err)
	}
	var out []vulnException
	seen := make(map[string]int)
	for i, line := range strings.Split(string(raw), "\n") {
		n := i + 1
		text := strings.TrimSpace(line)
		if text == "" || strings.HasPrefix(text, "#") {
			continue
		}
		fields := strings.Fields(text)
		if len(fields) < 3 {
			return nil, fmt.Errorf("%s:%d: want '<GO-id> <YYYY-MM-DD> <reason>', got %q", path, n, text)
		}
		id, date := fields[0], fields[1]
		if !strings.HasPrefix(id, "GO-") {
			return nil, fmt.Errorf("%s:%d: %q is not a GO- identifier", path, n, id)
		}
		expiry, err := time.ParseInLocation(vulnExceptionDate, date, time.UTC)
		if err != nil {
			return nil, fmt.Errorf("%s:%d: %q is not a %s date: %w", path, n, date, vulnExceptionDate, err)
		}
		reason := strings.TrimSpace(text[strings.Index(text, date)+len(date):])
		if reason == "" {
			return nil, fmt.Errorf("%s:%d: %s has no reason, which is the only part worth reading", path, n, id)
		}
		if first, dup := seen[id]; dup {
			return nil, fmt.Errorf("%s:%d: %s is declared twice, first at line %d", path, n, id, first)
		}
		seen[id] = n
		out = append(out, vulnException{id: id, expiry: expiry, reason: reason, line: n})
	}
	return out, nil
}

// vulnVerdict applies the three refusals and, when none fires, prints what is being honoured.
func vulnVerdict(affected map[string]bool, declared []vulnException, today time.Time, out io.Writer) error {
	var expired, orphan, honoured []vulnException
	for _, e := range declared {
		switch {
		case !affected[e.id]:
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
	for id := range affected {
		if !excused[id] {
			undeclared = append(undeclared, id)
		}
	}
	sort.Strings(undeclared)

	var b strings.Builder
	vulnReportExpired(&b, expired, today)
	vulnReportOrphan(&b, orphan)
	vulnReportUndeclared(&b, undeclared, expired)
	if b.Len() > 0 {
		return errors.New(strings.TrimRight(b.String(), "\n"))
	}
	vulnReportHonoured(out, honoured, today)
	return nil
}

// vulnReportExpired writes the refusal for a line whose date has passed.
func vulnReportExpired(b *strings.Builder, expired []vulnException, today time.Time) {
	if len(expired) == 0 {
		return
	}
	fmt.Fprintf(b, "exception expired, as of %s:\n", today.Format(vulnExceptionDate))
	for _, e := range expired {
		fmt.Fprintf(b, "  %s expired on %s (%s:%d)\n", e.id, e.expiry.Format(vulnExceptionDate),
			vulnExceptionsDefault, e.line)
	}
	fmt.Fprint(b, "  The date is the decision asking to be made again, not a field to move forward.\n"+
		"  Upgrade the dependency, or write a new line whose reason is argued on today's facts.\n")
}

// vulnReportOrphan writes the refusal for a line govulncheck no longer reports.
func vulnReportOrphan(b *strings.Builder, orphan []vulnException) {
	if len(orphan) == 0 {
		return
	}
	fmt.Fprint(b, "exception for a finding govulncheck no longer reports:\n")
	for _, e := range orphan {
		fmt.Fprintf(b, "  %s (%s:%d)\n", e.id, vulnExceptionsDefault, e.line)
	}
	fmt.Fprint(b, "  The line can go. A list that outlives what it excuses stops being read, and then\n"+
		"  stops being revised, which is how a dated exception turns into a permanent one.\n")
}

// vulnReportUndeclared writes the refusal this gate always had, for a finding nobody excused.
func vulnReportUndeclared(b *strings.Builder, undeclared []string, expired []vulnException) {
	expiredIDs := make(map[string]bool, len(expired))
	for _, e := range expired {
		expiredIDs[e.id] = true
	}
	// An expired exception already put its id here, and vulnReportExpired said the useful thing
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
	fmt.Fprint(b, "your code is affected and the finding is not excused:\n")
	for _, id := range fresh {
		fmt.Fprintf(b, "  %s\n", id)
	}
	fmt.Fprintf(b, "  Fix it, or declare it in %s with an expiry date and the reason it cannot be\n"+
		"  reached here. The reason is anchored in the value that never arrives, never in a general\n"+
		"  statement about the product, which would keep reading as true after somebody changes it.\n",
		vulnExceptionsDefault)
}

// vulnReportHonoured writes the green line, naming every exception the run stood on.
func vulnReportHonoured(out io.Writer, honoured []vulnException, today time.Time) {
	if len(honoured) == 0 {
		_, _ = fmt.Fprintln(out, "vuln-exception-check: no finding reaches this code, and no exception is declared")
		return
	}
	_, _ = fmt.Fprintf(out, "vuln-exception-check: %d finding(s) excused by a dated exception, judged against %s:\n",
		len(honoured), today.Format(vulnExceptionDate))
	for _, e := range honoured {
		days := int(e.expiry.Sub(today).Hours() / 24)
		_, _ = fmt.Fprintf(out, "  %s until %s (%d day(s) left): %s\n",
			e.id, e.expiry.Format(vulnExceptionDate), days, e.reason)
	}
}
