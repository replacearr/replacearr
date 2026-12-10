package mediacover

import (
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/replacearr/replacearr/internal/domain"
)

func TestCacheKeyTV(t *testing.T) {
	if got := CacheKeyTV("tt123", 99, 1); got != "imdb-tt123" {
		t.Fatalf("prefer imdb: %q", got)
	}
	if got := CacheKeyTV("", 99, 1); got != "tvdb-99" {
		t.Fatalf("fallback tvdb: %q", got)
	}
	if got := CacheKeyTV("", 0, 7); got != "7" {
		t.Fatalf("fallback id: %q", got)
	}
}

func TestCacheKeyMovie(t *testing.T) {
	if got := CacheKeyMovie("tt9", 42, 1); got != "imdb-tt9" {
		t.Fatalf("prefer imdb: %q", got)
	}
	if got := CacheKeyMovie("", 42, 1); got != "tmdb-42" {
		t.Fatalf("fallback tmdb: %q", got)
	}
}

func TestCacheKeyAlbum(t *testing.T) {
	if got := CacheKeyAlbum("8dd3704d-201b-4e8e-8481-9681dcde9981", 1); got != "mbid-8dd3704d-201b-4e8e-8481-9681dcde9981" {
		t.Fatalf("prefer mbid: %q", got)
	}
	if got := CacheKeyAlbum("", 7); got != "7" {
		t.Fatalf("fallback id: %q", got)
	}
	if got := normalizeMediaType("album"); got != "album" {
		t.Fatalf("album media type: %q", got)
	}
	if got := normalizeMediaType("music"); got != "music" {
		t.Fatalf("music media type: %q", got)
	}
}

func TestIsPosterAspectAllowsSquare(t *testing.T) {
	if !isPosterAspect(250, 250) {
		t.Fatal("square album cover should pass")
	}
}

func TestIsCoverAspectMusicAllowsLandscapeThumb(t *testing.T) {
	if !isCoverAspect(400, 300, "music") {
		t.Fatal("mild landscape artist thumb should pass for music")
	}
	if isCoverAspect(758, 140, "music") {
		t.Fatal("banner should still fail for music")
	}
	if isCoverAspect(400, 300, "tv") {
		t.Fatal("landscape should fail for tv posters")
	}
}

// Live CAA redirect + square JPEG → WebP. Skips when Cover Art Archive is unreachable.
// Fixture: Ill Ron Hubbard (Kabuto the Python) RG 8dd3704d-201b-4e8e-8481-9681dcde9981.
// Companion manual fixture (not used here): Polyneuroparty pt. 2 (Yakui the Maid)
// release b1d42305-e61c-4607-a8d2-23a27dd17212 — license CC BY-NC-ND 3.0.
func TestEnsureLiveCAAAlbumCover(t *testing.T) {
	if testing.Short() {
		t.Skip("network")
	}
	mbid := "8dd3704d-201b-4e8e-8481-9681dcde9981"
	remote := "https://coverartarchive.org/release-group/" + mbid + "/front-250"
	res, err := http.Get(remote)
	if err != nil {
		t.Skipf("CAA unreachable: %v", err)
	}
	_ = res.Body.Close()
	if res.StatusCode >= 400 {
		t.Skipf("CAA status %d", res.StatusCode)
	}

	root := t.TempDir()
	store := NewStore(root, &http.Client{Timeout: 45 * time.Second})
	key := CacheKeyAlbum(mbid, 1)
	local, err := store.Ensure("album", key, 1, remote, 1)
	if err != nil {
		t.Fatalf("Ensure CAA cover: %v", err)
	}
	if local != "/api/v1/mediacover/album/1/poster.webp" {
		t.Fatalf("local url %q", local)
	}
	if !store.Cached("album", key) {
		t.Fatal("expected cached album cover")
	}
}

func TestPosterRemoteURL(t *testing.T) {
	images := []domain.MediaImage{
		{CoverType: "banner", RemoteURL: "https://example.com/banner.jpg"},
		{CoverType: "poster", RemoteURL: "https://example.com/poster.jpg"},
	}
	if got := PosterRemoteURL(images); got != "https://example.com/poster.jpg" {
		t.Fatalf("got %q", got)
	}
	fallback := []domain.MediaImage{
		{CoverType: "poster", URL: "https://example.com/from-url.jpg"},
	}
	if got := PosterRemoteURL(fallback); got != "https://example.com/from-url.jpg" {
		t.Fatalf("url fallback: %q", got)
	}
}

