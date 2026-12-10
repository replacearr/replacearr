package metadata

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSearchSeriesFreeText(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/search") {
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
		if r.URL.Query().Get("term") != "severance" {
			t.Fatalf("term = %q", r.URL.Query().Get("term"))
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[
			{
				"tvdbId": 371980,
				"title": "Severance",
				"overview": "Mark leads a team.",
				"slug": "severance",
				"firstAired": "2022-02-18",
				"imdbId": "tt11280740",
				"status": "Continuing",
				"runtime": 49,
				"network": "Apple TV",
				"genres": ["Drama"],
				"images": [{"coverType": "Poster", "url": "https://example.com/poster.jpg"}]
			}
		]`))
	}))
	defer ts.Close()

	svc := New(WithSkyHookBase(ts.URL), WithHTTPClient(ts.Client()))
	got, err := svc.SearchSeries(context.Background(), "Severance", "english")
	if err != nil {
		t.Fatalf("SearchSeries: %v", err)
	}
	if len(got) != 1 || got[0].Title != "Severance" || got[0].TvdbID != 371980 {
		t.Fatalf("unexpected result: %+v", got)
	}
	if got[0].Year != 2022 {
		t.Fatalf("year = %d, want 2022", got[0].Year)
	}
	if len(got[0].Images) != 1 || got[0].Images[0].CoverType != "poster" {
		t.Fatalf("images = %+v", got[0].Images)
	}
}

func TestSearchSeriesByTVDB(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/shows/eng/371980/official" {
			t.Fatalf("path = %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"tvdbId": 371980,
			"title": "Severance",
			"firstAired": "2022-02-18",
			"status": "Continuing",
			"runtime": 50,
			"network": "Apple TV+",
			"imdbId": "tt11280740",
			"alternativeTitles": [{"title": "Severance (2022)"}],
			"seasons": [{"seasonNumber": 1}, {"seasonNumber": 2, "title": "Severance Season Two"}],
			"episodes": [
				{"tvdbId": 1, "seasonNumber": 1, "episodeNumber": 1, "title": "Good News About Hell", "airDate": "2022-02-18", "airDateUtc": "2022-02-18T12:00:00Z"}
			]
		}`))
	}))
	defer ts.Close()

	svc := New(WithSkyHookBase(ts.URL), WithHTTPClient(ts.Client()))
	got, err := svc.SearchSeries(context.Background(), "tvdb:371980", "en")
	if err != nil {
		t.Fatalf("SearchSeries: %v", err)
	}
	if len(got) != 1 || got[0].TvdbID != 371980 || len(got[0].Seasons) != 2 {
		t.Fatalf("unexpected: %+v", got)
	}
	series, eps, aliases, err := svc.GetSeriesByTVDB(context.Background(), 371980, "en")
	if err != nil || series.Title != "Severance" || len(eps) != 1 || eps[0].Title != "Good News About Hell" {
		t.Fatalf("GetSeriesByTVDB: %v series=%+v eps=%+v", err, series, eps)
	}
	if len(aliases) == 0 {
		t.Fatal("expected aliases from alternativeTitles / season synthesis")
	}
	var hasAlt, hasSeasonTwo bool
	for _, a := range aliases {
		if a.Title == "Severance (2022)" && a.SeasonNumber == nil {
			hasAlt = true
		}
		if a.Title == "Severance Season Two" && a.SeasonNumber != nil && *a.SeasonNumber == 2 {
			hasSeasonTwo = true
		}
	}
	if !hasAlt || !hasSeasonTwo {
		t.Fatalf("aliases missing expected entries: %+v", aliases)
	}
}

