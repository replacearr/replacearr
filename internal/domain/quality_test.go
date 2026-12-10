package domain

import "testing"

func TestInferReleaseQuality(t *testing.T) {
	tests := []struct {
		sceneName string
		path      string
		want      string
	}{
		{"Movie.2024.2160p.UHD.BluRay.REMUX.mkv", "", "Bluray-2160p Remux"},
		{"Movie.2024.1080p.BluRay.REMUX.mkv", "", "Bluray-1080p Remux"},
		{"Movie.2024.2160p.Blu-Ray.x265", "", "Bluray-2160p"},
		{"Movie.2024.1080p.BDRip.x264", "", "Bluray-1080p"},
		{"Movie.2024.720p.BluRay.x264", "", "Bluray-720p"},
		{"Show.S01E01.2160p.WEBRip", "", "WEBRip-2160p"},
		{"Show.S01E01.1080p.WEB-Rip", "", "WEBRip-1080p"},
		{"Show.S01E01.720p.WEBRip", "", "WEBRip-720p"},
		{"Show.S01E01.2160p.WEB-DL", "", "WEBDL-2160p"},
		{"Show.S01E01.1080p.WEBDL", "", "WEBDL-1080p"},
		{"Show.S01E01.720p.WEB.DL", "", "WEBDL-720p"},
		{"Show.S01E01.1080p.HDTV", "", "HDTV-1080p"},
		{"Show.S01E01.720p.HDTV", "", "HDTV-720p"},
		{"", "/data/Movies/Title.4K.mkv", "2160p"},
		{"", "/data/Movies/Title.UHD.mkv", "2160p"},
		{"", "/data/Movies/Title.1080p.mkv", "1080p"},
		{"", "/data/Movies/Title.720p.mkv", "720p"},
		{"", "/data/Movies/Title.480p.mkv", "480p"},
		{"Plain.Title", "/data/Movies/Plain.mkv", "Unknown"},
	}

	for _, tc := range tests {
		if got := InferReleaseQuality(tc.sceneName, tc.path); got != tc.want {
			t.Errorf("InferReleaseQuality(%q, %q) = %q, want %q", tc.sceneName, tc.path, got, tc.want)
		}
	}
}
