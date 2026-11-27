// SPDX-License-Identifier: AGPL-3.0-only

// Package browsererror owns the sink a chromedp browser's error channel is pointed at, for every
// suite in this repository that installs one.
//
// It exists for one message. chromedp's node event handler has no case for
// dom.EventTopLayerElementsUpdated (chromedp@v0.16.0/target.go, the switch ending in "unhandled node
// event %T"), so every time a page puts an element in the top layer -- which every <dialog> opened
// with showModal() does -- the error channel carries a line saying so. The gate run of 27/11 logged
// 1010 of them in internal/webtest, and reading the one red line that mattered meant scrolling past
// all of them. It is not a defect signal: the event names no node, the handler has nothing to keep,
// and reading by Evaluate or Poll never passes through the node cache at all.
//
// Dropping the line is not the same as not caring, which is the whole reason the count is kept and
// reported once: the next unhandled event type still appears, in full, and the day this count moves
// it is written down where someone reads it. The rule is equality against the rendered message and
// never a prefix or a substring, so an unhandled event of any other type renders a different string
// and passes through untouched.
//
// Same structural reason to live down here as internal/browserprofile: the suites that start a
// browser cannot all import one another, because the browser tests of internal/httpapi are in
// package httpapi and internal/webtest imports internal/httpapi. This package imports nothing of
// this project.
package browsererror

import (
	"fmt"
	"sync/atomic"
)

// TopLayerElementsUpdated is the one message this package drops, rendered exactly as chromedp's node
// event handler writes it. Exported so that a test asserting on the rule names the same string the
// rule uses, rather than a copy of it that can drift.
const TopLayerElementsUpdated = "unhandled node event *dom.EventTopLayerElementsUpdated"

// Sink is the error channel of one or more browsers: the function to hand to chromedp.WithErrorf,
// plus the count of what it dropped. Safe for concurrent use, which it needs to be: chromedp calls
// the hook from the goroutine reading its own connection, and a suite runs many browsers.
type Sink struct {
	print      func(format string, args ...any)
	suppressed atomic.Int64
}

// NewSink returns a Sink that writes everything it does not drop through print, which is where the
// caller decides the destination and the prefix. Injected rather than fixed to log.Printf so that a
// test of the rule records what came through instead of capturing output.
func NewSink(print func(format string, args ...any)) *Sink {
	return &Sink{print: print}
}

// Printf is the function to pass to chromedp.WithErrorf. It drops the one message this package is
// about, counting it, and passes everything else to print with the caller's own format and arguments
// untouched -- never the rendered string, so a destination that formats differently still can.
func (s *Sink) Printf(format string, args ...any) {
	if fmt.Sprintf(format, args...) == TopLayerElementsUpdated {
		s.suppressed.Add(1)
		return
	}
	s.print(format, args...)
}

// Suppressed reports how many messages have been dropped so far.
func (s *Sink) Suppressed() int {
	return int(s.suppressed.Load())
}

// Summary is the one line a run prints about what it dropped, and the empty string when it dropped
// nothing: a run with no top-layer element should say nothing rather than report a zero. It names the
// count and the message, because a count without the message is a number nobody can act on, and the
// message without the count hides the day it jumps.
func (s *Sink) Summary() string {
	n := s.Suppressed()
	if n == 0 {
		return ""
	}
	return fmt.Sprintf("browsererror: suppressed %d line(s) of %q, which chromedp has no case for "+
		"and every top-layer element produces; no other message was suppressed", n, TopLayerElementsUpdated)
}
