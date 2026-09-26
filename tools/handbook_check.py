"""Two structural checks on the handbook that mkdocs cannot make, and is not going to.

  pairing  every X.md under the handbook has an X.pt.md beside it, and the reverse. A page that
           exists in one language only disappears for half the readers: the nav falls back to
           English with no warning, which reads as a page nobody chose to translate.

  parity   the two languages of a page declare the same number of second-level headings. A
           translation that quietly lost a section reads as complete, and the count is the only
           part of that a machine can see.

Both were measured across the tree before being written, both at zero, which is why neither carries
an exception list and neither is getting one.

Anchors used to be checked here too, against the built HTML. They are not any more: mkdocs.yml now
carries a validation.links block and --strict turns it into a failure, which is better in two ways.
Checking a slug belongs to whoever generates it -- a checker of our own had to reimplement mkdocs'
slugify, the material extensions' ids and mkdocs-static-i18n's page resolution, and would only
learn it got one of the three wrong by disagreeing in silence. And the protection now reaches
anyone running `mkdocs build --strict` by hand, not only whoever remembered the make target (task
THE-HANDBOOK-HAS-A-GATE-OF-ITS-OWN). Two sources for one fact is the defect this repository spent a
week removing; there is one source now, and it is not this file.

Standard library only, on purpose: this runs inside the docs venv, whose three pinned packages are
the documented toolchain, and a checker that added a fourth would make the pin a lie.
"""

import pathlib
import re
import sys

FENCE = re.compile(r"^(```|~~~)")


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


def _second_level_headings(path):
    """Counts '## ' lines outside code fences.

    Fenced, because a shell comment is not a heading -- the same edge the Makefile's
    verifying-modes-guard had to be corrected for.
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
    handbook = pathlib.Path(argv[1] if len(argv) > 1 else "handbook").resolve()
    if not handbook.is_dir():
        print(f"handbook-check: {handbook} is not there", file=sys.stderr)
        return 2

    failed = False

    pages, problems = check_pairing(handbook)
    if pages == 0:
        print(
            "handbook-check: no English page found at all, so both checks had nothing to judge and "
            "would pass whatever the handbook said. The sweep is broken, not clean.",
            file=sys.stderr,
        )
        return 2
    if problems:
        print(f"handbook-check: {len(problems)} page(s) exist in one language only:", file=sys.stderr)
        for line in problems:
            print(f"  {line}", file=sys.stderr)
        print(
            "\nEvery page under handbook/ had both languages when this check was written, so it "
            "has no exception list and is not getting one: a list of pages allowed to be "
            "monolingual is how a handbook becomes half-translated one page at a time.",
            file=sys.stderr,
        )
        failed = True
    else:
        print(f"handbook-check: {pages} page(s), every one in both languages")

    pairs, problems = check_parity(handbook)
    if problems:
        print(
            f"\nhandbook-check: {len(problems)} page(s) whose languages declare different sections:",
            file=sys.stderr,
        )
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
