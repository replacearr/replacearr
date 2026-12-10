package qbittorrent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/replacearr/replacearr/internal/domain"
)

func TestAuth(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v2/auth/login" {
			http.NotFound(w, r)
			return
		}
		_ = r.ParseForm()
		if r.Form.Get("username") != "admin" || r.Form.Get("password") != "secret" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte("Unauthorized"))
			return
		}
		_, _ = w.Write([]byte("Ok."))
	}))
	defer ts.Close()

	ok := NewFromDownloadClient(domain.DownloadClient{
		BaseURL: ts.URL, Username: "admin", Password: "secret",
	})
	ok.http = ts.Client()
	ok.baseURL = ts.URL
	if err := ok.Test(context.Background()); err != nil {
		t.Fatalf("Test: %v", err)
	}

	bad := NewFromDownloadClient(domain.DownloadClient{
		BaseURL: ts.URL, Username: "admin", Password: "wrong",
	})
	bad.http = ts.Client()
	bad.baseURL = ts.URL
	if err := bad.Test(context.Background()); err == nil {
		t.Fatal("expected auth failure")
	}
}

func TestAuthAccepts204NoContent(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v2/auth/login" {
			http.NotFound(w, r)
			return
		}
		http.SetCookie(w, &http.Cookie{Name: "SID", Value: "abc123", Path: "/"})
		w.WriteHeader(http.StatusNoContent)
	}))
	defer ts.Close()

	cli := NewFromDownloadClient(domain.DownloadClient{
		BaseURL: ts.URL, Username: "admin", Password: "secret",
	})
	cli.http = ts.Client()
	cli.baseURL = ts.URL
	if err := cli.Test(context.Background()); err != nil {
		t.Fatalf("Test: %v", err)
	}
}

func TestLoginSucceeded(t *testing.T) {
	okBody := httptest.NewRecorder()
	okBody.WriteHeader(http.StatusOK)
	if !loginSucceeded(okBody.Result(), []byte("Ok.")) {
		t.Fatal("expected Ok. body to succeed")
	}
	noContent := httptest.NewRecorder()
	noContent.WriteHeader(http.StatusNoContent)
	if !loginSucceeded(noContent.Result(), nil) {
		t.Fatal("expected 204 to succeed")
	}
	unauthorized := httptest.NewRecorder()
	unauthorized.WriteHeader(http.StatusUnauthorized)
	if loginSucceeded(unauthorized.Result(), []byte("Unauthorized")) {
		t.Fatal("expected 401 to fail")
	}
}

func TestAddListRemove(t *testing.T) {
	var torrents []map[string]any
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v2/auth/login":
			_, _ = w.Write([]byte("Ok."))
		case r.URL.Path == "/api/v2/torrents/add":
			_ = r.ParseForm()
			hash := "abcdef0123456789abcdef0123456789abcdef01"
			if h := extractHashFromMagnet(r.Form.Get("urls")); h != "" {
				hash = strings.ToLower(h)
			}
			torrents = append(torrents, map[string]any{
				"hash": hash, "name": r.Form.Get("rename"), "state": "downloading",
				"progress": 0.1, "size": 100, "amount_left": 90, "eta": 250,
				"save_path": "/downloads", "content_path": "/downloads/Show",
			})
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("Ok."))
		case r.URL.Path == "/api/v2/torrents/info":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(torrents)
		case r.URL.Path == "/api/v2/torrents/delete":
			_ = r.ParseForm()
			want := strings.ToLower(r.Form.Get("hashes"))
			filtered := torrents[:0]
			for _, tor := range torrents {
				if strings.ToLower(tor["hash"].(string)) != want {
					filtered = append(filtered, tor)
				}
			}
			torrents = filtered
			w.WriteHeader(http.StatusOK)
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	cli := NewFromDownloadClient(domain.DownloadClient{
		BaseURL: ts.URL, Username: "admin", Password: "admin", Category: "tv",
	})
	cli.http = ts.Client()
	cli.baseURL = ts.URL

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
	if items[0].EtaSeconds != 250 {
		t.Fatalf("EtaSeconds = %d", items[0].EtaSeconds)
	}
	if !IsCompleted("uploading", 1) || IsCompleted("downloading", 0.5) {
		t.Fatalf("IsCompleted logic")
	}
	if IsSeedingComplete("uploading", 1) || !IsSeedingComplete("stoppedUP", 1) {
		t.Fatalf("IsSeedingComplete logic")
	}
	if err := cli.Remove(context.Background(), id, false); err != nil {
		t.Fatalf("Remove: %v", err)
	}
}

