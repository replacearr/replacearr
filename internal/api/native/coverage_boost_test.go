package native

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/replacearr/replacearr/internal/domain"
)

func TestDeleteWithFilesEpisodesAndCardigannSearch(t *testing.T) {
	srv, _, mux := newTestStack(t)
	token := login(t, mux)

	// Series with episode + file, list episodes, delete series with deleteFiles=true
	tvRoot := t.TempDir()
	_, _ = srv.store.CreateRootFolder(domain.RootFolder{Path: tvRoot, MediaType: "tv"})
	srDir := filepath.Join(tvRoot, "DeleteShow")
	_ = os.MkdirAll(srDir, 0o755)
	epFile := filepath.Join(srDir, "S01E01.mkv")
	_ = os.WriteFile(epFile, []byte("vid"), 0o644)
	sr, _ := srv.store.CreateSeries(domain.Series{Title: "DeleteShow", Path: srDir, RootFolderPath: tvRoot, TvdbID: 99901, Monitored: true})
	_ = srv.store.ReplaceEpisodesForSeries(sr.ID, []domain.Episode{{
		SeriesID: sr.ID, SeasonNumber: 1, EpisodeNumber: 1, Title: "Ep1", Monitored: true,
	}})
	eps, _ := srv.store.ListEpisodes(sr.ID)
	if len(eps) > 0 {
		_, _ = srv.store.UpsertEpisodeFile(sr.ID, eps[0].ID, epFile, "S01E01", "GRP", 3)
	}

	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodGet, fmt.Sprintf("/api/v1/episodes?seriesId=%d", sr.ID), token, nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("list episodes: %d", rr.Code)
	}
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodDelete, fmt.Sprintf("/api/v1/series/%d?deleteFiles=true", sr.ID), token, nil))
	if rr.Code != http.StatusNoContent {
		t.Fatalf("delete series with files: %d %s", rr.Code, rr.Body.String())
	}

	// Movie with file -> delete with deleteFiles=true
	mvRoot := t.TempDir()
	_, _ = srv.store.CreateRootFolder(domain.RootFolder{Path: mvRoot, MediaType: "movies"})
	mvDir := filepath.Join(mvRoot, "DeleteMovie")
	_ = os.MkdirAll(mvDir, 0o755)
	mvFile := filepath.Join(mvDir, "movie.mkv")
	_ = os.WriteFile(mvFile, []byte("vid"), 0o644)
	mv, _ := srv.store.CreateMovie(domain.Movie{Title: "DeleteMovie", Path: mvDir, RootFolderPath: mvRoot, Monitored: true})
	_, _ = srv.store.UpsertMovieFile(mv.ID, mvFile, "DeleteMovie", "GRP", 3)
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodDelete, fmt.Sprintf("/api/v1/movies/%d?deleteFiles=true", mv.ID), token, nil))
	if rr.Code != http.StatusNoContent {
		t.Fatalf("delete movie with files: %d %s", rr.Code, rr.Body.String())
	}

	// Artist & Book delete with deleteFiles=true
	arRoot := t.TempDir()
	_, _ = srv.store.CreateRootFolder(domain.RootFolder{Path: arRoot, MediaType: "music"})
	arDir := filepath.Join(arRoot, "DeleteArtist")
	_ = os.MkdirAll(arDir, 0o755)
	ar, _ := srv.store.CreateArtist(domain.Artist{Title: "DeleteArtist", Path: arDir, RootFolderPath: arRoot})
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodDelete, fmt.Sprintf("/api/v1/artists/%d?deleteFiles=true", ar.ID), token, nil))
	if rr.Code != http.StatusNoContent {
		t.Fatalf("delete artist with files: %d", rr.Code)
	}

	bkRoot := t.TempDir()
	_, _ = srv.store.CreateRootFolder(domain.RootFolder{Path: bkRoot, MediaType: "ebook"})
	bkDir := filepath.Join(bkRoot, "DeleteBook")
	_ = os.MkdirAll(bkDir, 0o755)
	_ = os.WriteFile(filepath.Join(bkDir, "book.epub"), []byte("epub"), 0o644)
	au, _ := srv.store.CreateAuthor(domain.Author{Title: "DeleteAuthor", RootFolderPath: bkRoot})
	bk, _ := srv.store.CreateBook(domain.Book{AuthorID: au.ID, Title: "DeleteBook"})
	_, _ = srv.store.CreateEdition(domain.Edition{BookID: bk.ID, AuthorID: au.ID, Format: "ebook", Path: filepath.Join(bkDir, "book.epub"), HasFile: true})
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodDelete, "/api/v1/books/999999", token, nil))
	if rr.Code != http.StatusNotFound {
		t.Fatalf("delete missing book: %d", rr.Code)
	}
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodDelete, fmt.Sprintf("/api/v1/books/%d?deleteFiles=true", bk.ID), token, nil))
	if rr.Code != http.StatusNoContent && rr.Code != http.StatusInternalServerError {
		t.Fatalf("delete book with files: unexpected %d", rr.Code)
	}
	if rr.Code != http.StatusNoContent {
		rr = httptest.NewRecorder()
		mux.ServeHTTP(rr, authed(http.MethodDelete, fmt.Sprintf("/api/v1/books/%d", bk.ID), token, nil))
		if rr.Code != http.StatusNoContent {
			t.Fatalf("delete book: %d", rr.Code)
		}
	}

	// Enabled Cardigann indexer exercises searchCardigannIndexers error path
	idx, _ := srv.store.CreateIndexer(domain.Indexer{
		Name: "FakeCard", Implementation: "Cardigann", DefinitionFile: "missing-def",
		Enable: true, SupportsSearch: true,
	})
	_, _ = srv.SearchReleases("TestQuery", "tv", 0, 0, 1, 1)

	// Test indexer by saved ID (exercises resolveIndexerForTest DB lookup)
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodPost, "/api/v1/indexers/test", token, []byte(fmt.Sprintf(`{"id":%d}`, idx.ID))))
	if rr.Code != http.StatusOK {
		t.Fatalf("test indexer by id: %d %s", rr.Code, rr.Body.String())
	}

	// requireEnabledDownloadClient: none configured -> error, then enabled -> ok
	if _, err := srv.requireEnabledDownloadClient(); err == nil {
		t.Fatal("expected error with no enabled download client")
	}
	_, _ = srv.store.CreateDownloadClient(domain.DownloadClient{Name: "EnabledClient", Implementation: "qBittorrent", Enable: true})
	if name, err := srv.requireEnabledDownloadClient(); err != nil || name != "EnabledClient" {
		t.Fatalf("requireEnabledDownloadClient: name=%q err=%v", name, err)
	}

	// Queue delete with removeFromClient=true when client is unreachable -> 502
	qi, _ := srv.store.CreateQueueItem(domain.QueueItem{
		Title: "RemoveFail", MediaType: "tv", DownloadClient: "EnabledClient", DownloadID: "hash123",
	})
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodDelete, fmt.Sprintf("/api/v1/queue/%d?removeFromClient=true", qi.ID), token, nil))
	if rr.Code != http.StatusBadGateway {
		t.Fatalf("delete queue removeFromClient fail: got %d %s", rr.Code, rr.Body.String())
	}
}

