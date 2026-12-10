package prowlarr

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/replacearr/replacearr/internal/domain"
)

func testHandler(t *testing.T) *Handler {
	t.Helper()
	h, ok := newTestHandler(t).(*Handler)
	if !ok {
		t.Fatal("newTestHandler did not return *Handler")
	}
	return h
}

func TestProwlarrPathsInvalidIDsAndBadJSON(t *testing.T) {
	h := testHandler(t)

	cases := []struct {
		method string
		path   string
		body   string
		want   int
	}{
		{http.MethodGet, "/prowlarr", "", http.StatusNotFound},
		{http.MethodGet, "/v1", "", http.StatusNotFound},
		{http.MethodGet, "/api?t=caps", "", http.StatusOK},
		{http.MethodGet, "/v1/health", "", http.StatusOK},
		{http.MethodGet, "/prowlarr/all/api?t=caps", "", http.StatusOK},
		{http.MethodGet, "/prowlarr/api/v1/indexer/1/newznab?t=caps", "", http.StatusOK},
		{http.MethodGet, "/prowlarr/api/v1/indexer/1/torznab?t=search&q=ubuntu", "", http.StatusOK},
		{http.MethodGet, "/prowlarr/notanid/api?t=caps", "", http.StatusNotFound},
		{http.MethodGet, "/prowlarr/api/v1/indexer/nope/newznab?t=caps", "", http.StatusBadRequest},
		{http.MethodPost, "/prowlarr/api/v1/indexerproxy/test", `{}`, http.StatusOK},
		{http.MethodPost, "/prowlarr/api/v1/indexerproxy/testall", `{}`, http.StatusOK},
		{http.MethodDelete, "/prowlarr/api/v1/indexerproxy/abc", "", http.StatusBadRequest},
		{http.MethodPost, "/prowlarr/api/v1/indexerproxy/1", `{}`, http.StatusMethodNotAllowed},
		{http.MethodDelete, "/prowlarr/api/v1/indexer/abc", "", http.StatusBadRequest},
		{http.MethodPatch, "/prowlarr/api/v1/indexer/1", "", http.StatusMethodNotAllowed},
		{http.MethodDelete, "/prowlarr/api/v1/applications/abc", "", http.StatusBadRequest},
		{http.MethodDelete, "/prowlarr/api/v1/downloadclient/abc", "", http.StatusBadRequest},
		{http.MethodDelete, "/prowlarr/api/v1/tag/abc", "", http.StatusBadRequest},
		{http.MethodPost, "/prowlarr/api/v1/indexer", `{bad`, http.StatusBadRequest},
		{http.MethodPost, "/prowlarr/api/v1/indexer", `{}`, http.StatusBadRequest},
		{http.MethodPut, "/prowlarr/api/v1/indexer/1", `{bad`, http.StatusBadRequest},
		{http.MethodPost, "/prowlarr/api/v1/indexerproxy", `{bad`, http.StatusBadRequest},
		{http.MethodPut, "/prowlarr/api/v1/indexerproxy/1", `{bad`, http.StatusBadRequest},
		{http.MethodPost, "/prowlarr/api/v1/applications", `{bad`, http.StatusBadRequest},
		{http.MethodPost, "/prowlarr/api/v1/downloadclient", `{bad`, http.StatusBadRequest},
		{http.MethodPost, "/prowlarr/api/v1/downloadclient", `{"name":"bad","baseUrl":"ftp://files.example"}`, http.StatusBadRequest},
		{http.MethodPost, "/prowlarr/api/v1/tag", `{bad`, http.StatusBadRequest},
		{http.MethodPost, "/prowlarr/api/v1/release", `{bad`, http.StatusBadRequest},
		{http.MethodPost, "/prowlarr/api/v1/search", `{bad`, http.StatusBadRequest},
		{http.MethodGet, "/prowlarr/api/v1/indexer/999999", "", http.StatusNotFound},
		{http.MethodGet, "/prowlarr/api/v1/indexerproxy/999999", "", http.StatusNotFound},
	}
	for _, tc := range cases {
		rr := doReq(h, tc.method, tc.path, tc.body)
		if rr.Code != tc.want {
			t.Errorf("%s %s: got %d, want %d body=%s", tc.method, tc.path, rr.Code, tc.want, rr.Body.String())
		}
	}

	rr := doReq(h, http.MethodPost, "/prowlarr/api/v1/applications", `{}`)
	if rr.Code != http.StatusCreated {
		t.Fatalf("default application: %d %s", rr.Code, rr.Body.String())
	}
	var app ApplicationProfile
	if err := json.Unmarshal(rr.Body.Bytes(), &app); err != nil {
		t.Fatalf("decode application: %v", err)
	}
	if app.Implementation != "Sonarr" || app.SyncLevel != "fullSync" || app.ConfigContract != "SonarrSettings" {
		t.Fatalf("application defaults: %+v", app)
	}
}

