// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"time"
)

// The address of the published site is not here, and that is the point of the task that moved it
// (THE-ADDRESS-LIVES-WHERE-THE-PRODUCT-DOES-NOT).
//
// It was a constant in this file, which compiled the supplier's hostname into the binary the
// consultancy installs in a client's environment. The binary already speaks the network -- it
// serves HTTP and dials the rendering sidecar -- so reaching the network was never the new thing;
// carrying a fixed address of ours was. Whoever runs `strings` on the artefact, or reviews that
// environment's egress policy, finds it and asks why, and a product whose own description says
// `self-hosted and offline` owes a better answer than "a check nobody there runs".
//
// So -url is required and the caller declares it: the `site-stamp-check` target of the Makefile, in
// SITE_STAMP_URL, which site-address-guard keeps in step with the other files that name the site.
// No default here, deliberately -- a default is how the address finds its way back in, one
// convenience at a time.

// siteStampAttempts is how many times the site is asked before the check concludes it did not
// answer: the attempt plus the single retry.
//
// Not a flag, deliberately. A scheduled check that fails for a reason nobody caused is read as
// noise before it is read as a finding, which is the illness the gitleaks pin cured on the other
// side of the tree, so one retry absorbs an oscillation; and a retry count CI could raise would
// absorb a site that is genuinely down, which is one of the three reds this exists to report.
const siteStampAttempts = 2

// siteStampBodyLimit caps what is read from the site. The file `make docs` writes is some two
// hundred bytes, and the body is external input: a reader with no ceiling lets whatever answers on
// that address decide how much memory this check spends.
const siteStampBodyLimit = 64 << 10

// siteStampFieldLimit caps one field of the stamp. Longest real value is the 40-character commit,
// and a field past this is reported as unreadable rather than truncated: a truncated value printed
// as if it were whole is the stamp lying about the site, which is worse than no stamp at all.
const siteStampFieldLimit = 128

// errSiteUnreachable, errSiteUnreadable and errSiteRefused are the three ways reading the stamp
// fails, and they are three because the reader's next action differs.
//
// Unreachable is the site not answering at all, or answering 5xx: transient by nature, which is why
// it is the only class the retry applies to, and it says nothing about whether the site is behind.
// Unreadable is an answer the site owns -- 404, or a body that is not the stamp -- which is
// deterministic, so retrying it only spends time.
//
// Refused is neither: 401, 403 and 429 are the edge in front of the site turning this client away,
// so the file can be published and readable and the check still never sees it. It earned a class of
// its own by being told to do the wrong thing. Scheduled run 19, on 2026-12-28, printed the
// unreadable refusal for a 403, and that refusal says to republish the site; the same address in a
// browser answered 200 with the stamp, so there was nothing to republish and the advice sent its
// one reader nowhere.
//
// A sentinel of its own and not a wrapper around errSiteUnreadable, which would have been the
// smaller diff: errors.Is has to answer no for the other two, or the classification cannot be
// asserted at all -- a wrapper would make every 403 an unreadable as well, and the case that proves
// the split would pass before the split existed.
var (
	errSiteUnreachable = errors.New("unreachable")
	errSiteUnreadable  = errors.New("unreadable")
	errSiteRefused     = errors.New("refused")
)

// siteStampUserAgent is what this check calls itself to whatever serves the site, so an edge rule
// can allow a named client instead of having to let an anonymous one through; %s is the build
// version.
//
// Not a browser's string. The aim is to be recognisable to whoever administers that edge, and a
// check that disguised itself would be asking to be allowed by a rule nobody could write
// deliberately. An edge rule should match the product token and not the whole value, which carries
// the version and therefore changes on every release.
const siteStampUserAgent = "peart-site-stamp-check/%s (+https://github.com/mentesan/peart)"

// siteStampUserAgentValue renders siteStampUserAgent for this build.
//
// A function because version is set by -ldflags and so cannot be folded into a constant, and the
// refusal prints this value as well as sending it: the person who has to write the edge rule needs
// the string the edge actually saw.
func siteStampUserAgentValue() string {
	return fmt.Sprintf(siteStampUserAgent, version)
}

// The opening words of each refusal, one per outcome.
//
// Named rather than written inline inside five format strings, and the reason is a measurement: the
// first version of TestSiteStampRefusalsAreFiveDistinctSentences compared the whole first sentence
// of each refusal, interpolated detail included, and stayed green under a planted defect that gave
// two outcomes the same template -- the details differed, so the sentences did too. The property a
// reader of a scheduled job actually depends on is that the shapes differ, and with the shapes held
// as values the test can assert that each refusal carries its own and none of the others.
//
// Each has to stay recognisable on its own, which is why none may contain another; the same test
// holds that. openingRefused and openingUnreadable both open on "answered, and" because both are
// answers, and the clause that follows is the whole distinction: one is an answer the site stands
// behind, the other is a door closed in front of it.
const (
	openingBehind      = "the published site documents release"
	openingUnreadable  = "answered, and carries no stamp this check can read"
	openingUnreachable = "did not answer"
	openingNoRelease   = "no release was given to compare against"
	openingRefused     = "answered, and the edge serving it turned this client away"
)

