package mediainfo

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDetailsHelpersAndProbeFilename(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "Movie.2024.1080p.BluRay.x264.mkv")
	if err := os.WriteFile(f, []byte("not-a-real-video"), 0o644); err != nil {
		t.Fatal(err)
	}

	info := ProbeFilename(f, "Movie.2024.1080p.BluRay.x264")
	if info.Quality != "Bluray-1080p" {
		t.Fatalf("ProbeFilename quality = %q", info.Quality)
	}

	// Probe falls back to filename when ffprobe fails/unavailable
	p := Probe(f, "Movie.2024.1080p.BluRay.x264")
	if p.Quality == "" {
		t.Fatal("expected non-empty quality from Probe")
	}

	// ProbeDetails & ExtraFileDetails
	det := ProbeDetails(f)
	if len(det.Properties) == 0 {
		t.Fatalf("unexpected ProbeDetails: %+v", det)
	}
	extra := ExtraFileDetails(f, "subtitle", ".srt")
	if len(extra.Properties) == 0 {
		t.Fatalf("unexpected ExtraFileDetails: %+v", extra)
	}

	// Parsing & formatting helpers
	if got := parseFrameRate("24000/1001"); got < 23.9 || got > 24.0 {
		t.Fatalf("parseFrameRate(24000/1001) = %v", got)
	}
	if got := parseFrameRate("30"); got != 30 {
		t.Fatalf("parseFrameRate(30) = %v", got)
	}
	if got := parseFrameRate("0/0"); got != 0 {
		t.Fatalf("parseFrameRate(0/0) = %v", got)
	}
	if v, ok := parseInt64("12345"); !ok || v != 12345 {
		t.Fatalf("parseInt64: %v %v", v, ok)
	}
	if _, ok := parseInt64("bad"); ok {
		t.Fatal("expected parseInt64 false")
	}
	if v, ok := parseFloat("12.5"); !ok || v != 12.5 {
		t.Fatalf("parseFloat: %v %v", v, ok)
	}
	if _, ok := parseFloat("bad"); ok {
		t.Fatal("expected parseFloat false")
	}
	if formatBitrate(0) != "" || formatBitrate(500) == "" || formatBitrate(500000) == "" || formatBitrate(5000000) == "" {
		t.Fatal("unexpected formatBitrate outputs")
	}
	if formatFPS(0) != "" || formatFPS(23.976) == "" || formatFPS(24.0) == "" {
		t.Fatal("unexpected formatFPS outputs")
	}
	_ = formatDuration(0)
	if formatDuration(95) == "" || formatDuration(3725) == "" {
		t.Fatal("unexpected formatDuration outputs")
	}
	if formatBytes(0) == "" || formatBytes(2048) == "" || formatBytes(5*1024*1024) == "" || formatBytes(5*1024*1024*1024) == "" {
		t.Fatal("unexpected formatBytes outputs")
	}
	if scanTypeFromFieldOrder("progressive") != "Progressive" || scanTypeFromFieldOrder("tt") != "Interlaced" || scanTypeFromFieldOrder("") != "Progressive" {
		t.Fatal("unexpected scanTypeFromFieldOrder")
	}
	if firstNonEmpty("", "  ", "ok", "later") != "ok" || firstNonEmpty("", "") != "" {
		t.Fatal("unexpected firstNonEmpty")
	}
	for _, c := range []string{"h264", "hevc", "av1", "vp9", "mpeg2video", "aac", "ac3", "eac3", "dts", "truehd", "flac", "opus", "mp3", "subrip", "ass", "hdmv_pgs_subtitle", "custom"} {
		if normalizeCodec(c) == "" {
			t.Errorf("normalizeCodec(%q) returned empty", c)
		}
	}
}
