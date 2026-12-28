// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// goodStamp is what the docs target writes for a build taken exactly at a release tag.
func goodStamp(release string) siteStamp {
	return siteStamp{
		Release:  release,
		Describe: release,
		Commit:   "390fab6c2af223b134f8959cd8efce140ea82b90",
		Built:    "2026-12-07T19:57:29Z",
	}
}

// siteStampClasses is the three classes reading the stamp can fail in, together, for the cases that
// assert an answer landed in one of them and not in another.
//
// Here and not beside the sentinels themselves: nothing in the production path iterates them, and a
// slice there would be a mutable package-level value kept for the benefit of a test.
var siteStampClasses = []error{errSiteUnreachable, errSiteUnreadable, errSiteRefused}

// readerReturning answers every attempt with the same stamp and error, counting the attempts.
func readerReturning(stamp siteStamp, err error, calls *int) siteStampReader {
	return func(context.Context) (siteStamp, error) {
		*calls++
		return stamp, err
	}
}

// TestSiteStampCheckDistinguishesItsFourReds is the case the whole check exists for: the four
// failures call for four different actions, so each has to open with a different clause and none
// may be mistaken for another. The agreement is in the same table, because a check that refuses
// everything distinguishes nothing.
func TestSiteStampCheckDistinguishesItsFourReds(t *testing.T) {
	cases := []struct {
		name string
		// stamp and readErr are what the site answers with.
		stamp   siteStamp
		readErr error
		release string
		// wantOpening is the first clause of the refusal, which is what tells the four apart.
		wantOpening string
		// wantMentions are substrings the message must carry, the ones a reader acts on.
		wantMentions []string
		// wantAbsent are substrings the message must not carry. It exists for the edge refusal,
		// whose whole defect was carrying advice that belongs to another red: an assertion that the
		// message says the right thing cannot see a message that also says the wrong thing.
		wantAbsent []string
		wantGreen  string
	}{
		{
			name:      "the site documents the latest release",
			stamp:     goodStamp("v1.0.0"),
			release:   "v1.0.0",
			wantGreen: `the published site documents "v1.0.0", which is the latest release`,
		},
		{
			name:        "the site is behind",
			stamp:       goodStamp("v0.9.0-rc1"),
			release:     "v1.0.0",
			wantOpening: `the published site documents release "v0.9.0-rc1" and the latest release is "v1.0.0"`,
			wantMentions: []string{
				"Republish the site from the release tag",
				"handbook/releases/index.md",
			},
		},
		{
			name:        "the stamp is not there",
			readErr:     fmt.Errorf("%w: HTTP %q", errSiteUnreadable, "404 Not Found"),
			release:     "v1.0.0",
			wantOpening: "answered, and carries no stamp this check can read",
			wantMentions: []string{
				"404 Not Found",
				"first red is the signal to publish",
				"handbook/releases/index.md",
			},
		},
		{
			name:        "the edge turned this client away",
			readErr:     fmt.Errorf("%w: HTTP %q", errSiteRefused, "403 Forbidden"),
			release:     "v1.0.0",
			wantOpening: "answered, and the edge serving it turned this client away",
			wantMentions: []string{
				"403 Forbidden",
				"edge that serves the site",
				"peart-site-stamp-check/",
			},
			// The 403 of scheduled run 19 printed "Republish the site by hand from the release tag",
			// which is the unreadable refusal's advice and does nothing for a file that is already
			// published. Naming the edge is half the repair; not naming the publication is the
			// other half, and only this list can fail on it.
			wantAbsent: []string{
				"Republish",
				"republish",
				"handbook/releases/index.md",
			},
		},
		{
			name:        "the site did not answer",
			readErr:     fmt.Errorf("%w: %q", errSiteUnreachable, "dial tcp: connection refused"),
			release:     "v1.0.0",
			wantOpening: "did not answer, on 2 attempt(s)",
			wantMentions: []string{
				"connection refused",
				"not a claim that the site is behind",
				"SITE_STAMP_URL in the Makefile",
			},
		},
		{
			name:        "nothing was given to compare against",
			stamp:       goodStamp("v1.0.0"),
			release:     "",
			wantOpening: "no release was given to compare against",
			wantMentions: []string{
				"not a verdict about the site",
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			check := siteStampCheck{
				read:     readerReturning(tc.stamp, tc.readErr, &calls),
				where:    "https://example.invalid/version.json",
				release:  tc.release,
				attempts: siteStampAttempts,
			}
			var out strings.Builder
			err := check.run(context.Background(), &out)
			if tc.wantOpening == "" {
				if err != nil {
					t.Fatalf("run() = %v, want nil", err)
				}
				if !strings.Contains(out.String(), tc.wantGreen) {
					t.Fatalf("green line = %q, want it to contain %q", out.String(), tc.wantGreen)
				}
				return
			}
			if err == nil {
				t.Fatalf("run() = nil, want a refusal opening with %q", tc.wantOpening)
			}
			if out.Len() != 0 {
				t.Fatalf("a refusal wrote %q to stdout, want nothing", out.String())
			}
			if !strings.Contains(err.Error(), tc.wantOpening) {
				t.Fatalf("run() = %q, want it to contain the opening %q", err, tc.wantOpening)
			}
			for _, want := range tc.wantMentions {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("run() = %q, want it to mention %q", err, want)
				}
			}
			for _, unwanted := range tc.wantAbsent {
				if strings.Contains(err.Error(), unwanted) {
					t.Fatalf("run() = %q, want it not to mention %q: that advice belongs to another"+
						" red, and printing it here sends the one person who reads this to a repair"+
						" that changes nothing", err, unwanted)
				}
			}
		})
	}
}

