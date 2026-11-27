// SPDX-License-Identifier: AGPL-3.0-only

package browsererror

import (
	"fmt"
	"strings"
	"testing"

	"github.com/chromedp/cdproto/dom"
)

// TestSinkDropsOnlyTheTopLayerMessage is the rule itself: the known message is dropped and counted,
// and an unhandled event of any other type comes through. The second case is the one that matters,
// because a filter that drops too much is exactly as bad as the log it was written to shorten, and
// the "unhandled node event %T" format alone cannot tell the two apart -- only the rendered type
// can, which is why the rule compares the rendered message.
func TestSinkDropsOnlyTheTopLayerMessage(t *testing.T) {
	// The format and argument chromedp itself passes, so that the case cannot pass against a message
	// this repository wrote down while the real one differs: the type name in the constant is the
	// type's own, printed by %T from a real cdproto event.
	const format = "unhandled node event %T"
	tests := []struct {
		name      string
		format    string
		args      []any
		wantPass  []string
		wantDrops int
	}{
		{
			name:      "the message chromedp emits for every top-layer element",
			format:    format,
			args:      []any{&dom.EventTopLayerElementsUpdated{}},
			wantDrops: 1,
		},
		{
			name:      "an unhandled node event of another type",
			format:    format,
			args:      []any{&dom.EventDocumentUpdated{}},
			wantPass:  []string{"unhandled node event *dom.EventDocumentUpdated"},
			wantDrops: 0,
		},
		{
			name:      "a message that is not about node events at all",
			format:    "executor for %q already exists",
			args:      []any{"session-1"},
			wantPass:  []string{`executor for "session-1" already exists`},
			wantDrops: 0,
		},
		{
			name:      "a longer message that merely contains the dropped one",
			format:    "%s and then some",
			args:      []any{TopLayerElementsUpdated},
			wantPass:  []string{TopLayerElementsUpdated + " and then some"},
			wantDrops: 0,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var passed []string
			s := NewSink(func(f string, a ...any) { passed = append(passed, fmt.Sprintf(f, a...)) })
			s.Printf(tc.format, tc.args...)

			if got := s.Suppressed(); got != tc.wantDrops {
				t.Errorf("Suppressed() = %d, want %d", got, tc.wantDrops)
			}
			if len(passed) != len(tc.wantPass) {
				t.Fatalf("print was called with %v, want %v", passed, tc.wantPass)
			}
			for i, want := range tc.wantPass {
				if passed[i] != want {
					t.Errorf("print call %d carried %q, want %q", i, passed[i], want)
				}
			}
		})
	}
}

// TestSinkPrintsTheCallersOwnFormat is why Printf passes format and args on rather than the string it
// rendered to compare: the destination decides the formatting, and a sink that handed over a rendered
// string would have turned every %-sign in a browser's own message into a verb for the destination to
// mangle.
func TestSinkPrintsTheCallersOwnFormat(t *testing.T) {
	var gotFormat string
	var gotArgs []any
	s := NewSink(func(f string, a ...any) { gotFormat, gotArgs = f, a })
	s.Printf("ignoring malformed incoming message: %#v", map[string]int{"id": 1})

	if gotFormat != "ignoring malformed incoming message: %#v" {
		t.Errorf("format reaching print is %q, want the caller's own", gotFormat)
	}
	if len(gotArgs) != 1 {
		t.Fatalf("print got %d argument(s), want the caller's one", len(gotArgs))
	}
}

// TestSinkSummary covers the two states the summary has, because a run that dropped nothing printing
// "suppressed 0" is noise of its own, and that is what this reports instead of only the filled case.
func TestSinkSummary(t *testing.T) {
	s := NewSink(func(string, ...any) {})
	if got := s.Summary(); got != "" {
		t.Errorf("Summary() = %q with nothing suppressed, want the empty string", got)
	}

	for range 3 {
		s.Printf("unhandled node event %T", &dom.EventTopLayerElementsUpdated{})
	}
	got := s.Summary()
	if got == "" {
		t.Fatal("Summary() is empty after three suppressed messages")
	}
	for _, want := range []string{"3 line(s)", TopLayerElementsUpdated} {
		if !strings.Contains(got, want) {
			t.Errorf("Summary() = %q, want it to name %q", got, want)
		}
	}
}
