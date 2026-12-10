package pluginhost

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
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

// --- Built-in test fakes ---

type fakeProxyPlugin struct {
	id       string
	proxyURL string
	cfgErr   error
}

func (f *fakeProxyPlugin) Manifest() pluginsdk.Manifest {
	return pluginsdk.Manifest{
		ID:    f.id,
		Name:  f.id,
		Types: []pluginsdk.PluginType{pluginsdk.PluginTypeNetworkProxy},
	}
}
func (f *fakeProxyPlugin) Configure(_ map[string]any) error { return f.cfgErr }
func (f *fakeProxyPlugin) ProxyURL() string                 { return f.proxyURL }

type fakeDownloadPlugin struct {
	id         string
	items      []pluginsdk.DownloadItem
	listErr    error
	enqueueID  string
	enqueueErr error
}

func (f *fakeDownloadPlugin) Manifest() pluginsdk.Manifest {
	return pluginsdk.Manifest{
		ID:    f.id,
		Name:  f.id,
		Types: []pluginsdk.PluginType{pluginsdk.PluginTypeDownloadClient},
	}
}
func (f *fakeDownloadPlugin) Configure(_ map[string]any) error { return nil }
func (f *fakeDownloadPlugin) ListDownloads(_ context.Context) ([]pluginsdk.DownloadItem, error) {
	return f.items, f.listErr
}
func (f *fakeDownloadPlugin) EnqueueDownload(_ context.Context, _, _, _ string) (string, error) {
	return f.enqueueID, f.enqueueErr
}

type fakeWebhookPlugin struct {
	id      string
	aliases []string
	slug    string
	res     *pluginsdk.WebhookResult
	err     error
	lastReq pluginsdk.WebhookRequest
}

func (f *fakeWebhookPlugin) Manifest() pluginsdk.Manifest {
	return pluginsdk.Manifest{
		ID:    f.id,
		Name:  f.id,
		Types: []pluginsdk.PluginType{pluginsdk.PluginTypeNotification},
		InboundWebhooks: []pluginsdk.InboundWebhookSpec{
			{
				Slug:          f.slug,
				SecretSetting: "webhookSecret",
				PathAliases:   f.aliases,
			},
			{
				// Missing SecretSetting should be ignored by ResolveInboundWebhook.
				Slug: "no-secret",
			},
		},
	}
}
func (f *fakeWebhookPlugin) Configure(_ map[string]any) error { return nil }
func (f *fakeWebhookPlugin) HandleWebhook(_ context.Context, req pluginsdk.WebhookRequest) (*pluginsdk.WebhookResult, error) {
	f.lastReq = req
	return f.res, f.err
}

type fakeBrokenPlugin struct {
	id       string
	types    []pluginsdk.PluginType
	cfgErr   error
	webhooks []pluginsdk.InboundWebhookSpec
}

func (f *fakeBrokenPlugin) Manifest() pluginsdk.Manifest {
	return pluginsdk.Manifest{
		ID:              f.id,
		Name:            f.id,
		Types:           f.types,
		InboundWebhooks: f.webhooks,
	}
}
func (f *fakeBrokenPlugin) Configure(_ map[string]any) error { return f.cfgErr }

type fakeErrNotifier struct {
	id     string
	cfgErr error
	err    error
}

func (f *fakeErrNotifier) Manifest() pluginsdk.Manifest {
	return pluginsdk.Manifest{
		ID:    f.id,
		Name:  f.id,
		Types: []pluginsdk.PluginType{pluginsdk.PluginTypeNotification},
	}
}
func (f *fakeErrNotifier) Configure(_ map[string]any) error { return f.cfgErr }
func (f *fakeErrNotifier) Notify(_ context.Context, _ string, _ map[string]any) error {
	return f.err
}

type fakeIndexerPlugin struct {
	id       string
	releases []pluginsdk.Release
	err      error
}

