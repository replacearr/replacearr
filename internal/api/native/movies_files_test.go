package native

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/replacearr/replacearr/internal/domain"
)

func TestMovieFilesAndExtraFilesHandlers(t *testing.T) {
	srv, _, mux := newTestStack(t)
	token := login(t, mux)

	movieDir := filepath.Join(t.TempDir(), "Inception (2010)")
	if err := os.MkdirAll(movieDir, 0o755); err != nil {
		t.Fatal(err)
	}
	videoPath := filepath.Join(movieDir, "Inception.2010.1080p.mkv")
	if err := os.WriteFile(videoPath, []byte("fake video data"), 0o644); err != nil {
		t.Fatal(err)
	}
	extraSub := filepath.Join(movieDir, "Inception.en.srt")
	if err := os.WriteFile(extraSub, []byte("1\n00:00:01,000 --> 00:00:02,000\nHello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	extraNfo := filepath.Join(movieDir, "movie.nfo")
	if err := os.WriteFile(extraNfo, []byte("<movie><title>Inception</title></movie>"), 0o644); err != nil {
		t.Fatal(err)
	}

	mv, err := srv.store.CreateMovie(domain.Movie{
		Title:     "Inception",
		Year:      2010,
		TmdbID:    27205,
		Path:      movieDir,
		Monitored: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	mvOther, err := srv.store.CreateMovie(domain.Movie{
		Title:     "Other Movie",
		Year:      2020,
		Monitored: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	mf, err := srv.store.UpsertMovieFile(mv.ID, videoPath, "Inception.2010.1080p-GRP", "GRP", 15)
	if err != nil {
		t.Fatal(err)
	}

	// GET movie 404
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodGet, "/api/v1/movies/999999", token, nil))
	if rr.Code != http.StatusNotFound {
		t.Fatalf("get missing movie: got %d", rr.Code)
	}

	// PUT movie 404 & bad JSON & success
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodPut, "/api/v1/movies/999999", token, []byte(`{"title":"X"}`)))
	if rr.Code != http.StatusNotFound {
		t.Fatalf("update missing movie: got %d", rr.Code)
	}
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodPut, fmt.Sprintf("/api/v1/movies/%d", mv.ID), token, []byte(`{bad`)))
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("update bad json: got %d", rr.Code)
	}
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodPut, fmt.Sprintf("/api/v1/movies/%d", mv.ID), token, []byte(`{"title":"Inception Updated","qualityProfileId":1,"monitored":false,"tags":[1]}`)))
	if rr.Code != http.StatusOK {
		t.Fatalf("update movie: got %d %s", rr.Code, rr.Body.String())
	}

	// POST refresh movie metadata error paths: 404 and no TMDB ID
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodPost, "/api/v1/movies/999999/refresh", token, nil))
	if rr.Code != http.StatusNotFound {
		t.Fatalf("refresh missing movie: got %d", rr.Code)
	}
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodPost, fmt.Sprintf("/api/v1/movies/%d/refresh", mvOther.ID), token, nil))
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("refresh movie without tmdbId: got %d %s", rr.Code, rr.Body.String())
	}

	// GET movie files: 404 and 200 with media + extra
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodGet, "/api/v1/movies/999999/files", token, nil))
	if rr.Code != http.StatusNotFound {
		t.Fatalf("files missing movie: got %d", rr.Code)
	}
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodGet, fmt.Sprintf("/api/v1/movies/%d/files", mv.ID), token, nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("list movie files: got %d %s", rr.Code, rr.Body.String())
	}
	var filesResp struct {
		Media []domain.MovieFile      `json:"media"`
		Extra []domain.MovieExtraFile `json:"extra"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &filesResp); err != nil {
		t.Fatal(err)
	}
	if len(filesResp.Media) != 1 {
		t.Fatalf("expected 1 media file, got %d", len(filesResp.Media))
	}

	// GET movie file details: 404 missing file, 404 wrong movie, 200 ok
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodGet, fmt.Sprintf("/api/v1/movies/%d/files/999999/details", mv.ID), token, nil))
	if rr.Code != http.StatusNotFound {
		t.Fatalf("file details missing: got %d", rr.Code)
	}
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodGet, fmt.Sprintf("/api/v1/movies/%d/files/%d/details", mvOther.ID, mf.ID), token, nil))
	if rr.Code != http.StatusNotFound {
		t.Fatalf("file details wrong movie: got %d", rr.Code)
	}
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodGet, fmt.Sprintf("/api/v1/movies/%d/files/%d/details", mv.ID, mf.ID), token, nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("file details ok: got %d %s", rr.Code, rr.Body.String())
	}

	// PUT movie file: 404 missing, 404 wrong movie, 400 bad json, 200 ok
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodPut, fmt.Sprintf("/api/v1/movies/%d/files/999999", mv.ID), token, []byte(`{}`)))
	if rr.Code != http.StatusNotFound {
		t.Fatalf("update missing file: got %d", rr.Code)
	}
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodPut, fmt.Sprintf("/api/v1/movies/%d/files/%d", mvOther.ID, mf.ID), token, []byte(`{}`)))
	if rr.Code != http.StatusNotFound {
		t.Fatalf("update wrong movie file: got %d", rr.Code)
	}
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodPut, fmt.Sprintf("/api/v1/movies/%d/files/%d", mv.ID, mf.ID), token, []byte(`{bad`)))
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("update bad json: got %d", rr.Code)
	}
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodPut, fmt.Sprintf("/api/v1/movies/%d/files/%d", mv.ID, mf.ID), token, []byte(`{"releaseGroup":"NEWGRP"}`)))
	if rr.Code != http.StatusOK {
		t.Fatalf("update file ok: got %d %s", rr.Code, rr.Body.String())
	}

	// Extra file details: 400 missing path, 404 missing movie, 200 ok
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodGet, fmt.Sprintf("/api/v1/movies/%d/extra-files/details", mv.ID), token, nil))
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("extra details missing path: got %d", rr.Code)
	}
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodGet, "/api/v1/movies/999999/extra-files/details?path=Inception.en.srt", token, nil))
	if rr.Code != http.StatusNotFound {
		t.Fatalf("extra details missing movie: got %d", rr.Code)
	}
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodGet, fmt.Sprintf("/api/v1/movies/%d/extra-files/details?path=Inception.en.srt", mv.ID), token, nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("extra details ok: got %d %s", rr.Code, rr.Body.String())
	}

	// PUT extra file (rename): 400 bad json, 400 missing fields, 404 missing movie, 200 ok
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodPut, fmt.Sprintf("/api/v1/movies/%d/extra-files", mv.ID), token, []byte(`{bad`)))
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("rename extra bad json: got %d", rr.Code)
	}
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodPut, fmt.Sprintf("/api/v1/movies/%d/extra-files", mv.ID), token, []byte(`{"relativePath":""}`)))
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("rename extra missing fields: got %d", rr.Code)
	}
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodPut, "/api/v1/movies/999999/extra-files", token, []byte(`{"relativePath":"movie.nfo","newName":"renamed.nfo"}`)))
	if rr.Code != http.StatusNotFound {
		t.Fatalf("rename extra missing movie: got %d", rr.Code)
	}
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodPut, fmt.Sprintf("/api/v1/movies/%d/extra-files", mv.ID), token, []byte(`{"relativePath":"movie.nfo","newName":"renamed.nfo"}`)))
	if rr.Code != http.StatusOK {
		t.Fatalf("rename extra ok: got %d %s", rr.Code, rr.Body.String())
	}

	// DELETE extra file: 400 missing path, 404 missing movie, 204 ok (via body & via query)
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodDelete, fmt.Sprintf("/api/v1/movies/%d/extra-files", mv.ID), token, []byte(`{}`)))
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("delete extra missing path: got %d", rr.Code)
	}
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodDelete, "/api/v1/movies/999999/extra-files?path=renamed.nfo", token, nil))
	if rr.Code != http.StatusNotFound {
		t.Fatalf("delete extra missing movie: got %d", rr.Code)
	}
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodDelete, fmt.Sprintf("/api/v1/movies/%d/extra-files", mv.ID), token, []byte(`{"relativePath":"renamed.nfo"}`)))
	if rr.Code != http.StatusNoContent {
		t.Fatalf("delete extra ok: got %d %s", rr.Code, rr.Body.String())
	}
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodDelete, fmt.Sprintf("/api/v1/movies/%d/extra-files", mv.ID), token, []byte(`{"path":"Inception.en.srt"}`)))
	if rr.Code != http.StatusNoContent {
		t.Fatalf("delete extra via path ok: got %d %s", rr.Code, rr.Body.String())
	}

	// DELETE movie file: 404 missing, 404 wrong movie, 204 ok
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodDelete, fmt.Sprintf("/api/v1/movies/%d/files/999999", mv.ID), token, nil))
	if rr.Code != http.StatusNotFound {
		t.Fatalf("delete missing file: got %d", rr.Code)
	}
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodDelete, fmt.Sprintf("/api/v1/movies/%d/files/%d", mvOther.ID, mf.ID), token, nil))
	if rr.Code != http.StatusNotFound {
		t.Fatalf("delete wrong movie file: got %d", rr.Code)
	}
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodDelete, fmt.Sprintf("/api/v1/movies/%d/files/%d?deleteFiles=true", mv.ID, mf.ID), token, nil))
	if rr.Code != http.StatusNoContent {
		t.Fatalf("delete file ok: got %d %s", rr.Code, rr.Body.String())
	}
}

func TestClassifyExtraType(t *testing.T) {
	cases := map[string]string{
		"srt": "subtitle",
		"vtt": "subtitle",
		"jpg": "image",
		"png": "image",
		"nfo": "nfo",
		"txt": "nfo",
		"bin": "other",
	}
	for ext, want := range cases {
		if got := classifyExtraType(ext); got != want {
			t.Fatalf("classifyExtraType(%q)=%q want %q", ext, got, want)
		}
	}
}
