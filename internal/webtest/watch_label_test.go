// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"testing"

	"github.com/chromedp/cdproto/log"
)

// TestWatcherLabelsLogEntriesByWhatTheyAre feeds entries straight into the Watcher instead of
// waiting for a browser to produce them. That is the only way to assert the label of an entry the
// browser emits on one version and not on another: the Permissions-Policy warning this task came
// from is invisible on Chrome 158, which is why the local suite was green while the runner's was
// not. It also asserts the reach, in both directions, so a later attempt to quiet the guard by
// dropping Log entries fails here.
func TestWatcherLabelsLogEntriesByWhatTheyAre(t *testing.T) {
	tests := []struct {
		name   string
		source log.Source
		text   string
		want   string
	}{
		{
			name:   "CSP violation, security-sourced",
			source: log.SourceSecurity,
			text: "Refused to execute inline script because it violates the following " +
				"Content Security Policy directive: \"script-src 'self'\"",
			want: "CSP violation: Refused to execute inline script because it violates the " +
				"following Content Security Policy directive: \"script-src 'self'\"",
		},
		{
			// The text decides, not the source: an entry naming the policy is a CSP violation
			// whatever domain Chrome attributed it to.
			name:   "CSP violation, some other source",
			source: log.SourceOther,
			text:   "Content Security Policy blocked something",
			want:   "CSP violation: Content Security Policy blocked something",
		},
		{
			// The entry this task exists for, verbatim from the runner's log.
			name:   "security-sourced entry that is not about CSP",
			source: log.SourceSecurity,
			text:   "Error with Permissions-Policy header: Unrecognized feature: 'some-feature'.",
			want: "browser security log entry: Error with Permissions-Policy header: " +
				"Unrecognized feature: 'some-feature'.",
		},
		{
			// Still ignored, exactly as before: this guard was never a general log collector.
			name:   "network error, neither security-sourced nor about CSP",
			source: log.SourceNetwork,
			text:   "Failed to load resource: the server responded with a status of 404 (Not Found)",
			want:   "",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := &Watcher{}
			w.handle(&log.EventEntryAdded{Entry: &log.Entry{Source: tt.source, Text: tt.text}})
			got := w.Violations()
			if tt.want == "" {
				if len(got) != 0 {
					t.Errorf("entry was collected as %q; this source and text must be ignored", got)
				}
				return
			}
			if len(got) != 1 {
				t.Fatalf("collected %d entries, want 1: %q", len(got), got)
			}
			if got[0] != tt.want {
				t.Errorf("label =\n  %q\nwant\n  %q", got[0], tt.want)
			}
		})
	}
}

// TestWatcherSurvivesAnEntrylessEvent keeps the nil guard honest: Chrome has no reason to send one,
// but a listener that panics takes the whole package down with it rather than failing one test.
func TestWatcherSurvivesAnEntrylessEvent(t *testing.T) {
	w := &Watcher{}
	w.handle(&log.EventEntryAdded{})
	if got := w.Violations(); len(got) != 0 {
		t.Errorf("an event with no entry was collected as %q", got)
	}
}
