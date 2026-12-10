package flaresolverr

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCloudflareDetectionAndSolveFlow(t *testing.T) {
	// 1. Verify challenge detection matching Prowlarr & FlareSolverr rules
	hdr := http.Header{}
	hdr.Set("Server", "cloudflare")

	if !IsCloudflareChallenge(http.StatusServiceUnavailable, hdr, "<html><head><title>Just a moment...</title></head><body><div id=\"cf-challenge-running\"></div></body></html>") {
		t.Fatalf("expected 503 Just a moment... to be detected as Cloudflare challenge")
	}
	if !IsCloudflareChallenge(http.StatusForbidden, hdr, "<html><head><title>Attention Required! | Cloudflare</title></head></html>") {
		t.Fatalf("expected 403 Attention Required to be detected as Cloudflare challenge")
	}
	if IsCloudflareChallenge(http.StatusOK, hdr, "<html><head><title>Normal Tracker</title></head></html>") {
		t.Fatalf("did not expect 200 OK page to be flagged as challenge")
	}

	// 2. Mock a FlareSolverr server implementing GET /, POST /v1 (request.get, sessions.create, sessions.list, sessions.destroy)
	activeSessions := []string{"default-session-1"}
	mockFS := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet && r.URL.Path == "/" {
			_ = json.NewEncoder(w).Encode(IndexResponse{
				Msg:       "FlareSolverr is ready!",
				Version:   "3.3.21",
				UserAgent: "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 Chrome/124.0.0.0 Safari/537.36",
			})
			return
		}
		if r.Method == http.MethodPost && r.URL.Path == "/v1" {
			var req V1Request
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			switch req.Cmd {
			case CmdSessionsList:
				_ = json.NewEncoder(w).Encode(V1Response{
					Status:   StatusOK,
					Version:  "3.3.21",
					Sessions: activeSessions,
				})
			case CmdSessionsCreate:
				sid := req.Session
				if sid == "" {
					sid = "new-session-uuid"
				}
				activeSessions = append(activeSessions, sid)
				_ = json.NewEncoder(w).Encode(V1Response{
					Status:  StatusOK,
					Version: "3.3.21",
					Session: sid,
				})
			case CmdSessionsDestroy:
				_ = json.NewEncoder(w).Encode(V1Response{
					Status:  StatusOK,
					Version: "3.3.21",
				})
			case CmdRequestGet, CmdRequestPost:
				_ = json.NewEncoder(w).Encode(V1Response{
					Status:         StatusOK,
					Message:        "Challenge solved!",
					Version:        "3.3.21",
					StartTimestamp: 1700000000000,
					EndTimestamp:   1700000001500,
					Solution: &Solution{
						URL:       req.URL,
						Status:    200,
						Response:  "<html><body>Solved tracker content</body></html>",
						UserAgent: "Mozilla/5.0 (X11; Linux x86_64) Chrome/124.0.0.0",
						Cookies: []Cookie{
							{
								Name:     "cf_clearance",
								Value:    "solved_clearance_token_abc123",
								Domain:   ".1337x.to",
								Path:     "/",
								HTTPOnly: true,
								Secure:   true,
							},
						},
					},
				})
			default:
				_ = json.NewEncoder(w).Encode(V1Response{
					Status:  StatusError,
					Message: "unknown cmd: " + req.Cmd,
				})
			}
			return
		}
		http.NotFound(w, r)
	}))
	defer mockFS.Close()

	client := NewClient()
	ctx := context.Background()

	// 3. Test connection health check
	health := client.TestConnection(ctx, mockFS.URL)
	if !health.Healthy || health.Version != "3.3.21" {
		t.Fatalf("expected healthy FlareSolverr v3.3.21, got %+v", health)
	}
	if len(health.Sessions) != 1 {
		t.Fatalf("expected 1 session, got %v", health.Sessions)
	}

	// 4. Test SolveURL & automatic clearance caching
	solResp, err := client.SolveURL(ctx, mockFS.URL, "https://1337x.to/search/Severance/1/", http.MethodGet, "", 60, 15, true)
	if err != nil {
		t.Fatalf("SolveURL error: %v", err)
	}
	if solResp.Solution == nil || len(solResp.Solution.Cookies) == 0 {
		t.Fatalf("expected cookies in solution, got %+v", solResp)
	}

	// 5. Verify clearance was cached for 1337x.to and InjectClearance applies UA + cf_clearance cookie
	cl, ok := client.GetClearance("1337x.to")
	if !ok || cl.UserAgent == "" {
		t.Fatalf("expected cached clearance for 1337x.to, got %+v", cl)
	}

	outReq, _ := http.NewRequest(http.MethodGet, "https://1337x.to/torrent/12345", nil)
	if !client.InjectClearance(outReq) {
		t.Fatalf("expected InjectClearance to return true")
	}
	if outReq.Header.Get("User-Agent") != "Mozilla/5.0 (X11; Linux x86_64) Chrome/124.0.0.0" {
		t.Fatalf("unexpected User-Agent: %s", outReq.Header.Get("User-Agent"))
	}
	ck, err := outReq.Cookie("cf_clearance")
	if err != nil || ck.Value != "solved_clearance_token_abc123" {
		t.Fatalf("expected cf_clearance cookie on request, got %v (err: %v)", ck, err)
	}

	// 6. Test session management (create, list, destroy)
	sid, err := client.CreateSession(ctx, mockFS.URL, "replacearr-session", nil)
	if err != nil || sid != "replacearr-session" {
		t.Fatalf("CreateSession failed: sid=%s err=%v", sid, err)
	}
	if err := client.DestroySession(ctx, mockFS.URL, sid); err != nil {
		t.Fatalf("DestroySession failed: %v", err)
	}
}

