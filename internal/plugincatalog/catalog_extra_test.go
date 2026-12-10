package plugincatalog

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestClientAccessorsAndCache(t *testing.T) {
	var nilClient *Client
	if nilClient.CatalogURL() != DefaultCatalogURL {
		t.Fatalf("nil CatalogURL = %q", nilClient.CatalogURL())
	}
	if nilClient.PluginDir() != "" {
		t.Fatalf("nil PluginDir = %q", nilClient.PluginDir())
	}
	nilClient.SetCatalogURL("https://example.com/r.json")
	nilClient.Invalidate()
	if _, err := nilClient.Fetch(context.Background(), false); err == nil {
		t.Fatal("nil Fetch should error")
	}
	if err := nilClient.Install(context.Background(), "demo"); err == nil {
		t.Fatal("nil Install should error")
	}
	if _, err := nilClient.InstallFromURL(context.Background(), "o/r"); err == nil {
		t.Fatal("nil InstallFromURL should error")
	}
	if _, err := nilClient.ResolveGitHub(context.Background(), "o/r"); err == nil {
		t.Fatal("nil ResolveGitHub should error")
	}
	if err := nilClient.Uninstall("demo"); err == nil {
		t.Fatal("nil Uninstall should error")
	}

	c := New("", "/tmp/plugins")
	if c.CatalogURL() != DefaultCatalogURL {
		t.Fatalf("default CatalogURL = %q", c.CatalogURL())
	}
	if c.PluginDir() != "/tmp/plugins" {
		t.Fatalf("PluginDir = %q", c.PluginDir())
	}

	// Setting same URL is a no-op and preserves cache.
	c.cached = &Index{SchemaVersion: SchemaVersion}
	c.cachedAt = time.Now()
	c.SetCatalogURL("")
	if c.cached == nil {
		t.Fatal("expected cache preserved when URL unchanged")
	}

	// Changing URL clears cache.
	c.SetCatalogURL("https://example.com/custom.json")
	if c.CatalogURL() != "https://example.com/custom.json" {
		t.Fatalf("updated CatalogURL = %q", c.CatalogURL())
	}
	if c.cached != nil {
		t.Fatal("expected cache cleared when URL changed")
	}

	// Invalidate clears cache.
	c.cached = &Index{SchemaVersion: SchemaVersion}
	c.cachedAt = time.Now()
	c.Invalidate()
	if c.cached != nil || !c.cachedAt.IsZero() {
		t.Fatal("expected Invalidate to clear cache")
	}

	if got := c.resolvedManifestURL("missing"); got != "" {
		t.Fatalf("resolvedManifestURL missing = %q", got)
	}
}

func TestFetchStaleFallbackAndForceError(t *testing.T) {
	fail := false
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if fail {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		_ = json.NewEncoder(w).Encode(Index{
			SchemaVersion: LegacySchemaV1,
			Plugins: []Plugin{{
				ID:      "p1",
				Version: "1.0.0",
				Assets:  []Asset{{GOOS: "linux", GOARCH: "amd64", URL: "https://x/a", SHA256: "aa"}},
			}},
		})
	}))
	defer srv.Close()

	c := New(srv.URL+"/index.json", t.TempDir())
	c.httpClient = srv.Client()

	idx, err := c.Fetch(context.Background(), false)
	if err != nil || len(idx.Plugins) != 1 {
		t.Fatalf("initial Fetch: %v %+v", err, idx)
	}

	// Expire cache and trigger server error -> !force returns stale cache.
	fail = true
	c.mu.Lock()
	c.cachedAt = time.Now().Add(-time.Hour)
	c.mu.Unlock()

	stale, err := c.Fetch(context.Background(), false)
	if err != nil || stale == nil || len(stale.Plugins) != 1 {
		t.Fatalf("expected stale cache on non-force error, got %+v err=%v", stale, err)
	}

	// force=true returns error even when cached.
	if _, err := c.Fetch(context.Background(), true); err == nil {
		t.Fatal("expected error on force Fetch")
	}
}