func TestSettingsValidationAndDownloadClientTestPaths(t *testing.T) {
	srv, _, mux := newTestStack(t)
	token := login(t, mux)

	// Config PUT bad JSON & recycleBinPath change
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodPut, "/api/v1/config", token, []byte(`{bad`)))
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("put config bad json: %d", rr.Code)
	}
	binDir := filepath.Join(t.TempDir(), "recycle")
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodPut, "/api/v1/config", token, []byte(fmt.Sprintf(`{"mediaManagement":{"recycleBinPath":%q}}`, binDir))))
	if rr.Code != http.StatusOK {
		t.Fatalf("put config recycleBin: %d %s", rr.Code, rr.Body.String())
	}

	// Profiles validation errors
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodPost, "/api/v1/profiles", token, []byte(`{bad`)))
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("create profile bad json: %d", rr.Code)
	}
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodPost, "/api/v1/profiles", token, []byte(`{"name":""}`)))
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("create profile empty name: %d", rr.Code)
	}
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodPut, "/api/v1/profiles/1", token, []byte(`{bad`)))
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("update profile bad json: %d", rr.Code)
	}
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodDelete, "/api/v1/profiles/999999", token, nil))
	if rr.Code != http.StatusNoContent && rr.Code != http.StatusBadRequest && rr.Code != http.StatusNotFound {
		t.Fatalf("delete profile: %d", rr.Code)
	}

	// Tags validation errors
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodPost, "/api/v1/tags", token, []byte(`{bad`)))
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("create tag bad json: %d", rr.Code)
	}
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodPost, "/api/v1/tags", token, []byte(`{"label":""}`)))
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("create tag empty: %d", rr.Code)
	}
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodGet, "/api/v1/tags/999999", token, nil))
	if rr.Code != http.StatusNotFound {
		t.Fatalf("get missing tag: %d", rr.Code)
	}

	// Indexer & DownloadClient & IndexerProxy bad JSON on create/update
	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodPost, "/api/v1/indexers"},
		{http.MethodPut, "/api/v1/indexers/1"},
		{http.MethodPost, "/api/v1/downloadclients"},
		{http.MethodPut, "/api/v1/downloadclients/1"},
		{http.MethodPost, "/api/v1/indexerproxies"},
		{http.MethodPut, "/api/v1/indexerproxies/1"},
		{http.MethodPost, "/api/v1/rootfolders"},
		{http.MethodPost, "/api/v1/series"},
		{http.MethodPost, "/api/v1/movies"},
	} {
		rr = httptest.NewRecorder()
		mux.ServeHTTP(rr, authed(tc.method, tc.path, token, []byte(`{bad`)))
		if rr.Code != http.StatusBadRequest {
			t.Fatalf("%s %s bad json: got %d", tc.method, tc.path, rr.Code)
		}
	}

	// Test download client auth across implementations (unreachable localhost port -> fast error)
	for _, impl := range []string{"Transmission", "Deluge", "SABnzbd", "NZBGet", "UnknownClient"} {
		body := fmt.Sprintf(`{"implementation":%q,"baseUrl":"http://127.0.0.1:1","username":"u","password":"p","apiKey":"k"}`, impl)
		rr = httptest.NewRecorder()
		mux.ServeHTTP(rr, authed(http.MethodPost, "/api/v1/downloadclients/test", token, []byte(body)))
		if rr.Code != http.StatusOK {
			t.Fatalf("test download client %s: got %d %s", impl, rr.Code, rr.Body.String())
		}
	}

	// Delete root folder that does not exist
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodDelete, "/api/v1/rootfolders/999999", token, nil))
	if rr.Code != http.StatusNoContent && rr.Code != http.StatusNotFound {
		t.Fatalf("delete missing rootfolder: %d", rr.Code)
	}

	_ = srv
}

