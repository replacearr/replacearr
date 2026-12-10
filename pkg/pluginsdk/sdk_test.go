package pluginsdk

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
)

type stubPlugin struct {
	configured map[string]any
	notified   []string
	webhooks   int
}

func (s *stubPlugin) Manifest() Manifest {
	return Manifest{
		ID:          "stub-plugin",
		Name:        "Stub Plugin",
		Version:     "1.0.0",
		Author:      "Test",
		Description: "Stub plugin for SDK unit tests",
		Types: []PluginType{
			PluginTypeIndexer,
			PluginTypeDownloadClient,
			PluginTypeMetadata,
			PluginTypeNotification,
		},
		ConfigSchema: []ConfigFieldSchema{
			{Name: "api_key", Label: "API Key", Type: "password", Required: true},
			{Name: "inbound_webhook_secret", Label: "Secret", Type: "password"},
		},
		InboundWebhooks: []InboundWebhookSpec{{
			SecretSetting: "inbound_webhook_secret",
			PathAliases:   []string{"stub"},
		}},
	}
}

func (s *stubPlugin) Configure(settings map[string]any) error {
	s.configured = settings
	return nil
}

func (s *stubPlugin) Search(_ context.Context, req SearchRequest) ([]Release, error) {
	return []Release{
		{
			Guid:        "guid-1",
			Title:       req.Query + ".1080p.WEB-DL",
			Protocol:    "torrent",
			Size:        1024 * 1024 * 1500,
			Seeders:     42,
			Peers:       50,
			PublishDate: "2026-10-23T12:00:00Z",
			DownloadURL: "magnet:?xt=urn:btih:12345",
			InfoURL:     "https://example.local/details/1",
			Categories:  []int{2000, 5000},
			Quality:     "WEBDL-1080p",
		},
	}, nil
}

func (s *stubPlugin) EnqueueDownload(_ context.Context, title, _, _ string) (string, error) {
	return "dl-" + title, nil
}

func (s *stubPlugin) LookupMedia(_ context.Context, mediaType, query string) ([]map[string]any, error) {
	return []map[string]any{
		{"mediaType": mediaType, "title": query, "year": 2026},
	}, nil
}

func (s *stubPlugin) Notify(_ context.Context, eventType string, _ map[string]any) error {
	s.notified = append(s.notified, eventType)
	return nil
}

func (s *stubPlugin) HandleWebhook(_ context.Context, _ WebhookRequest) (*WebhookResult, error) {
	s.webhooks++
	return &WebhookResult{
		Status: 204,
		Events: []WebhookEvent{{EventType: EventJellyfinPickedUp, Payload: map[string]any{"ok": true}}},
	}, nil
}

