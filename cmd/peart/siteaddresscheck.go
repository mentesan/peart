// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// The address of the published documentation site is declared in more than one file, and until this
// check nothing made those declarations agree (task THE-ADDRESS-LIVES-WHERE-THE-PRODUCT-DOES-NOT).
//
// It was two for a while, README.md and mkdocs.yml, and a guard over two would have been useful. It
// became three when site-stamp-check was born holding the address as a Go constant, and at three
// "one of them moves while the others stay" stops being a worry and becomes the likely outcome,
// because whoever moves the site edits the file they happen to be looking at. The Go constant is
// gone now -- the binary the consultancy installs has no business carrying the supplier's hostname
// -- and what replaced it is the Makefile's SITE_STAMP_URL, a third declarant in a third language.
//
// The rule is agreement and never correctness. This check cannot know which address is right and
// does not try: it refuses when two files name different origins, printing both sites and both
// values, because deciding which one is stale is a judgement only a person can make.
//
// The recognisers are deliberately dumb, one per language, and each carries the written form it
// requires so a refusal can quote it. A cleverer extraction reads a shape nobody wrote down and
// then disagrees with itself after a reformat; a dumb one is a form somebody can comply with.
//
// The domain is every tracked file and never a list of three paths, which is what makes a fourth
// declarant visible the day it is born: a second mkdocs configuration, or a new page that writes
// the site as a self-titled link, is read without anybody remembering to extend this file. Measured
// when it was written: over the whole tree the three recognisers find five declarations in three
// files, and no other tracked file declares the address in any of the three forms.

// siteAddressRawMatch is one recognised declaration before its URL is read.
type siteAddressRawMatch struct {
	raw  string
	line int
}

// siteAddressForm is one way this tree writes the address: which files may carry it, how a
// declaration is recognised there, and the written form that recogniser requires.
type siteAddressForm struct {
	name    string
	writing string
	carries func(path string) bool
	find    func(contents string) []siteAddressRawMatch
}

// siteAddressDeclaration is one declaration found: where it is, how it was written, and the origin
// it names.
type siteAddressDeclaration struct {
	form   string
	file   string
	line   int
	raw    string
	origin string
}

var (
	// siteURLKey is mkdocs' own top-level key, which it reads to derive every canonical link and
	// the absolute entries of sitemap.xml.
	siteURLKey = regexp.MustCompile(`(?m)^[ \t]*site_url:[ \t]*(\S+)[ \t]*$`)
	// stampURLVar is the Makefile's declaration, in any of make's assignment operators.
	stampURLVar = regexp.MustCompile(`(?m)^[ \t]*SITE_STAMP_URL[ \t]*[?:+]?=[ \t]*(\S+)[ \t]*$`)
	// markdownLink is any inline link. Which of them is a declaration is decided after the match,
	// by comparing the visible text with the host it points at.
	markdownLink = regexp.MustCompile(`\[([^\]\n]+)\]\([ \t]*(https?://[^)\s]+)[ \t]*\)`)
	// anyLink matches an absolute http or https URL anywhere in any file, which is what the second
	// assertion reads. It is deliberately looser than the three declaration recognisers above: a
	// reference to the site is a reference wherever it is written, in Markdown prose, in a YAML
	// value, in a shell comment or in a Go string, and this assertion is about where a link points
	// and never about how it was written.
	anyLink = regexp.MustCompile("https?://[^\\s\"'<>)\\]}`,;|\\\\]+")
)

// siteAddressForms are the three forms, in the order a refusal lists them.
var siteAddressForms = []siteAddressForm{
	{
		name:    "mkdocs site_url",
		writing: "a line whose whole content is `site_url: <absolute URL>`",
		carries: func(p string) bool { return filepath.Ext(p) == ".yml" || filepath.Ext(p) == ".yaml" },
		find:    func(c string) []siteAddressRawMatch { return findKeyedAddress(siteURLKey, c) },
	},
	{
		name:    "Makefile SITE_STAMP_URL",
		writing: "a line whose whole content is `SITE_STAMP_URL ?= <absolute URL>`",
		carries: func(p string) bool {
			base := filepath.Base(p)
			return base == "Makefile" || strings.HasPrefix(base, "Makefile.") || filepath.Ext(p) == ".mk"
		},
		find: func(c string) []siteAddressRawMatch { return findKeyedAddress(stampURLVar, c) },
	},
	{
		name:    "self-titled Markdown link",
		writing: "a link whose visible text begins with the host it points at: `[host](https://host/...)`",
		carries: func(p string) bool { return filepath.Ext(p) == ".md" },
		find:    findSelfTitledLinks,
	},
}

