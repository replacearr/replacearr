package native

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/replacearr/replacearr/internal/domain"
	"github.com/replacearr/replacearr/internal/libraryimport"
	"github.com/replacearr/replacearr/internal/tasks"
)

type stubQueueSyncer struct{ called bool }

func (s *stubQueueSyncer) SyncProgress(_ context.Context) { s.called = true }

func TestExpandedBlocklistStatisticsCalendarAndHealth(t *testing.T) {
	srv, _, mux := newTestStack(t)
	token := login(t, mux)

	syncer := &stubQueueSyncer{}
	srv.SetQueueProgressSyncer(syncer)

	// Blocklist bulk delete & validation
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodPost, "/api/v1/blocklist", token, []byte(`{"sourceTitle":""}`)))
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("blocklist empty title: %d", rr.Code)
	}
	b1, err := srv.store.CreateBlocklist(domain.BlocklistItem{SourceTitle: "Bad.Release.1", MediaType: "tv"})
	if err != nil {
		t.Fatal(err)
	}
	b2, err := srv.store.CreateBlocklist(domain.BlocklistItem{SourceTitle: "Bad.Release.2", MediaType: "movies"})
	if err != nil {
		t.Fatal(err)
	}
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodDelete, "/api/v1/blocklist/bulk", token, []byte(`{bad`)))
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("blocklist bulk bad json: %d", rr.Code)
	}
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodDelete, "/api/v1/blocklist/bulk", token, []byte(fmt.Sprintf(`{"ids":[%d,%d]}`, b1.ID, b2.ID))))
	if rr.Code != http.StatusNoContent {
		t.Fatalf("blocklist bulk ok: %d %s", rr.Code, rr.Body.String())
	}

	// Seed rich library data for Statistics & Calendar
	now := time.Now().UTC()
	yesterday := now.AddDate(0, 0, -1).Format("2006-01-02")
	tomorrow := now.AddDate(0, 0, 1).Format("2006-01-02")

	sr, err := srv.store.CreateSeries(domain.Series{
		Title: "StatShow", Year: 2024, Status: "continuing", SeriesType: "standard",
		QualityProfileID: 1, Monitored: true, Genres: []string{"Drama", "Sci-Fi"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.store.ReplaceEpisodesForSeries(sr.ID, []domain.Episode{
		{SeriesID: sr.ID, SeasonNumber: 1, EpisodeNumber: 1, Title: "Ep1", AirDate: yesterday, Monitored: true, HasFile: true},
		{SeriesID: sr.ID, SeasonNumber: 1, EpisodeNumber: 2, Title: "Ep2", AirDate: yesterday, Monitored: true, HasFile: false},
		{SeriesID: sr.ID, SeasonNumber: 1, EpisodeNumber: 3, Title: "Ep3", AirDate: tomorrow, Monitored: true, HasFile: false},
		{SeriesID: sr.ID, SeasonNumber: 1, EpisodeNumber: 4, Title: "Ep4", AirDate: yesterday, Monitored: false, HasFile: false},
	}); err != nil {
		t.Fatal(err)
	}
	eps, _ := srv.store.ListEpisodes(sr.ID)
	if len(eps) > 0 {
		_, _ = srv.store.UpsertEpisodeFile(sr.ID, eps[0].ID, filepath.Join(t.TempDir(), "StatShow.S01E01.1080p.mkv"), "StatShow.S01E01.1080p", "GRP", 1024)
	}

	mv1, _ := srv.store.CreateMovie(domain.Movie{
		Title: "StatMovie1", Year: 2024, Status: "released", QualityProfileID: 1,
		Monitored: true, DigitalRelease: yesterday, Genres: []string{"Action"},
	})
	_, _ = srv.store.UpsertMovieFile(mv1.ID, filepath.Join(t.TempDir(), "StatMovie1.2024.2160p.mkv"), "StatMovie1.2024.2160p", "GRP", 2048)
	_, _ = srv.store.CreateMovie(domain.Movie{
		Title: "StatMovie2", Year: 2025, Status: "announced", QualityProfileID: 999,
		Monitored: true, InCinemas: tomorrow, Genres: []string{"Comedy"},
	})

	artist, _ := srv.store.CreateArtist(domain.Artist{Title: "StatArtist", Status: "continuing", Monitored: true, Genres: []string{"Rock"}})
	_, _ = srv.store.CreateAlbum(domain.Album{ArtistID: artist.ID, Title: "Album1", ReleaseDate: yesterday, Monitored: true, HasFile: true, Genres: []string{"Rock"}})
	_, _ = srv.store.CreateAlbum(domain.Album{ArtistID: artist.ID, Title: "Album2", ReleaseDate: tomorrow, Monitored: true, HasFile: false})

	author, _ := srv.store.CreateAuthor(domain.Author{Title: "StatAuthor", Status: "continuing", Monitored: true, Genres: []string{"Fiction"}})
	book1, _ := srv.store.CreateBook(domain.Book{AuthorID: author.ID, Title: "Book1", ReleaseDate: yesterday, Monitored: true, Genres: []string{"Fiction"}})
	_, _ = srv.store.CreateEdition(domain.Edition{BookID: book1.ID, Format: "epub", Path: "/tmp/book1.epub", HasFile: true})
	_, _ = srv.store.CreateBook(domain.Book{AuthorID: author.ID, Title: "Book2", ReleaseDate: tomorrow, Monitored: true})

	// Queue item so calendar sees queued items & GET /api/v1/queue invokes syncer
	_, _ = srv.store.CreateQueueItem(domain.QueueItem{Title: "QueuedEp", MediaType: "tv", SeriesID: sr.ID, EpisodeID: eps[1].ID})
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodGet, "/api/v1/queue", token, nil))
	if rr.Code != http.StatusOK || !syncer.called {
		t.Fatalf("queue sync: code=%d called=%v", rr.Code, syncer.called)
	}

	// Statistics for all 4 mediaTypes + invalid
	for _, mt := range []string{"tv", "movies", "music", "books"} {
		rr = httptest.NewRecorder()
		mux.ServeHTTP(rr, authed(http.MethodGet, "/api/v1/statistics?mediaType="+mt, token, nil))
		if rr.Code != http.StatusOK {
			t.Fatalf("statistics %s: got %d %s", mt, rr.Code, rr.Body.String())
		}
	}
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodGet, "/api/v1/statistics?mediaType=invalid", token, nil))
	if rr.Code != http.StatusInternalServerError {
		t.Fatalf("statistics invalid: got %d", rr.Code)
	}

	// Calendar: all media, filtered media, filtered statuses
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodGet, "/api/v1/calendar", token, nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("calendar all: got %d %s", rr.Code, rr.Body.String())
	}
	var events []domain.CalendarEvent
	if err := json.Unmarshal(rr.Body.Bytes(), &events); err != nil || len(events) == 0 {
		t.Fatalf("calendar events: err=%v len=%d", err, len(events))
	}
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodGet, "/api/v1/calendar?mediaTypes=tv,movies&statuses=downloaded,missing", token, nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("calendar filtered: got %d", rr.Code)
	}

	// parseLooseDate edge cases
	if !parseLooseDate("").IsZero() || !parseLooseDate("not-a-date").IsZero() {
		t.Fatal("expected zero time for invalid dates")
	}
	if parseLooseDate("2026-05-01").IsZero() {
		t.Fatal("expected valid date")
	}

	// Health checks with existing dir, missing dir, non-dir file, download client, flaresolverr proxy
	goodDir := t.TempDir()
	notADir := filepath.Join(goodDir, "file.txt")
	_ = os.WriteFile(notADir, []byte("x"), 0o644)
	_, _ = srv.store.CreateRootFolder(domain.RootFolder{Path: goodDir, MediaType: "movies", FreeSpace: 512})
	_, _ = srv.store.CreateRootFolder(domain.RootFolder{Path: filepath.Join(goodDir, "missing"), MediaType: "tv"})
	_, _ = srv.store.CreateRootFolder(domain.RootFolder{Path: notADir, MediaType: "music"})
	_, _ = srv.store.CreateDownloadClient(domain.DownloadClient{Name: "qBit", Implementation: "qbittorrent", Enable: true})
	_, _ = srv.store.CreateIndexerProxy(domain.IndexerProxy{Name: "FS", Implementation: "FlareSolverr", Host: "http://127.0.0.1:8191", Enable: true})

	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodGet, "/api/v1/system/healthchecks", token, nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("healthchecks: %d %s", rr.Code, rr.Body.String())
	}
}