func TestIsPosterAspect(t *testing.T) {
	if !isPosterAspect(500, 750) {
		t.Fatal("portrait should pass")
	}
	if isPosterAspect(758, 140) {
		t.Fatal("banner should fail")
	}
}

func TestEnsureRejectsBannerAndCachesPoster(t *testing.T) {
	allowPrivateCoverHosts = true
	t.Cleanup(func() { allowPrivateCoverHosts = false })

	root := t.TempDir()
	store := NewStore(root, nil)

	banner := image.NewRGBA(image.Rect(0, 0, 400, 80))
	for y := 0; y < 80; y++ {
		for x := 0; x < 400; x++ {
			banner.Set(x, y, color.RGBA{R: 200, A: 255})
		}
	}
	poster := image.NewRGBA(image.Rect(0, 0, 200, 300))
	for y := 0; y < 300; y++ {
		for x := 0; x < 200; x++ {
			poster.Set(x, y, color.RGBA{G: 200, A: 255})
		}
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/banner.jpg", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_ = writePNG(w, banner)
	})
	mux.HandleFunc("/poster.jpg", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_ = writePNG(w, poster)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	store.Client = srv.Client()

	legacyDir := filepath.Join(root, "media", "covers", "tv", "1")
	_ = os.MkdirAll(legacyDir, 0o755)
	legacy := filepath.Join(legacyDir, "poster.webp")
	lf, err := os.Create(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(lf, banner); err != nil {
		t.Fatal(err)
	}
	_ = lf.Close()

	if _, err := store.Ensure("tv", "imdb-tt1", 1, srv.URL+"/banner.jpg", 1); err == nil {
		t.Fatal("expected banner reject")
	}

	local, err := store.Ensure("tv", "imdb-tt1", 1, srv.URL+"/poster.jpg", 1)
	if err != nil {
		t.Fatal(err)
	}
	if local != "/api/v1/mediacover/tv/1/poster.webp" {
		t.Fatalf("local url %q", local)
	}
	dest := store.Path("tv", "imdb-tt1")
	if !store.validPosterFile(dest, "tv") {
		t.Fatal("expected valid poster on disk")
	}
	f, ct, err := store.Open("tv", "imdb-tt1")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if ct != "image/webp" {
		t.Fatalf("content type %q", ct)
	}
	if _, err := os.Stat(legacy); !os.IsNotExist(err) {
		t.Fatalf("legacy banner should be removed, err=%v", err)
	}
}

func TestSniffImageContentType(t *testing.T) {
	if got := sniffImageContentType([]byte{0xff, 0xd8, 0xff, 0xe0}); got != "image/jpeg" {
		t.Fatalf("jpeg: %q", got)
	}
	pngMagic := []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a}
	if got := sniffImageContentType(pngMagic); got != "image/png" {
		t.Fatalf("png: %q", got)
	}
	webp := append([]byte("RIFF"), make([]byte, 4)...)
	webp = append(webp, []byte("WEBP")...)
	if got := sniffImageContentType(webp); got != "image/webp" {
		t.Fatalf("webp: %q", got)
	}
	if got := sniffImageContentType([]byte("GIF87a....")); got != "image/gif" {
		t.Fatalf("gif87a: %q", got)
	}
	if got := sniffImageContentType([]byte("GIF89a....")); got != "image/gif" {
		t.Fatalf("gif89a: %q", got)
	}
	if got := sniffImageContentType([]byte("unknown")); got != "application/octet-stream" {
		t.Fatalf("default: %q", got)
	}
}

func makePosterRGBA(w, h int, c color.RGBA) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, c)
		}
	}
	return img
}

func writePNGFile(t *testing.T, path string, img image.Image) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}

