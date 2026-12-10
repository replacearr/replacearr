package db

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/replacearr/replacearr/internal/domain"
)

func openCoverageStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "cov.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestStoreRolesUsersAPIKeysSessions(t *testing.T) {
	s := openCoverageStore(t)

	// Roles
	role, err := s.CreateRole("Tester", "desc", []string{domain.PermTVRead})
	if err != nil {
		t.Fatalf("CreateRole: %v", err)
	}
	if got, err := s.GetRoleByID(role.ID); err != nil || got.Name != "Tester" {
		t.Fatalf("GetRoleByID: %v %+v", err, got)
	}
	if _, err := s.UpdateRole(role.ID, "desc2", []string{domain.PermTVRead, domain.PermMoviesRead}); err != nil {
		t.Fatalf("UpdateRole: %v", err)
	}

	// Users
	u, err := s.CreateUser("alice", "alice@example.com", "hash", role.ID)
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if list, err := s.ListUsers(); err != nil || len(list) == 0 {
		t.Fatalf("ListUsers: %v len=%d", err, len(list))
	}
	if got, err := s.GetUserByUsername("alice"); err != nil || got.ID != u.ID {
		t.Fatalf("GetUserByUsername: %v", err)
	}
	if _, err := s.UpdateUser(u.ID, "alice2@example.com", role.ID, false, ""); err != nil {
		t.Fatalf("UpdateUser: %v", err)
	}
	s.TouchUserLogin(u.ID)

	// Auth sessions
	now := time.Now().UTC()
	sess := &domain.AuthSession{
		ID:        "sess-1",
		UserID:    u.ID,
		UserAgent: "test-agent",
		IPAddress: "127.0.0.1",
		ExpiresAt: now.Add(time.Hour),
	}
	if err := s.CreateAuthSession(sess); err != nil {
		t.Fatalf("CreateAuthSession: %v", err)
	}
	if _, err := s.GetAuthSession(sess.ID); err != nil {
		t.Fatalf("GetAuthSession: %v", err)
	}
	if list, err := s.ListAuthSessionsForUser(u.ID); err != nil || len(list) != 1 {
		t.Fatalf("ListAuthSessionsForUser: %v len=%d", err, len(list))
	}
	_ = s.TouchAuthSession(sess.ID, now, "127.0.0.2")
	_ = s.CreateAuthSession(&domain.AuthSession{ID: "sess-2", UserID: u.ID, ExpiresAt: now.Add(-time.Hour)})
	if _, err := s.RevokeOtherAuthSessions(u.ID, sess.ID, now); err != nil {
		t.Fatalf("RevokeOtherAuthSessions: %v", err)
	}
	if err := s.RevokeAuthSession(sess.ID, now); err != nil {
		t.Fatalf("RevokeAuthSession: %v", err)
	}
	if err := s.DeleteExpiredAuthSessions(now); err != nil {
		t.Fatalf("DeleteExpiredAuthSessions: %v", err)
	}

	// API Keys
	ak, err := s.CreateAPIKey("test-key", "hash123", "rep_123", "secret123", u.ID, "all", []string{domain.PermTVRead})
	if err != nil {
		t.Fatalf("CreateAPIKey: %v", err)
	}
	if keys, err := s.ListAPIKeys(); err != nil || len(keys) == 0 {
		t.Fatalf("ListAPIKeys: %v", err)
	}
	if _, _, err := s.GetAPIKeyByHash("hash123"); err != nil {
		t.Fatalf("GetAPIKeyByHash: %v", err)
	}
	if _, err := s.GetAPIKeyByName("test-key"); err != nil {
		t.Fatalf("GetAPIKeyByName: %v", err)
	}
	if err := s.ReplaceAPIKeySecret(ak.ID, "hash456", "rep_456", "secret456"); err != nil {
		t.Fatalf("ReplaceAPIKeySecret: %v", err)
	}
	if err := s.DeleteAPIKey(ak.ID); err != nil {
		t.Fatalf("DeleteAPIKey: %v", err)
	}
	if err := s.DeleteUser(u.ID); err != nil {
		t.Fatalf("DeleteUser: %v", err)
	}
}

