// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestRunI18nCheckReportsMissingKeysForANotYetRequiredLocale covers every locale below: none of
// these test fixtures write a COMPLETE manifest, so loadRequiredCompleteLocales finds none and
// every case here exercises the still-warning-only path task I18N-GATE leaves unchanged for a
// locale that has never promised full parity -- TestRunI18nCheckFailsWhenACompleteLocaleRegresses,
// below, is this test's own mirror image for a locale that has.
func TestRunI18nCheckReportsMissingKeysForANotYetRequiredLocale(t *testing.T) {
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

// TestCmdI18nCheckDoesNotFailForALocaleNotListedInComplete is task 9.5's original acceptance line,
// narrowed by task I18N-GATE rather than dropped: a locale that has never promised full parity
// (nothing names it in COMPLETE, and none is written here) still exits 0 on a real gap, since a
// brand-new language's first, partial PR (CONTRIBUTING.md's own "tradução parcial é aceita") must
// still be able to land. TestCmdI18nCheckFailsWhenACompleteLocaleRegresses is its mirror image.
func TestCmdI18nCheckDoesNotFailForALocaleNotListedInComplete(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "en.json"), []byte(`{"a": "A", "b": "B"}`), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "pt-BR.json"), []byte(`{"a": "A"}`), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	if code := cmdI18nCheck([]string{"-locales", dir}); code != 0 {
		t.Fatalf("cmdI18nCheck: exit code %d, want 0 (a locale not in COMPLETE only ever warns)", code)
	}
}

// TestRunI18nCheckFailsWhenACompleteLocaleRegresses is task I18N-GATE's own central case: a locale
// named in COMPLETE that still has a gap against en.json is a real regression -- pt-BR promised
// full parity once and must never fall short of it again -- so runI18nCheck now returns an error
// for it, not just a stderr report.
func TestRunI18nCheckFailsWhenACompleteLocaleRegresses(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"en.json":    `{"a": "A", "b": "B"}`,
		"pt-BR.json": `{"a": "A"}`,
		"COMPLETE":   "pt-BR\n",
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatalf("WriteFile(%s): %v", name, err)
		}
	}

	var stdout, stderr bytes.Buffer
	err := runI18nCheck(dir, &stdout, &stderr)
	if err == nil {
		t.Fatal("runI18nCheck: want an error for a COMPLETE-listed locale with a gap, got nil")
	}
	if !strings.Contains(err.Error(), "pt-BR") {
		t.Errorf("error = %q, want it to name the regressed locale pt-BR", err.Error())
	}
	if !strings.Contains(stderr.String(), "b") {
		t.Errorf("stderr = %q, want it to still report the missing key, same as an unlisted locale", stderr.String())
	}
}

// TestRunI18nCheckPassesWhenACompleteLocaleHasNoGap is TestRunI18nCheckFailsWhenACompleteLocaleRegresses'
// own negative: being listed in COMPLETE is never itself a failure, only an unmet promise is.
func TestRunI18nCheckPassesWhenACompleteLocaleHasNoGap(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"en.json":    `{"a": "A"}`,
		"pt-BR.json": `{"a": "A traduzido"}`,
		"COMPLETE":   "pt-BR\n",
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatalf("WriteFile(%s): %v", name, err)
		}
	}

	var stdout, stderr bytes.Buffer
	if err := runI18nCheck(dir, &stdout, &stderr); err != nil {
		t.Fatalf("runI18nCheck: %v, want nil: pt-BR has no gap", err)
	}
}

// TestLoadRequiredCompleteLocalesIgnoresBlankLinesAndComments proves the manifest's own parser
// tolerates the shape locales/COMPLETE's own header comment uses, and that a missing file is "no
// locale required complete yet," not an error -- most callers, every other test in this file
// included, rely on exactly that default.
func TestLoadRequiredCompleteLocalesIgnoresBlankLinesAndComments(t *testing.T) {
	dir := t.TempDir()
	content := "# a comment\n\npt-BR\n  \nfr\n"
	if err := os.WriteFile(filepath.Join(dir, "COMPLETE"), []byte(content), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	got, err := loadRequiredCompleteLocales(dir)
	if err != nil {
		t.Fatalf("loadRequiredCompleteLocales: %v", err)
	}
	if !got["pt-BR"] || !got["fr"] || len(got) != 2 {
		t.Errorf("loadRequiredCompleteLocales = %v, want exactly {pt-BR, fr}", got)
	}
}

func TestLoadRequiredCompleteLocalesAbsentFileIsNotAnError(t *testing.T) {
	got, err := loadRequiredCompleteLocales(t.TempDir())
	if err != nil {
		t.Fatalf("loadRequiredCompleteLocales: %v", err)
	}
	if len(got) != 0 {
		t.Errorf("loadRequiredCompleteLocales = %v, want empty for a directory with no COMPLETE file", got)
	}
}

func TestCmdI18nCheckFailsOnAReadError(t *testing.T) {
	code := cmdI18nCheck([]string{"-locales", filepath.Join(t.TempDir(), "does-not-exist")})
	if code != 2 {
		t.Fatalf("cmdI18nCheck: exit code %d, want 2", code)
	}
}

// TestCmdI18nCheckFailsWhenACompleteLocaleRegresses is TestRunI18nCheckFailsWhenACompleteLocaleRegresses
// re-exercised at the process-exit-code level `make i18n-check` actually depends on.
func TestCmdI18nCheckFailsWhenACompleteLocaleRegresses(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"en.json":    `{"a": "A", "b": "B"}`,
		"pt-BR.json": `{"a": "A"}`,
		"COMPLETE":   "pt-BR\n",
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatalf("WriteFile(%s): %v", name, err)
		}
	}

	if code := cmdI18nCheck([]string{"-locales", dir}); code != 2 {
		t.Fatalf("cmdI18nCheck: exit code %d, want 2 (pt-BR is COMPLETE-listed and has a gap)", code)
	}
}

// TestI18nCheckAgainstRealLocales guards the repository's own catalogue files: en.json and
// pt-BR.json under locales/ must both parse and carry the exact same key set. pt-BR is listed in
// locales/COMPLETE (task I18N-GATE), so this is no longer only a warning-shaped test failure: the
// same gap now fails runI18nCheck itself, exactly as `make i18n-check` would in CI.
func TestI18nCheckAgainstRealLocales(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if err := runI18nCheck("../../locales", &stdout, &stderr); err != nil {
		t.Fatalf("runI18nCheck: %v", err)
	}
	if stderr.Len() != 0 {
		t.Errorf("locales/pt-BR.json has a gap against locales/en.json:\n%s", stderr.String())
	}
}

// TestI18nCompleteManifestOnlyListsRealLocales guards locales/COMPLETE itself against a silent
// typo: a misspelled entry (e.g. "pt_BR" for "pt-BR") would never match any real locale's own name
// in runI18nCheck's required map, quietly turning the gate off for the locale everyone believes it
// still covers, without anything ever failing to say so.
func TestI18nCompleteManifestOnlyListsRealLocales(t *testing.T) {
	required, err := loadRequiredCompleteLocales("../../locales")
	if err != nil {
		t.Fatalf("loadRequiredCompleteLocales: %v", err)
	}
	for locale := range required {
		path := filepath.Join("../../locales", locale+".json")
		if _, err := os.Stat(path); err != nil {
			t.Errorf("locales/COMPLETE names %q, but %s does not exist: %v", locale, path, err)
		}
	}
}
