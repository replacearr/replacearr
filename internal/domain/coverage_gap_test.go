package domain

import (
	"strings"
	"testing"
	"time"
)

func TestSearchRemainingBranches(t *testing.T) {
	now := time.Date(2024, 6, 15, 12, 0, 0, 0, time.UTC)

	if SeasonFullyAired(nil, 0, now) {
		t.Fatal("non-positive season")
	}
	if SeasonFullyAired([]Episode{{SeasonNumber: 1, EpisodeNumber: 1}}, 1, now) {
		t.Fatal("undated season is not fully aired")
	}
	if !SeasonFullyAired([]Episode{{SeasonNumber: 1, EpisodeNumber: 1, AirDate: "2020-01-02"}}, 1, now) {
		t.Fatal("AirDate should count as aired")
	}
	if SeasonFullyAired([]Episode{{SeasonNumber: 1, EpisodeNumber: 1, AirDate: "not-a-date"}}, 1, now) {
		t.Fatal("bad AirDate should be ignored")
	}

	if PreferSeasonPackQuery(Series{Status: "continuing"}, nil, 0, now) {
		t.Fatal("season 0 should not prefer a pack")
	}
	if PreferSeasonPackQuery(Series{Status: "ENDED"}, nil, 0, now) != true {
		t.Fatal("ended status should prefer a pack")
	}
	if FormatSeasonEpisodeToken(0, 4) != "" || FormatSeasonEpisodeToken(3, 0) != "S03" {
		t.Fatalf("tokens %q %q", FormatSeasonEpisodeToken(0, 4), FormatSeasonEpisodeToken(3, 0))
	}
	if SynthesizeSeasonAliases("  ", 2) != nil || SynthesizeSeasonAliases("Show", 0) != nil {
		t.Fatal("expected no season aliases")
	}
	if BuildTVSearchVariants("  ", nil, nil, 1, 1, false, now) != nil {
		t.Fatal("blank title")
	}

	s1, s2 := 1, 2
	aliases := []SeriesAlias{
		{Title: "  "},
		{Title: "Show"},
		{Title: "Alias"},
		{Title: " alias "},
		{Title: "Other Season", SeasonNumber: &s2},
		{Title: "Show S01 Alias", SeasonNumber: &s1},
	}
	eps := []Episode{
		{SeasonNumber: 1, EpisodeNumber: 0, AirDateUtc: now.Add(-time.Hour)},
		{SeasonNumber: 9, EpisodeNumber: 1, AirDateUtc: now.Add(-time.Hour)},
		{SeasonNumber: 1, EpisodeNumber: 1, AirDate: "bad-date"},
	}
	for i := 1; i <= 25; i++ {
		eps = append(eps, Episode{
			SeasonNumber:  1,
			EpisodeNumber: i,
			AirDateUtc:    now.Add(-48 * time.Hour),
		})
	}
	vars := BuildTVSearchVariants("Show", aliases, eps, 1, 0, false, now)
	seenAlias := map[string]int{}
	epCount := 0
	foundSeasonAlias := false
	for _, v := range vars {
		seenAlias[v.Query]++
		if v.Episode > 0 {
			epCount++
		}
		if v.Query == "Show S01 Alias" && v.Season == 0 && v.Episode == 0 {
			foundSeasonAlias = true
		}
		if strings.EqualFold(v.Query, "Other Season") {
			t.Fatal("mismatched season alias should be skipped")
		}
	}
	if seenAlias["Alias S01"] != 1 {
		t.Fatalf("duplicate alias should collapse, got %+v", vars)
	}
	if !foundSeasonAlias {
		t.Fatalf("missing season alias: %+v", vars)
	}
	if epCount != MaxEpisodeSearchFallbacks {
		t.Fatalf("episode fallbacks = %d", epCount)
	}

	musicDup := BuildMusicSearchQueries("Radiohead", "OK Computer", "radiohead ok computer")
	if len(musicDup) != 2 {
		t.Fatalf("music dup: %#v", musicDup)
	}
	if got := BuildMusicSearchQueries("Artist", "", "Fallback"); len(got) != 2 || got[0] != "Artist" {
		t.Fatalf("artist only: %#v", got)
	}
	if got := BuildMusicSearchQueries("", "Album", ""); len(got) != 1 || got[0] != "Album" {
		t.Fatalf("album only: %#v", got)
	}
	if got := BuildMusicSearchQueries(" ", " ", " "); got != nil {
		t.Fatalf("blank music: %#v", got)
	}

	if got := BuildBookSearchQueries("", "Title"); len(got) != 1 || got[0] != "Title" {
		t.Fatalf("title only: %#v", got)
	}
	if got := BuildBookSearchQueries("Author", ""); len(got) != 1 || got[0] != "Author" {
		t.Fatalf("author only: %#v", got)
	}
	if got := BuildBookSearchQueries(" ", " "); got != nil {
		t.Fatalf("blank book: %#v", got)
	}
	both := BuildBookSearchQueries("Author", "Title")
	if len(both) != 2 {
		t.Fatalf("book both: %#v", both)
	}
}

