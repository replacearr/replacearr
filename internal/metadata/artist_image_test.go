package metadata

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func withFastArtistImageRetries(t *testing.T) {
	t.Helper()
	prevAttempts := artistImageMaxAttempts
	prevBase := artistImageBaseDelay
	prevMax := artistImageMaxDelay
	prevInterval := artistImageMinInterval
	artistImageMaxAttempts = 4
	artistImageBaseDelay = time.Millisecond
	artistImageMaxDelay = 8 * time.Millisecond
	artistImageMinInterval = 0
	t.Cleanup(func() {
		artistImageMaxAttempts = prevAttempts
		artistImageBaseDelay = prevBase
		artistImageMaxDelay = prevMax
		artistImageMinInterval = prevInterval
	})
}

func TestArtistImageBackoffDelay(t *testing.T) {
	prevBase := artistImageBaseDelay
	prevMax := artistImageMaxDelay
	artistImageBaseDelay = time.Second
	artistImageMaxDelay = 30 * time.Second
	t.Cleanup(func() {
		artistImageBaseDelay = prevBase
		artistImageMaxDelay = prevMax
	})
	cases := []struct {
		attempt int
		want    time.Duration
	}{
		{0, time.Second},
		{1, 2 * time.Second},
		{2, 4 * time.Second},
		{3, 8 * time.Second},
		{10, 30 * time.Second},
	}
	for _, tc := range cases {
		if got := artistImageBackoffDelay(tc.attempt); got != tc.want {
			t.Fatalf("attempt %d: got %v want %v", tc.attempt, got, tc.want)
		}
	}
}

func TestCommonsThumbURL(t *testing.T) {
	got := commonsThumbURL("http://commons.wikimedia.org/wiki/Special:FilePath/Radiohead.jpg", artistThumbWidth)
	if !strings.HasPrefix(got, "https://commons.wikimedia.org/wiki/Special:FilePath/Radiohead.jpg") {
		t.Fatalf("got %q", got)
	}
	if !strings.Contains(got, "width=128") {
		t.Fatalf("missing width: %q", got)
	}
}

func TestResolveArtistImagePrefersWikidata(t *testing.T) {
	withFastArtistImageRetries(t)
	mux := http.NewServeMux()
	mux.HandleFunc("/sparql", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/sparql-results+json")
		_, _ = w.Write([]byte(`{"results":{"bindings":[{"img":{"value":"http://commons.wikimedia.org/wiki/Special:FilePath/Test_Artist.jpg"}}]}}`))
	})
	mux.HandleFunc("/search/artist", func(w http.ResponseWriter, _ *http.Request) {
		t.Fatal("deezer should not be called when wikidata succeeds")
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	s := New(WithHTTPClient(srv.Client()))
	s.wikidataSPARQL = srv.URL + "/sparql"
	s.deezerBase = srv.URL

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	u, err := s.ResolveArtistImage(ctx, "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee", "Test Artist")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(u, "Special:FilePath/Test_Artist.jpg") || !strings.Contains(u, "width=128") {
		t.Fatalf("got %q", u)
	}
}

func TestResolveArtistImageFallsBackToDeezer(t *testing.T) {
	withFastArtistImageRetries(t)
	mux := http.NewServeMux()
	mux.HandleFunc("/sparql", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/sparql-results+json")
		_, _ = w.Write([]byte(`{"results":{"bindings":[]}}`))
	})
	mux.HandleFunc("/search/artist", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"name":"Test Artist","picture_medium":"https://cdn.example/med.jpg","picture_small":"https://cdn.example/sm.jpg"}]}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	s := New(WithHTTPClient(srv.Client()))
	s.wikidataSPARQL = srv.URL + "/sparql"
	s.deezerBase = srv.URL

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	u, err := s.ResolveArtistImage(ctx, "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee", "Test Artist")
	if err != nil {
		t.Fatal(err)
	}
	if u != "https://cdn.example/sm.jpg" {
		t.Fatalf("got %q", u)
	}
}