// TestSiteStampRefusalsAreFiveDistinctSentences is the other half of the property above, and it is
// a separate case because the one above would pass if two refusals shared a shape and each merely
// contained its own substring. Here the five are compared with each other.
//
// It compares the openings as values and not the rendered sentences, and that is a correction a
// mutation forced. The first version cut each refusal at its first ".\n" and compared the pieces:
// under a planted defect that gave the unreadable outcome the unreachable template, the two pieces
// still differed, because the interpolated detail differed, and the case stayed green while the
// defect it exists to catch was in the tree. What a reader in a hurry recognises is the shape, so
// the shape is what is measured.
func TestSiteStampRefusalsAreFiveDistinctSentences(t *testing.T) {
	for a := range siteStampOpenings {
		for b := range siteStampOpenings {
			if a == b {
				continue
			}
			first, second := siteStampOpenings[a], siteStampOpenings[b]
			if strings.Contains(first.opening, second.opening) {
				t.Fatalf("the %s opening %q contains the %s opening %q, so one red reads as the other",
					first.outcome, first.opening, second.outcome, second.opening)
			}
		}
	}
	calls := 0
	cases := []struct {
		outcome string
		stamp   siteStamp
		readErr error
		release string
	}{
		{outcome: "behind", stamp: goodStamp("v0.9.0-rc1"), release: "v1.0.0"},
		{
			outcome: "unreadable",
			readErr: fmt.Errorf("%w: HTTP %q", errSiteUnreadable, "404 Not Found"),
			release: "v1.0.0",
		},
		{
			outcome: "unreachable",
			readErr: fmt.Errorf("%w: %q", errSiteUnreachable, "dial tcp: connection refused"),
			release: "v1.0.0",
		},
		{outcome: "no release", stamp: goodStamp("v1.0.0")},
		{
			outcome: "refused",
			readErr: fmt.Errorf("%w: HTTP %q", errSiteRefused, "403 Forbidden"),
			release: "v1.0.0",
		},
	}
	if len(cases) != len(siteStampOpenings) {
		t.Fatalf("%d case(s) for %d opening(s): every outcome has to be reached, or an opening that"+
			" no refusal uses would pass as distinct", len(cases), len(siteStampOpenings))
	}
	for _, tc := range cases {
		t.Run(tc.outcome, func(t *testing.T) {
			check := siteStampCheck{
				read:     readerReturning(tc.stamp, tc.readErr, &calls),
				where:    "https://example.invalid/version.json",
				release:  tc.release,
				attempts: siteStampAttempts,
			}
			err := check.run(context.Background(), &strings.Builder{})
			if err == nil {
				t.Fatal("run() = nil, want a refusal")
			}
			for _, o := range siteStampOpenings {
				carries := strings.Contains(err.Error(), o.opening)
				if o.outcome == tc.outcome && !carries {
					t.Fatalf("the %s refusal does not carry its own opening %q: %q",
						tc.outcome, o.opening, err)
				}
				if o.outcome != tc.outcome && carries {
					t.Fatalf("the %s refusal carries the %s opening %q, so a scheduled job's output"+
						" sends whoever reads it to the wrong repair: %q",
						tc.outcome, o.outcome, o.opening, err)
				}
			}
		})
	}
}