func TestStoreTagsRootFoldersIndexersProxiesQueueHistoryPlugins(t *testing.T) {
	s := openCoverageStore(t)

	// Tags
	tag, err := s.CreateTag("4k")
	if err != nil {
		t.Fatalf("CreateTag: %v", err)
	}
	if tags, err := s.ListTags(); err != nil || len(tags) == 0 {
		t.Fatalf("ListTags: %v", err)
	}
	if err := s.DeleteTag(tag.ID); err != nil {
		t.Fatalf("DeleteTag: %v", err)
	}

	// Root folders
	rfDir := t.TempDir()
	rf, err := s.CreateRootFolder(domain.RootFolder{Path: rfDir, MediaType: "movie"})
	if err != nil {
		t.Fatalf("CreateRootFolder: %v", err)
	}
	_, _, _ = s.RefreshRootFolderUsage(rfDir)
	if err := s.DeleteRootFolder(rf.ID); err != nil {
		t.Fatalf("DeleteRootFolder: %v", err)
	}

	// Series + aliases + Movies
	ser, err := s.CreateSeries(domain.Series{Title: "Andor", TvdbID: 393189, Year: 2022, Monitored: true})
	if err != nil {
		t.Fatalf("CreateSeries: %v", err)
	}
	if _, err := s.GetSeriesByTvdbID(393189); err != nil {
		t.Fatalf("GetSeriesByTvdbID: %v", err)
	}
	ser.Monitored = false
	if _, err := s.UpdateSeries(*ser); err != nil {
		t.Fatalf("UpdateSeries: %v", err)
	}
	if _, err := s.AddSeriesAlias(ser.ID, "Star Wars: Andor", nil); err != nil {
		t.Fatalf("AddSeriesAlias: %v", err)
	}
	if aliases, err := s.ListSeriesAliases(ser.ID); err != nil || len(aliases) == 0 {
		t.Fatalf("ListSeriesAliases: %v", err)
	}
	s1 := 1
	if err := s.ReplaceSeriesAliases(ser.ID, []domain.SeriesAlias{{Title: "Andor (2022)", SeasonNumber: &s1}}); err != nil {
		t.Fatalf("ReplaceSeriesAliases: %v", err)
	}
	_ = s.MarkEpisodeHasFileByNumbers(ser.ID, 1, 1, true)
	if err := s.DeleteSeries(ser.ID); err != nil {
		t.Fatalf("DeleteSeries: %v", err)
	}

	mov, err := s.CreateMovie(domain.Movie{Title: "Arrival", TmdbID: 329865, Year: 2016, Monitored: true})
	if err != nil {
		t.Fatalf("CreateMovie: %v", err)
	}
	if _, err := s.GetMovieByTmdbID(329865); err != nil {
		t.Fatalf("GetMovieByTmdbID: %v", err)
	}
	mov.Monitored = false
	if _, err := s.UpdateMovie(*mov); err != nil {
		t.Fatalf("UpdateMovie: %v", err)
	}
	_ = s.MarkMovieHasFile(mov.ID, true)
	if err := s.DeleteMovie(mov.ID); err != nil {
		t.Fatalf("DeleteMovie: %v", err)
	}

	// Indexers & Proxies
	idx, err := s.CreateIndexer(domain.Indexer{Name: "Idx", Protocol: "torrent", Implementation: "Torznab", BaseURL: "http://localhost:9117", Enable: true})
	if err != nil {
		t.Fatalf("CreateIndexer: %v", err)
	}
	if _, err := s.GetIndexerByID(idx.ID); err != nil {
		t.Fatalf("GetIndexerByID: %v", err)
	}
	idx.Enable = false
	if _, err := s.UpdateIndexer(*idx); err != nil {
		t.Fatalf("UpdateIndexer: %v", err)
	}
	if err := s.DeleteIndexer(idx.ID); err != nil {
		t.Fatalf("DeleteIndexer: %v", err)
	}

	prx, err := s.CreateIndexerProxy(domain.IndexerProxy{Name: "Flare", Implementation: "FlareSolverr", Host: "http://flaresolverr:8191", Enable: true})
	if err != nil {
		t.Fatalf("CreateIndexerProxy: %v", err)
	}
	if list, err := s.ListIndexerProxies(); err != nil || len(list) == 0 {
		t.Fatalf("ListIndexerProxies: %v", err)
	}
	if _, err := s.GetIndexerProxyByID(prx.ID); err != nil {
		t.Fatalf("GetIndexerProxyByID: %v", err)
	}
	prx.Enable = false
	if _, err := s.UpdateIndexerProxy(*prx); err != nil {
		t.Fatalf("UpdateIndexerProxy: %v", err)
	}
	if err := s.DeleteIndexerProxy(prx.ID); err != nil {
		t.Fatalf("DeleteIndexerProxy: %v", err)
	}

	// Queue & History
	qi, err := s.CreateQueueItem(domain.QueueItem{MediaType: "movie", Title: "Arrival.2016", Status: "queued"})
	if err != nil {
		t.Fatalf("CreateQueueItem: %v", err)
	}
	if list, err := s.ListQueueItems("movie"); err != nil || len(list) != 1 {
		t.Fatalf("ListQueueItems: %v", err)
	}
	if _, err := s.GetQueueItem(qi.ID); err != nil {
		t.Fatalf("GetQueueItem: %v", err)
	}
	qi.Status = "downloading"
	if err := s.UpdateQueueItem(*qi); err != nil {
		t.Fatalf("UpdateQueueItem: %v", err)
	}
	if err := s.DeleteQueueItem(qi.ID); err != nil {
		t.Fatalf("DeleteQueueItem: %v", err)
	}

	if err := s.CreateHistory(domain.HistoryRecord{MediaType: "movie", EventType: "grabbed", SourceTitle: "Arrival.2016"}); err != nil {
		t.Fatalf("CreateHistory: %v", err)
	}
	if h, err := s.ListHistory("movie"); err != nil || len(h) == 0 {
		t.Fatalf("ListHistory: %v", err)
	}
	if _, _, err := s.ListHistoryPage("movie", "grabbed", 1, 10); err != nil {
		t.Fatalf("ListHistoryPage: %v", err)
	}
	if err := s.DeleteHistoryOlderThan(time.Now().UTC().Add(time.Hour)); err != nil {
		t.Fatalf("DeleteHistoryOlderThan: %v", err)
	}

	// PluginConfig
	if err := s.SavePluginConfig("my-plugin", true, map[string]any{"k": "v"}); err != nil {
		t.Fatalf("SavePluginConfig: %v", err)
	}
	if !s.HasPluginConfig("my-plugin") {
		t.Fatal("expected HasPluginConfig true")
	}
	if _, _, err := s.GetPluginConfig("my-plugin"); err != nil {
		t.Fatalf("GetPluginConfig: %v", err)
	}
	if err := s.DeletePluginConfig("my-plugin"); err != nil {
		t.Fatalf("DeletePluginConfig: %v", err)
	}

	// Blocklist bulk delete
	b1, _ := s.CreateBlocklist(domain.BlocklistItem{MediaType: "movie", SourceTitle: "Bad1"})
	b2, _ := s.CreateBlocklist(domain.BlocklistItem{MediaType: "movie", SourceTitle: "Bad2"})
	if err := s.DeleteBlocklistBulk([]int64{b1.ID, b2.ID}); err != nil {
		t.Fatalf("DeleteBlocklistBulk: %v", err)
	}
}

