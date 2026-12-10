package mediacover

import (
	"errors"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestEnsureAndValidateRemainingBranches(t *testing.T) {
	allowPrivateCoverHosts = true
	t.Cleanup(func() { allowPrivateCoverHosts = false })

	root := t.TempDir()
	store := NewStore(root, nil)
	poster := makePosterRGBA(180, 270, color.RGBA{G: 80, B: 160, A: 255})

	if _, err := store.Ensure("tv", "bad-scheme", 1, "ftp://example.com/poster.jpg", 0); err == nil {
		t.Fatal("expected unsupported scheme from Ensure")
	}

	store.Client = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("network down")
	})}
	if _, err := store.Ensure("tv", "net-down", 2, "http://example.com/poster.jpg", 0); err == nil {
		t.Fatal("expected client error")
	}

	store.Client = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(errReader{}),
			Header:     make(http.Header),
			Request:    r,
		}, nil
	})}
	if _, err := store.Ensure("tv", "read-fail", 3, "http://example.com/poster.jpg", 0); err == nil {
		t.Fatal("expected body read error")
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if err := png.Encode(w, poster); err != nil {
			t.Errorf("encode png: %v", err)
		}
	}))
	defer srv.Close()
	store.Client = srv.Client()

	blockKey := "mkdir-block"
	blockParent := filepath.Dir(store.Path("tv", blockKey))
	if err := os.MkdirAll(filepath.Dir(blockParent), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(blockParent, []byte("not-a-dir"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Ensure("tv", blockKey, 4, srv.URL+"/poster.png", 0); err == nil {
		t.Fatal("expected mkdir failure")
	}

	writeKey := "write-block"
	writeDest := store.Path("tv", writeKey)
	if err := os.MkdirAll(writeDest+".tmp", 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Ensure("tv", writeKey, 5, srv.URL+"/poster.png", 0); err == nil {
		t.Fatal("expected write failure")
	}

	renameKey := "rename-block"
	renameDest := store.Path("tv", renameKey)
	if err := os.MkdirAll(renameDest, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Ensure("tv", renameKey, 6, srv.URL+"/poster.png", 0); err == nil {
		t.Fatal("expected rename failure")
	}

	reencodeKey := "reencode-fail"
	reencodeDest := store.Path("tv", reencodeKey)
	writePNGFile(t, reencodeDest, poster)
	if err := os.MkdirAll(reencodeDest+".tmp", 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Ensure("tv", reencodeKey, 7, "", 0); err == nil {
		t.Fatal("expected in-place reencode failure")
	}
	if _, err := os.Stat(reencodeDest); !os.IsNotExist(err) {
		t.Fatal("failed reencode should remove the source poster")
	}

	legacyKey := "legacy-reencode-fail"
	legacyDest := store.Path("tv", legacyKey)
	legacyPath := store.Path("tv", "44")
	writePNGFile(t, legacyPath, poster)
	if err := os.MkdirAll(filepath.Dir(legacyDest), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(legacyDest+".tmp", 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Ensure("tv", legacyKey, 44, "", 44); err == nil {
		t.Fatal("expected legacy reencode failure")
	}
	if _, err := os.Stat(legacyPath); !os.IsNotExist(err) {
		t.Fatal("failed legacy reencode should remove the legacy poster")
	}

	openKey := "open-reencode-fail"
	openDest := store.Path("tv", openKey)
	writePNGFile(t, openDest, poster)
	if err := os.MkdirAll(openDest+".tmp", 0o755); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Open("tv", openKey); !os.IsNotExist(err) {
		t.Fatalf("expected Open to drop an unreencodable poster, got %v", err)
	}
}

func TestValidateURLUnknownHostAndUnreadablePoster(t *testing.T) {
	store := NewStore(t.TempDir(), nil)
	if err := store.validateURL("http://replacearr-coverage-does-not-exist.example/poster.jpg"); err != nil {
		t.Fatalf("unresolvable public host should be allowed: %v", err)
	}
	if isBlockedIP(nil) {
		t.Fatal("nil ip")
	}

	if os.Geteuid() == 0 {
		return
	}
	poster := makePosterRGBA(120, 180, color.RGBA{R: 10, G: 20, B: 30, A: 255})
	webpPath := filepath.Join(t.TempDir(), "poster.webp")
	// Produce a real WebP by reencoding a PNG through the store.
	src := filepath.Join(t.TempDir(), "src.png")
	writePNGFile(t, src, poster)
	if err := store.reencodeFileToWebP(src, webpPath, "tv"); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(webpPath, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(webpPath, 0o644) })
	if store.validWebPPoster(webpPath, "tv") {
		t.Fatal("unreadable webp should fail validation")
	}

	pngPath := filepath.Join(t.TempDir(), "poster.png")
	writePNGFile(t, pngPath, poster)
	if err := os.Chmod(pngPath, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(pngPath, 0o644) })
	if store.validPosterFile(pngPath, "tv") {
		t.Fatal("unreadable poster should fail validation")
	}
}

type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, errors.New("read failed") }
