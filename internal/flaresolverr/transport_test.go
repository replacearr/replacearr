package flaresolverr

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type errReadCloser struct{}

func (errReadCloser) Read([]byte) (int, error) { return 0, errors.New("read failed") }
func (errReadCloser) Close() error             { return nil }

func TestSolvingTransportRoundTrip(t *testing.T) {
	// Mock FlareSolverr endpoint
	var solveShouldFail bool
	var solveUA string
	mockFS := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if solveShouldFail {
			_ = json.NewEncoder(w).Encode(V1Response{Status: StatusError, Message: "solve failed"})
			return
		}
		_ = json.NewEncoder(w).Encode(V1Response{
			Status: StatusOK,
			Solution: &Solution{
				URL:       "https://protected.example/search",
				Status:    200,
				Response:  "<html><body>Solved!</body></html>",
				UserAgent: solveUA,
				Cookies:   []Cookie{{Name: "cf_clearance", Value: "tok"}},
			},
		})
	}))
	defer mockFS.Close()

	// 1. Base == nil uses http.DefaultTransport against a local server (non-challenge 200 OK)
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") == "" {
			t.Error("expected default User-Agent to be set")
		}
		_, _ = w.Write([]byte("ok-body"))
	}))
	defer target.Close()

	tr := &SolvingTransport{Host: ""}
	req, _ := http.NewRequest(http.MethodGet, target.URL, nil)
	resp, err := tr.RoundTrip(req)
	if err != nil {
		t.Fatalf("RoundTrip default base: %v", err)
	}
	b, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(b) != "ok-body" {
		t.Fatalf("unexpected response: status=%d body=%q", resp.StatusCode, string(b))
	}

	// 2. Base.RoundTrip error propagates
	trErr := &SolvingTransport{
		Base: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return nil, errors.New("network down")
		}),
	}
	req2, _ := http.NewRequest(http.MethodGet, "https://example.com", nil)
	if _, err := trErr.RoundTrip(req2); err == nil {
		t.Fatal("expected base error to propagate")
	}

	// 3. Body read error propagates
	trBodyErr := &SolvingTransport{
		Base: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Header: http.Header{}, Body: errReadCloser{}}, nil
		}),
	}
	req3, _ := http.NewRequest(http.MethodGet, "https://example.com", nil)
	if _, err := trBodyErr.RoundTrip(req3); err == nil {
		t.Fatal("expected body read error to propagate")
	}

	// 4. Cloudflare 403 solved through FlareSolverr
	client := NewClient()
	solveShouldFail = false
	solveUA = "SolvedUA/1.0"
	trSolve := &SolvingTransport{
		Base: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusForbidden,
				Header:     http.Header{"Server": []string{"cloudflare"}},
				Body:       io.NopCloser(strings.NewReader("<html><title>Just a moment...</title></html>")),
			}, nil
		}),
		Client:   client,
		Host:     mockFS.URL,
		TimeoutS: 0, // tests default timeout=60
	}
	req4, _ := http.NewRequest(http.MethodGet, "https://protected.example/search", nil)
	resp4, err := trSolve.RoundTrip(req4)
	if err != nil {
		t.Fatalf("RoundTrip solve: %v", err)
	}
	b4, _ := io.ReadAll(resp4.Body)
	_ = resp4.Body.Close()
	if resp4.StatusCode != http.StatusOK || string(b4) != "<html><body>Solved!</body></html>" {
		t.Fatalf("unexpected solved response: %d %q", resp4.StatusCode, string(b4))
	}
	if resp4.Header.Get("X-Replacearr-FlareSolverr") != "1" {
		t.Fatalf("missing X-Replacearr-FlareSolverr header")
	}
	if resp4.Header.Get("X-Replacearr-User-Agent") != "SolvedUA/1.0" {
		t.Fatalf("unexpected X-Replacearr-User-Agent: %q", resp4.Header.Get("X-Replacearr-User-Agent"))
	}

	// 5. FlareSolverr solve fails -> falls back to original 403 response
	solveShouldFail = true
	req5, _ := http.NewRequest(http.MethodGet, "https://protected.example/search", nil)
	resp5, err := trSolve.RoundTrip(req5)
	if err != nil {
		t.Fatalf("RoundTrip fallback: %v", err)
	}
	b5, _ := io.ReadAll(resp5.Body)
	_ = resp5.Body.Close()
	if resp5.StatusCode != http.StatusForbidden || !bytes.Contains(b5, []byte("Just a moment")) {
		t.Fatalf("expected original 403 fallback, got %d %q", resp5.StatusCode, string(b5))
	}
}

func TestNeedsSolve(t *testing.T) {
	cfHdr := http.Header{"Server": []string{"cloudflare"}}
	ddosHdr := http.Header{"Server": []string{"ddos-guard"}}
	emptyHdr := http.Header{}

	if !needsSolve(http.StatusServiceUnavailable, cfHdr, "<title>Just a moment...</title>") {
		t.Fatal("expected IsCloudflareChallenge branch to return true")
	}
	if !needsSolve(http.StatusForbidden, cfHdr, "bare 403 from cloudflare") {
		t.Fatal("expected bare 403 cloudflare server to return true")
	}
	if !needsSolve(http.StatusServiceUnavailable, ddosHdr, "bare 503 ddos-guard") {
		t.Fatal("expected bare 503 ddos-guard to return true")
	}
	if !needsSolve(http.StatusTooManyRequests, emptyHdr, "Please wait - Cloudflare") {
		t.Fatal("expected 429 with cloudflare in body to return true")
	}
	if !needsSolve(http.StatusForbidden, emptyHdr, "short denied") {
		t.Fatal("expected bare 403 with small body to return true")
	}
	if needsSolve(http.StatusForbidden, emptyHdr, strings.Repeat("a", 3000)) {
		t.Fatal("expected large non-CF 403 to return false")
	}
	if needsSolve(http.StatusOK, emptyHdr, "ok") {
		t.Fatal("expected 200 OK to return false")
	}
}
