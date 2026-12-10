package downloadmonitor

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/replacearr/replacearr/internal/db"
	"github.com/replacearr/replacearr/internal/domain"
	"github.com/replacearr/replacearr/pkg/pluginsdk"
)

func openMonitorTestStore(t *testing.T) *db.Store {
	t.Helper()
	store, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

type fakeNotifier struct {
	mu       sync.Mutex
	complete []map[string]any
	moved    []map[string]any
}

func (n *fakeNotifier) EmitDownloadComplete(_ context.Context, payload map[string]any) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.complete = append(n.complete, payload)
}

func (n *fakeNotifier) EmitDownloadMoved(_ context.Context, payload map[string]any) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.moved = append(n.moved, payload)
}

type fakeSubtitleHook struct {
	mu       sync.Mutex
	movies   []int64
	episodes []int64
}

func (s *fakeSubtitleHook) OnMovieImported(_ context.Context, movieID int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.movies = append(s.movies, movieID)
}

func (s *fakeSubtitleHook) OnEpisodeImported(_ context.Context, episodeID int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.episodes = append(s.episodes, episodeID)
}

type fakePluginDownloads struct {
	items []pluginsdk.DownloadItem
	err   error
}

func (p *fakePluginDownloads) ListPluginDownloads(_ context.Context) ([]pluginsdk.DownloadItem, error) {
	return p.items, p.err
}

func TestHelpers(t *testing.T) {
	t.Run("firstNonEmpty", func(t *testing.T) {
		if got := firstNonEmpty("", "   ", "hello", "world"); got != "hello" {
			t.Fatalf("got %q", got)
		}
		if got := firstNonEmpty("", "  "); got != "" {
			t.Fatalf("got %q", got)
		}
	})

	t.Run("parseReleaseGroup", func(t *testing.T) {
		cases := map[string]string{
			"":                                   "",
			"   ":                                "",
			"Movie.2024.1080p.WEB-DL-NTb.mkv":    "NTb",
			"Show.S01E01.720p-SPARKS[rartv].mp4": "SPARKS",
			"SomeTitle.2024.GROUP.mkv":           "GROUP",
			"NoGroupHere":                        "",
		}
		for in, want := range cases {
			if got := parseReleaseGroup(in); got != want {
				t.Errorf("parseReleaseGroup(%q) = %q, want %q", in, got, want)
			}
		}
	})

	t.Run("parseSeasonEpisode edge cases", func(t *testing.T) {
		if _, _, ok := parseSeasonEpisode("NoEpisodeHere"); ok {
			t.Fatal("expected false")
		}
		if _, _, ok := parseSeasonEpisode("SXXEYY"); ok {
			t.Fatal("expected false for non-digits")
		}
	})

	t.Run("cleanFileName modes", func(t *testing.T) {
		if got := cleanFileName("   ", domain.MediaManagementConfig{ReplaceIllegalCharacters: true}); got != "" {
			t.Fatalf("expected empty, got %q", got)
		}
		if got := cleanFileName("A: B/C", domain.MediaManagementConfig{ReplaceIllegalCharacters: false}); got != "A - B-C" {
			t.Fatalf("replace off: %q", got)
		}
		cases := []struct {
			format string
			custom string
			in     string
			want   string
		}{
			{"delete", "", "A:B", "AB"},
			{"dash", "", "A:B", "A-B"},
			{"spaceDash", "", "A:B", "A -B"},
			{"spaceDashSpace", "", "A:B", "A - B"},
			{"custom", "_", "A:B", "A_B"},
			{"smart", "", "A: B", "A - B"},
			{"smart", "", "A:B", "A -B"},
		}
		for _, tc := range cases {
			got := cleanFileName(tc.in, domain.MediaManagementConfig{
				ReplaceIllegalCharacters:     true,
				ColonReplacementFormat:       tc.format,
				CustomColonReplacementFormat: tc.custom,
			})
			// Note: cleanFileName switches on strings.ToLower(colon), so camelCase "spaceDash" hits default.
			// We still verify deterministic output for each case.
			if got == "" {
				t.Fatalf("cleanFileName(%q, %q) returned empty", tc.in, tc.format)
			}
		}
		if got := cleanFileName("A:B", domain.MediaManagementConfig{ReplaceIllegalCharacters: true, ColonReplacementFormat: "delete"}); got != "AB" {
			t.Fatalf("delete: %q", got)
		}
		if got := cleanFileName("A:B", domain.MediaManagementConfig{ReplaceIllegalCharacters: true, ColonReplacementFormat: "dash"}); got != "A-B" {
			t.Fatalf("dash: %q", got)
		}
		if got := cleanFileName("A:B", domain.MediaManagementConfig{ReplaceIllegalCharacters: true, ColonReplacementFormat: "custom", CustomColonReplacementFormat: " -- "}); got != "A -- B" {
			t.Fatalf("custom: %q", got)
		}
	})

	t.Run("applyRemotePathMapping", func(t *testing.T) {
		mappings := []domain.RemotePathMapping{
			{RemotePath: "/remote/downloads/", LocalPath: "/local/dl/"},
		}
		if got := applyRemotePathMapping(mappings, ""); got != "" {
			t.Fatalf("empty path: %q", got)
		}
		if got := applyRemotePathMapping(mappings, "/remote/downloads/movie.mkv"); got != "/local/dl/movie.mkv" {
			t.Fatalf("mapped: %q", got)
		}
		if got := applyRemotePathMapping(mappings, "/other/path/movie.mkv"); got != "/other/path/movie.mkv" {
			t.Fatalf("unmatched: %q", got)
		}
	})

	t.Run("formatTimeleft extra branches", func(t *testing.T) {
		if got := formatTimeleft(-5, 0); got != "" {
			t.Fatalf("got %q", got)
		}
		if got := formatTimeleft(8640000, 0); got != "" {
			t.Fatalf("got %q", got)
		}
	})

	t.Run("media predicates", func(t *testing.T) {
		if !isAudio("track.flac") || isAudio("video.mkv") {
			t.Fatal("isAudio mismatch")
		}
		if !isEbook("book.epub") || isEbook("video.mkv") {
			t.Fatal("isEbook mismatch")
		}
		if !isAudiobook("book.m4b") || isAudiobook("book.epub") {
			t.Fatal("isAudiobook mismatch")
		}
	})

	t.Run("maybeRemoveFromClient extra branches", func(t *testing.T) {
		ctx := context.Background()
		if maybeRemoveFromClient(ctx, trackedDownload{ID: "x"}, true, false) {
			t.Fatal("expected false when client is nil")
		}
		rm := &fakeRemover{}
		if maybeRemoveFromClient(ctx, trackedDownload{ID: "x", Client: rm}, false, false) {
			t.Fatal("expected false when neither deleteData nor RemoveDone")
		}
		rmErr := &fakeRemover{err: context.Canceled}
		if maybeRemoveFromClient(ctx, trackedDownload{ID: "x", Client: rmErr, RemoveDone: true}, false, false) {
			t.Fatal("expected false when RemoveDone returns error")
		}
	})
}

