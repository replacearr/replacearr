package plugincatalog

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWriteReadRemoveOrigin(t *testing.T) {
	dir := t.TempDir()

	if err := WriteOrigin("", Origin{ID: "demo", ManifestURL: "https://example.com/m.json"}); err == nil {
		t.Fatal("expected error for empty pluginDir")
	}
	if err := WriteOrigin(dir, Origin{ID: "BAD_ID", ManifestURL: "https://example.com/m.json"}); err == nil {
		t.Fatal("expected error for invalid plugin ID")
	}
	if err := WriteOrigin(dir, Origin{ID: "demo", ManifestURL: ""}); err == nil {
		t.Fatal("expected error for empty manifestURL")
	}

	// Empty Source defaults to OriginRegistry.
	if err := WriteOrigin(dir, Origin{
		ID:               "demo",
		ManifestURL:      "https://example.com/m.json",
		InstalledVersion: "1.0.0",
	}); err != nil {
		t.Fatalf("WriteOrigin: %v", err)
	}
	got, ok := ReadOrigin(dir, "demo")
	if !ok || got.Source != OriginRegistry || got.ID != "demo" {
		t.Fatalf("ReadOrigin: %+v ok=%v", got, ok)
	}

	// Corrupt JSON returns false.
	if err := os.WriteFile(OriginPath(dir, "corrupt"), []byte("{not-json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, ok := ReadOrigin(dir, "corrupt"); ok {
		t.Fatal("expected corrupt origin to fail ReadOrigin")
	}

	// Origin JSON with empty id gets backfilled with pluginID.
	if err := os.WriteFile(OriginPath(dir, "noid"), []byte(`{"source":"github","manifestURL":"https://example.com/m.json"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	got, ok = ReadOrigin(dir, "noid")
	if !ok || got.ID != "noid" {
		t.Fatalf("expected backfilled ID, got %+v ok=%v", got, ok)
	}

	// RemoveOrigin on missing file is a no-op.
	if err := RemoveOrigin(dir, "does-not-exist"); err != nil {
		t.Fatalf("RemoveOrigin missing: %v", err)
	}
}

func TestListOrigins(t *testing.T) {
	if got, err := ListOrigins(""); err != nil || got != nil {
		t.Fatalf("empty dir: got=%v err=%v", got, err)
	}
	if got, err := ListOrigins(filepath.Join(t.TempDir(), "missing")); err != nil || got != nil {
		t.Fatalf("missing dir: got=%v err=%v", got, err)
	}

	dir := t.TempDir()
	// Subdir, non-origin file, invalid-id origin, corrupt origin, valid origin.
	if err := os.MkdirAll(filepath.Join(dir, "sub.origin.json"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "BAD_ID.origin.json"), []byte(`{"id":"BAD_ID"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "broken.origin.json"), []byte("{bad"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := WriteOrigin(dir, Origin{
		ID:               "good-plugin",
		Source:           OriginGitHub,
		ManifestURL:      "https://github.com/o/r/releases/download/v1.0.0/plugin.json",
		InstalledVersion: "1.0.0",
	}); err != nil {
		t.Fatal(err)
	}

	origins, err := ListOrigins(dir)
	if err != nil {
		t.Fatalf("ListOrigins: %v", err)
	}
	if len(origins) != 1 || origins[0].ID != "good-plugin" {
		t.Fatalf("unexpected origins: %+v", origins)
	}
}
