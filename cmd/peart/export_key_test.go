// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mentesan/peart/internal/crypto"
)

// disposableIdentity generates a master identity in the test's own temporary directory and returns its
// path and the exact string export-key is supposed to print for it.
//
// Generated, never a literal: a key value written into a test file is a key value in the repository,
// and this one wraps every engagement's encryption key. EnsureMasterIdentity is what the boot path uses,
// so the file it writes is the shape the command will meet in production, mode included.
func disposableIdentity(t *testing.T) (path, exported string) {
	t.Helper()
	path = filepath.Join(t.TempDir(), "master.key")
	identity, generated, err := crypto.EnsureMasterIdentity(path)
	if err != nil {
		t.Fatalf("generate a disposable identity: %v", err)
	}
	if !generated {
		t.Fatalf("EnsureMasterIdentity found an identity at %s that this test did not create", path)
	}
	return path, identity.ExportUnsafe()
}

// runExport calls the command with its two streams captured, and returns the code and both buffers.
func runExport(keyPath string, confirm bool) (int, string, string) {
	var out, errOut bytes.Buffer
	code := runExportKey(keyPath, confirm, &out, &errOut)
	return code, out.String(), errOut.String()
}

// warningPhrase is a sentence from inside exportKeyWarning, not the whole literal: asserting the full
// text would make this test a second copy of it, and then any rewording "fails" a test that was never
// about the wording. docs/security.md section 7.3 requires the warning; what it requires is that the
// operator is told losing the key loses the evidence, and that is the sentence checked.
const warningPhrase = "every encrypted engagement is unrecoverable"

// TestExportKeyRefusesWithoutKey is the first refusal, and the assertion that matters is the third one:
// nothing reached stdout.
func TestExportKeyRefusesWithoutKey(t *testing.T) {
	code, out, errOut := runExport("", true)
	if code != 2 {
		t.Errorf("code = %d, want 2", code)
	}
	if !strings.Contains(errOut, "export-key: -key is required") {
		t.Errorf("stderr does not say -key is required:\n%s", errOut)
	}
	if out != "" {
		t.Errorf("stdout is not empty on a refusal path: %q. Whatever an operator redirected stdout"+
			" into now holds something that is not the key", out)
	}
}

// TestExportKeyRefusesWithoutConfirm covers the refusal that exists so this never happens by accident,
// and the warning that docs/security.md section 7.3 requires on that path too.
func TestExportKeyRefusesWithoutConfirm(t *testing.T) {
	keyPath, _ := disposableIdentity(t)
	code, out, errOut := runExport(keyPath, false)
	if code != 2 {
		t.Errorf("code = %d, want 2", code)
	}
	if !strings.Contains(errOut, warningPhrase) {
		t.Errorf("stderr does not carry the mandatory warning:\n%s", errOut)
	}
	if !strings.Contains(errOut, "export-key: refusing to print the key without -confirm") {
		t.Errorf("stderr does not say why it refused:\n%s", errOut)
	}
	if out != "" {
		t.Errorf("stdout is not empty when the command refused for want of -confirm: %q."+
			" This is the path that exists precisely so the key is not printed", out)
	}
}

// TestExportKeyRefusesAnUnreadableKey covers the two ways the file itself can fail, and asserts the
// same thing about stdout for both: a load that failed must print nothing there.
func TestExportKeyRefusesAnUnreadableKey(t *testing.T) {
	cases := []struct {
		name  string
		setUp func(t *testing.T) string
	}{
		{
			name: "the file is not there",
			setUp: func(t *testing.T) string {
				return filepath.Join(t.TempDir(), "absent.key")
			},
		},
		{
			name: "the file is not an identity",
			setUp: func(t *testing.T) string {
				path := filepath.Join(t.TempDir(), "master.key")
				if err := os.WriteFile(path, []byte("this is not an age identity\n"), 0o600); err != nil {
					t.Fatalf("write the invalid key: %v", err)
				}
				return path
			},
		},
		{
			name: "the file is empty",
			setUp: func(t *testing.T) string {
				path := filepath.Join(t.TempDir(), "master.key")
				if err := os.WriteFile(path, nil, 0o600); err != nil {
					t.Fatalf("write the empty key: %v", err)
				}
				return path
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, out, errOut := runExport(tc.setUp(t), true)
			if code != 2 {
				t.Errorf("code = %d, want 2", code)
			}
			if !strings.Contains(errOut, "export-key:") {
				t.Errorf("stderr does not say what went wrong:\n%s", errOut)
			}
			if out != "" {
				t.Errorf("stdout is not empty after the identity failed to load: %q", out)
			}
		})
	}
}

// TestExportKeyPrintsTheIdentityOnStdout is the success path, and it pins the stream separation: the
// secret on stdout and nothing else there, the warning on stderr and the secret not there.
func TestExportKeyPrintsTheIdentityOnStdout(t *testing.T) {
	keyPath, exported := disposableIdentity(t)
	code, out, errOut := runExport(keyPath, true)
	if code != 0 {
		t.Fatalf("code = %d, want 0. stderr:\n%s", code, errOut)
	}
	if out != exported+"\n" {
		t.Errorf("stdout is not exactly the exported identity and a newline.\n got %d bytes\nwant %d bytes",
			len(out), len(exported)+1)
	}
	if !strings.Contains(errOut, warningPhrase) {
		t.Errorf("stderr does not carry the mandatory warning:\n%s", errOut)
	}
	if strings.Contains(errOut, exported) {
		t.Error("the identity reached stderr as well as stdout: the separation exists so an operator" +
			" can redirect stdout into a secret manager without the warning following it, and a secret" +
			" on stderr is a secret in whatever log collects stderr")
	}
}

// TestExportKeyWarnsOnBothPathsThatPrintIt covers contract 3's last line: the warning appears on the
// refusal path and on the success path, which are the two the code writes it on.
func TestExportKeyWarnsOnBothPathsThatPrintIt(t *testing.T) {
	keyPath, _ := disposableIdentity(t)

	_, _, refused := runExport(keyPath, false)
	if !strings.Contains(refused, warningPhrase) {
		t.Errorf("the refusal path does not warn:\n%s", refused)
	}
	_, _, succeeded := runExport(keyPath, true)
	if !strings.Contains(succeeded, warningPhrase) {
		t.Errorf("the success path does not warn:\n%s", succeeded)
	}
}

// TestExportKeyPrintsNothingOnStdoutUnlessItSucceeds states the property of the whole command in one
// place, over every refusal the code has, so a path added later without an assertion of its own still
// has to answer for stdout.
func TestExportKeyPrintsNothingOnStdoutUnlessItSucceeds(t *testing.T) {
	keyPath, _ := disposableIdentity(t)
	absent := filepath.Join(t.TempDir(), "absent.key")
	invalid := filepath.Join(t.TempDir(), "invalid.key")
	if err := os.WriteFile(invalid, []byte("not an identity\n"), 0o600); err != nil {
		t.Fatalf("write the invalid key: %v", err)
	}

	for _, tc := range []struct {
		name    string
		keyPath string
		confirm bool
	}{
		{"no key path", "", true},
		{"no confirmation", keyPath, false},
		{"neither", "", false},
		{"key file absent", absent, true},
		{"key file invalid", invalid, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, out, _ := runExport(tc.keyPath, tc.confirm)
			if code == 0 {
				t.Fatalf("code = 0 on a path that should refuse")
			}
			if out != "" {
				t.Errorf("stdout = %q, want empty on every path that is not success", out)
			}
		})
	}
}
