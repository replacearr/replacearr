package metadata

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func resetMBRateLimiter() {
	mbRateLimiter.mu.Lock()
	mbRateLimiter.last = time.Time{}
	mbRateLimiter.mu.Unlock()
}

type mbFastRoundTripper struct {
	base http.RoundTripper
}

func (rt mbFastRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	resetMBRateLimiter()
	return rt.base.RoundTrip(req)
}

func newFastMBService(t *testing.T, handler http.HandlerFunc) *Service {
	t.Helper()
	resetMBRateLimiter()
	t.Cleanup(resetMBRateLimiter)
	ts := httptest.NewServer(handler)
	t.Cleanup(ts.Close)
	client := ts.Client()
	client.Transport = mbFastRoundTripper{base: client.Transport}
	return New(WithMusicBrainzBase(ts.URL), WithHTTPClient(client))
}

func TestWaitMusicBrainz(t *testing.T) {
	t.Cleanup(resetMBRateLimiter)

	// Fresh limiter returns immediately.
	resetMBRateLimiter()
	if err := waitMusicBrainz(context.Background()); err != nil {
		t.Fatalf("fresh waitMusicBrainz: %v", err)
	}

	// Recent request with canceled context returns ctx.Err().
	mbRateLimiter.mu.Lock()
	mbRateLimiter.last = time.Now()
	mbRateLimiter.mu.Unlock()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := waitMusicBrainz(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}

	// Nearly elapsed window exercises the time.After path quickly.
	mbRateLimiter.mu.Lock()
	mbRateLimiter.last = time.Now().Add(-990 * time.Millisecond)
	mbRateLimiter.mu.Unlock()
	if err := waitMusicBrainz(context.Background()); err != nil {
		t.Fatalf("short waitMusicBrainz: %v", err)
	}
}

func TestSearchArtists(t *testing.T) {
	const validUUID = "a74b1b7f-71a5-4011-9441-d0b5e4122711"
	const missingUUID = "11111111-1111-1111-1111-111111111111"
	const errorUUID = "22222222-2222-2222-2222-222222222222"

	svc := newFastMBService(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") != musicBrainzUserAgent {
			t.Errorf("unexpected UA: %q", r.Header.Get("User-Agent"))
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/artist/"+validUUID:
			_, _ = w.Write([]byte(`{
				"id": "` + validUUID + `",
				"name": "Radiohead",
				"sort-name": "Radiohead",
				"disambiguation": "UK rock band",
				"tags": [{"name": "alternative rock", "count": 10}, {"name": "", "count": 1}],
				"life-span": {"ended": false},
				"release-groups": []
			}`))
		case r.URL.Path == "/artist/"+missingUUID:
			http.NotFound(w, r)
		case r.URL.Path == "/artist/"+errorUUID:
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte("boom"))
		case r.URL.Path == "/artist" && r.URL.Query().Get("query") == "fail":
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte("upstream down"))
		case r.URL.Path == "/artist":
			_, _ = w.Write([]byte(`{
				"artists": [
					{
						"id": "` + validUUID + `",
						"name": "Radiohead",
						"sort-name": "",
						"disambiguation": "UK rock band",
						"tags": [{"name": "rock", "count": 5}],
						"life-span": {"ended": true}
					}
				]
			}`))
		default:
			http.NotFound(w, r)
		}
	})

	// Empty term.
	got, err := svc.SearchArtists(context.Background(), "   ")
	if err != nil || len(got) != 0 {
		t.Fatalf("empty term: %v %+v", err, got)
	}

	// Prefixed mbid found.
	got, err = svc.SearchArtists(context.Background(), "mbid:"+validUUID)
	if err != nil || len(got) != 1 || got[0].Title != "Radiohead" || got[0].Status != "continuing" {
		t.Fatalf("mbid found: %v %+v", err, got)
	}
	if len(got[0].Genres) != 1 || got[0].Genres[0] != "alternative rock" {
		t.Fatalf("genres = %+v", got[0].Genres)
	}

	// Prefixed musicbrainz: not found -> empty slice, nil error.
	got, err = svc.SearchArtists(context.Background(), "musicbrainz:"+missingUUID)
	if err != nil || len(got) != 0 {
		t.Fatalf("mbid not found: %v %+v", err, got)
	}

	// Prefixed mbid upstream error.
	if _, err := svc.SearchArtists(context.Background(), "mbid:"+errorUUID); err == nil {
		t.Fatal("expected error for errorUUID")
	}

	// Raw UUID found.
	got, err = svc.SearchArtists(context.Background(), validUUID)
	if err != nil || len(got) != 1 || got[0].ForeignArtistID != validUUID {
		t.Fatalf("raw uuid found: %v %+v", err, got)
	}

	// Raw UUID not found falls through to free-text search.
	got, err = svc.SearchArtists(context.Background(), missingUUID)
	if err != nil || len(got) != 1 || got[0].Status != "ended" || got[0].SortTitle != "radiohead" {
		t.Fatalf("raw uuid fallthrough: %v %+v", err, got)
	}

	// Raw UUID non-404 error returns error immediately.
	if _, err := svc.SearchArtists(context.Background(), errorUUID); err == nil {
		t.Fatal("expected error for raw errorUUID")
	}

	// Free-text search error.
	if _, err := svc.SearchArtists(context.Background(), "fail"); err == nil {
		t.Fatal("expected error for free-text fail")
	}
}

