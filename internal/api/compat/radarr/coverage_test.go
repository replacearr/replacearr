package radarr

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/replacearr/replacearr/internal/domain"
	"github.com/replacearr/replacearr/internal/mediacover"
	"github.com/replacearr/replacearr/internal/metadata"
)

func newMockRadarrMetadataServer(t *testing.T, failAll bool) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if failAll {
			http.Error(w, "upstream down", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/search":
			_, _ = w.Write([]byte(`[
				{
					"TmdbId": 693134,
					"ImdbId": "tt15239678",
					"Title": "Dune: Part Two",
					"Overview": "Paul Atreides unites with Chani.",
					"Year": 2024,
					"Runtime": 166,
					"Studio": "Legendary",
					"Status": "released",
					"Images": [{"CoverType": "Poster", "Url": "https://example.com/dune2.jpg"}]
				}
			]`))
		case "/movie/693134":
			_, _ = w.Write([]byte(`{
				"TmdbId": 693134,
				"ImdbId": "tt15239678",
				"Title": "Dune: Part Two",
				"Overview": "Paul Atreides unites with Chani.",
				"Year": 2024,
				"Status": "released",
				"Images": [{"CoverType": "Poster", "Url": "https://example.com/dune2.jpg"}]
			}`))
		case "/movie/imdb/tt15239678":
			_, _ = w.Write([]byte(`[
				{
					"TmdbId": 693134,
					"ImdbId": "tt15239678",
					"Title": "Dune: Part Two",
					"Year": 2024
				}
			]`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestNormalizeRadarrPath(t *testing.T) {
	cases := map[string]string{
		"":                    "/",
		"/":                   "/",
		"/radarr":             "/api",
		"/radarr/":            "/api",
		"/radarr/api":         "/api",
		"/radarr/api/v3":      "/",
		"/radarr/api/v3/":     "/",
		"/v3/movie":           "/movie",
		"/radarr/api/v3/tags": "/tags",
	}
	for in, want := range cases {
		if got := normalizeRadarrPath(in); got != want {
			t.Errorf("normalizeRadarrPath(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRadarrLookupCreateCalendarAndDelete(t *testing.T) {
	h, store := newTestHandler(t)
	metaSrv := newMockRadarrMetadataServer(t, false)
	h.SetMetadata(metadata.New(metadata.WithRadarrBase(metaSrv.URL), metadata.WithHTTPClient(metaSrv.Client())))

	// Movie lookup: empty term, free text, tmdb, imdb
	rr := doReq(h, http.MethodGet, "/radarr/api/v3/movie/lookup?term=", "")
	if rr.Code != http.StatusOK || rr.Body.String() != "[]\n" {
		t.Fatalf("empty lookup: %d %q", rr.Code, rr.Body.String())
	}
	rr = doReq(h, http.MethodGet, "/radarr/api/v3/movie/lookup?term=Dune", "")
	if rr.Code != http.StatusOK {
		t.Fatalf("lookup Dune: %d %s", rr.Code, rr.Body.String())
	}
	rr = doReq(h, http.MethodGet, "/radarr/api/v3/movie/lookup/tmdb?tmdbId=0", "")
	if rr.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for tmdbId=0, got %d", rr.Code)
	}
	rr = doReq(h, http.MethodGet, "/radarr/api/v3/movie/lookup/tmdb?tmdbId=693134", "")
	if rr.Code != http.StatusOK {
		t.Fatalf("lookup tmdb 693134: %d %s", rr.Code, rr.Body.String())
	}
	rr = doReq(h, http.MethodGet, "/radarr/api/v3/movie/lookup/imdb?imdbId=", "")
	if rr.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for empty imdbId, got %d", rr.Code)
	}
	rr = doReq(h, http.MethodGet, "/radarr/api/v3/movie/lookup/imdb?imdbId=tt15239678", "")
	if rr.Code != http.StatusOK {
		t.Fatalf("lookup imdb tt15239678: %d %s", rr.Code, rr.Body.String())
	}

	// Create movie without title -> hydrates from metadata
	rr = doReq(h, http.MethodPost, "/radarr/api/v3/movie", `{"tmdbId":693134,"qualityProfileId":1,"rootFolderPath":"/data/Movies"}`)
	if rr.Code != http.StatusCreated {
		t.Fatalf("create hydrated movie: %d %s", rr.Code, rr.Body.String())
	}
	var created domain.Movie
	_ = json.Unmarshal(rr.Body.Bytes(), &created)
	if created.Title != "Dune: Part Two" || created.Year != 2024 || created.ImdbID != "tt15239678" {
		t.Fatalf("expected hydrated movie, got %+v", created)
	}

	// List movies filtered by tmdbId
	rr = doReq(h, http.MethodGet, "/radarr/api/v3/movie?tmdbId=693134", "")
	if rr.Code != http.StatusOK {
		t.Fatalf("list movies by tmdbId: %d", rr.Code)
	}
	var filtered []domain.Movie
	_ = json.Unmarshal(rr.Body.Bytes(), &filtered)
	if len(filtered) != 1 || filtered[0].ID != created.ID {
		t.Fatalf("unexpected filtered movies: %+v", filtered)
	}

	// Update movie via PUT /movie (body-based)
	rr = doReq(h, http.MethodPut, "/radarr/api/v3/movie", fmt.Sprintf(`{"id":%d,"title":"Dune: Part Two (Updated)","tmdbId":693134,"monitored":true}`, created.ID))
	if rr.Code != http.StatusOK {
		t.Fatalf("PUT /movie body update: %d %s", rr.Code, rr.Body.String())
	}
	if rr = doReq(h, http.MethodPut, "/radarr/api/v3/movie", `{bad`); rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on bad json PUT /movie, got %d", rr.Code)
	}

	// Calendar filtering across DigitalRelease, PhysicalRelease, InCinemas, date-only, out-of-range, and empty
	_, _ = store.CreateMovie(domain.Movie{Title: "Before", TmdbID: 1001, DigitalRelease: "2024-01-01T00:00:00Z"})
	_, _ = store.CreateMovie(domain.Movie{Title: "InsideDigital", TmdbID: 1002, DigitalRelease: "2024-03-10T00:00:00Z"})
	_, _ = store.CreateMovie(domain.Movie{Title: "InsidePhysical", TmdbID: 1003, PhysicalRelease: "2024-03-15"})
	_, _ = store.CreateMovie(domain.Movie{Title: "InsideCinemas", TmdbID: 1004, InCinemas: "2024-03-20"})
	_, _ = store.CreateMovie(domain.Movie{Title: "After", TmdbID: 1005, DigitalRelease: "2024-05-01T00:00:00Z"})
	_, _ = store.CreateMovie(domain.Movie{Title: "NoDate", TmdbID: 1006})

	rr = doReq(h, http.MethodGet, "/radarr/api/v3/calendar?start=2024-03-01T00:00:00Z&end=2024-03-31T23:59:59Z", "")
	if rr.Code != http.StatusOK {
		t.Fatalf("calendar window: %d %s", rr.Code, rr.Body.String())
	}
	var calMovies []domain.Movie
	_ = json.Unmarshal(rr.Body.Bytes(), &calMovies)
	if len(calMovies) != 3 {
		t.Fatalf("expected 3 movies in March calendar window, got %d: %+v", len(calMovies), calMovies)
	}

	// Delete movie with addImportExclusion=true and deleteFiles=true
	rr = doReq(h, http.MethodDelete, fmt.Sprintf("/radarr/api/v3/movie/%d?addImportExclusion=true&deleteFiles=true", created.ID), "")
	if rr.Code != http.StatusOK {
		t.Fatalf("delete movie with exclusion & files: %d %s", rr.Code, rr.Body.String())
	}
	if rr = doReq(h, http.MethodDelete, fmt.Sprintf("/radarr/api/v3/movie/%d", created.ID), ""); rr.Code != http.StatusNotFound {
		t.Fatalf("expected 404 deleting missing movie, got %d", rr.Code)
	}

	// Failing metadata upstream: lookup returns 502 / 404; create without title falls back to "Movie <tmdbId>"
	failSrv := newMockRadarrMetadataServer(t, true)
	h.SetMetadata(metadata.New(metadata.WithRadarrBase(failSrv.URL), metadata.WithHTTPClient(failSrv.Client())))
	if rr = doReq(h, http.MethodGet, "/radarr/api/v3/movie/lookup?term=Dune", ""); rr.Code != http.StatusBadGateway {
		t.Fatalf("expected 502 on failed lookup, got %d", rr.Code)
	}
	if rr = doReq(h, http.MethodGet, "/radarr/api/v3/movie/lookup/tmdb?tmdbId=693134", ""); rr.Code != http.StatusNotFound {
		t.Fatalf("expected 404 on failed tmdb lookup, got %d", rr.Code)
	}
	if rr = doReq(h, http.MethodGet, "/radarr/api/v3/movie/lookup/imdb?imdbId=tt15239678", ""); rr.Code != http.StatusNotFound {
		t.Fatalf("expected 404 on failed imdb lookup, got %d", rr.Code)
	}
	rr = doReq(h, http.MethodPost, "/radarr/api/v3/movie", `{"tmdbId":888888,"qualityProfileId":1,"rootFolderPath":"/data/Movies"}`)
	if rr.Code != http.StatusCreated {
		t.Fatalf("create fallback movie: %d %s", rr.Code, rr.Body.String())
	}
	var fallbackMv domain.Movie
	_ = json.Unmarshal(rr.Body.Bytes(), &fallbackMv)
	if fallbackMv.Title != "Movie 888888" {
		t.Fatalf("expected fallback title 'Movie 888888', got %q", fallbackMv.Title)
	}
}

func TestRadarrGrabReleaseCommandsIndexersAndErrors(t *testing.T) {
	h, store := newTestHandler(t)

	// Enable a download client so release grab succeeds
	_, err := store.CreateDownloadClient(domain.DownloadClient{
		Name:           "qBit",
		Implementation: "qBittorrent",
		Protocol:       "torrent",
		Enable:         true,
	})
	if err != nil {
		t.Fatalf("create download client: %v", err)
	}

	if rr := doReq(h, http.MethodPost, "/radarr/api/v3/release", `{bad`); rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on bad grab json, got %d", rr.Code)
	}
	rr := doReq(h, http.MethodPost, "/radarr/api/v3/release", `{"guid":"radarr-guid-fallback","size":55555}`)
	if rr.Code != http.StatusCreated {
		t.Fatalf("grab with guid fallback: %d %s", rr.Code, rr.Body.String())
	}
	rr = doReq(h, http.MethodPost, "/radarr/api/v3/release", `{}`)
	if rr.Code != http.StatusCreated {
		t.Fatalf("grab with default title: %d %s", rr.Code, rr.Body.String())
	}

	// Search releases with nil searchFn -> DefaultSearchReleases + default term
	hNoSearch := NewHandler(store, h.cfg, nil)
	rr = doReq(hNoSearch, http.MethodGet, "/radarr/api/v3/release", "")
	if rr.Code != http.StatusOK || rr.Body.String() != "[]\n" {
		t.Fatalf("default search releases: %d %q", rr.Code, rr.Body.String())
	}

	// Commands
	rr = doReq(h, http.MethodPost, "/radarr/api/v3/command", `{"commandName":"RenameMovie"}`)
	if rr.Code != http.StatusCreated {
		t.Fatalf("post command with commandName: %d", rr.Code)
	}
	rr = doReq(h, http.MethodPost, "/radarr/api/v3/command", `{bad`)
	if rr.Code != http.StatusCreated {
		t.Fatalf("post command with bad json should default: %d", rr.Code)
	}
	if rr = doReq(h, http.MethodGet, "/radarr/api/v3/command/9999", ""); rr.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for missing command, got %d", rr.Code)
	}
	if rr = doReq(h, http.MethodGet, "/radarr/api/v3/command/abc", ""); rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid command id, got %d", rr.Code)
	}

	// Indexer create with apiKey field + update + 404 + 405
	rr = doReq(h, http.MethodPost, "/radarr/api/v3/indexer", `{"name":"Idx2","implementation":"Torznab","protocol":"torrent","fields":[{"name":"baseUrl","value":"http://127.0.0.1:9117"},{"name":"apiKey","value":"secret-key"}]}`)
	if rr.Code != http.StatusCreated {
		t.Fatalf("create idx2: %d %s", rr.Code, rr.Body.String())
	}
	var idx domain.Indexer
	_ = json.Unmarshal(rr.Body.Bytes(), &idx)
	if idx.APIKey != "secret-key" || idx.BaseURL != "http://127.0.0.1:9117" {
		t.Fatalf("expected fields populated, got %+v", idx)
	}
	rr = doReq(h, http.MethodPut, fmt.Sprintf("/radarr/api/v3/indexer/%d", idx.ID), `{"name":"Idx2-Updated","implementation":"Torznab","protocol":"torrent"}`)
	if rr.Code != http.StatusOK {
		t.Fatalf("update indexer: %d %s", rr.Code, rr.Body.String())
	}
	if rr = doReq(h, http.MethodPut, fmt.Sprintf("/radarr/api/v3/indexer/%d", idx.ID), `{bad`); rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on bad json update indexer, got %d", rr.Code)
	}
	if rr = doReq(h, http.MethodPatch, fmt.Sprintf("/radarr/api/v3/indexer/%d", idx.ID), ""); rr.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 on PATCH indexer, got %d", rr.Code)
	}
	if rr = doReq(h, http.MethodGet, "/radarr/api/v3/indexer/999999", ""); rr.Code != http.StatusNotFound {
		t.Fatalf("expected 404 on missing indexer, got %d", rr.Code)
	}
	if rr = doReq(h, http.MethodGet, "/radarr/api/v3/indexer/bad", ""); rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on bad indexer id, got %d", rr.Code)
	}

	// Queue delete with removeFromClient=true and trailing slash, plus invalid id
	qi, _ := store.CreateQueueItem(domain.QueueItem{MediaType: "movie", Title: "QMovie", DownloadClient: "missing", DownloadID: "dl-1", Status: "queued"})
	if rr = doReq(h, http.MethodDelete, fmt.Sprintf("/radarr/api/v3/queue/%d/extra?removeFromClient=true&deleteData=true", qi.ID), ""); rr.Code != http.StatusOK {
		t.Fatalf("delete queue with removeFromClient: %d %s", rr.Code, rr.Body.String())
	}
	if rr = doReq(h, http.MethodDelete, "/radarr/api/v3/queue/bad", ""); rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on bad queue id, got %d", rr.Code)
	}

	errorChecks := []struct {
		method string
		path   string
		body   string
		want   int
	}{
		{http.MethodPost, "/radarr/api/v3/movie", "{bad", http.StatusBadRequest},
		{http.MethodGet, "/radarr/api/v3/movie/bad", "", http.StatusBadRequest},
		{http.MethodGet, "/radarr/api/v3/movie/999999", "", http.StatusNotFound},
		{http.MethodPut, "/radarr/api/v3/movie/1", "{bad", http.StatusBadRequest},
		{http.MethodPatch, "/radarr/api/v3/movie/1", "", http.StatusMethodNotAllowed},
		{http.MethodPost, "/radarr/api/v3/qualityprofile", "{bad", http.StatusBadRequest},
		{http.MethodGet, "/radarr/api/v3/qualityprofile/999999", "", http.StatusNotFound},
		{http.MethodPost, "/radarr/api/v3/rootfolder", "{bad", http.StatusBadRequest},
		{http.MethodDelete, "/radarr/api/v3/rootfolder/bad", "", http.StatusBadRequest},
		{http.MethodPost, "/radarr/api/v3/tag", "{bad", http.StatusBadRequest},
		{http.MethodDelete, "/radarr/api/v3/tag/bad", "", http.StatusBadRequest},
		{http.MethodPost, "/radarr/api/v3/downloadclient", "{bad", http.StatusBadRequest},
		{http.MethodDelete, "/radarr/api/v3/downloadclient/bad", "", http.StatusBadRequest},
		{http.MethodPost, "/radarr/api/v3/indexer", "{bad", http.StatusBadRequest},
	}
	for _, tc := range errorChecks {
		rr := doReq(h, tc.method, tc.path, tc.body)
		if rr.Code != tc.want {
			t.Errorf("%s %s: got %d, want %d (body=%s)", tc.method, tc.path, rr.Code, tc.want, rr.Body.String())
		}
	}
}