func TestSearchMoviesFreeTextAndPrefixes(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/search":
			_, _ = w.Write([]byte(`[
				{
					"TmdbId": 693134,
					"ImdbId": "tt15239678",
					"Title": "Dune: Part Two",
					"Overview": "Paul.",
					"Year": 2024,
					"Runtime": 166,
					"Studio": "Legendary",
					"Status": "released",
					"Images": [{"CoverType": "Poster", "Url": "https://example.com/dune.jpg"}]
				}
			]`))
		case r.URL.Path == "/movie/693134":
			_, _ = w.Write([]byte(`{
				"TmdbId": 693134,
				"ImdbId": "tt15239678",
				"Title": "Dune: Part Two",
				"Year": 2024,
				"Status": "released"
			}`))
		case r.URL.Path == "/movie/imdb/tt15239678":
			_, _ = w.Write([]byte(`[
				{"TmdbId": 693134, "ImdbId": "tt15239678", "Title": "Dune: Part Two", "Year": 2024}
			]`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	svc := New(WithRadarrBase(ts.URL), WithHTTPClient(ts.Client()))

	free, err := svc.SearchMovies(context.Background(), "Dune Part Two")
	if err != nil {
		t.Fatalf("free text: %v", err)
	}
	if len(free) != 1 || free[0].TmdbID != 693134 || free[0].Images[0].CoverType != "poster" {
		t.Fatalf("free text result: %+v", free)
	}

	byTMDB, err := svc.SearchMovies(context.Background(), "tmdb:693134")
	if err != nil || len(byTMDB) != 1 || byTMDB[0].Title != "Dune: Part Two" {
		t.Fatalf("tmdb prefix: %v %+v", err, byTMDB)
	}

	byIMDB, err := svc.SearchMovies(context.Background(), "imdb:tt15239678")
	if err != nil || len(byIMDB) != 1 || byIMDB[0].TmdbID != 693134 {
		t.Fatalf("imdb prefix: %v %+v", err, byIMDB)
	}

	byURL, err := svc.SearchMovies(context.Background(), "https://www.imdb.com/title/tt15239678/")
	if err != nil || len(byURL) != 1 {
		t.Fatalf("imdb url: %v %+v", err, byURL)
	}
}

func TestSearchMoviesByPerson(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/person/31":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`
				<html><body>
				  <a href="/movie/13-forest-gump">Forest Gump</a>
				  <a href="/movie/862-toy-story">Toy Story</a>
				  <a href="/movie/13-forest-gump">dup</a>
				  <a href="/movie/99999999-missing">Missing</a>
				</body></html>`))
		case r.URL.Path == "/movie/13":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"TmdbId": 13, "Title": "Forrest Gump", "Year": 1994, "Status": "released"}`))
		case r.URL.Path == "/movie/862":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"TmdbId": 862, "Title": "Toy Story", "Year": 1995, "Status": "released"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	svc := New(
		WithRadarrBase(ts.URL),
		WithTMDBSiteBase(ts.URL),
		WithHTTPClient(ts.Client()),
	)

	byPrefix, err := svc.SearchMovies(context.Background(), "person:31")
	if err != nil {
		t.Fatalf("person prefix: %v", err)
	}
	if len(byPrefix) != 2 || byPrefix[0].TmdbID != 13 || byPrefix[1].TmdbID != 862 {
		t.Fatalf("person prefix results: %+v", byPrefix)
	}

	byURL, err := svc.SearchMovies(context.Background(), "https://www.themoviedb.org/person/31-tom-hanks")
	if err != nil || len(byURL) != 2 {
		t.Fatalf("person url: %v %+v", err, byURL)
	}
}

func TestExtractMovieIDsFromPersonHTML(t *testing.T) {
	ids := extractMovieIDsFromPersonHTML([]byte(`
		<a href="/movie/13-forest-gump">A</a>
		<a href="/tv/123">ignore</a>
		<a href="/movie/13">dup</a>
		<a href="/movie/862-toy-story">B</a>
	`))
	if len(ids) != 2 || ids[0] != 13 || ids[1] != 862 {
		t.Fatalf("ids: %+v", ids)
	}
}

func TestEmptyTerm(t *testing.T) {
	svc := New()
	series, err := svc.SearchSeries(context.Background(), "  ", "en")
	if err != nil || len(series) != 0 {
		t.Fatalf("empty series: %v %+v", err, series)
	}
	movies, err := svc.SearchMovies(context.Background(), "")
	if err != nil || len(movies) != 0 {
		t.Fatalf("empty movies: %v %+v", err, movies)
	}
}

