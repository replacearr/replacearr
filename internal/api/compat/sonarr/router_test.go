package sonarr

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
				Guid:        "guid-1",
				Title:       "Severance.S01E01.1080p.WEB-DL",
				Indexer:     "TestIdx",
				IndexerID:   1,
				Size:        1024 * 1024 * 500,
				Protocol:    "torrent",
				DownloadURL: "magnet:?xt=urn:btih:1234567890abcdef",
				Seeders:     10,
			},
		}, nil
	}
	h := NewHandler(store, cfg, searchFn)
	return h, store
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

func TestSonarrCoreRoutes(t *testing.T) {
	h, store := newTestHandler(t)

	// Status, health, static profiles
	for _, ep := range []string{
		"/sonarr/api/v3/system/status",
		"/sonarr/api/v3/api",
		"/sonarr/api/v3/health",
		"/sonarr/api/v3/languageprofile",
		"/sonarr/api/v3/customformat",
		"/sonarr/api/v3/calendar",
		"/sonarr/api/v3/queue",
		"/sonarr/api/v3/queue/status",
		"/sonarr/api/v3/history",
		"/sonarr/api/v3/episodefile",
	} {
		rr := doReq(h, http.MethodGet, ep, "")
		if rr.Code != http.StatusOK {
			t.Errorf("GET %s: status %d body=%s", ep, rr.Code, rr.Body.String())
		}
	}

	// Series CRUD
	rr := doReq(h, http.MethodPost, "/sonarr/api/v3/series", `{"title":"Severance","tvdbId":371980,"year":2022,"monitored":true,"qualityProfileId":1,"rootFolderPath":"/data/TV"}`)
	if rr.Code != http.StatusCreated {
		t.Fatalf("create series: %d %s", rr.Code, rr.Body.String())
	}
	var ser struct{ ID int64 `json:"id"` }
	_ = json.Unmarshal(rr.Body.Bytes(), &ser)

	if rr = doReq(h, http.MethodGet, "/sonarr/api/v3/series", ""); rr.Code != http.StatusOK {
		t.Fatalf("list series: %d", rr.Code)
	}
	if rr = doReq(h, http.MethodGet, fmt.Sprintf("/sonarr/api/v3/series/%d", ser.ID), ""); rr.Code != http.StatusOK {
		t.Fatalf("get series: %d", rr.Code)
	}
	if rr = doReq(h, http.MethodPut, fmt.Sprintf("/sonarr/api/v3/series/%d", ser.ID), fmt.Sprintf(`{"id":%d,"title":"Severance","tvdbId":371980,"monitored":false}`, ser.ID)); rr.Code != http.StatusAccepted && rr.Code != http.StatusOK {
		t.Fatalf("update series: %d %s", rr.Code, rr.Body.String())
	}
	if rr = doReq(h, http.MethodGet, fmt.Sprintf("/sonarr/api/v3/episode?seriesId=%d", ser.ID), ""); rr.Code != http.StatusOK {
		t.Fatalf("list episodes: %d", rr.Code)
	}

	// Commands
	rr = doReq(h, http.MethodPost, "/sonarr/api/v3/command", `{"name":"RescanSeries"}`)
	if rr.Code != http.StatusCreated {
		t.Fatalf("create command: %d %s", rr.Code, rr.Body.String())
	}
	var cmd struct{ ID int64 `json:"id"` }
	_ = json.Unmarshal(rr.Body.Bytes(), &cmd)
	if rr = doReq(h, http.MethodGet, "/sonarr/api/v3/command", ""); rr.Code != http.StatusOK {
		t.Fatalf("list commands: %d", rr.Code)
	}
	if rr = doReq(h, http.MethodGet, fmt.Sprintf("/sonarr/api/v3/command/%d", cmd.ID), ""); rr.Code != http.StatusOK {
		t.Fatalf("get command: %d", rr.Code)
	}

	// Release search & grab
	if rr = doReq(h, http.MethodGet, fmt.Sprintf("/sonarr/api/v3/release?seriesId=%d", ser.ID), ""); rr.Code != http.StatusOK {
		t.Fatalf("release search: %d %s", rr.Code, rr.Body.String())
	}
	if rr = doReq(h, http.MethodPost, "/sonarr/api/v3/release", `{"guid":"guid-1","indexerId":1,"title":"Severance.S01E01"}`); rr.Code != http.StatusUnprocessableEntity && rr.Code != http.StatusOK {
		t.Fatalf("release grab: %d %s", rr.Code, rr.Body.String())
	}

	// QualityProfile, RootFolder, Tag, DownloadClient, Indexer CRUD
	rr = doReq(h, http.MethodPost, "/sonarr/api/v3/qualityprofile", `{"name":"HD-1080p-Test","upgradeAllowed":true,"cutoff":7}`)
	if rr.Code != http.StatusCreated {
		t.Fatalf("create qp: %d %s", rr.Code, rr.Body.String())
	}
	var qp struct{ ID int64 `json:"id"` }
	_ = json.Unmarshal(rr.Body.Bytes(), &qp)
	if rr = doReq(h, http.MethodGet, "/sonarr/api/v3/qualityprofile", ""); rr.Code != http.StatusOK {
		t.Fatalf("list qp: %d", rr.Code)
	}
	if rr = doReq(h, http.MethodGet, fmt.Sprintf("/sonarr/api/v3/qualityprofile/%d", qp.ID), ""); rr.Code != http.StatusOK {
		t.Fatalf("get qp: %d", rr.Code)
	}

	rfPath := t.TempDir()
	rr = doReq(h, http.MethodPost, "/sonarr/api/v3/rootfolder", fmt.Sprintf(`{"path":%q}`, rfPath))
	if rr.Code != http.StatusCreated {
		t.Fatalf("create rf: %d %s", rr.Code, rr.Body.String())
	}
	var rf struct{ ID int64 `json:"id"` }
	_ = json.Unmarshal(rr.Body.Bytes(), &rf)
	if rr = doReq(h, http.MethodGet, "/sonarr/api/v3/rootfolder", ""); rr.Code != http.StatusOK {
		t.Fatalf("list rf: %d", rr.Code)
	}
	if rr = doReq(h, http.MethodDelete, fmt.Sprintf("/sonarr/api/v3/rootfolder/%d", rf.ID), ""); rr.Code != http.StatusOK {
		t.Fatalf("delete rf: %d", rr.Code)
	}

	rr = doReq(h, http.MethodPost, "/sonarr/api/v3/tag", `{"label":"sci-fi"}`)
	if rr.Code != http.StatusCreated {
		t.Fatalf("create tag: %d %s", rr.Code, rr.Body.String())
	}
	var tag struct{ ID int64 `json:"id"` }
	_ = json.Unmarshal(rr.Body.Bytes(), &tag)
	if rr = doReq(h, http.MethodGet, "/sonarr/api/v3/tag", ""); rr.Code != http.StatusOK {
		t.Fatalf("list tag: %d", rr.Code)
	}
	if rr = doReq(h, http.MethodDelete, fmt.Sprintf("/sonarr/api/v3/tag/%d", tag.ID), ""); rr.Code != http.StatusOK {
		t.Fatalf("delete tag: %d", rr.Code)
	}

	rr = doReq(h, http.MethodPost, "/sonarr/api/v3/downloadclient", `{"name":"qBit","implementation":"qBittorrent","enable":true,"fields":[{"name":"host","value":"localhost"},{"name":"port","value":8080}]}`)
	if rr.Code != http.StatusCreated {
		t.Fatalf("create dc: %d %s", rr.Code, rr.Body.String())
	}
	var dc struct{ ID int64 `json:"id"` }
	_ = json.Unmarshal(rr.Body.Bytes(), &dc)
	if rr = doReq(h, http.MethodGet, "/sonarr/api/v3/downloadclient", ""); rr.Code != http.StatusOK {
		t.Fatalf("list dc: %d", rr.Code)
	}
	if rr = doReq(h, http.MethodDelete, fmt.Sprintf("/sonarr/api/v3/downloadclient/%d", dc.ID), ""); rr.Code != http.StatusOK {
		t.Fatalf("delete dc: %d", rr.Code)
	}

	rr = doReq(h, http.MethodPost, "/sonarr/api/v3/indexer", `{"name":"Idx1","implementation":"Torznab","protocol":"torrent","enableRss":true,"fields":[{"name":"baseUrl","value":"http://127.0.0.1:9117"}]}`)
	if rr.Code != http.StatusCreated {
		t.Fatalf("create idx: %d %s", rr.Code, rr.Body.String())
	}
	var idx struct{ ID int64 `json:"id"` }
	_ = json.Unmarshal(rr.Body.Bytes(), &idx)
	if rr = doReq(h, http.MethodGet, "/sonarr/api/v3/indexer", ""); rr.Code != http.StatusOK {
		t.Fatalf("list idx: %d", rr.Code)
	}
	if rr = doReq(h, http.MethodGet, fmt.Sprintf("/sonarr/api/v3/indexer/%d", idx.ID), ""); rr.Code != http.StatusOK {
		t.Fatalf("get idx: %d", rr.Code)
	}
	if rr = doReq(h, http.MethodDelete, fmt.Sprintf("/sonarr/api/v3/indexer/%d", idx.ID), ""); rr.Code != http.StatusOK {
		t.Fatalf("delete idx: %d", rr.Code)
	}

	// Queue delete
	qi, _ := store.CreateQueueItem(domain.QueueItem{MediaType: "tv", Title: "Test.S01E01", Status: "queued"})
	if rr = doReq(h, http.MethodDelete, fmt.Sprintf("/sonarr/api/v3/queue/%d", qi.ID), ""); rr.Code != http.StatusOK {
		t.Fatalf("delete queue: %d %s", rr.Code, rr.Body.String())
	}

	// Delete series & 404
	if rr = doReq(h, http.MethodDelete, fmt.Sprintf("/sonarr/api/v3/series/%d", ser.ID), ""); rr.Code != http.StatusOK {
		t.Fatalf("delete series: %d", rr.Code)
	}
	if rr = doReq(h, http.MethodGet, "/sonarr/api/v3/not-a-route", ""); rr.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", rr.Code)
	}
}