func TestRadarrMediaCover(t *testing.T) {
	h, store := newTestHandler(t)

	if rr := doReq(h, http.MethodGet, "/radarr/MediaCover/1/poster.jpg", ""); rr.Code != http.StatusNotFound {
		t.Fatalf("expected 404 without cover store, got %d", rr.Code)
	}

	covers := mediacover.NewStore(t.TempDir(), nil)
	h.SetCoverStore(covers)

	if rr := doReq(h, http.MethodGet, "/radarr/MediaCover/abc/poster.jpg", ""); rr.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for bad id, got %d", rr.Code)
	}
	if rr := doReq(h, http.MethodGet, "/radarr/MediaCover/999/poster.jpg", ""); rr.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for missing movie, got %d", rr.Code)
	}

	mv, err := store.CreateMovie(domain.Movie{
		Title:  "Cover Movie",
		TmdbID: 54321,
		ImdbID: "tt0054321",
	})
	if err != nil {
		t.Fatalf("create movie: %v", err)
	}

	if rr := doReq(h, http.MethodGet, fmt.Sprintf("/radarr/MediaCover/%d/poster.jpg", mv.ID), ""); rr.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for uncached cover, got %d", rr.Code)
	}

	cacheKey := mediacover.CacheKeyMovie(mv.ImdbID, mv.TmdbID, mv.ID)
	coverPath := covers.Path("movie", cacheKey)
	if err := os.MkdirAll(filepath.Dir(coverPath), 0o755); err != nil {
		t.Fatalf("mkdir cover dir: %v", err)
	}
	img := image.NewRGBA(image.Rect(0, 0, 100, 150))
	for y := 0; y < 150; y++ {
		for x := 0; x < 100; x++ {
			img.Set(x, y, color.RGBA{B: 180, A: 255})
		}
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	if err := os.WriteFile(coverPath, pngBuf.Bytes(), 0o644); err != nil {
		t.Fatalf("write cover: %v", err)
	}

	rr := doReq(h, http.MethodGet, fmt.Sprintf("/radarr/MediaCover/%d/poster.jpg", mv.ID), "")
	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200 serving cached cover, got %d: %s", rr.Code, rr.Body.String())
	}
	if rr.Header().Get("Cache-Control") == "" || rr.Body.Len() == 0 {
		t.Fatalf("unexpected cover response headers=%v len=%d", rr.Header(), rr.Body.Len())
	}
}