// openingNoAddress is the refusal when nothing told this check where to look, and it is apart from
// the five above rather than a sixth member of them.
//
// The five are verdicts about a site, reached after an address was given, and run() is where they
// are written. This one is reached before any of that, and the distinction is what a reader of a
// scheduled job's output needs: "nothing told me where to look" and "I looked and the site is
// behind" call for repairs in different files. TestSiteStampRefusesAnAbsentAddress holds that it
// stays distinct from all five.
const openingNoAddress = "no address was given to read"

// siteStampOpenings is the five of them together, for the one case that compares them with each
// other. A slice and not a set, because the case reports which pair collided.
var siteStampOpenings = []struct {
	outcome string
	opening string
}{
	{"behind", openingBehind},
	{"unreadable", openingUnreadable},
	{"unreachable", openingUnreachable},
	{"no release", openingNoRelease},
	{"refused", openingRefused},
}

// siteStamp is what a built site carries at /version.json, written by the docs target from git.
//
// Only release is compared. The other three are printed on the green line, because "which release"
// is the question this check answers and "published when, from which commit" is the question
// whoever reads the green line asks next.
type siteStamp struct {
	Release  string `json:"release"`
	Describe string `json:"describe"`
	Commit   string `json:"commit"`
	Built    string `json:"built"`
}

// validate reports whether the decoded stamp is usable, naming what is wrong when it is not.
//
// Release is the only required field: a stamp without it cannot be compared with anything, and a
// site serving an empty release would otherwise read as a site documenting the empty string. The
// other three are bounded but not required, so a future stamp that drops one still compares.
func (s siteStamp) validate() error {
	if s.Release == "" {
		return errors.New("the object carries no release field, or it is empty")
	}
	for _, f := range []struct {
		name  string
		value string
	}{
		{"release", s.Release}, {"describe", s.Describe}, {"commit", s.Commit}, {"built", s.Built},
	} {
		if len(f.value) > siteStampFieldLimit {
			return fmt.Errorf("the %s field is %d bytes, past the %d this check reads",
				f.name, len(f.value), siteStampFieldLimit)
		}
	}
	return nil
}

// siteStampReader answers one request for the published site's stamp.
//
// A function rather than a URL so the three refusals and the agreement are reachable in a test
// without a network: the cases that matter here are what the check concludes, and a check whose
// conclusions can only be exercised by the internet has no measured conclusions at all.
type siteStampReader func(ctx context.Context) (siteStamp, error)

// siteStampCheck compares the stamp a published site carries with the release it should document.
type siteStampCheck struct {
	// read answers for the site.
	read siteStampReader
	// where names the site in the messages, so a red says which address was asked.
	where string
	// release is the latest published release, as GitHub reports it.
	release string
	// attempts and wait are the retry, held as fields so a test does not sleep through it.
	attempts int
	wait     time.Duration
}