func TestResolveGitHubAndInstallFromURL(t *testing.T) {
	payload := []byte("#!/bin/sh\necho ok\n")
	sum := sha256.Sum256(payload)
	digest := hex.EncodeToString(sum[:])

	manifest := Plugin{
		ID:      "gh-plugin",
		Name:    "GH Plugin",
		Version: "1.3.0",
		Assets: []Asset{{
			GOOS:   runtime.GOOS,
			GOARCH: runtime.GOARCH,
			URL:    "https://github.com/acme/plugin-gh/releases/download/v1.3.0/gh-plugin",
			SHA256: digest,
			Size:   int64(len(payload)),
		}},
	}
	manifestBytes, _ := json.Marshal(manifest)

	c := New("", t.TempDir())
	c.httpClient = &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			switch r.URL.String() {
			case "https://github.com/acme/plugin-gh/releases/latest/download/plugin.json":
				// Simulate redirect final URL on resp.Request.URL
				finalReq := r.Clone(r.Context())
				finalReq.URL, _ = url.Parse("https://github.com/acme/plugin-gh/releases/download/v1.3.0/plugin.json")
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(bytes.NewReader(manifestBytes)),
					Request:    finalReq,
				}, nil
			case "https://github.com/acme/plugin-gh/releases/download/v1.3.0/plugin.json":
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(bytes.NewReader(manifestBytes)),
					Request:    r,
				}, nil
			case "https://github.com/acme/plugin-gh/releases/download/v1.3.0/gh-plugin":
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(bytes.NewReader(payload)),
					Request:    r,
				}, nil
			default:
				return &http.Response{
					StatusCode: http.StatusNotFound,
					Body:       io.NopCloser(strings.NewReader("not found")),
					Request:    r,
				}, nil
			}
		}),
	}

	// Resolve latest (untagged) -> pins to v1.3.0 URL.
	res, err := c.ResolveGitHub(context.Background(), "acme/plugin-gh")
	if err != nil {
		t.Fatalf("ResolveGitHub latest: %v", err)
	}
	if res.ManifestURL != "https://github.com/acme/plugin-gh/releases/download/v1.3.0/plugin.json" {
		t.Fatalf("unexpected pinned ManifestURL: %q", res.ManifestURL)
	}

	// Resolve tagged + InstallFromURL.
	p, err := c.InstallFromURL(context.Background(), "https://github.com/acme/plugin-gh/releases/tag/v1.3.0")
	if err != nil {
		t.Fatalf("InstallFromURL: %v", err)
	}
	if p.ID != "gh-plugin" {
		t.Fatalf("installed plugin ID = %q", p.ID)
	}
	if _, err := os.Stat(BinaryPath(c.pluginDir, "gh-plugin")); err != nil {
		t.Fatalf("installed binary missing: %v", err)
	}

	// Invalid URL fails.
	if _, err := c.InstallFromURL(context.Background(), "https://gitlab.com/acme/plugin-gh"); err == nil {
		t.Fatal("expected error for non-github URL")
	}
}

func TestListWithOriginOnlyInstalls(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/registry.json", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(Registry{
			SchemaVersion: SchemaVersion,
			Plugins:       []RegistryEntry{{ID: "curated-one", Manifest: "manifests/curated-one.json"}},
		})
	})
	mux.HandleFunc("/manifests/curated-one.json", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(Plugin{
			ID:      "curated-one",
			Name:    "Curated",
			Version: "1.0.0",
			Assets:  []Asset{{GOOS: runtime.GOOS, GOARCH: runtime.GOARCH, URL: "https://x/a", SHA256: "aa"}},
		})
	})
	mux.HandleFunc("/manifests/gh-ok.json", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(Plugin{
			ID:      "gh-ok",
			Name:    "GH OK",
			Version: "2.0.0",
			Assets:  []Asset{{GOOS: runtime.GOOS, GOARCH: runtime.GOARCH, URL: "https://x/b", SHA256: "bb"}},
		})
	})
	mux.HandleFunc("/manifests/gh-fail.json", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	})
	srv := httptest.NewTLSServer(mux)
	defer srv.Close()

	dir := t.TempDir()
	// Write origins: one healthy, one failing manifest fetch, one not in installed list.
	_ = WriteOrigin(dir, Origin{
		ID:               "gh-ok",
		Source:           OriginGitHub,
		RepoURL:          "https://github.com/o/gh-ok",
		ManifestURL:      srv.URL + "/manifests/gh-ok.json",
		InstalledVersion: "1.0.0",
	})
	_ = WriteOrigin(dir, Origin{
		ID:               "gh-fail",
		Source:           OriginGitHub,
		RepoURL:          "https://github.com/o/gh-fail",
		ManifestURL:      srv.URL + "/manifests/gh-fail.json",
		InstalledVersion: "0.9.0",
	})
	_ = WriteOrigin(dir, Origin{
		ID:               "gh-uninstalled",
		Source:           OriginGitHub,
		RepoURL:          "https://github.com/o/gh-uninstalled",
		ManifestURL:      srv.URL + "/manifests/gh-ok.json",
		InstalledVersion: "1.0.0",
	})

	c := New(srv.URL+"/registry.json", dir)
	c.httpClient = srv.Client()

	entries, err := c.List(context.Background(), []InstalledInfo{
		{ID: "gh-ok", Version: "1.0.0"},
		{ID: "gh-fail", Version: "0.9.0"},
	}, true)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(entries) != 3 {
		t.Fatalf("expected 3 entries (curated + gh-ok + gh-fail stub), got %d: %+v", len(entries), entries)
	}
	byID := map[string]CatalogEntry{}
	for _, e := range entries {
		byID[e.ID] = e
	}
	if byID["curated-one"].ManifestURL == "" {
		t.Fatal("expected curated-one ManifestURL populated from registry")
	}
	if !byID["gh-ok"].Installed || !byID["gh-ok"].UpdateAvailable || !byID["gh-ok"].HasPlatformAsset {
		t.Fatalf("unexpected gh-ok entry: %+v", byID["gh-ok"])
	}
	if !byID["gh-fail"].Installed || !strings.Contains(byID["gh-fail"].Description, "https://github.com/o/gh-fail") {
		t.Fatalf("unexpected gh-fail stub: %+v", byID["gh-fail"])
	}
}

