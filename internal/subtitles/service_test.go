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

func TestOpenSubtitlesClientErrorAndEdgePaths(t *testing.T) {
	ctx := context.Background()

	// Disabled client errors
	var nilClient *OpenSubtitlesClient
	if nilClient.Enabled() {
		t.Fatal("expected nil client disabled")
	}
	disabled := NewOpenSubtitlesClient("", "", "")
	if _, err := disabled.Search(ctx, osSearchParams{Query: "test"}); err == nil {
		t.Fatal("expected disabled Search error")
	}
	if _, _, err := disabled.Download(ctx, 1); err == nil {
		t.Fatal("expected disabled Download error")
	}

	// Search with empty files skipped, empty release fallback, non-hash match, and error status
	c := NewOpenSubtitlesClient("key", "u", "p")
	c.httpClient = &http.Client{
		Transport: rtFunc(func(r *http.Request) (*http.Response, error) {
			switch {
			case strings.HasSuffix(r.URL.Path, "/subtitles"):
				return jsonResp(http.StatusOK, map[string]any{
					"data": []map[string]any{
						{"id": "1", "attributes": map[string]any{"language": "en", "files": []map[string]any{}}},
						{"id": "2", "attributes": map[string]any{
							"language":       "en",
							"release":        "",
							"download_count": 10,
							"files":          []map[string]any{{"file_id": 7, "file_name": "fallback.srt"}},
						}},
					},
				}), nil
			case strings.HasSuffix(r.URL.Path, "/login"):
				return jsonResp(http.StatusUnauthorized, map[string]any{"message": "bad creds"}), nil
			case strings.HasSuffix(r.URL.Path, "/download"):
				if r.Header.Get("X-Mode") == "empty" {
					return jsonResp(http.StatusOK, map[string]any{"link": "", "message": "quota"}), nil
				}
				return jsonResp(http.StatusOK, map[string]any{
					"link":      "https://dl.opensubtitles.com/sub.srt",
					"file_name": "",
				}), nil
			case r.URL.Host == "dl.opensubtitles.com":
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{},
					Body:       io.NopCloser(strings.NewReader("subtitle-data")),
				}, nil
			default:
				return jsonResp(http.StatusInternalServerError, map[string]any{"error": "boom"}), nil
			}
		}),
	}

	cands, err := c.Search(ctx, osSearchParams{Query: "Test"})
	if err != nil || len(cands) != 1 || cands[0].ReleaseName != "fallback.srt" || cands[0].Score != 10 {
		t.Fatalf("unexpected Search result: err=%v cands=%+v", err, cands)
	}

	// Download succeeds even when login fails, and defaults empty fileName to subtitle.srt
	data, fname, err := c.Download(ctx, 7)
	if err != nil || fname != "subtitle.srt" || string(data) != "subtitle-data" {
		t.Fatalf("unexpected Download: err=%v fname=%q data=%q", err, fname, string(data))
	}

	// Download error cases: empty link, download HTTP 500, /download HTTP 500, transport error
	cEmptyLink := NewOpenSubtitlesClient("key", "", "")
	cEmptyLink.httpClient = &http.Client{
		Transport: rtFunc(func(r *http.Request) (*http.Response, error) {
			return jsonResp(http.StatusOK, map[string]any{"link": "", "message": "limit"}), nil
		}),
	}
	if _, _, err := cEmptyLink.Download(ctx, 1); err == nil {
		t.Fatal("expected empty link error")
	}

	cBadDL := NewOpenSubtitlesClient("key", "", "")
	cBadDL.httpClient = &http.Client{
		Transport: rtFunc(func(r *http.Request) (*http.Response, error) {
			if strings.HasSuffix(r.URL.Path, "/download") {
				return jsonResp(http.StatusOK, map[string]any{"link": "https://dl.opensubtitles.com/fail.srt"}), nil
			}
			return jsonResp(http.StatusForbidden, map[string]any{"err": "denied"}), nil
		}),
	}
	if _, _, err := cBadDL.Download(ctx, 1); err == nil {
		t.Fatal("expected download status error")
	}

	cFailAPI := NewOpenSubtitlesClient("key", "", "")
	cFailAPI.httpClient = &http.Client{
		Transport: rtFunc(func(r *http.Request) (*http.Response, error) {
			return jsonResp(http.StatusBadGateway, map[string]any{"err": "bad"}), nil
		}),
	}
	if _, err := cFailAPI.Search(ctx, osSearchParams{Query: "x"}); err == nil {
		t.Fatal("expected Search HTTP error")
	}
	if _, _, err := cFailAPI.Download(ctx, 1); err == nil {
		t.Fatal("expected Download /download HTTP error")
	}

	// doJSON with out == nil and unmarshalable body
	cOK := NewOpenSubtitlesClient("key", "", "")
	cOK.token = "tok"
	cOK.httpClient = &http.Client{
		Transport: rtFunc(func(r *http.Request) (*http.Response, error) {
			if r.Header.Get("Authorization") != "Bearer tok" {
				t.Errorf("expected Bearer tok, got %q", r.Header.Get("Authorization"))
			}
			return jsonResp(http.StatusOK, map[string]any{"ok": true}), nil
		}),
	}
	if err := cOK.doJSON(ctx, http.MethodPost, "/noop", map[string]string{"a": "b"}, true, nil); err != nil {
		t.Fatalf("doJSON out=nil: %v", err)
	}
	if err := cOK.doJSON(ctx, http.MethodPost, "/noop", make(chan int), false, nil); err == nil {
		t.Fatal("expected marshal error for chan body")
	}
}

