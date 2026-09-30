// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
)

// cmdTrackedBinaryCheck parses the tracked-binary-check subcommand's flags and runs
// runTrackedBinaryCheck over the paths on stdin.
//
// `make binary-guard` feeds it `git ls-files -z`. Paths come in on stdin rather than as arguments
// because a thousand of them would sit near the argument-length limit on some systems, and a guard
// that starts failing once the tree grows is a guard nobody can trust.
//
// It exists because a 38 MB executable was tracked for ten commits and no gate said anything: the
// .gitignore knew bin/ and dist/, where the Makefile writes, and not ./peart, which is where
// `go build ./cmd/peart` writes when run from the root. The ignore list is the fix for that one
// path; this is the rule that holds when someone adds a third command or redirects the output.
func cmdTrackedBinaryCheck(args []string) int {
	fs := flag.NewFlagSet("tracked-binary-check", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	zeroTerminated := fs.Bool("0", false, "read NUL-separated paths, as `git ls-files -z` writes them")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if err := runTrackedBinaryCheck(os.Stdin, *zeroTerminated, os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "tracked-binary-check: %v\n", err)
		return 1
	}
	return 0
}

// executableSignature is one compiled-executable magic number and the format it names.
type executableSignature struct {
	magic []byte
	name  string
}

// executableSignatures are the leading bytes of a compiled executable, by format.
//
// The signature, never the size. Size is not the property that is wrong with a committed binary --
// a small one is just as wrong and a large data file is not wrong at all -- and a threshold would
// have to be argued about every time someone adds a font.
//
// Read here rather than asked of file(1), which is not installed everywhere this gate runs and
// answers in prose that differs between implementations.
//
// 0xcafebabe is both a Mach-O universal binary and a Java class file. This tree has no Java, so the
// collision costs nothing today; if it ever gains a .class file, that file is the exception to argue
// about, and arguing about it is the point of a guard that refuses by default.
var executableSignatures = []executableSignature{
	{magic: []byte{0x7f, 'E', 'L', 'F'}, name: "ELF"},
	{magic: []byte{0xfe, 0xed, 0xfa, 0xce}, name: "Mach-O (32-bit)"},
	{magic: []byte{0xfe, 0xed, 0xfa, 0xcf}, name: "Mach-O (64-bit)"},
	{magic: []byte{0xce, 0xfa, 0xed, 0xfe}, name: "Mach-O (32-bit, reverse byte order)"},
	{magic: []byte{0xcf, 0xfa, 0xed, 0xfe}, name: "Mach-O (64-bit, reverse byte order)"},
	{magic: []byte{0xca, 0xfe, 0xba, 0xbe}, name: "Mach-O universal binary"},
	{magic: []byte{'M', 'Z'}, name: "PE/COFF (Windows executable)"},
}

// runTrackedBinaryCheck fails when any path on in begins with a compiled executable's signature.
//
// A total rule with no exception list, which is what makes it a guard rather than a habit: the
// moment one binary is allowed by name, the next one is a second line in that list and the fifth is
// a list nobody reads. Any compiled executable that genuinely belongs in this tree is a decision to
// take out loud, by changing this rule.
func runTrackedBinaryCheck(in io.Reader, zeroTerminated bool, out io.Writer) error {
	scanner := bufio.NewScanner(in)
	if zeroTerminated {
		scanner.Split(splitNUL)
	}
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)

	var offenders []string
	examined := 0
	for scanner.Scan() {
		path := strings.TrimSpace(scanner.Text())
		if path == "" {
			continue
		}
		examined++
		format, err := executableFormatOf(path)
		if err != nil {
			// A path git lists and the filesystem does not have is a deleted-but-staged file or a
			// broken symlink. Neither is a committed executable, and failing the gate on it would
			// make this guard report something it is not about.
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return fmt.Errorf("read %s: %w", path, err)
		}
		if format != "" {
			offenders = append(offenders, fmt.Sprintf("  %s: %s", path, format))
		}
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("read the path list: %w", err)
	}
	if examined == 0 {
		return errors.New("no paths arrived on stdin: with nothing to examine this check would pass" +
			" over any tree at all, so an empty list is a broken sweep and not a clean repository")
	}

	if len(offenders) > 0 {
		return fmt.Errorf("compiled executable(s) tracked in git:\n%s\nA build artefact belongs in"+
			" .gitignore, not in the history: one of these was 38 MB and took a rewrite of ten commits"+
			" to remove", strings.Join(offenders, "\n"))
	}
	_, _ = fmt.Fprintf(out, "tracked-binary-check: %d tracked file(s) examined, no compiled executable among them\n",
		examined)
	return nil
}

// executableFormatOf returns the name of the executable format path begins with, or "" when it is
// not one. Only the first few bytes are read: the signature is at the start by definition, and
// reading whole files would put the size of the tree into the gate's critical path.
func executableFormatOf(path string) (string, error) {
	f, err := os.Open(path) //nolint:gosec // paths come from `git ls-files` on the repository itself
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()

	header := make([]byte, 4)
	n, err := io.ReadFull(f, header)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return "", err
	}
	header = header[:n]
	for _, sig := range executableSignatures {
		if len(header) >= len(sig.magic) && string(header[:len(sig.magic)]) == string(sig.magic) {
			return sig.name, nil
		}
	}
	return "", nil
}

// splitNUL is bufio.SplitFunc for NUL-separated records, which is how `git ls-files -z` writes paths
// that may contain newlines or spaces.
func splitNUL(data []byte, atEOF bool) (advance int, token []byte, err error) {
	for i, b := range data {
		if b == 0 {
			return i + 1, data[:i], nil
		}
	}
	if atEOF && len(data) > 0 {
		return len(data), data, nil
	}
	return 0, nil, nil
}
