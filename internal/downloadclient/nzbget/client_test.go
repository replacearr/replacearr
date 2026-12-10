package nzbget

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/replacearr/replacearr/internal/domain"
)

func TestRPCEndpoint(t *testing.T) {
	cases := map[string]string{
		"http://nzbget:6789":       "http://nzbget:6789/jsonrpc",
		"http://nzbget:6789/":      "http://nzbget:6789/jsonrpc",
		"http://host:6789/jsonrpc": "http://host:6789/jsonrpc",
		"http://host:6789/nzbget":  "http://host:6789/nzbget/jsonrpc",
		"":                         "/jsonrpc",
		"://bad-url":               "://bad-url/jsonrpc",
	}
	for in, want := range cases {
		if got := rpcEndpoint(in); got != want {
			t.Errorf("rpcEndpoint(%q)=%q want %q", in, got, want)
		}
	}
}

func TestNewFromDownloadClientInvalidURL(t *testing.T) {
	cli := NewFromDownloadClient(domain.DownloadClient{BaseURL: "://bad"})
	if cli.rpcURL != "http://127.0.0.1:6789/jsonrpc" {
		t.Fatalf("rpcURL=%q", cli.rpcURL)
	}
}

func TestAddListRemove(t *testing.T) {
	nzbSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`<?xml version="1.0"?><nzb></nzb>`))
	}))
	defer nzbSrv.Close()

	groups := []map[string]any{}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/jsonrpc" {
			http.NotFound(w, r)
			return
		}
		user, pass, ok := r.BasicAuth()
		if !ok || user != "admin" || pass != "secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var req rpcRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		write := func(result any, errMsg string) {
			var errObj any
			if errMsg != "" {
				errObj = map[string]any{"code": 1, "message": errMsg}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result, "error": errObj})
		}
		switch req.Method {
		case "append":
			if len(req.Params) < 2 {
				write(nil, "bad params")
				return
			}
			content, _ := req.Params[1].(string)
			raw, err := base64.StdEncoding.DecodeString(content)
			if err != nil || !strings.Contains(string(raw), "<nzb") {
				write(nil, "bad nzb content")
				return
			}
			groups = append(groups, map[string]any{
				"NZBID": 42, "NZBName": "Show", "Status": "DOWNLOADING",
				"FileSizeLo": 100, "FileSizeHi": 0, "RemainingSizeLo": 50, "RemainingSizeHi": 0,
				"DestDir": "/downloads",
			})
			write(42, "")
		case "listgroups":
			write(groups, "")
		case "history":
			write([]any{}, "")
		case "editqueue":
			groups = nil
			write(true, "")
		default:
			write(nil, "unknown "+req.Method)
		}
	}))
	defer ts.Close()

	cli := NewFromDownloadClient(domain.DownloadClient{
		BaseURL: ts.URL, Username: "admin", Password: "secret", Category: "tv",
	})
	cli.http = ts.Client()

	id, err := cli.Add(context.Background(), "Show.S01E01", nzbSrv.URL+"/a.nzb", "usenet")
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	if id != "42" {
		t.Fatalf("id=%q", id)
	}
	items, err := cli.List(context.Background())
	if err != nil || len(items) != 1 {
		t.Fatalf("List: %v %#v", err, items)
	}
	if IsCompleted("DOWNLOADING", 0.2) || !IsCompleted("SUCCESS", 1) {
		t.Fatal("IsCompleted")
	}
	if err := cli.Remove(context.Background(), id, false); err != nil {
		t.Fatalf("Remove: %v", err)
	}
}