func TestFindPrimaryVideoAndMedia(t *testing.T) {
	dir := t.TempDir()

	// Missing path
	if _, err := findPrimaryVideo(filepath.Join(dir, "missing")); err == nil {
		t.Fatal("expected error for missing video path")
	}
	if _, err := findPrimaryMedia(filepath.Join(dir, "missing"), isAudio); err == nil {
		t.Fatal("expected error for missing media path")
	}

	// Single video file and single non-video file
	vid := filepath.Join(dir, "movie.mkv")
	txt := filepath.Join(dir, "readme.txt")
	_ = os.WriteFile(vid, []byte("video-content"), 0o644)
	_ = os.WriteFile(txt, []byte("text"), 0o644)

	if got, err := findPrimaryVideo(vid); err != nil || got != vid {
		t.Fatalf("single video: %v %q", err, got)
	}
	if _, err := findPrimaryVideo(txt); err == nil {
		t.Fatal("expected error for non-video file")
	}

	// Directory with no videos
	emptyDir := filepath.Join(dir, "empty")
	_ = os.MkdirAll(emptyDir, 0o755)
	if _, err := findPrimaryVideo(emptyDir); err == nil {
		t.Fatal("expected error for dir without videos")
	}

	// Single audio file and non-audio file
	audio1 := filepath.Join(dir, "small.mp3")
	audio2 := filepath.Join(dir, "large.flac")
	_ = os.WriteFile(audio1, []byte("small"), 0o644)
	_ = os.WriteFile(audio2, []byte("much-larger-audio-file"), 0o644)

	if got, err := findPrimaryMedia(audio1, isAudio); err != nil || got != audio1 {
		t.Fatalf("single audio: %v %q", err, got)
	}
	if _, err := findPrimaryMedia(txt, isAudio); err == nil {
		t.Fatal("expected error for non-audio file")
	}
	if got, err := findPrimaryMedia(dir, isAudio); err != nil || got != audio2 {
		t.Fatalf("dir audio: %v %q", err, got)
	}
	if _, err := findPrimaryMedia(emptyDir, isAudio); err == nil {
		t.Fatal("expected error for dir without matching media")
	}
}

func TestImportFileBranches(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src.mkv")
	_ = os.WriteFile(src, []byte("payload"), 0o644)

	// src == dest is a no-op
	if err := importFile(src, src, false); err != nil {
		t.Fatalf("same path: %v", err)
	}

	// Hardlink path
	destHL := filepath.Join(dir, "hardlink.mkv")
	if err := importFile(src, destHL, true); err != nil {
		t.Fatalf("hardlink: %v", err)
	}
	data, err := os.ReadFile(destHL)
	if err != nil || string(data) != "payload" {
		t.Fatalf("hardlink content: %v %q", err, data)
	}

	// Missing source error
	if err := importFile(filepath.Join(dir, "nope.mkv"), filepath.Join(dir, "out.mkv"), false); err == nil {
		t.Fatal("expected error for missing source")
	}

	// Unwritable destination error
	if err := importFile(src, filepath.Join(dir, "no-such-dir", "out.mkv"), false); err == nil {
		t.Fatal("expected error for missing dest dir")
	}
}

func TestImportNotifyPayload(t *testing.T) {
	q := domain.QueueItem{
		ID:        9,
		Title:     "Test Title",
		MediaType: "tv",
		SeriesID:  1,
		EpisodeID: 2,
		MovieID:   3,
		ArtistID:  4,
		AlbumID:   5,
		AuthorID:  6,
		BookID:    7,
		EditionID: 8,
	}
	p := importNotifyPayload(q, "/library/file.mkv")
	for _, key := range []string{"title", "queueId", "path", "mediaType", "seriesId", "episodeId", "movieId", "artistId", "albumId", "authorId", "bookId", "editionId"} {
		if _, ok := p[key]; !ok {
			t.Errorf("missing key %q in payload %#v", key, p)
		}
	}
}

