package libraryimport

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/replacearr/replacearr/internal/domain"
	"github.com/replacearr/replacearr/internal/metadata"
)

func newMockMetadataService(t *testing.T) (*metadata.Service, *httptest.Server) {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		// Radarr (movies)
		case r.URL.Path == "/radarr/search":
			term := r.URL.Query().Get("term")
			if strings.Contains(strings.ToLower(term), "fail") {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"TmdbId": 0, "Title": "IgnoredZero"},
				{"TmdbId": 100, "ImdbId": "tt0000100", "Title": "Dune", "Year": 1984, "Overview": "Old"},
				{"TmdbId": 693134, "ImdbId": "tt15239678", "Title": "Dune: Part Two", "Year": 2024, "Overview": "New"},
				{"TmdbId": 200, "ImdbId": "tt0000200", "Title": "Dune Extra", "Year": 2021, "Overview": "Extra"},
			})
		case r.URL.Path == "/radarr/movie/693134":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"TmdbId": 693134, "ImdbId": "tt15239678", "Title": "Dune: Part Two", "Year": 2024, "Status": "released",
			})
		case r.URL.Path == "/radarr/movie/imdb/tt15239678":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"TmdbId": 693134, "ImdbId": "tt15239678", "Title": "Dune: Part Two", "Year": 2024},
			})

		// SkyHook (series)
		case r.URL.Path == "/skyhook/search":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"tvdbId": 0, "title": "SkipZero"},
				{"tvdbId": 111, "title": "Severance", "firstAired": "2019-01-01", "overview": "Other"},
				{"tvdbId": 371980, "title": "Severance", "firstAired": "2022-02-18", "imdbId": "tt11280740", "overview": "Apple"},
			})
		case r.URL.Path == "/skyhook/shows/eng/371980/official":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tvdbId": 371980, "title": "Severance", "firstAired": "2022-02-18",
				"status": "Continuing", "imdbId": "tt11280740",
				"seasons": []map[string]any{{"seasonNumber": 1}},
				"episodes": []map[string]any{
					{"tvdbId": 1, "seasonNumber": 1, "episodeNumber": 1, "title": "Pilot"},
				},
			})

		// MusicBrainz (artists)
		case r.URL.Path == "/mb/artist":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"artists": []map[string]any{
					{"id": "", "name": "MissingID"},
					{"id": "11111111-1111-1111-1111-111111111111", "name": "Daft Punk", "disambiguation": "French duo"},
					{"id": "22222222-2222-2222-2222-222222222222", "name": "Daft Punk Tribute"},
				},
			})
		case strings.HasPrefix(r.URL.Path, "/mb/artist/"):
			mbid := strings.TrimPrefix(r.URL.Path, "/mb/artist/")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": mbid, "name": "Daft Punk", "disambiguation": "French duo",
			})

		// OpenLibrary (books)
		case r.URL.Path == "/ol/search.json":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"docs": []map[string]any{
					{"key": "", "title": "NoKey"},
					{"key": "/works/OL1W", "title": "Dune", "author_name": []string{"Frank Herbert"}, "first_publish_year": 1965},
					{"key": "/works/OL2W", "title": "Dune Messiah", "author_name": []string{"Frank Herbert"}, "first_publish_year": 1969},
				},
			})
		case r.URL.Path == "/ol/works/OL1W.json":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"key": "/works/OL1W", "title": "Dune", "first_publish_date": "1965-08-01",
				"authors": []map[string]any{{"author": map[string]any{"key": "/authors/OL1A"}}},
			})
		case r.URL.Path == "/ol/authors/OL1A.json":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"key": "/authors/OL1A", "name": "Frank Herbert",
			})
		case r.URL.Path == "/ol/works/OL1W/editions.json":
			_ = json.NewEncoder(w).Encode(map[string]any{"entries": []any{}})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(ts.Close)

	svc := metadata.New(
		metadata.WithRadarrBase(ts.URL+"/radarr"),
		metadata.WithSkyHookBase(ts.URL+"/skyhook"),
		metadata.WithMusicBrainzBase(ts.URL+"/mb"),
		metadata.WithOpenLibraryBase(ts.URL+"/ol"),
		metadata.WithHTTPClient(ts.Client()),
	)
	return svc, ts
}

