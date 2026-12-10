package readarr

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestReadarrErrorBranches(t *testing.T) {
	h := newTestHandler(t)

	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/readarr/api/v1/", nil))
	if rr.Code != http.StatusNotFound {
		t.Fatalf("empty path: %d %s", rr.Code, rr.Body.String())
	}

	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest(http.MethodPost, "/readarr/api/v1/author", bytes.NewBufferString(`{}`)))
	if rr.Code != http.StatusInternalServerError {
		t.Fatalf("create without title: %d %s", rr.Code, rr.Body.String())
	}

	if err := h.store.Close(); err != nil {
		t.Fatalf("close store: %v", err)
	}
	for _, ep := range []string{
		"/readarr/api/v1/author",
		"/readarr/api/v1/book?authorId=1",
		"/readarr/api/v1/edition?bookId=1",
		"/readarr/api/v1/qualityprofile",
		"/readarr/api/v1/tag",
	} {
		rr = httptest.NewRecorder()
		h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, ep, nil))
		if rr.Code != http.StatusInternalServerError {
			t.Errorf("GET %s after close: %d %s", ep, rr.Code, rr.Body.String())
		}
	}
}