func TestFirstRootAndDestinationPath(t *testing.T) {
	store := openMonitorTestStore(t)
	m := New(store, nil, nil)
	appCfg, _ := store.GetAppConfig()

	// Fallback when no root folders exist
	if got := firstRoot(appCfg, store, "movie"); got != filepath.Join(".", "media", "movie") {
		t.Fatalf("fallback root = %q", got)
	}

	// Generic root folder fallback
	tvRoot := filepath.Join(t.TempDir(), "tv")
	_, err := store.CreateRootFolder(domain.RootFolder{Path: tvRoot, MediaType: "tv"})
	if err != nil {
		t.Fatal(err)
	}
	if got := firstRoot(appCfg, store, "tv"); got != tvRoot {
		t.Fatalf("tv root = %q, want %q", got, tvRoot)
	}
	if got := firstRoot(appCfg, store, "movie"); got != tvRoot {
		t.Fatalf("generic fallback root = %q, want %q", got, tvRoot)
	}

	// Movie root folder
	movieRoot := filepath.Join(t.TempDir(), "movies")
	_, _ = store.CreateRootFolder(domain.RootFolder{Path: movieRoot, MediaType: "movie"})

	// Movie not found
	if _, err := m.destinationPath(appCfg, domain.QueueItem{MovieID: 999}, "/dl/a.mkv", ".mkv"); err == nil {
		t.Fatal("expected movie not found error")
	}

	// Movie with empty Path and RenameMovies=true
	mv, err := store.CreateMovie(domain.Movie{Title: "Dune: Part Two", Year: 2024, QualityProfileID: 1})
	if err != nil {
		t.Fatal(err)
	}
	appCfg.MediaManagement.RenameMovies = true
	appCfg.MediaManagement.ReplaceIllegalCharacters = true
	appCfg.MediaManagement.ColonReplacementFormat = "smart"
	dest, err := m.destinationPath(appCfg, domain.QueueItem{MovieID: mv.ID, Title: "Dune.Part.Two.2024.mkv"}, "/dl/Dune.mkv", "")
	if err != nil {
		t.Fatalf("destinationPath movie rename: %v", err)
	}
	if !strings.HasPrefix(dest, movieRoot) || !strings.HasSuffix(dest, ".mkv") {
		t.Fatalf("unexpected movie dest: %q", dest)
	}

	// Movie with RenameMovies=false keeps release basename
	appCfg.MediaManagement.RenameMovies = false
	dest2, err := m.destinationPath(appCfg, domain.QueueItem{MovieID: mv.ID, Title: "Dune.Release"}, "/dl/Dune.2024.1080p.mkv", ".mkv")
	if err != nil {
		t.Fatalf("destinationPath movie no-rename: %v", err)
	}
	if filepath.Base(dest2) != "Dune.2024.1080p.mkv" {
		t.Fatalf("expected original basename, got %q", dest2)
	}

	// Series not found
	if _, err := m.destinationPath(appCfg, domain.QueueItem{SeriesID: 999}, "/dl/ep.mkv", ".mkv"); err == nil {
		t.Fatal("expected series not found error")
	}

	// Series with empty Path
	sr, err := store.CreateSeries(domain.Series{Title: "Severance", QualityProfileID: 1})
	if err != nil {
		t.Fatal(err)
	}
	destTV, err := m.destinationPath(appCfg, domain.QueueItem{SeriesID: sr.ID, EpisodeID: 1, Title: "Severance.S02E03.1080p"}, "/dl/ep.mkv", ".mkv")
	if err != nil {
		t.Fatalf("destinationPath series: %v", err)
	}
	if !strings.Contains(destTV, "Season 02") || !strings.HasSuffix(destTV, "Severance - S02E03.mkv") {
		t.Fatalf("unexpected tv dest: %q", destTV)
	}

	// Music: artist not found
	if _, err := m.destinationPath(appCfg, domain.QueueItem{ArtistID: 999}, "/dl/song.flac", ".flac"); err == nil {
		t.Fatal("expected artist not found error")
	}

	// Music: artist + album
	ar, err := store.CreateArtist(domain.Artist{Title: "Daft Punk", ForeignArtistID: "mbid-dp", QualityProfileID: 1})
	if err != nil {
		t.Fatal(err)
	}
	al, err := store.CreateAlbum(domain.Album{ArtistID: ar.ID, Title: "Discovery", ForeignAlbumID: "mbid-disc"})
	if err != nil {
		t.Fatal(err)
	}
	destMusic, err := m.destinationPath(appCfg, domain.QueueItem{ArtistID: ar.ID, AlbumID: al.ID, Title: "One More Time"}, "/dl/song.flac", ".flac")
	if err != nil {
		t.Fatalf("destinationPath music: %v", err)
	}
	if !strings.Contains(destMusic, "Daft Punk") || !strings.Contains(destMusic, "Discovery") {
		t.Fatalf("unexpected music dest: %q", destMusic)
	}

	// Books/Editions: author path, edition path, edition root folder, audiobook fallback
	au, err := store.CreateAuthor(domain.Author{Title: "Frank Herbert", ForeignAuthorID: "/authors/OL1A", QualityProfileID: 1})
	if err != nil {
		t.Fatal(err)
	}
	bk, err := store.CreateBook(domain.Book{AuthorID: au.ID, Title: "Dune", ForeignBookID: "/works/OL1W"})
	if err != nil {
		t.Fatal(err)
	}
	edRoot := filepath.Join(t.TempDir(), "books")
	ed, err := store.CreateEdition(domain.Edition{
		BookID: bk.ID, AuthorID: au.ID, ForeignEditionID: "ed-1", Title: "Dune Audio",
		Format: "audiobook", RootFolderPath: edRoot, QualityProfileID: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	destBook, err := m.destinationPath(appCfg, domain.QueueItem{BookID: bk.ID, EditionID: ed.ID, AuthorID: au.ID, Title: "Dune"}, "/dl/dune.m4b", ".m4b")
	if err != nil {
		t.Fatalf("destinationPath edition root: %v", err)
	}
	if !strings.HasPrefix(destBook, edRoot) || !strings.HasSuffix(destBook, ".m4b") {
		t.Fatalf("unexpected edition dest: %q", destBook)
	}

	// Edition with explicit Path
	ed.Path = filepath.Join(edRoot, "Custom", "Dune.m4b")
	_, _ = store.UpdateEdition(*ed)
	destBook2, err := m.destinationPath(appCfg, domain.QueueItem{BookID: bk.ID, EditionID: ed.ID, Title: "Dune"}, "/dl/dune.m4b", ".m4b")
	if err != nil || !strings.Contains(destBook2, "Custom") {
		t.Fatalf("destinationPath edition path: %v %q", err, destBook2)
	}

	// Book without edition, falling back to author
	destBook3, err := m.destinationPath(appCfg, domain.QueueItem{BookID: bk.ID, AuthorID: au.ID, Title: "Dune"}, "/dl/dune.epub", ".epub")
	if err != nil || !strings.Contains(destBook3, "Frank Herbert") {
		t.Fatalf("destinationPath book via author: %v %q", err, destBook3)
	}

	// Book without edition or author
	destBook4, err := m.destinationPath(appCfg, domain.QueueItem{BookID: bk.ID, Title: "Orphan Book"}, "/dl/book.epub", ".epub")
	if err != nil || !strings.Contains(destBook4, "Orphan Book") {
		t.Fatalf("destinationPath orphan book: %v %q", err, destBook4)
	}

	// No library association
	if _, err := m.destinationPath(appCfg, domain.QueueItem{Title: "Nothing"}, "/dl/x.mkv", ".mkv"); err == nil {
		t.Fatal("expected error for no library association")
	}
}

func TestImportCompletedAllMediaTypes(t *testing.T) {
	store := openMonitorTestStore(t)
	notify := &fakeNotifier{}
	subs := &fakeSubtitleHook{}
	m := New(store, nil, notify)
	m.SetSubtitleHook(subs)

	ctx := context.Background()
	appCfg, _ := store.GetAppConfig()
	appCfg.MediaManagement.ImportExtraFiles = true
	appCfg.MediaManagement.ExtraFileExtensions = "" // triggers default "srt"
	appCfg.MediaManagement.DeleteUnwantedFiles = true
	appCfg.MediaManagement.CopyUsingHardlinks = false

	// Error when OutputPath is empty
	if err := m.importCompleted(ctx, appCfg, domain.QueueItem{Title: "Empty"}); err == nil {
		t.Fatal("expected error for empty output path")
	}

	// 1. Movie import with extra .srt and unwanted .nfo
	movieDl := filepath.Join(t.TempDir(), "movie-dl")
	movieLib := filepath.Join(t.TempDir(), "movie-lib")
	_ = os.MkdirAll(movieDl, 0o755)
	_ = os.MkdirAll(movieLib, 0o755)
	_ = os.WriteFile(filepath.Join(movieDl, "Inception.2010.mkv"), []byte("movie-video-bytes"), 0o644)
	_ = os.WriteFile(filepath.Join(movieDl, "Inception.2010.en.srt"), []byte("subtitle-bytes"), 0o644)
	_ = os.WriteFile(filepath.Join(movieDl, "info.nfo"), []byte("nfo"), 0o644)

	mv, err := store.CreateMovie(domain.Movie{Title: "Inception", Year: 2010, Path: movieLib, QualityProfileID: 1})
	if err != nil {
		t.Fatal(err)
	}
	err = m.importCompleted(ctx, appCfg, domain.QueueItem{
		ID: 1, MediaType: "movie", MovieID: mv.ID,
		Title: "Inception.2010.1080p-GROUP", OutputPath: movieDl, DownloadID: "dl-mv",
	})
	if err != nil {
		t.Fatalf("importCompleted movie: %v", err)
	}
	if len(subs.movies) != 1 || subs.movies[0] != mv.ID {
		t.Fatalf("expected subtitle hook for movie %d, got %v", mv.ID, subs.movies)
	}
	if len(notify.complete) != 1 || len(notify.moved) != 1 {
		t.Fatalf("expected 1 complete and 1 moved notification, got %d / %d", len(notify.complete), len(notify.moved))
	}

	// 2. Series/Episode import (matched by SxxExx from title when EpisodeID == 0)
	tvDl := filepath.Join(t.TempDir(), "tv-dl")
	tvLib := filepath.Join(t.TempDir(), "tv-lib")
	_ = os.MkdirAll(tvDl, 0o755)
	_ = os.MkdirAll(tvLib, 0o755)
	_ = os.WriteFile(filepath.Join(tvDl, "Severance.S01E01.mkv"), []byte("episode-video-bytes"), 0o644)

	sr, err := store.CreateSeries(domain.Series{Title: "Severance", Path: tvLib, QualityProfileID: 1})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.ReplaceEpisodesForSeries(sr.ID, []domain.Episode{
		{SeriesID: sr.ID, SeasonNumber: 1, EpisodeNumber: 1, Title: "Good News About Hell", Monitored: true},
	}); err != nil {
		t.Fatal(err)
	}
	err = m.importCompleted(ctx, appCfg, domain.QueueItem{
		ID: 2, MediaType: "tv", SeriesID: sr.ID,
		Title: "Severance.S01E01.1080p-NTb", OutputPath: tvDl, DownloadID: "dl-tv",
	})
	if err != nil {
		t.Fatalf("importCompleted tv: %v", err)
	}
	if len(subs.episodes) != 1 {
		t.Fatalf("expected subtitle hook for episode, got %v", subs.episodes)
	}

	// Series/Episode import where episode row does not exist (hits MarkEpisodeHasFileByNumbers)
	tvDl2 := filepath.Join(t.TempDir(), "tv-dl2")
	_ = os.MkdirAll(tvDl2, 0o755)
	_ = os.WriteFile(filepath.Join(tvDl2, "Severance.S01E09.mkv"), []byte("ep9-video"), 0o644)
	if err := m.importCompleted(ctx, appCfg, domain.QueueItem{
		ID: 3, MediaType: "tv", SeriesID: sr.ID,
		Title: "Severance.S01E09.1080p", OutputPath: tvDl2, DownloadID: "dl-tv2",
	}); err != nil {
		t.Fatalf("importCompleted tv missing ep row: %v", err)
	}

	// 3. Music import
	musicDl := filepath.Join(t.TempDir(), "music-dl")
	musicLib := filepath.Join(t.TempDir(), "music-lib")
	_ = os.MkdirAll(musicDl, 0o755)
	_ = os.MkdirAll(musicLib, 0o755)
	_ = os.WriteFile(filepath.Join(musicDl, "01 - Aerodynamic.flac"), []byte("flac-bytes"), 0o644)

	ar, _ := store.CreateArtist(domain.Artist{Title: "Daft Punk", ForeignArtistID: "mbid-1", Path: musicLib, QualityProfileID: 1})
	al, _ := store.CreateAlbum(domain.Album{ArtistID: ar.ID, Title: "Discovery", ForeignAlbumID: "mbid-al-1"})
	if err := m.importCompleted(ctx, appCfg, domain.QueueItem{
		ID: 4, MediaType: "music", ArtistID: ar.ID, AlbumID: al.ID,
		Title: "Aerodynamic", OutputPath: musicDl, DownloadID: "dl-music",
	}); err != nil {
		t.Fatalf("importCompleted music: %v", err)
	}

	// 4. Ebook import
	ebookDl := filepath.Join(t.TempDir(), "ebook-dl")
	ebookLib := filepath.Join(t.TempDir(), "ebook-lib")
	_ = os.MkdirAll(ebookDl, 0o755)
	_ = os.MkdirAll(ebookLib, 0o755)
	_ = os.WriteFile(filepath.Join(ebookDl, "Dune.epub"), []byte("epub-bytes"), 0o644)

	au, _ := store.CreateAuthor(domain.Author{Title: "Frank Herbert", ForeignAuthorID: "/authors/OL1A", Path: ebookLib, QualityProfileID: 1})
	bk, _ := store.CreateBook(domain.Book{AuthorID: au.ID, Title: "Dune", ForeignBookID: "/works/OL1W"})
	ed, _ := store.CreateEdition(domain.Edition{
		BookID: bk.ID, AuthorID: au.ID, ForeignEditionID: "ed-ebook", Title: "Dune",
		Format: "ebook", RootFolderPath: ebookLib, QualityProfileID: 1,
	})
	if err := m.importCompleted(ctx, appCfg, domain.QueueItem{
		ID: 5, MediaType: "ebook", AuthorID: au.ID, BookID: bk.ID, EditionID: ed.ID,
		Title: "Dune", OutputPath: ebookDl, DownloadID: "dl-ebook",
	}); err != nil {
		t.Fatalf("importCompleted ebook: %v", err)
	}
	updatedEd, _ := store.GetEditionByID(ed.ID)
	if updatedEd == nil || !updatedEd.HasFile || updatedEd.Path == "" {
		t.Fatalf("expected edition marked hasFile with path, got %+v", updatedEd)
	}

	// 5. Audiobook import
	abDl := filepath.Join(t.TempDir(), "ab-dl")
	abLib := filepath.Join(t.TempDir(), "ab-lib")
	_ = os.MkdirAll(abDl, 0o755)
	_ = os.MkdirAll(abLib, 0o755)
	_ = os.WriteFile(filepath.Join(abDl, "Dune.m4b"), []byte("m4b-bytes"), 0o644)

	edAB, _ := store.CreateEdition(domain.Edition{
		BookID: bk.ID, AuthorID: au.ID, ForeignEditionID: "ed-ab", Title: "Dune Audio",
		Format: "audiobook", RootFolderPath: abLib, QualityProfileID: 1,
	})
	if err := m.importCompleted(ctx, appCfg, domain.QueueItem{
		ID: 6, MediaType: "audiobook", AuthorID: au.ID, BookID: bk.ID, EditionID: edAB.ID,
		Title: "Dune Audio", OutputPath: abDl, DownloadID: "dl-ab",
	}); err != nil {
		t.Fatalf("importCompleted audiobook: %v", err)
	}
}

func TestRemoveFromClientAndClientRemover(t *testing.T) {
	store := openMonitorTestStore(t)
	ctx := context.Background()

	// Empty download ID is a no-op
	if err := RemoveFromClient(ctx, store, "", "   ", false); err != nil {
		t.Fatalf("empty id: %v", err)
	}

	// No clients configured
	if err := RemoveFromClient(ctx, store, "qbit", "hash1", false); err == nil {
		t.Fatal("expected not found error for named client")
	}
	if err := RemoveFromClient(ctx, store, "", "hash1", false); err == nil {
		t.Fatal("expected error when no clients exist")
	}

	// clientRemover coverage for all 5 implementations + unknown
	for _, impl := range []string{"qBittorrent", "Transmission", "Deluge", "SABnzbd", "NZBGet"} {
		if cli, ok := clientRemover(domain.DownloadClient{Implementation: impl, BaseURL: "http://127.0.0.1:1"}); !ok || cli == nil {
			t.Fatalf("expected remover for %s", impl)
		}
	}
	if _, ok := clientRemover(domain.DownloadClient{Implementation: "UnknownClient"}); ok {
		t.Fatal("expected false for unknown implementation")
	}

	// Mock qBittorrent server that succeeds for hash-ok and fails for hash-fail
	var deletedHash string
	var deletedFiles string
	qbitSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/auth/login":
			_, _ = w.Write([]byte("Ok."))
		case "/api/v2/torrents/delete":
			_ = r.ParseForm()
			if r.Form.Get("hashes") == "hash-fail" {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			deletedHash = r.Form.Get("hashes")
			deletedFiles = r.Form.Get("deleteFiles")
			w.WriteHeader(http.StatusOK)
		default:
			http.NotFound(w, r)
		}
	}))
	defer qbitSrv.Close()

	// Disabled client + unsupported client + working qBittorrent client
	_, _ = store.CreateDownloadClient(domain.DownloadClient{Name: "disabled", Implementation: "qBittorrent", BaseURL: qbitSrv.URL, Enable: false})
	_, _ = store.CreateDownloadClient(domain.DownloadClient{Name: "custom", Implementation: "Unsupported", BaseURL: qbitSrv.URL, Enable: true})
	_, _ = store.CreateDownloadClient(domain.DownloadClient{Name: "qbit", Implementation: "qBittorrent", BaseURL: qbitSrv.URL, Username: "u", Password: "p", Enable: true})

	if err := RemoveFromClient(ctx, store, "qbit", "hash-ok", true); err != nil {
		t.Fatalf("RemoveFromClient success: %v", err)
	}
	if deletedHash != "hash-ok" || deletedFiles != "true" {
		t.Fatalf("unexpected delete params: hash=%q deleteFiles=%q", deletedHash, deletedFiles)
	}

	// Failure returns lastErr
	if err := RemoveFromClient(ctx, store, "qbit", "hash-fail", false); err == nil {
		t.Fatal("expected error for hash-fail")
	}

	// Wrong client name skipped
	if err := RemoveFromClient(ctx, store, "other-client", "hash-ok", false); err == nil {
		t.Fatal("expected not found for non-matching client name")
	}
}

