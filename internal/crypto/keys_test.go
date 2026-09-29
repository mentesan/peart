// SPDX-License-Identifier: AGPL-3.0-only

package crypto

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"filippo.io/age"
)

func TestGenerateMasterIdentityProducesDistinctIdentities(t *testing.T) {
	a, err := GenerateMasterIdentity()
	if err != nil {
		t.Fatalf("generate a: %v", err)
	}
	b, err := GenerateMasterIdentity()
	if err != nil {
		t.Fatalf("generate b: %v", err)
	}
	if a.Recipient().String() == b.Recipient().String() {
		t.Fatal("two generated master identities have the same recipient, want distinct keys")
	}
}

func TestSaveThenLoadRoundTrips(t *testing.T) {
	path := filepath.Join(t.TempDir(), "master.key")

	original, err := GenerateMasterIdentity()
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	if err := original.Save(path); err != nil {
		t.Fatalf("save: %v", err)
	}

	loaded, err := LoadMasterIdentity(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}

	if loaded.Recipient().String() != original.Recipient().String() {
		t.Fatal("loaded identity has a different recipient than the one saved, round trip did not preserve the key")
	}
}

func TestSaveWritesMode0600(t *testing.T) {
	path := filepath.Join(t.TempDir(), "master.key")

	id, err := GenerateMasterIdentity()
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	if err := id.Save(path); err != nil {
		t.Fatalf("save: %v", err)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("master identity file has mode %o, want 0600", perm)
	}
}

func TestSaveRefusesToOverwriteExistingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "master.key")

	first, err := GenerateMasterIdentity()
	if err != nil {
		t.Fatalf("generate first: %v", err)
	}
	if err := first.Save(path); err != nil {
		t.Fatalf("save first: %v", err)
	}

	second, err := GenerateMasterIdentity()
	if err != nil {
		t.Fatalf("generate second: %v", err)
	}
	if err := second.Save(path); err == nil {
		t.Fatal("Save overwrote an existing master identity file, want a refusal")
	}

	// The file on disk must still be the first identity, untouched.
	reloaded, err := LoadMasterIdentity(path)
	if err != nil {
		t.Fatalf("load after refused overwrite: %v", err)
	}
	if reloaded.Recipient().String() != first.Recipient().String() {
		t.Fatal("file on disk changed despite Save refusing the second write")
	}
}

func TestEnsureMasterIdentityGeneratesOnFirstCall(t *testing.T) {
	path := filepath.Join(t.TempDir(), "master.key")

	id, generated, err := EnsureMasterIdentity(path)
	if err != nil {
		t.Fatalf("ensure: %v", err)
	}
	if !generated {
		t.Fatal("generated = false on first call against a nonexistent path, want true")
	}
	if id == nil {
		t.Fatal("identity is nil")
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("file was not persisted: %v", err)
	}
}

func TestEnsureMasterIdentityLoadsOnSubsequentCalls(t *testing.T) {
	path := filepath.Join(t.TempDir(), "master.key")

	first, generated, err := EnsureMasterIdentity(path)
	if err != nil {
		t.Fatalf("ensure first: %v", err)
	}
	if !generated {
		t.Fatal("first call reported generated = false")
	}

	second, generated, err := EnsureMasterIdentity(path)
	if err != nil {
		t.Fatalf("ensure second: %v", err)
	}
	if generated {
		t.Fatal("second call reported generated = true, want false: the file already existed")
	}
	if second.Recipient().String() != first.Recipient().String() {
		t.Fatal("second call returned a different identity than the one the first call generated and saved")
	}
}

