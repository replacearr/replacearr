package plugincatalog

import "testing"

func TestParseGitHubPluginURL_Cases(t *testing.T) {
	tests := []struct {
		name      string
		raw       string
		wantOwner string
		wantRepo  string
		wantTag   string
		wantErr   bool
	}{
		{
			name:    "empty",
			raw:     "   ",
			wantErr: true,
		},
		{
			name:      "shorthand with .git",
			raw:       "replacearr/plugin-demo.git",
			wantOwner: "replacearr",
			wantRepo:  "plugin-demo",
		},
		{
			name:      "no scheme github.com",
			raw:       "github.com/replacearr/plugin-demo",
			wantOwner: "replacearr",
			wantRepo:  "plugin-demo",
		},
		{
			name:      "www host with query tag without v",
			raw:       "https://www.github.com/replacearr/plugin-demo.git?tag=1.2.3",
			wantOwner: "replacearr",
			wantRepo:  "plugin-demo",
			wantTag:   "v1.2.3",
		},
		{
			name:      "releases download url",
			raw:       "https://github.com/replacearr/plugin-demo/releases/download/v2.0.1/plugin.json",
			wantOwner: "replacearr",
			wantRepo:  "plugin-demo",
			wantTag:   "v2.0.1",
		},
		{
			name:    "missing repo segment",
			raw:     "https://github.com/replacearr",
			wantErr: true,
		},
		{
			name:    "invalid url syntax",
			raw:     "https://github.com/replacearr/plugin\x7f",
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			owner, repo, tag, err := ParseGitHubPluginURL(tc.raw)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error for %q, got %s/%s tag=%q", tc.raw, owner, repo, tag)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error for %q: %v", tc.raw, err)
			}
			if owner != tc.wantOwner || repo != tc.wantRepo || tag != tc.wantTag {
				t.Fatalf("got %s/%s tag=%q, want %s/%s tag=%q", owner, repo, tag, tc.wantOwner, tc.wantRepo, tc.wantTag)
			}
		})
	}
}

func TestNormalizeTag(t *testing.T) {
	if got := normalizeTag("  "); got != "" {
		t.Fatalf("empty tag: got %q", got)
	}
	if got := normalizeTag("1.0.0"); got != "v1.0.0" {
		t.Fatalf("numeric tag: got %q", got)
	}
	if got := normalizeTag("v1.0.0"); got != "v1.0.0" {
		t.Fatalf("v-prefixed tag: got %q", got)
	}
	if got := normalizeTag("nightly"); got != "nightly" {
		t.Fatalf("non-numeric tag: got %q", got)
	}
}
