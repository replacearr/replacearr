package transmission

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/replacearr/replacearr/internal/domain"
)

func TestRPCEndpoint(t *testing.T) {
	cases := map[string]string{
		"http://transmission:9091":          "http://transmission:9091/transmission/rpc",
		"http://transmission:9091/":         "http://transmission:9091/transmission/rpc",
		"http://host:9091/transmission":     "http://host:9091/transmission/rpc",
		"http://host:9091/transmission/rpc": "http://host:9091/transmission/rpc",
		"https://host/custom/rpc":           "https://host/custom/rpc",
		"https://host/custom":               "https://host/custom/transmission/rpc",
		"":                                  "/transmission/rpc",
		"://bad":                            "://bad/transmission/rpc",
	}
	for in, want := range cases {
		if got := rpcEndpoint(in); got != want {
			t.Errorf("rpcEndpoint(%q)=%q want %q", in, got, want)
		}
	}
}

func TestNewFromDownloadClientInvalidURL(t *testing.T) {
	cli := NewFromDownloadClient(domain.DownloadClient{BaseURL: "://bad"})
	if cli.rpcURL != "http://127.0.0.1:9091/transmission/rpc" {
		t.Fatalf("rpcURL=%q", cli.rpcURL)
	}
}

func TestAddListRemove(t *testing.T) {
	session := ""
	var torrents []map[string]any
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/transmission/rpc" {
			http.NotFound(w, r)
			return
		}
		user, pass, ok := r.BasicAuth()
		if !ok || user != "admin" || pass != "secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.Header.Get("X-Transmission-Session-Id") != session {
			session = "sid-test"
			w.Header().Set("X-Transmission-Session-Id", session)
			w.WriteHeader(http.StatusConflict)
			return
		}
		var req rpcRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		switch req.Method {
		case "torrent-add":
			args, _ := req.Arguments.(map[string]any)
			if args == nil {
				_ = json.Unmarshal(mustJSON(req.Arguments), &args)
			}
			filename, _ := args["filename"].(string)
			metainfo, _ := args["metainfo"].(string)
			hash := "abcdef0123456789abcdef0123456789abcdef01"
			if h := extractHashFromMagnet(filename); h != "" {
				hash = strings.ToLower(h)
			}
			if metainfo != "" {
				hash = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
			}
			torrents = append(torrents, map[string]any{
				"id": 1, "hashString": hash, "name": "Severance",
				"status": 4, "totalSize": 100, "leftUntilDone": 90, "percentDone": 0.1,
				"eta": 125, "downloadDir": "/downloads",
			})
			_ = json.NewEncoder(w).Encode(map[string]any{
				"result": "success",
				"arguments": map[string]any{
					"torrent-added": map[string]any{"id": 1, "hashString": hash, "name": "Severance"},
				},
			})
		case "torrent-get":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"result":    "success",
				"arguments": map[string]any{"torrents": torrents},
			})
		case "torrent-remove":
			torrents = nil
			_ = json.NewEncoder(w).Encode(map[string]any{"result": "success", "arguments": map[string]any{}})
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer ts.Close()

	cli := NewFromDownloadClient(domain.DownloadClient{
		BaseURL: ts.URL, Username: "admin", Password: "secret", Category: "tv",
	})
	cli.http = ts.Client()

	id, err := cli.Add(context.Background(), "Severance", "magnet:?xt=urn:btih:ABCDEF0123456789ABCDEF0123456789ABCDEF01&dn=test", "torrent")
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	if id != "abcdef0123456789abcdef0123456789abcdef01" {
		t.Fatalf("hash = %q", id)
	}
	items, err := cli.List(context.Background())
	if err != nil || len(items) != 1 {
		t.Fatalf("List: %v %#v", err, items)
	}
	if items[0].EtaSeconds != 125 {
		t.Fatalf("EtaSeconds = %d", items[0].EtaSeconds)
	}
	if items[0].ContentPath != "/downloads/Severance" {
		t.Fatalf("ContentPath = %q", items[0].ContentPath)
	}
	if IsCompleted(4, 0.1, 90) || !IsCompleted(6, 1, 0) {
		t.Fatalf("IsCompleted logic")
	}
	if IsCompleted(0, 0, 0) || IsCompleted(4, 0, 0) {
		t.Fatalf("metadata-only torrent must not be completed")
	}
	if IsSeedingComplete(6, 1, 0, false) || !IsSeedingComplete(0, 1, 0, true) {
		t.Fatalf("IsSeedingComplete logic")
	}
	// Infohashes must not be treated as numeric ids (fmt.Sscan used to parse "56eb…" as 56).
	if _, err := parseInt64("56eb338c7769a11f60c0979ed1205e7900da8b54"); err == nil {
		t.Fatal("infohash must not parse as int64")
	}
	if n, err := parseInt64("3"); err != nil || n != 3 {
		t.Fatalf("numeric id parse: %v %d", err, n)
	}
	if err := cli.Remove(context.Background(), id, false); err != nil {
		t.Fatalf("Remove: %v", err)
	}

	fileID, err := cli.AddFile(context.Background(), "Manual", "manual.torrent", []byte("d8:announce"))
	if err != nil {
		t.Fatalf("AddFile: %v", err)
	}
	if fileID != "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb" {
		t.Fatalf("AddFile hash = %q", fileID)
	}
}

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

