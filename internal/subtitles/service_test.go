package subtitles

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/replacearr/replacearr/internal/db"
	"github.com/replacearr/replacearr/internal/domain"
)

type rtFunc func(*http.Request) (*http.Response, error)

func (f rtFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func jsonResp(status int, body any) *http.Response {
	b, _ := json.Marshal(body)
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(bytes.NewReader(b)),
	}
}

func TestOpenSubtitlesClientSearchAndDownload(t *testing.T) {
	c := NewOpenSubtitlesClient("test-key", "user", "pass")
	if !c.Enabled() {
		t.Fatal("expected client enabled")
	}
	if NewOpenSubtitlesClient("", "", "").Enabled() {
		t.Fatal("expected empty apiKey disabled")
	}

	c.httpClient = &http.Client{
		Transport: rtFunc(func(r *http.Request) (*http.Response, error) {
			switch {
			case strings.HasSuffix(r.URL.Path, "/login"):
				return jsonResp(http.StatusOK, map[string]any{"token": "jwt-tok"}), nil
			case strings.HasSuffix(r.URL.Path, "/subtitles"):
				return jsonResp(http.StatusOK, map[string]any{
					"data": []map[string]any{
						{
							"id": "100",
							"attributes": map[string]any{
								"language":           "en",
								"release":            "Movie.2024.1080p",
								"download_count":     500,
								"moviehash_match":    true,
								"hearing_impaired":   false,
								"foreign_parts_only": false,
								"files":              []map[string]any{{"file_id": 42, "file_name": "movie.en.srt"}},
							},
						},
					},
				}), nil
			case strings.HasSuffix(r.URL.Path, "/download"):
				return jsonResp(http.StatusOK, map[string]any{
					"link":      "https://dl.opensubtitles.com/movie.en.srt",
					"file_name": "movie.en.srt",
				}), nil
			case r.URL.Host == "dl.opensubtitles.com":
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"text/plain"}},
					Body:       io.NopCloser(strings.NewReader("1\n00:00:01,000 --> 00:00:02,000\nHello\n")),
				}, nil
			default:
				return jsonResp(http.StatusNotFound, map[string]string{"message": "not found"}), nil
			}
		}),
	}

	ctx := context.Background()
	cands, err := c.Search(ctx, osSearchParams{
		Query:     "Movie 2024",
		Languages: []string{"en"},
		IMDBID:    "tt1234567",
		TMDBID:    12345,
		Season:    1,
		Episode:   2,
		Type:      "episode",
		MovieHash: "0123456789abcdef",
	})
	if err != nil || len(cands) != 1 || cands[0].FileID != 42 {
		t.Fatalf("Search: err=%v cands=%+v", err, cands)
	}

	content, fname, err := c.Download(ctx, 42)
	if err != nil || fname != "movie.en.srt" || !strings.Contains(string(content), "Hello") {
		t.Fatalf("Download: err=%v fname=%q content=%q", err, fname, string(content))
	}
}

func TestServiceStatusRankingAndSidecars(t *testing.T) {
	dir := t.TempDir()
	store, err := db.Open(filepath.Join(dir, "sub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	svc := NewService(store)
	cfg := domain.DefaultAppConfig()
	if langs := svc.wantedLanguages(cfg); len(langs) == 0 {
		t.Fatal("expected default wanted languages")
	}

	// WriteSidecar + MovieStatus with sidecar on disk
	vidPath := filepath.Join(dir, "Dune.2021.mkv")
	if err := os.WriteFile(vidPath, []byte("fake-video"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := WriteSidecar(SidecarPath(vidPath, "en"), []byte("1\n00:00:01,000 --> 00:00:02,000\nHi\n")); err != nil {
		t.Fatalf("WriteSidecar: %v", err)
	}

	mov, err := store.CreateMovie(domain.Movie{Title: "Dune", Year: 2021, TmdbID: 438631, Path: dir})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = store.UpsertMovieFile(mov.ID, "Dune.2021.mkv", vidPath, "1080p", 10)

	tracks, missing, mf, err := svc.MovieStatus(mov.ID)
	if err != nil || mf == nil {
		t.Fatalf("MovieStatus: err=%v mf=%v tracks=%+v missing=%+v", err, mf, tracks, missing)
	}

	// EpisodeStatus with series/episode
	ser, _ := store.CreateSeries(domain.Series{Title: "Severance", Year: 2022, TvdbID: 371980, Path: dir})
	eps, _ := store.ListEpisodes(ser.ID)
	if len(eps) > 0 {
		if _, _, _, err := svc.EpisodeStatus(eps[0].ID); err != nil {
			t.Fatalf("EpisodeStatus: %v", err)
		}
	}

	// Ranking & pickBest
	cands := []domain.SubtitleCandidate{
		{FileID: 1, Language: "en", DownloadCount: 10, HearingImpaired: true},
		{FileID: 2, Language: "en", DownloadCount: 500, HashMatch: true},
		{FileID: 3, Language: "en", DownloadCount: 100, Forced: true},
	}
	ranked := rankCandidates(cands, cfg)
	if ranked[0].FileID != 2 {
		t.Fatalf("expected hash-matched candidate first, got %+v", ranked[0])
	}
	best := pickBest(cands, cfg)
	if best.FileID != 2 {
		t.Fatalf("expected best FileID 2, got %+v", best)
	}

	// Language mapping coverage
	for _, code := range []string{"eng", "spa", "fre", "fra", "ger", "deu", "ita", "por", "rus", "jpn", "kor", "zho", "chi", "ara", "nld", "pol", "swe", "tur", "hin", "en-US"} {
		if mapToISO6391(code) == "" && canonicalLang(code) == "" {
			t.Errorf("empty mapping for %q", code)
		}
	}
}