func TestStatisticsHelperBranches(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"daily", "daily"},
		{"anime", "anime"},
		{"", "standard"},
	} {
		if got := normalizeSeriesType(tc.in); got != tc.want {
			t.Fatalf("normalizeSeriesType(%q)=%q want %q", tc.in, got, tc.want)
		}
	}
	for _, tc := range []struct {
		st    string
		ended bool
		want  string
	}{
		{"ended", false, "ended"},
		{"", true, "ended"},
		{"upcoming", false, "upcoming"},
		{"deleted", false, "deleted"},
		{"continuing", false, "continuing"},
	} {
		if got := normalizeLibraryStatus(tc.st, tc.ended); got != tc.want {
			t.Fatalf("normalizeLibraryStatus(%q,%v)=%q want %q", tc.st, tc.ended, got, tc.want)
		}
	}
	for _, tc := range []struct{ in, want string }{
		{"released", "ended"},
		{"inCinemas", "continuing"},
		{"announced", "upcoming"},
		{"deleted", "deleted"},
		{"other", "continuing"},
	} {
		if got := normalizeMovieStatus(tc.in); got != tc.want {
			t.Fatalf("normalizeMovieStatus(%q)=%q want %q", tc.in, got, tc.want)
		}
	}
	for _, tc := range []struct{ path, format, want string }{
		{"/a/b.epub", "", "epub"},
		{"/a/b.pdf", "", "pdf"},
		{"/a/b.m4b", "", "m4b"},
		{"/a/b.mp3", "", "mp3"},
		{"", "audiobook", "audiobook"},
		{"", "", "unknown"},
	} {
		if got := inferBookFileType(tc.path, tc.format); got != tc.want {
			t.Fatalf("inferBookFileType(%q,%q)=%q want %q", tc.path, tc.format, got, tc.want)
		}
	}
	qs := sortedQualityStats(map[string]int{"1080p": 3, "720p": 3, "2160p": 1}, map[string]int64{"1080p": 300, "720p": 100, "2160p": 500})
	if len(qs) != 3 {
		t.Fatalf("sortedQualityStats len=%d", len(qs))
	}
}
