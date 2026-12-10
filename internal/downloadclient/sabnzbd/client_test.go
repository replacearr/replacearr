package sabnzbd

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/replacearr/replacearr/internal/domain"
)

func TestAddListRemove(t *testing.T) {
	queue := []map[string]any{}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api" {
			http.NotFound(w, r)
			return
		}
		q := r.URL.Query()
		if q.Get("apikey") != "secret-key" {
			_ = json.NewEncoder(w).Encode(map[string]any{"status": false, "error": "API Key Incorrect"})
			return
		}
		switch q.Get("mode") {
		case "version":
			_ = json.NewEncoder(w).Encode(map[string]any{"version": "4.0.0"})
		case "addurl":
			id := "SABnzbd_nzo_1"
			queue = append(queue, map[string]any{
				"nzo_id": id, "filename": q.Get("nzbname"), "status": "Downloading",
				"percentage": "10.0", "mb": "100.0", "mbleft": "90.0", "timeleft": "0:05:23",
				"storage": "/downloads",
			})
			_ = json.NewEncoder(w).Encode(map[string]any{"status": true, "nzo_ids": []string{id}})
		case "queue":
			if q.Get("name") == "delete" {
				queue = nil
				_ = json.NewEncoder(w).Encode(map[string]any{"status": true})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"queue": map[string]any{"slots": queue}})
		case "history":
			_ = json.NewEncoder(w).Encode(map[string]any{"history": map[string]any{"slots": []any{}}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	cli := NewFromDownloadClient(domain.DownloadClient{
		BaseURL: ts.URL, Password: "secret-key", Category: "tv",
	})
	cli.http = ts.Client()

	if err := cli.Test(context.Background()); err != nil {
		t.Fatalf("Test: %v", err)
	}
	bad := NewFromDownloadClient(domain.DownloadClient{
		BaseURL: ts.URL, Password: "wrong-key",
	})
	bad.http = ts.Client()
	if err := bad.Test(context.Background()); err == nil {
		t.Fatal("expected API key failure")
	}

	id, err := cli.Add(context.Background(), "Show.S01E01", "http://example.invalid/a.nzb", "usenet")
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	if id != "SABnzbd_nzo_1" {
		t.Fatalf("id=%q", id)
	}
	items, err := cli.List(context.Background())
	if err != nil || len(items) != 1 {
		t.Fatalf("List: %v %#v", err, items)
	}
	if items[0].Timeleft != "0:05:23" {
		t.Fatalf("Timeleft = %q", items[0].Timeleft)
	}
	if IsCompleted("Downloading", 0.1) || !IsCompleted("Completed", 1) {
		t.Fatal("IsCompleted")
	}
	if err := cli.Remove(context.Background(), id, false); err != nil {
		t.Fatalf("Remove: %v", err)
	}
}

func TestHelpersAndNewClient(t *testing.T) {
	cli := NewFromDownloadClient(domain.DownloadClient{BaseURL: "://bad", Username: "user-as-key"})
	if cli.baseURL != "http://127.0.0.1:8080" || cli.apiKey != "user-as-key" {
		t.Fatalf("unexpected client: %+v", cli)
	}

	if got := parseFloat(""); got != 0 {
		t.Fatalf("parseFloat empty = %v", got)
	}
	if got := parseFloat("1,234.5"); got != 1234.5 {
		t.Fatalf("parseFloat comma = %v", got)
	}
	if got := parseFloat("abc"); got != 0 {
		t.Fatalf("parseFloat invalid = %v", got)
	}

	for _, in := range []string{"", " ", "?", "unknown", "UNKNOWN"} {
		if got := normalizeSABnzbdTimeleft(in); got != "" {
			t.Errorf("normalizeSABnzbdTimeleft(%q) = %q", in, got)
		}
	}
	if got := normalizeSABnzbdTimeleft("0:12:34"); got != "0:12:34" {
		t.Fatalf("normalizeSABnzbdTimeleft = %q", got)
	}

	if got := firstNonEmpty("", " ", "x"); got != "x" {
		t.Fatalf("firstNonEmpty = %q", got)
	}
	if got := firstNonEmpty("", " "); got != "" {
		t.Fatalf("firstNonEmpty empty = %q", got)
	}

	for _, st := range []string{"completed", "Complete", "FINISHED"} {
		if !IsCompleted(st, 0.5) {
			t.Errorf("IsCompleted(%q) = false", st)
		}
	}
	for _, st := range []string{"failed", "Deleted"} {
		if IsCompleted(st, 1.0) {
			t.Errorf("IsCompleted(%q) = true", st)
		}
	}
	if !IsCompleted("Downloading", 0.999) {
		t.Error("expected progress 0.999 completed")
	}
}

func TestSABnzbdEdgeCasesAndErrors(t *testing.T) {
	ctx := context.Background()

	var (
		httpStatus  = http.StatusOK
		rawBody     string
		addResp     any = map[string]any{"status": true, "nzo_ids": []string{}}
		queueResp   any = map[string]any{"queue": map[string]any{"slots": []any{}}}
		historyResp any = map[string]any{"history": map[string]any{"slots": []map[string]any{
			{"nzo_id": "h1", "name": "Done1", "status": "Completed", "bytes": 2048, "storage": "/done/1"},
			{"nzo_id": "h2", "name": "Done2", "status": "Completed", "bytes": 0, "size": "2.0", "path": "/done/2"},
		}}}
		queueDelResp   any = map[string]any{"status": false}
		historyDelResp any = map[string]any{"status": true}
		gotDelFiles    string
		queueDelStatus = http.StatusOK
		histDelStatus  = http.StatusOK
	)

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if httpStatus != http.StatusOK {
			w.WriteHeader(httpStatus)
			_, _ = w.Write([]byte("server fail"))
			return
		}
		if rawBody != "" {
			_, _ = w.Write([]byte(rawBody))
			return
		}
		q := r.URL.Query()
		switch q.Get("mode") {
		case "addurl":
			_ = json.NewEncoder(w).Encode(addResp)
		case "queue":
			if q.Get("name") == "delete" {
				gotDelFiles = q.Get("del_files")
				if queueDelStatus != http.StatusOK {
					w.WriteHeader(queueDelStatus)
					return
				}
				_ = json.NewEncoder(w).Encode(queueDelResp)
				return
			}
			_ = json.NewEncoder(w).Encode(queueResp)
		case "history":
			if q.Get("name") == "delete" {
				if histDelStatus != http.StatusOK {
					w.WriteHeader(histDelStatus)
					return
				}
				_ = json.NewEncoder(w).Encode(historyDelResp)
				return
			}
			_ = json.NewEncoder(w).Encode(historyResp)
		}
	}))
	defer ts.Close()

	// Empty API key fails Test immediately.
	noKey := NewFromDownloadClient(domain.DownloadClient{BaseURL: ts.URL})
	if err := noKey.Test(ctx); err == nil {
		t.Fatal("expected empty API key error")
	}

	cli := NewFromDownloadClient(domain.DownloadClient{BaseURL: ts.URL, Password: "k", Category: "tv"})
	cli.http = ts.Client()

	// Add rejects magnet.
	if _, err := cli.Add(ctx, "T", "magnet:?xt=urn:btih:123", "torrent"); err == nil {
		t.Fatal("expected magnet rejection")
	}
	// Add with status:true and empty nzo_ids -> "pending".
	id, err := cli.Add(ctx, "T", "http://example.com/a.nzb", "usenet")
	if err != nil || id != "pending" {
		t.Fatalf("Add pending: id=%q err=%v", id, err)
	}
	// Add with status:false and empty error -> "addurl failed".
	addResp = map[string]any{"status": false}
	if _, err := cli.Add(ctx, "T", "http://example.com/a.nzb", "usenet"); err == nil {
		t.Fatal("expected addurl failed error")
	}
	// Add with status:false and explicit error.
	addResp = map[string]any{"status": false, "error": "bad nzb"}
	if _, err := cli.Add(ctx, "T", "http://example.com/a.nzb", "usenet"); err == nil {
		t.Fatal("expected bad nzb error")
	}

	// List includes history items with Bytes and Size fallback.
	items, err := cli.List(ctx)
	if err != nil || len(items) != 2 {
		t.Fatalf("List history: err=%v items=%#v", err, items)
	}
	if items[0].Size != 2048 || items[0].OutputPath != "/done/1" {
		t.Fatalf("item[0] = %+v", items[0])
	}
	if items[1].Size != 2*1024*1024 || items[1].OutputPath != "/done/2" {
		t.Fatalf("item[1] = %+v", items[1])
	}

	// List falls back to queue when history returns an error.
	historyResp = map[string]any{"error": "history err"}
	items, err = cli.List(ctx)
	if err != nil || len(items) != 0 {
		t.Fatalf("List history error fallback: err=%v items=%#v", err, items)
	}

	// List fails when queue returns an error.
	queueResp = map[string]any{"error": "queue err"}
	if _, err := cli.List(ctx); err == nil {
		t.Fatal("expected queue error")
	}
	// Test fails when queue is nil and status is false.
	queueResp = map[string]any{"status": false}
	if err := cli.Test(ctx); err == nil {
		t.Fatal("expected Test auth failure")
	}
	queueResp = map[string]any{"queue": map[string]any{"slots": []any{}}}

	// Remove empty id -> nil.
	if err := cli.Remove(ctx, "  ", true); err != nil {
		t.Fatalf("Remove empty: %v", err)
	}
	// Remove falls back to history delete and sets del_files=1.
	if err := cli.Remove(ctx, "h1", true); err != nil {
		t.Fatalf("Remove history fallback: %v", err)
	}
	if gotDelFiles != "1" {
		t.Fatalf("gotDelFiles = %q, want 1", gotDelFiles)
	}
	// Remove history delete returns status:false with empty error.
	historyDelResp = map[string]any{"status": false}
	if err := cli.Remove(ctx, "h1", false); err == nil {
		t.Fatal("expected history delete failed")
	}
	// Remove history delete HTTP error.
	histDelStatus = http.StatusInternalServerError
	if err := cli.Remove(ctx, "h1", false); err == nil {
		t.Fatal("expected history delete HTTP error")
	}
	histDelStatus = http.StatusOK
	// Remove queue delete HTTP error.
	queueDelStatus = http.StatusInternalServerError
	if err := cli.Remove(ctx, "h1", false); err == nil {
		t.Fatal("expected queue delete HTTP error")
	}
	queueDelStatus = http.StatusOK

	// Invalid JSON -> decode error.
	rawBody = "{bad"
	if err := cli.Test(ctx); err == nil {
		t.Fatal("expected decode error")
	}
	rawBody = ""

	// HTTP 500 -> error.
	httpStatus = http.StatusInternalServerError
	if _, err := cli.Add(ctx, "T", "http://example.com/a.nzb", "usenet"); err == nil {
		t.Fatal("expected Add 500 error")
	}
	httpStatus = http.StatusOK

	// Transport error.
	ts.Close()
	if err := cli.Test(ctx); err == nil {
		t.Fatal("expected transport error")
	}
}