func TestSessionStoreEdgeCases(t *testing.T) {
	// ttl <= 0 uses DefaultSessionTTL
	s := NewSessionStore(0)
	if s.ttl != DefaultSessionTTL {
		t.Fatalf("expected DefaultSessionTTL, got %v", s.ttl)
	}

	// Get missing
	if _, ok := s.Get("nonexistent"); ok {
		t.Fatal("expected missing session")
	}

	// Create and Get
	id := s.Create("movies", "/movies", []ScanItem{
		{Path: "/movies/a.mkv"},
		{Path: "/movies/b.mkv"},
		{Path: "/movies/c.mkv"},
	})
	sess, ok := s.Get(id)
	if !ok || sess.ID != id || len(sess.Items) != 3 {
		t.Fatalf("Get: ok=%v sess=%+v", ok, sess)
	}

	// Page clamping: negative offset, limit <= 0, offset >= total, end > total
	items, total, err := s.Page(id, -5, 0)
	if err != nil || total != 3 || len(items) != 3 {
		t.Fatalf("Page(-5,0): err=%v total=%d len=%d", err, total, len(items))
	}
	items, total, err = s.Page(id, 10, 5)
	if err != nil || total != 3 || len(items) != 0 {
		t.Fatalf("Page(10,5): err=%v total=%d len=%d", err, total, len(items))
	}
	if _, _, err := s.Page("missing", 0, 10); err == nil {
		t.Fatal("expected error for missing session Page")
	}
	if _, err := s.RemovePaths("missing", []string{"/a"}); err == nil {
		t.Fatal("expected error for missing session RemovePaths")
	}

	// Expiration purge (deterministic via backdating CreatedAt)
	sess.CreatedAt = time.Now().UTC().Add(-2 * DefaultSessionTTL)
	if _, ok := s.Get(id); ok {
		t.Fatal("expected expired session to be purged")
	}
}

func TestLookupTermAndCandidateHelpers(t *testing.T) {
	if got := lookupTerm(ParsedName{Title: "Dune", TmdbID: 693134, ImdbID: "tt15239678"}); got != "tmdb:693134" {
		t.Fatalf("tmdb lookupTerm = %q", got)
	}
	if got := lookupTerm(ParsedName{Title: "Dune", ImdbID: "tt15239678"}); got != "imdb:tt15239678" {
		t.Fatalf("imdb lookupTerm = %q", got)
	}
	if got := lookupTerm(ParsedName{Title: "  Dune  "}); got != "Dune" {
		t.Fatalf("title lookupTerm = %q", got)
	}

	// detectBookFormat
	if got := detectBookFormat("/books/Dune.m4b", "books"); got != "audiobook" {
		t.Fatalf("got %q", got)
	}
	if got := detectBookFormat("/books/Dune.epub", "audiobook"); got != "audiobook" {
		t.Fatalf("got %q", got)
	}
	if got := detectBookFormat("/books/Dune.epub", "books"); got != "ebook" {
		t.Fatalf("got %q", got)
	}

	// movieCandidates: year sorting + max cap + InLibrary
	mc := movieCandidates([]domain.Movie{
		{TmdbID: 0, Title: "Skip"},
		{TmdbID: 1, Title: "A", Year: 2020},
		{TmdbID: 2, Title: "B", Year: 2024},
		{TmdbID: 3, Title: "C", Year: 2021},
	}, 2024, map[int]int64{2: 42}, 2)
	if len(mc) != 2 || mc[0].TmdbID != 2 || !mc[0].InLibrary || mc[0].LibraryID != 42 {
		t.Fatalf("movieCandidates = %+v", mc)
	}

	// seriesCandidates: year sorting + max cap + InLibrary
	sc := seriesCandidates([]domain.Series{
		{TvdbID: 0, Title: "Skip"},
		{TvdbID: 10, Title: "X", Year: 2018},
		{TvdbID: 20, Title: "Y", Year: 2022},
		{TvdbID: 30, Title: "Z", Year: 2019},
	}, 2022, map[int]int64{20: 99}, 2)
	if len(sc) != 2 || sc[0].TvdbID != 20 || !sc[0].InLibrary || sc[0].LibraryID != 99 {
		t.Fatalf("seriesCandidates = %+v", sc)
	}

	// artistCandidates: max cap + InLibrary
	ac := artistCandidates([]domain.Artist{
		{ForeignArtistID: "", Title: "Skip"},
		{ForeignArtistID: "mb1", Title: "Artist 1"},
		{ForeignArtistID: "mb2", Title: "Artist 2"},
	}, map[string]int64{"mb1": 7}, 1)
	if len(ac) != 1 || !ac[0].InLibrary || ac[0].LibraryID != 7 {
		t.Fatalf("artistCandidates = %+v", ac)
	}

	// bookCandidates: exact 4-digit year, YYYY-MM-DD year, "by Author" parsing, max cap
	bc := bookCandidates([]domain.Book{
		{ForeignBookID: "", Title: "Skip"},
		{ForeignBookID: "/works/1", Title: "Book 1", ReleaseDate: "1965", Overview: "by Frank Herbert"},
		{ForeignBookID: "/works/2", Title: "Book 2", ReleaseDate: "1969-10-15", Overview: "No author prefix"},
		{ForeignBookID: "/works/3", Title: "Book 3", ReleaseDate: "1976"},
	}, map[string]int64{"/works/1": 5}, "ebook", 2)
	if len(bc) != 2 || bc[0].Year != 1965 || bc[0].AuthorName != "Frank Herbert" || !bc[0].InLibrary {
		t.Fatalf("bookCandidates[0] = %+v", bc)
	}
	if bc[1].Year != 1969 || bc[1].AuthorName != "" {
		t.Fatalf("bookCandidates[1] = %+v", bc[1])
	}
}

