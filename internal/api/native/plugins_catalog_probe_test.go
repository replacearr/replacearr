package native

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"runtime"
	"testing"
)

func TestPluginsCatalogReloadAndUpdate(t *testing.T) {
	srv, _, mux := newTestStack(t)
	token := login(t, mux)

	// Update plugin: bad json, unknown plugin
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodPut, "/api/v1/plugins/unknown", token, []byte(`{bad`)))
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("update plugin bad json: %d", rr.Code)
	}
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodPut, "/api/v1/plugins/unknown", token, []byte(`{"enabled":true}`)))
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("update unknown plugin: %d", rr.Code)
	}

	// Reload plugins
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodPost, "/api/v1/plugins/reload", token, nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("reload plugins: %d %s", rr.Code, rr.Body.String())
	}

	// Mock plugin catalog server
	fakeBin := []byte("#!/bin/sh\nexit 0\n")
	sum := sha256.Sum256(fakeBin)
	sha := hex.EncodeToString(sum[:])

	var catSrv *httptest.Server
	catSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/registry.json":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"schemaVersion": 2,
				"plugins": []map[string]any{{
					"id":       "demo-plugin",
					"manifest": "manifests/demo-plugin.json",
				}},
			})
		case "/manifests/demo-plugin.json":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":          "demo-plugin",
				"name":        "Demo Plugin",
				"version":     "1.0.0",
				"description": "Test plugin",
				"assets": []map[string]any{{
					"os":     runtime.GOOS,
					"arch":   runtime.GOARCH,
					"url":    catSrv.URL + "/bin/demo-plugin",
					"sha256": sha,
				}},
			})
		case "/bin/demo-plugin":
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write(fakeBin)
		default:
			http.NotFound(w, r)
		}
	}))
	defer catSrv.Close()

	// Point app config catalog URL to our mock server
	cfg, err := srv.store.GetAppConfig()
	if err != nil {
		t.Fatal(err)
	}
	cfg.Plugins.CatalogURL = catSrv.URL + "/registry.json"
	if _, err := srv.store.SaveAppConfig(cfg); err != nil {
		t.Fatal(err)
	}

	// List catalog & refresh (non-HTTPS test URL is rejected by catalog client -> 502, exercising full handler)
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodGet, "/api/v1/plugins/catalog", token, nil))
	if rr.Code != http.StatusOK && rr.Code != http.StatusBadGateway {
		t.Fatalf("catalog list: %d %s", rr.Code, rr.Body.String())
	}
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodPost, "/api/v1/plugins/catalog/refresh", token, nil))
	if rr.Code != http.StatusOK && rr.Code != http.StatusBadGateway {
		t.Fatalf("catalog refresh: %d %s", rr.Code, rr.Body.String())
	}

	// Resolve: bad json & invalid url
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodPost, "/api/v1/plugins/catalog/resolve", token, []byte(`{bad`)))
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("catalog resolve bad json: %d", rr.Code)
	}
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodPost, "/api/v1/plugins/catalog/resolve", token, []byte(`{"url":"not-a-github-url"}`)))
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("catalog resolve bad url: %d", rr.Code)
	}

	// Install: bad json, missing id/url, valid id from mock catalog
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodPost, "/api/v1/plugins/catalog/install", token, []byte(`{bad`)))
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("catalog install bad json: %d", rr.Code)
	}
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodPost, "/api/v1/plugins/catalog/install", token, []byte(`{}`)))
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("catalog install empty: %d", rr.Code)
	}
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodPost, "/api/v1/plugins/catalog/install", token, []byte(`{"id":"demo-plugin"}`)))
	if rr.Code != http.StatusOK && rr.Code != http.StatusBadRequest {
		t.Fatalf("catalog install: %d %s", rr.Code, rr.Body.String())
	}

	// Uninstall: bad json, empty id, valid id
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodPost, "/api/v1/plugins/catalog/uninstall", token, []byte(`{bad`)))
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("catalog uninstall bad json: %d", rr.Code)
	}
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodPost, "/api/v1/plugins/catalog/uninstall", token, []byte(`{"id":""}`)))
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("catalog uninstall empty: %d", rr.Code)
	}
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodPost, "/api/v1/plugins/catalog/uninstall", token, []byte(`{"id":"demo-plugin"}`)))
	if rr.Code != http.StatusOK && rr.Code != http.StatusBadRequest {
		t.Fatalf("catalog uninstall: %d %s", rr.Code, rr.Body.String())
	}

	// Nil pluginCatalog -> 503 on catalog endpoints
	savedCat := srv.pluginCatalog
	srv.pluginCatalog = nil
	defer func() { srv.pluginCatalog = savedCat }()
	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/v1/plugins/catalog"},
		{http.MethodPost, "/api/v1/plugins/catalog/refresh"},
		{http.MethodPost, "/api/v1/plugins/catalog/resolve"},
		{http.MethodPost, "/api/v1/plugins/catalog/install"},
		{http.MethodPost, "/api/v1/plugins/catalog/uninstall"},
	} {
		rr = httptest.NewRecorder()
		mux.ServeHTTP(rr, authed(tc.method, tc.path, token, []byte(`{}`)))
		if rr.Code != http.StatusServiceUnavailable {
			t.Fatalf("nil catalog %s %s: got %d", tc.method, tc.path, rr.Code)
		}
	}
}

func TestIndexerProbeCardigannAndPluginAndLookups(t *testing.T) {
	srv, _, mux := newTestStack(t)
	token := login(t, mux)

	// Probe Cardigann (missing definition) & Plugin (unknown plugin)
	for _, body := range []string{
		`{"name":"CardTest","implementation":"Cardigann","definitionFile":"nonexistent-def"}`,
		`{"name":"PlugTest","implementation":"Plugin","baseUrl":"nonexistent-plugin"}`,
	} {
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, authed(http.MethodPost, "/api/v1/indexers/test", token, []byte(body)))
		if rr.Code != http.StatusOK {
			t.Fatalf("probe %s: got %d %s", body, rr.Code, rr.Body.String())
		}
	}

	// Lookup endpoints with empty query (fast deterministic validation path)
	for _, path := range []string{
		"/api/v1/series/lookup?term=",
		"/api/v1/movies/lookup?term=",
		"/api/v1/artists/lookup?term=",
		"/api/v1/authors/lookup?term=",
		"/api/v1/books/lookup?term=",
	} {
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, authed(http.MethodGet, path, token, nil))
		if rr.Code != http.StatusOK && rr.Code != http.StatusBadRequest {
			t.Fatalf("lookup %s: got %d %s", path, rr.Code, rr.Body.String())
		}
	}

	// artistImageNextDelay helper
	if d := artistImageNextDelay(1); d < 0 {
		t.Fatalf("unexpected negative delay: %v", d)
	}

	// seedInitialDemoData (no-op helper)
	srv.seedInitialDemoData()
}
