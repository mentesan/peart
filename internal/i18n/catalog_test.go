package i18n

import (
	"testing"
	"testing/fstest"
)

func TestParseValidCatalog(t *testing.T) {
	cat, err := Parse([]byte(`{"a.b": "hello", "a.c": "world"}`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if cat["a.b"] != "hello" || cat["a.c"] != "world" {
		t.Errorf("cat = %+v", cat)
	}
}

func TestParseRejectsMalformedJSON(t *testing.T) {
	if _, err := Parse([]byte(`not json`)); err == nil {
		t.Fatal("Parse accepted malformed JSON")
	}
}

func TestLoadReadsNamedLocaleFile(t *testing.T) {
	fsys := fstest.MapFS{
		"en.json":    &fstest.MapFile{Data: []byte(`{"k": "v"}`)},
		"pt-BR.json": &fstest.MapFile{Data: []byte(`{"k": "valor"}`)},
	}
	cat, err := Load(fsys, "pt-BR")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cat["k"] != "valor" {
		t.Errorf("cat[k] = %q, want valor", cat["k"])
	}
}

func TestLoadMissingFile(t *testing.T) {
	fsys := fstest.MapFS{"en.json": &fstest.MapFile{Data: []byte(`{}`)}}
	if _, err := Load(fsys, "fr"); err == nil {
		t.Fatal("Load accepted a locale with no file")
	}
}

func TestMissingKeysReportsEveryGap(t *testing.T) {
	reference := Catalog{"a": "1", "b": "2", "c": "3"}
	catalog := Catalog{"a": "1"}
	missing := MissingKeys(reference, catalog)
	if len(missing) != 2 || missing[0] != "b" || missing[1] != "c" {
		t.Errorf("MissingKeys = %v, want [b c] (sorted)", missing)
	}
}

func TestMissingKeysEmptyWhenComplete(t *testing.T) {
	reference := Catalog{"a": "1", "b": "2"}
	catalog := Catalog{"a": "x", "b": "y", "c": "extra is fine"}
	missing := MissingKeys(reference, catalog)
	if len(missing) != 0 {
		t.Errorf("MissingKeys = %v, want none", missing)
	}
}
