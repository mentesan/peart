"""Structural checks on the handbook that `mkdocs build --strict` does not make.

Three of them, each for a break that has reached main before and that nothing but a person reading
the site would catch (task THE-HANDBOOK-HAS-A-GATE-OF-ITS-OWN):

  anchors  every internal link that carries a fragment points at an id that exists on the target
           page. --strict validates links between pages and stops there: the fragment is not
           checked at all, so #publicacao and #publication and #does-not-exist are the same to it.

  pairing  every X.md under the handbook has an X.pt.md beside it. A page that exists in one
           language only disappears for half the readers, and the nav falls back to English with
           no warning.

  parity   the two languages of a page declare the same number of second-level headings. A
           translation that quietly lost a section reads as complete.

Anchors are checked against the BUILT HTML, never the Markdown source, and that is not a detail.
The slug is produced during the build: accents are stripped, punctuation dropped, and
mkdocs-static-i18n rewrites a .pt.md page's links to its own language tree. A source-level check
would have to reimplement all of that and would be wrong the first time any of it changed. Reading
the generated ids is reading the answer rather than predicting it.

Standard library only, on purpose: this runs inside the docs venv, whose three pinned packages are
the documented toolchain, and a checker that added a fourth would make the pin a lie.
"""

import html.parser
import pathlib
import re
import sys
import urllib.parse

# Schemes that leave the site. A fragment on one of these belongs to a page this repository does
# not build and cannot judge.
EXTERNAL = ("http://", "https://", "mailto:", "tel:", "ftp://")


class _Anchors(html.parser.HTMLParser):
    """Collects every id and every named anchor a page offers as a link target."""

    def __init__(self):
        super().__init__(convert_charrefs=True)
        self.ids = set()
        self.links = []

    def handle_starttag(self, tag, attrs):
        got = dict(attrs)
        if got.get("id"):
            self.ids.add(got["id"])
        if tag == "a":
            if got.get("name"):
                self.ids.add(got["name"])
            if got.get("href"):
                self.links.append(got["href"])


def _parse(path):
    page = _Anchors()
    page.feed(path.read_text(encoding="utf-8", errors="replace"))
    return page


def _target_file(site, page, href):
    """The HTML file href points at, or None when it leaves the site or is not a page.

    mkdocs serves directory URLs, so a link resolves to <dir>/index.html. A link that already names
    a file keeps it. site is already absolute: every path here is, so that the relative_to used in
    the failure messages cannot raise -- which it did, on the one path a clean tree never walks.
    """
    path = urllib.parse.urlsplit(href).path
    if path == "":
        return page
    base = (page.parent / path).resolve()
    if not base.is_relative_to(site):
        return None
    if base.suffix == ".html":
        return base
    candidate = base / "index.html"
    return candidate if candidate.is_file() else None


def check_anchors(site):
    """Reports every link whose fragment names no id on the page it points at."""
    problems = []
    pages = sorted(site.rglob("*.html"))
    ids = {}
    parsed = {}
    for path in pages:
        parsed[path] = _parse(path)
        ids[path] = parsed[path].ids

    checked = 0
    for path in pages:
        for href in parsed[path].links:
            if href.startswith(EXTERNAL):
                continue
            fragment = urllib.parse.urlsplit(href).fragment
            if not fragment:
                continue
            target = _target_file(site, path, href)
            if target is None:
                continue
            checked += 1
            if target not in ids:
                ids[target] = _parse(target).ids
            if fragment not in ids[target]:
                problems.append(
                    f"{path.relative_to(site)}: link to {href} -- "
                    f"{target.relative_to(site)} has no id {fragment!r}"
                )
    return checked, problems


def check_pairing(handbook):
    """Reports every page that exists in one language only, in either direction."""
    problems = []
    pages = 0
    for path in sorted(handbook.rglob("*.md")):
        if path.name.endswith(".pt.md"):
            if not path.with_name(path.name[: -len(".pt.md")] + ".md").is_file():
                problems.append(f"{path.relative_to(handbook)}: translation with no English page")
            continue
        pages += 1
        translated = path.with_suffix(".pt.md")
        if not translated.is_file():
            problems.append(
                f"{path.relative_to(handbook)}: no {translated.name} beside it, so half the "
                f"readers get the English page with no notice"
            )
    return pages, problems


