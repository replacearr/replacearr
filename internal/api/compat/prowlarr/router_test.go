package prowlarr

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/replacearr/replacearr/internal/config"
	"github.com/replacearr/replacearr/internal/db"
	"github.com/replacearr/replacearr/internal/domain"
)

func newTestHandler(t *testing.T) http.Handler {
	t.Helper()
	t.Setenv("REPLACEARR_CONFIG_DIR", t.TempDir())
	cfg := config.Load()
	store, err := db.Open(cfg.DatabasePath)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	searchFn := func(query, mediaType string, tvdbID, tmdbID, season, episode int) ([]domain.ReleaseResult, error) {
		return []domain.ReleaseResult{
			{
				Guid:        "p-guid-1",
				Title:       "Ubuntu.24.04.ISO",
				Indexer:     "TestIdx",
				IndexerID:   1,
				Size:        1024 * 1024 * 100,
				Protocol:    "torrent",
				DownloadURL: "magnet:?xt=urn:btih:1111222233334444",
				Seeders:     42,
			},
		}, nil
	}
	return NewHandler(store, cfg, searchFn)
}

func doReq(h http.Handler, method, target, body string) *httptest.ResponseRecorder {
	var r *http.Request
	if body != "" {
		r = httptest.NewRequest(method, target, bytes.NewBufferString(body))
		r.Header.Set("Content-Type", "application/json")
	} else {
		r = httptest.NewRequest(method, target, nil)
	}
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, r)
	return rr
}

