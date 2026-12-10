package metadata

import (
	"testing"
	"time"
)

func TestMapSeriesFull(t *testing.T) {
	rage := 101
	maze := 202
	rt := 45
	absEp := 12

	show := skyHookShow{
		TvdbID:     12345,
		Title:      "Example Show",
		FirstAired: "not-a-date",
		Status:     "",
		Runtime:    &rt,
		TvRageID:   &rage,
		TvMazeID:   &maze,
		TimeOfDay:  &skyHookTimeOfDay{Hours: 21, Minutes: 30},
		Images: []skyHookImage{
			{CoverType: "Poster", URL: ""},
			{CoverType: "Banner", URL: "https://example.com/banner.jpg"},
		},
		Seasons: []skyHookSeason{
			{SeasonNumber: 0, Title: "Specials"},
			{SeasonNumber: 1, Title: "Season One"},
			{SeasonNumber: 1, Title: "Duplicate Season"},
		},
		AlternativeTitles: []skyHookAltTitle{
			{Title: "Example Show"},
			{Title: "Alt Name"},
			{Title: "Alt Name"},
			{Title: "   "},
		},
		Episodes: []skyHookEpisode{
			{
				TvdbID:                1,
				SeasonNumber:          0,
				EpisodeNumber:         1,
				AbsoluteEpisodeNumber: &absEp,
				Title:                 "Pilot Special",
				AirDateUtc:            "bad-date",
			},
		},
	}

	got := mapSeries(show)
	if got.Status != "continuing" || got.Ended {
		t.Fatalf("status=%q ended=%v", got.Status, got.Ended)
	}
	if got.AirTime != "21:30" || got.TvRageID != 101 || got.TvMazeID != 202 || got.TitleSlug != "12345" {
		t.Fatalf("unexpected series fields: %+v", got)
	}
	if len(got.Images) != 1 || got.Images[0].CoverType != "banner" {
		t.Fatalf("images = %+v", got.Images)
	}
	if len(got.Seasons) != 2 || got.Seasons[0].Monitored || !got.Seasons[1].Monitored {
		t.Fatalf("seasons = %+v", got.Seasons)
	}

	eps := mapSkyHookEpisodes(show.Episodes)
	if len(eps) != 1 || eps[0].AbsoluteEpisodeNum != 12 || eps[0].Monitored {
		t.Fatalf("episodes = %+v", eps)
	}
	if mapSkyHookEpisodes(nil) != nil {
		t.Fatal("expected nil for empty episodes")
	}
	if mapSkyHookImages(nil) != nil {
		t.Fatal("expected nil for empty skyhook images")
	}
	if mapSkyHookSeasons(nil) != nil {
		t.Fatal("expected nil for empty seasons")
	}

	aliases := mapSeriesAliases(show)
	altCount := 0
	for _, a := range aliases {
		if a.Title == "Alt Name" {
			altCount++
		}
	}
	if altCount != 1 {
		t.Fatalf("expected deduplicated Alt Name once, got %d in %+v", altCount, aliases)
	}
}