// run writes one line and returns nil when the site documents the latest release, and returns the
// refusal otherwise.
//
// Five refusals, and every one of them opens with a different clause, because the four reds this
// check can show call for four different actions and a scheduled job's output is read in a hurry.
// Not knowing is not agreeing: a site that cannot be read is red, and the message is what keeps
// that from being mistaken for a claim that the site is behind.
//
// Every value that came from the site is printed with %q. These are the bytes whatever answers on
// that address chose to send, which makes them the most hostile input any command in this binary
// reads, and %q renders a control sequence as its own letters instead of letting it reach a
// terminal. It is the same convention the other repository checks use on the text they quote, and
// the reason it is not optional here is that the source is not the source tree.
func (c siteStampCheck) run(ctx context.Context, out io.Writer) error {
	if c.release == "" {
		return errors.New(openingNoRelease + ", so this check concluded nothing." +
			"\n\tThat is not a verdict about the site. -release is empty, which means whatever asks" +
			"\n\tGitHub for the latest release came back empty, or the repository has published none" +
			"\n\tyet. Look there first; this check has nothing to say until it is given one")
	}
	stamp, err := c.readWithRetry(ctx)
	switch {
	case errors.Is(err, errSiteUnreachable):
		return fmt.Errorf("%s "+openingUnreachable+", on %d attempt(s): %v."+
			"\n\tThis is not a claim that the site is behind: the check could not read it, and not"+
			"\n\tknowing is not agreeing, which is why it is red rather than skipped. Look at the"+
			"\n\tsite itself first."+
			"\n\tIf the address moved, the repair is SITE_STAMP_URL in the Makefile, which is where"+
			"\n\tthis check is given the address; site-address-guard names every other file in the"+
			"\n\ttree that declares it, so none of them is left behind",
			c.where, c.attempts, err)
	case errors.Is(err, errSiteRefused):
		return fmt.Errorf("%s "+openingRefused+": %v."+
			"\n\tThis is not the publication: a 401, 403 or 429 means the address answered, so the"+
			"\n\tfile can be there and readable and this client still not be let through."+
			"\n\tPublishing the site again changes nothing here, and the repair is the rule on the"+
			"\n\tedge that serves the site, which is the maintainer's to change."+
			"\n\tA 429 is this class too: the edge answered, and what it answered is to ask less"+
			"\n\toften."+
			"\n\tSo that rule can allow a named client rather than an anonymous one, the request"+
			"\n\tidentifies itself as:"+
			"\n\t  %s"+
			"\n\tRed and not skipped, for the reason the other classes carry: not knowing is not"+
			"\n\tagreeing, and this says nothing about whether the site is behind",
			c.where, err, siteStampUserAgentValue())
	case errors.Is(err, errSiteUnreadable):
		return fmt.Errorf("%s "+openingUnreadable+": %v."+
			"\n\tExpected once, on the first run after the stamp landed in the tree: a site published"+
			"\n\tbefore it has no /version.json at all, and that first red is the signal to publish"+
			"\n\trather than a defect to repair."+
			"\n\tRepublish the site by hand from the release tag, the step written in"+
			"\n\thandbook/releases/index.md. If the file is there and this still fires, the site was"+
			"\n\tbuilt by something other than `make docs`",
			c.where, err)
	case err != nil:
		return err
	}
	if stamp.Release != c.release {
		return fmt.Errorf(openingBehind+" %q and the latest release is %q."+
			"\n\tThe site is published by hand, from the release tag, and nothing republishes it on"+
			"\n\ta release: that decision is why this check exists, because automating it would keep"+
			"\n\ta publishing token in reach of third-party code on every release."+
			"\n\tRepublish the site from the release tag and this goes green on its own. The step is"+
			"\n\twritten in handbook/releases/index.md."+
			"\n\tThe site reports describe=%q commit=%q built=%q",
			stamp.Release, c.release, stamp.Describe, stamp.Commit, stamp.Built)
	}
	// Discarded like every other check's green line: out is the process's own stdout, and a check
	// that aborted because its verdict would not print has nowhere left to report that.
	_, _ = fmt.Fprintf(out, "site-stamp-check: the published site documents %q, which is the latest release;"+
		" it was built from commit %q at %q\n", stamp.Release, stamp.Commit, stamp.Built)
	return nil
}

// readWithRetry asks the site up to attempts times, retrying only what can be transient.
//
// An unreadable answer returns on the first try: a 404 or a body that is not the stamp is the same
// on the second attempt, and spending the wait on it delays the red without changing it. A refused
// one returns on the first try as well, and the uncomfortable member of that class is the 429: it
// is the one status here that asking again could clear, and asking again is also the one thing it
// asked this client not to do. Retrying it would be the check arguing with the answer it got.
func (c siteStampCheck) readWithRetry(ctx context.Context) (siteStamp, error) {
	var stamp siteStamp
	var err error
	for attempt := 1; attempt <= c.attempts; attempt++ {
		stamp, err = c.read(ctx)
		if err == nil {
			return stamp, nil
		}
		if !errors.Is(err, errSiteUnreachable) {
			return siteStamp{}, err
		}
		if attempt == c.attempts {
			break
		}
		select {
		case <-ctx.Done():
			return siteStamp{}, fmt.Errorf("%w: %q", errSiteUnreachable, ctx.Err().Error())
		case <-time.After(c.wait):
		}
	}
	return siteStamp{}, err
}