// TestSiteStampRefusesAnAbsentAddress is the refusal that came with moving the address out of this
// binary: no -url, no verdict.
//
// It asserts the distinctness too, against all five openings and in both directions, because this
// refusal shares an output stream with them and is the one that sends a reader to a different file.
// It is not a member of siteStampOpenings for the reason written beside that slice -- the five are
// reached through run(), this one before run() is ever constructed -- and that is exactly why the
// comparison has to be made here rather than inherited from the case that compares those five.
func TestSiteStampRefusesAnAbsentAddress(t *testing.T) {
	err := requireAddress("")
	if err == nil {
		t.Fatal(`requireAddress("") = nil, want a refusal: a default address is what this removed`)
	}
	for _, want := range []string{
		openingNoAddress,
		"-url is required",
		"SITE_STAMP_URL",
		"site-address-guard",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("the refusal does not say %q, so it does not say what to do: %v", want, err)
		}
	}
	for _, o := range siteStampOpenings {
		if strings.Contains(err.Error(), o.opening) {
			t.Fatalf("the absent-address refusal carries the %s opening %q, so it reads as a verdict"+
				" about the site: %v", o.outcome, o.opening, err)
		}
		if strings.Contains(o.opening, openingNoAddress) || strings.Contains(openingNoAddress, o.opening) {
			t.Fatalf("the absent-address opening %q and the %s opening %q contain one another",
				openingNoAddress, o.outcome, o.opening)
		}
	}
	if err := requireAddress("https://docs.example.org/version.json"); err != nil {
		t.Fatalf("requireAddress(an address) = %v, want nil", err)
	}
}

// TestSiteStampRetriesOnlyWhatCanBeTransient measures the retry from both sides. One retry absorbs
// a network oscillation, which is what keeps a scheduled check from being read as noise; spending
// it on a 404 would only delay a red that is already decided.
func TestSiteStampRetriesOnlyWhatCanBeTransient(t *testing.T) {
	cases := []struct {
		name      string
		readErr   error
		wantCalls int
	}{
		{"unreachable is asked twice", fmt.Errorf("%w: %q", errSiteUnreachable, "refused"), 2},
		{"unreadable is asked once", fmt.Errorf("%w: HTTP %q", errSiteUnreadable, "404"), 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			check := siteStampCheck{
				read:     readerReturning(siteStamp{}, tc.readErr, &calls),
				where:    "https://example.invalid/version.json",
				release:  "v1.0.0",
				attempts: siteStampAttempts,
			}
			if err := check.run(context.Background(), &strings.Builder{}); err == nil {
				t.Fatal("run() = nil, want a refusal")
			}
			if calls != tc.wantCalls {
				t.Fatalf("the site was asked %d time(s), want %d", calls, tc.wantCalls)
			}
		})
	}
}

// TestSiteStampRetrySucceedsOnTheSecondAttempt is the case the retry exists for, and the one the
// two above cannot show: a single oscillation has to end green rather than merely be retried.
func TestSiteStampRetrySucceedsOnTheSecondAttempt(t *testing.T) {
	calls := 0
	check := siteStampCheck{
		read: func(context.Context) (siteStamp, error) {
			calls++
			if calls == 1 {
				return siteStamp{}, fmt.Errorf("%w: %q", errSiteUnreachable, "i/o timeout")
			}
			return goodStamp("v1.0.0"), nil
		},
		where:    "https://example.invalid/version.json",
		release:  "v1.0.0",
		attempts: siteStampAttempts,
	}
	var out strings.Builder
	if err := check.run(context.Background(), &out); err != nil {
		t.Fatalf("run() = %v, want nil after one retry", err)
	}
	if calls != 2 {
		t.Fatalf("the site was asked %d time(s), want 2", calls)
	}
	if !strings.Contains(out.String(), `documents "v1.0.0"`) {
		t.Fatalf("green line = %q", out.String())
	}
}

