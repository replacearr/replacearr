package lidarr

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/replacearr/replacearr/internal/config"
	"github.com/replacearr/replacearr/internal/db"
)

func newTestHandler(t *testing.T) *Handler {
	t.Helper()
	t.Setenv("REPLACEARR_CONFIG_DIR", t.TempDir())
	cfg := config.Load()
	store, err := db.Open(cfg.DatabasePath)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return NewHandler(store, cfg, nil)
}

func TestLidarrRoutes(t *testing.T) {
	h := newTestHandler(t)

	// System status
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/lidarr/api/v1/system/status", nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("status: %d", rr.Code)
	}

	// Create artist
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest(http.MethodPost, "/lidarr/api/v1/artist", bytes.NewBufferString(`{"title":"Radiohead","musicBrainzId":"a74b1b7f-71a5-4011-9441-d0b5e4122711"}`)))
	if rr.Code != http.StatusCreated {
		t.Fatalf("create artist: %d %s", rr.Code, rr.Body.String())
	}
	var created struct{ ID int64 `json:"id"` }
	_ = json.Unmarshal(rr.Body.Bytes(), &created)

	// Bad JSON
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest(http.MethodPost, "/lidarr/api/v1/artist", bytes.NewBufferString(`{bad`)))
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", rr.Code)
	}

	// Get artist + not found
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, fmt.Sprintf("/lidarr/api/v1/artist/%d", created.ID), nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("get artist: %d", rr.Code)
	}
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/lidarr/api/v1/artist/999999", nil))
	if rr.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", rr.Code)
	}

	// List endpoints
	for _, ep := range []string{
		"/lidarr/api/v1/artist",
		fmt.Sprintf("/lidarr/api/v1/album?artistId=%d", created.ID),
		fmt.Sprintf("/lidarr/api/v1/track?artistId=%d", created.ID),
		"/lidarr/api/v1/qualityprofile",
		"/lidarr/api/v1/rootfolder",
		"/lidarr/api/v1/tag",
		"/lidarr/api/v1/queue",
		"/lidarr/api/v1/history",
	} {
		rr = httptest.NewRecorder()
		h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, ep, nil))
		if rr.Code != http.StatusOK {
			t.Errorf("GET %s: %d %s", ep, rr.Code, rr.Body.String())
		}
	}

	// Delete artist (with deleteFiles=true) + not found
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest(http.MethodDelete, fmt.Sprintf("/lidarr/api/v1/artist/%d?deleteFiles=true", created.ID), nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("delete artist: %d %s", rr.Code, rr.Body.String())
	}
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest(http.MethodDelete, "/lidarr/api/v1/artist/999999", nil))
	if rr.Code != http.StatusNotFound {
		t.Fatalf("expected 404 on missing delete, got %d", rr.Code)
	}

	// Unknown route
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/lidarr/api/v1/unknown", nil))
	if rr.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", rr.Code)
	}
}