func TestGetArtistByMBID(t *testing.T) {
	const artistID = "a74b1b7f-71a5-4011-9441-d0b5e4122711"

	// Build 42 release groups (one with empty ID) to verify the 40-item cap and empty-ID skip.
	rgs := make([]mbRG, 0, 42)
	rgs = append(rgs, mbRG{ID: "", Title: "Skip Me"})
	for i := 1; i <= 41; i++ {
		rgs = append(rgs, mbRG{
			ID:           fmt.Sprintf("rg-%02d", i),
			Title:        fmt.Sprintf("Album %d", i),
			PrimaryType:  "",
			FirstRelease: "1997-05-21",
		})
	}

	svc := newFastMBService(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/artist/"+artistID:
			_ = json.NewEncoder(w).Encode(mbArtist{
				ID:            artistID,
				Name:          "Radiohead",
				ReleaseGroups: rgs,
			})
		case r.URL.Path == "/artist/empty-id":
			_, _ = w.Write([]byte(`{"id": "", "name": "Ghost"}`))
		case r.URL.Path == "/release" && r.URL.Query().Get("release-group") == "rg-01":
			_, _ = w.Write([]byte(`{
				"releases": [{
					"id": "rel-1",
					"title": "Album 1",
					"media": [{
						"position": 0,
						"tracks": [
							{
								"id": "",
								"number": "1",
								"title": "",
								"length": 284000,
								"position": 0,
								"recording": {"id": "rec-1", "title": "Airbag"}
							},
							{
								"id": "trk-2",
								"number": "A2",
								"title": "Paranoid Android",
								"length": 383000,
								"position": 0
							}
						]
					}]
				}]
			}`))
		case r.URL.Path == "/release" && r.URL.Query().Get("release-group") == "rg-02":
			_, _ = w.Write([]byte(`{"releases": []}`))
		case r.URL.Path == "/release":
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte("release error"))
		default:
			http.NotFound(w, r)
		}
	})

	// Empty MBID -> errNotFound.
	if _, _, err := svc.GetArtistByMBID(context.Background(), "  "); !isNotFound(err) {
		t.Fatalf("expected errNotFound, got %v", err)
	}

	// Empty ID in response -> errNotFound.
	if _, _, err := svc.GetArtistByMBID(context.Background(), "empty-id"); !isNotFound(err) {
		t.Fatalf("expected errNotFound for empty id, got %v", err)
	}

	// Full artist with capped release groups and tracks.
	artist, albums, err := svc.GetArtistByMBID(context.Background(), artistID)
	if err != nil {
		t.Fatalf("GetArtistByMBID: %v", err)
	}
	if artist.Title != "Radiohead" {
		t.Fatalf("artist title = %q", artist.Title)
	}
	// 40 capped minus 1 skipped empty-ID = 39.
	if len(albums) != 39 {
		t.Fatalf("len(albums) = %d, want 39", len(albums))
	}
	if albums[0].Album.AlbumType != "Album" || albums[0].Album.Year != 1997 {
		t.Fatalf("album[0] = %+v", albums[0].Album)
	}
	if len(albums[0].Album.Images) != 1 || !strings.Contains(albums[0].Album.Images[0].RemoteURL, "rg-01") {
		t.Fatalf("album[0] images = %+v", albums[0].Album.Images)
	}
	if len(albums[0].Tracks) != 2 {
		t.Fatalf("album[0] tracks = %+v", albums[0].Tracks)
	}
	tr0 := albums[0].Tracks[0]
	if tr0.Title != "Airbag" || tr0.ForeignTrackID != "rec-1" || tr0.TrackNumber != 1 || tr0.MediumNumber != 1 {
		t.Fatalf("track[0] = %+v", tr0)
	}
	tr1 := albums[0].Tracks[1]
	if tr1.Title != "Paranoid Android" || tr1.TrackNumber != 2 || tr1.AbsoluteTrackNumber != 2 {
		t.Fatalf("track[1] = %+v", tr1)
	}
	if len(albums[1].Tracks) != 0 {
		t.Fatalf("expected 0 tracks for empty releases, got %+v", albums[1].Tracks)
	}
}