func TestProwlarrCoreRoutesAndTorznab(t *testing.T) {
	h := newTestHandler(t)

	for _, ep := range []string{
		"/prowlarr/api/v1/system/status",
		"/prowlarr/api/v1/api",
		"/prowlarr/api/v1/health",
		"/prowlarr/api/v1/indexerstatus",
		"/prowlarr/api/v1/indexerproxy/schema",
		"/prowlarr/api/v1/applications",
		"/prowlarr/api/v1/search?query=ubuntu",
	} {
		rr := doReq(h, http.MethodGet, ep, "")
		if rr.Code != http.StatusOK {
			t.Errorf("GET %s: status %d body=%s", ep, rr.Code, rr.Body.String())
		}
	}

	// Torznab caps + search + tvsearch + movie
	rr := doReq(h, http.MethodGet, "/prowlarr/1/api?t=caps", "")
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), "<caps>") {
		t.Fatalf("torznab caps: %d %s", rr.Code, rr.Body.String())
	}
	for _, q := range []string{"t=search&q=ubuntu", "t=tvsearch&q=severance&season=1&ep=1", "t=movie&q=dune&tmdbid=438631"} {
		rr = doReq(h, http.MethodGet, "/prowlarr/1/api?"+q, "")
		if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), "<rss") {
			t.Errorf("torznab %s: %d %s", q, rr.Code, rr.Body.String())
		}
	}

	// IndexerProxy CRUD
	rr = doReq(h, http.MethodPost, "/prowlarr/api/v1/indexerproxy", `{"name":"Flare","implementation":"FlareSolverr","fields":[{"name":"host","value":"http://flaresolverr:8191"}]}`)
	if rr.Code != http.StatusCreated {
		t.Fatalf("create proxy: %d %s", rr.Code, rr.Body.String())
	}
	var prx struct{ ID int64 `json:"id"` }
	_ = json.Unmarshal(rr.Body.Bytes(), &prx)
	if rr = doReq(h, http.MethodGet, "/prowlarr/api/v1/indexerproxy", ""); rr.Code != http.StatusOK {
		t.Fatalf("list proxies: %d", rr.Code)
	}
	if rr = doReq(h, http.MethodGet, fmt.Sprintf("/prowlarr/api/v1/indexerproxy/%d", prx.ID), ""); rr.Code != http.StatusOK {
		t.Fatalf("get proxy: %d", rr.Code)
	}
	if rr = doReq(h, http.MethodPut, fmt.Sprintf("/prowlarr/api/v1/indexerproxy/%d", prx.ID), fmt.Sprintf(`{"id":%d,"name":"Flare2","implementation":"FlareSolverr","fields":[{"name":"host","value":"http://flaresolverr:8191"}]}`, prx.ID)); rr.Code != http.StatusAccepted && rr.Code != http.StatusOK {
		t.Fatalf("update proxy: %d %s", rr.Code, rr.Body.String())
	}
	if rr = doReq(h, http.MethodDelete, fmt.Sprintf("/prowlarr/api/v1/indexerproxy/%d", prx.ID), ""); rr.Code != http.StatusOK {
		t.Fatalf("delete proxy: %d", rr.Code)
	}

	// Indexer CRUD
	rr = doReq(h, http.MethodPost, "/prowlarr/api/v1/indexer", `{"name":"Idx1","implementation":"Torznab","protocol":"torrent","enable":true,"fields":[{"name":"baseUrl","value":"http://127.0.0.1:9117"}]}`)
	if rr.Code != http.StatusCreated {
		t.Fatalf("create idx: %d %s", rr.Code, rr.Body.String())
	}
	var idx struct{ ID int64 `json:"id"` }
	_ = json.Unmarshal(rr.Body.Bytes(), &idx)
	if rr = doReq(h, http.MethodGet, "/prowlarr/api/v1/indexer", ""); rr.Code != http.StatusOK {
		t.Fatalf("list idx: %d", rr.Code)
	}
	if rr = doReq(h, http.MethodGet, fmt.Sprintf("/prowlarr/api/v1/indexer/%d", idx.ID), ""); rr.Code != http.StatusOK {
		t.Fatalf("get idx: %d", rr.Code)
	}
	if rr = doReq(h, http.MethodDelete, fmt.Sprintf("/prowlarr/api/v1/indexer/%d", idx.ID), ""); rr.Code != http.StatusOK {
		t.Fatalf("delete idx: %d", rr.Code)
	}

	// Applications, DownloadClient, Tag CRUD
	rr = doReq(h, http.MethodPost, "/prowlarr/api/v1/applications", `{"name":"ExternalSonarr","implementation":"Sonarr","syncLevel":"fullSync"}`)
	if rr.Code != http.StatusCreated {
		t.Fatalf("create app: %d %s", rr.Code, rr.Body.String())
	}
	var app struct{ ID int64 `json:"id"` }
	_ = json.Unmarshal(rr.Body.Bytes(), &app)
	if rr = doReq(h, http.MethodDelete, fmt.Sprintf("/prowlarr/api/v1/applications/%d", app.ID), ""); rr.Code != http.StatusOK {
		t.Fatalf("delete app: %d", rr.Code)
	}

	rr = doReq(h, http.MethodPost, "/prowlarr/api/v1/downloadclient", `{"name":"qBit","implementation":"qBittorrent","enable":true}`)
	if rr.Code != http.StatusCreated {
		t.Fatalf("create dc: %d %s", rr.Code, rr.Body.String())
	}
	var dc struct{ ID int64 `json:"id"` }
	_ = json.Unmarshal(rr.Body.Bytes(), &dc)
	if rr = doReq(h, http.MethodGet, "/prowlarr/api/v1/downloadclient", ""); rr.Code != http.StatusOK {
		t.Fatalf("list dc: %d", rr.Code)
	}
	if rr = doReq(h, http.MethodDelete, fmt.Sprintf("/prowlarr/api/v1/downloadclient/%d", dc.ID), ""); rr.Code != http.StatusOK {
		t.Fatalf("delete dc: %d", rr.Code)
	}

	rr = doReq(h, http.MethodPost, "/prowlarr/api/v1/tag", `{"label":"flaresolverr"}`)
	if rr.Code != http.StatusCreated {
		t.Fatalf("create tag: %d %s", rr.Code, rr.Body.String())
	}
	var tag struct{ ID int64 `json:"id"` }
	_ = json.Unmarshal(rr.Body.Bytes(), &tag)
	if rr = doReq(h, http.MethodGet, "/prowlarr/api/v1/tag", ""); rr.Code != http.StatusOK {
		t.Fatalf("list tag: %d", rr.Code)
	}
	if rr = doReq(h, http.MethodDelete, fmt.Sprintf("/prowlarr/api/v1/tag/%d", tag.ID), ""); rr.Code != http.StatusOK {
		t.Fatalf("delete tag: %d", rr.Code)
	}

	// Grab release + 404
	if rr = doReq(h, http.MethodPost, "/prowlarr/api/v1/release", `{"guid":"p-guid-1","indexerId":1,"title":"Ubuntu.24.04.ISO"}`); rr.Code != http.StatusUnprocessableEntity && rr.Code != http.StatusOK {
		t.Fatalf("grab release: %d %s", rr.Code, rr.Body.String())
	}
	if rr = doReq(h, http.MethodGet, "/prowlarr/api/v1/not-a-route", ""); rr.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", rr.Code)
	}
}