func TestServeIOAllMethods(t *testing.T) {
	p := &stubPlugin{}

	requests := []string{
		`{"id":1,"method":"manifest"}`,
		`{"id":2,"method":"configure","params":{"api_key":"secret123"}}`,
		`{"id":3,"method":"search","params":{"query":"Severance","type":"tvsearch","season":2,"episode":1}}`,
		`{"id":4,"method":"enqueue_download","params":{"title":"Severance.S02E01","downloadUrl":"magnet:?xt=1","protocol":"torrent"}}`,
		`{"id":5,"method":"lookup_media","params":{"mediaType":"tv","query":"Severance"}}`,
		`{"id":6,"method":"notify","params":{"eventType":"download.started","payload":{"title":"Severance"}}}`,
		`{"id":7,"method":"handle_webhook","params":{"slug":"","body":"{\"Name\":\"x\"}"}}`,
		`{"id":8,"method":"health"}`,
	}

	in := strings.NewReader(strings.Join(requests, "\n") + "\n")
	var out bytes.Buffer

	if err := ServeIO(context.Background(), p, in, &out); err != nil {
		t.Fatalf("ServeIO failed: %v", err)
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != len(requests) {
		t.Fatalf("expected %d responses, got %d: %s", len(requests), len(lines), out.String())
	}

	for i, line := range lines {
		var resp RPCResponse
		if err := json.Unmarshal([]byte(line), &resp); err != nil {
			t.Fatalf("unmarshal response %d: %v", i+1, err)
		}
		if resp.Error != "" {
			t.Fatalf("unexpected error on request %d: %s", i+1, resp.Error)
		}
		if resp.ID != int64(i+1) {
			t.Fatalf("expected ID %d, got %d", i+1, resp.ID)
		}
	}

	if p.configured["api_key"] != "secret123" {
		t.Fatalf("expected configured api_key='secret123', got %v", p.configured)
	}
	if len(p.notified) != 1 || p.notified[0] != EventDownloadStarted {
		t.Fatalf("expected %s notification, got %v", EventDownloadStarted, p.notified)
	}
	if p.webhooks != 1 {
		t.Fatalf("expected 1 handle_webhook call, got %d", p.webhooks)
	}
}

type minimalPlugin struct {
	configureErr error
}

func (m *minimalPlugin) Manifest() Manifest {
	return Manifest{ID: "min", Name: "Minimal", Version: "0.1.0"}
}

func (m *minimalPlugin) Configure(_ map[string]any) error {
	return m.configureErr
}

type fullErrorAndNilPlugin struct {
	stubPlugin
	proxyURL     string
	searchErr    error
	searchNil    bool
	enqueueErr   error
	lookupErr    error
	lookupNil    bool
	lookupBadVal bool
	notifyErr    error
	webhookErr   error
	webhookNil   bool
}

func (f *fullErrorAndNilPlugin) ProxyURL() string { return f.proxyURL }

func (f *fullErrorAndNilPlugin) Search(_ context.Context, _ SearchRequest) ([]Release, error) {
	if f.searchErr != nil {
		return nil, f.searchErr
	}
	if f.searchNil {
		return nil, nil
	}
	return []Release{}, nil
}

func (f *fullErrorAndNilPlugin) EnqueueDownload(_ context.Context, _, _, _ string) (string, error) {
	if f.enqueueErr != nil {
		return "", f.enqueueErr
	}
	return "id-1", nil
}

func (f *fullErrorAndNilPlugin) LookupMedia(_ context.Context, _, _ string) ([]map[string]any, error) {
	if f.lookupErr != nil {
		return nil, f.lookupErr
	}
	if f.lookupNil {
		return nil, nil
	}
	if f.lookupBadVal {
		return []map[string]any{{"bad": make(chan int)}}, nil
	}
	return []map[string]any{}, nil
}

func (f *fullErrorAndNilPlugin) Notify(_ context.Context, _ string, _ map[string]any) error {
	return f.notifyErr
}

func (f *fullErrorAndNilPlugin) HandleWebhook(_ context.Context, _ WebhookRequest) (*WebhookResult, error) {
	if f.webhookErr != nil {
		return nil, f.webhookErr
	}
	if f.webhookNil {
		return nil, nil
	}
	return &WebhookResult{Status: 200}, nil
}

type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, context.DeadlineExceeded }

type errWriter struct{}

func (errWriter) Write([]byte) (int, error) { return 0, context.DeadlineExceeded }