func TestNormalizeAndClientHelpers(t *testing.T) {
	if got := NormalizeV1Endpoint(""); got != "http://localhost:8191/v1" {
		t.Fatalf("NormalizeV1Endpoint empty: %q", got)
	}
	if got := NormalizeV1Endpoint("http://fs:8191/"); got != "http://fs:8191/v1" {
		t.Fatalf("NormalizeV1Endpoint trailing slash: %q", got)
	}
	if got := NormalizeV1Endpoint("http://fs:8191/v1/"); got != "http://fs:8191/v1" {
		t.Fatalf("NormalizeV1Endpoint /v1: %q", got)
	}

	if got := NormalizeBaseURL(""); got != "http://localhost:8191" {
		t.Fatalf("NormalizeBaseURL empty: %q", got)
	}
	if got := NormalizeBaseURL("http://fs:8191/v1/"); got != "http://fs:8191" {
		t.Fatalf("NormalizeBaseURL /v1: %q", got)
	}

	c := NewClient()
	c.SetHTTPClient(nil) // no-op
	custom := &http.Client{}
	c.SetHTTPClient(custom)
	if c.httpClient != custom {
		t.Fatal("expected custom httpClient to be set")
	}

	// CacheSolution nil / empty domain no-ops
	c.CacheSolution("", &Solution{UserAgent: "ua"})
	c.CacheSolution("example.com", nil)
	if len(c.ListClearances()) != 0 {
		t.Fatal("expected empty clearance cache")
	}

	// CacheSolution + ListClearances + ClearCache
	c.CacheSolution("Active.Example.com", &Solution{
		UserAgent: "UA1",
		Cookies:   []Cookie{{Name: "c1", Value: "v1"}},
	})
	c.mu.Lock()
	c.cache["expired.example.com"] = DomainClearance{
		Domain:    "expired.example.com",
		UserAgent: "UA-old",
		ExpiresAt: c.cache["active.example.com"].UpdatedAt.Add(-1 * 60 * 1e9),
	}
	c.mu.Unlock()

	if _, ok := c.GetClearance("expired.example.com"); ok {
		t.Fatal("expected expired clearance to return false")
	}
	list := c.ListClearances()
	if len(list) != 1 || list[0].Domain != "active.example.com" {
		t.Fatalf("unexpected active clearances: %+v", list)
	}

	// InjectClearance edge cases
	if c.InjectClearance(nil) {
		t.Fatal("expected false for nil req")
	}
	if c.InjectClearance(&http.Request{}) {
		t.Fatal("expected false for nil URL")
	}
	missReq, _ := http.NewRequest(http.MethodGet, "https://miss.example.com", nil)
	if c.InjectClearance(missReq) {
		t.Fatal("expected false for cache miss")
	}

	c.ClearCache()
	if len(c.ListClearances()) != 0 {
		t.Fatal("expected cache cleared")
	}
}

