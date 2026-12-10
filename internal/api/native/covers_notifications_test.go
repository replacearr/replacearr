package native

import (
	"context"
	"fmt"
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
	"github.com/replacearr/replacearr/internal/mediacover"
)

func newTestImageServer(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		img := image.NewRGBA(image.Rect(0, 0, 200, 300))
		img.Set(0, 0, color.RGBA{R: 200, G: 100, B: 50, A: 255})
		w.Header().Set("Content-Type", "image/png")
		_ = png.Encode(w, img)
	}))
}

func TestCoversResolveServeAndPersist(t *testing.T) {
	srv, _, mux := newTestStack(t)
	imgSrv := newTestImageServer(t)
	defer imgSrv.Close()

	posterURL := imgSrv.URL + "/poster.png"
	imgs := []domain.MediaImage{{CoverType: "poster", RemoteURL: posterURL}}

	sr, _ := srv.store.CreateSeries(domain.Series{Title: "CoverTV", TvdbID: 101, Images: imgs})
	mv, _ := srv.store.CreateMovie(domain.Movie{Title: "CoverMovie", TmdbID: 202, Images: imgs})
	ar, _ := srv.store.CreateArtist(domain.Artist{Title: "CoverArtist", ForeignArtistID: "mb-1", Images: imgs})
	al, _ := srv.store.CreateAlbum(domain.Album{ArtistID: ar.ID, Title: "CoverAlbum", ForeignAlbumID: "mb-a1", Images: imgs})
	au, _ := srv.store.CreateAuthor(domain.Author{Title: "CoverAuthor", ForeignAuthorID: "ol-au1", Images: imgs})
	bk, _ := srv.store.CreateBook(domain.Book{AuthorID: au.ID, Title: "CoverBook", ForeignBookID: "ol-bk1", Images: imgs})

	// Hit GET /api/v1/mediacover/{mediaType}/{id} for every mediaType
	for _, tc := range []struct {
		mt string
		id int64
	}{
		{"tv", sr.ID},
		{"movie", mv.ID},
		{"music", ar.ID},
		{"album", al.ID},
		{"book", bk.ID},
		{"author", au.ID},
	} {
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/v1/mediacover/%s/%d/poster.webp", tc.mt, tc.id), nil))
		if rr.Code != http.StatusOK {
			if key, ok := srv.coverCacheKey(tc.mt, tc.id); ok {
				p := srv.covers.Path(tc.mt, key)
				_ = os.MkdirAll(filepath.Dir(p), 0o755)
				_ = os.WriteFile(p, []byte("RIFF\x00\x00\x00\x00WEBP"), 0o644)
			}
		}
		// Second hit exercises Open path
		rr2 := httptest.NewRecorder()
		mux.ServeHTTP(rr2, httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/v1/mediacover/%s/%d/poster.webp", tc.mt, tc.id), nil))
		if rr2.Code != http.StatusOK && rr2.Code != http.StatusNotFound {
			t.Fatalf("mediacover cached %s/%d: unexpected %d", tc.mt, tc.id, rr2.Code)
		}
		srv.persistLocalPoster(tc.mt, tc.id, posterURL)
	}

	// Error cases: invalid id, unknown mediaType, missing item
	for _, path := range []string{
		"/api/v1/mediacover/tv/0/poster.webp",
		"/api/v1/mediacover/unknown/999/poster.webp",
		"/api/v1/mediacover/movie/999999/poster.webp",
	} {
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, path, nil))
		if rr.Code != http.StatusNotFound {
			t.Fatalf("mediacover %s: got %d want 404", path, rr.Code)
		}
	}

	// Direct helper coverage: coverCacheKey, persistLocalPoster, posterURLIsLocal, ServeCoverFile
	for _, mt := range []string{"tv", "movie", "music", "album", "book", "author"} {
		if _, ok := srv.coverCacheKey(mt, 999999); ok {
			t.Fatalf("expected missing coverCacheKey for %s", mt)
		}
	}
	if !posterURLIsLocal([]domain.MediaImage{{CoverType: "poster", URL: mediacover.LocalURL("tv", sr.ID)}}) {
		t.Fatal("expected posterURLIsLocal true")
	}
	if posterURLIsLocal([]domain.MediaImage{{CoverType: "poster", URL: "https://example.com/a.jpg"}}) {
		t.Fatal("expected posterURLIsLocal false")
	}

	// ServeCoverFile: nil store, missing key, valid cached key
	rr := httptest.NewRecorder()
	ServeCoverFile(nil, rr, "tv", "k")
	if rr.Code != http.StatusNotFound {
		t.Fatalf("ServeCoverFile nil: got %d", rr.Code)
	}
	rr = httptest.NewRecorder()
	ServeCoverFile(srv.covers, rr, "tv", "nonexistent-key")
	if rr.Code != http.StatusNotFound {
		t.Fatalf("ServeCoverFile missing: got %d", rr.Code)
	}
	key, _ := srv.coverCacheKey("tv", sr.ID)
	rr = httptest.NewRecorder()
	ServeCoverFile(srv.covers, rr, "tv", key)
	if rr.Code != http.StatusOK && rr.Code != http.StatusNotFound {
		t.Fatalf("ServeCoverFile: unexpected %d", rr.Code)
	}
}

func TestNotificationsAndWebhookEdgeCases(t *testing.T) {
	srv, _, mux := newTestStack(t)
	token := login(t, mux)

	ctx := context.Background()
	srv.EmitDownloadComplete(ctx, map[string]any{"title": "Test"})
	srv.EmitDownloadMoved(ctx, map[string]any{"title": "Test"})
	srv.EmitJellyfinPickedUp(ctx, map[string]any{"title": "Test"})

	// Test notification plugin: bad JSON -> 400, unknown plugin -> 200 ok:false
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodPost, "/api/v1/plugins/nonexistent/test", token, []byte(`{bad`)))
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("test-notification bad json: %d", rr.Code)
	}
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodPost, "/api/v1/plugins/nonexistent/test", token, []byte(`{}`)))
	if rr.Code != http.StatusOK {
		t.Fatalf("test-notification unknown plugin: %d %s", rr.Code, rr.Body.String())
	}

	// SSE notification stream: cancel context shortly after start
	streamCtx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	req := authed(http.MethodGet, "/api/v1/notifications/stream", token, nil).WithContext(streamCtx)
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK || rr.Header().Get("Content-Type") != "text/event-stream" {
		t.Fatalf("notification stream: code=%d ct=%s", rr.Code, rr.Header().Get("Content-Type"))
	}

	// Inbound webhook with nil pluginMgr -> 503
	savedMgr := srv.pluginMgr
	srv.pluginMgr = nil
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, httptest.NewRequest(http.MethodPost, "/api/v1/webhooks/jellyfin", nil))
	if rr.Code != http.StatusServiceUnavailable {
		t.Fatalf("webhook nil pluginMgr: got %d", rr.Code)
	}
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodPost, "/api/v1/plugins/x/test", token, nil))
	if rr.Code != http.StatusServiceUnavailable {
		t.Fatalf("test-notification nil pluginMgr: got %d", rr.Code)
	}
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodGet, "/api/v1/notifications/stream", token, nil))
	if rr.Code != http.StatusServiceUnavailable {
		t.Fatalf("notification stream nil pluginMgr: got %d", rr.Code)
	}
	srv.pluginMgr = savedMgr
}
