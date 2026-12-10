package httpclient

import (
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/replacearr/replacearr/internal/domain"
)

func TestStackClientNilAndOptions(t *testing.T) {
	var nilStack *Stack
	c := nilStack.Client()
	if c == nil || c.Timeout != 30*time.Second {
		t.Fatalf("expected default 30s client from nil stack, got %+v", c)
	}

	s := &Stack{Opts: Options{Timeout: 5 * time.Second}}
	c2 := s.Client()
	if c2.Timeout != 5*time.Second {
		t.Fatalf("expected 5s timeout, got %v", c2.Timeout)
	}
}

func TestResolveProxyURL(t *testing.T) {
	tests := []struct {
		name string
		opts Options
		want string
	}{
		{
			name: "no proxy",
			opts: Options{},
			want: "",
		},
		{
			name: "disabled app proxy falls back to plugin",
			opts: Options{
				AppProxy:   domain.ProxyConfig{Enabled: false, Hostname: "proxy.local", Port: 8080},
				PluginURLs: []string{"  ", "http://plugin.local:3128"},
			},
			want: "http://plugin.local:3128",
		},
		{
			name: "app proxy default scheme and port",
			opts: Options{
				AppProxy: domain.ProxyConfig{Enabled: true, Hostname: "proxy.local"},
			},
			want: "http://proxy.local:8080",
		},
		{
			name: "app proxy with username only",
			opts: Options{
				AppProxy: domain.ProxyConfig{
					Enabled:  true,
					Type:     "https",
					Hostname: "proxy.local",
					Port:     8443,
					Username: "alice",
				},
			},
			want: "https://alice@proxy.local:8443",
		},
		{
			name: "app proxy with username and password",
			opts: Options{
				AppProxy: domain.ProxyConfig{
					Enabled:  true,
					Type:     "SOCKS5",
					Hostname: "socks.local",
					Port:     1080,
					Username: "bob",
					Password: "secret",
				},
			},
			want: "socks5://bob:secret@socks.local:1080",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := resolveProxyURL(tc.opts); got != tc.want {
				t.Fatalf("resolveProxyURL() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestNewHTTPAndSOCKS5Proxies(t *testing.T) {
	// HTTP proxy
	httpClient := New(Options{
		AppProxy: domain.ProxyConfig{
			Enabled:  true,
			Type:     "http",
			Hostname: "proxy.example.com",
			Port:     8888,
		},
	})
	tr, ok := httpClient.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("expected *http.Transport, got %T", httpClient.Transport)
	}
	req, _ := http.NewRequest(http.MethodGet, "https://example.com", nil)
	proxyU, err := tr.Proxy(req)
	if err != nil || proxyU == nil || proxyU.String() != "http://proxy.example.com:8888" {
		t.Fatalf("unexpected proxy URL: %v, err=%v", proxyU, err)
	}

	// SOCKS5 proxy clears tr.Proxy and sets DialContext
	socksClient := New(Options{
		PluginURLs: []string{"socks5://127.0.0.1:1080"},
	})
	trSocks := socksClient.Transport.(*http.Transport)
	if trSocks.Proxy != nil {
		t.Fatalf("expected nil Proxy for socks5 transport")
	}
	if trSocks.DialContext == nil {
		t.Fatalf("expected DialContext to be set for socks5 transport")
	}

	// Invalid proxy URL is ignored safely
	badClient := New(Options{
		PluginURLs: []string{"://bad-url"},
	})
	trBad := badClient.Transport.(*http.Transport)
	if _, err := url.Parse("://bad-url"); err == nil {
		t.Fatal("expected url.Parse to fail for test input")
	}
	if trBad.Proxy == nil {
		t.Fatalf("expected default ProxyFromEnvironment on invalid proxy URL")
	}
}