func TestExecuteSolveURLAndSessionsEdgeCases(t *testing.T) {
	ctx := context.Background()

	// 1. Default Cmd, small MaxTimeout, Solution with empty URL falls back to req.URL, POST + cached cookies
	var lastReq V1Request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewDecoder(r.Body).Decode(&lastReq)
		switch lastReq.Cmd {
		case CmdSessionsList:
			_ = json.NewEncoder(w).Encode(V1Response{Status: StatusOK, Sessions: nil})
		case CmdRequestGet, CmdRequestPost:
			_ = json.NewEncoder(w).Encode(V1Response{
				Status: StatusOK,
				Solution: &Solution{
					URL:       "", // forces fallback to req.URL
					Status:    200,
					Response:  "ok",
					UserAgent: "UA",
					Cookies:   []Cookie{{Name: "cf", Value: "123"}},
				},
			})
		}
	}))
	defer srv.Close()

	c := NewClientWithClient(srv.Client())
	if _, err := c.Execute(ctx, srv.URL, V1Request{URL: "https://site.test/page", MaxTimeout: 1000}); err != nil {
		t.Fatalf("Execute default cmd: %v", err)
	}
	if lastReq.Cmd != CmdRequestGet {
		t.Fatalf("expected default CmdRequestGet, got %q", lastReq.Cmd)
	}
	if _, ok := c.GetClearance("site.test"); !ok {
		t.Fatal("expected clearance cached via fallback req.URL")
	}

	// SolveURL with POST, timeoutSec <= 0, and existing cached cookies
	if _, err := c.SolveURL(ctx, srv.URL, "https://site.test/post", http.MethodPost, "a=1", 0, 10, false); err != nil {
		t.Fatalf("SolveURL POST: %v", err)
	}
	if lastReq.Cmd != CmdRequestPost || lastReq.MaxTimeout != 60000 || len(lastReq.Cookies) != 1 {
		t.Fatalf("unexpected POST request: %+v", lastReq)
	}

	// ListSessions with nil Sessions returns empty slice
	sessions, err := c.ListSessions(ctx, srv.URL)
	if err != nil || sessions == nil || len(sessions) != 0 {
		t.Fatalf("expected non-nil empty slice, got %v err=%v", sessions, err)
	}

	// 2. Error paths: unexpected HTTP status, invalid JSON, status=error with/without message
	errMode := ""
	errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch errMode {
		case "502":
			http.Error(w, "bad gateway", http.StatusBadGateway)
		case "badjson":
			_, _ = w.Write([]byte("{not-json"))
		case "err-msg":
			w.WriteHeader(http.StatusInternalServerError)
			_ = json.NewEncoder(w).Encode(V1Response{Status: StatusError, Message: "boom"})
		case "err-empty":
			_ = json.NewEncoder(w).Encode(V1Response{Status: StatusError, Message: ""})
		}
	}))
	defer errSrv.Close()

	for _, mode := range []string{"502", "badjson", "err-msg", "err-empty"} {
		errMode = mode
		if _, err := c.Execute(ctx, errSrv.URL, V1Request{Cmd: CmdRequestGet, URL: "https://x.test"}); err == nil {
			t.Errorf("mode %q: expected error", mode)
		}
	}

	if _, err := c.CreateSession(ctx, errSrv.URL, "s1", nil); err == nil {
		t.Fatal("expected CreateSession error")
	}
	if _, err := c.ListSessions(ctx, errSrv.URL); err == nil {
		t.Fatal("expected ListSessions error")
	}
	if err := c.DestroySession(ctx, errSrv.URL, "s1"); err == nil {
		t.Fatal("expected DestroySession error")
	}

	// Invalid host URL -> request creation error
	if _, err := c.Execute(ctx, "http://[::1]:namedport", V1Request{Cmd: CmdSessionsList}); err == nil {
		t.Fatal("expected invalid URL error")
	}
}

func TestTestConnectionFallbacksAndFailures(t *testing.T) {
	ctx := context.Background()
	c := NewClient()

	// Invalid host URL
	st := c.TestConnection(ctx, "http://[::1]:namedport")
	if st.Healthy || st.Message == "" {
		t.Fatalf("expected unhealthy status for bad URL: %+v", st)
	}

	// Connection refused (closed server)
	closed := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	closedURL := closed.URL
	closed.Close()
	st = c.TestConnection(ctx, closedURL)
	if st.Healthy || st.Message == "" {
		t.Fatalf("expected unhealthy status for closed server: %+v", st)
	}

	// GET / returns non-JSON, falls back to POST /v1 sessions.list -> healthy
	fallbackSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/" {
			_, _ = w.Write([]byte("<html>hi</html>"))
			return
		}
		if r.Method == http.MethodPost && r.URL.Path == "/v1" {
			_ = json.NewEncoder(w).Encode(V1Response{
				Status:   StatusOK,
				Version:  "3.3.0",
				Sessions: []string{"s1"},
			})
			return
		}
		http.NotFound(w, r)
	}))
	defer fallbackSrv.Close()
	st = c.TestConnection(ctx, fallbackSrv.URL)
	if !st.Healthy || st.Version != "3.3.0" || len(st.Sessions) != 1 {
		t.Fatalf("expected healthy fallback status: %+v", st)
	}

	// Both GET / and POST /v1 fail -> unexpected response
	badSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "nope", http.StatusTeapot)
	}))
	defer badSrv.Close()
	st = c.TestConnection(ctx, badSrv.URL)
	if st.Healthy || st.Message == "" {
		t.Fatalf("expected unhealthy status for bad server: %+v", st)
	}
}

func TestIsCloudflareChallengeExtraCases(t *testing.T) {
	// nil headers with body marker
	if !IsCloudflareChallenge(http.StatusTooManyRequests, nil, "cloudflare error code: 1020") {
		t.Fatal("expected 429 cloudflare 1020 with nil headers to be detected")
	}
	// Custom DDoS check via Vary + empty Content-Encoding + ddos in body
	hdr := http.Header{"Vary": []string{"Accept-Encoding,User-Agent"}}
	if !IsCloudflareChallenge(http.StatusOK, hdr, "DDoS protection by provider") {
		t.Fatal("expected custom DDoS header+body check to return true")
	}
	// Non-matching 403 without challenge markers
	if IsCloudflareChallenge(http.StatusForbidden, http.Header{"Server": []string{"nginx"}}, "Forbidden") {
		t.Fatal("expected plain nginx 403 not to match")
	}
}
