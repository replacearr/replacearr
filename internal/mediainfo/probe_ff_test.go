package mediainfo

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/replacearr/replacearr/internal/domain"
)

func TestPureHelpersRemainingBranches(t *testing.T) {
	if BucketHeight(360) != 360 {
		t.Fatalf("BucketHeight(360)=%d", BucketHeight(360))
	}
	if BucketHeight(1999) != 1440 || BucketHeight(899) != 720 || BucketHeight(599) != 480 {
		t.Fatal("bucket boundaries")
	}
	for _, label := range []struct {
		in   string
		want int
	}{
		{"WEBDL-1440p", 1440},
		{"HDTV-720p", 720},
		{"DVD-480p", 480},
		{"unknown", 0},
	} {
		if got := ResolutionFromLabel(label.in); got != label.want {
			t.Fatalf("ResolutionFromLabel(%q)=%d want %d", label.in, got, label.want)
		}
	}
	if AlignQualityToResolution("WEBDL-1080p", 0) != "WEBDL-1080p" {
		t.Fatal("non-positive resolution should keep inferred quality")
	}
	if FormatResolution(0) != "" || FormatResolution(1080) != "1080p" {
		t.Fatalf("FormatResolution got %q %q", FormatResolution(0), FormatResolution(1080))
	}

	if parseFrameRate("") != 0 || parseFrameRate("1/0") != 0 || parseFrameRate("x/2") != 0 || parseFrameRate("2/y") != 0 || parseFrameRate("nope") != 0 {
		t.Fatal("parseFrameRate error paths")
	}
	if got := parseFrameRate(" 24.5 "); got != 24.5 {
		t.Fatalf("parseFrameRate trim = %v", got)
	}
	if _, ok := parseInt64(""); ok {
		t.Fatal("empty parseInt64")
	}
	if _, ok := parseInt64("N/A"); ok {
		t.Fatal("N/A parseInt64")
	}
	if v, ok := parseInt64(" 42 "); !ok || v != 42 {
		t.Fatalf("parseInt64 trim %v %v", v, ok)
	}
	if _, ok := parseFloat(""); ok {
		t.Fatal("empty parseFloat")
	}
	if _, ok := parseFloat("N/A"); ok {
		t.Fatal("N/A parseFloat")
	}
	if v, ok := parseFloat(" 1.25 "); !ok || v != 1.25 {
		t.Fatalf("parseFloat trim %v %v", v, ok)
	}

	if formatFPS(29.97) != "29.97" || formatFPS(59.94) != "59.94" || formatFPS(24.123) != "24.123" {
		t.Fatalf("fps %q %q %q", formatFPS(29.97), formatFPS(59.94), formatFPS(24.123))
	}
	if formatDuration(-5) != "0:00" {
		t.Fatalf("negative duration %q", formatDuration(-5))
	}
	if formatBytes(100*1024) != "100 KiB" {
		t.Fatalf("bytes %q", formatBytes(100*1024))
	}
	if formatBytes(int64(1)<<50) != "1.0 PiB" {
		t.Fatalf("pib %q", formatBytes(int64(1)<<50))
	}
	if formatBitrate(1_000_000) != "1 Mbit/s" || formatBitrate(1000) != "1 kbit/s" || formatBitrate(1500) != "1.5 kbit/s" {
		t.Fatalf("bitrate exact %q %q %q", formatBitrate(1_000_000), formatBitrate(1000), formatBitrate(1500))
	}
	for _, order := range []string{"bb", "tb", "bt", " TT "} {
		if scanTypeFromFieldOrder(order) != "Interlaced" {
			t.Fatalf("scan %q", order)
		}
	}
	if normalizeCodec(" avc ") != "x264" || normalizeCodec("h265") != "x265" || normalizeCodec(" MP3 ") != " MP3 " {
		t.Fatalf("codec %q %q %q", normalizeCodec(" avc "), normalizeCodec("h265"), normalizeCodec(" MP3 "))
	}
}

func TestProbeDetailsAndExtraFileFallbacks(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "gone.mkv")
	det := ProbeDetails(missing)
	if det.Source != "stat" || !hasProp(det.Properties, "Error") {
		t.Fatalf("missing probe details: %+v", det)
	}
	extra := ExtraFileDetails(filepath.Join(dir, "caption.SRT"), "", "")
	if !hasProp(extra.Properties, "Error") {
		t.Fatalf("missing extra: %+v", extra)
	}
	if propValue(extra.Properties, "Type") != "other" {
		t.Fatalf("type default: %+v", extra.Properties)
	}
	if propValue(extra.Properties, "Extension") != "srt" {
		t.Fatalf("extension from path: %+v", extra.Properties)
	}

	present := filepath.Join(dir, "note.nfo")
	if err := os.WriteFile(present, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	extra = ExtraFileDetails(present, "", "nfo")
	if propValue(extra.Properties, "Extension") != "nfo" || propValue(extra.Properties, "Size") == "" {
		t.Fatalf("present extra: %+v", extra.Properties)
	}
}

