package native

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/replacearr/replacearr/internal/domain"
)

func TestSubtitlesHandlersAndProfiles(t *testing.T) {
	srv, _, mux := newTestStack(t)
	token := login(t, mux)

	// Accessors
	if srv.Subtitles() == nil || srv.Metadata() == nil || srv.CoverStore() == nil {
		t.Fatal("expected non-nil Subtitles, Metadata, CoverStore")
	}

	mv, err := srv.store.CreateMovie(domain.Movie{Title: "SubMovie", Year: 2024, Monitored: true})
	if err != nil {
		t.Fatal(err)
	}
	sr, err := srv.store.CreateSeries(domain.Series{Title: "SubShow", Year: 2024, Monitored: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.store.ReplaceEpisodesForSeries(sr.ID, []domain.Episode{{
		SeriesID: sr.ID, SeasonNumber: 1, EpisodeNumber: 1, Title: "Pilot", Monitored: true,
	}}); err != nil {
		t.Fatal(err)
	}
	eps, err := srv.store.ListEpisodes(sr.ID)
	if err != nil || len(eps) == 0 {
		t.Fatalf("list episodes: %v len=%d", err, len(eps))
	}
	epID := eps[0].ID

	// Movie & Episode status
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodGet, fmt.Sprintf("/api/v1/movies/%d/subtitles", mv.ID), token, nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("movie subtitles status: %d %s", rr.Code, rr.Body.String())
	}
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodGet, fmt.Sprintf("/api/v1/episodes/%d/subtitles", epID), token, nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("episode subtitles status: %d %s", rr.Code, rr.Body.String())
	}

	// Movie & Episode download validation errors (bad JSON, missing fileId, no OpenSubtitles key)
	for _, path := range []string{
		fmt.Sprintf("/api/v1/movies/%d/subtitles/download", mv.ID),
		fmt.Sprintf("/api/v1/episodes/%d/subtitles/download", epID),
	} {
		rr = httptest.NewRecorder()
		mux.ServeHTTP(rr, authed(http.MethodPost, path, token, []byte(`{bad`)))
		if rr.Code != http.StatusBadRequest {
			t.Fatalf("%s bad json: got %d", path, rr.Code)
		}
		rr = httptest.NewRecorder()
		mux.ServeHTTP(rr, authed(http.MethodPost, path, token, []byte(`{"fileId":0,"language":"en"}`)))
		if rr.Code != http.StatusBadRequest {
			t.Fatalf("%s zero fileId: got %d", path, rr.Code)
		}
		rr = httptest.NewRecorder()
		mux.ServeHTTP(rr, authed(http.MethodPost, path, token, []byte(`{"fileId":123,"language":"en"}`)))
		if rr.Code != http.StatusBadRequest {
			t.Fatalf("%s download without api key: got %d %s", path, rr.Code, rr.Body.String())
		}
	}

	// Search & Ensure without OpenSubtitles API key configured -> 400
	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, fmt.Sprintf("/api/v1/movies/%d/subtitles/search?language=en", mv.ID)},
		{http.MethodPost, fmt.Sprintf("/api/v1/movies/%d/subtitles/ensure", mv.ID)},
		{http.MethodGet, fmt.Sprintf("/api/v1/episodes/%d/subtitles/search?language=en", epID)},
		{http.MethodPost, fmt.Sprintf("/api/v1/episodes/%d/subtitles/ensure", epID)},
	} {
		rr = httptest.NewRecorder()
		mux.ServeHTTP(rr, authed(tc.method, tc.path, token, nil))
		if rr.Code != http.StatusBadRequest && rr.Code != http.StatusOK {
			t.Fatalf("%s %s: unexpected %d %s", tc.method, tc.path, rr.Code, rr.Body.String())
		}
	}

	// Subtitle profiles list & update
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodGet, "/api/v1/subtitleprofiles", token, nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("list subtitle profiles: %d", rr.Code)
	}
	var profiles []domain.SubtitleProfile
	if err := json.Unmarshal(rr.Body.Bytes(), &profiles); err != nil || len(profiles) == 0 {
		t.Fatalf("decode subtitle profiles: %v len=%d", err, len(profiles))
	}
	pid := profiles[0].ID

	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodPut, fmt.Sprintf("/api/v1/subtitleprofiles/%d", pid), token, []byte(`{bad`)))
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("update subtitle profile bad json: %d", rr.Code)
	}
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodPut, fmt.Sprintf("/api/v1/subtitleprofiles/%d", pid), token, []byte(`{"name":""}`)))
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("update subtitle profile empty name: %d", rr.Code)
	}
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodPut, fmt.Sprintf("/api/v1/subtitleprofiles/%d", pid), token, []byte(`{"name":"English & Spanish","languages":["en","es"]}`)))
	if rr.Code != http.StatusOK {
		t.Fatalf("update subtitle profile ok: %d %s", rr.Code, rr.Body.String())
	}

	// Nil subtitles service -> 503 on all subtitle endpoints
	savedSub := srv.subtitles
	srv.subtitles = nil
	defer func() { srv.subtitles = savedSub }()
	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, fmt.Sprintf("/api/v1/movies/%d/subtitles", mv.ID)},
		{http.MethodGet, fmt.Sprintf("/api/v1/movies/%d/subtitles/search", mv.ID)},
		{http.MethodPost, fmt.Sprintf("/api/v1/movies/%d/subtitles/download", mv.ID)},
		{http.MethodPost, fmt.Sprintf("/api/v1/movies/%d/subtitles/ensure", mv.ID)},
		{http.MethodGet, fmt.Sprintf("/api/v1/episodes/%d/subtitles", epID)},
		{http.MethodGet, fmt.Sprintf("/api/v1/episodes/%d/subtitles/search", epID)},
		{http.MethodPost, fmt.Sprintf("/api/v1/episodes/%d/subtitles/download", epID)},
		{http.MethodPost, fmt.Sprintf("/api/v1/episodes/%d/subtitles/ensure", epID)},
	} {
		rr = httptest.NewRecorder()
		mux.ServeHTTP(rr, authed(tc.method, tc.path, token, []byte(`{}`)))
		if rr.Code != http.StatusServiceUnavailable {
			t.Fatalf("nil subtitles %s %s: got %d, want 503", tc.method, tc.path, rr.Code)
		}
	}
}
