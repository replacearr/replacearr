package discover

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"
)

func TestFingerprintQBittorrent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v2/app/version" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte("v4.6.5"))
	}))
	defer srv.Close()

	client := srv.Client()
	if !fingerprintQBittorrent(context.Background(), client, srv.URL) {
		t.Fatal("expected qBittorrent hit")
	}
}

func TestFingerprintQBittorrentForbiddenNeedsWebUI(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v2/app/version" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		_, _ = w.Write([]byte(`<!doctype html><title>qBittorrent WebUI</title>`))
	}))
	defer srv.Close()
	if !fingerprintQBittorrent(context.Background(), srv.Client(), srv.URL) {
		t.Fatal("expected 403 + WebUI HTML to count as qBittorrent")
	}
}

func TestFingerprintQBittorrentIgnoresBasicAuthChallenge(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("WWW-Authenticate", `Basic realm="NZBGet"`)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()
	if fingerprintQBittorrent(context.Background(), srv.Client(), srv.URL) {
		t.Fatal("NZBGet-style basic auth must not match qBittorrent")
	}
}

func TestFingerprintNZBGetBasicAuthNotQBittorrent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("WWW-Authenticate", `Basic realm="NZBGet"`)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()
	client := srv.Client()
	client.Timeout = 2 * time.Second
	if !fingerprintNZBGet(context.Background(), client, srv.URL) {
		t.Fatal("expected NZBGet")
	}
	if fingerprintQBittorrent(context.Background(), client, srv.URL) {
		t.Fatal("qBittorrent must not match NZBGet basic auth")
	}
}

func TestProbesForPortOrdersNZBGetFirstOn6789(t *testing.T) {
	probes := probesForPort(6789)
	if len(probes) == 0 || probes[0].implementation != "NZBGet" {
		t.Fatalf("expected NZBGet first on 6789, got %#v", probes)
	}
	probes = probesForPort(9091)
	if len(probes) == 0 || probes[0].implementation != "Transmission" {
		t.Fatalf("expected Transmission first on 9091, got %#v", probes)
	}
}

func TestFingerprintTransmission(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/transmission/rpc" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("X-Transmission-Session-Id", "abc")
		w.WriteHeader(http.StatusConflict)
	}))
	defer srv.Close()
	if !fingerprintTransmission(context.Background(), srv.Client(), srv.URL) {
		t.Fatal("expected Transmission hit")
	}
}

func TestFingerprintDeluge(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/json" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"id": 1, "result": true, "error": nil})
	}))
	defer srv.Close()
	if !fingerprintDeluge(context.Background(), srv.Client(), srv.URL) {
		t.Fatal("expected Deluge hit")
	}
}

func TestFingerprintSABnzbd(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"version": "4.3.0"})
	}))
	defer srv.Close()
	if !fingerprintSABnzbd(context.Background(), srv.Client(), srv.URL) {
		t.Fatal("expected SABnzbd hit")
	}
}

func TestFingerprintSABnzbdNeedsKey(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"error": "API Key Required"})
	}))
	defer srv.Close()
	if !fingerprintSABnzbd(context.Background(), srv.Client(), srv.URL) {
		t.Fatal("expected SABnzbd error JSON to count")
	}
}

func TestFingerprintNZBGet(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/jsonrpc" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": 1, "result": "21.1"})
	}))
	defer srv.Close()
	if !fingerprintNZBGet(context.Background(), srv.Client(), srv.URL) {
		t.Fatal("expected NZBGet hit")
	}
}

func TestFingerprintOpenPortIntegration(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/transmission/rpc" {
			w.Header().Set("X-Transmission-Session-Id", "x")
			w.WriteHeader(http.StatusConflict)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	host, portStr, err := net.SplitHostPort(srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		t.Fatal(err)
	}
	res, ok := fingerprintOpenPort(context.Background(), openPort{Host: host, Port: port, Via: "local"})
	if !ok {
		t.Fatal("expected hit")
	}
	if res.Implementation != "Transmission" {
		t.Fatalf("got %s", res.Implementation)
	}
}