func TestProbeFFWithStub(t *testing.T) {
	dir := installFakeFFProbe(t)

	video := filepath.Join(dir, "ff-video.mkv")
	touch(t, video)
	info := Probe(video, "Movie.2024.1080p.BluRay.x264")
	if info.Source != "ffprobe" || info.Width != 1920 || info.Height != 800 || info.Resolution != 720 {
		t.Fatalf("probe video: %+v", info)
	}
	if info.Quality != "Bluray-720p" || info.VideoCodec != "x264" || info.AudioCodec != "AAC" || info.Languages != "eng, ja" {
		t.Fatalf("probe derived: %+v", info)
	}

	short := filepath.Join(dir, "ff-short.mkv")
	touch(t, short)
	info = Probe(short, "Show.1080p.BluRay")
	if info.Resolution != 320 || info.Quality != "Bluray-320p" {
		t.Fatalf("short probe: %+v", info)
	}

	flat := filepath.Join(dir, "ff-flat.mkv")
	touch(t, flat)
	info = Probe(flat, "Movie.2024.1080p.BluRay")
	if info.Source != "ffprobe" || info.Width != 640 || info.Height != 0 || info.Resolution != 1080 {
		t.Fatalf("flat probe should keep filename resolution: %+v", info)
	}

	skip := filepath.Join(dir, "ff-skipwidth.mkv")
	touch(t, skip)
	got, ok := probeFF(skip)
	if !ok || got.Width != 1280 || got.Height != 720 || got.VideoCodec != "x265" {
		t.Fatalf("skip width: %+v ok=%v", got, ok)
	}

	for _, name := range []string{"ff-exit.mkv", "ff-bad.mkv", "ff-empty.mkv", "ff-audio.mkv"} {
		_, ok := probeFF(filepath.Join(dir, name))
		if ok {
			t.Fatalf("%s should not probe", name)
		}
	}
	failed := Probe(filepath.Join(dir, "ff-exit.mkv"), "Movie.1080p.BluRay")
	if failed.Source != "filename" {
		t.Fatalf("failed probe source: %+v", failed)
	}

	full := filepath.Join(dir, "det-full.mkv")
	touch(t, full)
	det := ProbeDetails(full)
	if det.Source != "ffprobe" {
		t.Fatalf("details source: %+v", det)
	}
	checks := map[string]string{
		"Video Codec":        "x264",
		"Audio Codec":        "AAC",
		"Audio Channels":     "2",
		"Audio Languages":    "eng, ja",
		"Audio Stream Count": "4",
		"Video Bit Depth":    "8",
		"Video Fps":          "23.976",
		"Resolution":         "1920x1080",
		"Run Time":           "1:38:51",
		"Scan Type":          "Interlaced",
		"Audio Bitrate":      "160 kbit/s",
		"Video Bitrate":      "4.5 Mbit/s",
	}
	for label, want := range checks {
		if got := propValue(det.Properties, label); got != want {
			t.Fatalf("detail %s=%q want %q", label, got, want)
		}
	}
	if !hasProp(det.Properties, "Path") || !hasProp(det.Properties, "Size") {
		t.Fatal("expected stat properties appended")
	}

	fallback := filepath.Join(dir, "det-fallback.mkv")
	touch(t, fallback)
	det = ProbeDetails(fallback)
	if propValue(det.Properties, "Video Fps") != "29.97" {
		t.Fatalf("fallback fps: %+v", det.Properties)
	}
	if propValue(det.Properties, "Video Bitrate") == "" || propValue(det.Properties, "Audio Bitrate") != "128 kbit/s" {
		t.Fatalf("fallback bitrate: %+v", det.Properties)
	}

	container := filepath.Join(dir, "det-container.mkv")
	touch(t, container)
	det = ProbeDetails(container)
	if propValue(det.Properties, "Video Bitrate") != "1.5 Mbit/s" || propValue(det.Properties, "Video Fps") != "24" {
		t.Fatalf("container bitrate: %+v", det.Properties)
	}
	if propValue(det.Properties, "Run Time") != "1:30" || propValue(det.Properties, "Scan Type") != "Progressive" {
		t.Fatalf("container timing: %+v", det.Properties)
	}
	if propValue(det.Properties, "Audio Codec") != "" {
		t.Fatalf("expected no audio codec: %+v", det.Properties)
	}

	for _, name := range []string{"det-exit.mkv", "det-bad.mkv", "det-noprops.mkv"} {
		path := filepath.Join(dir, name)
		touch(t, path)
		det = ProbeDetails(path)
		if det.Source != "stat" || propValue(det.Properties, "Note") == "" {
			t.Fatalf("%s details: %+v", name, det)
		}
		if _, ok := probeFFDetails(path); ok {
			t.Fatalf("%s probeFFDetails ok", name)
		}
	}
}