func TestLanguageCode(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", "eng"},
		{"english", "eng"},
		{"en-US", "eng"},
		{"de-DE", "deu"},
		{"german", "deu"},
		{"fr", "fra"},
		{"french", "fra"},
		{"es", "spa"},
		{"spanish", "spa"},
		{"it", "ita"},
		{"italian", "ita"},
		{"ja", "jpn"},
		{"japanese", "jpn"},
		{"zh", "zho"},
		{"chinese", "zho"},
		{"ru", "rus"},
		{"russian", "rus"},
		{"pt", "por"},
		{"portuguese", "por"},
		{"kor", "kor"},
		{"ko", "eng"},
		{"x", "eng"},
	}
	for _, tc := range cases {
		if got := LanguageCode(tc.in); got != tc.want {
			t.Errorf("LanguageCode(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestSearchSeriesErrorsAndEdgeCases(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/shows/eng/404/official":
			http.NotFound(w, r)
		case "/shows/eng/500/official":
			w.WriteHeader(http.StatusInternalServerError)
		case "/shows/eng/999/official":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"tvdbId": 0}`))
		case "/search":
			w.WriteHeader(http.StatusBadGateway)
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	svc := New(WithSkyHookBase(ts.URL), WithHTTPClient(ts.Client()))

	// tvdb: not found returns empty slice.
	got, err := svc.SearchSeries(context.Background(), "tvdb:404", "en")
	if err != nil || len(got) != 0 {
		t.Fatalf("tvdb 404: %v %+v", err, got)
	}

	// tvdb: 500 returns error.
	if _, err := svc.SearchSeries(context.Background(), "tvdb:500", "en"); err == nil {
		t.Fatal("expected error for tvdb:500")
	}

	// free-text search 502 returns wrapped error.
	if _, err := svc.SearchSeries(context.Background(), "anything", "en"); err == nil {
		t.Fatal("expected error for skyhook search 502")
	}

	// GetSeriesByTVDB invalid id and zero tvdbId payload.
	if _, _, _, err := svc.GetSeriesByTVDB(context.Background(), 0, "en"); !isNotFound(err) {
		t.Fatalf("expected errNotFound for tvdbID 0, got %v", err)
	}
	if _, _, _, err := svc.GetSeriesByTVDB(context.Background(), 999, "en"); !isNotFound(err) {
		t.Fatalf("expected errNotFound for zero tvdbId payload, got %v", err)
	}
}

func TestSearchMoviesErrorsAndURLs(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/movie/693134":
			_, _ = w.Write([]byte(`{"TmdbId": 693134, "Title": "Dune: Part Two", "Year": 2024}`))
		case "/movie/404":
			http.NotFound(w, r)
		case "/movie/500":
			w.WriteHeader(http.StatusInternalServerError)
		case "/movie/0":
			_, _ = w.Write([]byte(`{"TmdbId": 0}`))
		case "/movie/999":
			_, _ = w.Write([]byte(`{"TmdbId": 0}`))
		case "/movie/imdb/tt0000404":
			http.NotFound(w, r)
		case "/movie/imdb/tt0000500":
			w.WriteHeader(http.StatusInternalServerError)
		case "/movie/imdb/tt0000999":
			_, _ = w.Write([]byte(`[]`))
		case "/search":
			w.WriteHeader(http.StatusBadGateway)
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	svc := New(WithRadarrBase(ts.URL), WithHTTPClient(ts.Client()))

	// TMDB movie URL.
	got, err := svc.SearchMovies(context.Background(), "https://www.themoviedb.org/movie/693134-dune-part-two")
	if err != nil || len(got) != 1 || got[0].TmdbID != 693134 {
		t.Fatalf("tmdb url: %v %+v", err, got)
	}

	// tmdb: 404 and 500.
	got, err = svc.SearchMovies(context.Background(), "tmdb:404")
	if err != nil || len(got) != 0 {
		t.Fatalf("tmdb 404: %v %+v", err, got)
	}
	if _, err := svc.SearchMovies(context.Background(), "tmdb:500"); err == nil {
		t.Fatal("expected error for tmdb:500")
	}

	// imdb: 404 and 500.
	got, err = svc.SearchMovies(context.Background(), "imdb:tt0000404")
	if err != nil || len(got) != 0 {
		t.Fatalf("imdb 404: %v %+v", err, got)
	}
	if _, err := svc.SearchMovies(context.Background(), "imdb:tt0000500"); err == nil {
		t.Fatal("expected error for imdb:tt0000500")
	}

	// Free-text 502 error.
	if _, err := svc.SearchMovies(context.Background(), "dune"); err == nil {
		t.Fatal("expected error for radarr search 502")
	}

	// GetMovieByTMDB / GetMovieByIMDB edge cases.
	if _, err := svc.GetMovieByTMDB(context.Background(), 0); !isNotFound(err) {
		t.Fatalf("expected errNotFound for tmdbID 0, got %v", err)
	}
	if _, err := svc.GetMovieByTMDB(context.Background(), 999); !isNotFound(err) {
		t.Fatalf("expected errNotFound for zero TmdbId payload, got %v", err)
	}
	if _, err := svc.GetMovieByIMDB(context.Background(), "not-an-imdb"); !isNotFound(err) {
		t.Fatalf("expected errNotFound for bad imdb id, got %v", err)
	}
	if _, err := svc.GetMovieByIMDB(context.Background(), "tt0000999"); !isNotFound(err) {
		t.Fatalf("expected errNotFound for empty imdb result, got %v", err)
	}
}

func TestSearchMoviesByPersonEdgeCases(t *testing.T) {
	// Build HTML with >48 movies to verify maxPersonMovies cap.
	var manyLinks strings.Builder
	for i := 1; i <= 52; i++ {
		fmt.Fprintf(&manyLinks, `<a href="/movie/%d-m">M%d</a>`, i, i)
	}

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/person/404":
			http.NotFound(w, r)
		case r.URL.Path == "/person/500":
			w.WriteHeader(http.StatusInternalServerError)
		case r.URL.Path == "/person/2":
			_, _ = w.Write([]byte(`<html><body>no movies here</body></html>`))
		case r.URL.Path == "/person/3":
			_, _ = w.Write([]byte(manyLinks.String()))
		case strings.HasPrefix(r.URL.Path, "/movie/"):
			w.Header().Set("Content-Type", "application/json")
			idStr := strings.TrimPrefix(r.URL.Path, "/movie/")
			_, _ = fmt.Fprintf(w, `{"TmdbId": %s, "Title": "Movie %s"}`, idStr, idStr)
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	svc := New(WithRadarrBase(ts.URL), WithTMDBSiteBase(ts.URL), WithHTTPClient(ts.Client()))

	// personTMDBID <= 0.
	got, err := svc.SearchMoviesByPerson(context.Background(), 0)
	if err != nil || len(got) != 0 {
		t.Fatalf("person 0: %v %+v", err, got)
	}

	// 404 and 500 on person page.
	if _, err := svc.SearchMoviesByPerson(context.Background(), 404); !isNotFound(err) {
		t.Fatalf("expected errNotFound for person 404, got %v", err)
	}
	if _, err := svc.SearchMoviesByPerson(context.Background(), 500); err == nil {
		t.Fatal("expected error for person 500")
	}

	// Empty movie list on person page.
	got, err = svc.SearchMoviesByPerson(context.Background(), 2)
	if err != nil || len(got) != 0 {
		t.Fatalf("person empty: %v %+v", err, got)
	}

	// Capped at maxPersonMovies (48).
	got, err = svc.SearchMoviesByPerson(context.Background(), 3)
	if err != nil || len(got) != maxPersonMovies {
		t.Fatalf("person capped: err=%v len=%d want %d", err, len(got), maxPersonMovies)
	}

	// Canceled context in hydrateMoviesByTMDB.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	got, err = svc.hydrateMoviesByTMDB(ctx, []int{1, 2, 3})
	if err != nil || len(got) != 0 {
		t.Fatalf("canceled hydrate: %v %+v", err, got)
	}

	// Transport error in personMovieIDs.
	errSvc := New(WithTMDBSiteBase("https://tmdb.example"), WithHTTPClient(&http.Client{
		Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return nil, errors.New("network down")
		}),
	}))
	if _, err := errSvc.personMovieIDs(context.Background(), 1); err == nil {
		t.Fatal("expected transport error from personMovieIDs")
	}

	// Invalid URL in personMovieIDs.
	badURLSvc := New(WithTMDBSiteBase("://bad"))
	if _, err := badURLSvc.personMovieIDs(context.Background(), 1); err == nil {
		t.Fatal("expected invalid URL error from personMovieIDs")
	}

	// No matches in extractMovieIDsFromPersonHTML.
	if ids := extractMovieIDsFromPersonHTML([]byte("<html></html>")); ids != nil {
		t.Fatalf("expected nil ids, got %+v", ids)
	}
}

func TestGetJSONAndParsers(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/empty":
			w.WriteHeader(http.StatusOK)
		case "/badjson":
			_, _ = w.Write([]byte("{not-json"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	svc := New(WithHTTPClient(ts.Client()))
	var dest map[string]any

	if err := svc.getJSON(context.Background(), "://bad-url", &dest); err == nil {
		t.Fatal("expected error for bad url")
	}
	if err := svc.getJSON(context.Background(), ts.URL+"/empty", &dest); !isNotFound(err) {
		t.Fatalf("expected errNotFound for empty body, got %v", err)
	}
	if err := svc.getJSON(context.Background(), ts.URL+"/badjson", &dest); err == nil || !strings.Contains(err.Error(), "decode") {
		t.Fatalf("expected decode error, got %v", err)
	}

	errSvc := New(WithHTTPClient(&http.Client{
		Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return nil, errors.New("boom")
		}),
	}))
	if err := errSvc.getJSON(context.Background(), "https://example.com/x", &dest); err == nil {
		t.Fatal("expected transport error")
	}

	// parsePrefixedInt edge cases.
	if _, ok := parsePrefixedInt("tvdb: ", "tvdb:"); ok {
		t.Fatal("expected false for empty slug")
	}
	if _, ok := parsePrefixedInt("tvdb:12 34", "tvdb:"); ok {
		t.Fatal("expected false for space in slug")
	}
	if _, ok := parsePrefixedInt("tvdb:abc", "tvdb:"); ok {
		t.Fatal("expected false for non-int slug")
	}
	if _, ok := parsePrefixedInt("tvdb:-5", "tvdb:"); ok {
		t.Fatal("expected false for negative int")
	}

	// parsePrefixedString edge cases.
	if _, ok := parsePrefixedString("imdb: ", "imdb:"); ok {
		t.Fatal("expected false for empty imdb slug")
	}
	if _, ok := parsePrefixedString("imdb:tt1234567 extra", "imdb:"); ok {
		t.Fatal("expected false for space in imdb slug")
	}

	// normalizeImdbID edge cases.
	if got := normalizeImdbID("  "); got != "" {
		t.Fatalf("empty imdb = %q", got)
	}
	if got := normalizeImdbID("1234567"); got != "tt1234567" {
		t.Fatalf("numeric imdb = %q", got)
	}
	if got := normalizeImdbID("notdigits"); got != "" {
		t.Fatalf("non-digits imdb = %q", got)
	}
	if got := normalizeImdbID("tt123"); got != "" {
		t.Fatalf("short imdb = %q", got)
	}
	if got := normalizeImdbID("TT15239678"); got != "tt15239678" {
		t.Fatalf("valid imdb = %q", got)
	}

	// isNotFound.
	if isNotFound(nil) {
		t.Fatal("nil should not be notFound")
	}
	if !isNotFound(errNotFound) {
		t.Fatal("errNotFound should be notFound")
	}
	if !isNotFound(errors.New("resource not found")) {
		t.Fatal("string containing not found should be notFound")
	}
	if isNotFound(errors.New("other error")) {
		t.Fatal("other error should not be notFound")
	}
}
