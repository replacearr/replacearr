package domain

import "testing"

func TestDefaultAppConfigAndBuiltinQualities(t *testing.T) {
	cfg := DefaultAppConfig()
	if cfg.Host.Port != 8989 || cfg.Host.InstanceName != "Replacearr" {
		t.Fatalf("unexpected default host config: %+v", cfg.Host)
	}
	if len(cfg.QualityDefinitions) == 0 {
		t.Fatal("expected built-in quality definitions")
	}
	if cfg.Security.AuthenticationMethod != "forms" {
		t.Fatalf("expected forms auth, got %q", cfg.Security.AuthenticationMethod)
	}
	if cfg.Subtitles.Languages[0] != "en" {
		t.Fatalf("expected en default subtitle language, got %+v", cfg.Subtitles.Languages)
	}
}

func TestAppConfigNormalize(t *testing.T) {
	cfg := AppConfig{
		Host: HostConfig{
			Port:    0,
			SSLPort: 70000,
		},
		Proxy: ProxyConfig{
			Port: -5,
		},
		IndexerOptions: IndexerOptions{
			RssSyncInterval: -10,
		},
		DelayProfiles: []DelayProfile{
			{ID: 5},
			{ID: 0},
		},
		ReleaseProfiles: []ReleaseProfile{
			{ID: 0},
		},
		Notifications: []NotificationConfig{
			{ID: 0},
		},
		ImportLists: []ImportListConfig{
			{ID: 0},
		},
		MetadataConsumers: []MetadataConsumer{
			{ID: 0},
		},
		RemotePathMappings: []RemotePathMapping{
			{ID: 0},
		},
	}
	cfg.Normalize()

	if cfg.Host.Port != 8989 {
		t.Fatalf("expected default port 8989, got %d", cfg.Host.Port)
	}
	if cfg.Host.SSLPort != 65535 {
		t.Fatalf("expected clamped SSLPort 65535, got %d", cfg.Host.SSLPort)
	}
	if cfg.Proxy.Port != 1 {
		t.Fatalf("expected clamped Proxy.Port 1, got %d", cfg.Proxy.Port)
	}
	if cfg.IndexerOptions.RssSyncInterval != 0 {
		t.Fatalf("expected clamped RssSyncInterval 0, got %d", cfg.IndexerOptions.RssSyncInterval)
	}
	if cfg.Security.AuthenticationMethod != "forms" {
		t.Fatalf("expected forms auth")
	}
	if cfg.Updates.Mechanism != "docker" {
		t.Fatalf("expected docker update mechanism, got %q", cfg.Updates.Mechanism)
	}
	if cfg.Plugins.CatalogURL == "" || cfg.DownloadClientOptions.HostProcNet == "" {
		t.Fatal("expected default catalog URL and HostProcNet")
	}
	if cfg.MediaManagement.UnwantedFileExtensions != ".exe" || cfg.MediaManagement.RecycleBinCleanupDays != 30 {
		t.Fatalf("unexpected media management defaults: %+v", cfg.MediaManagement)
	}
	if cfg.DelayProfiles[1].ID != 6 {
		t.Fatalf("expected assigned ID 6, got %d", cfg.DelayProfiles[1].ID)
	}
	if cfg.ReleaseProfiles[0].ID != 1 || cfg.Notifications[0].ID != 1 || cfg.ImportLists[0].ID != 1 ||
		cfg.MetadataConsumers[0].ID != 1 || cfg.RemotePathMappings[0].ID != 1 {
		t.Fatal("expected missing IDs to be assigned starting at 1")
	}
	if cfg.ReleaseProfiles[0].Required == nil || cfg.ReleaseProfiles[0].Ignored == nil || cfg.ReleaseProfiles[0].Tags == nil {
		t.Fatal("expected non-nil slices on release profile")
	}

	// Test RssSyncInterval upper bound clamp and nil slices normalization.
	empty := AppConfig{IndexerOptions: IndexerOptions{RssSyncInterval: 500}}
	empty.Normalize()
	if empty.IndexerOptions.RssSyncInterval != 120 {
		t.Fatalf("expected upper clamp 120, got %d", empty.IndexerOptions.RssSyncInterval)
	}
	if empty.QualityDefinitions == nil || empty.DelayProfiles == nil || empty.ReleaseProfiles == nil ||
		empty.Notifications == nil || empty.ImportLists == nil || empty.MetadataConsumers == nil ||
		empty.RemotePathMappings == nil || empty.Subtitles.Languages == nil {
		t.Fatal("expected all nil slices initialized")
	}
}

func TestSplitDownloadClientBaseURL(t *testing.T) {
	tests := []struct {
		in       string
		wantHost string
		wantPort int
		wantSSL  bool
	}{
		{"https://qb.local:8443/prefix", "qb.local", 8443, true},
		{"https://qb.local", "qb.local", 443, true},
		{"http://qb.local", "qb.local", 80, false},
		{"qb.local:9091", "qb.local", 9091, false},
		{"ftp://bad", "localhost", 8080, false},
	}
	for _, tc := range tests {
		h, p, ssl := SplitDownloadClientBaseURL(tc.in)
		if h != tc.wantHost || p != tc.wantPort || ssl != tc.wantSSL {
			t.Errorf("SplitDownloadClientBaseURL(%q) = (%q,%d,%v), want (%q,%d,%v)",
				tc.in, h, p, ssl, tc.wantHost, tc.wantPort, tc.wantSSL)
		}
	}
}
