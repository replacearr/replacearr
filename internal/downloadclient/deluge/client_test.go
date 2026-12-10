package deluge

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/replacearr/replacearr/internal/domain"
)

func TestJSONEndpoint(t *testing.T) {
	cases := map[string]string{
		"http://deluge:8112":      "http://deluge:8112/json",
		"http://deluge:8112/":     "http://deluge:8112/json",
		"http://host:8112/json":   "http://host:8112/json",
		"http://host:8112/deluge": "http://host:8112/deluge/json",
		"":                        "/json",
		"://bad-url":              "://bad-url/json",
	}
	for in, want := range cases {
		if got := jsonEndpoint(in); got != want {
			t.Errorf("jsonEndpoint(%q)=%q want %q", in, got, want)
		}
	}
}

func TestNewFromDownloadClientInvalidURL(t *testing.T) {
	cli := NewFromDownloadClient(domain.DownloadClient{BaseURL: "://bad"})
	if cli.jsonURL != "http://127.0.0.1:8112/json" {
		t.Fatalf("jsonURL=%q", cli.jsonURL)
	}
}

func TestAddListRemove(t *testing.T) {
	logged := false
	torrents := map[string]map[string]any{}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/json" {
			http.NotFound(w, r)
			return
		}
		var req rpcEnvelope
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		write := func(result any, errMsg string) {
			var errObj any
			if errMsg != "" {
				errObj = map[string]any{"message": errMsg, "code": 1}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"id": req.ID, "result": result, "error": errObj})
		}
		switch req.Method {
		case "auth.login":
			logged = true
			write(true, "")
		case "web.connected":
			write(true, "")
		case "core.add_torrent_magnet":
			if !logged {
				write(nil, "Not authenticated")
				return
			}
			magnet, _ := req.Params[0].(string)
			hash := strings.ToLower(extractHashFromMagnet(magnet))
			torrents[hash] = map[string]any{
				"name": "Show", "state": "Downloading", "progress": 10.0,
				"total_size": 100, "total_done": 10, "total_remaining": 90,
				"save_path": "/downloads", "hash": hash,
			}
			write(hash, "")
		case "core.add_torrent_file":
			if !logged {
				write(nil, "Not authenticated")
				return
			}
			if len(req.Params) < 2 {
				write(nil, "missing params")
				return
			}
			hash := "cccccccccccccccccccccccccccccccccccccccc"
			torrents[hash] = map[string]any{
				"name": "File", "state": "Downloading", "progress": 0.0,
				"total_size": 50, "total_done": 0, "total_remaining": 50,
				"save_path": "/downloads", "hash": hash,
			}
			write(hash, "")
		case "core.get_torrents_status":
			write(torrents, "")
		case "core.remove_torrent":
			hash, _ := req.Params[0].(string)
			delete(torrents, strings.ToLower(hash))
			write(true, "")
		case "label.set_torrent":
			write(nil, "")
		default:
			write(nil, "unknown method "+req.Method)
		}
	}))
	defer ts.Close()

	cli := NewFromDownloadClient(domain.DownloadClient{
		BaseURL: ts.URL, Password: "deluge", Category: "tv",
	})
	cli.http = ts.Client()

	empty := NewFromDownloadClient(domain.DownloadClient{BaseURL: ts.URL})
	empty.http = ts.Client()
	if err := empty.Test(context.Background()); err == nil {
		t.Fatal("expected empty password to fail Test")
	}

	id, err := cli.Add(context.Background(), "Show", "magnet:?xt=urn:btih:ABCDEF0123456789ABCDEF0123456789ABCDEF01&dn=x", "torrent")
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	if id != "abcdef0123456789abcdef0123456789abcdef01" {
		t.Fatalf("hash=%q", id)
	}
	items, err := cli.List(context.Background())
	if err != nil || len(items) != 1 {
		t.Fatalf("List: %v %#v", err, items)
	}
	if IsCompleted("Downloading", 0.1) || !IsCompleted("Seeding", 1) {
		t.Fatal("IsCompleted logic")
	}
	if IsSeedingComplete("Seeding", 1) || !IsSeedingComplete("Paused", 1) {
		t.Fatal("IsSeedingComplete logic")
	}
	if err := cli.Remove(context.Background(), id, false); err != nil {
		t.Fatalf("Remove: %v", err)
	}

	fileID, err := cli.AddFile(context.Background(), "File", "file.torrent", []byte("d8:announce"))
	if err != nil {
		t.Fatalf("AddFile: %v", err)
	}
	if fileID != "cccccccccccccccccccccccccccccccccccccccc" {
		t.Fatalf("AddFile hash=%q", fileID)
	}
}