func TestWalkBranchesAndTVKnownPaths(t *testing.T) {
	store := openTestStore(t)

	// Nil store
	if _, err := Walk(ScanOptions{Root: t.TempDir()}); err == nil {
		t.Fatal("expected error for nil store")
	}

	// Non-existent root
	if _, err := Walk(ScanOptions{Store: store, MediaType: "movies", Root: filepath.Join(t.TempDir(), "missing")}); err == nil {
		t.Fatal("expected error for missing root")
	}

	// Single file: non-matching vs matching
	dir := t.TempDir()
	txt := filepath.Join(dir, "readme.txt")
	mkv := filepath.Join(dir, "S01E02.mkv")
	_ = os.WriteFile(txt, []byte("txt"), 0o644)
	_ = os.WriteFile(mkv, []byte("video"), 0o644)

	items, err := Walk(ScanOptions{Store: store, MediaType: "movies", Root: txt})
	if err != nil || len(items) != 0 {
		t.Fatalf("single non-matching file: err=%v items=%+v", err, items)
	}
	items, err = Walk(ScanOptions{Store: store, MediaType: "tv", Root: mkv})
	if err != nil || len(items) != 1 || items[0].SeasonNumber != 1 || items[0].EpisodeNumber != 2 {
		t.Fatalf("single matching tv file: err=%v items=%+v", err, items)
	}

	// TV knownPaths skips registered episode files
	tvRoot := t.TempDir()
	ep1 := filepath.Join(tvRoot, "Severance", "Season 01", "Severance.S01E01.mkv")
	ep2 := filepath.Join(tvRoot, "Severance", "Season 01", "Severance.S01E02.mkv")
	_ = os.MkdirAll(filepath.Dir(ep1), 0o755)
	_ = os.WriteFile(ep1, []byte("e1"), 0o644)
	_ = os.WriteFile(ep2, []byte("e2"), 0o644)

	sr, _ := store.CreateSeries(domain.Series{Title: "Severance", TvdbID: 371980, QualityProfileID: 1})
	_ = store.ReplaceEpisodesForSeries(sr.ID, []domain.Episode{
		{SeriesID: sr.ID, SeasonNumber: 1, EpisodeNumber: 1, Title: "Ep1"},
	})
	eps, _ := store.ListEpisodes(sr.ID)
	_, _ = store.UpsertEpisodeFile(sr.ID, eps[0].ID, ep1, "Severance.S01E01", "", 2)

	tvItems, err := Walk(ScanOptions{Store: store, MediaType: "tv", Root: tvRoot})
	if err != nil || len(tvItems) != 1 || tvItems[0].Path != ep2 {
		t.Fatalf("tv walk: err=%v items=%+v", err, tvItems)
	}

	// scanItemFromPath when GuessedTitle is empty (e.g. filename is pure junk + S01E02)
	it := scanItemFromPath(tvRoot, filepath.Join(tvRoot, "1080p.S01E05.mkv"), "1080p.S01E05.mkv", 10)
	if it.SeasonNumber != 1 || it.EpisodeNumber != 5 {
		t.Fatalf("scanItemFromPath S01E05: %+v", it)
	}
}

