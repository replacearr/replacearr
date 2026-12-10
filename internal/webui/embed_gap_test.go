package webui

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestEmbeddedAssetAndMissingIndex(t *testing.T) {
	sub, err := fs.Sub(distFS, "dist")
	if err != nil {
		t.Fatal(err)
	}
	var asset string
	err = fs.WalkDir(sub, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || path == "index.html" || asset != "" || strings.HasPrefix(path, ".") {
			return nil
		}
		info, err := d.Info()
		if err != nil || info.Size() == 0 {
			return nil
		}
		asset = path
		return fs.SkipAll
	})
	if err != nil {
		t.Fatal(err)
	}
	if asset == "" {
		t.Fatal("expected an embedded asset besides index.html")
	}

	h := NewHandler()
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/"+asset, nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("asset %s status %d", asset, rr.Code)
	}
	if rr.Body.Len() == 0 {
		t.Fatal("expected asset body")
	}

	rr = httptest.NewRecorder()
	serveIndex(rr, httptest.NewRequest(http.MethodGet, "/", nil), fstest.MapFS{})
	if rr.Code != http.StatusNotFound {
		t.Fatalf("missing index status %d", rr.Code)
	}
	if rr.Body.Len() == 0 {
		t.Fatal("expected error body")
	}
}