func TestHelpersAndPredicates(t *testing.T) {
	if got := combineSize(1, 2, 0); got != (int64(1)<<32)|2 {
		t.Fatalf("combineSize hi/lo = %d", got)
	}
	if got := combineSize(0, 0, 2.5); got != int64(2.5*1024*1024) {
		t.Fatalf("combineSize mb = %d", got)
	}
	if got := combineSize(0, 0, 0); got != 0 {
		t.Fatalf("combineSize zero = %d", got)
	}
	if got := firstNonEmpty("", " ", "x"); got != "x" {
		t.Fatalf("firstNonEmpty = %q", got)
	}
	if got := firstNonEmpty("", " "); got != "" {
		t.Fatalf("firstNonEmpty empty = %q", got)
	}

	if !IsCompleted("SUCCESS/ALL", 0.5) {
		t.Error("expected SUCCESS/ALL completed")
	}
	if !IsCompleted("FOO/SUCCESS/BAR", 0.5) {
		t.Error("expected contains SUCCESS/ completed")
	}
	for _, st := range []string{"DELETED", "FAILURE/HEALTH", "WARNING/SPACE"} {
		if IsCompleted(st, 1.0) {
			t.Errorf("expected %q not completed", st)
		}
	}
	if !IsCompleted("DOWNLOADING", 0.999) {
		t.Error("expected progress 0.999 completed")
	}
}

func TestFetchNZBBase64(t *testing.T) {
	ctx := context.Background()

	if _, err := fetchNZBBase64(ctx, http.DefaultClient, "   "); err == nil {
		t.Fatal("expected empty URL error")
	}

	// Raw XML is encoded directly without HTTP call.
	b64, err := fetchNZBBase64(ctx, http.DefaultClient, `<nzb><file/></nzb>`)
	if err != nil {
		t.Fatalf("raw nzb: %v", err)
	}
	decoded, _ := base64.StdEncoding.DecodeString(b64)
	if string(decoded) != `<nzb><file/></nzb>` {
		t.Fatalf("decoded = %q", decoded)
	}

	// Invalid URL -> request error.
	if _, err := fetchNZBBase64(ctx, http.DefaultClient, "http://[::1]:bad"); err == nil {
		t.Fatal("expected invalid URL error")
	}

	// 404 and empty body.
	status := http.StatusNotFound
	body := "missing"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	if _, err := fetchNZBBase64(ctx, srv.Client(), srv.URL+"/a.nzb"); err == nil {
		t.Fatal("expected 404 error")
	}
	status = http.StatusOK
	body = ""
	if _, err := fetchNZBBase64(ctx, srv.Client(), srv.URL+"/a.nzb"); err == nil {
		t.Fatal("expected empty body error")
	}

	// Transport error.
	srv.Close()
	if _, err := fetchNZBBase64(ctx, srv.Client(), srv.URL+"/a.nzb"); err == nil {
		t.Fatal("expected transport error")
	}
}