func TestResolveArtistImageRetriesThenErrorsOn429(t *testing.T) {
	withFastArtistImageRetries(t)
	var sparqlHits atomic.Int32
	var deezerHits atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("/sparql", func(w http.ResponseWriter, _ *http.Request) {
		sparqlHits.Add(1)
		w.WriteHeader(http.StatusTooManyRequests)
	})
	mux.HandleFunc("/search/artist", func(w http.ResponseWriter, _ *http.Request) {
		deezerHits.Add(1)
		w.WriteHeader(http.StatusTooManyRequests)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	s := New(WithHTTPClient(srv.Client()))
	s.wikidataSPARQL = srv.URL + "/sparql"
	s.deezerBase = srv.URL

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	u, err := s.ResolveArtistImage(ctx, "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee", "Test Artist")
	if err == nil {
		t.Fatal("expected error after exhausted retries")
	}
	if u != "" {
		t.Fatalf("expected empty url, got %q", u)
	}
	if got := sparqlHits.Load(); got != int32(artistImageMaxAttempts) {
		t.Fatalf("sparql hits=%d want %d", got, artistImageMaxAttempts)
	}
	if got := deezerHits.Load(); got != int32(artistImageMaxAttempts) {
		t.Fatalf("deezer hits=%d want %d", got, artistImageMaxAttempts)
	}
}

func TestResolveArtistImageRecoversAfterTransient429(t *testing.T) {
	withFastArtistImageRetries(t)
	var hits atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("/sparql", func(w http.ResponseWriter, _ *http.Request) {
		n := hits.Add(1)
		if n < 3 {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.Header().Set("Content-Type", "application/sparql-results+json")
		_, _ = w.Write([]byte(`{"results":{"bindings":[{"img":{"value":"http://commons.wikimedia.org/wiki/Special:FilePath/Recovered.jpg"}}]}}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	s := New(WithHTTPClient(srv.Client()))
	s.wikidataSPARQL = srv.URL + "/sparql"
	s.deezerBase = srv.URL

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	u, err := s.ResolveArtistImage(ctx, "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee", "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(u, "Recovered.jpg") {
		t.Fatalf("got %q", u)
	}
	if got := hits.Load(); got != 3 {
		t.Fatalf("hits=%d want 3", got)
	}
}

func TestArtistImagePosterAndHelpers(t *testing.T) {
	img := ArtistImagePoster("  https://cdn.example/a.jpg  ")
	if img.CoverType != "poster" || img.URL != "https://cdn.example/a.jpg" || img.RemoteURL != "https://cdn.example/a.jpg" {
		t.Fatalf("ArtistImagePoster = %+v", img)
	}

	// Negative attempt clamps to 0.
	if got := artistImageBackoffDelay(-2); got != artistImageBackoffDelay(0) {
		t.Fatalf("negative attempt backoff = %v", got)
	}

	// commonsThumbURL variants.
	if got := commonsThumbURL("https://commons.wikimedia.org/wiki/Special:FilePath/A.jpg?foo=1", 0); got != "https://commons.wikimedia.org/wiki/Special:FilePath/A.jpg?foo=1&width=128" {
		t.Fatalf("existing query thumb = %q", got)
	}
	if got := commonsThumbURL("File:My Band.jpg", 64); got != "https://commons.wikimedia.org/wiki/Special:FilePath/My_Band.jpg?width=64" {
		t.Fatalf("File: thumb = %q", got)
	}

	// Base URL defaults on nil / empty Service.
	var nilSvc *Service
	if nilSvc.wikidataSPARQLBase() != defaultWikidataSPARQL {
		t.Fatalf("nil wikidata base = %q", nilSvc.wikidataSPARQLBase())
	}
	if nilSvc.deezerAPIBase() != defaultDeezerBase {
		t.Fatalf("nil deezer base = %q", nilSvc.deezerAPIBase())
	}

	// sleepArtistImage with d <= 0 and canceled context.
	if err := sleepArtistImage(context.Background(), 0); err != nil {
		t.Fatalf("sleep 0: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := sleepArtistImage(ctx, time.Second); !errors.Is(err, context.Canceled) {
		t.Fatalf("sleep canceled = %v", err)
	}

	// waitArtistImage with canceled context and non-zero interval.
	prevInterval := artistImageMinInterval
	artistImageMinInterval = time.Second
	artistImageLimiter.mu.Lock()
	artistImageLimiter.last = time.Now()
	artistImageLimiter.mu.Unlock()
	t.Cleanup(func() {
		artistImageMinInterval = prevInterval
		artistImageLimiter.mu.Lock()
		artistImageLimiter.last = time.Time{}
		artistImageLimiter.mu.Unlock()
	})
	if err := waitArtistImage(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("waitArtistImage canceled = %v", err)
	}
}

func TestArtistImageErrorBranches(t *testing.T) {
	withFastArtistImageRetries(t)

	// Both empty -> ("", nil).
	s := New()
	if u, err := s.ResolveArtistImage(context.Background(), " ", " "); err != nil || u != "" {
		t.Fatalf("empty args: u=%q err=%v", u, err)
	}

	// Invalid URL in artistImageDoGET.
	if _, _, err := s.artistImageDoGET(context.Background(), "://bad-url", ""); err == nil {
		t.Fatal("expected error for invalid URL")
	}

	// Transport error retries and exhausts.
	errSvc := New(WithHTTPClient(&http.Client{
		Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return nil, errors.New("connection reset")
		}),
	}))
	if _, _, err := errSvc.artistImageDoGET(context.Background(), "https://example.com", ""); err == nil {
		t.Fatal("expected transport error")
	}

	// Zero max attempts hits fallback lastErr.
	prevAttempts := artistImageMaxAttempts
	artistImageMaxAttempts = 0
	_, _, err := s.artistImageDoGET(context.Background(), "https://example.com", "")
	artistImageMaxAttempts = prevAttempts
	if err == nil {
		t.Fatal("expected error when max attempts is 0")
	}

	// Wikidata and Deezer non-transient errors, invalid JSON, and empty/fallback payloads.
	var mode string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch mode {
		case "status400":
			w.WriteHeader(http.StatusBadRequest)
		case "badjson":
			_, _ = w.Write([]byte("{invalid"))
		case "empty":
			if strings.Contains(r.URL.Path, "sparql") {
				_, _ = w.Write([]byte(`{"results":{"bindings":[{"img":{"value":"  "}}]}}`))
			} else {
				_, _ = w.Write([]byte(`{"data":[]}`))
			}
		case "deezer-empty-pics":
			_, _ = w.Write([]byte(`{"data":[{"name":"Other"}]}`))
		case "deezer-fallback-pic":
			_, _ = w.Write([]byte(`{"data":[{"name":"Other","picture":"https://cdn.example/pic.jpg"}]}`))
		}
	}))
	defer ts.Close()

	svc := New(WithHTTPClient(ts.Client()))
	svc.wikidataSPARQL = ts.URL + "/sparql"
	svc.deezerBase = ts.URL

	mode = "status400"
	if _, err := svc.wikidataArtistImage(context.Background(), "id"); err == nil {
		t.Fatal("expected wikidata 400 error")
	}
	if _, err := svc.deezerArtistImage(context.Background(), "name"); err == nil {
		t.Fatal("expected deezer 400 error")
	}

	mode = "badjson"
	if _, err := svc.wikidataArtistImage(context.Background(), "id"); err == nil {
		t.Fatal("expected wikidata badjson error")
	}
	if _, err := svc.deezerArtistImage(context.Background(), "name"); err == nil {
		t.Fatal("expected deezer badjson error")
	}

	mode = "empty"
	if u, err := svc.wikidataArtistImage(context.Background(), "id"); err != nil || u != "" {
		t.Fatalf("wikidata empty value: u=%q err=%v", u, err)
	}
	if u, err := svc.deezerArtistImage(context.Background(), "name"); err != nil || u != "" {
		t.Fatalf("deezer empty data: u=%q err=%v", u, err)
	}

	mode = "deezer-empty-pics"
	if u, err := svc.deezerArtistImage(context.Background(), "name"); err != nil || u != "" {
		t.Fatalf("deezer empty pics: u=%q err=%v", u, err)
	}

	mode = "deezer-fallback-pic"
	if u, err := svc.deezerArtistImage(context.Background(), "name"); err != nil || u != "https://cdn.example/pic.jpg" {
		t.Fatalf("deezer fallback pic: u=%q err=%v", u, err)
	}
}