// TestEnsureMasterIdentityRefusesLoosePermissionsOnLoad is task S-03's own required proof: Save
// already guarantees 0600 on creation (TestSaveWritesMode0600), but EnsureMasterIdentity's own load
// branch never checked the mode of a key that was already there when the process started -- a manual
// chmod, a backup restored with looser permissions, or a file another process placed would be loaded
// without complaint, readable by group or other. 0600 and 0400 (more restrictive, no group/other
// bits) both load; any mode granting a group or other permission bit is refused, naming the mode.
func TestEnsureMasterIdentityRefusesLoosePermissionsOnLoad(t *testing.T) {
	tests := []struct {
		name       string
		mode       os.FileMode
		wantRefuse bool
	}{
		{name: "0600 loads", mode: 0o600, wantRefuse: false},
		{name: "0400 read-only loads", mode: 0o400, wantRefuse: false},
		{name: "0640 group-readable is refused", mode: 0o640, wantRefuse: true},
		{name: "0644 world-readable is refused", mode: 0o644, wantRefuse: true},
		{name: "0660 group-writable is refused", mode: 0o660, wantRefuse: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "master.key")

			seed, err := GenerateMasterIdentity()
			if err != nil {
				t.Fatalf("generate: %v", err)
			}
			// Save always writes 0600; the mode under test is applied afterward, standing in for a
			// key that was tightened at creation but loosened some time before this boot.
			if err := seed.Save(path); err != nil {
				t.Fatalf("save: %v", err)
			}
			if err := os.Chmod(path, tt.mode); err != nil {
				t.Fatalf("chmod %04o: %v", tt.mode, err)
			}

			_, _, err = EnsureMasterIdentity(path)
			if tt.wantRefuse {
				if err == nil {
					t.Fatalf("EnsureMasterIdentity with mode %04o = nil error, want a refusal", tt.mode)
				}
				if !strings.Contains(err.Error(), fmt.Sprintf("%04o", tt.mode)) {
					t.Errorf("error = %q, want it to name the found mode %04o", err.Error(), tt.mode)
				}
			} else if err != nil {
				t.Errorf("EnsureMasterIdentity with mode %04o = %v, want it to load cleanly", tt.mode, err)
			}
		})
	}
}

// TestEnsureMasterIdentityGeneratesOverAnEmptyPlaceholderFile is the fix for a real deployment
// bug: README.md's own install steps have the operator "touch secrets/master.key" before the first
// boot, solely so compose.yaml's bind mount resolves to an empty file rather than Docker
// substituting a directory for a missing source. Before this fix, EnsureMasterIdentity treated that
// pre-created empty file exactly like a real key file already there and tried to load it,
// failing "no identities found" on every single first boot.
func TestEnsureMasterIdentityGeneratesOverAnEmptyPlaceholderFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "master.key")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatalf("create empty placeholder: %v", err)
	}

	id, generated, err := EnsureMasterIdentity(path)
	if err != nil {
		t.Fatalf("ensure: %v", err)
	}
	if !generated {
		t.Fatal("generated = false against an empty placeholder file, want true")
	}
	if id == nil {
		t.Fatal("identity is nil")
	}

	reloaded, err := LoadMasterIdentity(path)
	if err != nil {
		t.Fatalf("load after ensure: %v", err)
	}
	if reloaded.Recipient().String() != id.Recipient().String() {
		t.Fatal("the identity persisted to disk does not match the one EnsureMasterIdentity returned")
	}
}

// TestEnsureMasterIdentityOverwritesEmptyPlaceholderWithoutDirectoryWritePermission is the precise
// scenario the fix targets: a bind-mounted placeholder file grants write access to the file itself
// (README's own "chown 65532:65532 secrets/master.key"), never to its containing directory. If this
// used os.Remove-then-create instead of truncating the existing file in place, it would need write
// permission on dir too and fail exactly the way a real "docker compose up" first boot did.
func TestEnsureMasterIdentityOverwritesEmptyPlaceholderWithoutDirectoryWritePermission(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("running as root bypasses the permission check this test relies on")
	}

	dir := t.TempDir()
	path := filepath.Join(dir, "master.key")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatalf("create empty placeholder: %v", err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatalf("make directory read-only: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) }) // let t.TempDir's own cleanup remove it

	id, generated, err := EnsureMasterIdentity(path)
	if err != nil {
		t.Fatalf("ensure with a read-only containing directory: %v", err)
	}
	if !generated {
		t.Error("generated = false, want true")
	}
	if id == nil {
		t.Fatal("identity is nil")
	}
}

// TestEnsureMasterIdentityNeverOverwritesARealKey is the safety half of the same fix: only a
// strictly empty file is ever treated as a placeholder. A file that already holds a real key --
// however short, even garbage that fails to parse -- must still be refused, the same guarantee
// Save's own O_EXCL gives against a direct call, so a config pointed at the wrong path can never
// silently orphan an installation's real evidence.
func TestEnsureMasterIdentityNeverOverwritesARealKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), "master.key")
	if err := os.WriteFile(path, []byte("not a real age identity\n"), 0o600); err != nil {
		t.Fatalf("seed non-empty file: %v", err)
	}

	if _, _, err := EnsureMasterIdentity(path); err == nil {
		t.Fatal("ensure over a non-empty, unparsable file succeeded, want an error")
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read file after failed ensure: %v", err)
	}
	if string(data) != "not a real age identity\n" {
		t.Errorf("file content changed after a failed ensure: %q", data)
	}
}

func TestLoadMasterIdentityRejectsMissingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "does-not-exist.key")

	if _, err := LoadMasterIdentity(path); err == nil {
		t.Fatal("LoadMasterIdentity succeeded against a nonexistent path, want an error")
	}
}

func TestLoadMasterIdentityRejectsFileWithMultipleIdentities(t *testing.T) {
	path := filepath.Join(t.TempDir(), "master.key")

	a, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatalf("generate a: %v", err)
	}
	b, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatalf("generate b: %v", err)
	}
	content := a.String() + "\n" + b.String() + "\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write fixture: %v", err)
	}

	if _, err := LoadMasterIdentity(path); err == nil {
		t.Fatal("LoadMasterIdentity accepted a file with two identities, want a refusal")
	}
}

func TestLoadMasterIdentityRejectsNonHybridIdentity(t *testing.T) {
	path := filepath.Join(t.TempDir(), "master.key")

	x25519, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	if err := os.WriteFile(path, []byte(x25519.String()+"\n"), 0o600); err != nil {
		t.Fatalf("write fixture: %v", err)
	}

	if _, err := LoadMasterIdentity(path); err == nil {
		t.Fatal("LoadMasterIdentity accepted a pre-quantum X25519 identity, want a refusal")
	}
}

// configDump is a stand-in for whatever this installation's eventual "print the current
// configuration" command builds internally: a struct with a MasterIdentity field sitting alongside
// ordinary settings, some nested. Nothing here needs a real config command to exist yet -- what
// matters is that a MasterIdentity embedded anywhere in a struct like this cannot make it into
// printed or serialized output, which is exactly what such a command would produce.
type configDump struct {
	DatabasePath string
	ListenAddr   string
	Master       *MasterIdentity
	Nested       nestedConfig
}

type nestedConfig struct {
	Master *MasterIdentity
}

// TestMasterIdentityNeverLeaksThroughConfigDump proves that no natural way of turning a struct
// containing a MasterIdentity into text -- the shapes a config-dump command would actually use --
// ever includes the key material. docs/security.md section 7 requires the master key never appear
// in a configuration dump; this is the test that walks that output looking for the key value, per
// task 3.1.
func TestMasterIdentityNeverLeaksThroughConfigDump(t *testing.T) {
	identity, err := GenerateMasterIdentity()
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	secret := identity.ExportUnsafe()
	if !strings.HasPrefix(secret, "AGE-SECRET-KEY-") {
		t.Fatalf("test fixture assumption broken: exported key does not look like an age identity: %q", secret)
	}

	dump := configDump{
		DatabasePath: "/var/lib/peart/peart.db",
		ListenAddr:   "127.0.0.1:8443",
		Master:       identity,
		Nested:       nestedConfig{Master: identity},
	}

	jsonBytes, err := json.Marshal(dump)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}

	rendered := map[string]string{
		"%v":        fmt.Sprintf("%v", dump),
		"%+v":       fmt.Sprintf("%+v", dump),
		"%#v":       fmt.Sprintf("%#v", dump),
		"Sprintln":  fmt.Sprintln(dump),
		"direct %v": fmt.Sprintf("%v", identity),
		"json":      string(jsonBytes),
	}

	for label, output := range rendered {
		if strings.Contains(output, secret) {
			t.Errorf("rendering %s leaked the master identity's key material: %s", label, output)
		}
		if label != "json" && !strings.Contains(output, redactedPlaceholder) {
			t.Errorf("rendering %s did not contain the expected redaction placeholder %q: %s", label, redactedPlaceholder, output)
		}
	}
}
