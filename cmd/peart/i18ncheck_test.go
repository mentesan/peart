package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunI18nCheckReportsMissingKeysWithoutFailing(t *testing.T) {
	tests := []struct {
		name        string
		files       map[string]string
		wantErr     bool
		wantStderr  []string
		wantNoStder []string
	}{
		{
			name: "a locale missing a key is reported to stderr, not treated as an error",
			files: map[string]string{
				"en.json":    `{"a": "A", "b": "B"}`,
				"pt-BR.json": `{"a": "A"}`,
			},
			wantStderr: []string{"pt-BR", "missing 1 key", "b"},
		},
		{
			name: "a complete locale reports nothing to stderr",
			files: map[string]string{
				"en.json":    `{"a": "A"}`,
				"pt-BR.json": `{"a": "A traduzido"}`,
			},
			wantNoStder: []string{"missing"},
		},
		{
			name: "an extra key in the translation, absent from English, is not a gap",
			files: map[string]string{
				"en.json":    `{"a": "A"}`,
				"pt-BR.json": `{"a": "A", "extra": "Extra"}`,
			},
			wantNoStder: []string{"missing"},
		},
		{
			name: "malformed JSON in a translation is a real error, not a warning",
			files: map[string]string{
				"en.json":    `{"a": "A"}`,
				"pt-BR.json": `not json`,
			},
			wantErr: true,
		},
		{
			name: "missing en.json is a real error: there is no reference to compare against",
			files: map[string]string{
				"pt-BR.json": `{"a": "A"}`,
			},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			for name, content := range tt.files {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
					t.Fatalf("WriteFile(%s): %v", name, err)
				}
			}

			var stdout, stderr bytes.Buffer
			err := runI18nCheck(dir, &stdout, &stderr)
			if tt.wantErr {
				if err == nil {
					t.Fatal("runI18nCheck: want error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("runI18nCheck: %v", err)
			}
			for _, want := range tt.wantStderr {
				if !strings.Contains(stderr.String(), want) {
					t.Errorf("stderr = %q, want substring %q", stderr.String(), want)
				}
			}
			for _, notWant := range tt.wantNoStder {
				if strings.Contains(stderr.String(), notWant) {
					t.Errorf("stderr = %q, want no substring %q", stderr.String(), notWant)
				}
			}
		})
	}
}

// TestCmdI18nCheckNeverFailsOnAMissingKey is task 9.5's own acceptance line, exercised at the
// process-exit-code level: a locale with a real gap still exits 0, since this check is a warning
// wired into `make check` and CI, never a blocking gate.
func TestCmdI18nCheckNeverFailsOnAMissingKey(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "en.json"), []byte(`{"a": "A", "b": "B"}`), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "pt-BR.json"), []byte(`{"a": "A"}`), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	if code := cmdI18nCheck([]string{"-locales", dir}); code != 0 {
		t.Fatalf("cmdI18nCheck: exit code %d, want 0 (missing keys are a warning, not a failure)", code)
	}
}

func TestCmdI18nCheckFailsOnAReadError(t *testing.T) {
	code := cmdI18nCheck([]string{"-locales", filepath.Join(t.TempDir(), "does-not-exist")})
	if code != 2 {
		t.Fatalf("cmdI18nCheck: exit code %d, want 2", code)
	}
}

// TestI18nCheckAgainstRealLocales guards the repository's own catalogue files: en.json and
// pt-BR.json under locales/ must both parse and, right now, carry the exact same key set, so this
// fails loudly (a real test failure, not just a CI warning) the moment the two catalogues diverge
// without anyone noticing during the retrofit that added them.
func TestI18nCheckAgainstRealLocales(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if err := runI18nCheck("../../locales", &stdout, &stderr); err != nil {
		t.Fatalf("runI18nCheck: %v", err)
	}
	if stderr.Len() != 0 {
		t.Errorf("locales/pt-BR.json has a gap against locales/en.json:\n%s", stderr.String())
	}
}