func (f *fakeIndexerPlugin) Manifest() pluginsdk.Manifest {
	return pluginsdk.Manifest{
		ID:    f.id,
		Name:  "Fake Indexer",
		Types: []pluginsdk.PluginType{pluginsdk.PluginTypeIndexer},
	}
}
func (f *fakeIndexerPlugin) Configure(_ map[string]any) error { return nil }
func (f *fakeIndexerPlugin) Search(_ context.Context, _ pluginsdk.SearchRequest) ([]pluginsdk.Release, error) {
	return f.releases, f.err
}

func openTestManager(t *testing.T) (*Manager, *db.Store, string) {
	t.Helper()
	tmpDir := t.TempDir()
	store, err := db.Open(filepath.Join(tmpDir, "test.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	pluginDir := filepath.Join(tmpDir, "plugins")
	mgr := NewManager(store, pluginDir, "")
	t.Cleanup(mgr.StopAll)
	return mgr, store, pluginDir
}

func writeScriptPlugin(t *testing.T, dir, name, body string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

// --- Tests ---

func TestBrowserNotificationsAllEventsAndNilPayload(t *testing.T) {
	hub := newNotificationHub()
	bn := newBuiltinBrowserNotifications(hub)
	ch, cancel := hub.Subscribe()
	defer cancel()

	// All known events default to enabled when settings map is empty.
	for _, ev := range []string{
		pluginsdk.EventDownloadStarted,
		pluginsdk.EventDownloadComplete,
		pluginsdk.EventDownloadStalled,
		pluginsdk.EventDownloadMoved,
		pluginsdk.EventJellyfinPickedUp,
		pluginsdk.EventNotificationTest,
	} {
		if !bn.eventEnabled(ev) {
			t.Fatalf("expected %q enabled by default", ev)
		}
	}
	if bn.eventEnabled("unknown.event") {
		t.Fatal("unknown event should be disabled")
	}

	// Disabled event does not publish.
	_ = bn.Configure(map[string]any{"onDownloadComplete": false, "onDownloadMoved": "not-a-bool"})
	if bn.eventEnabled(pluginsdk.EventDownloadComplete) {
		t.Fatal("expected download.complete disabled")
	}
	if bn.eventEnabled(pluginsdk.EventDownloadMoved) {
		t.Fatal("expected non-bool setting to evaluate false")
	}
	if err := bn.Notify(context.Background(), pluginsdk.EventDownloadComplete, nil); err != nil {
		t.Fatalf("Notify error: %v", err)
	}

	// Nil payload is normalized to non-nil map.
	if err := bn.Notify(context.Background(), pluginsdk.EventNotificationTest, nil); err != nil {
		t.Fatalf("Notify test error: %v", err)
	}
	select {
	case got := <-ch:
		if got.EventType != pluginsdk.EventNotificationTest || got.Payload == nil {
			t.Fatalf("unexpected event: %#v", got)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for event")
	}
}

func TestMetadataAndSubscribeNilHubAndStalledDays(t *testing.T) {
	var nilMgr *Manager
	if nilMgr.Metadata() == nil {
		t.Fatal("expected non-nil metadata service for nil manager")
	}

	mgr, _, _ := openTestManager(t)
	if mgr.Metadata() == nil {
		t.Fatal("expected non-nil metadata service")
	}

	// SubscribeBrowserNotifications when hub is nil returns closed channel.
	mgrNoHub := &Manager{}
	ch, cancel := mgrNoHub.SubscribeBrowserNotifications()
	cancel()
	if _, open := <-ch; open {
		t.Fatal("expected closed channel when browserHub is nil")
	}

	// StalledDownloadDays fallback when disabled.
	if got := mgr.StalledDownloadDays(); got != 3 {
		t.Fatalf("expected fallback 3 when disabled, got %d", got)
	}

	// Test int, int64, json.Number, and invalid/non-positive values.
	if _, err := mgr.ConfigurePlugin(pluginsdk.BuiltinBrowserNotifications, true, map[string]any{"stalledDays": 5}); err != nil {
		t.Fatal(err)
	}
	if got := mgr.StalledDownloadDays(); got != 5 {
		t.Fatalf("expected 5 (int), got %d", got)
	}
	mgr.mu.Lock()
	mgr.entries[pluginsdk.BuiltinBrowserNotifications].info.Settings["stalledDays"] = int64(7)
	mgr.mu.Unlock()
	if got := mgr.StalledDownloadDays(); got != 7 {
		t.Fatalf("expected 7 (int64), got %d", got)
	}
	mgr.mu.Lock()
	mgr.entries[pluginsdk.BuiltinBrowserNotifications].info.Settings["stalledDays"] = json.Number("9")
	mgr.mu.Unlock()
	if got := mgr.StalledDownloadDays(); got != 9 {
		t.Fatalf("expected 9 (json.Number), got %d", got)
	}
	mgr.mu.Lock()
	mgr.entries[pluginsdk.BuiltinBrowserNotifications].info.Settings["stalledDays"] = 0
	mgr.mu.Unlock()
	if got := mgr.StalledDownloadDays(); got != 3 {
		t.Fatalf("expected fallback 3 for 0, got %d", got)
	}

	// CheckStalledDownloads clears completed/imported items and skips zero/recent Added.
	mgr.mu.Lock()
	mgr.stalledNotified[99] = struct{}{}
	mgr.mu.Unlock()
	mgr.CheckStalledDownloads(context.Background(), []domain.QueueItem{
		{ID: 99, Status: "completed"},
		{ID: 100, Status: "downloading"}, // zero Added
		{ID: 101, Status: "downloading", Added: time.Now().UTC()},
	})
	mgr.mu.Lock()
	_, stillThere := mgr.stalledNotified[99]
	mgr.mu.Unlock()
	if stillThere {
		t.Fatal("expected completed item 99 removed from stalledNotified")
	}
}

func TestActiveProxyURLAndReachability(t *testing.T) {
	mgr, _, _ := openTestManager(t)

	// Start a local TCP listener to act as a reachable proxy endpoint.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()
	reachableURL := "http://" + ln.Addr().String()

	// Unreachable proxy first, then reachable proxy.
	mgr.RegisterBuiltinForTest(&fakeProxyPlugin{id: "proxy-dead", proxyURL: "http://127.0.0.1:1"})
	mgr.RegisterBuiltinForTest(&fakeProxyPlugin{id: "proxy-live", proxyURL: reachableURL})

	if got := mgr.ActiveProxyURL(); got != reachableURL {
		t.Fatalf("ActiveProxyURL = %q, want %q", got, reachableURL)
	}

	// Disable live proxy -> none active.
	if _, err := mgr.ConfigurePlugin("proxy-live", false, nil); err != nil {
		t.Fatal(err)
	}
	if got := mgr.ActiveProxyURL(); got != "" {
		t.Fatalf("expected empty ActiveProxyURL, got %q", got)
	}

	// proxyEndpointReachable edge cases.
	if proxyEndpointReachable("://bad") {
		t.Fatal("invalid URL should not be reachable")
	}
	if proxyEndpointReachable("http://") {
		t.Fatal("empty host should not be reachable")
	}
	// Exercise scheme default ports against a non-routable loopback/reserved address.
	_ = proxyEndpointReachable("https://127.0.0.1")
	_ = proxyEndpointReachable("socks5://127.0.0.1")
	_ = proxyEndpointReachable("http://127.0.0.1")
}

func TestListPluginDownloadsAndEnqueueDownloadBuiltin(t *testing.T) {
	mgr, _, _ := openTestManager(t)

	// No enabled download client plugin.
	if _, err := mgr.EnqueueDownload(context.Background(), "t", "u", "torrent"); err == nil {
		t.Fatal("expected error with no download client plugin")
	}

	mgr.RegisterBuiltinForTest(&fakeDownloadPlugin{
		id:         "dl-err",
		listErr:    errors.New("list failed"),
		enqueueErr: errors.New("enqueue failed"),
	})
	mgr.RegisterBuiltinForTest(&fakeDownloadPlugin{
		id:        "dl-empty",
		items:     []pluginsdk.DownloadItem{{ID: "1", Title: "Item 1"}},
		enqueueID: "",
	})

	items, err := mgr.ListPluginDownloads(context.Background())
	if err != nil {
		t.Fatalf("ListPluginDownloads error: %v", err)
	}
	if len(items) != 1 || items[0].ID != "1" {
		t.Fatalf("unexpected items: %#v", items)
	}

	// First fails, second returns empty -> returns lastErr.
	if _, err := mgr.EnqueueDownload(context.Background(), "Movie", "magnet:?xt=1", "torrent"); err == nil || !strings.Contains(err.Error(), "enqueue failed") {
		t.Fatalf("expected enqueue failed error, got %v", err)
	}

	// Disable dl-err -> only dl-empty remains -> "no download client accepted".
	if _, err := mgr.ConfigurePlugin("dl-err", false, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.EnqueueDownload(context.Background(), "Movie", "magnet:?xt=1", "torrent"); err == nil || !strings.Contains(err.Error(), "no download client accepted") {
		t.Fatalf("expected not accepted error, got %v", err)
	}

	// Register one that accepts.
	mgr.RegisterBuiltinForTest(&fakeDownloadPlugin{
		id:        "dl-ok",
		enqueueID: "dl-123",
	})
	id, err := mgr.EnqueueDownload(context.Background(), "Movie", "magnet:?xt=1", "torrent")
	if err != nil || id != "dl-123" {
		t.Fatalf("EnqueueDownload = (%q, %v), want (dl-123, nil)", id, err)
	}
}

func TestInboundWebhookBuiltinAndErrors(t *testing.T) {
	mgr, _, _ := openTestManager(t)

	// Nil manager / empty pathID.
	var nilMgr *Manager
	if _, _, _, ok := nilMgr.ResolveInboundWebhook("x", ""); ok {
		t.Fatal("expected false for nil manager")
	}
	if _, _, _, ok := mgr.ResolveInboundWebhook(" ", ""); ok {
		t.Fatal("expected false for empty pathID")
	}

	// Register a notifier to verify event fan-out from webhook.
	var mu sync.Mutex
	var gotEvents []string
	stub := &stubNotifier{}
	mgr.RegisterBuiltinForTest(stub)

	wh := &fakeWebhookPlugin{
		id:      "jellyfin-wh",
		aliases: []string{"jellyfin"},
		slug:    "events",
		res: &pluginsdk.WebhookResult{
			Status: 0, // defaults to 204
			Events: []pluginsdk.WebhookEvent{
				{EventType: "   "}, // skipped
				{EventType: pluginsdk.EventJellyfinPickedUp, Payload: map[string]any{"title": "Dune"}},
			},
		},
	}
	mgr.RegisterBuiltinForTest(wh)

	// Missing configured secret -> 401.
	if status, err := mgr.HandleInboundWebhook(context.Background(), "jellyfin-wh", "events", "sec", nil, nil, []byte(`{}`)); err == nil || status != http.StatusUnauthorized {
		t.Fatalf("expected 401 when secret unconfigured, got %d %v", status, err)
	}

	// Configure secret.
	if _, err := mgr.ConfigurePlugin("jellyfin-wh", true, map[string]any{"webhookSecret": "s3cr3t"}); err != nil {
		t.Fatal(err)
	}

	// Wrong secret -> 401.
	if status, err := mgr.HandleInboundWebhook(context.Background(), "jellyfin", "events", "wrong", nil, nil, []byte(`{}`)); err == nil || status != http.StatusUnauthorized {
		t.Fatalf("expected 401 for wrong secret, got %d %v", status, err)
	}

	// Correct secret via path alias -> 204 + event fanned out.
	status, err := mgr.HandleInboundWebhook(context.Background(), "jellyfin", "events", "s3cr3t",
		map[string]string{"X-Test": "1"}, map[string]string{"a": "b"}, []byte(`{"item":"Dune"}`))
	if err != nil || status != http.StatusNoContent {
		t.Fatalf("expected 204 nil, got %d %v", status, err)
	}
	stub.mu.Lock()
	gotEvents = append(gotEvents, stub.events...)
	stub.mu.Unlock()
	mu.Lock()
	if len(gotEvents) != 1 || gotEvents[0] != pluginsdk.EventJellyfinPickedUp {
		t.Fatalf("expected fanned out event, got %#v", gotEvents)
	}
	mu.Unlock()

	// Nil WebhookResult defaults to 204.
	wh.res = nil
	if status, err := mgr.HandleInboundWebhook(context.Background(), "jellyfin-wh", "events", "s3cr3t", nil, nil, nil); err != nil || status != http.StatusNoContent {
		t.Fatalf("expected 204 for nil result, got %d %v", status, err)
	}

	// Custom status 202.
	wh.res = &pluginsdk.WebhookResult{Status: http.StatusAccepted}
	if status, err := mgr.HandleInboundWebhook(context.Background(), "jellyfin-wh", "events", "s3cr3t", nil, nil, nil); err != nil || status != http.StatusAccepted {
		t.Fatalf("expected 202, got %d %v", status, err)
	}

	// Handler error -> 502.
	wh.err = errors.New("boom")
	if status, err := mgr.HandleInboundWebhook(context.Background(), "jellyfin-wh", "events", "s3cr3t", nil, nil, nil); err == nil || status != http.StatusBadGateway {
		t.Fatalf("expected 502 on handler error, got %d %v", status, err)
	}

	// Builtin declaring InboundWebhooks but not implementing InboundWebhookPlugin -> 501.
	mgr.RegisterBuiltinForTest(&fakeBrokenPlugin{
		id:    "broken-wh",
		types: []pluginsdk.PluginType{pluginsdk.PluginTypeNotification},
		webhooks: []pluginsdk.InboundWebhookSpec{
			{Slug: "", SecretSetting: "sec"},
		},
	})
	if _, err := mgr.ConfigurePlugin("broken-wh", true, map[string]any{"sec": "abc"}); err != nil {
		t.Fatal(err)
	}
	if status, err := mgr.HandleInboundWebhook(context.Background(), "broken-wh", "", "abc", nil, nil, nil); err == nil || status != http.StatusNotImplemented {
		t.Fatalf("expected 501, got %d %v", status, err)
	}
}

func TestSearchIndexerAndNotifyAndConfigureErrors(t *testing.T) {
	mgr, _, _ := openTestManager(t)

	// SearchIndexer validation errors.
	if _, err := mgr.SearchIndexer(context.Background(), "  ", pluginsdk.SearchRequest{}); err == nil {
		t.Fatal("expected error for empty plugin id")
	}
	if _, err := mgr.SearchIndexer(context.Background(), "missing", pluginsdk.SearchRequest{}); err == nil {
		t.Fatal("expected error for missing plugin")
	}
	if _, err := mgr.SearchIndexer(context.Background(), pluginsdk.CompatPluginSonarr, pluginsdk.SearchRequest{}); err == nil {
		t.Fatal("expected error for non-indexer plugin")
	}

	// Builtin indexer with edge-case fields (future date, seeders > peers, empty protocol, nil categories).
	future := time.Now().UTC().Add(48 * time.Hour).Format(time.RFC3339)
	mgr.RegisterBuiltinForTest(&fakeIndexerPlugin{
		id: "idx-ok",
		releases: []pluginsdk.Release{
			{
				Guid:        "g1",
				Title:       "Future Release",
				PublishDate: future,
				Seeders:     20,
				Peers:       5,
				Protocol:    "",
				Categories:  nil,
			},
		},
	})
	res, err := mgr.SearchIndexer(context.Background(), "idx-ok", pluginsdk.SearchRequest{Query: "test"})
	if err != nil || len(res) != 1 {
		t.Fatalf("SearchIndexer = (%#v, %v)", res, err)
	}
	if res[0].Age != 0 || res[0].Leechers != 0 || res[0].Protocol != "torrent" || len(res[0].Categories) != 2 {
		t.Fatalf("unexpected normalized release: %#v", res[0])
	}

	// Disabled indexer returns error.
	if _, err := mgr.ConfigurePlugin("idx-ok", false, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.SearchIndexer(context.Background(), "idx-ok", pluginsdk.SearchRequest{}); err == nil {
		t.Fatal("expected error for disabled indexer")
	}

	// Failing indexer + non-implementing indexer in SearchAllIndexers.
	mgr.RegisterBuiltinForTest(&fakeIndexerPlugin{id: "idx-fail", err: errors.New("search boom")})
	mgr.RegisterBuiltinForTest(&fakeBrokenPlugin{id: "idx-broken", types: []pluginsdk.PluginType{pluginsdk.PluginTypeIndexer}})
	all, err := mgr.SearchAllIndexers(context.Background(), pluginsdk.SearchRequest{Query: "x"})
	if err != nil || len(all) != 0 {
		t.Fatalf("expected empty slice with nil err, got %#v %v", all, err)
	}

	// NotifyAll & TestNotification error paths.
	mgr.RegisterBuiltinForTest(&fakeBrokenPlugin{
		id:     "not-a-notifier",
		types:  []pluginsdk.PluginType{pluginsdk.PluginTypeNotification},
		cfgErr: errors.New("bad cfg"),
	})
	mgr.RegisterBuiltinForTest(&fakeErrNotifier{
		id:  "err-notifier",
		err: errors.New("notify failed"),
	})
	// Nil payload + erroring notifier + non-implementing notifier.
	mgr.NotifyAll(context.Background(), pluginsdk.EventDownloadStarted, nil)

	if err := mgr.TestNotification(context.Background(), "missing", nil); err == nil {
		t.Fatal("expected error for missing plugin")
	}
	if err := mgr.TestNotification(context.Background(), pluginsdk.CompatPluginSonarr, nil); err == nil {
		t.Fatal("expected error for non-notification plugin")
	}
	if err := mgr.TestNotification(context.Background(), "not-a-notifier", nil); err == nil {
		t.Fatal("expected configure error")
	}
	// Clear cfgErr so it reaches the !implements NotificationPlugin check.
	mgr.mu.Lock()
	mgr.entries["not-a-notifier"].builtin.(*fakeBrokenPlugin).cfgErr = nil
	mgr.mu.Unlock()
	if err := mgr.TestNotification(context.Background(), "not-a-notifier", nil); err == nil {
		t.Fatal("expected does not implement error")
	}

	// ConfigurePlugin unknown plugin & builtin configure error.
	if _, err := mgr.ConfigurePlugin("missing", true, nil); err == nil {
		t.Fatal("expected error for unknown plugin")
	}
	mgr.RegisterBuiltinForTest(&fakeErrNotifier{id: "cfg-fail", cfgErr: errors.New("cfg boom")})
	if _, err := mgr.ConfigurePlugin("cfg-fail", true, nil); err == nil {
		t.Fatal("expected configure error")
	}
}

func TestExternalScriptPluginFullLifecycleAndRPC(t *testing.T) {
	mgr, _, pluginDir := openTestManager(t)

	// Start a TCP listener so the external proxy_url is reachable.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()
	proxyAddr := "http://" + ln.Addr().String()

	// Create noise entries in pluginDir (subdir, dotfile, non-executable file).
	if err := os.MkdirAll(filepath.Join(pluginDir, "subdir"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pluginDir, ".hidden"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pluginDir, "readme.txt"), []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Broken executable that exits immediately without outputting manifest.
	writeScriptPlugin(t, pluginDir, "01-broken", "#!/bin/sh\nexit 1\n")

	// Full-featured external plugin script supporting all RPC methods.
	script := fmt.Sprintf(`#!/bin/sh
while IFS= read -r line; do
  case "$line" in
    *'"method":"manifest"'*)
      printf '{"id":1,"result":{"id":"ext-multi","name":"Ext Multi","version":"1.0.0","types":["notification","network_proxy","download_client","indexer"],"inboundWebhooks":[{"slug":"hook","secretSetting":"secret"}]}}\n'
      ;;
    *'"method":"configure"'*)
      case "$line" in
        *'"failConfigure":true'*)
          printf '{"id":2,"error":"configure rejected"}\n'
          ;;
        *)
          printf '{"id":2,"result":{"ok":true}}\n'
          ;;
      esac
      ;;
    *'"method":"proxy_url"'*)
      printf '{"id":3,"result":{"proxyUrl":"%s"}}\n'
      ;;
    *'"method":"notify"'*)
      printf '{"id":4,"result":{"ok":true}}\n'
      ;;
    *'"method":"enqueue_download"'*)
      printf '{"id":5,"result":{"downloadId":"ext-dl-99"}}\n'
      ;;
    *'"method":"handle_webhook"'*)
      printf '{"id":6,"result":{"status":201,"events":[{"eventType":"download.complete","payload":{"title":"Ext"}}]}}\n'
      ;;
    *)
      printf '{"id":99,"error":"unknown method"}\n'
      ;;
  esac
done
`, proxyAddr)
	extPath := writeScriptPlugin(t, pluginDir, "02-ext-multi", script)

	if err := mgr.DiscoverAndStart(); err != nil {
		t.Fatalf("DiscoverAndStart: %v", err)
	}

	// Verify 01-broken is registered in error state and ext-multi is running.
	if _, _, ok := mgr.PluginSettings("01-broken"); !ok {
		t.Fatal("expected 01-broken fallback entry")
	}
	if !mgr.IsEnabled("ext-multi") {
		t.Fatal("expected ext-multi enabled by default")
	}

	// ActiveProxyURL via external subprocess.
	if got := mgr.ActiveProxyURL(); got != proxyAddr {
		t.Fatalf("ActiveProxyURL = %q, want %q", got, proxyAddr)
	}

	// NotifyAll via external subprocess.
	mgr.NotifyAll(context.Background(), pluginsdk.EventDownloadStarted, map[string]any{"title": "Test"})

	// TestNotification via external subprocess (success + configure error + disabled error).
	if err := mgr.TestNotification(context.Background(), "ext-multi", map[string]any{"k": "v"}); err != nil {
		t.Fatalf("TestNotification external: %v", err)
	}
	if err := mgr.TestNotification(context.Background(), "ext-multi", map[string]any{"failConfigure": true}); err == nil {
		t.Fatal("expected configure error from external TestNotification")
	}

	// EnqueueDownload via external subprocess.
	dlID, err := mgr.EnqueueDownload(context.Background(), "Movie", "http://x/a.torrent", "torrent")
	if err != nil || dlID != "ext-dl-99" {
		t.Fatalf("EnqueueDownload external = (%q, %v)", dlID, err)
	}

	// HandleInboundWebhook via external subprocess.
	if _, err := mgr.ConfigurePlugin("ext-multi", true, map[string]any{"secret": "topsecret"}); err != nil {
		t.Fatalf("configure secret: %v", err)
	}
	status, err := mgr.HandleInboundWebhook(context.Background(), "ext-multi", "hook", "topsecret", nil, nil, []byte(`{}`))
	if err != nil || status != http.StatusCreated {
		t.Fatalf("HandleInboundWebhook external = (%d, %v), want 201", status, err)
	}

	// ConfigurePlugin failure on external subprocess.
	if _, err := mgr.ConfigurePlugin("ext-multi", true, map[string]any{"failConfigure": true}); err == nil {
		t.Fatal("expected configure error on external plugin")
	}

	// Disable external plugin -> TestNotification must fail.
	if _, err := mgr.ConfigurePlugin("ext-multi", false, map[string]any{"failConfigure": false}); err != nil {
		t.Fatalf("disable ext-multi: %v", err)
	}
	if err := mgr.TestNotification(context.Background(), "ext-multi", nil); err == nil {
		t.Fatal("expected error testing disabled external plugin")
	}

	// Re-run DiscoverAndStart with binary still present (exercises upsertEntryLocked replace path).
	if err := mgr.DiscoverAndStart(); err != nil {
		t.Fatalf("second DiscoverAndStart: %v", err)
	}

	// Remove binary from disk and re-run DiscoverAndStart -> entry is pruned.
	if err := os.Remove(extPath); err != nil {
		t.Fatal(err)
	}
	if err := mgr.DiscoverAndStart(); err != nil {
		t.Fatalf("third DiscoverAndStart: %v", err)
	}
	if _, _, ok := mgr.PluginSettings("ext-multi"); ok {
		t.Fatal("expected ext-multi pruned after binary removal")
	}

	// RemoveExternalPlugin: missing returns nil, builtin returns error, external succeeds.
	if err := mgr.RemoveExternalPlugin("does-not-exist"); err != nil {
		t.Fatalf("expected nil for missing plugin, got %v", err)
	}
	if err := mgr.RemoveExternalPlugin(pluginsdk.CompatPluginSonarr); err == nil {
		t.Fatal("expected error removing builtin plugin")
	}
	if err := mgr.RemoveExternalPlugin("01-broken"); err != nil {
		t.Fatalf("RemoveExternalPlugin(01-broken): %v", err)
	}
	if _, _, ok := mgr.PluginSettings("01-broken"); ok {
		t.Fatal("expected 01-broken removed")
	}
}

func TestPluginProcessCrashRestartTimeoutAndErrors(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "crashed-once")

	// Script that exits on its first invocation (triggering restart + configure replay),
	// then answers normally on subsequent invocations.
	crashOnceScript := fmt.Sprintf(`#!/bin/sh
if [ ! -f "%s" ]; then
  touch "%s"
  exit 1
fi
while IFS= read -r line; do
  case "$line" in
    *'"method":"configure"'*)
      printf '{"id":1,"result":{"ok":true}}\n'
      ;;
    *'"method":"badjson"'*)
      printf 'not-valid-json\n'
      ;;
    *'"method":"badresult"'*)
      printf '{"id":1,"result":"not-an-object"}\n'
      ;;
    *'"method":"hang"'*)
      sleep 5
      ;;
    *)
      printf '{"id":1,"result":{"pong":true}}\n'
      ;;
  esac
done
`, marker, marker)

	binPath := writeScriptPlugin(t, dir, "crash-once", crashOnceScript)
	proc := newPluginProcess(binPath)
	defer proc.stop()
	proc.setSettings(map[string]any{"token": "abc"})

	// First call crashes, restarts, replays configure, and succeeds!
	var out map[string]any
	if err := proc.call(context.Background(), "ping", nil, &out); err != nil {
		t.Fatalf("expected restart+replay to succeed, got %v", err)
	}
	if out["pong"] != true {
		t.Fatalf("unexpected out: %#v", out)
	}

	// Invalid JSON response.
	if err := proc.call(context.Background(), "badjson", nil, &out); err == nil {
		t.Fatal("expected error on invalid JSON response")
	}

	// Result unmarshal mismatch.
	if err := proc.call(context.Background(), "badresult", nil, &out); err == nil {
		t.Fatal("expected error on result unmarshal mismatch")
	}

	// Unmarshalable params.
	if err := proc.call(context.Background(), "ping", make(chan int), &out); err == nil {
		t.Fatal("expected marshal params error")
	}

	// Context timeout kills hanging subprocess.
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if err := proc.call(ctx, "hang", nil, &out); err == nil {
		t.Fatal("expected timeout error on hang")
	}

	// Non-existent binary returns start error.
	badProc := newPluginProcess(filepath.Join(dir, "no-such-bin"))
	if err := badProc.call(context.Background(), "ping", nil, nil); err == nil {
		t.Fatal("expected error for missing binary")
	}
}
