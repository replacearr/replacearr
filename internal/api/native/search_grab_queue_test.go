package native

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/replacearr/replacearr/internal/domain"
)

func newMockQBittorrentServer(t *testing.T) (*httptest.Server, string, int) {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/api/v2/auth/login"):
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: "testsid", Path: "/"})
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("Ok."))
		case strings.HasSuffix(r.URL.Path, "/api/v2/torrents/add"):
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("Ok."))
		case strings.HasSuffix(r.URL.Path, "/api/v2/torrents/info"):
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`[{"hash":"deadbeef1234","name":"Test"}]`))
		default:
			w.WriteHeader(http.StatusOK)
		}
	}))
	t.Cleanup(ts.Close)
	u, err := url.Parse(ts.URL)
	if err != nil {
		t.Fatal(err)
	}
	port, _ := strconv.Atoi(u.Port())
	return ts, u.Hostname(), port
}

func TestSearchGrabManualAndQueueHandlers(t *testing.T) {
	srv, _, mux := newTestStack(t)
	token := login(t, mux)

	// Seed library entities for search ID resolution
	sr, _ := srv.store.CreateSeries(domain.Series{Title: "SearchShow", TvdbID: 555111, Monitored: true})
	_ = srv.store.ReplaceEpisodesForSeries(sr.ID, []domain.Episode{{
		SeriesID: sr.ID, SeasonNumber: 1, EpisodeNumber: 1, Title: "Pilot", Monitored: true,
	}})
	ar, _ := srv.store.CreateArtist(domain.Artist{Title: "SearchArtist", Monitored: true})
	al, _ := srv.store.CreateAlbum(domain.Album{ArtistID: ar.ID, Title: "SearchAlbum", Monitored: true})
	au, _ := srv.store.CreateAuthor(domain.Author{Title: "SearchAuthor", Monitored: true})
	bk, _ := srv.store.CreateBook(domain.Book{AuthorID: au.ID, Title: "SearchBook", Monitored: true})
	ed, _ := srv.store.CreateEdition(domain.Edition{BookID: bk.ID, AuthorID: au.ID, Title: "SearchEdition", Format: "ebook"})

	// Search endpoints across media types and ID resolvers (no enabled indexers -> empty list)
	for _, q := range []string{
		"/api/v1/search?q=Inception&type=movie",
		fmt.Sprintf("/api/v1/search?q=SearchShow&type=tv&tvdbId=%d&season=1&ep=1", sr.TvdbID),
		fmt.Sprintf("/api/v1/search?artistId=%d", ar.ID),
		fmt.Sprintf("/api/v1/search?albumId=%d", al.ID),
		fmt.Sprintf("/api/v1/search?authorId=%d", au.ID),
		fmt.Sprintf("/api/v1/search?bookId=%d", bk.ID),
		fmt.Sprintf("/api/v1/search?editionId=%d", ed.ID),
	} {
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, authed(http.MethodGet, q, token, nil))
		if rr.Code != http.StatusOK {
			t.Fatalf("search %s: got %d %s", q, rr.Code, rr.Body.String())
		}
	}

	// Direct SearchReleases wrapper
	if _, err := srv.SearchReleases("Test", "tv", 0, 0, 1, 1); err != nil {
		t.Fatalf("SearchReleases: %v", err)
	}

	// Grab validation: bad JSON, missing downloadUrl, blocklisted release, no enabled client
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodPost, "/api/v1/releases/grab", token, []byte(`{bad`)))
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("grab bad json: %d", rr.Code)
	}
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodPost, "/api/v1/releases/grab", token, []byte(`{"title":"NoURL"}`)))
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("grab missing url: %d", rr.Code)
	}
	_, _ = srv.store.CreateBlocklist(domain.BlocklistItem{SourceTitle: "Blocked.Release.1080p", MediaType: "tv"})
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodPost, "/api/v1/releases/grab", token, []byte(`{"title":"Blocked.Release.1080p","downloadUrl":"magnet:?xt=urn:btih:abc"}`)))
	if rr.Code != http.StatusConflict {
		t.Fatalf("grab blocklisted: got %d %s", rr.Code, rr.Body.String())
	}
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodPost, "/api/v1/releases/grab", token, []byte(`{"title":"Good.Release","downloadUrl":"magnet:?xt=urn:btih:abc"}`)))
	if rr.Code != http.StatusUnprocessableEntity {
		t.Fatalf("grab no download client: got %d", rr.Code)
	}

	// Manual release validation: bad json, missing fields, bad base64, no download client
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodPost, "/api/v1/releases/manual", token, []byte(`{bad`)))
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("manual bad json: %d", rr.Code)
	}
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodPost, "/api/v1/releases/manual", token, []byte(`{"title":"Empty"}`)))
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("manual empty: %d", rr.Code)
	}
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodPost, "/api/v1/releases/manual", token, []byte(`{"title":"BadB64","torrentBase64":"!!!not-base64!!!"}`)))
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("manual bad b64: %d", rr.Code)
	}
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodPost, "/api/v1/releases/manual", token, []byte(`{"title":"NoClient","torrentBase64":"`+base64.StdEncoding.EncodeToString([]byte("d8:announce"))+`"}`)))
	if rr.Code != http.StatusUnprocessableEntity {
		t.Fatalf("manual no client: %d", rr.Code)
	}

	// Add mock qBittorrent client -> grab & manual (magnet + torrentBase64) succeed!
	ts, _, _ := newMockQBittorrentServer(t)
	_, err := srv.store.CreateDownloadClient(domain.DownloadClient{
		Name:           "MockQBit",
		Implementation: "qBittorrent",
		Protocol:       "torrent",
		BaseURL:        ts.URL,
		Enable:         true,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Grab release with editionId (exercises edition lookup + enqueue + queue + history)
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodPost, "/api/v1/releases/grab", token, []byte(fmt.Sprintf(`{"title":"Good.Book","downloadUrl":"magnet:?xt=urn:btih:1111111111111111111111111111111111111111","editionId":%d}`, ed.ID))))
	if rr.Code != http.StatusCreated {
		t.Fatalf("grab ok: got %d %s", rr.Code, rr.Body.String())
	}
	var grabbed domain.QueueItem
	if err := json.Unmarshal(rr.Body.Bytes(), &grabbed); err != nil || grabbed.ID == 0 {
		t.Fatalf("decode grabbed: %v %s", err, rr.Body.String())
	}

	// Manual release via magnetUrl
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodPost, "/api/v1/releases/manual", token, []byte(`{"title":"Manual.Movie","movieId":1,"magnetUrl":"magnet:?xt=urn:btih:2222222222222222222222222222222222222222"}`)))
	if rr.Code != http.StatusCreated {
		t.Fatalf("manual magnet ok: got %d %s", rr.Code, rr.Body.String())
	}

	// Manual release via torrentBase64
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodPost, "/api/v1/releases/manual", token, []byte(`{"title":"Manual.Torrent","torrentBase64":"`+base64.StdEncoding.EncodeToString([]byte("d8:announce1:x"))+`"}`)))
	if rr.Code != http.StatusCreated {
		t.Fatalf("manual torrent ok: got %d %s", rr.Code, rr.Body.String())
	}

	// Queue delete: 404 for missing, 204 for existing
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodDelete, "/api/v1/queue/999999", token, nil))
	if rr.Code != http.StatusNotFound {
		t.Fatalf("delete missing queue: %d", rr.Code)
	}
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodDelete, fmt.Sprintf("/api/v1/queue/%d", grabbed.ID), token, nil))
	if rr.Code != http.StatusNoContent {
		t.Fatalf("delete queue ok: %d %s", rr.Code, rr.Body.String())
	}

	// FlareSolverr solve: bad json, missing url, mock server ok, unreachable host -> 502
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodPost, "/api/v1/flaresolverr/solve", token, []byte(`{bad`)))
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("solve bad json: %d", rr.Code)
	}
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodPost, "/api/v1/flaresolverr/solve", token, []byte(`{"url":""}`)))
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("solve empty url: %d", rr.Code)
	}
	fsSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok","message":"Challenge solved","solution":{"url":"https://example.com","status":200,"response":"<html>ok</html>","cookies":[],"userAgent":"UA"}}`))
	}))
	defer fsSrv.Close()
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodPost, "/api/v1/flaresolverr/solve", token, []byte(fmt.Sprintf(`{"host":%q,"url":"https://example.com"}`, fsSrv.URL))))
	if rr.Code != http.StatusOK {
		t.Fatalf("solve ok: %d %s", rr.Code, rr.Body.String())
	}
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodPost, "/api/v1/flaresolverr/solve", token, []byte(`{"host":"http://127.0.0.1:1","url":"https://example.com"}`)))
	if rr.Code != http.StatusBadGateway {
		t.Fatalf("solve unreachable: %d", rr.Code)
	}
}