func TestNZBGetEdgeCasesAndErrors(t *testing.T) {
	ctx := context.Background()

	var (
		httpStatus    = http.StatusOK
		rawBody       string
		versionResp   any = "21.1"
		versionErr    string
		appendFail5   bool
		appendFail3   bool
		appendID      int64 = 0
		listGroupsErr string
		historyErr    string
		historyItems  = []map[string]any{
			{
				"NZBID": 99, "NZBName": "HistItem", "Status": "SUCCESS/ALL",
				"FileSizeMB": 10.0, "DestDir": "/dest", "FinalDir": "/final",
			},
		}
		editCmds   []string
		groupDelOK = false
	)

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if httpStatus != http.StatusOK {
			w.WriteHeader(httpStatus)
			_, _ = w.Write([]byte("err"))
			return
		}
		if rawBody != "" {
			_, _ = w.Write([]byte(rawBody))
			return
		}
		var req rpcRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		write := func(result any, errMsg string) {
			var errObj any
			if errMsg != "" {
				errObj = map[string]any{"code": 1, "message": errMsg}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result, "error": errObj})
		}
		switch req.Method {
		case "version":
			write(versionResp, versionErr)
		case "append":
			if len(req.Params) == 5 && appendFail5 {
				write(nil, "5-arg unsupported")
				return
			}
			if len(req.Params) == 3 && appendFail3 {
				write(nil, "3-arg failed")
				return
			}
			write(appendID, "")
		case "listgroups":
			write([]any{}, listGroupsErr)
		case "history":
			write(historyItems, historyErr)
		case "editqueue":
			cmd, _ := req.Params[0].(string)
			editCmds = append(editCmds, cmd)
			if cmd == "GroupDelete" {
				write(groupDelOK, "")
				return
			}
			write(true, "")
		default:
			write(nil, "unknown")
		}
	}))
	defer ts.Close()

	cli := NewFromDownloadClient(domain.DownloadClient{BaseURL: ts.URL, Username: "u", Password: "p"})
	cli.http = ts.Client()

	// Test() success, empty version, RPC error.
	if err := cli.Test(ctx); err != nil {
		t.Fatalf("Test: %v", err)
	}
	versionResp = "   "
	if err := cli.Test(ctx); err == nil {
		t.Fatal("expected empty version error")
	}
	versionResp = "21.1"
	versionErr = "rpc fail"
	if err := cli.Test(ctx); err == nil {
		t.Fatal("expected version rpc error")
	}
	versionErr = ""

	// Add rejects magnet links.
	if _, err := cli.Add(ctx, "T", "magnet:?xt=urn:btih:1234", "torrent"); err == nil {
		t.Fatal("expected magnet rejection")
	}
	// Add with empty downloadURL -> fetchNZBBase64 error.
	if _, err := cli.Add(ctx, "", "", "usenet"); err == nil {
		t.Fatal("expected empty url error")
	}
	// Add with empty title, raw XML, 5-arg fails -> 3-arg succeeds with id 0 -> "pending".
	appendFail5 = true
	id, err := cli.Add(ctx, "", "<nzb/>", "usenet")
	if err != nil || id != "pending" {
		t.Fatalf("Add 3-arg fallback: id=%q err=%v", id, err)
	}
	// Both 5-arg and 3-arg fail -> error.
	appendFail3 = true
	if _, err := cli.Add(ctx, "already.nzb", "<nzb/>", "usenet"); err == nil {
		t.Fatal("expected append error when both 5-arg and 3-arg fail")
	}
	appendFail5, appendFail3 = false, false

	// List includes history items.
	items, err := cli.List(ctx)
	if err != nil || len(items) != 1 || items[0].ID != "99" || items[0].OutputPath != "/final" || !items[0].Completed {
		t.Fatalf("List history: err=%v items=%#v", err, items)
	}
	// List returns active when history fails.
	historyErr = "hist fail"
	items, err = cli.List(ctx)
	if err != nil || len(items) != 0 {
		t.Fatalf("List history error fallback: err=%v items=%#v", err, items)
	}
	historyErr = ""
	// List fails when listgroups fails.
	listGroupsErr = "groups fail"
	if _, err := cli.List(ctx); err == nil {
		t.Fatal("expected listgroups error")
	}
	listGroupsErr = ""

	// Remove empty id -> nil; invalid id -> error; deleteFiles=true falls back to HistoryDelete.
	if err := cli.Remove(ctx, "  ", false); err != nil {
		t.Fatalf("Remove empty: %v", err)
	}
	if err := cli.Remove(ctx, "notanumber", false); err == nil {
		t.Fatal("expected invalid id error")
	}
	if err := cli.Remove(ctx, "0", false); err == nil {
		t.Fatal("expected zero id error")
	}
	if err := cli.Remove(ctx, "99", true); err != nil {
		t.Fatalf("Remove fallback: %v", err)
	}
	if len(editCmds) != 2 || editCmds[0] != "GroupDelete" || editCmds[1] != "HistoryDelete" {
		t.Fatalf("editCmds = %v", editCmds)
	}

	// Result unmarshal mismatch -> NZBGet rpc result error.
	versionResp = 12345
	if err := cli.Test(ctx); err == nil {
		t.Fatal("expected result unmarshal error")
	}
	versionResp = "21.1"

	// Invalid JSON -> NZBGet rpc decode error.
	rawBody = "{bad"
	if err := cli.Test(ctx); err == nil {
		t.Fatal("expected rpc decode error")
	}
	rawBody = ""

	// 401 and 500 HTTP errors.
	httpStatus = http.StatusUnauthorized
	if err := cli.Test(ctx); err == nil || !strings.Contains(err.Error(), "unauthorized") {
		t.Fatalf("expected 401 error, got %v", err)
	}
	httpStatus = http.StatusInternalServerError
	if err := cli.Test(ctx); err == nil {
		t.Fatal("expected 500 error")
	}
	httpStatus = http.StatusOK

	// Transport error.
	ts.Close()
	if err := cli.Test(ctx); err == nil {
		t.Fatal("expected transport error")
	}
}