func TestInstallPluginErrorPaths(t *testing.T) {
	payload := []byte("hello-plugin")
	sum := sha256.Sum256(payload)
	digest := hex.EncodeToString(sum[:])

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok":
			_, _ = w.Write(payload)
		case "/status500":
			w.WriteHeader(http.StatusInternalServerError)
		case "/huge":
			_, _ = w.Write(bytes.Repeat([]byte("a"), 2<<20))
		}
	}))
	defer srv.Close()

	// Empty pluginDir
	cEmpty := New(srv.URL+"/r.json", "")
	if err := cEmpty.installPlugin(context.Background(), Plugin{ID: "demo"}, Origin{}); err == nil {
		t.Fatal("expected empty pluginDir error")
	}

	c := New(srv.URL+"/r.json", t.TempDir())
	c.httpClient = srv.Client()

	// Invalid ID
	if err := c.installPlugin(context.Background(), Plugin{ID: "Bad_ID"}, Origin{}); err == nil {
		t.Fatal("expected invalid ID error")
	}
	// Missing platform asset
	if err := c.installPlugin(context.Background(), Plugin{ID: "demo", Assets: []Asset{{GOOS: "plan9", GOARCH: "mips"}}}, Origin{}); err == nil {
		t.Fatal("expected missing platform asset error")
	}
	// Missing sha256
	if err := c.installPlugin(context.Background(), Plugin{ID: "demo", Assets: []Asset{{GOOS: runtime.GOOS, GOARCH: runtime.GOARCH, URL: srv.URL + "/ok"}}}, Origin{}); err == nil {
		t.Fatal("expected missing sha256 error")
	}
	// Non-HTTPS asset URL
	if err := c.installPlugin(context.Background(), Plugin{ID: "demo", Assets: []Asset{{GOOS: runtime.GOOS, GOARCH: runtime.GOARCH, URL: "http://example.com/ok", SHA256: digest}}}, Origin{}); err == nil {
		t.Fatal("expected non-HTTPS asset URL error")
	}
	// HTTP 500
	if err := c.installPlugin(context.Background(), Plugin{ID: "demo", Assets: []Asset{{GOOS: runtime.GOOS, GOARCH: runtime.GOARCH, URL: srv.URL + "/status500", SHA256: digest}}}, Origin{}); err == nil {
		t.Fatal("expected HTTP 500 error")
	}
	// Size mismatch
	if err := c.installPlugin(context.Background(), Plugin{ID: "demo", Assets: []Asset{{GOOS: runtime.GOOS, GOARCH: runtime.GOARCH, URL: srv.URL + "/ok", SHA256: digest, Size: 999}}}, Origin{}); err == nil {
		t.Fatal("expected size mismatch error")
	}
	// Exceeds size limit (asset.Size=10 => limit=10+1MiB, /huge is 2MiB)
	if err := c.installPlugin(context.Background(), Plugin{ID: "demo", Assets: []Asset{{GOOS: runtime.GOOS, GOARCH: runtime.GOARCH, URL: srv.URL + "/huge", SHA256: digest, Size: 10}}}, Origin{}); err == nil {
		t.Fatal("expected exceeds size limit error")
	}
	// SHA256 mismatch
	if err := c.installPlugin(context.Background(), Plugin{ID: "demo", Assets: []Asset{{GOOS: runtime.GOOS, GOARCH: runtime.GOARCH, URL: srv.URL + "/ok", SHA256: "deadbeef", Size: int64(len(payload))}}}, Origin{}); err == nil {
		t.Fatal("expected sha256 mismatch error")
	}
	// Install invalid ID / not found
	if err := c.Install(context.Background(), "Bad_ID"); err == nil {
		t.Fatal("expected Install invalid ID error")
	}
	c.cached = &Index{SchemaVersion: SchemaVersion}
	c.cachedAt = time.Now()
	if err := c.Install(context.Background(), "not-in-catalog"); err == nil {
		t.Fatal("expected Install not found error")
	}
	// Uninstall invalid ID & nonexistent
	if err := c.Uninstall("Bad_ID"); err == nil {
		t.Fatal("expected Uninstall invalid ID error")
	}
	if err := c.Uninstall("missing-plugin"); err != nil {
		t.Fatalf("Uninstall missing should succeed: %v", err)
	}
}