func TestModelAndSettingsRemainingBranches(t *testing.T) {
	if ProtocolForDownloadClientImplementation("Deluge", "usenet") != "torrent" {
		t.Fatal("deluge")
	}
	if ProtocolForDownloadClientImplementation("  CustomClient ", "usenet") != "torrent" {
		t.Fatal("unknown implementation")
	}
	if ProtocolForDownloadClientImplementation(" Plugin ", "USENET") != "usenet" {
		t.Fatal("plugin usenet")
	}

	for _, raw := range []string{"http://%", "http://%", "http://a b"} {
		if _, err := NormalizeDownloadClientBaseURL(raw); err == nil {
			t.Fatalf("expected parse error for %q", raw)
		}
	}
	if _, err := NormalizeDownloadClientBaseURL("http://"); err == nil {
		t.Fatal("expected empty host")
	}
	if _, err := NormalizeDownloadClientBaseURL("http:///missing-host"); err == nil {
		t.Fatal("expected empty host path")
	}
	host, port, ssl := SplitDownloadClientBaseURL("http://:8080")
	if host != "localhost" || port != 8080 || ssl {
		t.Fatalf("empty hostname split: %s %d %v", host, port, ssl)
	}

	rule := BruteForceRule{MaxAttempts: 5000, LockoutMinutes: 99999}
	rule.Normalize()
	if rule.MaxAttempts != 1000 || rule.LockoutMinutes != 10080 {
		t.Fatalf("brute clamp: %+v", rule)
	}

	cfg := AppConfig{
		DelayProfiles: []DelayProfile{{ID: 2, Tags: []int64{9}}},
		ReleaseProfiles: []ReleaseProfile{{
			ID:       3,
			Required: []string{"x"},
			Ignored:  []string{"y"},
			Tags:     []int64{4},
		}},
		Notifications: []NotificationConfig{{ID: 1, Tags: []int64{1}}},
		ImportLists:   []ImportListConfig{{ID: 1, Tags: []int64{1}}},
		Security: SecurityConfig{BruteForce: BruteForceConfig{
			Login: BruteForceRule{MaxAttempts: 5000, LockoutMinutes: 99999},
			API:   BruteForceRule{MaxAttempts: 1, LockoutMinutes: 1},
		}},
	}
	cfg.Normalize()
	if cfg.Security.BruteForce.Login.MaxAttempts != 1000 || cfg.Security.BruteForce.Login.LockoutMinutes != 10080 {
		t.Fatalf("login brute: %+v", cfg.Security.BruteForce.Login)
	}
	if len(cfg.DelayProfiles[0].Tags) != 1 || cfg.DelayProfiles[0].Tags[0] != 9 {
		t.Fatalf("tags not preserved: %+v", cfg.DelayProfiles[0].Tags)
	}
	if len(cfg.ReleaseProfiles[0].Required) != 1 || cfg.ReleaseProfiles[0].Required[0] != "x" {
		t.Fatalf("required not preserved: %+v", cfg.ReleaseProfiles[0].Required)
	}
	if cfg.ReleaseProfiles[0].ID != 3 || cfg.DelayProfiles[0].ID != 2 {
		t.Fatal("existing ids should stay")
	}
}