func TestServiceFullPipelineMovieAndEpisode(t *testing.T) {
	dir := t.TempDir()
	store, err := db.Open(filepath.Join(dir, "sub-full.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	// Intercept OpenSubtitles HTTP calls via http.DefaultTransport
	origTransport := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = origTransport })

	var searchShouldFail, downloadShouldFail bool
	http.DefaultTransport = rtFunc(func(r *http.Request) (*http.Response, error) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/login"):
			return jsonResp(http.StatusOK, map[string]any{"token": "jwt"}), nil
		case strings.HasSuffix(r.URL.Path, "/subtitles"):
			if searchShouldFail {
				return jsonResp(http.StatusInternalServerError, map[string]any{"error": "fail"}), nil
			}
			return jsonResp(http.StatusOK, map[string]any{
				"data": []map[string]any{
					{
						"id": "1",
						"attributes": map[string]any{
							"language":         "en",
							"release":          "Rel.1080p",
							"download_count":   50,
							"hearing_impaired": true,
							"files":            []map[string]any{{"file_id": 101, "file_name": "sub1.srt"}},
						},
					},
					{
						"id": "2",
						"attributes": map[string]any{
							"language":         "en",
							"release":          "Rel.720p",
							"download_count":   80,
							"hearing_impaired": false,
							"files":            []map[string]any{{"file_id": 102, "file_name": "sub2.srt"}},
						},
					},
				},
			}), nil
		case strings.HasSuffix(r.URL.Path, "/download"):
			if downloadShouldFail {
				return jsonResp(http.StatusInternalServerError, map[string]any{"error": "dl fail"}), nil
			}
			return jsonResp(http.StatusOK, map[string]any{
				"link":      "https://dl.opensubtitles.com/file.srt",
				"file_name": "file.en.srt",
			}), nil
		case r.URL.Host == "dl.opensubtitles.com":
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{},
				Body:       io.NopCloser(strings.NewReader("1\n00:00:01,000 --> 00:00:02,000\nSub\n")),
			}, nil
		default:
			return jsonResp(http.StatusNotFound, map[string]any{"error": "404"}), nil
		}
	})

	svc := NewService(store)
	ctx := context.Background()

	// wantedLanguages variations
	cfg := domain.DefaultAppConfig()
	cfg.Subtitles.Languages = []string{"English", "en", "  ", "fr"}
	if got := svc.wantedLanguages(cfg); len(got) != 2 || got[0] != "en" || got[1] != "fr" {
		t.Fatalf("wantedLanguages dedup: %v", got)
	}
	cfg.Subtitles.Languages = []string{"  ", ""}
	if got := svc.wantedLanguages(cfg); len(got) != 1 || got[0] != "en" {
		t.Fatalf("wantedLanguages blanks fallback: %v", got)
	}
	cfg.Subtitles.Languages = nil
	if got := svc.wantedLanguages(cfg); len(got) == 0 {
		t.Fatalf("wantedLanguages profile/default fallback: %v", got)
	}

	// rankCandidates with PreferHearingImpaired = true
	hiCfg := domain.DefaultAppConfig()
	hiCfg.Subtitles.PreferHearingImpaired = true
	ranked := rankCandidates([]domain.SubtitleCandidate{
		{FileID: 1, Score: 100, HearingImpaired: false},
		{FileID: 2, Score: 50, HearingImpaired: true},
	}, hiCfg)
	if ranked[0].FileID != 2 {
		t.Fatalf("expected HI preferred, got %+v", ranked)
	}

	// Create movie + movie file
	movDir := filepath.Join(dir, "movies")
	if err := os.MkdirAll(movDir, 0o755); err != nil {
		t.Fatal(err)
	}
	movPath := filepath.Join(movDir, "Arrival.2016.mkv")
	if err := os.WriteFile(movPath, []byte("video"), 0o644); err != nil {
		t.Fatal(err)
	}
	mov, err := store.CreateMovie(domain.Movie{Title: "Arrival", Year: 2016, TmdbID: 329865, ImdbID: "tt2543164", Path: movDir})
	if err != nil {
		t.Fatal(err)
	}

	// SearchMovie / DownloadMovieCandidate before file exists -> error
	if _, err := svc.SearchMovie(ctx, 999999, "en"); err == nil {
		t.Fatal("expected missing movie error")
	}
	if _, err := svc.SearchMovie(ctx, mov.ID, "en"); err == nil {
		t.Fatal("expected no movie file error")
	}
	if _, err := svc.DownloadMovieCandidate(ctx, mov.ID, 101, "en"); err == nil {
		t.Fatal("expected no movie file error on download")
	}

	// Upsert movie file with SceneName
	if _, err := store.UpsertMovieFile(mov.ID, movPath, "Arrival.2016.1080p", "GRP", 5); err != nil {
		t.Fatal(err)
	}

	// Create series + episode + episode file
	serDir := filepath.Join(dir, "tv")
	if err := os.MkdirAll(serDir, 0o755); err != nil {
		t.Fatal(err)
	}
	epPath := filepath.Join(serDir, "Show.S01E01.mkv")
	if err := os.WriteFile(epPath, []byte("video"), 0o644); err != nil {
		t.Fatal(err)
	}
	ser, err := store.CreateSeries(domain.Series{Title: "Show", Year: 2024, TvdbID: 12345, ImdbID: "tt7654321", Path: serDir})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.ReplaceEpisodesForSeries(ser.ID, []domain.Episode{
		{SeriesID: ser.ID, SeasonNumber: 1, EpisodeNumber: 1, Title: "Pilot"},
	}); err != nil {
		t.Fatal(err)
	}
	eps, err := store.ListEpisodes(ser.ID)
	if err != nil || len(eps) == 0 {
		t.Fatalf("ListEpisodes: err=%v len=%d", err, len(eps))
	}
	ep := eps[0]

	// SearchEpisode / DownloadEpisodeCandidate before file exists -> error
	if _, err := svc.SearchEpisode(ctx, 999999, "en"); err == nil {
		t.Fatal("expected missing episode error")
	}
	if _, err := svc.SearchEpisode(ctx, ep.ID, "en"); err == nil {
		t.Fatal("expected no episode file error")
	}
	if _, err := svc.DownloadEpisodeCandidate(ctx, ep.ID, 101, "en"); err == nil {
		t.Fatal("expected no episode file error on download")
	}

	if _, err := store.UpsertEpisodeFile(ser.ID, ep.ID, epPath, "Show.S01E01.1080p", "GRP", 5); err != nil {
		t.Fatal(err)
	}

	// With subtitles disabled: Ensure returns nil, nil; OnMovieImported / OnEpisodeImported are no-ops
	cfg = domain.DefaultAppConfig()
	cfg.Subtitles.Enabled = false
	cfg.Subtitles.AutoDownload = false
	if _, err := store.SaveAppConfig(cfg); err != nil {
		t.Fatal(err)
	}
	if tracks, err := svc.EnsureMovieSubtitles(ctx, mov.ID); err != nil || tracks != nil {
		t.Fatalf("disabled EnsureMovieSubtitles: tracks=%v err=%v", tracks, err)
	}
	if tracks, err := svc.EnsureEpisodeSubtitles(ctx, ep.ID); err != nil || tracks != nil {
		t.Fatalf("disabled EnsureEpisodeSubtitles: tracks=%v err=%v", tracks, err)
	}
	svc.OnMovieImported(ctx, mov.ID)
	svc.OnEpisodeImported(ctx, ep.ID)

	// Enable subtitles WITHOUT API key -> Ensure returns error; On*Imported logs error
	cfg.Subtitles.Enabled = true
	cfg.Subtitles.AutoDownload = true
	cfg.Subtitles.Languages = []string{"en"}
	cfg.Subtitles.OpenSubtitles.APIKey = ""
	if _, err := store.SaveAppConfig(cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.EnsureMovieSubtitles(ctx, mov.ID); err == nil {
		t.Fatal("expected api key error for EnsureMovieSubtitles")
	}
	if _, err := svc.EnsureEpisodeSubtitles(ctx, ep.ID); err == nil {
		t.Fatal("expected api key error for EnsureEpisodeSubtitles")
	}
	svc.OnMovieImported(ctx, mov.ID)
	svc.OnEpisodeImported(ctx, ep.ID)

	// Configure API key -> SearchMovie, SearchEpisode, EnsureMovieSubtitles, EnsureEpisodeSubtitles succeed
	cfg.Subtitles.OpenSubtitles.APIKey = "live-key"
	cfg.Subtitles.OpenSubtitles.Username = "u"
	cfg.Subtitles.OpenSubtitles.Password = "p"
	if _, err := store.SaveAppConfig(cfg); err != nil {
		t.Fatal(err)
	}

	cands, err := svc.SearchMovie(ctx, mov.ID, "")
	if err != nil || len(cands) != 2 {
		t.Fatalf("SearchMovie: err=%v cands=%+v", err, cands)
	}
	epCands, err := svc.SearchEpisode(ctx, ep.ID, "")
	if err != nil || len(epCands) != 2 {
		t.Fatalf("SearchEpisode: err=%v cands=%+v", err, epCands)
	}

	// EnsureMovieSubtitles with download failure logs & continues
	downloadShouldFail = true
	if _, err := svc.EnsureMovieSubtitles(ctx, mov.ID); err != nil {
		t.Fatalf("EnsureMovieSubtitles dl-fail: %v", err)
	}
	if _, err := svc.EnsureEpisodeSubtitles(ctx, ep.ID); err != nil {
		t.Fatalf("EnsureEpisodeSubtitles dl-fail: %v", err)
	}

	// EnsureMovieSubtitles with search failure continues
	searchShouldFail = true
	if _, err := svc.EnsureMovieSubtitles(ctx, mov.ID); err != nil {
		t.Fatalf("EnsureMovieSubtitles search-fail: %v", err)
	}
	if _, err := svc.EnsureEpisodeSubtitles(ctx, ep.ID); err != nil {
		t.Fatalf("EnsureEpisodeSubtitles search-fail: %v", err)
	}

	// Now succeed via OnMovieImported & OnEpisodeImported
	searchShouldFail = false
	downloadShouldFail = false
	svc.OnMovieImported(ctx, mov.ID)
	svc.OnEpisodeImported(ctx, ep.ID)

	// Calling Ensure again when nothing is missing returns existing tracks immediately
	mTracks, err := svc.EnsureMovieSubtitles(ctx, mov.ID)
	if err != nil || len(mTracks) == 0 {
		t.Fatalf("expected movie tracks after Ensure: err=%v tracks=%+v", err, mTracks)
	}
	eTracks, err := svc.EnsureEpisodeSubtitles(ctx, ep.ID)
	if err != nil || len(eTracks) == 0 {
		t.Fatalf("expected episode tracks after Ensure: err=%v tracks=%+v", err, eTracks)
	}

	// Direct DownloadMovieCandidate / DownloadEpisodeCandidate with empty language defaults to "en"
	if _, err := svc.DownloadMovieCandidate(ctx, mov.ID, 101, ""); err != nil {
		t.Fatalf("DownloadMovieCandidate empty lang: %v", err)
	}
	if _, err := svc.DownloadEpisodeCandidate(ctx, ep.ID, 101, ""); err != nil {
		t.Fatalf("DownloadEpisodeCandidate empty lang: %v", err)
	}

	// Episode sidecar discovery on disk (adds a new lang sidecar not yet in DB)
	if err := WriteSidecar(SidecarPath(epPath, "fr"), []byte("1\n00:00:01,000 --> 00:00:02,000\nBonjour\n")); err != nil {
		t.Fatal(err)
	}
	eTracks2, _, _, err := svc.EpisodeStatus(ep.ID)
	if err != nil {
		t.Fatalf("EpisodeStatus with fr sidecar: %v", err)
	}
	foundFR := false
	for _, tr := range eTracks2 {
		if tr.Language == "fr" && tr.Provider == "sidecar" {
			foundFR = true
		}
	}
	if !foundFR {
		t.Fatalf("expected fr sidecar in EpisodeStatus, got %+v", eTracks2)
	}
}