func TestAddFile(t *testing.T) {
	var gotFile, gotCategory, gotRename string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v2/auth/login":
			_, _ = w.Write([]byte("Ok."))
		case r.URL.Path == "/api/v2/torrents/add":
			if err := r.ParseMultipartForm(1 << 20); err != nil {
				t.Errorf("ParseMultipartForm: %v", err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			gotCategory = r.FormValue("category")
			gotRename = r.FormValue("rename")
			f, hdr, err := r.FormFile("torrents")
			if err != nil {
				t.Errorf("FormFile: %v", err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			defer f.Close()
			gotFile = hdr.Filename
			buf := make([]byte, 64)
			n, _ := f.Read(buf)
			if string(buf[:n]) != "d8:announce" {
				t.Errorf("file body = %q", buf[:n])
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("Ok."))
		case r.URL.Path == "/api/v2/torrents/info":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode([]map[string]any{{
				"hash": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "name": "Manual",
				"state": "downloading", "progress": 0, "size": 1, "amount_left": 1, "eta": 1,
			}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	cli := NewFromDownloadClient(domain.DownloadClient{
		BaseURL: ts.URL, Username: "admin", Password: "admin", Category: "tv",
	})
	cli.http = ts.Client()
	cli.baseURL = ts.URL

	id, err := cli.AddFile(context.Background(), "Manual", "show", []byte("d8:announce"))
	if err != nil {
		t.Fatalf("AddFile: %v", err)
	}
	if id != "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" {
		t.Fatalf("hash = %q", id)
	}
	if gotFile != "show.torrent" || gotCategory != "tv" || gotRename != "Manual" {
		t.Fatalf("got file=%q category=%q rename=%q", gotFile, gotCategory, gotRename)
	}
}

func TestNewFromDownloadClientInvalidURL(t *testing.T) {
	cli := NewFromDownloadClient(domain.DownloadClient{BaseURL: "://bad"})
	if cli.baseURL != "http://127.0.0.1:8080" {
		t.Fatalf("baseURL=%q", cli.baseURL)
	}
}

func TestLoginSucceededExtra(t *testing.T) {
	withCookie := httptest.NewRecorder()
	http.SetCookie(withCookie, &http.Cookie{Name: "SID", Value: "xyz"})
	withCookie.WriteHeader(http.StatusOK)
	if !loginSucceeded(withCookie.Result(), []byte("")) {
		t.Fatal("expected SID cookie to succeed")
	}

	fails := httptest.NewRecorder()
	fails.WriteHeader(http.StatusOK)
	if loginSucceeded(fails.Result(), []byte("Fails.")) {
		t.Fatal("expected Fails. without SID cookie to fail")
	}
}

func TestIsCompletedAndSeedingComplete(t *testing.T) {
	for _, st := range []string{"uploading", "stalledUP", "pausedUP", "queuedUP", "forcedUP", "checkingUP", "stoppedUP"} {
		if !IsCompleted(st, 0.5) {
			t.Errorf("IsCompleted(%q, 0.5) = false, want true", st)
		}
	}
	if !IsCompleted("downloading", 0.999) {
		t.Error("expected progress 0.999 to be completed")
	}
	if IsCompleted("downloading", 0.5) {
		t.Error("expected downloading 0.5 not completed")
	}
	if IsSeedingComplete("downloading", 0.5) {
		t.Error("expected incomplete torrent not seeding complete")
	}
	if !IsSeedingComplete("pausedUP", 1.0) || !IsSeedingComplete("stoppedUP", 1.0) {
		t.Error("expected pausedUP/stoppedUP to be seeding complete")
	}
	if IsSeedingComplete("stalledUP", 1.0) {
		t.Error("expected stalledUP not seeding complete")
	}
}

func TestExtractHashFromMagnet(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"http://example.com/a.torrent", ""},
		{"magnet:%ZZ", ""},
		{"magnet:?xt=urn:btih:ABCDEF0123456789ABCDEF0123456789ABCDEF01&dn=foo", "ABCDEF0123456789ABCDEF0123456789ABCDEF01"},
		{"magnet:?xt=urn:sha1:12345", ""},
		{"magnet:?dn=foo&extra=btih:0123456789abcdef&bar=1", "0123456789abcdef"},
		{"magnet:?dn=foo&extra=btih:0123456789abcdef/trailing", "0123456789abcdef"},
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

func TestAddAddFileListRemoveEdgeCases(t *testing.T) {
	ctx := context.Background()

	// Empty file rejected immediately without network call.
	cli := NewFromDownloadClient(domain.DownloadClient{BaseURL: "http://127.0.0.1:1"})
	if _, err := cli.AddFile(ctx, "T", "f.torrent", nil); err == nil {
		t.Fatal("expected empty torrent file error")
	}
	// Empty hash Remove is a no-op.
	if err := cli.Remove(ctx, "   ", true); err != nil {
		t.Fatalf("empty Remove: %v", err)
	}

	// Transport error on login propagates to Add, AddFile, List, Remove.
	closedSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	closedSrv.Close()
	broken := NewFromDownloadClient(domain.DownloadClient{BaseURL: closedSrv.URL})
	broken.http = closedSrv.Client()
	if _, err := broken.Add(ctx, "T", "http://example.com/a.torrent", "torrent"); err == nil {
		t.Fatal("expected Add login error")
	}
	if _, err := broken.AddFile(ctx, "T", "", []byte("data")); err == nil {
		t.Fatal("expected AddFile login error")
	}
	if _, err := broken.List(ctx); err == nil {
		t.Fatal("expected List login error")
	}
	if err := broken.Remove(ctx, "abc", true); err == nil {
		t.Fatal("expected Remove login error")
	}

	// Server returning 500 on add, delete, and 403 -> re-login -> 200 on list.
	listCalls := 0
	var gotDeleteFiles string
	var addStatus = http.StatusInternalServerError
	var listMode = "403thenOK"
	var deleteStatus = http.StatusInternalServerError
	var loginOK = true

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/auth/login":
			if !loginOK {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte("Ok."))
		case "/api/v2/torrents/add":
			w.WriteHeader(addStatus)
			if addStatus >= 400 {
				_, _ = w.Write([]byte("add err"))
			}
		case "/api/v2/torrents/info":
			listCalls++
			switch listMode {
			case "403thenOK":
				if listCalls == 1 {
					w.WriteHeader(http.StatusForbidden)
					return
				}
				_ = json.NewEncoder(w).Encode([]map[string]any{
					{"hash": "1111", "name": "Other"},
				})
			case "403reloginFail":
				loginOK = false
				w.WriteHeader(http.StatusForbidden)
			case "500":
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte("boom"))
			case "badjson":
				_, _ = w.Write([]byte("{not-json"))
			case "empty":
				_, _ = w.Write([]byte("[]"))
			}
		case "/api/v2/torrents/delete":
			_ = r.ParseForm()
			gotDeleteFiles = r.Form.Get("deleteFiles")
			w.WriteHeader(deleteStatus)
			if deleteStatus >= 400 {
				_, _ = w.Write([]byte("del err"))
			}
		}
	}))
	defer ts.Close()

	c := NewFromDownloadClient(domain.DownloadClient{BaseURL: ts.URL, Username: "u", Password: "p", Category: "tv"})
	c.http = ts.Client()

	// Add HTTP 500
	if _, err := c.Add(ctx, "T", "http://example.com/a.torrent", "torrent"); err == nil {
		t.Fatal("expected Add 500 error")
	}
	// AddFile HTTP 500 (also exercises empty filename default -> manual.torrent)
	if _, err := c.AddFile(ctx, "T", "", []byte("data")); err == nil {
		t.Fatal("expected AddFile 500 error")
	}
	// Remove HTTP 500 with deleteFiles=true
	if err := c.Remove(ctx, "1111", true); err == nil {
		t.Fatal("expected Remove 500 error")
	}
	if gotDeleteFiles != "true" {
		t.Fatalf("gotDeleteFiles = %q, want true", gotDeleteFiles)
	}
	// Remove success with deleteFiles=true
	deleteStatus = http.StatusOK
	if err := c.Remove(ctx, "1111", true); err != nil {
		t.Fatalf("Remove: %v", err)
	}

	// List 403 triggers re-login and succeeds on retry
	items, err := c.List(ctx)
	if err != nil || len(items) != 1 || items[0].Hash != "1111" {
		t.Fatalf("List 403 retry: err=%v items=%#v", err, items)
	}

	// Non-magnet Add -> resolveAddedHash falls back to items[0].Hash when title doesn't match
	addStatus = http.StatusOK
	hash, err := c.Add(ctx, "NoMatch", "http://example.com/a.torrent", "torrent")
	if err != nil || hash != "1111" {
		t.Fatalf("Add non-magnet fallback: hash=%q err=%v", hash, err)
	}

	// resolveAddedHash when List returns empty -> "pending"
	listMode = "empty"
	hash, err = c.Add(ctx, "NoMatch", "http://example.com/a.torrent", "torrent")
	if err != nil || hash != "pending" {
		t.Fatalf("Add empty list: hash=%q err=%v", hash, err)
	}

	// List 500 -> error; also resolveAddedHash returns "pending" on List error
	listMode = "500"
	if _, err := c.List(ctx); err == nil {
		t.Fatal("expected List 500 error")
	}
	hash, err = c.Add(ctx, "NoMatch", "http://example.com/a.torrent", "torrent")
	if err != nil || hash != "pending" {
		t.Fatalf("Add list error fallback: hash=%q err=%v", hash, err)
	}

	// List invalid JSON -> error
	listMode = "badjson"
	if _, err := c.List(ctx); err == nil {
		t.Fatal("expected List badjson error")
	}

	// List 403 with failing re-login -> error
	listMode = "403reloginFail"
	if _, err := c.List(ctx); err == nil {
		t.Fatal("expected List 403 re-login error")
	}
}
