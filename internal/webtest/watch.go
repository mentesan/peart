// SPDX-License-Identifier: AGPL-3.0-only

package webtest

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/chromedp/cdproto/log"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
)

// Watcher is the utility task 8.5 asks for by name: it collects every Content-Security-Policy
// violation, console error and uncaught exception a browser session reports for as long as it is
// listening, and Assert fails the test if it saw any at all. Without this, a CSP violation or a
// broken component only shows up if someone happens to have devtools open -- CLAUDE.md invariant 14
// calls CSP an architecture restriction, not configuration, and this is what makes a regression fail
// a test instead of quietly shipping.
type Watcher struct {
	mu         sync.Mutex
	violations []string
}

// NewWatcher attaches w to ctx's browser target and enables the CDP domains its events depend on
// (Log, for CSP violations; Runtime, for console.error calls and uncaught exceptions). Call it before
// any navigation: chromedp.ListenTarget only sees events emitted after the listener is registered, so
// a Watcher attached mid-test would miss whatever already happened.
func NewWatcher(ctx context.Context, t *testing.T) *Watcher {
	t.Helper()
	w := &Watcher{}
	chromedp.ListenTarget(ctx, w.handle)
	if err := chromedp.Run(ctx, log.Enable(), runtime.Enable()); err != nil {
		// What the browser itself printed on the way up, captured by newBrowserContext: this is the
		// first thing every browser test runs, so it is where a browser that never came up is reported
		// (task DIALOG-TRIGGER-CLICK-LANDS, which removed a second probe that said the same thing later).
		t.Fatalf("webtest: enable browser event capture: %v; the browser said: %s", err, browserSaid(ctx))
	}
	return w
}

func (w *Watcher) handle(ev any) {
	switch e := ev.(type) {
	case *log.EventEntryAdded:
		if e.Entry == nil {
			return
		}
		if label, ok := securityLogLabel(e.Entry); ok {
			w.add(label)
		}
	case *runtime.EventConsoleAPICalled:
		if e.Type == "error" {
			w.add("console error: " + consoleArgsText(e.Args))
		}
	case *runtime.EventExceptionThrown:
		if e.ExceptionDetails != nil {
			w.add("uncaught exception: " + e.ExceptionDetails.Text)
		}
	}
}

// securityLogLabel reports how a Log-domain entry should be named in a failure message, and whether
// it is one a browser test must fail on at all.
//
// Chrome reports a CSP violation through the Log domain, naming the policy in the entry's text, and
// everything else it considers a security problem arrives the same way, tagged with source
// "security". Both still fail the test: the reach here is exactly the reach this detection always
// had, and narrowing it is the wrong fix for a red suite. What changed is that they no longer share
// one label. A Permissions-Policy header naming a feature the browser dropped is a security-sourced
// entry and not a CSP violation at all, and announcing it as one sent a whole run's worth of
// unrelated failures to the wrong place before anybody read the text (task
// THE-POLICY-DOES-NOT-NAME-A-FEATURE-THE-BROWSER-DROPPED).
//
// The order matters: the text is asked first, because an entry can name the policy and carry some
// other source, and that one is a CSP violation whatever Chrome tagged it with.
func securityLogLabel(entry *log.Entry) (string, bool) {
	if entry == nil {
		return "", false
	}
	if strings.Contains(entry.Text, "Content Security Policy") {
		return "CSP violation: " + entry.Text, true
	}
	if entry.Source == log.SourceSecurity {
		return "browser security log entry: " + entry.Text, true
	}
	return "", false
}

func (w *Watcher) add(msg string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.violations = append(w.violations, msg)
}

// Violations returns every message collected so far, in the order observed.
func (w *Watcher) Violations() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := make([]string, len(w.violations))
	copy(out, w.violations)
	return out
}

// Assert fails t, listing every message collected, if the browser reported any CSP violation,
// console error or uncaught exception since NewWatcher. Call it after the actions that exercise the
// page under test.
func (w *Watcher) Assert(t *testing.T) {
	t.Helper()
	violations := w.Violations()
	if len(violations) > 0 {
		t.Errorf("browser reported %d problem(s):\n%s", len(violations), strings.Join(violations, "\n"))
	}
}

// consoleArgsText renders a console.error call's arguments as a single line for a test failure
// message. It only needs to be readable, not to reproduce console formatting exactly: each argument's
// own Value (or, failing that, its Description -- an object with no JSON representation, most
// commonly an Error) is joined with a space.
func consoleArgsText(args []*runtime.RemoteObject) string {
	parts := make([]string, 0, len(args))
	for _, a := range args {
		if a == nil {
			continue
		}
		if len(a.Value) > 0 {
			parts = append(parts, string(a.Value))
			continue
		}
		if a.Description != "" {
			parts = append(parts, a.Description)
			continue
		}
		parts = append(parts, fmt.Sprintf("<%s>", a.Type))
	}
	return strings.Join(parts, " ")
}
