package discover

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func TestDiscoverFindsLocalClientAndFiltersExisting(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v2/app/version" {
			_, _ = w.Write([]byte("v4.6.5"))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	_, portStr, err := net.SplitHostPort(srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		t.Fatal(err)
	}

	origDefault := defaultPorts
	origAlt := altPorts
	origCompose := composeHosts
	t.Cleanup(func() {
		defaultPorts = origDefault
		altPorts = origAlt
		composeHosts = origCompose
	})
	defaultPorts = []int{port}
	altPorts = nil
	composeHosts = nil

	procDir := t.TempDir()
	routeContent := "Iface\tDestination\tGateway\tFlags\tRefCnt\tUse\tMetric\tMask\tMTU\tWindow\tIRTT\n"
	if err := os.WriteFile(filepath.Join(procDir, "route"), []byte(routeContent), 0o644); err != nil {
		t.Fatal(err)
	}

	// Call without a deadline to exercise defaultDiscoverTimeout setup.
	results, err := Discover(context.Background(), Options{
		SkipTrueNASRange: true,
		SSDPWait:         15 * time.Millisecond,
		HostProcNet:      procDir,
	})
	if err != nil {
		t.Fatalf("Discover error: %v", err)
	}
	if len(results) == 0 {
		t.Fatalf("expected at least one discovered client on port %d", port)
	}
	found := false
	for _, r := range results {
		if r.Implementation == "qBittorrent" && resultPort(r.BaseURL) == port {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected qBittorrent on port %d, got %#v", port, results)
	}

	// Now pass it as an existing client and verify it is filtered out.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	filtered, err := Discover(ctx, Options{
		SkipTrueNASRange: true,
		SSDPWait:         15 * time.Millisecond,
		Existing: []ExistingClient{
			{Implementation: "qBittorrent", BaseURL: "http://127.0.0.1:" + portStr},
		},
	})
	if err != nil {
		t.Fatalf("Discover with existing error: %v", err)
	}
	for _, r := range filtered {
		if r.Implementation == "qBittorrent" && resultPort(r.BaseURL) == port {
			t.Fatalf("expected existing qBittorrent to be filtered out, got %#v", filtered)
		}
	}
}

func TestDiscoverNoOpenPortsReturnsNil(t *testing.T) {
	// Bind and immediately close a port so nothing is listening on it.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, portStr, _ := net.SplitHostPort(ln.Addr().String())
	port, _ := strconv.Atoi(portStr)
	_ = ln.Close()

	origDefault := defaultPorts
	origAlt := altPorts
	origCompose := composeHosts
	t.Cleanup(func() {
		defaultPorts = origDefault
		altPorts = origAlt
		composeHosts = origCompose
	})
	defaultPorts = []int{port}
	altPorts = nil
	composeHosts = nil

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	results, err := Discover(ctx, Options{
		SkipTrueNASRange: true,
		SSDPWait:         10 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("Discover error: %v", err)
	}
	if len(results) != 0 {
		t.Fatalf("expected no results, got %#v", results)
	}
}