func TestDownloadCatalogAndManifestValidationErrors(t *testing.T) {
	cases := []struct {
		name    string
		handler http.HandlerFunc
	}{
		{
			name: "invalid json",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte("{bad"))
			},
		},
		{
			name: "unsupported schemaVersion",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(`{"schemaVersion":99}`))
			},
		},
		{
			name: "legacy v1 invalid plugin id",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				_ = json.NewEncoder(w).Encode(Index{
					SchemaVersion: LegacySchemaV1,
					Plugins:       []Plugin{{ID: "BAD_ID"}},
				})
			},
		},
		{
			name: "v2 invalid entry id",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				_ = json.NewEncoder(w).Encode(Registry{
					SchemaVersion: SchemaVersion,
					Plugins:       []RegistryEntry{{ID: "BAD_ID", Manifest: "manifests/bad.json"}},
				})
			},
		},
		{
			name: "v2 invalid manifest ref",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				_ = json.NewEncoder(w).Encode(Registry{
					SchemaVersion: SchemaVersion,
					Plugins:       []RegistryEntry{{ID: "good-id", Manifest: "../evil.json"}},
				})
			},
		},
		{
			name: "v2 manifest id mismatch",
			handler: func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "registry.json") {
					_ = json.NewEncoder(w).Encode(Registry{
						SchemaVersion: SchemaVersion,
						Plugins:       []RegistryEntry{{ID: "good-id", Manifest: "manifests/other.json"}},
					})
					return
				}
				_ = json.NewEncoder(w).Encode(Plugin{
					ID:      "other-id",
					Version: "1.0.0",
					Assets:  []Asset{{GOOS: "linux", GOARCH: "amd64", URL: "https://x/a", SHA256: "aa"}},
				})
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewTLSServer(tc.handler)
			defer srv.Close()
			c := New(srv.URL+"/registry.json", t.TempDir())
			c.httpClient = srv.Client()
			if _, err := c.Fetch(context.Background(), true); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}

	// fetchPluginManifestPinned validation errors
	manifestCases := []struct {
		name   string
		status int
		body   string
	}{
		{name: "http 404", status: http.StatusNotFound, body: "nope"},
		{name: "bad json", status: http.StatusOK, body: "{bad"},
		{name: "bad id", status: http.StatusOK, body: `{"id":"BAD_ID","version":"1.0.0","assets":[{"goos":"linux","goarch":"amd64"}]}`},
		{name: "missing version", status: http.StatusOK, body: `{"id":"good-id","assets":[{"goos":"linux","goarch":"amd64"}]}`},
		{name: "missing assets", status: http.StatusOK, body: `{"id":"good-id","version":"1.0.0","assets":[]}`},
	}
	for _, tc := range manifestCases {
		t.Run("manifest_"+tc.name, func(t *testing.T) {
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			c := New(srv.URL+"/registry.json", t.TempDir())
			c.httpClient = srv.Client()
			if _, _, err := c.fetchPluginManifestPinned(context.Background(), srv.URL+"/m.json"); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}

	// Non-HTTPS manifest URL and transport error
	cErr := New("https://example.com/r.json", t.TempDir())
	cErr.httpClient = &http.Client{
		Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return nil, errors.New("boom")
		}),
	}
	if _, _, err := cErr.fetchPluginManifestPinned(context.Background(), "http://example.com/m.json"); err == nil {
		t.Fatal("expected non-HTTPS manifest error")
	}
	if _, _, err := cErr.fetchPluginManifestPinned(context.Background(), "https://example.com/m.json"); err == nil {
		t.Fatal("expected transport error")
	}
}

