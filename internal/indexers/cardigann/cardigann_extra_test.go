package cardigann

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	cdefinition "github.com/Kcchouette/cardigann-go/definition"
	tmpl "github.com/Kcchouette/cardigann-go/template"

	"github.com/replacearr/replacearr/internal/domain"
)

func TestFieldFiltersEdgeCases(t *testing.T) {
	// parseBytes edge cases
	for _, tc := range []struct {
		in   string
		want string
	}{
		{"", "0"},
		{"   ", "0"},
		{"abc", "0"},
		{".", "0"},
		{"512 B", "512"},
	} {
		got, err := parseBytes(tc.in, nil)
		if err != nil || got != tc.want {
			t.Errorf("parseBytes(%q) = %q, %v; want %q", tc.in, got, err, tc.want)
		}
	}

	// normalizeDate edge cases
	if got, err := normalizeDate("  ", nil); err != nil || got != "" {
		t.Fatalf("empty normalizeDate = %q, %v", got, err)
	}
	if got, err := normalizeDate("1609459200000", nil); err != nil || !strings.HasPrefix(got, "2021-01-01T00:00:00Z") {
		t.Fatalf("millis normalizeDate = %q, %v", got, err)
	}
	if got, err := normalizeDate("0", nil); err != nil || got != "0" {
		t.Fatalf("zero normalizeDate = %q, %v", got, err)
	}
	if got, err := normalizeDate("9999999999999999999999999", nil); err != nil || got != "9999999999999999999999999" {
		t.Fatalf("overflow normalizeDate = %q, %v", got, err)
	}
	if got, err := normalizeDate("2021-01-01T00:00:00Z", nil); err != nil || got != "2021-01-01T00:00:00Z" {
		t.Fatalf("rfc3339 normalizeDate = %q, %v", got, err)
	}
	if got, err := normalizeDate("yesterday", nil); err != nil || got != "yesterday" {
		t.Fatalf("unknown normalizeDate = %q, %v", got, err)
	}

	if isAllDigits("") {
		t.Fatal("empty string should not be all digits")
	}

	// appendFilter deduplication
	steps := []cdefinition.FilterStep{{Name: "parsebytes"}}
	steps = appendFilter(steps, "PARSEBYTES")
	if len(steps) != 1 {
		t.Fatalf("expected no duplicate filter, got %d", len(steps))
	}
}

