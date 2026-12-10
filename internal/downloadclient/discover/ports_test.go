package discover

import (
	"context"
	"net"
	"strconv"
	"testing"
	"time"
)

func TestPortsForHostIncludesDefaultsAndSSDP(t *testing.T) {
	ports := portsForHost(HostHint{Host: "10.0.0.5", Ports: []int{30042}}, false)
	want := map[int]bool{8080: true, 9091: true, 30042: true, 8081: true}
	for p := range want {
		found := false
		for _, got := range ports {
			if got == p {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("missing port %d in %#v", p, ports)
		}
	}
	for _, p := range ports {
		if p >= trueNASFrom && p <= trueNASTo && p != 30042 {
			t.Fatalf("unexpected TrueNAS port %d when allowTrueNAS=false", p)
		}
	}
}

func TestPortsForHostTrueNASRangeRequiresFullPortScan(t *testing.T) {
	ports := portsForHost(HostHint{Host: "h", FullPortScan: true}, true)
	if len(ports) < (trueNASTo-trueNASFrom+1)+len(defaultPorts) {
		t.Fatalf("expected TrueNAS range included, got %d ports", len(ports))
	}
	ports = portsForHost(HostHint{Host: "h", FullPortScan: false}, true)
	for _, p := range ports {
		if p >= trueNASFrom && p <= trueNASTo {
			t.Fatalf("subnet peers should not scan TrueNAS range, got %d", p)
		}
	}
}

func TestScanOpenPortsFindsListener(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	_, portStr, _ := net.SplitHostPort(ln.Addr().String())
	port, _ := strconv.Atoi(portStr)

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	open := scanOpenPorts(ctx, []HostHint{{
		Host:  "127.0.0.1",
		Ports: []int{port},
		Via:   "local",
	}}, false)

	found := false
	for _, op := range open {
		if op.Host == "127.0.0.1" && op.Port == port {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected open port %d, got %#v", port, open)
	}
}

func TestMergeHostHintsUnionsPorts(t *testing.T) {
	merged := mergeHostHints(
		[]HostHint{{Host: "a", Via: "local", Ports: []int{8080}}},
		[]HostHint{{Host: "a", Via: "ssdp", Ports: []int{30001}}, {Host: "b", Via: "ssdp"}},
	)
	if len(merged) != 2 {
		t.Fatalf("got %d hosts", len(merged))
	}
	var a HostHint
	for _, h := range merged {
		if h.Host == "a" {
			a = h
		}
	}
	if len(a.Ports) != 2 {
		t.Fatalf("expected unioned ports, got %#v", a.Ports)
	}
}

func TestLocalHostHintsAndHelpers(t *testing.T) {
	hints := localHostHints()
	seen := map[string]HostHint{}
	for _, h := range hints {
		seen[h.Host] = h
	}
	if h, ok := seen["127.0.0.1"]; !ok || h.Via != localVia || !h.FullPortScan {
		t.Fatalf("expected 127.0.0.1 local hint, got %#v", h)
	}
	if h, ok := seen["localhost"]; !ok || h.Via != localVia {
		t.Fatalf("expected localhost local hint, got %#v", h)
	}
	for _, c := range composeHosts {
		if h, ok := seen[c]; !ok || h.Via != composeVia {
			t.Fatalf("expected compose hint %q, got %#v", c, h)
		}
	}

	// Directly exercise network helper paths.
	_ = resolveHostDockerInternal()
	_ = defaultGatewayIP()
	_ = localSubnetCIDRs()
}

func TestSubnetHostHints(t *testing.T) {
	lanNets := []lanNetwork{
		{
			// Empty Via should default to "igd".
			MinHost: net.ParseIP("10.42.0.10").To4(),
			MaxHost: net.ParseIP("10.42.0.12").To4(),
		},
		{
			CIDR: "10.42.1.0/30",
			Via:  "host-route",
		},
		{
			// Public/loopback range should be ignored by addIP.
			MinHost: net.ParseIP("8.8.8.8").To4(),
			MaxHost: net.ParseIP("8.8.8.9").To4(),
			Via:     "igd",
		},
	}
	hints := subnetHostHints(lanNets, []string{"192.168.250.0/30"})
	byHost := map[string]HostHint{}
	for _, h := range hints {
		byHost[h.Host] = h
	}
	if h, ok := byHost["10.42.0.10"]; !ok || h.Via != "igd" || !h.FullPortScan {
		t.Fatalf("expected 10.42.0.10 igd hint, got %#v", h)
	}
	if h, ok := byHost["10.42.1.1"]; !ok || h.Via != "host-route" || !h.FullPortScan {
		t.Fatalf("expected 10.42.1.1 host-route hint, got %#v", h)
	}
	if h, ok := byHost["192.168.250.1"]; !ok || h.Via != subnetVia || !h.FullPortScan {
		t.Fatalf("expected 192.168.250.1 extra CIDR hint, got %#v", h)
	}
	if _, ok := byHost["8.8.8.8"]; ok {
		t.Fatal("public IP should not be included in subnetHostHints")
	}
}

func TestHostsFromLANNetworkAndCIDREdgeCases(t *testing.T) {
	if got := hostsFromLANNetwork(lanNetwork{}, 10); got != nil {
		t.Fatalf("expected nil for empty lanNetwork, got %#v", got)
	}
	if got := hostsFromLANNetwork(lanNetwork{CIDR: "10.0.0.0/30"}, 10); len(got) != 2 {
		t.Fatalf("expected 2 hosts in /30, got %d", len(got))
	}
	for _, bad := range []string{"", "not-a-cidr", "10.0.0.1/32", "10.0.0.0/31", "0.0.0.0/0", "fe80::/64"} {
		if got := hostsInCIDR(bad, 10); got != nil {
			t.Fatalf("expected nil for %q, got %#v", bad, got)
		}
	}
}

func TestEnumerateIPv4EdgeCases(t *testing.T) {
	// IPv6 returns nil.
	_, v6Net, _ := net.ParseCIDR("2001:db8::/64")
	if got := enumerateIPv4Net(v6Net, 10); got != nil {
		t.Fatalf("expected nil for IPv6, got %#v", got)
	}
	// Too wide (/15 -> hostBits=17 > 16) returns nil.
	_, wideNet, _ := net.ParseCIDR("10.0.0.0/15")
	if got := enumerateIPv4Net(wideNet, 10); got != nil {
		t.Fatalf("expected nil for /15, got %#v", got)
	}
	// Reversed range swaps lo and hi.
	rng := enumerateIPv4Range(net.ParseIP("10.0.0.5"), net.ParseIP("10.0.0.3"), 10)
	if len(rng) != 3 || rng[0].String() != "10.0.0.3" || rng[2].String() != "10.0.0.5" {
		t.Fatalf("unexpected reversed range: %#v", rng)
	}
	// Nil/IPv6 range returns nil.
	if got := enumerateIPv4Range(nil, net.ParseIP("10.0.0.1"), 10); got != nil {
		t.Fatalf("expected nil for nil minIP, got %#v", got)
	}
	if got := ipToUint32(net.ParseIP("::1")); got != 0 {
		t.Fatalf("expected 0 for IPv6, got %d", got)
	}
}

func TestParseExtraSubnetsAndNormalizeHost(t *testing.T) {
	if got := ParseExtraSubnets("   "); got != nil {
		t.Fatalf("expected nil for blank input, got %#v", got)
	}
	got := ParseExtraSubnets(" 10.0.0.0/24 , , 192.168.1.0/24 ")
	if len(got) != 2 || got[0] != "10.0.0.0/24" || got[1] != "192.168.1.0/24" {
		t.Fatalf("unexpected ParseExtraSubnets: %#v", got)
	}

	if h := normalizeHost("  "); h != "" {
		t.Fatalf("expected empty, got %q", h)
	}
	if h := normalizeHost(" 192.168.1.5 "); h != "192.168.1.5" {
		t.Fatalf("expected normalized IP, got %q", h)
	}
	if h := normalizeHost(" MyHost.LOCAL "); h != "myhost.local" {
		t.Fatalf("expected lowercased host, got %q", h)
	}
}

func TestMergeHostHintsUpgradesViaAndFullPortScan(t *testing.T) {
	merged := mergeHostHints(
		[]HostHint{{Host: "10.0.0.5", Via: subnetVia, FullPortScan: false}},
		[]HostHint{{Host: "10.0.0.5", Via: ssdpVia, FullPortScan: true, Ports: []int{9091}}},
		[]HostHint{{Host: "10.0.0.6", Via: ""}},
		[]HostHint{{Host: "10.0.0.6", Via: "igd"}},
	)
	byHost := map[string]HostHint{}
	for _, h := range merged {
		byHost[h.Host] = h
	}
	if byHost["10.0.0.5"].Via != ssdpVia || !byHost["10.0.0.5"].FullPortScan {
		t.Fatalf("expected upgraded host hint, got %#v", byHost["10.0.0.5"])
	}
	if byHost["10.0.0.6"].Via != "igd" {
		t.Fatalf("expected empty via to be filled, got %#v", byHost["10.0.0.6"])
	}
}

func TestPortsForHostSkipsInvalidPorts(t *testing.T) {
	ports := portsForHost(HostHint{Host: "10.0.0.5", Ports: []int{0, -5, 70000, 12345}}, false)
	for _, p := range ports {
		if p <= 0 || p > 65535 {
			t.Fatalf("invalid port %d in %#v", p, ports)
		}
	}
}

func TestScanOpenPortsCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	open := scanOpenPorts(ctx, []HostHint{{Host: "127.0.0.1", Ports: []int{8080}}}, false)
	if len(open) != 0 {
		t.Fatalf("expected no open ports on canceled context, got %#v", open)
	}
}
