package sonarr

import (
	"bytes"
	"context"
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
	"time"

	"github.com/replacearr/replacearr/internal/domain"
	"github.com/replacearr/replacearr/internal/mediacover"
	"github.com/replacearr/replacearr/internal/metadata"
)

func newMockSkyHookServer(t *testing.T, failAll bool) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if failAll {
			http.Error(w, "upstream down", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/search":
			_, _ = w.Write([]byte(`[
				{
					"tvdbId": 371980,
					"title": "Severance",
					"overview": "Mark leads a team.",
					"slug": "severance",
					"firstAired": "2022-02-18",
					"imdbId": "tt11280740",
					"status": "Continuing",
					"runtime": 49,
					"network": "Apple TV",
					"genres": ["Drama"],
					"images": [{"coverType": "Poster", "url": "https://example.com/poster.jpg"}]
				}
			]`))
		case r.URL.Path == "/shows/eng/371980/official" || r.URL.Path == "/shows/jpn/371980/official":
			_, _ = w.Write([]byte(`{
				"tvdbId": 371980,
				"title": "Severance",
				"overview": "Mark leads a team.",
				"firstAired": "2022-02-18",
				"status": "Continuing",
				"runtime": 50,
				"network": "Apple TV+",
				"imdbId": "tt11280740",
				"images": [{"coverType": "Poster", "url": "https://example.com/poster.jpg"}],
				"alternativeTitles": [{"title": "Severance (2022)"}],
				"seasons": [{"seasonNumber": 1}],
				"episodes": [
					{"tvdbId": 101, "seasonNumber": 1, "episodeNumber": 1, "title": "Good News About Hell", "airDate": "2022-02-18", "airDateUtc": "2022-02-18T12:00:00Z"},
					{"tvdbId": 102, "seasonNumber": 1, "episodeNumber": 2, "title": "Half Loop", "airDate": "2022-02-25", "airDateUtc": "2022-02-25T12:00:00Z"}
				]
			}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestNormalizeSonarrPathAndPreferredLanguage(t *testing.T) {
	cases := map[string]string{
		"":                    "/",
		"/":                   "/",
		"/sonarr":             "/api",
		"/sonarr/":            "/api",
		"/sonarr/api":         "/api",
		"/sonarr/api/v3":      "/",
		"/sonarr/api/v3/":     "/",
		"/v3/series":          "/series",
		"/sonarr/api/v3/tags": "/tags",
	}
	for in, want := range cases {
		if got := normalizeSonarrPath(in); got != want {
			t.Errorf("normalizeSonarrPath(%q) = %q, want %q", in, got, want)
		}
	}

	h, store := newTestHandler(t)
	if got := h.preferredLanguage(); got != "english" {
		t.Fatalf("default preferredLanguage = %q, want english", got)
	}
	cfg, err := store.GetAppConfig()
	if err != nil {
		t.Fatalf("GetAppConfig: %v", err)
	}
	cfg.Metadata.PreferredLanguage = "japanese"
	if _, err := store.SaveAppConfig(cfg); err != nil {
		t.Fatalf("SaveAppConfig: %v", err)
	}
	if got := h.preferredLanguage(); got != "japanese" {
		t.Fatalf("custom preferredLanguage = %q, want japanese", got)
	}
}

func TestSonarrLookupCreateSyncAndCalendar(t *testing.T) {
	h, store := newTestHandler(t)
	sky := newMockSkyHookServer(t, false)
	meta := metadata.New(metadata.WithSkyHookBase(sky.URL), metadata.WithHTTPClient(sky.Client()))
	h.SetMetadata(meta)

	// Empty lookup term -> empty array
	rr := doReq(h, http.MethodGet, "/sonarr/api/v3/series/lookup?term=", "")
	if rr.Code != http.StatusOK || rr.Body.String() != "[]\n" {
		t.Fatalf("empty lookup: %d %q", rr.Code, rr.Body.String())
	}

	// Lookup with mock SkyHook
	rr = doReq(h, http.MethodGet, "/sonarr/api/v3/series/lookup?term=Severance", "")
	if rr.Code != http.StatusOK {
		t.Fatalf("lookup Severance: %d %s", rr.Code, rr.Body.String())
	}
	var looked []domain.Series
	if err := json.Unmarshal(rr.Body.Bytes(), &looked); err != nil || len(looked) != 1 || looked[0].TvdbID != 371980 {
		t.Fatalf("unexpected lookup result: %v %+v", err, looked)
	}

	// Create series without title -> hydrates from SkyHook and syncs episodes
	rr = doReq(h, http.MethodPost, "/sonarr/api/v3/series", `{"tvdbId":371980,"qualityProfileId":1,"rootFolderPath":"/data/TV"}`)
	if rr.Code != http.StatusCreated {
		t.Fatalf("create hydrated series: %d %s", rr.Code, rr.Body.String())
	}
	var created domain.Series
	_ = json.Unmarshal(rr.Body.Bytes(), &created)
	if created.Title != "Severance" || created.Year != 2022 || created.ImdbID != "tt11280740" {
		t.Fatalf("expected hydrated series fields, got %+v", created)
	}

	// List series filtered by tvdbId
	rr = doReq(h, http.MethodGet, "/sonarr/api/v3/series?tvdbId=371980", "")
	if rr.Code != http.StatusOK {
		t.Fatalf("list series by tvdbId: %d", rr.Code)
	}
	var filtered []domain.Series
	_ = json.Unmarshal(rr.Body.Bytes(), &filtered)
	if len(filtered) != 1 || filtered[0].ID != created.ID {
		t.Fatalf("unexpected filtered series: %+v", filtered)
	}

	// Update series via PUT /series (body-based)
	rr = doReq(h, http.MethodPut, "/sonarr/api/v3/series", fmt.Sprintf(`{"id":%d,"title":"Severance Updated","tvdbId":371980,"monitored":true}`, created.ID))
	if rr.Code != http.StatusOK {
		t.Fatalf("PUT /series body update: %d %s", rr.Code, rr.Body.String())
	}
	if rr = doReq(h, http.MethodPut, "/sonarr/api/v3/series", `{bad`); rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on bad json PUT /series, got %d", rr.Code)
	}

	// Episodes were synced; clear them and call /episode?seriesId= to exercise lazy re-sync
	_ = store.ReplaceEpisodesForSeries(created.ID, []domain.Episode{})
	rr = doReq(h, http.MethodGet, fmt.Sprintf("/sonarr/api/v3/episode?seriesId=%d", created.ID), "")
	if rr.Code != http.StatusOK {
		t.Fatalf("lazy episode sync: %d %s", rr.Code, rr.Body.String())
	}
	var eps []domain.Episode
	_ = json.Unmarshal(rr.Body.Bytes(), &eps)
	if len(eps) != 2 {
		t.Fatalf("expected 2 synced episodes, got %d", len(eps))
	}

	// Calendar filtering with start & end (includes ep1, excludes ep2)
	_ = store.ReplaceEpisodesForSeries(created.ID, []domain.Episode{
		{TvdbID: 1, SeasonNumber: 1, EpisodeNumber: 1, Title: "Before", AirDateUtc: time.Date(2022, 1, 1, 0, 0, 0, 0, time.UTC)},
		{TvdbID: 2, SeasonNumber: 1, EpisodeNumber: 2, Title: "Inside", AirDateUtc: time.Date(2022, 2, 18, 12, 0, 0, 0, time.UTC)},
		{TvdbID: 3, SeasonNumber: 1, EpisodeNumber: 3, Title: "After", AirDateUtc: time.Date(2022, 4, 1, 0, 0, 0, 0, time.UTC)},
		{TvdbID: 4, SeasonNumber: 1, EpisodeNumber: 4, Title: "NoDate"},
	})
	rr = doReq(h, http.MethodGet, "/sonarr/api/v3/calendar?start=2022-02-01T00:00:00Z&end=2022-03-01T00:00:00Z", "")
	if rr.Code != http.StatusOK {
		t.Fatalf("calendar window: %d %s", rr.Code, rr.Body.String())
	}
	var calEps []domain.Episode
	_ = json.Unmarshal(rr.Body.Bytes(), &calEps)
	if len(calEps) != 1 || calEps[0].Title != "Inside" {
		t.Fatalf("expected only Inside episode, got %+v", calEps)
	}

	// Delete series with addImportListExclusion=true and deleteFiles=true (exercises recycleBinPath too)
	rr = doReq(h, http.MethodDelete, fmt.Sprintf("/sonarr/api/v3/series/%d?addImportListExclusion=true&deleteFiles=true", created.ID), "")
	if rr.Code != http.StatusOK {
		t.Fatalf("delete series with exclusion & files: %d %s", rr.Code, rr.Body.String())
	}
	// Deleting again returns 404
	if rr = doReq(h, http.MethodDelete, fmt.Sprintf("/sonarr/api/v3/series/%d", created.ID), ""); rr.Code != http.StatusNotFound {
		t.Fatalf("expected 404 deleting missing series, got %d", rr.Code)
	}

	// Failing SkyHook: lookup returns 502; create without title falls back to "Series <tvdbId>"
	failSky := newMockSkyHookServer(t, true)
	h.SetMetadata(metadata.New(metadata.WithSkyHookBase(failSky.URL), metadata.WithHTTPClient(failSky.Client())))
	if rr = doReq(h, http.MethodGet, "/sonarr/api/v3/series/lookup?term=Severance", ""); rr.Code != http.StatusBadGateway {
		t.Fatalf("expected 502 on failed lookup, got %d", rr.Code)
	}
	rr = doReq(h, http.MethodPost, "/sonarr/api/v3/series", `{"tvdbId":999999,"qualityProfileId":1,"rootFolderPath":"/data/TV"}`)
	if rr.Code != http.StatusCreated {
		t.Fatalf("create fallback title series: %d %s", rr.Code, rr.Body.String())
	}
	var fallbackSr domain.Series
	_ = json.Unmarshal(rr.Body.Bytes(), &fallbackSr)
	if fallbackSr.Title != "Series 999999" {
		t.Fatalf("expected fallback title 'Series 999999', got %q", fallbackSr.Title)
	}
}

func TestSonarrGrabReleaseCommandsIndexersAndErrors(t *testing.T) {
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

	// Grab release with guid fallback & full defaults
	if rr := doReq(h, http.MethodPost, "/sonarr/api/v3/release", `{bad`); rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on bad grab json, got %d", rr.Code)
	}
	rr := doReq(h, http.MethodPost, "/sonarr/api/v3/release", `{"guid":"guid-fallback","size":12345}`)
	if rr.Code != http.StatusCreated {
		t.Fatalf("grab with guid fallback: %d %s", rr.Code, rr.Body.String())
	}
	rr = doReq(h, http.MethodPost, "/sonarr/api/v3/release", `{}`)
	if rr.Code != http.StatusCreated {
		t.Fatalf("grab with default title: %d %s", rr.Code, rr.Body.String())
	}

	// Search releases with nil searchFn -> DefaultSearchReleases + ep query fallback
	hNoSearch := NewHandler(store, h.cfg, nil)
	rr = doReq(hNoSearch, http.MethodGet, "/sonarr/api/v3/release?ep=2", "")
	if rr.Code != http.StatusOK || rr.Body.String() != "[]\n" {
		t.Fatalf("default search releases: %d %q", rr.Code, rr.Body.String())
	}

	// Commands: commandName fallback, invalid JSON fallback, missing command 404, invalid id 400
	rr = doReq(h, http.MethodPost, "/sonarr/api/v3/command", `{"commandName":"EpisodeSearch"}`)
	if rr.Code != http.StatusCreated {
		t.Fatalf("post command with commandName: %d", rr.Code)
	}
	rr = doReq(h, http.MethodPost, "/sonarr/api/v3/command", `{bad`)
	if rr.Code != http.StatusCreated {
		t.Fatalf("post command with bad json should default: %d", rr.Code)
	}
	if rr = doReq(h, http.MethodGet, "/sonarr/api/v3/command/9999", ""); rr.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for missing command, got %d", rr.Code)
	}
	if rr = doReq(h, http.MethodGet, "/sonarr/api/v3/command/abc", ""); rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid command id, got %d", rr.Code)
	}

	// Language profile single item
	if rr = doReq(h, http.MethodGet, "/sonarr/api/v3/languageprofile/1", ""); rr.Code != http.StatusOK {
		t.Fatalf("get languageprofile/1: %d", rr.Code)
	}

	// Indexer create with apiKey field + update + 404 + 405
	rr = doReq(h, http.MethodPost, "/sonarr/api/v3/indexer", `{"name":"Idx2","implementation":"Torznab","protocol":"torrent","fields":[{"name":"baseUrl","value":"http://127.0.0.1:9117"},{"name":"apiKey","value":"secret-key"}]}`)
	if rr.Code != http.StatusCreated {
		t.Fatalf("create idx2: %d %s", rr.Code, rr.Body.String())
	}
	var idx domain.Indexer
	_ = json.Unmarshal(rr.Body.Bytes(), &idx)
	if idx.APIKey != "secret-key" || idx.BaseURL != "http://127.0.0.1:9117" {
		t.Fatalf("expected fields populated, got %+v", idx)
	}
	rr = doReq(h, http.MethodPut, fmt.Sprintf("/sonarr/api/v3/indexer/%d", idx.ID), `{"name":"Idx2-Updated","implementation":"Torznab","protocol":"torrent"}`)
	if rr.Code != http.StatusOK {
		t.Fatalf("update indexer: %d %s", rr.Code, rr.Body.String())
	}
	if rr = doReq(h, http.MethodPut, fmt.Sprintf("/sonarr/api/v3/indexer/%d", idx.ID), `{bad`); rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on bad json update indexer, got %d", rr.Code)
	}
	if rr = doReq(h, http.MethodPatch, fmt.Sprintf("/sonarr/api/v3/indexer/%d", idx.ID), ""); rr.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 on PATCH indexer, got %d", rr.Code)
	}
	if rr = doReq(h, http.MethodGet, "/sonarr/api/v3/indexer/999999", ""); rr.Code != http.StatusNotFound {
		t.Fatalf("expected 404 on missing indexer, got %d", rr.Code)
	}
	if rr = doReq(h, http.MethodGet, "/sonarr/api/v3/indexer/bad", ""); rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on bad indexer id, got %d", rr.Code)
	}

	// Queue delete with removeFromClient=true and trailing slash, plus invalid id
	qi, _ := store.CreateQueueItem(domain.QueueItem{MediaType: "tv", Title: "QItem", DownloadClient: "missing", DownloadID: "dl-1", Status: "queued"})
	if rr = doReq(h, http.MethodDelete, fmt.Sprintf("/sonarr/api/v3/queue/%d/extra?removeFromClient=true&deleteData=true", qi.ID), ""); rr.Code != http.StatusOK {
		t.Fatalf("delete queue with removeFromClient: %d %s", rr.Code, rr.Body.String())
	}
	if rr = doReq(h, http.MethodDelete, "/sonarr/api/v3/queue/bad", ""); rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on bad queue id, got %d", rr.Code)
	}

	// Validation & error branches across resources
	errorChecks := []struct {
		method string
		path   string
		body   string
		want   int
	}{
		{http.MethodPost, "/sonarr/api/v3/series", "{bad", http.StatusBadRequest},
		{http.MethodGet, "/sonarr/api/v3/series/bad", "", http.StatusBadRequest},
		{http.MethodGet, "/sonarr/api/v3/series/999999", "", http.StatusNotFound},
		{http.MethodPut, "/sonarr/api/v3/series/1", "{bad", http.StatusBadRequest},
		{http.MethodPatch, "/sonarr/api/v3/series/1", "", http.StatusMethodNotAllowed},
		{http.MethodPost, "/sonarr/api/v3/qualityprofile", "{bad", http.StatusBadRequest},
		{http.MethodGet, "/sonarr/api/v3/qualityprofile/999999", "", http.StatusNotFound},
		{http.MethodPost, "/sonarr/api/v3/rootfolder", "{bad", http.StatusBadRequest},
		{http.MethodDelete, "/sonarr/api/v3/rootfolder/bad", "", http.StatusBadRequest},
		{http.MethodPost, "/sonarr/api/v3/tag", "{bad", http.StatusBadRequest},
		{http.MethodDelete, "/sonarr/api/v3/tag/bad", "", http.StatusBadRequest},
		{http.MethodPost, "/sonarr/api/v3/downloadclient", "{bad", http.StatusBadRequest},
		{http.MethodDelete, "/sonarr/api/v3/downloadclient/bad", "", http.StatusBadRequest},
		{http.MethodPost, "/sonarr/api/v3/indexer", "{bad", http.StatusBadRequest},
	}
	for _, tc := range errorChecks {
		rr := doReq(h, tc.method, tc.path, tc.body)
		if rr.Code != tc.want {
			t.Errorf("%s %s: got %d, want %d (body=%s)", tc.method, tc.path, rr.Code, tc.want, rr.Body.String())
		}
	}
}

func TestSonarrMediaCover(t *testing.T) {
	h, store := newTestHandler(t)

	// Without cover store -> 404
	if rr := doReq(h, http.MethodGet, "/sonarr/MediaCover/1/poster.jpg", ""); rr.Code != http.StatusNotFound {
		t.Fatalf("expected 404 without cover store, got %d", rr.Code)
	}

	covers := mediacover.NewStore(t.TempDir(), nil)
	h.SetCoverStore(covers)

	// Invalid id & missing series -> 404
	if rr := doReq(h, http.MethodGet, "/sonarr/MediaCover/abc/poster.jpg", ""); rr.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for bad id, got %d", rr.Code)
	}
	if rr := doReq(h, http.MethodGet, "/sonarr/MediaCover/999/poster.jpg", ""); rr.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for missing series, got %d", rr.Code)
	}

	sr, err := store.CreateSeries(domain.Series{
		Title:  "Cover Show",
		TvdbID: 12345,
		ImdbID: "tt0012345",
	})
	if err != nil {
		t.Fatalf("create series: %v", err)
	}

	// Uncached cover -> 404
	if rr := doReq(h, http.MethodGet, fmt.Sprintf("/sonarr/MediaCover/%d/poster.jpg", sr.ID), ""); rr.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for uncached cover, got %d", rr.Code)
	}

	// Write a valid portrait PNG at the cover store path; Open migrates & serves it as WebP.
	cacheKey := mediacover.CacheKeyTV(sr.ImdbID, sr.TvdbID, sr.ID)
	coverPath := covers.Path("tv", cacheKey)
	if err := os.MkdirAll(filepath.Dir(coverPath), 0o755); err != nil {
		t.Fatalf("mkdir cover dir: %v", err)
	}
	img := image.NewRGBA(image.Rect(0, 0, 100, 150))
	for y := 0; y < 150; y++ {
		for x := 0; x < 100; x++ {
			img.Set(x, y, color.RGBA{G: 180, A: 255})
		}
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	if err := os.WriteFile(coverPath, pngBuf.Bytes(), 0o644); err != nil {
		t.Fatalf("write cover: %v", err)
	}

	rr := doReq(h, http.MethodGet, fmt.Sprintf("/sonarr/MediaCover/%d/poster.jpg", sr.ID), "")
	if rr.Code != http.StatusOK {
		t.Fatalf("expected 200 serving cached cover, got %d: %s", rr.Code, rr.Body.String())
	}
	if rr.Header().Get("Cache-Control") == "" || rr.Body.Len() == 0 {
		t.Fatalf("unexpected cover response headers=%v len=%d", rr.Header(), rr.Body.Len())
	}
}

func TestSonarrStoreErrorBranches(t *testing.T) {
	h, store := newTestHandler(t)

	if rr := doReq(h, http.MethodPost, "/sonarr/api/v3/series", `{}`); rr.Code != http.StatusBadRequest {
		t.Fatalf("create series without title: %d %s", rr.Code, rr.Body.String())
	}

	rr := doReq(h, http.MethodPost, "/sonarr/api/v3/series", `{"title":"Outside","path":"/tmp/replacearr-outside-root/Show","rootFolderPath":"/data/TV"}`)
	if rr.Code != http.StatusCreated {
		t.Fatalf("create outside series: %d %s", rr.Code, rr.Body.String())
	}
	var created domain.Series
	if err := json.Unmarshal(rr.Body.Bytes(), &created); err != nil || created.ID == 0 {
		t.Fatalf("decode outside series: %v %+v", err, created)
	}
	if rr = doReq(h, http.MethodDelete, fmt.Sprintf("/sonarr/api/v3/series/%d?deleteFiles=true", created.ID), ""); rr.Code != http.StatusInternalServerError {
		t.Fatalf("delete files outside root: %d %s", rr.Code, rr.Body.String())
	}

	if rr = doReq(h, http.MethodPut, "/sonarr/api/v3/series/999999", `{"title":"Missing"}`); rr.Code != http.StatusInternalServerError {
		t.Fatalf("update missing series: %d %s", rr.Code, rr.Body.String())
	}
	if rr = doReq(h, http.MethodPut, "/sonarr/api/v3/series", `{"id":999999,"title":"Missing"}`); rr.Code != http.StatusInternalServerError {
		t.Fatalf("update missing series body: %d %s", rr.Code, rr.Body.String())
	}
	if err := h.syncSeriesEpisodes(context.Background(), nil); err != nil {
		t.Fatalf("sync nil series: %v", err)
	}

	if err := store.Close(); err != nil {
		t.Fatalf("close store: %v", err)
	}
	if got := h.preferredLanguage(); got != "english" {
		t.Fatalf("preferredLanguage after close = %q", got)
	}

	checks := []struct {
		method, path, body string
		want               int
	}{
		{http.MethodGet, "/sonarr/api/v3/series", "", http.StatusInternalServerError},
		{http.MethodPost, "/sonarr/api/v3/series", `{"title":"Closed"}`, http.StatusBadRequest},
		{http.MethodGet, "/sonarr/api/v3/series/1", "", http.StatusInternalServerError},
		{http.MethodPut, "/sonarr/api/v3/series/1", `{"title":"Closed"}`, http.StatusInternalServerError},
		{http.MethodPut, "/sonarr/api/v3/series", `{"id":1,"title":"Closed"}`, http.StatusInternalServerError},
		{http.MethodDelete, "/sonarr/api/v3/series/1", "", http.StatusInternalServerError},
		{http.MethodGet, "/sonarr/api/v3/episode?seriesId=1", "", http.StatusInternalServerError},
		{http.MethodGet, "/sonarr/api/v3/calendar", "", http.StatusInternalServerError},
		{http.MethodGet, "/sonarr/api/v3/queue", "", http.StatusInternalServerError},
		{http.MethodDelete, "/sonarr/api/v3/queue/1", "", http.StatusInternalServerError},
		{http.MethodGet, "/sonarr/api/v3/qualityprofile", "", http.StatusInternalServerError},
		{http.MethodPost, "/sonarr/api/v3/qualityprofile", `{"name":"HD"}`, http.StatusBadRequest},
		{http.MethodGet, "/sonarr/api/v3/qualityprofile/1", "", http.StatusInternalServerError},
		{http.MethodGet, "/sonarr/api/v3/rootfolder", "", http.StatusInternalServerError},
		{http.MethodPost, "/sonarr/api/v3/rootfolder", `{"path":"/data/TV"}`, http.StatusBadRequest},
		{http.MethodDelete, "/sonarr/api/v3/rootfolder/1", "", http.StatusInternalServerError},
		{http.MethodGet, "/sonarr/api/v3/tag", "", http.StatusInternalServerError},
		{http.MethodPost, "/sonarr/api/v3/tag", `{"label":"x"}`, http.StatusBadRequest},
		{http.MethodGet, "/sonarr/api/v3/downloadclient", "", http.StatusInternalServerError},
		{http.MethodPost, "/sonarr/api/v3/downloadclient", `{"name":"q"}`, http.StatusBadRequest},
		{http.MethodGet, "/sonarr/api/v3/indexer", "", http.StatusInternalServerError},
		{http.MethodPost, "/sonarr/api/v3/indexer", `{"name":"n"}`, http.StatusBadRequest},
		{http.MethodGet, "/sonarr/api/v3/indexer/1", "", http.StatusInternalServerError},
		{http.MethodPut, "/sonarr/api/v3/indexer/1", `{"name":"n"}`, http.StatusInternalServerError},
		{http.MethodDelete, "/sonarr/api/v3/indexer/1", "", http.StatusInternalServerError},
		{http.MethodGet, "/sonarr/api/v3/history", "", http.StatusInternalServerError},
	}
	for _, tc := range checks {
		rr := doReq(h, tc.method, tc.path, tc.body)
		if rr.Code != tc.want {
			t.Errorf("%s %s: got %d, want %d body=%s", tc.method, tc.path, rr.Code, tc.want, rr.Body.String())
		}
	}
}