func TestSearchAlbums(t *testing.T) {
	svc := newFastMBService(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("query") == "fail" {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(strings.Repeat("x", 250)))
			return
		}
		_, _ = w.Write([]byte(`{
			"release-groups": [
				{
					"id": "rg-okc",
					"title": "OK Computer",
					"primary-type": "Album",
					"first-release-date": "1997-05-21"
				}
			]
		}`))
	})

	// Empty term.
	got, err := svc.SearchAlbums(context.Background(), "")
	if err != nil || len(got) != 0 {
		t.Fatalf("empty SearchAlbums: %v %+v", err, got)
	}

	// Normal search.
	got, err = svc.SearchAlbums(context.Background(), "OK Computer")
	if err != nil || len(got) != 1 || got[0].Title != "OK Computer" || got[0].Year != 1997 {
		t.Fatalf("SearchAlbums: %v %+v", err, got)
	}
	if len(got[0].Images) != 1 || !strings.Contains(got[0].Images[0].RemoteURL, "rg-okc") {
		t.Fatalf("SearchAlbums images: %+v", got[0].Images)
	}

	// Error with >200 byte body exercises truncate.
	_, err = svc.SearchAlbums(context.Background(), "fail")
	if err == nil || !strings.Contains(err.Error(), "musicbrainz http 503") {
		t.Fatalf("expected 503 error, got %v", err)
	}
}

func TestMusicBrainzBaseAndGetJSONErrors(t *testing.T) {
	t.Cleanup(resetMBRateLimiter)

	s := &Service{}
	if s.musicBrainzBase() != defaultMusicBrainzBase {
		t.Fatalf("default base = %q", s.musicBrainzBase())
	}
	s2 := New(WithMusicBrainzBase("https://mb.example/ws/2/"))
	if s2.musicBrainzBase() != "https://mb.example/ws/2" {
		t.Fatalf("override base = %q", s2.musicBrainzBase())
	}

	// Invalid URL -> http.NewRequestWithContext error.
	resetMBRateLimiter()
	var dest any
	if err := s2.getMusicBrainzJSON(context.Background(), "://bad-url", &dest); err == nil {
		t.Fatal("expected error for invalid URL")
	}

	// Transport error.
	resetMBRateLimiter()
	errSvc := New(WithHTTPClient(&http.Client{
		Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return nil, errors.New("dial refused")
		}),
	}))
	if err := errSvc.getMusicBrainzJSON(context.Background(), "https://mb.example/artist", &dest); err == nil {
		t.Fatal("expected transport error")
	}

	// Canceled context before waitMusicBrainz.
	mbRateLimiter.mu.Lock()
	mbRateLimiter.last = time.Now()
	mbRateLimiter.mu.Unlock()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s2.getMusicBrainzJSON(ctx, "https://mb.example/artist", &dest); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
}

func TestMusicBrainzHelpers(t *testing.T) {
	const u = "a74b1b7f-71a5-4011-9441-d0b5e4122711"

	if got, ok := parsePrefixedUUID("mbid:"+u, "mbid:", "musicbrainz:"); !ok || got != u {
		t.Fatalf("parsePrefixedUUID valid: %q %v", got, ok)
	}
	if _, ok := parsePrefixedUUID("mbid:not-a-uuid", "mbid:"); ok {
		t.Fatal("expected false for invalid uuid")
	}
	if _, ok := parsePrefixedUUID("other:"+u, "mbid:"); ok {
		t.Fatal("expected false for non-matching prefix")
	}

	uuidCases := []struct {
		in   string
		want bool
	}{
		{u, true},
		{strings.ToUpper(u), true},
		{"short", false},
		{"a74b1b7f_71a5-4011-9441-d0b5e4122711", false},
		{"g74b1b7f-71a5-4011-9441-d0b5e4122711", false},
	}
	for _, tc := range uuidCases {
		if got := looksLikeUUID(tc.in); got != tc.want {
			t.Errorf("looksLikeUUID(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}

	if got := slugify("  The Beatles! (1960) "); got != "the-beatles-1960" {
		t.Fatalf("slugify = %q", got)
	}
	if got := cleanTitle("  OK Computer  "); got != "okcomputer" {
		t.Fatalf("cleanTitle = %q", got)
	}
	if got := truncate("hello", 10); got != "hello" {
		t.Fatalf("truncate short = %q", got)
	}
	if got := truncate("hello world", 5); got != "hello" {
		t.Fatalf("truncate long = %q", got)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}