func TestHelpersAndCacheKeys(t *testing.T) {
	if !IsLocalURL("/api/v1/mediacover/tv/1/poster.webp") {
		t.Fatal("expected IsLocalURL true")
	}
	if !IsLocalURL("  /api/v1/mediacover/movie/2/poster.webp  ") {
		t.Fatal("expected IsLocalURL true with spaces")
	}
	if IsLocalURL("https://example.com/poster.jpg") {
		t.Fatal("expected IsLocalURL false for remote URL")
	}

	if got := CacheKeyTV("", 0, 0); got != "" {
		t.Fatalf("CacheKeyTV empty: %q", got)
	}
	if got := CacheKeyMovie("", 0, 5); got != "5" {
		t.Fatalf("CacheKeyMovie fallback id: %q", got)
	}
	if got := CacheKeyMovie("", 0, 0); got != "" {
		t.Fatalf("CacheKeyMovie empty: %q", got)
	}
	if got := CacheKeyMusic("abc-123", 1); got != "mbid-abc-123" {
		t.Fatalf("CacheKeyMusic mbid: %q", got)
	}
	if got := CacheKeyMusic("", 9); got != "9" {
		t.Fatalf("CacheKeyMusic fallback: %q", got)
	}
	if got := CacheKeyMusic("", 0); got != "" {
		t.Fatalf("CacheKeyMusic empty: %q", got)
	}
	if got := CacheKeyAlbum("", 0); got != "" {
		t.Fatalf("CacheKeyAlbum empty: %q", got)
	}
	if got := CacheKeyBook("OL123W", 1); got != "ol-OL123W" {
		t.Fatalf("CacheKeyBook ol: %q", got)
	}
	if got := CacheKeyBook("", 4); got != "4" {
		t.Fatalf("CacheKeyBook fallback: %q", got)
	}
	if got := CacheKeyBook("", 0); got != "" {
		t.Fatalf("CacheKeyBook empty: %q", got)
	}

	// normalizeMediaType cases
	mtCases := map[string]string{
		"movie":     "movie",
		"movies":    "movie",
		"film":      "movie",
		"music":     "music",
		"artist":    "music",
		"album":     "album",
		"book":      "book",
		"books":     "book",
		"ebook":     "book",
		"audiobook": "book",
		"author":    "author",
		"tv":        "tv",
		"other":     "tv",
	}
	for in, want := range mtCases {
		if got := normalizeMediaType(in); got != want {
			t.Errorf("normalizeMediaType(%q) = %q, want %q", in, got, want)
		}
	}

	// sanitizeKey
	if got := sanitizeKey("   "); got != "" {
		t.Fatalf("sanitizeKey whitespace: %q", got)
	}
	if got := sanitizeKey("a/b:c.d-e_1"); got != "a_b_c_d-e_1" {
		t.Fatalf("sanitizeKey special: %q", got)
	}

	// Path with empty key defaults to "unknown"
	store := NewStore(t.TempDir(), nil)
	if got := store.Path("tv", "  "); filepath.Base(filepath.Dir(got)) != "unknown" {
		t.Fatalf("expected unknown dir for empty key, got %q", got)
	}

	// isCoverAspect with zero/negative dims
	if isCoverAspect(0, 100, "tv") || isCoverAspect(100, 0, "tv") || isCoverAspect(-10, 100, "tv") {
		t.Fatal("expected non-positive dims to fail aspect check")
	}

	// PosterRemoteURL empty / non-http
	if got := PosterRemoteURL([]domain.MediaImage{
		{CoverType: "poster", RemoteURL: "/local/path.jpg", URL: "/another/local.jpg"},
	}); got != "" {
		t.Fatalf("expected empty remote url, got %q", got)
	}
	if got := PosterRemoteURL(nil); got != "" {
		t.Fatalf("expected empty for nil images, got %q", got)
	}
}

func TestSetLocalPoster(t *testing.T) {
	// nil input + empty URLs -> returns empty slice
	out := SetLocalPoster(nil, "", "")
	if len(out) != 0 {
		t.Fatalf("expected empty slice, got %+v", out)
	}

	// nil input + local & remote -> appends poster
	out = SetLocalPoster(nil, "/api/v1/mediacover/tv/1/poster.webp", "https://example.com/p.jpg")
	if len(out) != 1 || out[0].CoverType != "poster" || out[0].URL != "/api/v1/mediacover/tv/1/poster.webp" || out[0].RemoteURL != "https://example.com/p.jpg" {
		t.Fatalf("unexpected appended poster: %+v", out)
	}

	// existing poster with empty RemoteURL gets updated
	existing := []domain.MediaImage{
		{CoverType: "banner", URL: "https://example.com/b.jpg"},
		{CoverType: "POSTER", URL: "https://old.example.com/p.jpg"},
	}
	out = SetLocalPoster(existing, "/api/v1/mediacover/tv/2/poster.webp", "https://example.com/p2.jpg")
	if len(out) != 2 || out[1].CoverType != "poster" || out[1].URL != "/api/v1/mediacover/tv/2/poster.webp" || out[1].RemoteURL != "https://example.com/p2.jpg" {
		t.Fatalf("unexpected updated poster: %+v", out)
	}

	// existing poster with non-empty RemoteURL preserves it
	existing2 := []domain.MediaImage{
		{CoverType: "poster", URL: "https://old", RemoteURL: "https://keep.example.com/p.jpg"},
	}
	out = SetLocalPoster(existing2, "/api/v1/mediacover/tv/3/poster.webp", "https://ignored.example.com/p.jpg")
	if out[0].RemoteURL != "https://keep.example.com/p.jpg" {
		t.Fatalf("expected RemoteURL preserved, got %q", out[0].RemoteURL)
	}
}