// fetchSiteStamp reads the stamp over HTTP and classifies every way that can fail.
//
// The split between the three classes is by who owns the outcome. A transport error and a 5xx are
// the site failing to answer, and both can pass; 401, 403 and 429 are the edge in front of the site
// refusing this client, which no republication touches; any other non-200, and a body that will not
// decode into the stamp, are answers the site stands behind.
//
// The request says who it is. Without a User-Agent it goes out with the Go library's default, which
// to an edge rule is an anonymous client from a datacentre range, and that is the shape of client
// such rules exist to turn away.
func fetchSiteStamp(ctx context.Context, client *http.Client, address string) (siteStamp, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return siteStamp{}, fmt.Errorf("%w: the address will not build a request: %q",
			errSiteUnreadable, err.Error())
	}
	req.Header.Set("User-Agent", siteStampUserAgentValue())
	resp, err := client.Do(req)
	if err != nil {
		return siteStamp{}, fmt.Errorf("%w: %q", errSiteUnreachable, err.Error())
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= http.StatusInternalServerError {
		return siteStamp{}, fmt.Errorf("%w: HTTP %q", errSiteUnreachable, resp.Status)
	}
	switch resp.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusTooManyRequests:
		return siteStamp{}, fmt.Errorf("%w: HTTP %q", errSiteRefused, resp.Status)
	}
	if resp.StatusCode != http.StatusOK {
		return siteStamp{}, fmt.Errorf("%w: HTTP %q", errSiteUnreadable, resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, siteStampBodyLimit))
	if err != nil {
		return siteStamp{}, fmt.Errorf("%w: the body stopped arriving: %q", errSiteUnreachable, err.Error())
	}
	var stamp siteStamp
	if err := json.Unmarshal(body, &stamp); err != nil {
		return siteStamp{}, fmt.Errorf("%w: the body is not the JSON object this check reads: %q",
			errSiteUnreadable, err.Error())
	}
	if err := stamp.validate(); err != nil {
		return siteStamp{}, fmt.Errorf("%w: %v", errSiteUnreadable, err)
	}
	return stamp, nil
}

// requireAddress refuses an invocation that named no address to read.
//
// A refusal and not a default. The value lives in the Makefile now, and the one thing that would
// undo that is a fallback here: the next person in a hurry passes no -url, it works, and the
// hostname is back in the binary. Fail-closed costs one flag at the call site, which `make
// site-stamp-check` already writes.
func requireAddress(address string) error {
	if address != "" {
		return nil
	}
	return errors.New(openingNoAddress + ", so this check concluded nothing." +
		"\n\t-url is required and arrived empty or absent. The address is deliberately not compiled" +
		"\n\tinto this binary: it is the supplier's hostname, and this binary is installed in a" +
		"\n\tclient's environment, where an address nobody there can act on is a question somebody" +
		"\n\tthere has to answer." +
		"\n\tThe caller declares it. `make site-stamp-check` does, in SITE_STAMP_URL, and" +
		"\n\tsite-address-guard keeps that declaration in step with every other file that names the" +
		"\n\tsite")
}

// requireTransportIntegrity refuses an address whose answer could be forged in transit.
//
// This check carries no credential, so the only thing standing between it and a forged agreement is
// the transport: over plaintext, anything on the path can answer with the tag the check wants to
// see and turn a verification into a rubber stamp. https is required, and plain http is allowed
// only against a loopback address, which is what the cases that measure the three refusals use.
func requireTransportIntegrity(address string) error {
	parsed, err := url.Parse(address)
	if err != nil {
		return fmt.Errorf("the address will not parse: %q", err.Error())
	}
	switch parsed.Scheme {
	case "https":
		return nil
	case "http":
		host := parsed.Hostname()
		if host == "localhost" {
			return nil
		}
		if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
			return nil
		}
		return fmt.Errorf("plain http to %q is refused: this check holds no credential, so a forged"+
			" answer on the path would make it agree. Use https, or a loopback address in a test", host)
	default:
		return fmt.Errorf("the scheme %q is not one this check reads; it speaks https", parsed.Scheme)
	}
}

// cmdSiteStampCheck parses the site-stamp-check subcommand's flags and compares the published
// documentation site's stamp with the release passed in.
//
// `make site-stamp-check` calls this, and the scheduled workflow calls that target. The latest
// release arrives as a flag rather than being read from the GitHub API here, for one reason that
// decides the design: the comparison has to be runnable against a controlled release and a
// controlled site, and a check that asked GitHub itself could only be exercised against the real
// repository's real releases.
func cmdSiteStampCheck(args []string) int {
	fs := flag.NewFlagSet("site-stamp-check", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	address := fs.String("url", "", "the published site's stamp; required, declared by whoever calls")
	release := fs.String("release", "", "the latest published release the site should document")
	timeout := fs.Duration("timeout", 15*time.Second, "deadline for one attempt at reading the stamp")
	wait := fs.Duration("retry-wait", 5*time.Second, "how long to wait before the single retry")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if err := requireAddress(*address); err != nil {
		fmt.Fprintf(os.Stderr, "site-stamp-check: %v\n", err)
		return 1
	}
	if err := requireTransportIntegrity(*address); err != nil {
		fmt.Fprintf(os.Stderr, "site-stamp-check: %v\n", err)
		return 1
	}
	client := &http.Client{Timeout: *timeout}
	check := siteStampCheck{
		read: func(ctx context.Context) (siteStamp, error) {
			return fetchSiteStamp(ctx, client, *address)
		},
		where:    *address,
		release:  *release,
		attempts: siteStampAttempts,
		wait:     *wait,
	}
	if err := check.run(context.Background(), os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "site-stamp-check: %v\n", err)
		return 1
	}
	return 0
}