func TestMapMovieFull(t *testing.T) {
	inCinema := time.Date(2024, 3, 1, 0, 0, 0, 0, time.UTC)
	phys := time.Date(2024, 5, 14, 0, 0, 0, 0, time.UTC)
	dig := time.Date(2024, 4, 16, 0, 0, 0, 0, time.UTC)

	mv := radarrMovie{
		TmdbID:          42,
		Title:           "Full Movie",
		Status:          "",
		InCinema:        &inCinema,
		PhysicalRelease: &phys,
		DigitalRelease:  &dig,
		Collection:      &radarrCollection{TmdbID: 7, Name: "Saga"},
		Certifications: []radarrCertification{
			{Country: "DE", Certification: "12"},
			{Country: "GB", Certification: "12A"},
			{Country: "US", Certification: "PG-13"},
		},
		Images: []radarrImage{
			{CoverType: "Poster", URL: ""},
			{CoverType: "Fanart", URL: "https://example.com/fanart.jpg"},
		},
		MovieRatings: &radarrMovieRatings{
			Tmdb:           &radarrRating{Count: 100, Value: 8.1, Type: "user"},
			Imdb:           &radarrRating{Count: 200, Value: 8.4, Type: "user"},
			Metacritic:     &radarrRating{Count: 50, Value: 79, Type: "critic"},
			RottenTomatoes: &radarrRating{Count: 300, Value: 92, Type: "critic"},
			Trakt:          nil,
		},
		AlternativeTitles: []radarrAltTitle{
			{Title: "   ", Language: "en"},
			{Title: "Alt One", Type: "official", Language: "en"},
			{Title: "alt one", Type: "dup", Language: "EN"},
			{Title: "Alt One", Type: "french", Language: "fr"},
		},
		Credits: &radarrCredits{
			Cast: []radarrPerson{
				{Name: "  "},
				{
					Name:      "Actor One",
					Order:     1,
					Character: "Hero",
					TmdbID:    500,
					Images:    []radarrImage{{CoverType: "Headshot", URL: "https://example.com/h.jpg"}},
				},
			},
			Crew: []radarrPerson{},
		},
	}

	got := mapMovie(mv)
	if got.Status != "released" || got.TitleSlug != "42" || got.Certification != "PG-13" {
		t.Fatalf("unexpected movie fields: %+v", got)
	}
	if got.Collection == nil || got.Collection.TmdbID != 7 || got.InCinemas == "" || got.PhysicalRelease == "" || got.DigitalRelease == "" {
		t.Fatalf("missing collection or dates: %+v", got)
	}
	if got.Ratings.Tmdb == nil || got.Ratings.Imdb == nil || got.Ratings.Trakt != nil {
		t.Fatalf("ratings = %+v", got.Ratings)
	}
	if len(got.AlternateTitles) != 2 {
		t.Fatalf("alt titles = %+v", got.AlternateTitles)
	}
	if len(got.Credits.Cast) != 1 || got.Credits.Cast[0].Name != "Actor One" || len(got.Credits.Crew) != 0 {
		t.Fatalf("credits = %+v", got.Credits)
	}
	if mapRadarrImages(nil) != nil {
		t.Fatal("expected nil for empty radarr images")
	}
}

func TestPickCertification(t *testing.T) {
	if got := pickCertification(nil); got != "" {
		t.Fatalf("nil certs = %q", got)
	}
	if got := pickCertification([]radarrCertification{
		{Country: "DE", Certification: "16"},
		{Country: "AU", Certification: "M"},
	}); got != "M" {
		t.Fatalf("prefer AU = %q", got)
	}
	if got := pickCertification([]radarrCertification{
		{Country: "FR", Certification: "U"},
	}); got != "U" {
		t.Fatalf("fallback FR = %q", got)
	}
	if got := pickCertification([]radarrCertification{
		{Country: "US", Certification: "   "},
	}); got != "" {
		t.Fatalf("blank cert = %q", got)
	}
}

func TestNormalizeCoverTypeAndFormatAirTime(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"Poster", "poster"},
		{"banner", "banner"},
		{"fanart", "fanart"},
		{"background", "fanart"},
		{"clearlogo", "clearlogo"},
		{"logo", "clearlogo"},
		{"headshot", "headshot"},
		{"", "poster"},
		{"Screenshot", "screenshot"},
	}
	for _, tc := range cases {
		if got := normalizeCoverType(tc.in); got != tc.want {
			t.Errorf("normalizeCoverType(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	if got := formatAirTime(-1, -5); got != "00:00" {
		t.Fatalf("formatAirTime(-1,-5) = %q", got)
	}
	if got := formatAirTime(9, 5); got != "09:05" {
		t.Fatalf("formatAirTime(9,5) = %q", got)
	}
}