func TestRadarrStoreErrorBranches(t *testing.T) {
	h, store := newTestHandler(t)

	if rr := doReq(h, http.MethodPost, "/radarr/api/v3/movie", `{}`); rr.Code != http.StatusBadRequest {
		t.Fatalf("create movie without title: %d %s", rr.Code, rr.Body.String())
	}

	rr := doReq(h, http.MethodPost, "/radarr/api/v3/movie", `{"title":"Outside","path":"/tmp/replacearr-outside-root/Movie","rootFolderPath":"/data/Movies"}`)
	if rr.Code != http.StatusCreated {
		t.Fatalf("create outside movie: %d %s", rr.Code, rr.Body.String())
	}
	var created domain.Movie
	if err := json.Unmarshal(rr.Body.Bytes(), &created); err != nil || created.ID == 0 {
		t.Fatalf("decode outside movie: %v %+v", err, created)
	}
	if rr = doReq(h, http.MethodDelete, fmt.Sprintf("/radarr/api/v3/movie/%d?deleteFiles=true", created.ID), ""); rr.Code != http.StatusInternalServerError {
		t.Fatalf("delete files outside root: %d %s", rr.Code, rr.Body.String())
	}

	if rr = doReq(h, http.MethodPut, "/radarr/api/v3/movie/999999", `{"title":"Missing"}`); rr.Code != http.StatusInternalServerError {
		t.Fatalf("update missing movie: %d %s", rr.Code, rr.Body.String())
	}
	if rr = doReq(h, http.MethodPut, "/radarr/api/v3/movie", `{"id":999999,"title":"Missing"}`); rr.Code != http.StatusInternalServerError {
		t.Fatalf("update missing movie body: %d %s", rr.Code, rr.Body.String())
	}

	if err := store.Close(); err != nil {
		t.Fatalf("close store: %v", err)
	}

	checks := []struct {
		method, path, body string
		want               int
	}{
		{http.MethodGet, "/radarr/api/v3/movie", "", http.StatusInternalServerError},
		{http.MethodPost, "/radarr/api/v3/movie", `{"title":"Closed"}`, http.StatusBadRequest},
		{http.MethodGet, "/radarr/api/v3/movie/1", "", http.StatusInternalServerError},
		{http.MethodPut, "/radarr/api/v3/movie/1", `{"title":"Closed"}`, http.StatusInternalServerError},
		{http.MethodPut, "/radarr/api/v3/movie", `{"id":1,"title":"Closed"}`, http.StatusInternalServerError},
		{http.MethodDelete, "/radarr/api/v3/movie/1", "", http.StatusInternalServerError},
		{http.MethodGet, "/radarr/api/v3/calendar", "", http.StatusInternalServerError},
		{http.MethodGet, "/radarr/api/v3/queue", "", http.StatusInternalServerError},
		{http.MethodDelete, "/radarr/api/v3/queue/1", "", http.StatusInternalServerError},
		{http.MethodGet, "/radarr/api/v3/qualityprofile", "", http.StatusInternalServerError},
		{http.MethodPost, "/radarr/api/v3/qualityprofile", `{"name":"HD"}`, http.StatusBadRequest},
		{http.MethodGet, "/radarr/api/v3/qualityprofile/1", "", http.StatusInternalServerError},
		{http.MethodGet, "/radarr/api/v3/rootfolder", "", http.StatusInternalServerError},
		{http.MethodPost, "/radarr/api/v3/rootfolder", `{"path":"/data/Movies"}`, http.StatusBadRequest},
		{http.MethodDelete, "/radarr/api/v3/rootfolder/1", "", http.StatusInternalServerError},
		{http.MethodGet, "/radarr/api/v3/tag", "", http.StatusInternalServerError},
		{http.MethodPost, "/radarr/api/v3/tag", `{"label":"x"}`, http.StatusBadRequest},
		{http.MethodGet, "/radarr/api/v3/downloadclient", "", http.StatusInternalServerError},
		{http.MethodPost, "/radarr/api/v3/downloadclient", `{"name":"q"}`, http.StatusBadRequest},
		{http.MethodGet, "/radarr/api/v3/indexer", "", http.StatusInternalServerError},
		{http.MethodPost, "/radarr/api/v3/indexer", `{"name":"n"}`, http.StatusBadRequest},
		{http.MethodGet, "/radarr/api/v3/indexer/1", "", http.StatusInternalServerError},
		{http.MethodPut, "/radarr/api/v3/indexer/1", `{"name":"n"}`, http.StatusInternalServerError},
		{http.MethodDelete, "/radarr/api/v3/indexer/1", "", http.StatusInternalServerError},
		{http.MethodGet, "/radarr/api/v3/history", "", http.StatusInternalServerError},
	}
	for _, tc := range checks {
		rr := doReq(h, tc.method, tc.path, tc.body)
		if rr.Code != tc.want {
			t.Errorf("%s %s: got %d, want %d body=%s", tc.method, tc.path, rr.Code, tc.want, rr.Body.String())
		}
	}
}
