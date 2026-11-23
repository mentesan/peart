# SPDX-License-Identifier: AGPL-3.0-only
#
# flatten-go-continuations.awk reads Go files and prints one record per logical line, as
# <file>:<line where that logical line begins>:<text>, joining a line that ends in an operator to
# the line that continues it. A guard that greps this stream reads a term the same way whether the
# author wrote it on one line or let it wrap, and its output keeps the file:line:text shape grep -n
# already gave it.
#
# Why Go needs this at all, since a statement is supposed to fit a line: it does not have to. Go
# allows a selector to break after the dot, and gofmt leaves the break exactly as written, measured
# with gofmt -l on a probe, which reports nothing. The idiom is in this tree, in the very packages
# the browser guards sweep: internal/webtest/session.go:126 and internal/portaltest/session.go:94
# both chain With… calls one per line. A string broken with a trailing + is more common still. So
# `chromedp.Click(` and `+ ".click()"` can each be written across two lines, a line-based search
# misses both, and the guard then reports a clean suite, which is the one answer it must not give
# by accident (task THE-GUARD-READS-PROSE-THE-WAY-PROSE-IS-WRITTEN).
#
# The boundary is the operator, which is narrower than the markdown block boundary
# handbook-methodology-check needs and is the right unit here: a line is joined to the next only
# when it ends in `.` or `+`, the two breaks that can split the terms these guards look for. A
# comment is never joined, which is the one case where a trailing full stop means a sentence rather
# than a selector, and this file would otherwise glue the line below every comment that ends in a
# full stop to that comment.
#
# Only `.` and `+`, and not every operator Go can break after: a wider rule would join lines that no
# term under watch can span, and each join is a chance to invent a match the file does not contain.
# A guard whose term can be split by another operator adds that operator here, with the term named
# in the commit, rather than this growing a general line joiner for a case nobody has.

function flush() {
	if (open) {
		printf "%s:%d:%s\n", name, start, record
	}
	open = 0
	record = ""
	start = 0
}

function isComment(text) {
	return text ~ /^\/\//
}

function continues(text) {
	return text ~ /[.+]$/ && !isComment(text)
}

FNR == 1 {
	flush()
	name = FILENAME
}

{
	line = $0
	sub(/[ \t\r]+$/, "", line)
	trimmed = line
	sub(/^[ \t]+/, "", trimmed)
	if (open) {
		record = record trimmed
	} else {
		record = line
		start = FNR
		open = 1
	}
	if (!continues(trimmed)) {
		flush()
	}
}

END {
	flush()
}
