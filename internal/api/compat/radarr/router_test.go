package radarr

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/replacearr/replacearr/internal/config"
	"github.com/replacearr/replacearr/internal/db"
	"github.com/replacearr/replacearr/internal/domain"
)

func newTestHandler(t *testing.T) (*Handler, *db.Store) {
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
				Guid:        "radarr-guid-1",
				Title:       "Dune.2021.1080p.BluRay",
				Indexer:     "TestIdx",
				IndexerID:   1,
				Size:        1024 * 1024 * 2000,
				Protocol:    "torrent",
				DownloadURL: "magnet:?xt=urn:btih:abcdef1234567890",
				Seeders:     25,
			},
		}, nil
	}
	return NewHandler(store, cfg, searchFn), store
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

func TestRadarrCoreRoutes(t *testing.T) {
	h, store := newTestHandler(t)

	for _, ep := range []string{
		"/radarr/api/v3/system/status",
		"/radarr/api/v3/api",
		"/radarr/api/v3/health",
		"/radarr/api/v3/customformat",
		"/radarr/api/v3/calendar",
		"/radarr/api/v3/queue",
		"/radarr/api/v3/queue/status",
		"/radarr/api/v3/history",
		"/radarr/api/v3/moviefile",
	} {
		rr := doReq(h, http.MethodGet, ep, "")
		if rr.Code != http.StatusOK {
			t.Errorf("GET %s: status %d body=%s", ep, rr.Code, rr.Body.String())
		}
	}

	// Movie CRUD
	rr := doReq(h, http.MethodPost, "/radarr/api/v3/movie", `{"title":"Dune","tmdbId":438631,"year":2021,"monitored":true,"qualityProfileId":1,"rootFolderPath":"/data/Movies"}`)
	if rr.Code != http.StatusCreated {
		t.Fatalf("create movie: %d %s", rr.Code, rr.Body.String())
	}
	var mov struct{ ID int64 `json:"id"` }
	_ = json.Unmarshal(rr.Body.Bytes(), &mov)

	if rr = doReq(h, http.MethodGet, "/radarr/api/v3/movie", ""); rr.Code != http.StatusOK {
		t.Fatalf("list movies: %d", rr.Code)
	}
	if rr = doReq(h, http.MethodGet, fmt.Sprintf("/radarr/api/v3/movie/%d", mov.ID), ""); rr.Code != http.StatusOK {
		t.Fatalf("get movie: %d", rr.Code)
	}
	if rr = doReq(h, http.MethodPut, fmt.Sprintf("/radarr/api/v3/movie/%d", mov.ID), fmt.Sprintf(`{"id":%d,"title":"Dune","tmdbId":438631,"monitored":false}`, mov.ID)); rr.Code != http.StatusAccepted && rr.Code != http.StatusOK {
		t.Fatalf("update movie: %d %s", rr.Code, rr.Body.String())
	}

	// Commands
	rr = doReq(h, http.MethodPost, "/radarr/api/v3/command", `{"name":"RefreshMovie"}`)
	if rr.Code != http.StatusCreated {
		t.Fatalf("create command: %d %s", rr.Code, rr.Body.String())
	}
	var cmd struct{ ID int64 `json:"id"` }
	_ = json.Unmarshal(rr.Body.Bytes(), &cmd)
	if rr = doReq(h, http.MethodGet, "/radarr/api/v3/command", ""); rr.Code != http.StatusOK {
		t.Fatalf("list commands: %d", rr.Code)
	}
	if rr = doReq(h, http.MethodGet, fmt.Sprintf("/radarr/api/v3/command/%d", cmd.ID), ""); rr.Code != http.StatusOK {
		t.Fatalf("get command: %d", rr.Code)
	}

	// Release search & grab
	if rr = doReq(h, http.MethodGet, fmt.Sprintf("/radarr/api/v3/release?movieId=%d", mov.ID), ""); rr.Code != http.StatusOK {
		t.Fatalf("release search: %d %s", rr.Code, rr.Body.String())
	}
	if rr = doReq(h, http.MethodPost, "/radarr/api/v3/release", `{"guid":"radarr-guid-1","indexerId":1,"title":"Dune.2021"}`); rr.Code != http.StatusUnprocessableEntity && rr.Code != http.StatusOK {
		t.Fatalf("release grab: %d %s", rr.Code, rr.Body.String())
	}

	// QualityProfile, RootFolder, Tag, DownloadClient, Indexer CRUD
	rr = doReq(h, http.MethodPost, "/radarr/api/v3/qualityprofile", `{"name":"4K-Test","upgradeAllowed":true,"cutoff":19}`)
	if rr.Code != http.StatusCreated {
		t.Fatalf("create qp: %d %s", rr.Code, rr.Body.String())
	}
	var qp struct{ ID int64 `json:"id"` }
	_ = json.Unmarshal(rr.Body.Bytes(), &qp)
	if rr = doReq(h, http.MethodGet, "/radarr/api/v3/qualityprofile", ""); rr.Code != http.StatusOK {
		t.Fatalf("list qp: %d", rr.Code)
	}
	if rr = doReq(h, http.MethodGet, fmt.Sprintf("/radarr/api/v3/qualityprofile/%d", qp.ID), ""); rr.Code != http.StatusOK {
		t.Fatalf("get qp: %d", rr.Code)
	}

	rfPath := t.TempDir()
	rr = doReq(h, http.MethodPost, "/radarr/api/v3/rootfolder", fmt.Sprintf(`{"path":%q}`, rfPath))
	if rr.Code != http.StatusCreated {
		t.Fatalf("create rf: %d %s", rr.Code, rr.Body.String())
	}
	var rf struct{ ID int64 `json:"id"` }
	_ = json.Unmarshal(rr.Body.Bytes(), &rf)
	if rr = doReq(h, http.MethodGet, "/radarr/api/v3/rootfolder", ""); rr.Code != http.StatusOK {
		t.Fatalf("list rf: %d", rr.Code)
	}
	if rr = doReq(h, http.MethodDelete, fmt.Sprintf("/radarr/api/v3/rootfolder/%d", rf.ID), ""); rr.Code != http.StatusOK {
		t.Fatalf("delete rf: %d", rr.Code)
	}

	rr = doReq(h, http.MethodPost, "/radarr/api/v3/tag", `{"label":"imax"}`)
	if rr.Code != http.StatusCreated {
		t.Fatalf("create tag: %d %s", rr.Code, rr.Body.String())
	}
	var tag struct{ ID int64 `json:"id"` }
	_ = json.Unmarshal(rr.Body.Bytes(), &tag)
	if rr = doReq(h, http.MethodGet, "/radarr/api/v3/tag", ""); rr.Code != http.StatusOK {
		t.Fatalf("list tag: %d", rr.Code)
	}
	if rr = doReq(h, http.MethodDelete, fmt.Sprintf("/radarr/api/v3/tag/%d", tag.ID), ""); rr.Code != http.StatusOK {
		t.Fatalf("delete tag: %d", rr.Code)
	}

	rr = doReq(h, http.MethodPost, "/radarr/api/v3/downloadclient", `{"name":"qBit","implementation":"qBittorrent","enable":true,"fields":[{"name":"host","value":"localhost"},{"name":"port","value":8080}]}`)
	if rr.Code != http.StatusCreated {
		t.Fatalf("create dc: %d %s", rr.Code, rr.Body.String())
	}
	var dc struct{ ID int64 `json:"id"` }
	_ = json.Unmarshal(rr.Body.Bytes(), &dc)
	if rr = doReq(h, http.MethodGet, "/radarr/api/v3/downloadclient", ""); rr.Code != http.StatusOK {
		t.Fatalf("list dc: %d", rr.Code)
	}
	if rr = doReq(h, http.MethodDelete, fmt.Sprintf("/radarr/api/v3/downloadclient/%d", dc.ID), ""); rr.Code != http.StatusOK {
		t.Fatalf("delete dc: %d", rr.Code)
	}

	rr = doReq(h, http.MethodPost, "/radarr/api/v3/indexer", `{"name":"Idx1","implementation":"Torznab","protocol":"torrent","enableRss":true,"fields":[{"name":"baseUrl","value":"http://127.0.0.1:9117"}]}`)
	if rr.Code != http.StatusCreated {
		t.Fatalf("create idx: %d %s", rr.Code, rr.Body.String())
	}
	var idx struct{ ID int64 `json:"id"` }
	_ = json.Unmarshal(rr.Body.Bytes(), &idx)
	if rr = doReq(h, http.MethodGet, "/radarr/api/v3/indexer", ""); rr.Code != http.StatusOK {
		t.Fatalf("list idx: %d", rr.Code)
	}
	if rr = doReq(h, http.MethodGet, fmt.Sprintf("/radarr/api/v3/indexer/%d", idx.ID), ""); rr.Code != http.StatusOK {
		t.Fatalf("get idx: %d", rr.Code)
	}
	if rr = doReq(h, http.MethodDelete, fmt.Sprintf("/radarr/api/v3/indexer/%d", idx.ID), ""); rr.Code != http.StatusOK {
		t.Fatalf("delete idx: %d", rr.Code)
	}

	// Queue delete
	qi, _ := store.CreateQueueItem(domain.QueueItem{MediaType: "movie", Title: "Dune.2021", Status: "queued"})
	if rr = doReq(h, http.MethodDelete, fmt.Sprintf("/radarr/api/v3/queue/%d", qi.ID), ""); rr.Code != http.StatusOK {
		t.Fatalf("delete queue: %d %s", rr.Code, rr.Body.String())
	}

	// Delete movie & 404
	if rr = doReq(h, http.MethodDelete, fmt.Sprintf("/radarr/api/v3/movie/%d", mov.ID), ""); rr.Code != http.StatusOK {
		t.Fatalf("delete movie: %d", rr.Code)
	}
	if rr = doReq(h, http.MethodGet, "/radarr/api/v3/not-a-route", ""); rr.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", rr.Code)
	}
}
