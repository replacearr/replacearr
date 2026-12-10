package discover

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestProbeIGDLocationSubnetAndRange(t *testing.T) {
	desc := `<?xml version="1.0"?>
<root>
  <device>
    <deviceType>urn:schemas-upnp-org:device:InternetGatewayDevice:1</deviceType>
    <presentationURL>http://10.5.0.1/</presentationURL>
    <serviceList>
      <service>
        <serviceType>urn:schemas-upnp-org:service:LANHostConfigManagement:1</serviceType>
        <controlURL>/upnp/control/LANHostConfigManagement</controlURL>
      </service>
    </serviceList>
  </device>
</root>`

	mux := http.NewServeMux()
	mux.HandleFunc("/rootDesc.xml", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(desc))
	})
	mux.HandleFunc("/upnp/control/LANHostConfigManagement", func(w http.ResponseWriter, r *http.Request) {
		buf := make([]byte, 2048)
		n, _ := r.Body.Read(buf)
		body := string(buf[:n])
		w.Header().Set("Content-Type", "text/xml")
		switch {
		case strings.Contains(body, "GetSubnetMask"):
			_, _ = w.Write([]byte(`<?xml version="1.0"?><s:Envelope><s:Body><u:GetSubnetMaskResponse>
				<NewSubnetMask>255.255.248.0</NewSubnetMask>
			</u:GetSubnetMaskResponse></s:Body></s:Envelope>`))
		case strings.Contains(body, "GetIPRoutersList"):
			_, _ = w.Write([]byte(`<?xml version="1.0"?><s:Envelope><s:Body><u:GetIPRoutersListResponse>
				<NewIPRouters>10.5.0.1</NewIPRouters>
			</u:GetIPRoutersListResponse></s:Body></s:Envelope>`))
		case strings.Contains(body, "GetAddressRange"):
			_, _ = w.Write([]byte(`<?xml version="1.0"?><s:Envelope><s:Body><u:GetAddressRangeResponse>
				<NewMinAddress>10.5.0.10</NewMinAddress>
				<NewMaxAddress>10.5.7.250</NewMaxAddress>
			</u:GetAddressRangeResponse></s:Body></s:Envelope>`))
		default:
			http.NotFound(w, r)
		}
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	nets := probeIGDLocation(context.Background(), srv.Client(), srv.URL+"/rootDesc.xml")
	if len(nets) == 0 {
		t.Fatal("expected LAN networks")
	}
	foundWide := false
	foundRange := false
	for _, n := range nets {
		if n.CIDR == "10.5.0.0/21" {
			foundWide = true
		}
		if n.MinHost != nil && n.MaxHost != nil &&
			n.MinHost.Equal(net.ParseIP("10.5.0.10")) &&
			n.MaxHost.Equal(net.ParseIP("10.5.7.250")) {
			foundRange = true
		}
	}
	if !foundWide {
		t.Fatalf("expected 10.5.0.0/21 from mask, got %#v", nets)
	}
	if !foundRange {
		t.Fatalf("expected DHCP range, got %#v", nets)
	}
}

func TestEnumerateIPv4NetWideSubnet(t *testing.T) {
	_, ipNet, err := net.ParseCIDR("10.5.0.0/21")
	if err != nil {
		t.Fatal(err)
	}
	hosts := enumerateIPv4Net(ipNet, 100)
	if len(hosts) != 100 {
		t.Fatalf("got %d hosts", len(hosts))
	}
	if !hosts[0].Equal(net.ParseIP("10.5.0.1")) {
		t.Fatalf("first host %v", hosts[0])
	}
}

func TestHostsFromLANNetworkPrefersDHCPRange(t *testing.T) {
	hosts := hostsFromLANNetwork(lanNetwork{
		CIDR:    "10.5.0.0/21",
		MinHost: net.ParseIP("10.5.1.2").To4(),
		MaxHost: net.ParseIP("10.5.1.5").To4(),
	}, 100)
	if len(hosts) != 4 {
		t.Fatalf("got %d", len(hosts))
	}
}

func TestDiscoverRouterLANNetworksAndEdgeCases(t *testing.T) {
	desc := `<?xml version="1.0"?>
<root><device>
  <presentationURL>http://192.168.10.1/</presentationURL>
  <serviceList><service>
    <serviceType>urn:schemas-upnp-org:service:LANHostConfigManagement:1</serviceType>
    <controlURL>/ctrl</controlURL>
  </service></serviceList>
</device></root>`
	mux := http.NewServeMux()
	mux.HandleFunc("/desc.xml", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(desc))
	})
	mux.HandleFunc("/nodesc.xml", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`<root><device><presentationURL>http://192.168.20.1/</presentationURL></device></root>`))
	})
	mux.HandleFunc("/empty.xml", func(w http.ResponseWriter, _ *http.Request) {})
	mux.HandleFunc("/ctrl", func(w http.ResponseWriter, r *http.Request) {
		buf := make([]byte, 2048)
		n, _ := r.Body.Read(buf)
		body := string(buf[:n])
		switch {
		case strings.Contains(body, "GetAddressRange"):
			// RouterIP is empty and base URL is 127.0.0.1 (not private), so hits else-if minAddr/maxAddr branch.
			_, _ = w.Write([]byte(`<s:Envelope xmlns:s="urn:s" xmlns:u="urn:u"><s:Body><u:GetAddressRangeResponse><u:NewMinAddress>192.168.10.50</u:NewMinAddress><u:NewMaxAddress>192.168.10.99</u:NewMaxAddress></u:GetAddressRangeResponse></s:Body></s:Envelope>`))
		default:
			_, _ = w.Write([]byte(`<s:Envelope><s:Body/></s:Envelope>`))
		}
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	// Passing the same URL twice verifies deduplication in discoverRouterLANNetworks.
	nets := discoverRouterLANNetworks(context.Background(), []string{
		srv.URL + "/desc.xml",
		srv.URL + "/desc.xml",
		srv.URL + "/nodesc.xml",
		srv.URL + "/empty.xml",
		"://bad-url",
	})
	if len(nets) < 2 {
		t.Fatalf("expected at least 2 LAN networks, got %#v", nets)
	}

	// Canceled context stops early.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got := discoverRouterLANNetworks(ctx, []string{srv.URL + "/desc.xml"}); len(got) != 0 {
		t.Fatalf("expected empty on canceled ctx, got %#v", got)
	}
}