// findKeyedAddress returns every declaration a line-anchored key or variable recogniser matches.
func findKeyedAddress(re *regexp.Regexp, contents string) []siteAddressRawMatch {
	var found []siteAddressRawMatch
	for _, m := range re.FindAllStringSubmatchIndex(contents, -1) {
		found = append(found, siteAddressRawMatch{
			raw:  contents[m[2]:m[3]],
			line: 1 + strings.Count(contents[:m[0]], "\n"),
		})
	}
	return found
}

// findSelfTitledLinks returns every Markdown link whose visible text begins with the host it points
// at, which is how this tree writes the site's address in prose.
//
// The text is what decides, and that is what keeps the recogniser off links that are not
// declarations: a link to the project's own repository is written with prose as its text, while the
// site is written `[handbook.example.org](https://handbook.example.org/)`, whose text is the address
// itself. A link that titles some other domain with its own name would be read
// as a declaration and refused; writing that link with prose text is the repair, and it costs less
// than a recogniser that tries to tell one host from another.
func findSelfTitledLinks(contents string) []siteAddressRawMatch {
	var found []siteAddressRawMatch
	for _, m := range markdownLink.FindAllStringSubmatchIndex(contents, -1) {
		text, raw := strings.TrimSpace(contents[m[2]:m[3]]), contents[m[4]:m[5]]
		parsed, err := url.Parse(raw)
		if err != nil || parsed.Host == "" || !strings.HasPrefix(text, parsed.Host) {
			continue
		}
		found = append(found, siteAddressRawMatch{raw: raw, line: 1 + strings.Count(contents[:m[0]], "\n")})
	}
	return found
}

// originOf reduces a declared URL to the part that has to agree: the scheme and the host, port
// included.
//
// The path is dropped because the declarants point at different paths by design -- mkdocs names the
// site's root, the Makefile names the stamp file, prose names a page -- and what moves when a site
// moves is the origin. The scheme stays in: a declarant that downgraded to http would be naming an
// address whose answer anything on the path can forge, which is what requireTransportIntegrity
// refuses at run time and what this would catch a day earlier.
func originOf(raw string) (string, error) {
	parsed, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("will not parse: %q", err.Error())
	}
	if parsed.Scheme == "" || parsed.Host == "" {
		return "", errors.New("names no scheme and host together, so it carries no address to compare")
	}
	return parsed.Scheme + "://" + strings.ToLower(parsed.Host), nil
}

// cmdSiteAddressCheck parses the site-address-check subcommand's flags and runs it over the paths on
// stdin.
//
// `make site-address-guard` feeds it `git ls-files -z`, the arrangement binary-guard established and
// for the same reason: the domain is what is versioned, and a thousand paths as arguments sit near
// the argument-length limit on some systems.
func cmdSiteAddressCheck(args []string) int {
	fs := flag.NewFlagSet("site-address-check", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	zeroTerminated := fs.Bool("0", false, "read NUL-separated paths, as `git ls-files -z` writes them")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if err := runSiteAddressCheck(os.Stdin, *zeroTerminated, os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "site-address-check: %v\n", err)
		return 1
	}
	return 0
}

// runSiteAddressCheck fails when two files declare different addresses for the published site.
//
// Fail-closed in five directions, and every one of them is a way a sweep can report an agreement it
// never measured: no paths at all, a file it cannot read, a form whose domain holds no file, a form
// that matches nothing where it used to match, and fewer than two files left to compare. The last
// one is this check's own failure mode and the reason it is written down: a guard over a single
// declarant is satisfied by the very thing it judges, and would stay green for ever.
func runSiteAddressCheck(r io.Reader, zeroTerminated bool, out io.Writer) error {
	paths, err := readSiteAddressPaths(r, zeroTerminated)
	if err != nil {
		return err
	}
	return judgeSiteAddress(paths, siteAddressForms, out)
}