func TestServeIOErrorsAndMissingCapabilities(t *testing.T) {
	min := &minimalPlugin{configureErr: context.Canceled}

	requests := []string{
		"",
		"   ",
		"{not-json",
		`{"id":1,"method":"configure","params":"not-an-object"}`,
		`{"id":2,"method":"configure","params":{"settings":{"k":"v"}}}`,
		`{"id":3,"method":"search"}`,
		`{"id":4,"method":"enqueue_download"}`,
		`{"id":5,"method":"lookup_media"}`,
		`{"id":6,"method":"notify"}`,
		`{"id":7,"method":"proxy_url"}`,
		`{"id":8,"method":"handle_webhook"}`,
		`{"id":9,"method":"nonexistent"}`,
	}

	var out bytes.Buffer
	if err := ServeIO(context.Background(), min, strings.NewReader(strings.Join(requests, "\n")+"\n"), &out); err != nil {
		t.Fatalf("ServeIO: %v", err)
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	// 10 non-empty requests -> 10 error responses.
	if len(lines) != 10 {
		t.Fatalf("expected 10 responses, got %d: %s", len(lines), out.String())
	}
	for i, line := range lines {
		var resp RPCResponse
		if err := json.Unmarshal([]byte(line), &resp); err != nil {
			t.Fatalf("unmarshal %d: %v", i, err)
		}
		if resp.Error == "" {
			t.Fatalf("expected error on response %d: %+v", i, resp)
		}
	}
}

func TestServeIOAllCapabilityEdgeCases(t *testing.T) {
	p := &fullErrorAndNilPlugin{
		proxyURL:   "http://proxy:8080",
		searchNil:  true,
		lookupNil:  true,
		webhookNil: true,
	}

	// Happy paths: nested configure, proxy_url, nil slice/result defaults.
	requests := []string{
		`{"id":1,"method":"configure","params":{"settings":{"token":"abc"}}}`,
		`{"id":2,"method":"proxy_url"}`,
		`{"id":3,"method":"search","params":{"query":"q"}}`,
		`{"id":4,"method":"lookup_media","params":{"mediaType":"tv","query":"q"}}`,
		`{"id":5,"method":"handle_webhook","params":{"slug":"s"}}`,
	}
	var out bytes.Buffer
	if err := ServeIO(context.Background(), p, strings.NewReader(strings.Join(requests, "\n")+"\n"), &out); err != nil {
		t.Fatalf("ServeIO happy: %v", err)
	}
	if p.configured["token"] != "abc" {
		t.Fatalf("expected unwrapped settings token=abc, got %v", p.configured)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != len(requests) {
		t.Fatalf("got %d lines, want %d", len(lines), len(requests))
	}
	var proxyResp RPCResponse
	_ = json.Unmarshal([]byte(lines[1]), &proxyResp)
	if !strings.Contains(string(proxyResp.Result), "http://proxy:8080") {
		t.Fatalf("unexpected proxy result: %s", proxyResp.Result)
	}
	var whResp RPCResponse
	_ = json.Unmarshal([]byte(lines[4]), &whResp)
	if !strings.Contains(string(whResp.Result), `"status":204`) {
		t.Fatalf("expected default status 204, got %s", whResp.Result)
	}

	// Invalid params & handler errors for every capability.
	p.searchErr = context.Canceled
	p.enqueueErr = context.Canceled
	p.lookupErr = context.Canceled
	p.notifyErr = context.Canceled
	p.webhookErr = context.Canceled

	errReqs := []string{
		`{"id":10,"method":"search","params":"bad"}`,
		`{"id":11,"method":"search","params":{"query":"q"}}`,
		`{"id":12,"method":"enqueue_download","params":"bad"}`,
		`{"id":13,"method":"enqueue_download","params":{"title":"t"}}`,
		`{"id":14,"method":"lookup_media","params":"bad"}`,
		`{"id":15,"method":"lookup_media","params":{"query":"q"}}`,
		`{"id":16,"method":"notify","params":"bad"}`,
		`{"id":17,"method":"notify","params":{"eventType":"e"}}`,
		`{"id":18,"method":"handle_webhook","params":"bad"}`,
		`{"id":19,"method":"handle_webhook","params":{"slug":"s"}}`,
	}
	out.Reset()
	if err := ServeIO(context.Background(), p, strings.NewReader(strings.Join(errReqs, "\n")+"\n"), &out); err != nil {
		t.Fatalf("ServeIO errors: %v", err)
	}
	errLines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(errLines) != len(errReqs) {
		t.Fatalf("got %d lines, want %d", len(errLines), len(errReqs))
	}
	for i, line := range errLines {
		var resp RPCResponse
		_ = json.Unmarshal([]byte(line), &resp)
		if resp.Error == "" {
			t.Fatalf("expected error on line %d: %s", i, line)
		}
	}

	// Unmarshalable result triggers marshal result error.
	p.lookupErr = nil
	p.lookupNil = false
	p.lookupBadVal = true
	out.Reset()
	if err := ServeIO(context.Background(), p, strings.NewReader(`{"id":20,"method":"lookup_media","params":{}}`+"\n"), &out); err != nil {
		t.Fatalf("ServeIO marshal error: %v", err)
	}
	if !strings.Contains(out.String(), "marshal result:") {
		t.Fatalf("expected marshal result error, got %s", out.String())
	}

	// Failing writer returns encode response error.
	if err := ServeIO(context.Background(), p, strings.NewReader(`{"id":21,"method":"health"}`+"\n"), errWriter{}); err == nil {
		t.Fatal("expected encode response error")
	}

	// Failing reader returns scanner error.
	if err := ServeIO(context.Background(), p, errReader{}, &out); err == nil {
		t.Fatal("expected reader error")
	}
}