func TestIGDHelpers(t *testing.T) {
	// findLANHostConfigControlURL returns empty when service is absent.
	if got := findLANHostConfigControlURL([]byte(`<root><controlURL>/x</controlURL></root>`)); got != "" {
		t.Fatalf("expected empty, got %q", got)
	}

	// resolveURL with invalid ref returns empty.
	base, _ := http.NewRequest(http.MethodGet, "http://192.168.1.1/root.xml", nil)
	if got := resolveURL(base.URL, "://bad"); got != "" {
		t.Fatalf("expected empty for invalid ref, got %q", got)
	}

	// soapActionRaw with empty controlURL or invalid URL returns nil.
	if got := soapActionRaw(context.Background(), http.DefaultClient, "", "GetSubnetMask"); got != nil {
		t.Fatalf("expected nil for empty controlURL, got %q", got)
	}
	if got := soapActionRaw(context.Background(), http.DefaultClient, "://bad", "GetSubnetMask"); got != nil {
		t.Fatalf("expected nil for bad controlURL, got %q", got)
	}

	// extractXMLTag with namespaced tag falls back to xml.NewDecoder.
	nsXML := []byte(`<?xml version="1.0"?><s:Envelope xmlns:s="urn:s" xmlns:u="urn:u"><s:Body><u:NewSubnetMask> 255.255.255.0 </u:NewSubnetMask></s:Body></s:Envelope>`)
	if got := extractXMLTag(nsXML, "NewSubnetMask"); got != "255.255.255.0" {
		t.Fatalf("expected 255.255.255.0 from namespaced XML, got %q", got)
	}
	if got := extractXMLTag(nsXML, "NonExistent"); got != "" {
		t.Fatalf("expected empty for missing tag, got %q", got)
	}

	// firstIP edge cases.
	if ip := firstIP("  "); ip != nil {
		t.Fatalf("expected nil for blank, got %v", ip)
	}
	if ip := firstIP("10.0.0.1, 10.0.0.2"); ip == nil || ip.String() != "10.0.0.1" {
		t.Fatalf("expected 10.0.0.1, got %v", ip)
	}
	if ip := firstIP("router=192.168.1.1/24"); ip == nil || ip.String() != "192.168.1.1" {
		t.Fatalf("expected regex fallback 192.168.1.1, got %v", ip)
	}
	if ip := firstIP("no-ip-here"); ip != nil {
		t.Fatalf("expected nil, got %v", ip)
	}

	// uniqueLANNetworks deduplicates.
	u := uniqueLANNetworks([]lanNetwork{
		{CIDR: "10.0.0.0/24", Via: "igd"},
		{CIDR: "10.0.0.0/24", Via: "igd"},
	})
	if len(u) != 1 {
		t.Fatalf("expected 1 unique network, got %d", len(u))
	}
}