// TestFetchSiteStampClassifiesEveryAnswer holds the HTTP side to the same two classes, over a real
// server. The split is by who owns the outcome: a 5xx is the site failing to answer and can pass, a
// 404 or a body that is not the stamp is an answer the site stands behind.
func TestFetchSiteStampClassifiesEveryAnswer(t *testing.T) {
	cases := []struct {
		name    string
		status  int
		body    string
		wantErr error
		// wantMention is what the message has to carry so the reader knows which answer came.
		wantMention string
		wantRelease string
	}{
		{name: "the stamp", status: 200, body: `{"release":"v1.0.0","describe":"v1.0.0",` +
			`"commit":"390fab6c2af2","built":"2026-12-07T19:57:29Z"}`, wantRelease: "v1.0.0"},
		{
			name: "no stamp there", status: 404, body: "not found",
			wantErr: errSiteUnreadable, wantMention: "404",
		},
		{
			name: "the server is broken", status: 503, body: "upstream down",
			wantErr: errSiteUnreachable, wantMention: "503",
		},
		{
			name: "the body is the site's 404 page", status: 200, body: "<!doctype html>",
			wantErr: errSiteUnreadable, wantMention: "not the JSON object",
		},
		{
			name: "the object carries no release", status: 200, body: `{"commit":"abc"}`,
			wantErr: errSiteUnreadable, wantMention: "no release field",
		},
		{
			name: "a field is past the ceiling", status: 200,
			body:    `{"release":"` + strings.Repeat("v", siteStampFieldLimit+1) + `"}`,
			wantErr: errSiteUnreadable, wantMention: "past the 128 this check reads",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			stamp, err := fetchSiteStamp(context.Background(), srv.Client(), srv.URL+"/version.json")
			if tc.wantErr == nil {
				if err != nil {
					t.Fatalf("fetchSiteStamp() = %v, want nil", err)
				}
				if stamp.Release != tc.wantRelease {
					t.Fatalf("release = %q, want %q", stamp.Release, tc.wantRelease)
				}
				return
			}
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("fetchSiteStamp() = %v, want it to wrap %v", err, tc.wantErr)
			}
			for _, other := range siteStampClasses {
				if other != tc.wantErr && errors.Is(err, other) {
					t.Fatalf("fetchSiteStamp() = %v wraps %v as well as %v: the three classes decide"+
						" three different repairs, and an answer in two of them decides nothing",
						err, other, tc.wantErr)
				}
			}
			if !strings.Contains(err.Error(), tc.wantMention) {
				t.Fatalf("fetchSiteStamp() = %q, want it to mention %q", err, tc.wantMention)
			}
		})
	}
}

// TestFetchSiteStampCallsASiteThatIsNotThereUnreachable covers the one answer no handler can give,
// which is no answer at all: the port is closed, so the transport fails before any status exists.
func TestFetchSiteStampCallsASiteThatIsNotThereUnreachable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	address := srv.URL + "/version.json"
	srv.Close()
	client := &http.Client{Timeout: 2 * time.Second}
	_, err := fetchSiteStamp(context.Background(), client, address)
	if !errors.Is(err, errSiteUnreachable) {
		t.Fatalf("fetchSiteStamp() against a closed port = %v, want it to wrap %v", err, errSiteUnreachable)
	}
}

// TestFetchSiteStampSeparatesAnEdgeRefusalFromAnAnswerTheSiteOwns is the classification this task
// added, measured in both directions.
//
// Both directions, because one of them is the risk the other cannot see. That 403 lands in the new
// class is the point; that 404 did not follow it there is what says the new class took only the
// statuses meant for it, and a split that swallowed the rest would have moved every non-200 onto
// advice about an edge rule, which is the same defect the other way round.
func TestFetchSiteStampSeparatesAnEdgeRefusalFromAnAnswerTheSiteOwns(t *testing.T) {
	cases := []struct {
		name    string
		status  int
		wantErr error
	}{
		{"the edge refuses this client", http.StatusForbidden, errSiteRefused},
		{"the edge asks for a credential", http.StatusUnauthorized, errSiteRefused},
		{"the edge asks this client to slow down", http.StatusTooManyRequests, errSiteRefused},
		{"the file is not there", http.StatusNotFound, errSiteUnreadable},
		{"the address is gone", http.StatusGone, errSiteUnreadable},
		{"the site refuses the request itself", http.StatusBadRequest, errSiteUnreadable},
		{"the site is broken", http.StatusServiceUnavailable, errSiteUnreachable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
			}))
			defer srv.Close()
			_, err := fetchSiteStamp(context.Background(), srv.Client(), srv.URL+"/version.json")
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("HTTP %d = %v, want it to wrap %v", tc.status, err, tc.wantErr)
			}
			for _, other := range siteStampClasses {
				if other != tc.wantErr && errors.Is(err, other) {
					t.Fatalf("HTTP %d = %v wraps %v as well as %v, so the status decides two repairs",
						tc.status, err, other, tc.wantErr)
				}
			}
			if !strings.Contains(err.Error(), http.StatusText(tc.status)) {
				t.Fatalf("HTTP %d = %q, want the message to carry %q: a red that does not name the"+
					" status leaves its reader guessing which of these it was",
					tc.status, err, http.StatusText(tc.status))
			}
		})
	}
}