func TestProwlarrIndexerUpdateSearchGrabAndTorznab(t *testing.T) {
	h := testHandler(t)

	rr := doReq(h, http.MethodPost, "/prowlarr/api/v1/indexer", `{"name":"Named","implementation":"Torznab","fields":[{"name":"apiKey","value":"secret"},{"name":"baseUrl","value":1}]}`)
	if rr.Code != http.StatusCreated {
		t.Fatalf("create indexer: %d %s", rr.Code, rr.Body.String())
	}
	var idx domain.Indexer
	if err := json.Unmarshal(rr.Body.Bytes(), &idx); err != nil || idx.ID == 0 {
		t.Fatalf("decode indexer: %v %+v", err, idx)
	}
	if idx.APIKey != "secret" {
		t.Fatalf("apiKey field: %+v", idx)
	}

	rr = doReq(h, http.MethodPut, fmt.Sprintf("/prowlarr/api/v1/indexer/%d", idx.ID), `{"name":"Named Updated","implementation":"Torznab"}`)
	if rr.Code != http.StatusOK {
		t.Fatalf("update indexer: %d %s", rr.Code, rr.Body.String())
	}
	rr = doReq(h, http.MethodPut, "/prowlarr/api/v1/indexer/999999", `{"name":"Missing"}`)
	if rr.Code != http.StatusInternalServerError {
		t.Fatalf("update missing indexer: %d %s", rr.Code, rr.Body.String())
	}
	rr = doReq(h, http.MethodPut, "/prowlarr/api/v1/indexerproxy/999999", `{"name":"Missing","implementation":"FlareSolverr"}`)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("update missing proxy: %d %s", rr.Code, rr.Body.String())
	}

	rr = doReq(h, http.MethodGet, fmt.Sprintf("/prowlarr/%d/api?t=caps&o=json", idx.ID), "")
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), `"Named Updated"`) {
		t.Fatalf("caps json with indexer name: %d %s", rr.Code, rr.Body.String())
	}

	var gotQuery, gotType string
	var gotEpisode int
	h.searchFn = func(query, mediaType string, _, _, _, episode int) ([]domain.ReleaseResult, error) {
		gotQuery, gotType, gotEpisode = query, mediaType, episode
		return nil, errors.New("search down")
	}
	rr = doReq(h, http.MethodGet, "/prowlarr/api/v1/search?type=musicsearch&q=live", "")
	if rr.Code != http.StatusOK || gotType != "music" {
		t.Fatalf("music search: %d type=%s body=%s", rr.Code, gotType, rr.Body.String())
	}
	rr = doReq(h, http.MethodGet, "/prowlarr/api/v1/search?type=book&q=earthsea&episode=3", "")
	if rr.Code != http.StatusOK || gotType != "ebook" || gotEpisode != 3 {
		t.Fatalf("book search: %d type=%s ep=%d", rr.Code, gotType, gotEpisode)
	}
	rr = doReq(h, http.MethodGet, "/prowlarr/api/v1/search?type=movie&q=dune", "")
	if rr.Code != http.StatusOK || gotType != "movie" {
		t.Fatalf("movie search: %d type=%s", rr.Code, gotType)
	}
	rr = doReq(h, http.MethodGet, "/prowlarr/api/v1/search?type=tv&q=fallback", "")
	if rr.Code != http.StatusOK || gotQuery != "fallback" {
		t.Fatalf("tv search fallback: %d query=%s", rr.Code, gotQuery)
	}
	// q is empty so the handler reads the query parameter instead.
	rr = doReq(h, http.MethodGet, "/prowlarr/1/api?t=music&artist=Ada&album=Blue&query=live", "")
	if rr.Code != http.StatusOK || gotQuery != "Ada Blue live" || gotType != "music" {
		t.Fatalf("torznab music query: %d query=%q type=%s body=%s", rr.Code, gotQuery, gotType, rr.Body.String())
	}
	rr = doReq(h, http.MethodGet, "/prowlarr/1/api?t=booksearch&author=Le+Guin&title=Earthsea&q=extra&episode=2", "")
	if rr.Code != http.StatusOK || gotQuery != "Le Guin Earthsea extra" || gotType != "ebook" || gotEpisode != 2 {
		t.Fatalf("torznab book query: %d query=%q type=%s ep=%d", rr.Code, gotQuery, gotType, gotEpisode)
	}
	rr = doReq(h, http.MethodGet, "/prowlarr/1/api?t=search&o=json&q=ubuntu", "")
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), `"releases"`) {
		t.Fatalf("torznab json search: %d %s", rr.Code, rr.Body.String())
	}

	h.searchFn = func(query, mediaType string, _, _, _, _ int) ([]domain.ReleaseResult, error) {
		return []domain.ReleaseResult{{
			Guid:  "movie-guid",
			Title: "Dune & Arrakis",
			Size:  42,
		}}, nil
	}
	rr = doReq(h, http.MethodGet, "/prowlarr/1/api?t=movie&q=dune", "")
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), "download?guid=movie-guid") || !strings.Contains(rr.Body.String(), `value="2000"`) {
		t.Fatalf("torznab empty download url: %d %s", rr.Code, rr.Body.String())
	}

	rr = doReq(h, http.MethodPost, "/prowlarr/api/v1/downloadclient", `{"name":"qBit","implementation":"qBittorrent","enable":true}`)
	if rr.Code != http.StatusCreated {
		t.Fatalf("create download client: %d %s", rr.Code, rr.Body.String())
	}
	rr = doReq(h, http.MethodPost, "/prowlarr/api/v1/release", `{"categories":[2000],"size":99}`)
	if rr.Code != http.StatusCreated || !strings.Contains(rr.Body.String(), "Prowlarr.Grabbed.Release") {
		t.Fatalf("grab defaults and movie category: %d %s", rr.Code, rr.Body.String())
	}
	rr = doReq(h, http.MethodPost, "/prowlarr/api/v1/search", `{"guid":"only-guid","protocol":"usenet","indexer":"Named","mediaType":"tv"}`)
	if rr.Code != http.StatusCreated || !strings.Contains(rr.Body.String(), "only-guid") {
		t.Fatalf("grab guid title: %d %s", rr.Code, rr.Body.String())
	}

	if _, err := h.store.DB().Exec(`CREATE TRIGGER prowlarr_block_queue BEFORE INSERT ON queue_items BEGIN SELECT RAISE(ABORT, 'blocked'); END`); err != nil {
		t.Fatalf("queue trigger: %v", err)
	}
	rr = doReq(h, http.MethodPost, "/prowlarr/api/v1/release", `{"title":"Blocked Grab","mediaType":"movie"}`)
	if rr.Code != http.StatusInternalServerError {
		t.Fatalf("grab queue insert error: %d %s", rr.Code, rr.Body.String())
	}
}