func TestHelpersAndPredicates(t *testing.T) {
	for _, st := range []int{0, 4, 5, 6} {
		if !IsCompleted(st, 1.0, 0) {
			t.Errorf("IsCompleted(%d, 1, 0) = false", st)
		}
	}
	if IsCompleted(1, 1.0, 0) {
		t.Error("expected status 1 not completed")
	}
	if IsSeedingComplete(4, 0.5, 10, true) {
		t.Error("expected incomplete torrent not seeding complete")
	}

	cases := []struct {
		in   string
		want string
	}{
		{"http://example.com/a.torrent", ""},
		{"magnet:%ZZ", ""},
		{"magnet:?xt=urn:btih:ABCDEF0123456789ABCDEF0123456789ABCDEF01&dn=foo", "ABCDEF0123456789ABCDEF0123456789ABCDEF01"},
		{"magnet:?xt=urn:sha1:12345", ""},
		{"magnet:?dn=foo&extra=btih:0123456789abcdef&bar=1", "0123456789abcdef"},
		{"magnet:?dn=foo&extra=btih:0123456789abcdef/rest", "0123456789abcdef"},
		{"magnet:?dn=foo&extra=btih:0123456789abcdef0123456789abcdef01234567extra", "0123456789abcdef0123456789abcdef01234567"},
		{"magnet:?dn=foo&extra=btih:short", "short"},
		{"magnet:?dn=nohash", ""},
	}
	for _, tc := range cases {
		if got := extractHashFromMagnet(tc.in); got != tc.want {
			t.Errorf("extractHashFromMagnet(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestTransmissionEdgeCasesAndErrors(t *testing.T) {
	ctx := context.Background()

	var (
		mode           = "ok"
		addResp    any = map[string]any{"torrent-duplicate": map[string]any{"hashString": "DUPHASH"}}
		gotIDs     any
		gotDelData any
	)

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch mode {
		case "409-no-sid":
			w.WriteHeader(http.StatusConflict)
			return
		case "409-loop":
			w.Header().Set("X-Transmission-Session-Id", "always-new")
			w.WriteHeader(http.StatusConflict)
			return
		case "401":
			w.WriteHeader(http.StatusUnauthorized)
			return
		case "500":
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte("boom"))
			return
		case "badjson":
			_, _ = w.Write([]byte("{bad"))
			return
		case "rpc-err":
			_ = json.NewEncoder(w).Encode(map[string]any{"result": "duplicate torrent"})
			return
		case "rpc-empty-err":
			_ = json.NewEncoder(w).Encode(map[string]any{"result": ""})
			return
		case "bad-args":
			_ = json.NewEncoder(w).Encode(map[string]any{"result": "success", "arguments": "not-an-object"})
			return
		}

		var req rpcRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		switch req.Method {
		case "session-get":
			_ = json.NewEncoder(w).Encode(map[string]any{"result": "success", "arguments": map[string]any{"version": "4.0"}})
		case "torrent-add":
			_ = json.NewEncoder(w).Encode(map[string]any{"result": "success", "arguments": addResp})
		case "torrent-get":
			_ = json.NewEncoder(w).Encode(map[string]any{"result": "success", "arguments": map[string]any{"torrents": []any{}}})
		case "torrent-remove":
			args, _ := req.Arguments.(map[string]any)
			gotIDs = args["ids"]
			gotDelData = args["delete-local-data"]
			_ = json.NewEncoder(w).Encode(map[string]any{"result": "success", "arguments": map[string]any{}})
		}
	}))
	defer ts.Close()

	cli := NewFromDownloadClient(domain.DownloadClient{BaseURL: ts.URL, Username: "u", Password: "p", Category: "tv"})
	cli.http = ts.Client()

	// Test() calls session-get.
	if err := cli.Test(ctx); err != nil {
		t.Fatalf("Test: %v", err)
	}

	// Add with torrent-duplicate response.
	hash, err := cli.Add(ctx, "T", "http://example.com/a.torrent", "torrent")
	if err != nil || hash != "duphash" {
		t.Fatalf("Add duplicate: hash=%q err=%v", hash, err)
	}

	// Add with empty hash + magnet -> extractHashFromMagnet fallback.
	addResp = map[string]any{}
	hash, err = cli.Add(ctx, "T", "magnet:?xt=urn:btih:0123456789ABCDEF0123456789ABCDEF01234567", "torrent")
	if err != nil || hash != "0123456789abcdef0123456789abcdef01234567" {
		t.Fatalf("Add magnet fallback: hash=%q err=%v", hash, err)
	}

	// Add with empty hash + non-magnet -> "pending".
	hash, err = cli.Add(ctx, "T", "http://example.com/a.torrent", "torrent")
	if err != nil || hash != "pending" {
		t.Fatalf("Add pending: hash=%q err=%v", hash, err)
	}

	// AddFile empty data -> error.
	if _, err := cli.AddFile(ctx, "T", "f.torrent", nil); err == nil {
		t.Fatal("expected empty torrent file error")
	}

	// AddFile with empty hash -> "pending".
	hash, err = cli.AddFile(ctx, "T", "f.torrent", []byte("data"))
	if err != nil || hash != "pending" {
		t.Fatalf("AddFile pending: hash=%q err=%v", hash, err)
	}

	// Remove empty id -> nil.
	if err := cli.Remove(ctx, "  ", true); err != nil {
		t.Fatalf("Remove empty: %v", err)
	}

	// Remove numeric id with deleteFiles=true.
	if err := cli.Remove(ctx, "42", true); err != nil {
		t.Fatalf("Remove numeric: %v", err)
	}
	if gotDelData != true {
		t.Fatalf("gotDelData = %v, want true", gotDelData)
	}
	if ids, ok := gotIDs.([]any); !ok || len(ids) != 1 || ids[0] != float64(42) {
		t.Fatalf("gotIDs = %#v, want [42]", gotIDs)
	}

	// Error modes in call() and propagation through Add, AddFile, List, Test.
	for _, m := range []string{"409-no-sid", "409-loop", "401", "500", "badjson", "rpc-err", "rpc-empty-err"} {
		mode = m
		if err := cli.Test(ctx); err == nil {
			t.Errorf("mode %q: expected Test error", m)
		}
	}

	mode = "bad-args"
	if _, err := cli.List(ctx); err == nil {
		t.Fatal("expected List bad-args error")
	}
	if _, err := cli.Add(ctx, "T", "http://example.com/a.torrent", "torrent"); err == nil {
		t.Fatal("expected Add error")
	}
	if _, err := cli.AddFile(ctx, "T", "f.torrent", []byte("data")); err == nil {
		t.Fatal("expected AddFile error")
	}

	// Transport error.
	ts.Close()
	if err := cli.Test(ctx); err == nil {
		t.Fatal("expected transport error")
	}
}