// TestFetchSiteStampIdentifiesItself reads the User-Agent back from a test server, which is the only
// place it can be read: a header the code sets and nothing receives is a header nobody can prove is
// sent.
//
// It asserts the shape and not the exact string, because the exact string carries the build version
// and would make this case a copy of the format constant. What an edge rule needs is a stable
// product token and somewhere to complain, so those are what is measured, and a browser's name is
// asserted absent because passing unnoticed is the opposite of the intent.
func TestFetchSiteStampIdentifiesItself(t *testing.T) {
	seen := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen <- r.Header.Get("User-Agent")
		_, _ = w.Write([]byte(`{"release":"v1.0.0"}`))
	}))
	defer srv.Close()
	if _, err := fetchSiteStamp(context.Background(), srv.Client(), srv.URL+"/version.json"); err != nil {
		t.Fatalf("fetchSiteStamp() = %v, want nil", err)
	}
	got := <-seen
	if got == "" {
		t.Fatal("the request carried no User-Agent header, so the edge sees an anonymous client")
	}
	if strings.HasPrefix(got, "Go-http-client/") {
		t.Fatalf("User-Agent = %q, which is the library default: the header was not set", got)
	}
	for _, want := range []string{"peart-site-stamp-check/", "https://github.com/mentesan/peart"} {
		if !strings.Contains(got, want) {
			t.Fatalf("User-Agent = %q, want it to carry %q: an edge rule has to be able to name this"+
				" client and whoever writes it has to be able to find out what it is", got, want)
		}
	}
	for _, unwanted := range []string{"Mozilla", "Chrome", "Safari"} {
		if strings.Contains(got, unwanted) {
			t.Fatalf("User-Agent = %q, want it not to carry %q: this check identifies itself, it does"+
				" not disguise itself as a browser", got, unwanted)
		}
	}
	if got != siteStampUserAgentValue() {
		t.Fatalf("the server saw %q and siteStampUserAgentValue() renders %q, so the refusal would"+
			" print a string the edge never saw", got, siteStampUserAgentValue())
	}
}

// TestRequireTransportIntegrityRefusesAForgeableAnswer is the case for the property that holds this
// check up in the absence of any credential: over plaintext to anywhere but loopback, whatever is
// on the path can answer with the tag the check wants to see.
func TestRequireTransportIntegrityRefusesAForgeableAnswer(t *testing.T) {
	cases := []struct {
		name    string
		address string
		wantErr string
	}{
		{"https anywhere", "https://docs.example.org/version.json", ""},
		{"http to a loopback address", "http://127.0.0.1:38123/version.json", ""},
		{"http to localhost", "http://localhost:38123/version.json", ""},
		{"http to ipv6 loopback", "http://[::1]:38123/version.json", ""},
		{"http to a remote host", "http://docs.example.org/version.json", "plain http"},
		{"http to a host that merely looks local", "http://localhost.example.net/v.json", "plain http"},
		{"a file on disk", "file:///tmp/version.json", "not one this check reads"},
		{"no scheme at all", "docs.example.org/version.json", "not one this check reads"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := requireTransportIntegrity(tc.address)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("requireTransportIntegrity(%q) = %v, want nil", tc.address, err)
				}
				return
			}
			if err == nil {
				t.Fatalf("requireTransportIntegrity(%q) = nil, want a refusal mentioning %q",
					tc.address, tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("requireTransportIntegrity(%q) = %q, want it to mention %q",
					tc.address, err, tc.wantErr)
			}
		})
	}
}

// TestSiteStampRefusalQuotesWhatTheSiteSent is why every value from the site is printed with %q.
// These bytes are chosen by whatever answers on that address, which makes them the most hostile
// input any command in this binary reads, and a scheduled job's output lands in a terminal.
func TestSiteStampRefusalQuotesWhatTheSiteSent(t *testing.T) {
	calls := 0
	hostile := "v1.0.0\x1b[2J\x1b[Hv9.9.9"
	check := siteStampCheck{
		read:     readerReturning(goodStamp(hostile), nil, &calls),
		where:    "https://example.invalid/version.json",
		release:  "v1.0.0",
		attempts: siteStampAttempts,
	}
	err := check.run(context.Background(), &strings.Builder{})
	if err == nil {
		t.Fatal("run() = nil, want the site reported as behind")
	}
	if strings.Contains(err.Error(), "\x1b") {
		t.Fatalf("run() = %q, and it carries a raw ESC: a control sequence from the site reached the"+
			" terminal, which can clear the screen and print a convincing line of its own", err)
	}
	if !strings.Contains(err.Error(), `\x1b[2J`) {
		t.Fatalf("run() = %q, want the escape rendered as its own letters rather than deleted: the"+
			" reader has to see that the site sent one", err)
	}
}