func TestSystemTasksBackupsLogsAndChangelog(t *testing.T) {
	srv, _, mux := newTestStack(t)
	token := login(t, mux)

	// Without scheduler -> 503 on mutating/download endpoints
	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodPost, "/api/v1/system/tasks/Backup/run"},
		{http.MethodPost, "/api/v1/system/backup"},
		{http.MethodGet, "/api/v1/system/backup/nope.zip"},
		{http.MethodDelete, "/api/v1/system/backup/nope.zip"},
		{http.MethodPost, "/api/v1/system/backup/nope.zip/restore"},
	} {
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, authed(tc.method, tc.path, token, nil))
		if rr.Code != http.StatusServiceUnavailable {
			t.Fatalf("no scheduler %s %s: got %d", tc.method, tc.path, rr.Code)
		}
	}

	// Wire real scheduler
	sched := tasks.New(srv.store, srv.cfg.ConfigDir, srv.cfg.DatabasePath)
	srv.SetScheduler(sched)

	// List tasks & run unknown task
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodGet, "/api/v1/system/tasks", token, nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("list tasks: %d", rr.Code)
	}
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodPost, "/api/v1/system/tasks/NoSuchTask/run", token, nil))
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("run unknown task: %d", rr.Code)
	}

	// Create, list, download, restore, delete backup
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodPost, "/api/v1/system/backup", token, nil))
	if rr.Code != http.StatusCreated {
		t.Fatalf("create backup: %d %s", rr.Code, rr.Body.String())
	}
	var created struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &created); err != nil || created.ID == "" {
		t.Fatalf("decode backup: %v %s", err, rr.Body.String())
	}

	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodGet, "/api/v1/system/backup", token, nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("list backups: %d", rr.Code)
	}

	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodGet, "/api/v1/system/backup/"+created.ID, token, nil))
	if rr.Code != http.StatusOK || rr.Header().Get("Content-Type") != "application/zip" {
		t.Fatalf("download backup: %d ct=%s", rr.Code, rr.Header().Get("Content-Type"))
	}
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodGet, "/api/v1/system/backup/does-not-exist.zip", token, nil))
	if rr.Code != http.StatusNotFound {
		t.Fatalf("download missing backup: %d", rr.Code)
	}

	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodPost, "/api/v1/system/backup/"+created.ID+"/restore", token, nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("restore backup: %d %s", rr.Code, rr.Body.String())
	}

	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodDelete, "/api/v1/system/backup/"+created.ID, token, nil))
	if rr.Code != http.StatusNoContent {
		t.Fatalf("delete backup: %d %s", rr.Code, rr.Body.String())
	}

	// System logs & changelog
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodGet, "/api/v1/system/logs?limit=10", token, nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("system logs: %d", rr.Code)
	}
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodGet, "/api/v1/system/changelog", token, nil))
	if rr.Code != http.StatusOK && rr.Code != http.StatusBadGateway {
		t.Fatalf("changelog: %d", rr.Code)
	}
}