func TestProwlarrClosedStore(t *testing.T) {
	h := testHandler(t)
	if err := h.store.Close(); err != nil {
		t.Fatalf("close store: %v", err)
	}
	cases := []struct {
		method string
		path   string
		body   string
		want   int
	}{
		{http.MethodGet, "/prowlarr/api/v1/indexer", "", http.StatusInternalServerError},
		{http.MethodPost, "/prowlarr/api/v1/indexer", `{"name":"X"}`, http.StatusBadRequest},
		{http.MethodGet, "/prowlarr/api/v1/indexer/1", "", http.StatusInternalServerError},
		{http.MethodPut, "/prowlarr/api/v1/indexer/1", `{"name":"X"}`, http.StatusInternalServerError},
		{http.MethodDelete, "/prowlarr/api/v1/indexer/1", "", http.StatusInternalServerError},
		{http.MethodGet, "/prowlarr/api/v1/downloadclient", "", http.StatusInternalServerError},
		{http.MethodPost, "/prowlarr/api/v1/downloadclient", `{"name":"q"}`, http.StatusBadRequest},
		{http.MethodGet, "/prowlarr/api/v1/tag", "", http.StatusInternalServerError},
		{http.MethodPost, "/prowlarr/api/v1/tag", `{"label":"x"}`, http.StatusBadRequest},
		{http.MethodGet, "/prowlarr/api/v1/indexerproxy", "", http.StatusInternalServerError},
		{http.MethodPost, "/prowlarr/api/v1/indexerproxy", `{"name":"Flare","implementation":"FlareSolverr"}`, http.StatusBadRequest},
		{http.MethodGet, "/prowlarr/api/v1/indexerproxy/1", "", http.StatusInternalServerError},
		{http.MethodPut, "/prowlarr/api/v1/indexerproxy/1", `{"name":"Flare","implementation":"FlareSolverr"}`, http.StatusBadRequest},
		{http.MethodDelete, "/prowlarr/api/v1/indexerproxy/1", "", http.StatusInternalServerError},
	}
	for _, tc := range cases {
		rr := doReq(h, tc.method, tc.path, tc.body)
		if rr.Code != tc.want {
			t.Errorf("%s %s: got %d, want %d body=%s", tc.method, tc.path, rr.Code, tc.want, rr.Body.String())
		}
	}
}