FENCE = re.compile(r"^(```|~~~)", re.MULTILINE)


def _second_level_headings(path):
    """Counts '## ' lines outside code fences.

    Fenced, because a shell comment is not a heading -- the same edge the Makefile's
    verifying-modes-guard was corrected for.
    """
    count = 0
    fenced = False
    for line in path.read_text(encoding="utf-8").splitlines():
        if FENCE.match(line):
            fenced = not fenced
            continue
        if not fenced and line.startswith("## "):
            count += 1
    return count


def check_parity(handbook):
    """Reports every page whose two languages declare a different number of ## headings."""
    problems = []
    pairs = 0
    for path in sorted(handbook.rglob("*.md")):
        if path.name.endswith(".pt.md"):
            continue
        translated = path.with_suffix(".pt.md")
        if not translated.is_file():
            continue
        pairs += 1
        english = _second_level_headings(path)
        portuguese = _second_level_headings(translated)
        if english != portuguese:
            problems.append(
                f"{path.relative_to(handbook)}: {english} second-level headings, "
                f"{translated.name} has {portuguese}"
            )
    return pairs, problems


def main(argv):
    site = pathlib.Path(argv[1] if len(argv) > 1 else "site").resolve()
    handbook = pathlib.Path(argv[2] if len(argv) > 2 else "handbook").resolve()

    if not site.is_dir():
        print(f"handbook-check: {site} is not there: build the site before checking it", file=sys.stderr)
        return 2
    if not handbook.is_dir():
        print(f"handbook-check: {handbook} is not there", file=sys.stderr)
        return 2

    failed = False

    checked, problems = check_anchors(site)
    if checked == 0:
        print(
            "handbook-check: not one link with a fragment was found in the built site, so this "
            "check had nothing to judge and would pass whatever the pages said. The sweep is "
            "broken, not clean: either the build produced no pages or the link markup changed.",
            file=sys.stderr,
        )
        failed = True
    elif problems:
        print(f"handbook-check: {len(problems)} link(s) point at a fragment that does not exist:", file=sys.stderr)
        for line in problems:
            print(f"  {line}", file=sys.stderr)
        print(
            "\nmkdocs --strict does not catch this. It validates that the page exists and never "
            "looks at the fragment, so a heading renamed in one language and not the other, or a "
            "Portuguese anchor written with English words, lands on the right page at the top and "
            "silently loses the reader. The id list comes from the built HTML, so the fix is to "
            "use the slug the build produced.",
            file=sys.stderr,
        )
        failed = True
    else:
        print(f"handbook-check: {checked} fragment link(s), every one resolving")

    pages, problems = check_pairing(handbook)
    if problems:
        print(f"\nhandbook-check: {len(problems)} page(s) exist in one language only:", file=sys.stderr)
        for line in problems:
            print(f"  {line}", file=sys.stderr)
        print(
            "\nEvery page under handbook/ has both languages today, so this rule has no exception "
            "list and is not getting one: a list of pages allowed to be monolingual is how a "
            "handbook becomes half-translated one page at a time.",
            file=sys.stderr,
        )
        failed = True
    else:
        print(f"handbook-check: {pages} page(s), every one in both languages")

    pairs, problems = check_parity(handbook)
    if problems:
        print(f"\nhandbook-check: {len(problems)} page(s) whose languages declare different sections:", file=sys.stderr)
        for line in problems:
            print(f"  {line}", file=sys.stderr)
        print(
            "\nMeasured at zero across every page when this check was written, which is why it is "
            "total. A translation that lost a section reads as complete, and the count is the only "
            "part of that a machine can see.",
            file=sys.stderr,
        )
        failed = True
    else:
        print(f"handbook-check: {pairs} page pair(s), every one with matching section counts")

    return 1 if failed else 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
