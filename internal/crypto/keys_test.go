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
