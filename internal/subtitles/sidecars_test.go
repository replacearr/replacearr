package subtitles

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/replacearr/replacearr/internal/domain"
)

func TestCanonicalLang(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"en", "en"},
		{"EN", "en"},
		{"eng", "en"},
		{"english", "en"},
		{"en-US", "en"},
		{"SDH.eng.HI", "en"},
		{"sdh.eng.hi", "en"},
		{"Latin American.spa", "es"},
		{"latin american.spa", "es"},
		{"spanish", "es"},
		{"fr", "fr"},
		{"french", "fr"},
		{"pt-BR", "pt"},
		{"", ""},
	}
	for _, tc := range cases {
		if got := canonicalLang(tc.in); got != tc.want {
			t.Fatalf("canonicalLang(%q)=%q want %q", tc.in, got, tc.want)
		}
	}
}

func TestMissingLanguagesEnglishSidecars(t *testing.T) {
	tracks := []domain.SubtitleTrack{
		{Language: "english"},
		{Language: "latin american.spa"},
		{Language: "sdh.eng.hi"},
	}
	missing := missingLanguages([]string{"en"}, tracks)
	if len(missing) != 0 {
		t.Fatalf("expected no missing langs, got %v", missing)
	}
	missing = missingLanguages([]string{"en", "fr"}, tracks)
	if len(missing) != 1 || missing[0] != "fr" {
		t.Fatalf("expected missing [fr], got %v", missing)
	}
}

func TestListSidecarLanguagesReleaseNames(t *testing.T) {
	dir := t.TempDir()
	base := "Avatar.Fire.And.Ash.2025.1080p.WEBRip.x265.10bit.AAC5.1-[YTS.BZ]"
	video := filepath.Join(dir, base+".mp4")
	mustWrite(t, video, []byte("x"))
	mustWrite(t, filepath.Join(dir, base+".English.srt"), []byte("1"))
	mustWrite(t, filepath.Join(dir, base+".Latin American.spa.srt"), []byte("1"))
	mustWrite(t, filepath.Join(dir, base+".SDH.eng.HI.srt"), []byte("1"))
	mustWrite(t, filepath.Join(dir, base+".srt"), []byte("1")) // bare sidecar, no lang tag

	langs, err := ListSidecarLanguages(video)
	if err != nil {
		t.Fatal(err)
	}
	have := map[string]bool{}
	for _, l := range langs {
		have[canonicalLang(l)] = true
	}
	if !have["en"] {
		t.Fatalf("expected en from English/SDH sidecars, got %v", langs)
	}
	if !have["es"] {
		t.Fatalf("expected es from Latin American.spa, got %v", langs)
	}
}

func mustWrite(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := WriteSidecar(path, data); err != nil {
		t.Fatal(err)
	}
}