func TestEnsureReencodeLegacyAndErrors(t *testing.T) {
	allowPrivateCoverHosts = true
	t.Cleanup(func() { allowPrivateCoverHosts = false })

	root := t.TempDir()
	store := NewStore(root, nil)
	poster := makePosterRGBA(200, 300, color.RGBA{R: 40, G: 120, B: 200, A: 255})
	banner := makePosterRGBA(400, 80, color.RGBA{R: 200, A: 255})

	// Empty cache key
	if _, err := store.Ensure("tv", "  ", 1, "http://example.com/p.jpg", 0); err == nil {
		t.Fatal("expected error for empty cache key")
	}

	// Empty remote URL with nothing cached
	if _, err := store.Ensure("tv", "imdb-empty", 1, "  ", 0); err == nil {
		t.Fatal("expected error for empty remote url")
	}

	// Legacy PNG stored at dest -> re-encoded in-place without fetching
	destPNG := store.Path("tv", "imdb-png-dest")
	writePNGFile(t, destPNG, poster)
	local, err := store.Ensure("tv", "imdb-png-dest", 10, "", 0)
	if err != nil {
		t.Fatalf("expected in-place re-encode to succeed: %v", err)
	}
	if local != "/api/v1/mediacover/tv/10/poster.webp" {
		t.Fatalf("unexpected local url: %q", local)
	}
	if !store.Cached("tv", "imdb-png-dest") {
		t.Fatal("expected Cached true after re-encode")
	}

	// Already cached valid WebP -> returns immediately without remote URL
	local, err = store.Ensure("tv", "imdb-png-dest", 10, "", 0)
	if err != nil || local != "/api/v1/mediacover/tv/10/poster.webp" {
		t.Fatalf("expected cached hit: local=%q err=%v", local, err)
	}

	// Migrate valid WebP from legacyID -> dest
	legacyWebP := store.Path("tv", "20")
	webpBytes, err := os.ReadFile(destPNG)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(legacyWebP), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacyWebP, webpBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	local, err = store.Ensure("tv", "imdb-migrated-webp", 20, "", 20)
	if err != nil || local != "/api/v1/mediacover/tv/20/poster.webp" {
		t.Fatalf("expected legacy webp migration: local=%q err=%v", local, err)
	}
	if !store.Cached("tv", "imdb-migrated-webp") {
		t.Fatal("expected migrated webp cached")
	}

	// Migrate valid PNG from legacyID -> dest (re-encodes to WebP)
	legacyPNG := store.Path("tv", "21")
	writePNGFile(t, legacyPNG, poster)
	local, err = store.Ensure("tv", "imdb-migrated-png", 21, "", 21)
	if err != nil || local != "/api/v1/mediacover/tv/21/poster.webp" {
		t.Fatalf("expected legacy png migration: local=%q err=%v", local, err)
	}
	if !store.Cached("tv", "imdb-migrated-png") {
		t.Fatal("expected migrated png cached as webp")
	}

	// Remote HTTP error cases + direct WebP passthrough
	mux := http.NewServeMux()
	mux.HandleFunc("/404", func(w http.ResponseWriter, _ *http.Request) {
		http.NotFound(w, nil)
	})
	mux.HandleFunc("/bad-image", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("not an image"))
	})
	mux.HandleFunc("/poster.webp", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/webp")
		_, _ = w.Write(webpBytes)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	store.Client = srv.Client()

	if _, err := store.Ensure("movie", "tmdb-404", 30, srv.URL+"/404", 0); err == nil {
		t.Fatal("expected error for 404")
	}
	if _, err := store.Ensure("movie", "tmdb-bad", 31, srv.URL+"/bad-image", 0); err == nil {
		t.Fatal("expected decode error for non-image")
	}
	local, err = store.Ensure("movie", "tmdb-webp", 32, srv.URL+"/poster.webp", 0)
	if err != nil || local != "/api/v1/mediacover/movie/32/poster.webp" {
		t.Fatalf("expected direct webp fetch: local=%q err=%v", local, err)
	}

	// reencodeFileToWebP error cases
	if err := store.reencodeFileToWebP(filepath.Join(root, "missing.png"), destPNG, "tv"); err == nil {
		t.Fatal("expected missing src error")
	}
	badFile := filepath.Join(root, "bad.bin")
	_ = os.WriteFile(badFile, []byte("not-image"), 0o644)
	if err := store.reencodeFileToWebP(badFile, destPNG, "tv"); err == nil {
		t.Fatal("expected decode error")
	}
	bannerFile := filepath.Join(root, "banner.png")
	writePNGFile(t, bannerFile, banner)
	if err := store.reencodeFileToWebP(bannerFile, destPNG, "tv"); err == nil {
		t.Fatal("expected aspect error")
	}
}