// judgeSiteAddress reads every form's declarations out of paths and compares them.
//
// The forms arrive as an argument rather than being read from the package, and that is not a
// generality nobody asked for: the "fewer than two files" refusal below is unreachable with the
// three forms this tree has, because their domains are three disjoint file extensions, so a case
// for it has to be able to hand this function one form. A refusal no case can reach is a refusal
// nobody has measured.
func judgeSiteAddress(paths []string, forms []siteAddressForm, out io.Writer) error {
	if len(forms) == 0 {
		return errors.New("no form was given to recognise a declaration with, so there was nothing" +
			" to read: that is a broken caller and never a tree in which everybody agrees")
	}
	var declared []siteAddressDeclaration
	var census []string
	for _, form := range forms {
		inDomain, found, err := collectSiteAddress(form, paths)
		if err != nil {
			return err
		}
		declared = append(declared, found...)
		census = append(census,
			fmt.Sprintf("%s, %d declaration(s) in %d file(s)", form.name, len(found), inDomain))
	}
	files := map[string]bool{}
	for _, d := range declared {
		files[d.file] = true
	}
	if len(files) < 2 {
		return fmt.Errorf("only %d file(s) declare the site's address, and comparing fewer than two"+
			" is not a comparison: a guard over a single declarant is satisfied by the very thing it"+
			" judges. Either the declarations moved, or a recogniser here stopped matching.\n  %s",
			len(files), strings.Join(census, "\n  "))
	}
	byOrigin, origins := groupSiteAddress(declared)
	if len(origins) > 1 {
		lines := make([]string, 0, len(origins))
		for _, origin := range origins {
			lines = append(lines, "    "+origin)
			for _, d := range byOrigin[origin] {
				lines = append(lines, fmt.Sprintf("      %s:%d (%s): %q", d.file, d.line, d.form, d.raw))
			}
		}
		return fmt.Errorf("%d different addresses are declared for the published documentation site,"+
			" and this check cannot know which one is right:\n%s\n  One of them is stale. Decide which,"+
			" and change the other: a move that was not finished is followed by whoever reads the half"+
			" that stayed behind", len(origins), strings.Join(lines, "\n"))
	}
	linkCensus, err := judgeSiteLinks(paths, origins[0])
	if err != nil {
		return err
	}
	_, _ = fmt.Fprintf(out, "site-address-check: %d declaration(s) in %d file(s) agree on %s\n",
		len(declared), len(files), origins[0])
	for _, d := range declared {
		_, _ = fmt.Fprintf(out, "  %s:%d (%s): %s\n", d.file, d.line, d.form, d.raw)
	}
	_, _ = fmt.Fprintf(out, "  scanned: %s\n", strings.Join(census, "; "))
	_, _ = fmt.Fprint(out, linkCensus)
	return nil
}

// collectSiteAddress reads one form's declarations out of the files that form's domain covers,
// returning how many files were in the domain so the census reports what was read rather than what
// somebody expected to be there.
func collectSiteAddress(form siteAddressForm, paths []string) (int, []siteAddressDeclaration, error) {
	inDomain := 0
	var found []siteAddressDeclaration
	for _, p := range paths {
		if !form.carries(p) {
			continue
		}
		contents, err := os.ReadFile(p) //nolint:gosec // paths come from `git ls-files` on this repository
		if err != nil {
			// A path git lists and the filesystem does not have is staged-for-deletion or a broken
			// symlink, which declares nothing. Anything else is a file this check could not read,
			// and reading no declaration from it is indistinguishable from it carrying none.
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return 0, nil, fmt.Errorf("read %s: %w", p, err)
		}
		inDomain++
		for _, m := range form.find(string(contents)) {
			origin, err := originOf(m.raw)
			if err != nil {
				return 0, nil, fmt.Errorf("%s:%d declares %q as the site's address, and it %v",
					p, m.line, m.raw, err)
			}
			found = append(found, siteAddressDeclaration{
				form: form.name, file: p, line: m.line, raw: m.raw, origin: origin,
			})
		}
	}
	if inDomain == 0 {
		return 0, nil, fmt.Errorf("no file in this tree is in the domain of the %s form, so that"+
			" recogniser read nothing at all. A sweep over an empty domain reports agreement it never"+
			" measured", form.name)
	}
	if len(found) == 0 {
		return 0, nil, fmt.Errorf("the %s form matched nothing in %d file(s) of its domain, where it"+
			" used to match. Either the declaration moved or it is no longer written as %s",
			form.name, inDomain, form.writing)
	}
	return inDomain, found, nil
}