func TestSidecarsAllLanguagesAndEdgeCases(t *testing.T) {
	// All ISO-639-1 mappings in mapToISO6391
	langCases := map[string]string{
		"en": "en", "eng": "en", "english": "en",
		"es": "es", "spa": "es", "spanish": "es", "castilian": "es",
		"fr": "fr", "fra": "fr", "fre": "fr", "french": "fr",
		"de": "de", "deu": "de", "ger": "de", "german": "de",
		"it": "it", "ita": "it", "italian": "it",
		"pt": "pt", "por": "pt", "portuguese": "pt",
		"ru": "ru", "rus": "ru", "russian": "ru",
		"ja": "ja", "jpn": "ja", "japanese": "ja",
		"zh": "zh", "zho": "zh", "chi": "zh", "chinese": "zh", "cmn": "zh", "mandarin": "zh",
		"ko": "ko", "kor": "ko", "korean": "ko",
		"nl": "nl", "nld": "nl", "dut": "nl", "dutch": "nl",
		"sv": "sv", "swe": "sv", "swedish": "sv",
		"no": "no", "nor": "no", "nob": "no", "nno": "no", "norwegian": "no",
		"da": "da", "dan": "da", "danish": "da",
		"fi": "fi", "fin": "fi", "finnish": "fi",
		"pl": "pl", "pol": "pl", "polish": "pl",
		"cs": "cs", "ces": "cs", "cze": "cs", "czech": "cs",
		"hu": "hu", "hun": "hu", "hungarian": "hu",
		"ro": "ro", "ron": "ro", "rum": "ro", "romanian": "ro",
		"tr": "tr", "tur": "tr", "turkish": "tr",
		"ar": "ar", "ara": "ar", "arabic": "ar",
		"he": "he", "heb": "he", "hebrew": "he",
		"hi": "hi", "hin": "hi", "hindi": "hi",
		"th": "th", "tha": "th", "thai": "th",
		"vi": "vi", "vie": "vi", "vietnamese": "vi",
		"uk": "uk", "ukr": "uk", "ukrainian": "uk",
		"el": "el", "ell": "el", "gre": "el", "greek": "el",
		"bg": "bg", "bul": "bg", "bulgarian": "bg",
		"hr": "hr", "hrv": "hr", "croatian": "hr",
		"sr": "sr", "srp": "sr", "serbian": "sr",
		"sk": "sk", "slk": "sk", "slo": "sk", "slovak": "sk",
		"sl": "sl", "slv": "sl", "slovenian": "sl",
		"id": "id", "ind": "id", "indonesian": "id",
		"ms": "ms", "msa": "ms", "may": "ms", "malay": "ms",
		"fa": "fa", "fas": "fa", "per": "fa", "persian": "fa", "farsi": "fa",
		"nb": "nb",
		"zz": "",
	}
	for in, want := range langCases {
		if got := mapToISO6391(in); got != want {
			t.Errorf("mapToISO6391(%q) = %q, want %q", in, got, want)
		}
	}

	// canonicalLang unknown hyphenated & non-hyphenated fallbacks
	if got := canonicalLang("xx-YY"); got != "xx" {
		t.Fatalf("canonicalLang(xx-YY) = %q, want xx", got)
	}
	if got := canonicalLang("xyz"); got != "xyz" {
		t.Fatalf("canonicalLang(xyz) = %q, want xyz", got)
	}

	// ListSidecarLanguages: nonexistent dir -> error
	if _, err := ListSidecarLanguages(filepath.Join(t.TempDir(), "missing", "video.mkv")); err == nil {
		t.Fatal("expected error for missing directory")
	}

	// ListSidecarLanguages: skips subdirs, unrelated files, handles .ass/.ssa/.vtt/.sub
	dir := t.TempDir()
	video := filepath.Join(dir, "Movie.mkv")
	mustWrite(t, video, []byte("v"))
	if err := os.Mkdir(filepath.Join(dir, "Movie.en.srt"), 0o755); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(dir, "Other.fr.srt"), []byte("1"))
	mustWrite(t, filepath.Join(dir, "Movie.de.ass"), []byte("1"))
	mustWrite(t, filepath.Join(dir, "Movie.ja.vtt"), []byte("1"))
	mustWrite(t, filepath.Join(dir, "Movie.ko.ssa"), []byte("1"))
	mustWrite(t, filepath.Join(dir, "Movie.it.sub"), []byte("1"))
	langs, err := ListSidecarLanguages(video)
	if err != nil {
		t.Fatal(err)
	}
	if len(langs) != 4 {
		t.Fatalf("expected 4 sidecar langs, got %v", langs)
	}

	// WriteSidecar error when parent is an existing regular file
	blocker := filepath.Join(dir, "not-a-dir")
	mustWrite(t, blocker, []byte("x"))
	if err := WriteSidecar(filepath.Join(blocker, "sub.en.srt"), []byte("1")); err == nil {
		t.Fatal("expected WriteSidecar error when parent is a file")
	}
}
