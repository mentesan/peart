# SPDX-License-Identifier: AGPL-3.0-only
#
# doc-comment-guard.awk reads one Go file and reports a doc comment whose first word is not the name
# of the declaration immediately below it. Born from a defect that passed the gate and was caught in
# review: a var inserted between a function and its comment turned that comment into the var's
# documentation, leaving the function undocumented and the var described by sentences about
# something else.
#
# The rule is conditional, and that is what makes it total: it only speaks when a comment block is
# there. A declaration with no comment is not this guard's subject, and requiring one is a different
# rule with different exceptions.
#
# Only top-level exported declarations, and only outside _test.go: measured on this tree, non-test
# code has zero comments that open with another name, while test files have a handful whose opening
# is prose or a sibling's name, which is a judgement call and so belongs in convention rather than in
# a guard (CLAUDE.md, the guards section).
#
# A //go: line is a compiler directive, not documentation, and breaks the block rather than counting
# as its first line.

/^\/\/go:/ { inblock = 0; next }

/^\/\// {
  if (!inblock) { inblock = 1; first = $0 }
  next
}

{
  name = ""
  if (match($0, /^func \([^)]*\) [A-Z][A-Za-z0-9_]*/)) {
    name = substr($0, RSTART, RLENGTH); sub(/^func \([^)]*\) /, "", name)
  }
  else if (match($0, /^func [A-Z][A-Za-z0-9_]*/)) {
    name = substr($0, RSTART, RLENGTH); sub(/^func /, "", name)
  }
  else if ($0 ~ /^(type|var|const) [A-Z][A-Za-z0-9_]*([ \t]|$)/) { name = $2 }

  if (name != "" && inblock) {
    word = first
    sub(/^\/\/[ \t]*/, "", word)
    sub(/[^A-Za-z0-9_].*/, "", word)
    if (word != name) {
      printf "%s:%d: the comment above %s opens with %s\n", FILENAME, NR, name,
        (word == "" ? "no word at all" : "\"" word "\"")
      bad = 1
    }
  }
  inblock = 0
}

END { exit bad ? 1 : 0 }