func TestOpenMigrationAndValidation(t *testing.T) {
	root := t.TempDir()
	store := NewStore(root, nil)
	poster := makePosterRGBA(200, 300, color.RGBA{B: 180, A: 255})

	// Missing file -> os.ErrNotExist
	if _, _, err := store.Open("tv", "nonexistent"); !os.IsNotExist(err) {
		t.Fatalf("expected ErrNotExist, got %v", err)
	}

	// Legacy PNG at dest -> Open migrates to WebP and serves it
	dest := store.Path("tv", "legacy-open")
	writePNGFile(t, dest, poster)
	f, ct, err := store.Open("tv", "legacy-open")
	if err != nil {
		t.Fatalf("expected Open to migrate legacy PNG: %v", err)
	}
	_ = f.Close()
	if ct != "image/webp" {
		t.Fatalf("expected image/webp after migration, got %q", ct)
	}

	// Corrupt file at dest -> Open removes it and returns os.ErrNotExist
	corrupt := store.Path("tv", "corrupt-open")
	_ = os.MkdirAll(filepath.Dir(corrupt), 0o755)
	_ = os.WriteFile(corrupt, []byte("corrupt-data"), 0o644)
	if _, _, err := store.Open("tv", "corrupt-open"); !os.IsNotExist(err) {
		t.Fatalf("expected ErrNotExist for corrupt file, got %v", err)
	}
	if _, err := os.Stat(corrupt); !os.IsNotExist(err) {
		t.Fatal("expected corrupt file to be deleted")
	}

	// Fake WebP header with corrupt payload fails validWebPPoster
	fakeWebP := filepath.Join(root, "fake.webp")
	_ = os.WriteFile(fakeWebP, []byte("RIFF\x00\x00\x00\x00WEBPcorrupt"), 0o644)
	if store.validWebPPoster(fakeWebP, "tv") {
		t.Fatal("expected fake webp to fail validation")
	}
	// Empty file fails validPosterFile and validWebPPoster
	emptyFile := filepath.Join(root, "empty.webp")
	_ = os.WriteFile(emptyFile, nil, 0o644)
	if store.validWebPPoster(emptyFile, "tv") || store.validPosterFile(emptyFile, "tv") {
		t.Fatal("expected empty file to fail validation")
	}
}

func TestValidateURLAndBlockedChecks(t *testing.T) {
	allowPrivateCoverHosts = false
	store := NewStore(t.TempDir(), nil)

	if err := store.validateURL("://bad-url"); err == nil {
		t.Fatal("expected parse error")
	}
	if err := store.validateURL("ftp://example.com/poster.jpg"); err == nil {
		t.Fatal("expected unsupported scheme error")
	}
	if err := store.validateURL("https:///poster.jpg"); err == nil {
		t.Fatal("expected empty host error")
	}
	if err := store.validateURL("http://127.0.0.1/poster.jpg"); err == nil {
		t.Fatal("expected loopback IP to be blocked")
	}
	if err := store.validateURL("http://10.0.0.1/poster.jpg"); err == nil {
		t.Fatal("expected private IP to be blocked")
	}
	if err := store.validateURL("http://169.254.169.254/latest/meta-data/"); err == nil {
		t.Fatal("expected metadata IP to be blocked")
	}
	if err := store.validateURL("https://8.8.8.8/poster.jpg"); err != nil {
		t.Fatalf("expected public IP to pass: %v", err)
	}
	if err := store.validateURL("http://nonexistent-replacearr-host.local/poster.jpg"); err == nil {
		t.Fatal("expected .local host to be blocked")
	}

	if !isBlockedHost("localhost") || !isBlockedHost("metadata.google.internal") || !isBlockedHost("nas.local") {
		t.Fatal("expected blocked hosts to return true")
	}
	if isBlockedHost("image.tmdb.org") {
		t.Fatal("expected public host to return false")
	}
}

func writePNG(w http.ResponseWriter, img image.Image) error {
	return png.Encode(w, img)
}