// groupSiteAddress groups declarations by the origin they name, returning the origins in the order
// they were first declared so two runs over one tree print the same refusal.
func groupSiteAddress(declared []siteAddressDeclaration) (map[string][]siteAddressDeclaration, []string) {
	byOrigin := map[string][]siteAddressDeclaration{}
	var origins []string
	for _, d := range declared {
		if _, seen := byOrigin[d.origin]; !seen {
			origins = append(origins, d.origin)
		}
		byOrigin[d.origin] = append(byOrigin[d.origin], d)
	}
	return byOrigin, origins
}

// readSiteAddressPaths reads the path list, refusing an empty one.
//
// An empty list is the sweep being broken rather than the tree being clean, the same refusal
// tracked-binary-check makes: with nothing to read this check would pass over any tree at all.
func readSiteAddressPaths(r io.Reader, zeroTerminated bool) ([]string, error) {
	scanner := bufio.NewScanner(r)
	if zeroTerminated {
		scanner.Split(splitNUL)
	}
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	var paths []string
	for scanner.Scan() {
		if p := strings.TrimSpace(scanner.Text()); p != "" {
			paths = append(paths, p)
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read the path list: %w", err)
	}
	if len(paths) == 0 {
		return nil, errors.New("no paths arrived on stdin: with nothing to read this check would" +
			" report agreement over any tree at all, so an empty list is a broken sweep")
	}
	return paths, nil
}

// siteLink is one reference to the published site: where it is written and the origin it names.
type siteLink struct {
	file   string
	line   int
	raw    string
	origin string
}

// judgeSiteLinks is the second assertion: nobody points at the site with an address that was not
// declared. It returns the census to print when it holds.
//
// It is the same subcommand as the first assertion and not a second one, because its input is the
// first's output. The address it compares against is the origin the declarants agreed on, and a
// separate check would have to work that out again, which means a second copy of "which address is
// declared" living somewhere else. Two copies of that is the divergence this whole family of guards
// exists to prevent, and it would be a strange thing to introduce inside it.
//
// The two assertions stay distinct in what they claim. The first says the declarants agree and
// cannot know which value is right. This one says every link agrees with them, and it does know
// which value is right, because the first established it. Prose still declares nothing; what
// changes is that prose is now checked.
//
// What this cannot see, and the census measured both of them. A link to a SIBLING host under the
// same parent domain, handbook.minima.net.br say, is another host by this rule and passes; so does
// every stale link once the site moves to an unrelated domain, because from that moment the old
// links are textually indistinguishable from links to somebody else's site. Covering the sibling
// case means deriving the parent domain from the declared host, and only a public suffix list knows
// where to cut: one label off `peart.minima.net.br` gives `minima.net.br`, and one label off
// `peart.example.com` gives `example.com`, and a rule that cannot tell those apart would either
// miss the sibling or claim every link under a public suffix. Measured over the tree this was
// written against: 939 URLs in 1129 files, 64 distinct scheme and host pairs, and exactly one host
// at or under the site's own, which is the site. There is no sibling to protect today, and the day
// one is born is the day to decide this with a measurement instead of a guess.
//
// A tracked file that has to write a non-declared address for the site -- the selftest's own
// mutation expressions are the only ones in this tree -- writes it so that no contiguous URL under
// the site's host appears anywhere: those cases carry a sed line address rather than the whole URL
// twice, which keeps the Makefile free of the thing this assertion refuses. The first attempt did
// carry it, and this assertion refused the clean tree over the Makefile, naming the case's own
// replacement text. One line of sed is not worth a file of exceptions.
func judgeSiteLinks(paths []string, declaredOrigin string) (string, error) {
	declaredHost, err := hostOfOrigin(declaredOrigin)
	if err != nil {
		return "", err
	}
	read, links, err := collectSiteLinks(paths, declaredHost)
	if err != nil {
		return "", err
	}
	if len(links) == 0 {
		return "", fmt.Errorf("not one of the %d file(s) read carries a link to %s, when the"+
			" declarations themselves are links to it: finding none means this recogniser is broken"+
			" rather than the tree being in order", read, declaredHost)
	}
	var stale []siteLink
	for _, l := range links {
		if l.origin != declaredOrigin {
			stale = append(stale, l)
		}
	}
	if len(stale) > 0 {
		var b strings.Builder
		fmt.Fprintf(&b, "%d link(s) point at the documentation site with an address nobody"+
			" declared:\n", len(stale))
		for _, l := range stale {
			fmt.Fprintf(&b, "    %s:%d: %q\n", l.file, l.line, l.raw)
			fmt.Fprintf(&b, "      names %s, and the declared address is %s\n", l.origin, declaredOrigin)
		}
		b.WriteString("  The declarations agree with each other, so this is prose that stayed" +
			" behind. A link to the site is the one kind of link this tree can keep in step" +
			" mechanically, and the repair is to write the declared address")
		return "", errors.New(b.String())
	}
	files := map[string]bool{}
	for _, l := range links {
		files[l.file] = true
	}
	return fmt.Sprintf("  %d link(s) to the site in %d file(s), every one on %s\n"+
		"  scanned: %d file(s) for a link to %s or a subdomain of it\n",
		len(links), len(files), declaredOrigin, read, declaredHost), nil
}

// hostOfOrigin reads the host back out of an origin this check produced, port included.
func hostOfOrigin(origin string) (string, error) {
	parsed, err := url.Parse(origin)
	if err != nil || parsed.Hostname() == "" {
		return "", fmt.Errorf("the declared address %q carries no host to compare links against,"+
			" which cannot happen once the declarants agree and is a defect here if it does", origin)
	}
	return parsed.Hostname(), nil
}

// collectSiteLinks reads every path and returns the links that point at host or a subdomain of it,
// along with how many files were read, so the census reports what was read and not what somebody
// expected to be there.
//
// Membership is decided on the hostname, with the port left out, while agreement is decided on the
// origin, with the port left in. That asymmetry is deliberate: a link to the site on another port
// is a link to the site, and it has to be reachable by the comparison rather than fall out of the
// domain before it is made.
func collectSiteLinks(paths []string, host string) (int, []siteLink, error) {
	read := 0
	var found []siteLink
	for _, p := range paths {
		contents, err := os.ReadFile(p) //nolint:gosec // paths come from `git ls-files` on this repository
		if err != nil {
			// Staged for deletion, or a broken symlink: it carries no link. Anything else is a file
			// this assertion could not read, and reading nothing from it is indistinguishable from
			// it holding no link at all.
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return 0, nil, fmt.Errorf("read %s: %w", p, err)
		}
		read++
		text := string(contents)
		for _, m := range anyLink.FindAllStringIndex(text, -1) {
			// A URL at the end of a sentence carries the full stop, and the trailing dot would put
			// the host one label away from the declared one, out of the domain of this assertion.
			raw := strings.TrimRight(text[m[0]:m[1]], ".")
			parsed, err := url.Parse(raw)
			if err != nil {
				continue
			}
			h := strings.ToLower(parsed.Hostname())
			if h != host && !strings.HasSuffix(h, "."+host) {
				continue
			}
			origin, err := originOf(raw)
			if err != nil {
				return 0, nil, fmt.Errorf("%s:%d links to the site as %q, and it %v",
					p, 1+strings.Count(text[:m[0]], "\n"), raw, err)
			}
			found = append(found, siteLink{
				file: p, line: 1 + strings.Count(text[:m[0]], "\n"), raw: raw, origin: origin,
			})
		}
	}
	return read, found, nil
}
