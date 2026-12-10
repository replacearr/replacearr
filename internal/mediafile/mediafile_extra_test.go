package mediafile

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/replacearr/replacearr/internal/domain"
)

func TestMediaMatchersAndMatcherForMediaType(t *testing.T) {
	if !IsVideo("a.mkv") || IsVideo("a.mp3") {
		t.Fatal("IsVideo")
	}
	if !IsAudio("a.flac") || IsAudio("a.mkv") {
		t.Fatal("IsAudio")
	}
	if !IsEbook("a.epub") || IsEbook("a.mp3") {
		t.Fatal("IsEbook")
	}
	if !IsAudiobook("a.m4b") || IsAudiobook("a.epub") {
		t.Fatal("IsAudiobook")
	}
	if HasExtension("a.srt", nil) {
		t.Fatal("HasExtension with empty exts should be false")
	}

	cases := []struct {
		mediaType string
		match     string
		noMatch   string
	}{
		{"music", "track.flac", "movie.mkv"},
		{"ebook", "novel.epub", "track.flac"},
		{"book", "comic.cbz", "movie.mkv"},
		{"books", "novel.epub", "movie.mkv"},
		{"books", "story.m4b", "movie.mkv"},
		{"audiobook", "story.m4b", "novel.epub"},
		{"movie", "film.mkv", "track.flac"},
		{"tv", "ep.mp4", "novel.epub"},
		{"other", "clip.mov", "novel.epub"},
	}
	for _, tc := range cases {
		fn := MatcherForMediaType(tc.mediaType)
		if !fn(tc.match) {
			t.Errorf("MatcherForMediaType(%q) should match %q", tc.mediaType, tc.match)
		}
		if fn(tc.noMatch) {
			t.Errorf("MatcherForMediaType(%q) should not match %q", tc.mediaType, tc.noMatch)
		}
	}
}

func TestListExtraFilesAndExtraDestEdgeCases(t *testing.T) {
	// Empty exts -> nil, nil
	if got, err := ListExtraFiles(t.TempDir(), "", nil); err != nil || got != nil {
		t.Fatalf("empty exts: got=%v err=%v", got, err)
	}
	// Missing root -> error
	if _, err := ListExtraFiles(filepath.Join(t.TempDir(), "missing"), "", []string{".srt"}); err == nil {
		t.Fatal("expected error for missing root")
	}

	// Single file root scans sibling directory and skips subdirs + primary.
	dir := t.TempDir()
	primary := filepath.Join(dir, "Movie.mkv")
	sub := filepath.Join(dir, "Movie.srt")
	other := filepath.Join(dir, "notes.txt")
	nestedDir := filepath.Join(dir, "Subs")
	if err := os.MkdirAll(nestedDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{primary, sub, other, filepath.Join(nestedDir, "ignored.srt")} {
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := ListExtraFiles(primary, primary, []string{".srt"})
	if err != nil {
		t.Fatalf("ListExtraFiles(file): %v", err)
	}
	if len(got) != 1 || got[0] != sub {
		t.Fatalf("ListExtraFiles(file) = %v, want [%s]", got, sub)
	}

	// Empty extra stem (e.g. ".srt")
	if dest := ExtraDestPath("/lib/Film.mkv", filepath.Join(t.TempDir(), ".srt")); dest != "/lib/Film.srt" {
		t.Fatalf("empty stem ExtraDestPath = %q", dest)
	}
	// Missing dir for companionMediaStem
	if stem := companionMediaStem(filepath.Join(t.TempDir(), "nope")); stem != "" {
		t.Fatalf("missing dir stem = %q", stem)
	}
}

func TestUnwantedExtensionsAndDeleteUnwantedEdgeCases(t *testing.T) {
	if got := ParseExtensions(" , .srt , , nfo "); len(got) != 2 {
		t.Fatalf("ParseExtensions = %v", got)
	}

	mm := domain.MediaManagementConfig{
		UnwantedFileExtensions:      ".exe",
		TVUnwantedFileExtensions:    ".nfo",
		MovieUnwantedFileExtensions: ".txt",
		MusicUnwantedFileExtensions: ".m3u",
		BookUnwantedFileExtensions:  ".opf",
	}
	if got := UnwantedExtensions(mm, "movie"); len(got) != 2 {
		t.Fatalf("movie unwanted = %v", got)
	}
	if got := UnwantedExtensions(mm, "music"); len(got) != 2 {
		t.Fatalf("music unwanted = %v", got)
	}
	if got := UnwantedExtensions(mm, "books"); len(got) != 2 {
		t.Fatalf("books unwanted = %v", got)
	}
	if got := joinExt("", ".nfo"); got != ".nfo" {
		t.Fatalf("joinExt empty a = %q", got)
	}
	if got := joinExt(".exe", ""); got != ".exe" {
		t.Fatalf("joinExt empty b = %q", got)
	}

	// Empty unwanted list -> 0, nil
	if n, err := DeleteUnwantedInDir(t.TempDir(), nil, ""); err != nil || n != 0 {
		t.Fatalf("empty unwanted: n=%d err=%v", n, err)
	}
	// Missing root -> error
	if _, err := DeleteUnwantedInDir(filepath.Join(t.TempDir(), "nope"), []string{".exe"}, ""); err == nil {
		t.Fatal("expected error for missing root")
	}

	// File root scans parent dir and skips subdirs.
	dir := t.TempDir()
	keep := filepath.Join(dir, "video.mkv")
	bad := filepath.Join(dir, "bad.exe")
	if err := os.MkdirAll(filepath.Join(dir, "subdir.exe"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{keep, bad} {
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	n, err := DeleteUnwantedInDir(keep, []string{".exe"}, "")
	if err != nil || n != 1 {
		t.Fatalf("DeleteUnwantedInDir(file): n=%d err=%v", n, err)
	}
}