func TestFingerprintEdgeCases(t *testing.T) {
	// URL helper branches.
	if got := transmissionRPC("http://h:9091/transmission/rpc/"); got != "http://h:9091/transmission/rpc" {
		t.Fatalf("got %q", got)
	}
	if got := transmissionRPC("http://h:9091/transmission"); got != "http://h:9091/transmission/rpc" {
		t.Fatalf("got %q", got)
	}
	if got := delugeJSON("http://h:8112/json"); got != "http://h:8112/json" {
		t.Fatalf("got %q", got)
	}
	if got := nzbgetJSONRPC("http://h:6789/jsonrpc"); got != "http://h:6789/jsonrpc" {
		t.Fatalf("got %q", got)
	}

	// Transmission 409 without header, 401 Basic, 403 unauthorized, 200 false.
	cases := []struct {
		name   string
		status int
		header string
		body   string
		want   bool
	}{
		{"409 no header", http.StatusConflict, "", "", true},
		{"401 basic", http.StatusUnauthorized, `Basic realm="Transmission"`, "", true},
		{"403 body unauthorized", http.StatusForbidden, "", "403 Unauthorized", true},
		{"403 other", http.StatusForbidden, "", "nope", false},
		{"200 plain", http.StatusOK, "", "ok", false},
	}
	for _, tc := range cases {
		t.Run("transmission_"+tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if tc.header != "" {
					w.Header().Set("WWW-Authenticate", tc.header)
				}
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			if got := fingerprintTransmission(context.Background(), srv.Client(), srv.URL); got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}

	// qBittorrent non-version 200 and 500.
	qbitBad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v2/app/version" {
			_, _ = w.Write([]byte("not-a-version"))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer qbitBad.Close()
	if fingerprintQBittorrent(context.Background(), qbitBad.Client(), qbitBad.URL) {
		t.Fatal("non-version 200 should not match qBittorrent")
	}

	qbit500 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer qbit500.Close()
	if fingerprintQBittorrent(context.Background(), qbit500.Client(), qbit500.URL) {
		t.Fatal("500 should not match qBittorrent")
	}

	// Deluge, SABnzbd, NZBGet negative cases (non-200, invalid JSON, empty JSON).
	invalidJSON := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("{not json"))
	}))
	defer invalidJSON.Close()
	if fingerprintDeluge(context.Background(), invalidJSON.Client(), invalidJSON.URL) {
		t.Fatal("invalid JSON should not match Deluge")
	}
	if fingerprintSABnzbd(context.Background(), invalidJSON.Client(), invalidJSON.URL) {
		t.Fatal("invalid JSON should not match SABnzbd")
	}
	if fingerprintNZBGet(context.Background(), invalidJSON.Client(), invalidJSON.URL) {
		t.Fatal("invalid JSON should not match NZBGet")
	}

	emptyJSON := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{}`))
	}))
	defer emptyJSON.Close()
	if fingerprintSABnzbd(context.Background(), emptyJSON.Client(), emptyJSON.URL) {
		t.Fatal("empty JSON should not match SABnzbd")
	}
	if fingerprintDeluge(context.Background(), emptyJSON.Client(), emptyJSON.URL) {
		t.Fatal("empty JSON should not match Deluge")
	}
	if fingerprintNZBGet(context.Background(), emptyJSON.Client(), emptyJSON.URL) {
		t.Fatal("empty JSON should not match NZBGet")
	}

	// fingerprintOpenPort: no match, canceled context, and invalid host.
	_, portStr, _ := net.SplitHostPort(emptyJSON.Listener.Addr().String())
	port, _ := strconv.Atoi(portStr)
	if _, ok := fingerprintOpenPort(context.Background(), openPort{Host: "127.0.0.1", Port: port}); ok {
		t.Fatal("expected no match on empty JSON server")
	}
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, ok := fingerprintOpenPort(canceledCtx, openPort{Host: "127.0.0.1", Port: port}); ok {
		t.Fatal("expected false on canceled context")
	}
	if _, ok := fingerprintOpenPort(context.Background(), openPort{Host: "bad host name", Port: 8080}); ok {
		t.Fatal("expected false on invalid host")
	}
}