func TestStoreSubtitlesMusicAndBooks(t *testing.T) {
	s := openCoverageStore(t)

	// Subtitle profiles & tracks
	profs, err := s.ListSubtitleProfiles()
	if err != nil || len(profs) == 0 {
		t.Fatalf("ListSubtitleProfiles: %v len=%d", err, len(profs))
	}
	if _, err := s.GetSubtitleProfile(profs[0].ID); err != nil {
		t.Fatalf("GetSubtitleProfile: %v", err)
	}
	if _, err := s.UpdateSubtitleProfile(profs[0]); err != nil {
		t.Fatalf("UpdateSubtitleProfile: %v", err)
	}
	tr, err := s.CreateSubtitleTrack(domain.SubtitleTrack{MovieID: 1, Language: "en", Path: "/tmp/a.en.srt"})
	if err != nil {
		t.Fatalf("CreateSubtitleTrack: %v", err)
	}
	if _, err := s.GetSubtitleTrackByID(tr.ID); err != nil {
		t.Fatalf("GetSubtitleTrackByID: %v", err)
	}
	if list, err := s.ListSubtitleTracksForMovie(1); err != nil || len(list) != 1 {
		t.Fatalf("ListSubtitleTracksForMovie: %v", err)
	}
	if _, err := s.ListSubtitleTracksForEpisode(1); err != nil {
		t.Fatalf("ListSubtitleTracksForEpisode: %v", err)
	}
	if ok, err := s.HasSubtitleLanguage("movie", 1, "en"); err != nil || !ok {
		t.Fatalf("expected HasSubtitleLanguage true, got %v %v", ok, err)
	}
	if err := s.DeleteSubtitleTrack(tr.ID); err != nil {
		t.Fatalf("DeleteSubtitleTrack: %v", err)
	}

	// Music: Artist -> Album -> Track
	art, err := s.CreateArtist(domain.Artist{Title: "Boards of Canada", ForeignArtistID: "mbid-boc", Monitored: true})
	if err != nil {
		t.Fatalf("CreateArtist: %v", err)
	}
	if _, err := s.ListArtists(); err != nil {
		t.Fatalf("ListArtists: %v", err)
	}
	if _, err := s.GetArtistByID(art.ID); err != nil {
		t.Fatalf("GetArtistByID: %v", err)
	}
	if _, err := s.GetArtistByForeignID("mbid-boc"); err != nil {
		t.Fatalf("GetArtistByForeignID: %v", err)
	}
	art.Monitored = false
	if _, err := s.UpdateArtist(*art); err != nil {
		t.Fatalf("UpdateArtist: %v", err)
	}
	alb, err := s.CreateAlbum(domain.Album{ArtistID: art.ID, Title: "Geogaddi", Monitored: true})
	if err != nil {
		t.Fatalf("CreateAlbum: %v", err)
	}
	_ = s.MarkAlbumHasFile(alb.ID, true)
	_ = s.MarkAlbumTracksHasFile(alb.ID, true)
	_ = s.MarkTrackHasFile(1, true)
	if err := s.DeleteArtist(art.ID); err != nil {
		t.Fatalf("DeleteArtist: %v", err)
	}

	// Books: Author -> Book -> Edition
	auth, err := s.CreateAuthor(domain.Author{Title: "Isaac Asimov", ForeignAuthorID: "ol-asimov", Monitored: true})
	if err != nil {
		t.Fatalf("CreateAuthor: %v", err)
	}
	if _, err := s.ListAuthors(); err != nil {
		t.Fatalf("ListAuthors: %v", err)
	}
	if _, err := s.GetAuthorByID(auth.ID); err != nil {
		t.Fatalf("GetAuthorByID: %v", err)
	}
	if _, err := s.GetAuthorByForeignID("ol-asimov"); err != nil {
		t.Fatalf("GetAuthorByForeignID: %v", err)
	}
	auth.Monitored = false
	if _, err := s.UpdateAuthor(*auth); err != nil {
		t.Fatalf("UpdateAuthor: %v", err)
	}
	bk, err := s.CreateBook(domain.Book{AuthorID: auth.ID, Title: "Foundation", ForeignBookID: "ol-found", Monitored: true})
	if err != nil {
		t.Fatalf("CreateBook: %v", err)
	}
	if _, err := s.ListBooks(auth.ID); err != nil {
		t.Fatalf("ListBooks: %v", err)
	}
	if _, err := s.GetBookByID(bk.ID); err != nil {
		t.Fatalf("GetBookByID: %v", err)
	}
	if _, err := s.GetBookByForeignID("ol-found"); err != nil {
		t.Fatalf("GetBookByForeignID: %v", err)
	}
	bk.Monitored = false
	if _, err := s.UpdateBook(*bk); err != nil {
		t.Fatalf("UpdateBook: %v", err)
	}
	ed, err := s.CreateEdition(domain.Edition{BookID: bk.ID, AuthorID: auth.ID, Title: "Foundation (1st)", Format: "ebook", Monitored: true})
	if err != nil {
		t.Fatalf("CreateEdition: %v", err)
	}
	if _, err := s.GetEditionByID(ed.ID); err != nil {
		t.Fatalf("GetEditionByID: %v", err)
	}
	ed.Monitored = false
	if _, err := s.UpdateEdition(*ed); err != nil {
		t.Fatalf("UpdateEdition: %v", err)
	}
	_ = s.MarkEditionHasFile(ed.ID, true)
	if err := s.DeleteEdition(ed.ID); err != nil {
		t.Fatalf("DeleteEdition: %v", err)
	}
	if err := s.DeleteBook(bk.ID); err != nil {
		t.Fatalf("DeleteBook: %v", err)
	}
	if err := s.DeleteAuthor(auth.ID); err != nil {
		t.Fatalf("DeleteAuthor: %v", err)
	}
}
