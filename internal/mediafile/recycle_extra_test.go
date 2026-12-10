package mediafile

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRecycleBinEdgeCases(t *testing.T) {
	// Default configDir when both configured and configDir are blank.
	if got := ResolveRecycleBin("", ""); got != filepath.Join("config", "RecycleBin") {
		t.Fatalf("ResolveRecycleBin('', '') = %q", got)
	}

	// ChangeRecycleBinPath no-op when old and new resolve to the same path.
	cfgDir := t.TempDir()
	if err := ChangeRecycleBinPath("", "", cfgDir, nil); err != nil {
		t.Fatalf("same path ChangeRecycleBinPath: %v", err)
	}

	// ChangeRecycleBinPath fails if old bin is unsafe.
	if err := ChangeRecycleBinPath("/", filepath.Join(cfgDir, "newbin"), cfgDir, nil); err == nil {
		t.Fatal("expected unsafe old recycle bin error")
	}

	// EmptyRecycleBin on missing safe path is a no-op.
	if err := EmptyRecycleBin(filepath.Join(cfgDir, "does-not-exist"), cfgDir, nil); err != nil {
		t.Fatalf("missing EmptyRecycleBin: %v", err)
	}

	// assertSafeRecycleBinPath edge cases.
	if err := assertSafeRecycleBinPath("/", cfgDir, nil); err == nil {
		t.Fatal("expected root path rejection")
	}
	if err := assertSafeRecycleBinPath("/tmp", cfgDir, nil); err == nil {
		t.Fatal("expected shallow path rejection")
	}
	if err := assertSafeRecycleBinPath("/a/b", "", []string{"", "/a/b/Movies"}); err == nil {
		t.Fatal("expected parent of protected root rejection")
	}

	// pathDepth edge cases.
	if d := pathDepth("/"); d != 0 {
		t.Fatalf("pathDepth('/') = %d", d)
	}
	if d := pathDepth("."); d != 0 {
		t.Fatalf("pathDepth('.') = %d", d)
	}
	if d := pathDepth("/a/b/c"); d != 3 {
		t.Fatalf("pathDepth('/a/b/c') = %d", d)
	}

	// DeleteUnderRoot rejects path outside root.
	if err := DeleteUnderRoot("/tmp/other", "/data/Movies", filepath.Join(cfgDir, "bin")); err == nil {
		t.Fatal("expected DeleteUnderRoot error for outside path")
	}

	// MoveToRecycleBin on missing source is a no-op.
	if err := MoveToRecycleBin(filepath.Join(cfgDir, "missing.mkv"), filepath.Join(cfgDir, "bin")); err != nil {
		t.Fatalf("MoveToRecycleBin missing: %v", err)
	}
}

func TestCopyPathDirAndFile(t *testing.T) {
	srcDir := t.TempDir()
	nested := filepath.Join(srcDir, "sub", "deep")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	topFile := filepath.Join(srcDir, "root.txt")
	deepFile := filepath.Join(nested, "leaf.txt")
	if err := os.WriteFile(topFile, []byte("root-data"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(deepFile, []byte("deep-data"), 0o640); err != nil {
		t.Fatal(err)
	}

	// copyPath on a single file
	destFile := filepath.Join(t.TempDir(), "copied", "root.txt")
	if err := copyPath(topFile, destFile); err != nil {
		t.Fatalf("copyPath(file): %v", err)
	}
	got, err := os.ReadFile(destFile)
	if err != nil || string(got) != "root-data" {
		t.Fatalf("copied file mismatch: %q err=%v", string(got), err)
	}

	// copyPath on a directory tree
	destDir := filepath.Join(t.TempDir(), "copied-tree")
	if err := copyPath(srcDir, destDir); err != nil {
		t.Fatalf("copyPath(dir): %v", err)
	}
	gotDeep, err := os.ReadFile(filepath.Join(destDir, "sub", "deep", "leaf.txt"))
	if err != nil || string(gotDeep) != "deep-data" {
		t.Fatalf("copied deep file mismatch: %q err=%v", string(gotDeep), err)
	}

	// copyPath error on missing source
	if err := copyPath(filepath.Join(t.TempDir(), "missing"), filepath.Join(t.TempDir(), "out")); err == nil {
		t.Fatal("expected copyPath error for missing source")
	}

	// copyFile error on missing source
	if err := copyFile(filepath.Join(t.TempDir(), "missing"), filepath.Join(t.TempDir(), "out"), 0o644); err == nil {
		t.Fatal("expected copyFile error for missing source")
	}
}
