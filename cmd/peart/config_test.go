// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testConfigYAML = `
db_path: /var/lib/peart/db/peart.db
master_key_path: /etc/peart/master.key
evidence_root: /var/lib/peart/evidence
rendition_root: /var/lib/peart/renditions
report_root: /var/lib/peart/reports
logo_root: /var/lib/peart/logos
avatar_root: /var/lib/peart/avatars
installation_root: /var/lib/peart/installation
internal:
  listen_addr: ":8080"
portal:
  listen_addr: ":8081"
tls: true
accept_insecure_http: false
render:
  base_url: "http://127.0.0.1:8090"
  token: "the-real-render-secret-9f8e7d6c"
  work_root: /var/lib/peart/work
  timeout: 60s
`

func writeTestConfig(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	return path
}

// TestRunConfigMasksEverySecretInItsOutput is this task's own required test, docs/security.md
// section 11: "teste isso procurando na saída o valor de cada segredo configurado." It configures
// a real secret value, runs the actual command a real operator would, and asserts the exact bytes
// of that secret never appear anywhere in stdout -- not the whole output happens to look
// reasonable, the literal configured value is provably absent.
func TestRunConfigMasksEverySecretInItsOutput(t *testing.T) {
	const secret = "the-real-render-secret-9f8e7d6c"
	path := writeTestConfig(t, testConfigYAML)

	var out, errOut bytes.Buffer
	code := runConfig(path, &out, &errOut)
	if code != 0 {
		t.Fatalf("runConfig: exit code %d, stderr: %s", code, errOut.String())
	}

	if strings.Contains(out.String(), secret) {
		t.Errorf("stdout contains the configured secret verbatim:\n%s", out.String())
	}
	if !strings.Contains(out.String(), "REDACTED") {
		t.Errorf("stdout does not contain the redaction placeholder:\n%s", out.String())
	}

	// Non-sensitive fields are not casualties of masking: an operator reading this output still
	// needs to see what path or address is actually configured.
	for _, want := range []string{"/var/lib/peart/db/peart.db", "http://127.0.0.1:8090", ":8080"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("stdout is missing non-sensitive field %q:\n%s", want, out.String())
		}
	}
}

func TestRunConfigInvalidConfigStillPrintsMaskedOutput(t *testing.T) {
	const secret = "the-real-render-secret-9f8e7d6c"
	// tls: false with no accept_insecure_http: Validate refuses this, but an operator debugging
	// why still needs to see what was actually loaded.
	invalid := strings.Replace(testConfigYAML, "tls: true", "tls: false", 1)
	path := writeTestConfig(t, invalid)

	var out, errOut bytes.Buffer
	code := runConfig(path, &out, &errOut)
	if code == 0 {
		t.Fatal("runConfig: want a non-zero exit code for a config that fails Validate")
	}
	if out.Len() == 0 {
		t.Error("runConfig: want the masked config still printed to stdout even when Validate fails")
	}
	if strings.Contains(out.String(), secret) {
		t.Errorf("stdout contains the configured secret verbatim even for an invalid config:\n%s", out.String())
	}
	if errOut.Len() == 0 {
		t.Error("runConfig: want the validation error reported to stderr")
	}
}

func TestRunConfigMissingFile(t *testing.T) {
	var out, errOut bytes.Buffer
	code := runConfig(filepath.Join(t.TempDir(), "does-not-exist.yaml"), &out, &errOut)
	if code != 2 {
		t.Fatalf("runConfig: exit code %d, want 2", code)
	}
	if out.Len() != 0 {
		t.Errorf("runConfig: stdout = %q, want empty when the file cannot even be read", out.String())
	}
}

func TestCmdConfigRequiresParsableFlags(t *testing.T) {
	if code := cmdConfig([]string{"-not-a-flag"}); code != 2 {
		t.Fatalf("cmdConfig: exit code %d, want 2", code)
	}
}
