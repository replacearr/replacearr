package readarr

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

func TestReadarrRoutes(t *testing.T) {
	h := newTestHandler(t)

	// System status
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/readarr/api/v1/system/status", nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("status: %d", rr.Code)
	}

	// Create author
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest(http.MethodPost, "/readarr/api/v1/author", bytes.NewBufferString(`{"title":"Ursula K. Le Guin","openLibraryId":"OL31574A"}`)))
	if rr.Code != http.StatusCreated {
		t.Fatalf("create author: %d %s", rr.Code, rr.Body.String())
	}
	var created struct{ ID int64 `json:"id"` }
	_ = json.Unmarshal(rr.Body.Bytes(), &created)

	// Bad JSON
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest(http.MethodPost, "/readarr/api/v1/author", bytes.NewBufferString(`{bad`)))
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", rr.Code)
	}

	// Get author + not found
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, fmt.Sprintf("/readarr/api/v1/author/%d", created.ID), nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("get author: %d", rr.Code)
	}
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/readarr/api/v1/author/999999", nil))
	if rr.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", rr.Code)
	}

	// List endpoints
	for _, ep := range []string{
		"/readarr/api/v1/author",
		fmt.Sprintf("/readarr/api/v1/book?authorId=%d", created.ID),
		"/readarr/api/v1/edition?bookId=1",
		"/readarr/api/v1/qualityprofile",
		"/readarr/api/v1/rootfolder",
		"/readarr/api/v1/tag",
		"/readarr/api/v1/queue",
		"/readarr/api/v1/history",
	} {
		rr = httptest.NewRecorder()
		h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, ep, nil))
		if rr.Code != http.StatusOK {
			t.Errorf("GET %s: %d %s", ep, rr.Code, rr.Body.String())
		}
	}

	// Delete author
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest(http.MethodDelete, fmt.Sprintf("/readarr/api/v1/author/%d", created.ID), nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("delete author: %d", rr.Code)
	}

	// Unknown route
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/readarr/api/v1/unknown", nil))
	if rr.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", rr.Code)
	}
}
