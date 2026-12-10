package lidarr

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestLidarrErrorBranches(t *testing.T) {
	h := newTestHandler(t)

	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/lidarr/api/v1", nil))
	if rr.Code != http.StatusNotFound {
		t.Fatalf("empty path: %d %s", rr.Code, rr.Body.String())
	}

	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest(http.MethodPost, "/lidarr/api/v1/artist", bytes.NewBufferString(`{}`)))
	if rr.Code != http.StatusInternalServerError {
		t.Fatalf("create without title: %d %s", rr.Code, rr.Body.String())
	}

	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest(http.MethodPost, "/lidarr/api/v1/artist", bytes.NewBufferString(`{"title":"Outside","path":"/tmp/replacearr-outside-root/Outside","rootFolderPath":"/data/Music"}`)))
	if rr.Code != http.StatusCreated {
		t.Fatalf("create outside artist: %d %s", rr.Code, rr.Body.String())
	}
	var outside struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &outside); err != nil || outside.ID == 0 {
		t.Fatalf("decode outside artist: %v id=%d", err, outside.ID)
	}
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest(http.MethodDelete, fmt.Sprintf("/lidarr/api/v1/artist/%d?deleteFiles=true", outside.ID), nil))
	if rr.Code != http.StatusInternalServerError {
		t.Fatalf("delete files outside root: %d %s", rr.Code, rr.Body.String())
	}

	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest(http.MethodPost, "/lidarr/api/v1/artist", bytes.NewBufferString(`{"title":"Blocked"}`)))
	if rr.Code != http.StatusCreated {
		t.Fatalf("create blocked artist: %d %s", rr.Code, rr.Body.String())
	}
	var blocked struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &blocked); err != nil || blocked.ID == 0 {
		t.Fatalf("decode blocked artist: %v id=%d", err, blocked.ID)
	}
	if _, err := h.store.DB().Exec(`CREATE TRIGGER lidarr_block_artist_delete BEFORE DELETE ON artists BEGIN SELECT RAISE(ABORT, 'blocked'); END`); err != nil {
		t.Fatalf("create delete trigger: %v", err)
	}
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest(http.MethodDelete, fmt.Sprintf("/lidarr/api/v1/artist/%d", blocked.ID), nil))
	if rr.Code != http.StatusInternalServerError {
		t.Fatalf("delete blocked artist: %d %s", rr.Code, rr.Body.String())
	}

	if err := h.store.Close(); err != nil {
		t.Fatalf("close store: %v", err)
	}
	for _, ep := range []string{
		"/lidarr/api/v1/artist",
		"/lidarr/api/v1/album",
		"/lidarr/api/v1/track",
		"/lidarr/api/v1/qualityprofile",
		"/lidarr/api/v1/rootfolder",
		"/lidarr/api/v1/tag",
		"/lidarr/api/v1/queue",
		"/lidarr/api/v1/history",
	} {
		rr = httptest.NewRecorder()
		h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, ep, nil))
		if rr.Code != http.StatusInternalServerError {
			t.Errorf("GET %s after close: %d %s", ep, rr.Code, rr.Body.String())
		}
	}
}