func TestHelpers_ResolveManifestRef_SameOrigin_Version_RequireHTTPS(t *testing.T) {
	// Empty manifest
	if _, err := resolveManifestRef("https://example.com/registry.json", ""); err == nil {
		t.Fatal("expected empty manifest error")
	}
	// Non-HTTPS absolute manifest
	if _, err := resolveManifestRef("https://example.com/registry.json", "http://example.com/m.json"); err == nil {
		t.Fatal("expected non-HTTPS absolute manifest error")
	}
	// Same-origin non-github absolute manifest
	got, err := resolveManifestRef("https://plugins.example.com/registry.json", "https://plugins.example.com/manifests/a.json")
	if err != nil || got != "https://plugins.example.com/manifests/a.json" {
		t.Fatalf("same-origin non-github: got=%q err=%v", got, err)
	}
	// Same-origin raw.githubusercontent.com same owner/repo
	got, err = resolveManifestRef(
		"https://raw.githubusercontent.com/replacearr/replacearr-plugins/main/registry.json",
		"https://raw.githubusercontent.com/replacearr/replacearr-plugins/main/manifests/a.json",
	)
	if err != nil || !strings.HasSuffix(got, "/manifests/a.json") {
		t.Fatalf("same-origin raw github: got=%q err=%v", got, err)
	}
	// raw.githubusercontent.com different repo
	if _, err := resolveManifestRef(
		"https://raw.githubusercontent.com/replacearr/replacearr-plugins/main/registry.json",
		"https://raw.githubusercontent.com/replacearr/other-repo/main/manifests/a.json",
	); err == nil {
		t.Fatal("expected different raw github repo rejection")
	}
	// raw.githubusercontent.com short path
	if _, err := resolveManifestRef(
		"https://raw.githubusercontent.com/onlyone",
		"https://raw.githubusercontent.com/onlyone",
	); err == nil {
		t.Fatal("expected short raw github path rejection")
	}
	// Leading slash relative path
	if _, err := resolveManifestRef("https://example.com/registry.json", "/abs.json"); err == nil {
		t.Fatal("expected leading slash rejection")
	}
	// Relative path against non-HTTPS catalogURL
	if _, err := resolveManifestRef("http://example.com/registry.json", "manifests/a.json"); err == nil {
		t.Fatal("expected non-HTTPS resolved manifest rejection")
	}

	// preferPinnedReleaseURL
	if got := preferPinnedReleaseURL("", "https://example.com/req"); got != "https://example.com/req" {
		t.Fatalf("empty finalURL: got %q", got)
	}
	if got := preferPinnedReleaseURL("https://github.com/o/r/releases/download/v1.0.0/plugin.json", "https://github.com/o/r/releases/latest/download/plugin.json"); !strings.Contains(got, "v1.0.0") {
		t.Fatalf("pinned release url: got %q", got)
	}

	// requireHTTPS
	if err := requireHTTPS("https:///nohost"); err == nil {
		t.Fatal("expected empty host error")
	}

	// validatePluginID
	if err := validatePluginID(""); err == nil {
		t.Fatal("expected empty id error")
	}
	if err := validatePluginID("UpperCase"); err == nil {
		t.Fatal("expected uppercase id error")
	}

	// versionGreater / versionParts
	if versionGreater("1.0.0", "1.2.0") {
		t.Fatal("1.0.0 should not be greater than 1.2.0")
	}
	if !versionGreater("v1.0.1-rc1", "1.0") {
		t.Fatal("v1.0.1-rc1 should be greater than 1.0")
	}
	if versionGreater("1.0a", "1.0") {
		t.Fatal("1.0a should equal 1.0")
	}
}