func TestScanAndMatchItemsAllMediaTypes(t *testing.T) {
	store := openTestStore(t)
	meta, _ := newMockMetadataService(t)
	ctx := context.Background()

	// Seed existing library items to exercise InLibrary maps
	_, _ = store.CreateMovie(domain.Movie{Title: "Dune: Part Two", TmdbID: 693134, Year: 2024, QualityProfileID: 1})
	_, _ = store.CreateSeries(domain.Series{Title: "Severance", TvdbID: 371980, Year: 2022, QualityProfileID: 1})
	_, _ = store.CreateArtist(domain.Artist{Title: "Daft Punk", ForeignArtistID: "11111111-1111-1111-1111-111111111111", QualityProfileID: 1})
	au, _ := store.CreateAuthor(domain.Author{Title: "Frank Herbert", ForeignAuthorID: "/authors/OL1A", QualityProfileID: 1})
	_, _ = store.CreateBook(domain.Book{AuthorID: au.ID, Title: "Dune", ForeignBookID: "/works/OL1W"})

	// 1. Movies Scan (with tmdb tag, imdb tag, free-text, failing search, empty title)
	movieRoot := t.TempDir()
	files := []string{
		filepath.Join(movieRoot, "Dune Part Two (2024) {tmdb-693134}", "dune.mkv"),
		filepath.Join(movieRoot, "Dune Part Two (2024) {imdb-tt15239678}", "dune2.mkv"),
		filepath.Join(movieRoot, "Dune (2024)", "dune3.mkv"),
		filepath.Join(movieRoot, "FailMovie", "fail.mkv"),
		filepath.Join(movieRoot, "1080p.mkv"), // parses to empty title
	}
	for _, f := range files {
		_ = os.MkdirAll(filepath.Dir(f), 0o755)
		_ = os.WriteFile(f, []byte("vid"), 0o644)
	}

	res, err := Scan(ctx, ScanOptions{Store: store, Meta: meta, MediaType: "movies", Root: movieRoot})
	if err != nil {
		t.Fatalf("Scan movies: %v", err)
	}
	if res.Total != 5 {
		t.Fatalf("expected 5 movie items, got %d", res.Total)
	}
	matchedCount := 0
	for _, it := range res.Items {
		if it.Match != nil && it.Match.TmdbID == 693134 && it.Match.InLibrary {
			matchedCount++
		}
	}
	if matchedCount != 3 {
		t.Fatalf("expected 3 matched movies in library, got %d", matchedCount)
	}

	// Scan error propagates
	if _, err := Scan(ctx, ScanOptions{Store: store, Meta: meta, MediaType: "movies", Root: filepath.Join(movieRoot, "missing")}); err == nil {
		t.Fatal("expected Scan error for missing root")
	}

	// 2. TV Scan
	tvRoot := t.TempDir()
	tvFile := filepath.Join(tvRoot, "Severance (2022)", "Season 01", "Severance.S01E01.mkv")
	_ = os.MkdirAll(filepath.Dir(tvFile), 0o755)
	_ = os.WriteFile(tvFile, []byte("ep"), 0o644)
	tvRes, err := Scan(ctx, ScanOptions{Store: store, Meta: meta, MediaType: "tv", Root: tvRoot, Language: "en"})
	if err != nil || len(tvRes.Items) != 1 || tvRes.Items[0].Match == nil || tvRes.Items[0].Match.TvdbID != 371980 {
		t.Fatalf("Scan tv: err=%v res=%+v", err, tvRes)
	}

	// 3. Music Scan (workers forced to 1)
	musicRoot := t.TempDir()
	track := filepath.Join(musicRoot, "Daft Punk", "Discovery", "01.flac")
	_ = os.MkdirAll(filepath.Dir(track), 0o755)
	_ = os.WriteFile(track, []byte("flac"), 0o644)
	musicRes, err := Scan(ctx, ScanOptions{Store: store, Meta: meta, MediaType: "music", Root: musicRoot, MatchConcurrency: 4})
	if err != nil || len(musicRes.Items) != 1 || musicRes.Items[0].Match == nil || musicRes.Items[0].Match.ForeignID != "11111111-1111-1111-1111-111111111111" {
		t.Fatalf("Scan music: err=%v res=%+v", err, musicRes)
	}

	// 4. Books Scan
	bookRoot := t.TempDir()
	bookFile := filepath.Join(bookRoot, "Dune", "Dune.epub")
	_ = os.MkdirAll(filepath.Dir(bookFile), 0o755)
	_ = os.WriteFile(bookFile, []byte("epub"), 0o644)
	bookRes, err := Scan(ctx, ScanOptions{Store: store, Meta: meta, MediaType: "books", Root: bookRoot})
	if err != nil || len(bookRes.Items) != 1 || bookRes.Items[0].Match == nil || bookRes.Items[0].Match.ForeignID != "/works/OL1W" {
		t.Fatalf("Scan books: err=%v res=%+v", err, bookRes)
	}

	// 5. Cancelled context exits workers cleanly
	cancelCtx, cancel := context.WithCancel(ctx)
	cancel()
	MatchItems(cancelCtx, ScanOptions{Store: store, Meta: meta, MediaType: "movies", Root: movieRoot}, []ScanItem{{Path: files[0], GuessedTitle: "Dune"}})
}