func TestLoaderAndParseDefinitionFileEdgeCases(t *testing.T) {
	// Fallback respects limit
	limited, err := LoadDefinitions(filepath.Join(t.TempDir(), "missing"), 2)
	if err != nil || len(limited) != 2 {
		t.Fatalf("fallback limit=2: len=%d err=%v", len(limited), err)
	}

	// Missing file and invalid YAML
	if _, err := ParseDefinitionFile(filepath.Join(t.TempDir(), "nope.yml")); err == nil {
		t.Fatal("expected error for missing file")
	}
	dir := t.TempDir()
	badPath := filepath.Join(dir, "bad.yml")
	if err := os.WriteFile(badPath, []byte(":\t:invalid: [yaml"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ParseDefinitionFile(badPath); err == nil {
		t.Fatal("expected error for invalid YAML")
	}

	// Minimal YAML triggers all default field assignments
	minPath := filepath.Join(dir, "minimal.yaml")
	if err := os.WriteFile(minPath, []byte("description: minimal only\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	def, err := ParseDefinitionFile(minPath)
	if err != nil {
		t.Fatalf("ParseDefinitionFile minimal: %v", err)
	}
	if def.ID != "minimal" || def.Name != "minimal" || def.Type != "public" || def.Language != "en-US" || def.Encoding != "UTF-8" {
		t.Fatalf("unexpected defaults: %+v", def)
	}
	if def.Links == nil || def.Caps == nil || def.Settings == nil {
		t.Fatalf("expected non-nil slices/maps: %+v", def)
	}

	// LoadDefinitions skips subdirs, non-yaml, bad yaml, and enforces limit.
	if err := os.MkdirAll(filepath.Join(dir, "subdir.yml"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "readme.txt"), []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "second.yml"), []byte("id: second\nname: Second\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	defs, err := LoadDefinitions(dir, 1)
	if err != nil || len(defs) != 1 {
		t.Fatalf("LoadDefinitions limit=1: len=%d err=%v", len(defs), err)
	}
}

func TestConfigFromDefinitionAndResolveDownloadURL(t *testing.T) {
	def := cdefinition.IndexerDefinition{
		Settings: []cdefinition.Setting{
			{Name: "", Default: "ignored"},
			{Name: "sort", Default: "created"},
			{Name: "emptydef", Default: ""},
		},
	}
	fields := []domain.ConfigField{
		{Name: "", Value: "ignored"},
		{Name: "nilval", Value: nil},
		{Name: "flag_true", Value: true},
		{Name: "flag_false", Value: false},
		{Name: "apikey", Value: "secret123"},
		{Name: "limit", Value: 50},
	}
	cfg := configFromDefinition(def, fields)
	if cfg["sort"] != "created" || cfg["flag_true"] != "true" || cfg["flag_false"] != "false" || cfg["apikey"] != "secret123" || cfg["limit"] != "50" {
		t.Fatalf("unexpected cfg: %+v", cfg)
	}
	if _, ok := cfg["nilval"]; ok {
		t.Fatal("nil field should be skipped")
	}

	// resolveDownloadURL edge cases
	if got := resolveDownloadURL("", "", "Title", "https://ex.example/"); got != "" {
		t.Fatalf("empty both = %q", got)
	}
	if got := resolveDownloadURL("https://cdn.example/f.torrent", "", "", "https://ex.example/"); got != "https://cdn.example/f.torrent" {
		t.Fatalf("absolute url = %q", got)
	}
	if got := resolveDownloadURL("", "urn:btih:ABCDEF", "", "https://ex.example/"); got != "magnet:?xt=urn:btih:abcdef" {
		t.Fatalf("urn prefix no title = %q", got)
	}
}

func TestSearchErrorsAndModes(t *testing.T) {
	dir := t.TempDir()

	// ResolveDefinitionPath errors
	if _, err := ResolveDefinitionPath(dir, ""); err == nil {
		t.Fatal("expected error for empty definitionFile")
	}
	if _, err := ResolveDefinitionPath(dir, "does-not-exist"); err == nil {
		t.Fatal("expected error for missing definition")
	}

	// Search with missing definition
	if _, err := Search(context.Background(), SearchRequest{
		DefinitionsDir: dir,
		DefinitionFile: "missing",
	}); err == nil {
		t.Fatal("expected error for missing definition")
	}

	// Search with invalid definition YAML
	if err := os.WriteFile(filepath.Join(dir, "broken.yml"), []byte(":\t[bad"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Search(context.Background(), SearchRequest{
		DefinitionsDir: dir,
		DefinitionFile: "broken",
	}); err == nil {
		t.Fatal("expected parse error for broken definition")
	}

	// Search with no baseURL and no def.Links
	noLinksYML := `
id: nolinks
name: NoLinks
type: public
encoding: UTF-8
caps:
  modes:
    search: [q]
search:
  paths:
    - path: /
  rows:
    selector: tr
  fields:
    title:
      selector: td
`
	if err := os.WriteFile(filepath.Join(dir, "nolinks.yml"), []byte(noLinksYML), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Search(context.Background(), SearchRequest{
		DefinitionsDir: dir,
		DefinitionFile: "nolinks",
		IndexerName:    "NoLinks",
	}); err == nil {
		t.Fatal("expected error when no base URL")
	}

	// Search with modes (tv, movie, music, book), Season/Episode, custom HTTPClient,
	// RequestDelay, future date, absurd seeders/leechers, and guid fallback.
	fullYML := `
id: fulltest
name: FullTest
type: public
encoding: UTF-8
requestdelay: 0.001
links:
  - https://example.invalid/
caps:
  modes:
    search: [q]
    tv-search: [q, season, ep]
    movie-search: [q]
    music-search: [q]
    book-search: [q]
settings: []
search:
  paths:
    - path: "search"
  rows:
    selector: tr
  fields:
    title:
      selector: td.title
    size:
      text: "500 MB"
    seeders:
      text: "9999999"
    leechers:
      text: "9999999"
    date:
      text: "2099-01-01T00:00:00Z"
`
	if err := os.WriteFile(filepath.Join(dir, "fulltest.yaml"), []byte(fullYML), 0o644); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<html><body><table><tr><td class="title">Future Show S01E02</td></tr></table></body></html>`))
	}))
	defer srv.Close()

	for _, mode := range []string{"tv", "movie", "music", "book"} {
		rels, err := Search(context.Background(), SearchRequest{
			DefinitionsDir: dir,
			DefinitionFile: "fulltest",
			BaseURL:        srv.URL, // no trailing slash
			IndexerID:      5,
			IndexerName:    "FullTest",
			Query:          "Future Show",
			Season:         1,
			Episode:        2,
			SearchMode:     mode,
			HTTPClient:     &http.Client{Transport: http.DefaultTransport, Timeout: 10 * time.Second},
		})
		if err != nil {
			t.Fatalf("Search mode=%s: %v", mode, err)
		}
		if len(rels) != 1 {
			t.Fatalf("Search mode=%s: len=%d", mode, len(rels))
		}
		if rels[0].Age != 0 {
			t.Fatalf("expected future date age clamped to 0, got %d", rels[0].Age)
		}
		if rels[0].Seeders != 0 || rels[0].Leechers != 0 || rels[0].Peers != 0 {
			t.Fatalf("expected absurd seeders/leechers clamped to 0, got s=%d l=%d p=%d", rels[0].Seeders, rels[0].Leechers, rels[0].Peers)
		}
		if rels[0].Guid != "fulltest-Future Show S01E02" {
			t.Fatalf("unexpected fallback guid: %q", rels[0].Guid)
		}
	}

	// Bad templated method causes applyDefinitionCompat error inside Search.
	badMethodYML := `
id: badmethod
name: BadMethod
type: public
encoding: UTF-8
links:
  - https://example.invalid/
caps:
  modes:
    search: [q]
search:
  paths:
    - path: /
      method: "{{ if .Keywords }"
  rows:
    selector: tr
  fields:
    title:
      selector: td
`
	if err := os.WriteFile(filepath.Join(dir, "badmethod.yml"), []byte(badMethodYML), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Search(context.Background(), SearchRequest{
		DefinitionsDir: dir,
		DefinitionFile: "badmethod",
		BaseURL:        srv.URL,
	}); err == nil {
		t.Fatal("expected template compat error for broken method template")
	}
}

func TestTemplateCompatFullCoverage(t *testing.T) {
	// nil definition is a no-op
	if err := applyDefinitionCompat(nil, tmpl.Context{}); err != nil {
		t.Fatalf("nil def: %v", err)
	}

	// Definition with Search.Before, Headers, Download (with Before, Headers, Selectors),
	// and magnet-only (no download field) -> promotes magnet directly.
	def := &cdefinition.IndexerDefinition{
		Search: cdefinition.Search{
			Paths: []cdefinition.SearchPath{
				{Path: `/search`, Method: `{{ if .Keywords }}post{{ else }}get{{ end }}`},
			},
			Before: cdefinition.SearchBeforeList{
				{
					Path:   `{{ re_replace .Keywords "\d+" "1" }}`,
					Method: `{{ if .Keywords }}get{{ else }}post{{ end }}`,
					Inputs: map[string]string{"k": `{{ re_replace .Keywords "\b0(\d)\b" "$1" }}`},
				},
			},
			Headers: map[string][]string{
				"X-Test": {`{{ re_replace .Keywords "\d+" "9" }}`},
			},
			Fields: map[string]cdefinition.Field{
				"magnet": {Selector: "a.mag"},
			},
		},
		Download: &cdefinition.Download{
			Method: `{{ if .Keywords }}get{{ else }}post{{ end }}`,
			Headers: map[string][]string{
				"X-Dl": {`{{ re_replace .Keywords "\d+" "2" }}`},
			},
			Before: cdefinition.DownloadBeforeList{
				{
					Path:   `{{ re_replace .Keywords "\d+" "3" }}`,
					Method: `{{ if .Keywords }}post{{ else }}get{{ end }}`,
					Inputs: map[string]string{"a": `{{ re_replace .Keywords "\d+" "4" }}`},
				},
			},
			Selectors: []cdefinition.DownloadSelector{
				{
					Filters: []cdefinition.FilterStep{
						{Name: "re_replace", Args: []string{`{{ re_replace .Keywords "\d+" "5" }}`}},
					},
				},
			},
		},
	}

	if err := applyDefinitionCompat(def, tmpl.Context{Keywords: "show 01"}); err != nil {
		t.Fatalf("applyDefinitionCompat: %v", err)
	}
	if def.Search.Paths[0].Method != "post" {
		t.Fatalf("search path method = %q", def.Search.Paths[0].Method)
	}
	if def.Search.Before[0].Method != "get" {
		t.Fatalf("search before method = %q", def.Search.Before[0].Method)
	}
	if def.Download.Method != "get" || def.Download.Before[0].Method != "post" {
		t.Fatalf("download methods = %q / %q", def.Download.Method, def.Download.Before[0].Method)
	}
	if _, ok := def.Search.Fields["download"]; !ok {
		t.Fatal("expected magnet promoted directly to download")
	}

	// Error paths in resolveTemplatedMethods
	badTmpl := `{{ if .Keywords }`
	errDefs := []*cdefinition.IndexerDefinition{
		{Search: cdefinition.Search{Paths: []cdefinition.SearchPath{{Method: badTmpl}}}},
		{Search: cdefinition.Search{Before: cdefinition.SearchBeforeList{{Method: badTmpl}}}},
		{Download: &cdefinition.Download{Method: badTmpl}},
		{Download: &cdefinition.Download{Before: cdefinition.DownloadBeforeList{{Method: badTmpl}}}},
	}
	for i, d := range errDefs {
		if err := resolveTemplatedMethods(d, tmpl.Context{}); err == nil {
			t.Fatalf("case %d: expected resolveTemplatedMethods error", i)
		}
	}

	// fixTemplateString / fixActionQuotes / lenientUnquote edge cases
	if got := fixTemplateString(`{{ "unclosed`); got != `{{ "unclosed` {
		t.Fatalf("unclosed action: %q", got)
	}
	if got := fixTemplateString(`{{ "unclosed quote }}`); got != `{{ "unclosed quote }}` {
		t.Fatalf("unclosed quote: %q", got)
	}
	if got := fixTemplateString(`{{ "escaped \"quote\" and \\slash" }}`); !strings.Contains(got, `\"quote\"`) {
		t.Fatalf("escaped quote/slash: %q", got)
	}
	if _, _, ok := lenientUnquote("notquoted"); ok {
		t.Fatal("expected lenientUnquote false for non-quoted input")
	}
	if _, _, ok := lenientUnquote(`"trailing\`); ok {
		t.Fatal("expected lenientUnquote false for trailing backslash")
	}
}
