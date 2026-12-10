package db

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/replacearr/replacearr/internal/domain"
	"github.com/replacearr/replacearr/internal/mediainfo"
)

func wantErr(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("expected error")
	}
}

func TestOpenRejectsUnusablePath(t *testing.T) {
	if _, err := Open(t.TempDir()); err == nil {
		t.Fatal("expected migrate failure when path is a directory")
	}
	if _, err := Open(filepath.Join(t.TempDir(), "missing", "cov.db")); err == nil {
		t.Fatal("expected migrate failure when parent directory is missing")
	}
}

func TestParseAndClassifyHelpers(t *testing.T) {
	if !parseSQLTime("").IsZero() {
		t.Fatal("empty time")
	}
	if !parseSQLTime("not-a-time").IsZero() {
		t.Fatal("unparsed time")
	}
	if parseSQLTime("2020-01-02T03:04:05Z").IsZero() {
		t.Fatal("rfc3339")
	}
	if parseSQLTime("2020-01-02T03:04:05.123456789Z").IsZero() {
		t.Fatal("rfc3339nano")
	}
	if parseSQLTime("2020-01-02 03:04:05").IsZero() {
		t.Fatal("sqlite time")
	}

	if !containsInt64([]int64{1, 2, 3}, 2) || containsInt64(nil, 2) || containsInt64([]int64{1}, 9) {
		t.Fatal("containsInt64")
	}
	if isVideoExt(".txt") || !isVideoExt(".mkv") || !isVideoExt(".mp4") {
		t.Fatal("isVideoExt")
	}
	for _, tc := range []struct{ ext, want string }{
		{".srt", "subtitle"}, {".ass", "subtitle"}, {".jpg", "image"}, {".png", "image"},
		{".nfo", "nfo"}, {".txt", "nfo"}, {".xml", "nfo"}, {".bin", "other"},
	} {
		if got := classifyExtraFile(tc.ext); got != tc.want {
			t.Fatalf("classify %s = %s", tc.ext, got)
		}
	}
	for _, in := range []string{"movie", "movies", "series", "tv", "music", "ebook", "audiobook", "book", "books", " other "} {
		if normalizeBlockMedia(in) == "" && in != "" {
			t.Fatalf("normalize %q", in)
		}
	}
	if normalizeBlockMedia("movie") != "movies" || normalizeBlockMedia("TV") != "tv" || normalizeBlockMedia("Books") != "books" {
		t.Fatal("normalize mapping")
	}

	if _, err := stripStoredAPIKey([]byte(`{"ui":{}}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := stripStoredAPIKey([]byte(`not-json`)); err == nil {
		t.Fatal("expected unmarshal error")
	}
	if _, err := stripStoredAPIKey([]byte(`{"security":"nope"}`)); err == nil {
		t.Fatal("expected security unmarshal error")
	}
}

func TestMediaFileEdges(t *testing.T) {
	s := openTestStore(t)
	dir := t.TempDir()
	video := filepath.Join(dir, "Film.2020.1080p.mkv")
	if err := os.WriteFile(video, []byte("video"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"note.nfo", "cover.jpg", "sub.ass", "extra.mp4", "other.bin", "read.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "subdir"), 0o755); err != nil {
		t.Fatal(err)
	}

	mv, err := s.CreateMovie(domain.Movie{
		Title: "Film", Year: 2020, Path: dir, RootFolderPath: dir, Monitored: true,
		Collection:      &domain.MovieCollection{Name: "Film Series"},
		AlternateTitles: []domain.MovieAlternateTitle{{Title: "The Film"}},
		Genres:          []string{"Drama"},
		Tags:            []int64{1},
		Images:          []domain.MediaImage{{CoverType: "poster", URL: "/p"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	mf, err := s.UpsertMovieFile(mv.ID, video, "Film.2020.1080p", "GRP", 10)
	if err != nil {
		t.Fatal(err)
	}

	s.EnsureMovieFileMediaInfo(nil)
	s.EnsureMovieFileMediaInfo(&domain.MovieFile{})
	s.EnsureMovieFileMediaInfo(&domain.MovieFile{Path: filepath.Join(dir, "Loose.720p.mkv")})

	files, err := s.ListMovieFiles(0)
	if err != nil || len(files) != 1 {
		t.Fatalf("list movie files: %v len=%d", err, len(files))
	}
	byMovie, err := s.GetMovieFileByMovieID(mv.ID)
	if err != nil || byMovie.ID != mf.ID {
		t.Fatalf("by movie: %v %+v", err, byMovie)
	}
	if _, err := s.GetMovieFileByMovieID(0); err == nil {
		t.Fatal("expected missing movie file")
	}
	if _, err := s.GetMovieFileByID(0); err == nil {
		t.Fatal("expected missing movie file id")
	}

	if _, err := s.DB().Exec(`UPDATE movie_files SET quality='Unknown', resolution=0, video_codec='x264', languages='eng' WHERE id=?`, mf.ID); err != nil {
		t.Fatal(err)
	}
	partial, err := s.GetMovieFileByID(mf.ID)
	if err != nil {
		t.Fatal(err)
	}
	s.EnsureMovieFileMediaInfo(partial)

	if _, err := s.DB().Exec(`UPDATE movie_files SET quality='', resolution=0, video_codec='', audio_codec='', languages='' WHERE id=?`, mf.ID); err != nil {
		t.Fatal(err)
	}
	empty, err := s.GetMovieFileByID(mf.ID)
	if err != nil {
		t.Fatal(err)
	}
	s.EnsureMovieFileMediaInfo(empty)
	if err := s.updateMovieFileMediaInfo(mf.ID, mediainfo.Info{
		Quality: "WEBDL-1080p", Resolution: 1080, VideoCodec: "x264", AudioCodec: "aac", Languages: "eng",
	}); err != nil {
		t.Fatal(err)
	}

	ready := &domain.MovieFile{ID: mf.ID, Path: video, Quality: "WEBDL-1080p", Resolution: 1080, VideoCodec: "x264", Languages: "eng"}
	s.EnsureMovieFileMediaInfo(ready)

	updated, err := s.UpdateMovieFile(mf.ID, domain.MovieFileUpdate{Quality: "Bluray-2160p"})
	if err != nil || updated.Resolution == 0 {
		t.Fatalf("resolution from label: %v %+v", err, updated)
	}
	if _, err := s.UpdateMovieFile(0, domain.MovieFileUpdate{}); err == nil {
		t.Fatal("expected missing movie file update")
	}

	extras, err := s.ListMovieExtraFiles(mv.ID)
	if err != nil || len(extras) == 0 {
		t.Fatalf("extras: %v len=%d", err, len(extras))
	}
	renamed, err := s.RenameMovieExtraFile(mv.ID, "note.nfo", "note-renamed.nfo")
	if err != nil || renamed.Type != "nfo" {
		t.Fatalf("rename: %v %+v", err, renamed)
	}
	if _, err := s.RenameMovieExtraFile(mv.ID, "note-renamed.nfo", "note-renamed.nfo"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RenameMovieExtraFile(mv.ID, "note-renamed.nfo", "cover.jpg"); err == nil {
		t.Fatal("expected existing target")
	}
	for _, name := range []string{"", ".", "..", `a\b`, "   "} {
		if _, err := s.RenameMovieExtraFile(mv.ID, "note-renamed.nfo", name); err == nil {
			t.Fatalf("expected invalid name %q", name)
		}
	}
	for _, rel := range []string{"", ".", "..", "../x", "/etc/passwd", "subdir"} {
		if _, err := s.ResolveMovieExtraPath(mv.ID, rel); err == nil {
			t.Fatalf("expected invalid rel %q", rel)
		}
	}
	if _, err := s.ResolveMovieExtraPath(0, "note-renamed.nfo"); err == nil {
		t.Fatal("expected missing movie")
	}
	if _, err := s.extraFileInfo(filepath.Join(dir, "missing.nfo")); err == nil {
		t.Fatal("expected missing extra stat")
	}
	if _, err := s.DB().Exec(`UPDATE movies SET path='' WHERE id=?`, mv.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ResolveMovieExtraPath(mv.ID, "cover.jpg"); err == nil {
		t.Fatal("expected movie without folder")
	}
	if _, err := s.DB().Exec(`UPDATE movies SET path=? WHERE id=?`, dir, mv.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteMovieExtraFile(mv.ID, "nope.nfo", ""); err == nil {
		t.Fatal("expected missing extra")
	}
	binBlocker := filepath.Join(dir, "bin-blocker")
	if err := os.WriteFile(binBlocker, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteMovieExtraFile(mv.ID, "cover.jpg", binBlocker); err == nil {
		t.Fatal("expected recycle bin error")
	}

	if _, err := s.ListMovieExtraFiles(0); err == nil {
		t.Fatal("expected missing movie extras")
	}
	if _, err := s.DB().Exec(`UPDATE movies SET path='' WHERE id=?`, mv.ID); err != nil {
		t.Fatal(err)
	}
	if extras, err := s.ListMovieExtraFiles(mv.ID); err != nil || len(extras) != 0 {
		t.Fatalf("empty folder extras: %v %+v", err, extras)
	}
	missingDir := filepath.Join(dir, "gone")
	if _, err := s.DB().Exec(`UPDATE movies SET path=? WHERE id=?`, missingDir, mv.ID); err != nil {
		t.Fatal(err)
	}
	if extras, err := s.ListMovieExtraFiles(mv.ID); err != nil || len(extras) != 0 {
		t.Fatalf("missing dir extras: %v %+v", err, extras)
	}
	fileAsDir := filepath.Join(dir, "not-a-dir")
	if err := os.WriteFile(fileAsDir, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`UPDATE movies SET path=? WHERE id=?`, fileAsDir, mv.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ListMovieExtraFiles(mv.ID); err == nil {
		t.Fatal("expected readdir error")
	}

	if _, err := s.DB().Exec(`UPDATE movie_files SET path='' WHERE id=?`, mf.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteMovieFile(mf.ID, true, ""); err != nil {
		t.Fatal(err)
	}
	mf, err = s.UpsertMovieFile(mv.ID, video, "Film.2020.1080p", "GRP", 10)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteMovie(mv.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteMovieFile(mf.ID, true, ""); err == nil {
		t.Fatal("expected missing movie on disk delete")
	}

	sr, err := s.CreateSeries(domain.Series{Title: "Show", Path: dir, RootFolderPath: dir, TvdbID: 77, Monitored: true, Tags: []int64{1}})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ReplaceEpisodesForSeries(sr.ID, []domain.Episode{{
		SeasonNumber: 1, EpisodeNumber: 1, Title: "Pilot", AirDate: "2020-01-02", Monitored: true, TvdbID: 100,
	}}); err != nil {
		t.Fatal(err)
	}
	eps, err := s.ListEpisodes(0)
	if err != nil || len(eps) == 0 {
		t.Fatalf("episodes: %v", err)
	}
	epVideo := filepath.Join(dir, "Show.S01E01.mkv")
	if err := os.WriteFile(epVideo, []byte("ep"), 0o644); err != nil {
		t.Fatal(err)
	}
	ef, err := s.UpsertEpisodeFile(sr.ID, eps[0].ID, epVideo, "Show.S01E01.1080p", "GRP", 4)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := s.GetEpisodeFileByEpisodeID(eps[0].ID); err != nil || got.ID != ef.ID {
		t.Fatalf("episode file: %v", err)
	}
	if _, err := s.GetEpisodeFileByEpisodeID(0); err == nil {
		t.Fatal("expected missing episode file")
	}
	if _, err := s.GetEpisodeFileByID(0); err == nil {
		t.Fatal("expected missing episode file id")
	}
	listed, err := s.ListEpisodeFiles(sr.ID)
	if err != nil || len(listed) != 1 {
		t.Fatalf("episode files: %v len=%d", err, len(listed))
	}
	if _, err := s.ListEpisodeFiles(0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`UPDATE episode_files SET path='' WHERE id=?`, ef.ID); err != nil {
		t.Fatal(err)
	}
	paths, err := s.ListEpisodeFilePaths(sr.ID)
	if err != nil || len(paths) != 0 {
		t.Fatalf("empty episode path: %v %+v", err, paths)
	}
	if _, err := s.DB().Exec(`UPDATE episode_files SET size='bad' WHERE id=?`, ef.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ListEpisodeFiles(sr.ID); err == nil {
		t.Fatal("expected episode scan error")
	}

	mv2, err := s.CreateMovie(domain.Movie{Title: "Other", Year: 2021, Path: dir, RootFolderPath: dir})
	if err != nil {
		t.Fatal(err)
	}
	mf2, err := s.UpsertMovieFile(mv2.ID, video, "Other.720p", "", 3)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`UPDATE movie_files SET path='' WHERE id=?`, mf2.ID); err != nil {
		t.Fatal(err)
	}
	if paths, err := s.ListMovieFilePaths(mv2.ID); err != nil || len(paths) != 0 {
		t.Fatalf("empty movie path: %v %+v", err, paths)
	}
	if _, err := s.DB().Exec(`UPDATE movie_files SET size='bad' WHERE id=?`, mf2.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ListMovieFiles(mv2.ID); err == nil {
		t.Fatal("expected movie scan error")
	}
}

func TestSettingsEdges(t *testing.T) {
	s := openTestStore(t)
	if _, found, err := s.PeekLegacyCompatModules(); err != nil || found {
		t.Fatalf("peek empty: found=%v err=%v", found, err)
	}
	cfg, err := s.GetAppConfig()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveAppConfig(cfg); err != nil {
		t.Fatal(err)
	}
	if _, found, err := s.PeekLegacyCompatModules(); err != nil || found {
		t.Fatalf("peek without key: found=%v err=%v", found, err)
	}

	cases := []string{
		`{"compatModules":{"sonarr":true,"radarr":false,"prowlarr":true}}`,
		`{"compatModules":null}`,
		`{"host":{}}`,
		`not-json`,
		`{"compatModules":"bad"}`,
	}
	for _, raw := range cases {
		if _, err := s.DB().Exec(`UPDATE app_config SET value_json=? WHERE key='app'`, raw); err != nil {
			t.Fatal(err)
		}
		_, _, _ = s.PeekLegacyCompatModules()
		_, _ = s.GetAppConfig()
	}

	if _, err := s.GetQualityProfileByID(0); err == nil {
		t.Fatal("expected missing profile")
	}
	if _, err := s.UpdateQualityProfile(domain.QualityProfile{}); err == nil {
		t.Fatal("expected id required")
	}
	if _, err := s.UpdateQualityProfile(domain.QualityProfile{ID: 1}); err == nil {
		t.Fatal("expected name required")
	}
	if _, err := s.UpdateQualityProfile(domain.QualityProfile{ID: 99999, Name: "missing"}); err == nil {
		t.Fatal("expected missing profile update")
	}
	qp, err := s.CreateQualityProfile(domain.QualityProfile{Name: "Movie Use"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateMovie(domain.Movie{Title: "Uses QP", QualityProfileID: qp.ID}); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteQualityProfile(qp.ID); err == nil {
		t.Fatal("expected profile in use by movie")
	}
	blank, err := s.CreateQualityProfile(domain.QualityProfile{Items: nil})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`UPDATE quality_profiles SET items_json='null', media_type='' WHERE id=?`, blank.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ListQualityProfiles(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetQualityProfileByID(blank.ID); err != nil {
		t.Fatal(err)
	}

	if _, err := s.UpdateDownloadClient(domain.DownloadClient{}); err == nil {
		t.Fatal("expected client name")
	}
	if _, err := s.UpdateDownloadClient(domain.DownloadClient{Name: "x", BaseURL: "ftp://nope"}); err == nil {
		t.Fatal("expected bad base url")
	}
	if _, err := s.UpdateDownloadClient(domain.DownloadClient{ID: 99999, Name: "missing"}); err == nil {
		t.Fatal("expected missing client")
	}
	if _, err := s.CreateDownloadClient(domain.DownloadClient{Name: "bad", BaseURL: "ftp://nope"}); err == nil {
		t.Fatal("expected bad create url")
	}
	dc, err := s.CreateDownloadClient(domain.DownloadClient{
		Name: "sab", Implementation: "SABnzbd", BaseURL: "https://news.example:8080/sab", Enable: true, Tags: []int64{1},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`UPDATE download_clients SET base_url='', host='', port=0, use_ssl=1, fields_json='null', tags_json='null' WHERE id=?`, dc.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetDownloadClientByID(dc.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ListDownloadClients(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetDownloadClientByID(0); err == nil {
		t.Fatal("expected missing client")
	}
	if err := s.DeleteDownloadClient(dc.ID); err != nil {
		t.Fatal(err)
	}

	if _, _, accessible := s.RefreshRootFolderUsage(filepath.Join(t.TempDir(), "missing-root")); accessible {
		t.Fatal("expected inaccessible root")
	}

	role, err := s.GetRoleByName("admin")
	if err != nil {
		t.Fatal(err)
	}
	user, err := s.CreateUser("edge", "edge@example.com", "hash", role.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateAPIKey("k", "hash-edge", "pre", "raw", user.ID, "", nil); err != nil {
		t.Fatal(err)
	}
	if err := s.ReplaceAPIKeySecret(0, "h", "p", "r"); err == nil {
		t.Fatal("expected missing api key")
	}
	if _, err := s.GetAPIKeyByName("missing"); err == nil {
		t.Fatal("expected missing api key name")
	}
	if _, err := s.DB().Exec(`UPDATE api_keys SET permissions_json='null', last_used_at=CURRENT_TIMESTAMP WHERE name='k'`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetAPIKeyByName("k"); err != nil {
		t.Fatal(err)
	}

	tag, err := s.CreateTag("edge-tag")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.TagDetails(0); err == nil {
		t.Fatal("expected missing tag")
	}
	if _, err := s.CreateSeries(domain.Series{Title: "Tagged", Tags: []int64{tag.ID, 99}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateMovie(domain.Movie{Title: "Tagged Movie", Tags: []int64{tag.ID}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateIndexer(domain.Indexer{Name: "Tagged", Tags: []int64{tag.ID}, Fields: []domain.ConfigField{{Name: "apikey", Value: "x"}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateDownloadClient(domain.DownloadClient{Name: "TaggedDC", Tags: []int64{tag.ID}}); err != nil {
		t.Fatal(err)
	}
	cfg, err = s.GetAppConfig()
	if err != nil {
		t.Fatal(err)
	}
	cfg.DelayProfiles = []domain.DelayProfile{{ID: 4, Tags: []int64{tag.ID}}, {ID: 5, Tags: []int64{999}}}
	cfg.ReleaseProfiles = []domain.ReleaseProfile{{ID: 4, Tags: []int64{tag.ID}}}
	cfg.Notifications = []domain.NotificationConfig{{ID: 4, Name: "n", Tags: []int64{tag.ID}}}
	cfg.ImportLists = []domain.ImportListConfig{{ID: 4, Name: "l", Tags: []int64{tag.ID}}}
	if _, err := s.SaveAppConfig(cfg); err != nil {
		t.Fatal(err)
	}
	details, err := s.TagDetails(tag.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(details.SeriesIDs) == 0 || len(details.MovieIDs) == 0 || len(details.IndexerIDs) == 0 || len(details.DownloadClientIDs) == 0 {
		t.Fatalf("tag details: %+v", details)
	}
	if len(details.DelayProfileIDs) == 0 || len(details.ReleaseProfileIDs) == 0 || len(details.NotificationIDs) == 0 || len(details.ImportListIDs) == 0 {
		t.Fatalf("config tag details: %+v", details)
	}
}

func TestLibraryAndIndexerEdges(t *testing.T) {
	s := openTestStore(t)
	tvRoot := t.TempDir()
	movieRoot := t.TempDir()
	if _, err := s.CreateRootFolder(domain.RootFolder{Path: tvRoot}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateRootFolder(domain.RootFolder{Path: movieRoot, MediaType: "movie", FreeSpace: 10, TotalSpace: 20}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateRootFolder(domain.RootFolder{Path: tvRoot}); err == nil {
		t.Fatal("expected duplicate root")
	}
	if _, err := s.ListRootFolders("movie"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ListRootFolders(""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ListRootFolders("all"); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := s.RefreshRootFolderUsage(filepath.Join(t.TempDir(), "nope")); ok {
		t.Fatal("expected inaccessible")
	}

	if _, err := s.CreateSeries(domain.Series{}); err == nil {
		t.Fatal("expected series title")
	}
	sr, err := s.CreateSeries(domain.Series{Title: "Picked Root", TvdbID: 55})
	if err != nil || sr.RootFolderPath == "" {
		t.Fatalf("root pick: %v %+v", err, sr)
	}
	if _, err := s.GetSeriesByID(0); err == nil {
		t.Fatal("expected missing series")
	}
	if _, err := s.GetSeriesByTvdbID(0); err == nil {
		t.Fatal("expected non-positive tvdb")
	}
	if _, err := s.GetSeriesByTvdbID(999999); err == nil {
		t.Fatal("expected missing tvdb")
	}
	s.enrichSeriesStatistics(nil)
	if _, err := s.ListSeriesBasic(); err != nil {
		t.Fatal(err)
	}

	if err := s.ReplaceEpisodesForSeries(0, nil); err == nil {
		t.Fatal("expected series id")
	}
	if err := s.ReplaceEpisodesForSeries(sr.ID, []domain.Episode{
		{TvdbID: 7, SeasonNumber: 1, EpisodeNumber: 1, Title: "A", AirDate: "2020-05-01", Monitored: true},
		{SeasonNumber: 1, EpisodeNumber: 2, Title: "B", AirDate: "bad", Monitored: false},
	}); err != nil {
		t.Fatal(err)
	}
	eps, err := s.ListEpisodes(sr.ID)
	if err != nil || len(eps) < 2 {
		t.Fatalf("eps: %v", err)
	}
	if err := s.MarkEpisodeHasFile(eps[0].ID, true); err != nil {
		t.Fatal(err)
	}
	epPath := filepath.Join(tvRoot, "ep.mkv")
	if err := os.WriteFile(epPath, []byte("ep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpsertEpisodeFile(sr.ID, eps[1].ID, epPath, "Show.S01E02", "", 8); err != nil {
		t.Fatal(err)
	}
	if err := s.MarkEpisodeHasFile(eps[1].ID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ListSeries(); err != nil {
		t.Fatal(err)
	}
	if err := s.ReplaceEpisodesForSeries(sr.ID, []domain.Episode{
		{TvdbID: 7, SeasonNumber: 1, EpisodeNumber: 1, Title: "A2", Monitored: false},
		{SeasonNumber: 1, EpisodeNumber: 2, Title: "B2"},
		{SeasonNumber: 2, EpisodeNumber: 1, Title: "C", AbsoluteEpisodeNum: 3},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetEpisodeByID(0); err == nil {
		t.Fatal("expected missing episode")
	}
	if _, err := s.DB().Exec(`UPDATE episodes SET season_number='bad'`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ListEpisodes(sr.ID); err == nil {
		t.Fatal("expected episode scan error")
	}

	if _, err := s.CreateMovie(domain.Movie{}); err == nil {
		t.Fatal("expected movie title")
	}
	mv, err := s.CreateMovie(domain.Movie{
		Title: "Picked", TmdbID: 4242,
		Collection: &domain.MovieCollection{TmdbID: 9, Name: "Col"},
		Credits:    domain.MovieCredits{},
		Ratings:    domain.MovieRatings{Tmdb: &domain.RatingValue{Value: 8}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ListMovies(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetMovieByTmdbID(0); err == nil {
		t.Fatal("expected non-positive tmdb")
	}
	if _, err := s.GetMovieByTmdbID(1); err == nil {
		t.Fatal("expected missing tmdb")
	}
	if _, err := s.GetMovieByID(0); err == nil {
		t.Fatal("expected missing movie")
	}
	if _, err := s.DB().Exec(`UPDATE movies SET collection_json='null' WHERE id=?`, mv.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetMovieByID(mv.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`UPDATE movies SET year='bad' WHERE id=?`, mv.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ListMovies(); err == nil {
		t.Fatal("expected movie scan error")
	}

	if _, err := s.CreateIndexer(domain.Indexer{}); err == nil {
		t.Fatal("expected indexer name")
	}
	idx, err := s.CreateIndexer(domain.Indexer{Name: "Bare"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ListIndexers(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetIndexerByID(0); err == nil {
		t.Fatal("expected missing indexer")
	}
	savedID := idx.ID
	idx.ID = 0
	if _, err := s.UpdateIndexer(*idx); err == nil {
		t.Fatal("expected missing indexer update")
	}
	if _, err := s.DB().Exec(`UPDATE indexers SET categories_json='null', fields_json='null', tags_json='null' WHERE id=?`, savedID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ListIndexers(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`UPDATE indexers SET priority='bad' WHERE id=?`, savedID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ListIndexers(); err == nil {
		t.Fatal("expected indexer scan error")
	}

	emptyProxy, err := s.CreateIndexerProxy(domain.IndexerProxy{RequestTimeout: 500, SessionTTLMinutes: -3})
	if err != nil || emptyProxy.RequestTimeout != 180 || emptyProxy.Name == "" {
		t.Fatalf("proxy defaults: %v %+v", err, emptyProxy)
	}
	if _, err := s.CreateIndexerProxy(domain.IndexerProxy{
		Name: "typed",
		Fields: []domain.ConfigField{
			{Name: "host", Value: "http://flare.local:8191/"},
			{Name: "requestTimeout", Value: 45},
			{Name: "sessionTtlMinutes", Value: 12},
			{Name: "disableMedia", Value: true},
			{Name: "requestTimeout", Value: float64(20)},
			{Name: "session_ttl_minutes", Value: float64(5)},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetIndexerProxyByID(0); err == nil {
		t.Fatal("expected missing proxy")
	}
	if _, err := s.UpdateIndexerProxy(domain.IndexerProxy{ID: 99999}); err == nil {
		t.Fatal("expected missing proxy update")
	}
	if _, err := s.DB().Exec(`UPDATE indexer_proxies SET request_timeout='bad' WHERE id=?`, emptyProxy.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ListIndexerProxies(); err == nil {
		t.Fatal("expected proxy scan error")
	}

	season := 2
	if _, err := s.AddSeriesAlias(0, "", nil); err == nil {
		t.Fatal("expected alias validation")
	}
	if _, err := s.AddSeriesAlias(sr.ID, "Alt", &season); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddSeriesAlias(sr.ID, "Alt Two", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ListSeriesAliases(sr.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.ReplaceSeriesAliases(0, nil); err == nil {
		t.Fatal("expected series id")
	}
	if err := s.ReplaceSeriesAliases(sr.ID, []domain.SeriesAlias{{Title: "  "}, {Title: "Kept", SeasonNumber: &season}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`UPDATE series_aliases SET season_number='bad'`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ListSeriesAliases(sr.ID); err == nil {
		t.Fatal("expected alias scan error")
	}

	if _, err := s.DB().Exec(`UPDATE series SET year='bad' WHERE id=?`, sr.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ListSeriesBasic(); err == nil {
		t.Fatal("expected series scan error")
	}
}

func TestQueueHistoryUsersAndMusicEdges(t *testing.T) {
	s := openTestStore(t)
	role, err := s.GetRoleByName("viewer")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateRole("viewer", "dup", nil); err == nil {
		t.Fatal("expected duplicate role")
	}
	if _, err := s.GetRoleByID(0); err == nil {
		t.Fatal("expected missing role")
	}
	if _, err := s.GetRoleByName("missing"); err == nil {
		t.Fatal("expected missing role name")
	}
	if _, err := s.UpdateRole(0, "x", nil); err == nil {
		t.Fatal("expected missing role update")
	}
	user, err := s.CreateUser("cov", "cov@example.com", "hash", role.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateUser("cov", "other@example.com", "hash", role.ID); err == nil {
		t.Fatal("expected duplicate user")
	}
	if _, err := s.UpdateUser(user.ID, "new@example.com", role.ID, true, "new-hash"); err != nil {
		t.Fatal(err)
	}
	s.TouchUserLogin(user.ID)
	if _, err := s.GetUserByID(user.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetUserByID(0); err == nil {
		t.Fatal("expected missing user")
	}
	if _, err := s.GetUserByUsername("missing"); err == nil {
		t.Fatal("expected missing username")
	}
	if _, err := s.UpdateUser(0, "a@b.c", role.ID, true, ""); err == nil {
		t.Fatal("expected missing user update")
	}
	if _, err := s.CreateAPIKey("dup", "same-hash", "p", "r", user.ID, "all", []string{"tv:read"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateAPIKey("dup2", "same-hash", "p", "r", user.ID, "all", nil); err == nil {
		t.Fatal("expected duplicate api key hash")
	}
	if _, _, err := s.GetAPIKeyByHash("missing"); err == nil {
		t.Fatal("expected missing key hash")
	}
	tag, err := s.CreateTag("dup-label")
	if err != nil {
		t.Fatal(err)
	}
	again, err := s.CreateTag("dup-label")
	if err != nil || again.ID != tag.ID {
		t.Fatalf("duplicate tag: %v %+v", err, again)
	}

	q, err := s.CreateQueueItem(domain.QueueItem{MediaType: "music", Title: "Track", Size: 100, ArtistID: 1, AlbumID: 2})
	if err != nil || q.Sizeleft != 100 {
		t.Fatalf("queue sizeleft: %v %+v", err, q)
	}
	q.EstimatedCompletion = time.Now().UTC().Add(time.Hour)
	q.Status = "downloading"
	if err := s.UpdateQueueItem(*q); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ListQueueItems(""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ListQueueItems("all"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetQueueItem(0); err == nil {
		t.Fatal("expected missing queue")
	}
	if _, err := s.DB().Exec(`UPDATE queue_items SET size='bad' WHERE id=?`, q.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ListQueueItems("music"); err == nil {
		t.Fatal("expected queue scan error")
	}

	if err := s.CreateHistory(domain.HistoryRecord{
		MediaType: "movie", EventType: "grabbed", SourceTitle: "T",
		Quality: map[string]any{"name": "HDTV"}, Data: map[string]any{"idx": "1"},
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.ListHistoryPage("all", "", 0, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ListHistory(""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`UPDATE history_records SET series_id='bad'`); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.ListHistoryPage("movie", "grabbed", 1, 10); err == nil {
		t.Fatal("expected history scan error")
	}

	if _, _, err := s.GetPluginConfig("missing"); err == nil {
		t.Fatal("expected missing plugin")
	}
	if s.HasPluginConfig("missing") {
		t.Fatal("expected no plugin config")
	}
	if err := s.SavePluginConfig("p", false, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.DeletePluginConfig("missing"); err != nil {
		t.Fatal(err)
	}

	if _, err := s.CreateArtist(domain.Artist{}); err == nil {
		t.Fatal("expected artist title")
	}
	if _, err := s.GetArtistByForeignID("  "); err == nil {
		t.Fatal("expected empty foreign artist")
	}
	if _, err := s.GetArtistByForeignID("missing"); err == nil {
		t.Fatal("expected missing artist")
	}
	if _, err := s.GetArtistByID(0); err == nil {
		t.Fatal("expected missing artist id")
	}
	musicRoot := t.TempDir()
	if _, err := s.CreateRootFolder(domain.RootFolder{Path: musicRoot, MediaType: "music"}); err != nil {
		t.Fatal(err)
	}
	artist, err := s.CreateArtist(domain.Artist{Title: "Picked Artist", ForeignArtistID: "mb-1"})
	if err != nil || artist.RootFolderPath == "" {
		t.Fatalf("artist root: %v %+v", err, artist)
	}
	if _, err := s.CreateArtist(domain.Artist{Title: "Dup", ForeignArtistID: "mb-1"}); err == nil {
		t.Fatal("expected duplicate artist")
	}
	bare, err := s.CreateArtist(domain.Artist{Title: "Bare Artist"})
	if err != nil || bare.RootFolderPath == "" {
		t.Fatalf("bare artist: %v %+v", err, bare)
	}
	if _, err := s.CreateAlbum(domain.Album{}); err == nil {
		t.Fatal("expected album artist")
	}
	if _, err := s.CreateAlbum(domain.Album{ArtistID: artist.ID}); err == nil {
		t.Fatal("expected album title")
	}
	album, err := s.CreateAlbum(domain.Album{ArtistID: artist.ID, Title: "First", ForeignAlbumID: "rg-1", HasFile: true, Monitored: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateAlbum(domain.Album{}); err == nil {
		t.Fatal("expected album id")
	}
	album.Images = nil
	album.Genres = nil
	album.AlbumType = ""
	if _, err := s.UpdateAlbum(*album); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateAlbum(domain.Album{ID: 99999, Title: "missing"}); err == nil {
		t.Fatal("expected missing album")
	}
	if _, err := s.GetAlbumByID(0); err == nil {
		t.Fatal("expected missing album id")
	}
	if err := s.ReplaceArtistDiscography(artist.ID, []domain.AlbumWithTracks{{
		Album: domain.Album{Title: "First", ForeignAlbumID: "rg-1", Monitored: true},
		Tracks: []domain.Track{
			{Title: "T1", TrackNumber: 1, Explicit: true},
			{Title: "T2", TrackNumber: 2, AbsoluteTrackNumber: 5, MediumNumber: 2, Monitored: true},
		},
	}}); err != nil {
		t.Fatal(err)
	}
	if albums, err := s.ListAlbums(0); err != nil || len(albums) == 0 {
		t.Fatalf("albums: %v", err)
	}
	if tracks, err := s.ListTracks(0, artist.ID); err != nil || len(tracks) == 0 {
		t.Fatalf("tracks: %v %+v", err, tracks)
	}
	if err := s.ReplaceArtistDiscography(artist.ID, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`UPDATE albums SET year='bad'`); err != nil {
		t.Fatal(err)
	}
	// albums were deleted by the empty replace; insert a bad row via create after restoring a clean album.
	if _, err := s.CreateAlbum(domain.Album{ArtistID: artist.ID, Title: "BadScan"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`UPDATE albums SET year='bad'`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ListAlbums(artist.ID); err == nil {
		t.Fatal("expected album scan error")
	}

	if _, err := s.CreateAuthor(domain.Author{}); err == nil {
		t.Fatal("expected author title")
	}
	if _, err := s.GetAuthorByForeignID(""); err == nil {
		t.Fatal("expected empty foreign author")
	}
	if _, err := s.GetAuthorByID(0); err == nil {
		t.Fatal("expected missing author")
	}
	bookRoot := t.TempDir()
	if _, err := s.CreateRootFolder(domain.RootFolder{Path: bookRoot, MediaType: "ebook"}); err != nil {
		t.Fatal(err)
	}
	author, err := s.CreateAuthor(domain.Author{Title: "Picked Author", ForeignAuthorID: "ol-1"})
	if err != nil || author.RootFolderPath == "" {
		t.Fatal(err)
	}
	if _, err := s.CreateAuthor(domain.Author{Title: "Dup Author", ForeignAuthorID: "ol-1"}); err == nil {
		t.Fatal("expected duplicate author")
	}
	bareAuthor, err := s.CreateAuthor(domain.Author{Title: "Bare Author"})
	if err != nil {
		t.Fatal(err)
	}
	_ = bareAuthor
	if _, err := s.GetBookByForeignID(" "); err == nil {
		t.Fatal("expected empty foreign book")
	}
	if _, err := s.GetBookByID(0); err == nil {
		t.Fatal("expected missing book")
	}
	if _, err := s.CreateBook(domain.Book{}); err == nil {
		t.Fatal("expected book author")
	}
	if _, err := s.CreateBook(domain.Book{AuthorID: author.ID}); err == nil {
		t.Fatal("expected book title")
	}
	book, err := s.CreateBook(domain.Book{AuthorID: author.ID, Title: "Work", ForeignBookID: "olw-1", Monitored: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateBook(domain.Book{AuthorID: author.ID, Title: "Dup", ForeignBookID: "olw-1"}); err == nil {
		t.Fatal("expected duplicate book")
	}
	if _, err := s.UpdateBook(domain.Book{}); err == nil {
		t.Fatal("expected book id")
	}
	book.Images = nil
	book.Genres = nil
	if _, err := s.UpdateBook(*book); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateBook(domain.Book{ID: 99999, Title: "missing"}); err == nil {
		t.Fatal("expected missing book update")
	}
	if _, err := s.ListBooks(0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateEdition(domain.Edition{}); err == nil {
		t.Fatal("expected edition book")
	}
	ed, err := s.CreateEdition(domain.Edition{BookID: book.ID, AuthorID: author.ID, Title: "Ed", Path: ""})
	if err != nil || ed.Format != "ebook" {
		t.Fatalf("edition defaults: %v %+v", err, ed)
	}
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateEdition(domain.Edition{
		BookID: book.ID, AuthorID: author.ID, Title: "Audio", Format: "audiobook",
		Path: outside, RootFolderPath: bookRoot,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ListEditions(0, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ListEditions(book.ID, "ebook"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetEditionByID(0); err == nil {
		t.Fatal("expected missing edition")
	}
	if _, err := s.UpdateEdition(domain.Edition{ID: 99999, Title: "missing"}); err == nil {
		t.Fatal("expected missing edition update")
	}
	if err := s.DeleteBookDiskFiles(book.ID, t.TempDir()); err == nil {
		t.Fatal("expected path outside root")
	}
	if _, err := s.DB().Exec(`UPDATE editions SET path=''`); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteBookDiskFiles(book.ID, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`UPDATE books SET page_count='bad'`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ListBooks(0); err == nil {
		t.Fatal("expected book scan error")
	}
}

func TestSessionsBlocklistImportSubtitles(t *testing.T) {
	s := openTestStore(t)
	role, err := s.GetRoleByName("admin")
	if err != nil {
		t.Fatal(err)
	}
	user, err := s.CreateUser("sess", "sess@example.com", "hash", role.ID)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if err := s.CreateAuthSession(nil); err == nil {
		t.Fatal("expected nil session")
	}
	if err := s.CreateAuthSession(&domain.AuthSession{UserID: user.ID}); err == nil {
		t.Fatal("expected empty session id")
	}
	if err := s.CreateAuthSession(&domain.AuthSession{ID: "x", UserID: 0}); err == nil {
		t.Fatal("expected user id")
	}
	sess := &domain.AuthSession{
		ID: "remembered", UserID: user.ID, RememberMe: true,
		ExpiresAt: now.Add(time.Hour), UserAgent: "ua", IPAddress: "10.0.0.1",
	}
	if err := s.CreateAuthSession(sess); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateAuthSession(sess); err == nil {
		t.Fatal("expected duplicate session")
	}
	if _, err := s.GetAuthSession("missing"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("missing session: %v", err)
	}
	if err := s.TouchAuthSession(sess.ID, now, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.RevokeAuthSession("missing", now); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("revoke missing: %v", err)
	}
	if err := s.RevokeAuthSession(sess.ID, now); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetAuthSession(sess.ID)
	if err != nil || got.RevokedAt == nil || !got.RememberMe {
		t.Fatalf("revoked session: %v %+v", err, got)
	}
	if list, err := s.ListAuthSessionsForUser(user.ID); err != nil || len(list) != 0 {
		t.Fatalf("active sessions: %v %+v", err, list)
	}

	hashItem, err := s.CreateBlocklist(domain.BlocklistItem{MediaType: "movie", SourceTitle: "Hashed", TorrentInfoHash: "ABC"})
	if err != nil {
		t.Fatal(err)
	}
	blocked, err := s.IsBlocklisted("movies", "", "abc")
	if err != nil || !blocked {
		t.Fatalf("hash block: %v %v", blocked, err)
	}
	blocked, err = s.IsBlocklisted("music", "", "")
	if err != nil || blocked {
		t.Fatalf("empty block: %v %v", blocked, err)
	}
	if _, err := s.ListBlocklist(""); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteBlocklistBulk(nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`UPDATE blocklist SET created_at='not-a-time' WHERE id=?`, hashItem.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ListBlocklist("movies"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`UPDATE blocklist SET size='bad' WHERE id=?`, hashItem.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ListBlocklist("movie"); err == nil {
		t.Fatal("expected blocklist scan error")
	}

	if _, err := s.AddImportListExclusion(domain.ImportListExclusion{Title: "No IDs"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddImportListExclusion(domain.ImportListExclusion{MediaType: "tv", TvdbID: 12, Title: "TV"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddImportListExclusion(domain.ImportListExclusion{MediaType: "movie", ImdbID: "tt1", Title: "IMDb"}); err != nil {
		t.Fatal(err)
	}
	ok, err := s.IsImportListExcluded("", 0, 0, "tt1")
	if err != nil || !ok {
		t.Fatalf("imdb exclude: %v %v", ok, err)
	}
	ok, err = s.IsImportListExcluded("tv", 0, 12, "")
	if err != nil || !ok {
		t.Fatalf("tvdb exclude: %v %v", ok, err)
	}
	ok, err = s.IsImportListExcluded("movie", 0, 0, "")
	if err != nil || ok {
		t.Fatalf("not excluded: %v %v", ok, err)
	}
	if _, err := s.GetImportListExclusionByTmdb("movie", 0); err == nil {
		t.Fatal("expected missing exclusion")
	}
	if _, err := s.DB().Exec(`UPDATE import_list_exclusions SET tmdb_id=12, created_at='2020-01-02T03:04:05Z' WHERE media_type='tv'`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetImportListExclusionByTmdb("tv", 12); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteMovieDiskFiles(nil, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteMovieDiskFiles(&domain.Movie{}, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteSeriesDiskFiles(nil, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteSeriesDiskFiles(&domain.Series{Path: "  "}, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteArtistDiskFiles(nil, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteArtistDiskFiles(&domain.Artist{}, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`UPDATE import_list_exclusions SET tmdb_id=77, year='bad' WHERE imdb_id='tt1'`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetImportListExclusionByTmdb("movie", 77); err == nil {
		t.Fatal("expected exclusion scan error")
	}

	profiles, err := s.ListSubtitleProfiles()
	if err != nil || len(profiles) == 0 {
		t.Fatal(err)
	}
	profiles[0].Languages = nil
	if _, err := s.UpdateSubtitleProfile(profiles[0]); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetSubtitleProfile(0); err == nil {
		t.Fatal("expected missing subtitle profile")
	}
	tr, err := s.CreateSubtitleTrack(domain.SubtitleTrack{
		MediaType: "tv", EpisodeID: 3, Language: "en", Path: "/tmp/a.srt", Forced: true, HearingImpaired: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ListSubtitleTracksForEpisode(3); err != nil {
		t.Fatal(err)
	}
	ok, err = s.HasSubtitleLanguage("tv", 3, "en")
	if err != nil || !ok {
		t.Fatalf("tv subtitle: %v %v", ok, err)
	}
	ok, err = s.HasSubtitleLanguage("other", 3, "en")
	if err != nil || ok {
		t.Fatalf("other subtitle: %v %v", ok, err)
	}
	if _, err := s.GetSubtitleTrackByID(0); err == nil {
		t.Fatal("expected missing subtitle")
	}
	if _, err := s.DB().Exec(`UPDATE subtitle_profiles SET min_score='bad' WHERE id=?`, profiles[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ListSubtitleProfiles(); err == nil {
		t.Fatal("expected subtitle profile scan error")
	}
	if _, err := s.DB().Exec(`UPDATE subtitle_tracks SET score='bad' WHERE id=?`, tr.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ListSubtitleTracksForEpisode(3); err == nil {
		t.Fatal("expected subtitle track scan error")
	}
}

func TestClosedDatabaseErrors(t *testing.T) {
	s := openTestStore(t)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ListSeries(); err == nil {
		t.Fatal("expected closed database")
	}

	_, _ = s.ListRoles()
	_, _ = s.GetRoleByID(1)
	_, _ = s.GetRoleByName("admin")
	_, _ = s.CreateRole("x", "y", []string{"p"})
	_, _ = s.UpdateRole(1, "y", nil)
	_, _ = s.ListUsers()
	_, _ = s.GetUserByID(1)
	_, _ = s.GetUserByUsername("a")
	_, _ = s.CreateUser("a", "a@b.c", "h", 1)
	_, _ = s.UpdateUser(1, "a@b.c", 1, true, "pw")
	_, _ = s.UpdateUser(1, "a@b.c", 1, false, "")
	s.TouchUserLogin(1)
	_ = s.DeleteUser(1)
	_, _ = s.CreateAPIKey("n", "h", "p", "r", 1, "all", nil)
	_, _ = s.ListAPIKeys()
	_, _, _ = s.GetAPIKeyByHash("h")
	_ = s.DeleteAPIKey(1)
	_, _ = s.ListTags()
	_, _ = s.CreateTag("t")
	_ = s.DeleteTag(1)
	_, _ = s.ListRootFolders("movie")
	_, _ = s.CreateRootFolder(domain.RootFolder{Path: "/data/TV", MediaType: "tv"})
	_ = s.DeleteRootFolder(1)
	_, _, _ = s.RefreshRootFolderUsage(t.TempDir())
	_, _, _ = s.RefreshRootFolderUsage(filepath.Join(t.TempDir(), "missing"))
	_, _ = s.ListQualityProfiles()
	_, _ = s.CreateQualityProfile(domain.QualityProfile{Name: "Q", UpgradeAllowed: true})
	_, _ = s.GetQualityProfileByID(1)
	_, _ = s.UpdateQualityProfile(domain.QualityProfile{ID: 1, Name: "Q"})
	_ = s.DeleteQualityProfile(1)
	_, _ = s.ListSeriesBasic()
	_, _ = s.GetSeriesByID(1)
	_, _ = s.GetSeriesByTvdbID(1)
	_, _ = s.CreateSeries(domain.Series{Title: "S", RootFolderPath: "/data/TV", Path: "/data/TV/S", Seasons: []domain.Season{{SeasonNumber: 1}}})
	_, _ = s.UpdateSeries(domain.Series{ID: 1, Title: "S"})
	_ = s.DeleteSeries(1)
	_, _ = s.GetEpisodeByID(1)
	_, _ = s.ListEpisodes(1)
	_ = s.ReplaceEpisodesForSeries(1, []domain.Episode{{Title: "E"}})
	_ = s.MarkEpisodeHasFile(1, true)
	_ = s.MarkEpisodeHasFileByNumbers(1, 1, 1, true)
	_, _ = s.ListMovies()
	_, _ = s.GetMovieByID(1)
	_, _ = s.GetMovieByTmdbID(1)
	_, _ = s.CreateMovie(domain.Movie{Title: "M", RootFolderPath: "/data/Movies"})
	_, _ = s.UpdateMovie(domain.Movie{ID: 1, Title: "M"})
	_ = s.DeleteMovie(1)
	_ = s.MarkMovieHasFile(1, true)
	_, _ = s.ListIndexers()
	_, _ = s.GetIndexerByID(1)
	_, _ = s.CreateIndexer(domain.Indexer{Name: "I"})
	_, _ = s.UpdateIndexer(domain.Indexer{ID: 1, Name: "I"})
	_ = s.DeleteIndexer(1)
	_, _ = s.ListDownloadClients()
	_, _ = s.GetDownloadClientByID(1)
	_, _ = s.CreateDownloadClient(domain.DownloadClient{Name: "D", BaseURL: "http://localhost:8080"})
	_, _ = s.UpdateDownloadClient(domain.DownloadClient{ID: 1, Name: "D", BaseURL: "http://localhost:8080"})
	_ = s.DeleteDownloadClient(1)
	_, _ = s.ListQueueItems("movie")
	_, _ = s.CreateQueueItem(domain.QueueItem{MediaType: "movie", Title: "Q", Size: 5})
	_, _ = s.GetQueueItem(1)
	_ = s.DeleteQueueItem(1)
	_ = s.UpdateQueueItem(domain.QueueItem{ID: 1, EstimatedCompletion: time.Now()})
	_, _ = s.ListHistory("movie")
	_, _, _ = s.ListHistoryPage("movie", "grabbed", 1, 10)
	_ = s.DeleteHistoryOlderThan(time.Now())
	_ = s.CreateHistory(domain.HistoryRecord{MediaType: "movie", EventType: "grabbed"})
	_, _, _ = s.GetPluginConfig("p")
	_ = s.HasPluginConfig("p")
	_ = s.SavePluginConfig("p", true, map[string]any{"a": 1})
	_ = s.DeletePluginConfig("p")
	_, _ = s.ListIndexerProxies()
	_, _ = s.GetIndexerProxyByID(1)
	_, _ = s.CreateIndexerProxy(domain.IndexerProxy{Name: "F"})
	_, _ = s.UpdateIndexerProxy(domain.IndexerProxy{ID: 1, Name: "F"})
	_ = s.DeleteIndexerProxy(1)
	_, _ = s.ListSeriesAliases(1)
	_, _ = s.AddSeriesAlias(1, "Alias", nil)
	_ = s.ReplaceSeriesAliases(1, []domain.SeriesAlias{{Title: "Alias"}})

	_, _, _ = s.PeekLegacyCompatModules()
	_, _ = s.GetAppConfig()
	_, _ = s.SaveAppConfig(domain.AppConfig{})
	_ = s.ReplaceAPIKeySecret(1, "h", "p", "r")
	_, _ = s.GetAPIKeyByName("n")
	_, _ = s.TagDetails(1)

	_ = s.CreateAuthSession(&domain.AuthSession{ID: "c", UserID: 1, ExpiresAt: time.Now()})
	_, _ = s.GetAuthSession("c")
	_, _ = s.ListAuthSessionsForUser(1)
	_ = s.TouchAuthSession("c", time.Now(), "127.0.0.1")
	_ = s.TouchAuthSession("c", time.Now(), "")
	_ = s.RevokeAuthSession("c", time.Now())
	_, _ = s.RevokeOtherAuthSessions(1, "keep", time.Now())
	_ = s.DeleteExpiredAuthSessions(time.Now())

	_, _ = s.ListArtists()
	_, _ = s.GetArtistByID(1)
	_, _ = s.GetArtistByForeignID("mb")
	_, _ = s.CreateArtist(domain.Artist{Title: "A"})
	_, _ = s.UpdateArtist(domain.Artist{ID: 1, Title: "A"})
	_ = s.DeleteArtist(1)
	_, _ = s.ListAlbums(0)
	_, _ = s.GetAlbumByID(1)
	_, _ = s.CreateAlbum(domain.Album{ArtistID: 1, Title: "Al"})
	_, _ = s.UpdateAlbum(domain.Album{ID: 1, Title: "Al"})
	_ = s.ReplaceArtistDiscography(1, nil)
	_ = s.MarkAlbumHasFile(1, true)
	_, _ = s.ListTracks(1, 1)
	_ = s.MarkTrackHasFile(1, true)
	_ = s.MarkAlbumTracksHasFile(1, true)
	_, _ = s.ListAuthors()
	_, _ = s.GetAuthorByID(1)
	_, _ = s.GetAuthorByForeignID("ol")
	_, _ = s.CreateAuthor(domain.Author{Title: "Au"})
	_, _ = s.UpdateAuthor(domain.Author{ID: 1, Title: "Au"})
	_ = s.DeleteAuthor(1)
	_, _ = s.ListBooks(0)
	_, _ = s.GetBookByID(1)
	_, _ = s.GetBookByForeignID("w")
	_, _ = s.CreateBook(domain.Book{AuthorID: 1, Title: "B"})
	_, _ = s.UpdateBook(domain.Book{ID: 1, Title: "B"})
	_ = s.DeleteBook(1)
	_, _ = s.ListEditions(1, "ebook")
	_, _ = s.GetEditionByID(1)
	_, _ = s.CreateEdition(domain.Edition{BookID: 1, Title: "E"})
	_, _ = s.UpdateEdition(domain.Edition{ID: 1, Title: "E"})
	_ = s.DeleteEdition(1)
	_ = s.MarkEditionHasFile(1, true)
	_ = s.DeleteBookDiskFiles(1, t.TempDir())

	_, _ = s.ListBlocklist("tv")
	_, _ = s.CreateBlocklist(domain.BlocklistItem{MediaType: "tv", SourceTitle: "X"})
	_ = s.DeleteBlocklist(1)
	_ = s.DeleteBlocklistBulk([]int64{1})
	_, _ = s.IsBlocklisted("tv", "title", "hash")
	_, _ = s.IsBlocklisted("tv", "title", "")

	_, _ = s.AddImportListExclusion(domain.ImportListExclusion{MediaType: "movie", TmdbID: 5, Title: "E"})
	_, _ = s.GetImportListExclusionByTmdb("movie", 5)
	_, _ = s.IsImportListExcluded("movie", 5, 0, "tt")
	_ = s.DeleteMovieDiskFiles(&domain.Movie{Path: "/tmp/m", RootFolderPath: "/tmp"}, "")
	_ = s.DeleteSeriesDiskFiles(&domain.Series{Path: "/tmp/s", RootFolderPath: "/tmp"}, "")
	_ = s.DeleteArtistDiskFiles(&domain.Artist{Path: "/tmp/a", RootFolderPath: "/tmp"}, "")

	_, _ = s.ListSubtitleProfiles()
	_, _ = s.GetSubtitleProfile(1)
	_, _ = s.UpdateSubtitleProfile(domain.SubtitleProfile{ID: 1, Name: "P"})
	_, _ = s.ListSubtitleTracksForMovie(1)
	_, _ = s.ListSubtitleTracksForEpisode(1)
	_, _ = s.CreateSubtitleTrack(domain.SubtitleTrack{MovieID: 1, Language: "en"})
	_, _ = s.GetSubtitleTrackByID(1)
	_ = s.DeleteSubtitleTrack(1)
	_, _ = s.HasSubtitleLanguage("movie", 1, "en")

	_, _ = s.UpsertEpisodeFile(1, 1, "/tmp/a.mkv", "scene", "grp", 1)
	_, _ = s.UpsertMovieFile(1, "/tmp/a.mkv", "scene", "grp", 1)
	_ = s.updateMovieFileMediaInfo(1, mediainfo.Info{Quality: "HDTV-720p", Resolution: 720})
	s.EnsureMovieFileMediaInfo(&domain.MovieFile{ID: 1, Path: "/tmp/a.mkv"})
	_, _ = s.UpdateMovieFile(1, domain.MovieFileUpdate{Quality: "HDTV-720p"})
	_ = s.DeleteMovieFile(1, false, "")
	_ = s.DeleteMovieExtraFile(1, "a.srt", "")
	_, _ = s.RenameMovieExtraFile(1, "a.srt", "b.srt")
	_, _ = s.GetEpisodeFileByID(1)
	_, _ = s.GetEpisodeFileByEpisodeID(1)
	_, _ = s.GetMovieFileByID(1)
	_, _ = s.GetMovieFileByMovieID(1)
	_, _ = s.ListEpisodeFiles(0)
	_, _ = s.ListEpisodeFilePaths(1)
	_, _ = s.ListMovieFiles(0)
	_, _ = s.ListMovieFilePaths(1)
	_, _ = s.ListMovieExtraFiles(1)
}