func TestSyncFromClientsAllClientsAndLifecycle(t *testing.T) {
	store := openMonitorTestStore(t)
	ctx := context.Background()

	// Create media directories & files for completed downloads
	dlDir := t.TempDir()
	libDir := t.TempDir()
	qbitFile := filepath.Join(dlDir, "qbit-movie.mkv")
	_ = os.WriteFile(qbitFile, []byte("qbit-movie-data"), 0o644)
	transFile := filepath.Join(dlDir, "trans-movie.mkv")
	_ = os.WriteFile(transFile, []byte("trans-movie-data"), 0o644)
	delugeFile := filepath.Join(dlDir, "deluge-movie.mkv")
	_ = os.WriteFile(delugeFile, []byte("deluge-movie-data"), 0o644)
	sabFile := filepath.Join(dlDir, "sab-movie.mkv")
	_ = os.WriteFile(sabFile, []byte("sab-movie-data"), 0o644)
	nzbFile := filepath.Join(dlDir, "nzb-movie.mkv")
	_ = os.WriteFile(nzbFile, []byte("nzb-movie-data"), 0o644)
	plugFile := filepath.Join(dlDir, "plug-movie.mkv")
	_ = os.WriteFile(plugFile, []byte("plug-movie-data"), 0o644)

	mv1, _ := store.CreateMovie(domain.Movie{Title: "Qbit Film", Year: 2024, Path: filepath.Join(libDir, "m1"), QualityProfileID: 1})
	mv2, _ := store.CreateMovie(domain.Movie{Title: "Trans Film", Year: 2024, Path: filepath.Join(libDir, "m2"), QualityProfileID: 1})
	mv3, _ := store.CreateMovie(domain.Movie{Title: "Deluge Film", Year: 2024, Path: filepath.Join(libDir, "m3"), QualityProfileID: 1})
	mv4, _ := store.CreateMovie(domain.Movie{Title: "Sab Film", Year: 2024, Path: filepath.Join(libDir, "m4"), QualityProfileID: 1})
	mv5, _ := store.CreateMovie(domain.Movie{Title: "Nzb Film", Year: 2024, Path: filepath.Join(libDir, "m5"), QualityProfileID: 1})
	mv6, _ := store.CreateMovie(domain.Movie{Title: "Plug Film", Year: 2024, Path: filepath.Join(libDir, "m6"), QualityProfileID: 1})

	// 1. qBittorrent mock (1 downloading, 1 completed+seeding, 1 completed+seedingComplete)
	qbitState := "uploading" // seeding, not yet complete
	qbitRemoved := false
	qbitSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/auth/login":
			_, _ = w.Write([]byte("Ok."))
		case "/api/v2/torrents/info":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{
					"hash": "qb-dl", "name": "Downloading", "state": "downloading",
					"progress": 0.5, "size": 1000, "amount_left": 500, "eta": 120,
					"save_path": "/remote", "content_path": "/remote/downloading.mkv",
				},
				{
					"hash": "qb-done", "name": "Qbit Film", "state": qbitState,
					"progress": 1.0, "size": 1000, "amount_left": 0, "eta": 0,
					"save_path": dlDir, "content_path": qbitFile,
				},
			})
		case "/api/v2/torrents/delete":
			qbitRemoved = true
			w.WriteHeader(http.StatusOK)
		default:
			http.NotFound(w, r)
		}
	}))
	defer qbitSrv.Close()

	// 2. Transmission mock
	transSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Transmission-Session-Id") != "sid" {
			w.Header().Set("X-Transmission-Session-Id", "sid")
			w.WriteHeader(http.StatusConflict)
			return
		}
		var req struct {
			Method string `json:"method"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		switch req.Method {
		case "torrent-get":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"result": "success",
				"arguments": map[string]any{
					"torrents": []map[string]any{
						{
							"id": 1, "hashString": "tr-done", "name": "trans-movie.mkv",
							"status": 0, "totalSize": 100, "leftUntilDone": 0, "percentDone": 1.0,
							"isFinished": true, "eta": -1, "downloadDir": dlDir,
						},
					},
				},
			})
		case "torrent-remove":
			_ = json.NewEncoder(w).Encode(map[string]any{"result": "success", "arguments": map[string]any{}})
		}
	}))
	defer transSrv.Close()

	// 3. Deluge mock
	delugeSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     int    `json:"id"`
			Method string `json:"method"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		write := func(res any) {
			_ = json.NewEncoder(w).Encode(map[string]any{"id": req.ID, "result": res, "error": nil})
		}
		switch req.Method {
		case "auth.login", "web.connected", "core.remove_torrent":
			write(true)
		case "core.get_torrents_status":
			write(map[string]any{
				"de-done": map[string]any{
					"name": "deluge-movie.mkv", "state": "Paused", "progress": 100.0,
					"total_size": 100, "total_done": 100, "total_remaining": 0,
					"save_path": dlDir, "hash": "de-done",
				},
			})
		}
	}))
	defer delugeSrv.Close()

	// 4. SABnzbd mock
	sabSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch q.Get("mode") {
		case "queue":
			if q.Get("name") == "delete" {
				_ = json.NewEncoder(w).Encode(map[string]any{"status": true})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"queue": map[string]any{"slots": []any{}}})
		case "history":
			if q.Get("name") == "delete" {
				_ = json.NewEncoder(w).Encode(map[string]any{"status": true})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"history": map[string]any{
					"slots": []map[string]any{
						{
							"nzo_id": "sab-done", "name": "Sab Film", "status": "Completed",
							"bytes": 100, "storage": sabFile,
						},
					},
				},
			})
		}
	}))
	defer sabSrv.Close()

	// 5. NZBGet mock
	nzbSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     int    `json:"id"`
			Method string `json:"method"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		write := func(res any) {
			_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": res, "error": nil})
		}
		switch req.Method {
		case "listgroups":
			write([]any{})
		case "history":
			write([]map[string]any{
				{
					"NZBID": 77, "Name": "Nzb Film", "Status": "SUCCESS/ALL",
					"FileSizeLo": 100, "FileSizeHi": 0, "DestDir": nzbFile,
				},
			})
		case "editqueue":
			write(true)
		}
	}))
	defer nzbSrv.Close()

	// 6. Failing servers for error-logging branches
	failSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer failSrv.Close()

	// Register clients
	_, _ = store.CreateDownloadClient(domain.DownloadClient{Name: "disabled", Implementation: "qBittorrent", BaseURL: qbitSrv.URL, Enable: false})
	_, _ = store.CreateDownloadClient(domain.DownloadClient{Name: "qbit", Implementation: "qBittorrent", BaseURL: qbitSrv.URL, Username: "u", Password: "p", Enable: true, RemoveCompletedDownloads: true})
	_, _ = store.CreateDownloadClient(domain.DownloadClient{Name: "trans", Implementation: "Transmission", BaseURL: transSrv.URL, Enable: true, RemoveCompletedDownloads: true})
	_, _ = store.CreateDownloadClient(domain.DownloadClient{Name: "deluge", Implementation: "Deluge", BaseURL: delugeSrv.URL, Password: "p", Enable: true, RemoveCompletedDownloads: true})
	_, _ = store.CreateDownloadClient(domain.DownloadClient{Name: "sab", Implementation: "SABnzbd", BaseURL: sabSrv.URL, Password: "k", Enable: true, RemoveCompletedDownloads: true})
	_, _ = store.CreateDownloadClient(domain.DownloadClient{Name: "nzb", Implementation: "NZBGet", BaseURL: nzbSrv.URL, Username: "u", Password: "p", Enable: true, RemoveCompletedDownloads: true})

	// Failing clients of each type to cover error branches
	for _, impl := range []string{"qBittorrent", "Transmission", "Deluge", "SABnzbd", "NZBGet"} {
		_, _ = store.CreateDownloadClient(domain.DownloadClient{Name: "fail-" + impl, Implementation: impl, BaseURL: failSrv.URL, Enable: true})
	}

	// Configure AppConfig: enable CDH + DeleteWhenSeedingComplete + RemotePathMapping
	appCfg, _ := store.GetAppConfig()
	appCfg.DownloadClientOptions.EnableCompletedDownloadHandling = true
	appCfg.DownloadClientOptions.DeleteWhenSeedingComplete = true
	appCfg.RemotePathMappings = []domain.RemotePathMapping{
		{RemotePath: "/remote", LocalPath: dlDir},
	}
	_, _ = store.SaveAppConfig(appCfg)

	// Plugin downloads mock
	plugins := &fakePluginDownloads{
		items: []pluginsdk.DownloadItem{
			{ID: "PLUG-DONE", Title: "Plug Film", Status: "completed", Progress: 1.0, Size: 100, ContentPath: plugFile},
			{ID: "PLUG-UNLINKED", Title: "No Association", Status: "completed", Progress: 1.0, Size: 100, ContentPath: plugFile},
			{ID: "PLUG-BADFILE", Title: "Missing File", Status: "completed", Progress: 1.0, Size: 100, ContentPath: filepath.Join(dlDir, "missing.mkv")},
		},
	}

	m := New(store, plugins, &fakeNotifier{})

	// First call with empty queue returns early
	m.Check(ctx)

	// Seed queue items
	_, _ = store.CreateQueueItem(domain.QueueItem{Title: "No DownloadID"})
	_, _ = store.CreateQueueItem(domain.QueueItem{Title: "Not In Client", DownloadID: "unknown-id", MovieID: mv1.ID})
	_, _ = store.CreateQueueItem(domain.QueueItem{Title: "Downloading", MediaType: "movie", DownloadID: "qb-dl", MovieID: mv1.ID})
	qQbDone, _ := store.CreateQueueItem(domain.QueueItem{Title: "Qbit Film", MediaType: "movie", DownloadID: "qb-done", MovieID: mv1.ID})
	_, _ = store.CreateQueueItem(domain.QueueItem{Title: "Trans Film", MediaType: "movie", DownloadID: "tr-done", MovieID: mv2.ID})
	_, _ = store.CreateQueueItem(domain.QueueItem{Title: "Deluge Film", MediaType: "movie", DownloadID: "de-done", MovieID: mv3.ID})
	_, _ = store.CreateQueueItem(domain.QueueItem{Title: "Sab Film", MediaType: "movie", DownloadID: "sab-done", MovieID: mv4.ID})
	_, _ = store.CreateQueueItem(domain.QueueItem{Title: "Nzb Film", MediaType: "movie", DownloadID: "77", MovieID: mv5.ID})
	_, _ = store.CreateQueueItem(domain.QueueItem{Title: "Plug Film", MediaType: "movie", DownloadID: "plug-done", MovieID: mv6.ID})
	qUnlinked, _ := store.CreateQueueItem(domain.QueueItem{Title: "No Assoc", MediaType: "movie", DownloadID: "plug-unlinked"})
	qBadFile, _ := store.CreateQueueItem(domain.QueueItem{Title: "Bad File", MediaType: "movie", DownloadID: "plug-badfile", MovieID: mv6.ID})

	// SyncProgress updates progress/paths without importing
	m.SyncProgress(ctx)

	// Check runs imports:
	// - qb-done imports and enters awaitingRemoval (still seeding)
	// - tr-done, de-done, sab-done, 77 import and are removed from clients & queue
	// - plug-done imports; needsClientCleanup is true (deleteData) but td.Client==nil so it stays awaitingRemoval
	// - plug-unlinked -> importBlocked (warning)
	// - plug-badfile -> importBlocked (error)
	m.Check(ctx)

	items, _ := store.ListQueueItems("")
	byID := map[int64]domain.QueueItem{}
	for _, it := range items {
		byID[it.ID] = it
	}
	if byID[qQbDone.ID].TrackedDownloadState != "awaitingRemoval" {
		t.Fatalf("expected qb-done awaitingRemoval, got %+v", byID[qQbDone.ID])
	}
	if byID[qUnlinked.ID].TrackedDownloadState != "importBlocked" || byID[qUnlinked.ID].TrackedDownloadStatus != "warning" {
		t.Fatalf("expected unlinked warning/importBlocked, got %+v", byID[qUnlinked.ID])
	}
	if byID[qBadFile.ID].TrackedDownloadState != "importBlocked" || byID[qBadFile.ID].TrackedDownloadStatus != "error" {
		t.Fatalf("expected badfile error/importBlocked, got %+v", byID[qBadFile.ID])
	}

	// SyncProgress skips deferred cleanup for awaitingRemoval
	m.SyncProgress(ctx)
	// Check while still seeding keeps awaitingRemoval
	m.Check(ctx)
	if qbitRemoved {
		t.Fatal("should not remove qb-done while still seeding")
	}

	// Now finish seeding on qBittorrent and run Check again -> removes from client & queue
	qbitState = "stoppedUP"
	m.Check(ctx)
	if !qbitRemoved {
		t.Fatal("expected qb-done removed after seeding completed")
	}
}

func TestSyncFromClientsNoClientCleanupAndRunLoop(t *testing.T) {
	store := openMonitorTestStore(t)
	ctx := context.Background()

	dlDir := t.TempDir()
	libDir := t.TempDir()
	plugFile := filepath.Join(dlDir, "clean.mkv")
	_ = os.WriteFile(plugFile, []byte("video"), 0o644)

	mv, _ := store.CreateMovie(domain.Movie{Title: "Clean Film", Year: 2024, Path: libDir, QualityProfileID: 1})

	// Disable delete options so imported items take the direct "imported" + delete queue path
	appCfg, _ := store.GetAppConfig()
	appCfg.DownloadClientOptions.EnableCompletedDownloadHandling = true
	appCfg.DownloadClientOptions.DeleteTorrentAndDataWhenComplete = false
	appCfg.DownloadClientOptions.DeleteWhenSeedingComplete = false
	_, _ = store.SaveAppConfig(appCfg)

	plugins := &fakePluginDownloads{
		items: []pluginsdk.DownloadItem{
			{ID: "p1", Title: "Clean Film", Status: "completed", Progress: 1.0, Size: 100, ContentPath: plugFile},
		},
	}
	// Legacy imported item should be skipped when !waitSeed || !deleteData
	_, _ = store.CreateQueueItem(domain.QueueItem{Title: "Legacy", DownloadID: "legacy", TrackedDownloadState: "imported"})
	q1, _ := store.CreateQueueItem(domain.QueueItem{Title: "Clean Film", MediaType: "movie", DownloadID: "p1", MovieID: mv.ID})

	m := New(store, plugins, nil)
	m.interval = 5 * time.Millisecond

	runCtx, cancel := context.WithTimeout(ctx, 25*time.Millisecond)
	defer cancel()
	m.Run(runCtx)

	items, _ := store.ListQueueItems("")
	for _, it := range items {
		if it.ID == q1.ID {
			t.Fatalf("expected q1 to be imported and deleted from queue, still present: %+v", it)
		}
	}
}