func TestHelpersAndPredicates(t *testing.T) {
	if got := firstNonEmpty("", "   ", "a", "b"); got != "a" {
		t.Fatalf("firstNonEmpty = %q", got)
	}
	if got := firstNonEmpty("", "  "); got != "" {
		t.Fatalf("firstNonEmpty empty = %q", got)
	}

	for _, st := range []string{"seeding", "paused", "queued", "moving"} {
		if !IsCompleted(st, 0.999) {
			t.Errorf("IsCompleted(%q, 0.999) = false", st)
		}
		if IsCompleted(st, 0.5) {
			t.Errorf("IsCompleted(%q, 0.5) = true", st)
		}
	}
	if !IsCompleted("Downloading", 1.0) {
		t.Error("expected progress 1.0 to be completed")
	}
	if IsSeedingComplete("Paused", 0.5) {
		t.Error("expected incomplete paused not seeding complete")
	}

	cases := []struct {
		in   string
		want string
	}{
		{"http://example.com/a.torrent", ""},
		{"magnet:%ZZ", ""},
		{"magnet:?xt=urn:btih:ABCDEF0123456789ABCDEF0123456789ABCDEF01&dn=x", "ABCDEF0123456789ABCDEF0123456789ABCDEF01"},
		{"magnet:?dn=x&extra=btih:0123456789abcdef&y=1", "0123456789abcdef"},
		{"magnet:?dn=x&extra=btih:0123456789abcdef/rest", "0123456789abcdef"},
		{"magnet:?dn=x&extra=btih:0123456789abcdef0123456789abcdef01234567extra", "0123456789abcdef0123456789abcdef01234567"},
		{"magnet:?dn=x&extra=btih:short", "short"},
		{"magnet:?dn=nohash", ""},
	}
	for _, tc := range cases {
		if got := extractHashFromMagnet(tc.in); got != tc.want {
			t.Errorf("extractHashFromMagnet(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestDelugeEdgeCasesAndErrors(t *testing.T) {
	ctx := context.Background()

	var (
		loginResult     any = true
		loginErr        string
		connectedResult bool = false
		connectCalled   string
		addResult       any = ""
		addErr          string
		listErr         string
		httpStatus      = http.StatusOK
		rawBody         string
		torrentsResp    any = map[string]any{
			"KEYHASH": map[string]any{
				"name": "NoHashField", "state": "Downloading", "progress": 0.5,
				"total_size": 200, "total_done": 50, "total_remaining": 0,
				"eta": 10, "save_path": "/dl", "hash": "",
			},
		}
	)

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if httpStatus != http.StatusOK {
			w.WriteHeader(httpStatus)
			_, _ = w.Write([]byte("server error"))
			return
		}
		if rawBody != "" {
			_, _ = w.Write([]byte(rawBody))
			return
		}
		var req rpcEnvelope
		_ = json.NewDecoder(r.Body).Decode(&req)
		write := func(result any, errMsg string) {
			var errObj any
			if errMsg != "" {
				errObj = map[string]any{"message": errMsg, "code": 1}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"id": req.ID, "result": result, "error": errObj})
		}
		switch req.Method {
		case "auth.login":
			write(loginResult, loginErr)
		case "web.connected":
			write(connectedResult, "")
		case "web.get_hosts":
			write([][]any{{"host-1", "127.0.0.1", 58846, "Online"}}, "")
		case "web.connect":
			if len(req.Params) > 0 {
				connectCalled, _ = req.Params[0].(string)
			}
			write(true, "")
		case "core.add_torrent_url", "core.add_torrent_magnet", "core.add_torrent_file":
			write(addResult, addErr)
		case "core.get_torrents_status":
			write(torrentsResp, listErr)
		case "core.remove_torrent":
			write(true, "")
		default:
			write(nil, "unknown")
		}
	}))
	defer ts.Close()

	cli := NewFromDownloadClient(domain.DownloadClient{BaseURL: ts.URL, Password: "pw", Category: "movies"})
	cli.http = ts.Client()

	// Test login connects to first daemon host when web.connected is false.
	if err := cli.Test(ctx); err != nil {
		t.Fatalf("Test: %v", err)
	}
	if connectCalled != "host-1" {
		t.Fatalf("connectCalled = %q, want host-1", connectCalled)
	}

	// Add non-magnet URL returning empty hash -> "pending".
	id, err := cli.Add(ctx, "Movie", "http://example.com/a.torrent", "torrent")
	if err != nil || id != "pending" {
		t.Fatalf("Add url pending: id=%q err=%v", id, err)
	}

	// Add magnet returning empty hash -> falls back to extractHashFromMagnet.
	id, err = cli.Add(ctx, "Movie", "magnet:?xt=urn:btih:0123456789ABCDEF0123456789ABCDEF01234567", "torrent")
	if err != nil || id != "0123456789abcdef0123456789abcdef01234567" {
		t.Fatalf("Add magnet fallback: id=%q err=%v", id, err)
	}

	// AddFile empty data -> error.
	if _, err := cli.AddFile(ctx, "T", "a.torrent", nil); err == nil {
		t.Fatal("expected empty data error")
	}

	// AddFile empty filename + empty hash -> "pending".
	id, err = cli.AddFile(ctx, "T", "", []byte("torrent-bytes"))
	if err != nil || id != "pending" {
		t.Fatalf("AddFile pending: id=%q err=%v", id, err)
	}

	// List computes AmountLeft = TotalSize - TotalDone when TotalRemaining == 0 and uses map key for empty Hash.
	items, err := cli.List(ctx)
	if err != nil || len(items) != 1 {
		t.Fatalf("List: err=%v items=%#v", err, items)
	}
	if items[0].Hash != "keyhash" || items[0].AmountLeft != 150 || items[0].Progress != 0.5 {
		t.Fatalf("unexpected item: %#v", items[0])
	}

	// Remove empty hash -> nil no-op.
	if err := cli.Remove(ctx, "  ", true); err != nil {
		t.Fatalf("Remove empty: %v", err)
	}

	// RPC error "Not authenticated" clears logged flag.
	addErr = "Not authenticated"
	if _, err := cli.Add(ctx, "T", "http://example.com/a.torrent", "torrent"); err == nil {
		t.Fatal("expected Add RPC error")
	}
	if cli.logged {
		t.Fatal("expected logged=false after Not authenticated")
	}
	addErr = ""

	// Login returning false -> error.
	loginResult = false
	if err := cli.Test(ctx); err == nil {
		t.Fatal("expected login false error")
	}
	// Propagates ensureLogin error to Add, AddFile, List, Remove.
	if _, err := cli.Add(ctx, "T", "http://example.com/a.torrent", "torrent"); err == nil {
		t.Fatal("expected Add ensureLogin error")
	}
	if _, err := cli.AddFile(ctx, "T", "f.torrent", []byte("x")); err == nil {
		t.Fatal("expected AddFile ensureLogin error")
	}
	if _, err := cli.List(ctx); err == nil {
		t.Fatal("expected List ensureLogin error")
	}
	if err := cli.Remove(ctx, "abc", false); err == nil {
		t.Fatal("expected Remove ensureLogin error")
	}

	// Login RPC error.
	loginResult = true
	loginErr = "bad rpc"
	if err := cli.Test(ctx); err == nil {
		t.Fatal("expected login rpc error")
	}
	loginErr = ""

	// Re-login then trigger AddFile RPC error, List RPC error, result decode error, HTTP 500, invalid JSON.
	if err := cli.Test(ctx); err != nil {
		t.Fatalf("re-login: %v", err)
	}
	addErr = "disk full"
	if _, err := cli.AddFile(ctx, "T", "f.torrent", []byte("x")); err == nil {
		t.Fatal("expected AddFile rpc error")
	}
	addErr = ""

	listErr = "list failed"
	if _, err := cli.List(ctx); err == nil {
		t.Fatal("expected List rpc error")
	}
	listErr = ""

	// Result type mismatch -> deluge rpc result decode error.
	torrentsResp = "not-a-map"
	if _, err := cli.List(ctx); err == nil {
		t.Fatal("expected List result decode error")
	}

	// Invalid JSON body -> deluge rpc decode error.
	rawBody = "{bad-json"
	if _, err := cli.List(ctx); err == nil {
		t.Fatal("expected rpc decode error")
	}
	rawBody = ""

	// HTTP 500 -> error.
	httpStatus = http.StatusInternalServerError
	if _, err := cli.List(ctx); err == nil {
		t.Fatal("expected HTTP 500 error")
	}
	httpStatus = http.StatusOK

	// Transport error (closed server).
	ts.Close()
	if _, err := cli.List(ctx); err == nil {
		t.Fatal("expected transport error")
	}
}