func TestImportSelectedAllMediaTypes(t *testing.T) {
	store := openTestStore(t)
	meta, _ := newMockMetadataService(t)
	ctx := context.Background()

	// Nil store error
	if _, err := ImportSelected(ctx, ImportOptions{}, nil); err == nil {
		t.Fatal("expected error for nil store")
	}

	root := t.TempDir()

	// --- Movies ---
	mvFile1 := filepath.Join(root, "Dune Part Two (2024)", "Dune.mkv")
	mvFile2 := filepath.Join(root, "Existing Movie", "Existing.mkv")
	_ = os.MkdirAll(filepath.Dir(mvFile1), 0o755)
	_ = os.MkdirAll(filepath.Dir(mvFile2), 0o755)
	_ = os.WriteFile(mvFile1, []byte("movie1"), 0o644)
	_ = os.WriteFile(mvFile2, []byte("movie2"), 0o644)

	existingMv, _ := store.CreateMovie(domain.Movie{Title: "Existing", TmdbID: 999, Year: 2020, QualityProfileID: 1})

	res, err := ImportSelected(ctx, ImportOptions{
		Store: store, Meta: meta, MediaType: "movies", RootFolderPath: root,
	}, []ImportItem{
		{Path: ""}, // empty path error
		{Path: filepath.Join(root, "missing.mkv")}, // stat error
		{Path: mvFile1},                         // missing match error
		{Path: mvFile1, TmdbID: 693134},         // fetch from Meta & create
		{Path: mvFile1, TmdbID: 693134},         // existing by TmdbID
		{Path: mvFile2, MatchID: existingMv.ID}, // existing by MatchID
	})
	if err != nil {
		t.Fatalf("ImportSelected movies: %v", err)
	}
	if res.Imported != 3 || len(res.Results) != 6 {
		t.Fatalf("movies imported=%d results=%+v", res.Imported, res.Results)
	}

	// --- TV / Series ---
	tvFile1 := filepath.Join(root, "Severance", "Season 01", "Severance.S01E01.mkv")
	tvFile2 := filepath.Join(root, "Severance", "Season 01", "Severance.S01E09.mkv")
	_ = os.MkdirAll(filepath.Dir(tvFile1), 0o755)
	_ = os.WriteFile(tvFile1, []byte("ep1"), 0o644)
	_ = os.WriteFile(tvFile2, []byte("ep9"), 0o644)

	syncedSeries := false
	tvRes, err := ImportSelected(ctx, ImportOptions{
		Store: store, Meta: meta, MediaType: "tv", Language: "en",
		SyncSeriesEpisodes: func(_ context.Context, sr *domain.Series) error {
			syncedSeries = true
			return store.ReplaceEpisodesForSeries(sr.ID, []domain.Episode{
				{SeriesID: sr.ID, SeasonNumber: 1, EpisodeNumber: 1, Title: "Pilot"},
			})
		},
	}, []ImportItem{
		{Path: tvFile1},                 // missing match error
		{Path: tvFile1, TvdbID: 371980}, // fetch from Meta, create series, sync episodes, upsert ep1
		{Path: tvFile2, TvdbID: 371980}, // existing by TvdbID, ep9 not in DB -> MarkEpisodeHasFileByNumbers
	})
	if err != nil {
		t.Fatalf("ImportSelected tv: %v", err)
	}
	if tvRes.Imported != 2 || !syncedSeries {
		t.Fatalf("tv imported=%d synced=%v results=%+v", tvRes.Imported, syncedSeries, tvRes.Results)
	}
	// Resolve series by MatchID
	allSeries, _ := store.ListSeries()
	tvRes2, err := ImportSelected(ctx, ImportOptions{Store: store, MediaType: "series"}, []ImportItem{
		{Path: tvFile1, MatchID: allSeries[0].ID, SeasonNumber: 1, EpisodeNumber: 1},
	})
	if err != nil || tvRes2.Imported != 1 {
		t.Fatalf("tv by MatchID: err=%v res=%+v", err, tvRes2)
	}

	// --- Music / Artists ---
	trackFile := filepath.Join(root, "Daft Punk", "Discovery", "01.flac")
	_ = os.MkdirAll(filepath.Dir(trackFile), 0o755)
	_ = os.WriteFile(trackFile, []byte("audio"), 0o644)

	syncedArtist := false
	musicRes, err := ImportSelected(ctx, ImportOptions{
		Store: store, Meta: meta, MediaType: "music", RootFolderPath: root,
		SyncArtistAlbums: func(_ context.Context, _ *domain.Artist) error {
			syncedArtist = true
			return nil
		},
	}, []ImportItem{
		{Path: trackFile}, // missing match error
		{Path: trackFile, ForeignID: "11111111-1111-1111-1111-111111111111"}, // fetch from Meta & create
		{Path: trackFile, ForeignID: "11111111-1111-1111-1111-111111111111"}, // existing by ForeignID
	})
	if err != nil {
		t.Fatalf("ImportSelected music: %v", err)
	}
	if musicRes.Imported != 2 || !syncedArtist {
		t.Fatalf("music imported=%d synced=%v results=%+v", musicRes.Imported, syncedArtist, musicRes.Results)
	}
	allArtists, _ := store.ListArtists()
	musicRes2, err := ImportSelected(ctx, ImportOptions{Store: store, MediaType: "music"}, []ImportItem{
		{Path: trackFile, MatchID: allArtists[0].ID},
	})
	if err != nil || musicRes2.Imported != 1 {
		t.Fatalf("music by MatchID: err=%v res=%+v", err, musicRes2)
	}

	// --- Books / Ebook / Audiobook ---
	epubFile := filepath.Join(root, "Frank Herbert", "Dune.epub")
	m4bFile := filepath.Join(root, "Frank Herbert", "Dune.m4b")
	_ = os.MkdirAll(filepath.Dir(epubFile), 0o755)
	_ = os.WriteFile(epubFile, []byte("epub"), 0o644)
	_ = os.WriteFile(m4bFile, []byte("m4b"), 0o644)

	bookRes, err := ImportSelected(ctx, ImportOptions{
		Store: store, Meta: meta, MediaType: "books",
	}, []ImportItem{
		{Path: epubFile}, // missing match error
		{Path: epubFile, ForeignID: "/works/OL1W"}, // fetch from Meta, create author + book + ebook edition
		{Path: epubFile, ForeignID: "/works/OL1W"}, // existing by ForeignID -> updates existing edition
		{Path: m4bFile, ForeignID: "/works/OL1W"},  // existing by ForeignID -> creates audiobook edition
	})
	if err != nil {
		t.Fatalf("ImportSelected books: %v", err)
	}
	if bookRes.Imported != 3 {
		t.Fatalf("books imported=%d results=%+v", bookRes.Imported, bookRes.Results)
	}
	allBooks, _ := store.ListBooks(0)
	bookRes2, err := ImportSelected(ctx, ImportOptions{Store: store, MediaType: "ebook"}, []ImportItem{
		{Path: epubFile, MatchID: allBooks[0].ID},
	})
	if err != nil || bookRes2.Imported != 1 {
		t.Fatalf("book by MatchID: err=%v res=%+v", err, bookRes2)
	}

	// ensureBookEdition nil book error
	if err := ensureBookEdition(ImportOptions{Store: store}, nil, epubFile, "ebook", "books", 1); err == nil {
		t.Fatal("expected error for nil book")
	}

	// --- Unsupported media type ---
	unsupRes, err := ImportSelected(ctx, ImportOptions{Store: store, MediaType: "podcasts"}, []ImportItem{
		{Path: epubFile},
	})
	if err != nil || unsupRes.Imported != 0 || len(unsupRes.Results) != 1 || unsupRes.Results[0].OK {
		t.Fatalf("unsupported media type: err=%v res=%+v", err, unsupRes)
	}
}