func installFakeFFProbe(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	script := `#!/bin/sh
PATH="/usr/bin:/bin"
export PATH
details=0
last=
for a in "$@"; do
  if [ "$a" = "-show_format" ]; then
    details=1
  fi
  last=$a
done
base=${last##*/}
if [ "$details" -eq 1 ]; then
  case "$base" in
    det-full.mkv)
      printf '%s\n' '{"streams":[{"codec_type":"video","codec_name":"h264","width":1920,"height":1080,"bit_rate":"4500000","bits_per_raw_sample":"8","avg_frame_rate":"24000/1001","r_frame_rate":"24/1","field_order":"tt"},{"codec_type":"video","codec_name":"hevc","width":0,"height":0},{"codec_type":"audio","codec_name":"aac","channels":2,"bit_rate":"160000","tags":{"language":"eng"}},{"codec_type":"audio","codec_name":"ac3","channels":6,"bit_rate":"640000","tags":{"language":"ENG"}},{"codec_type":"audio","codec_name":"opus","channels":2,"tags":{"language":"und"}},{"codec_type":"audio","codec_name":"flac","channels":2,"bit_rate":"900000","tags":{"language":"ja"}},{"codec_type":"subtitle","codec_name":"subrip"}],"format":{"duration":"5931.2","bit_rate":"5000000","size":"1000"}}'
      ;;
    det-fallback.mkv)
      printf '%s\n' '{"streams":[{"codec_type":"video","codec_name":"hevc","width":1280,"height":720,"bit_rate":"N/A","bits_per_raw_sample":"","avg_frame_rate":"0/0","r_frame_rate":"30000/1001","field_order":"progressive"},{"codec_type":"audio","codec_name":"aac","channels":2,"bit_rate":"128000","tags":{"language":"en"}}],"format":{"duration":"N/A","bit_rate":"2000000"}}'
      ;;
    det-container.mkv)
      printf '%s\n' '{"streams":[{"codec_type":"video","codec_name":"av1","width":640,"height":360,"bit_rate":"","avg_frame_rate":"24","r_frame_rate":"nope","field_order":""}],"format":{"duration":"90.2","bit_rate":"1500000"}}'
      ;;
    det-bad.mkv)
      printf '%s\n' '{not-json'
      ;;
    det-noprops.mkv)
      printf '%s\n' '{"streams":[{"codec_type":"subtitle","codec_name":"subrip"}],"format":{}}'
      ;;
    *)
      exit 1
      ;;
  esac
  exit 0
fi
case "$base" in
  ff-video.mkv)
    printf '%s\n' '{"streams":[{"codec_type":"video","codec_name":"h264","width":1920,"height":800,"tags":{"language":"eng"}},{"codec_type":"video","codec_name":"mjpeg","width":100,"height":100},{"codec_type":"audio","codec_name":"aac","tags":{"language":"eng"}},{"codec_type":"audio","codec_name":"ac3","tags":{"language":"ENG"}},{"codec_type":"audio","codec_name":"eac3","tags":{"language":"und"}},{"codec_type":"audio","codec_name":"flac","tags":{"language":"ja"}},{"codec_type":"subtitle","codec_name":"subrip"}]}'
    ;;
  ff-short.mkv)
    printf '%s\n' '{"streams":[{"codec_type":"video","codec_name":"vp9","width":640,"height":320}]}'
    ;;
  ff-flat.mkv)
    printf '%s\n' '{"streams":[{"codec_type":"video","codec_name":"av1","width":640,"height":0},{"codec_type":"audio","codec_name":"opus","tags":{"language":""}}]}'
    ;;
  ff-skipwidth.mkv)
    printf '%s\n' '{"streams":[{"codec_type":"video","codec_name":"h264","width":0,"height":10},{"codec_type":"video","codec_name":"hevc","width":1280,"height":720}]}'
    ;;
  ff-audio.mkv)
    printf '%s\n' '{"streams":[{"codec_type":"audio","codec_name":"aac","tags":{"language":"en"}}]}'
    ;;
  ff-empty.mkv)
    printf '%s\n' '{"streams":[]}'
    ;;
  ff-bad.mkv)
    printf '%s\n' 'not-json'
    ;;
  *)
    exit 1
    ;;
esac
exit 0
`
	path := filepath.Join(dir, "ffprobe")
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	return dir
}

func touch(t *testing.T, path string) {
	t.Helper()
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func hasProp(props []domain.FileDetailProperty, label string) bool {
	return propValue(props, label) != "" || propExists(props, label)
}

func propExists(props []domain.FileDetailProperty, label string) bool {
	for _, p := range props {
		if p.Label == label {
			return true
		}
	}
	return false
}

func propValue(props []domain.FileDetailProperty, label string) string {
	for _, p := range props {
		if p.Label == label {
			return p.Value
		}
	}
	return ""
}