func TestLibraryImportScanPageImportAndRescan(t *testing.T) {
	srv, _, mux := newTestStack(t)
	token := login(t, mux)

	rootDir := t.TempDir()
	movieFolder := filepath.Join(rootDir, "Arrival (2016)")
	if err := os.MkdirAll(movieFolder, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(movieFolder, "Arrival.2016.1080p.mkv"), []byte("video"), 0o644); err != nil {
		t.Fatal(err)
	}
	rf, err := srv.store.CreateRootFolder(domain.RootFolder{Path: rootDir, MediaType: "movies"})
	if err != nil {
		t.Fatal(err)
	}

	// Scan validation errors
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodPost, "/api/v1/libraryimport/scan", token, []byte(`{bad`)))
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("scan bad json: %d", rr.Code)
	}
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodPost, "/api/v1/libraryimport/scan", token, []byte(`{"mediaType":"movies"}`)))
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("scan missing path: %d", rr.Code)
	}

	// Scan using rootFolderId
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodPost, "/api/v1/libraryimport/scan", token, []byte(fmt.Sprintf(`{"mediaType":"movies","rootFolderId":%d,"limit":10}`, rf.ID))))
	if rr.Code != http.StatusOK {
		t.Fatalf("scan ok: %d %s", rr.Code, rr.Body.String())
	}
	var scanRes libraryimport.ScanResult
	if err := json.Unmarshal(rr.Body.Bytes(), &scanRes); err != nil || scanRes.ScanID == "" {
		t.Fatalf("decode scan: %v %s", err, rr.Body.String())
	}

	// Scan page: missing session -> 404, valid session -> 200
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodGet, "/api/v1/libraryimport/scan/nonexistent", token, nil))
	if rr.Code != http.StatusNotFound {
		t.Fatalf("scan page missing: %d", rr.Code)
	}
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodGet, "/api/v1/libraryimport/scan/"+scanRes.ScanID+"?offset=0&limit=5", token, nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("scan page ok: %d %s", rr.Code, rr.Body.String())
	}

	// Import: bad json -> 400, valid import -> 200
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodPost, "/api/v1/libraryimport", token, []byte(`{bad`)))
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("import bad json: %d", rr.Code)
	}
	importBody, _ := json.Marshal(map[string]any{
		"mediaType":        "movies",
		"rootFolderPath":   rootDir,
		"qualityProfileId": 1,
		"scanId":           scanRes.ScanID,
		"items": []libraryimport.ImportItem{{
			Path: movieFolder,
		}},
	})
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodPost, "/api/v1/libraryimport", token, importBody))
	if rr.Code != http.StatusOK {
		t.Fatalf("import ok: %d %s", rr.Code, rr.Body.String())
	}

	// Rescan
	rr = httptest.NewRecorder()
	mux.ServeHTTP(rr, authed(http.MethodPost, "/api/v1/libraryimport/rescan", token, []byte(`{"mediaType":"movies","id":1}`)))
	if rr.Code != http.StatusOK {
		t.Fatalf("rescan: %d", rr.Code)
	}
}
