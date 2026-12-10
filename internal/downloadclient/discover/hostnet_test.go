package discover

import (
	"net"
	"os"
	"path/filepath"
	"testing"
)

func TestParseLinuxProcNetRoute(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "route")
	// Synthetic host route table: default via docker gw + LAN 10.5.0.0/21 + docker 172.19.0.0/16
	content := `Iface	Destination	Gateway 	Flags	RefCnt	Use	Metric	Mask		MTU	Window	IRTT                                                       
eth0	00000000	010013AC	0003	0	0	0	00000000	0	0	0                                                                               
eth0	0000050A	00000000	0001	0	0	0	00F8FFFF	0	0	0                                                                               
eth0	000013AC	00000000	0001	0	0	0	0000FFFF	0	0	0                                                                               
`
	// 0000050A little-endian = 10.5.0.0, mask 00F8FFFF = 255.255.248.0 (/21)
	// 000013AC = 172.19.0.0, mask 0000FFFF = 255.255.0.0
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	nets := parseLinuxProcNetRoute(path)
	if len(nets) != 1 {
		t.Fatalf("expected only LAN net, got %#v", nets)
	}
	if nets[0].CIDR != "10.5.0.0/21" {
		t.Fatalf("got %q", nets[0].CIDR)
	}
}

func TestParseProcNetHexIP(t *testing.T) {
	ip := parseProcNetHexIP("0000050A")
	if ip.String() != "10.5.0.0" {
		t.Fatalf("got %v", ip)
	}
	if got := parseProcNetHexIP("1234"); got != nil {
		t.Fatalf("expected nil for short hex, got %v", got)
	}
	if got := parseProcNetHexIP("ZZZZZZZZ"); got != nil {
		t.Fatalf("expected nil for invalid hex, got %v", got)
	}
}

func TestHostLANNetworksFromProcRouteAndEdgeCases(t *testing.T) {
	dir1 := t.TempDir()
	dir2 := t.TempDir()
	content := `Iface	Destination	Gateway	Flags	RefCnt	Use	Metric	Mask	MTU	Window	IRTT
short line
eth0	BADHEX00	00000000	0001	0	0	0	00FFFFFF	0	0	0
eth0	08080800	00000000	0001	0	0	0	00FFFFFF	0	0	0
eth0	0000FEA9	00000000	0001	0	0	0	0000FFFF	0	0	0
eth0	0000050A	00000000	0001	0	0	0	00F8FFFF	0	0	0
`
	if err := os.WriteFile(filepath.Join(dir1, "route"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir2, "route"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	nets := hostLANNetworksFromProcRoute("", "  ", filepath.Join(dir1, "missing"), dir1, dir2)
	if len(nets) != 1 || nets[0].CIDR != "10.5.0.0/21" {
		t.Fatalf("expected single deduped 10.5.0.0/21, got %#v", nets)
	}

	if !isDockerOrLinkLocalNet(nil) {
		t.Fatal("nil IP should be treated as docker/link-local")
	}
	if !isDockerOrLinkLocalNet(net.ParseIP("172.20.0.1")) {
		t.Fatal("172.20.0.1 should be docker range")
	}
	if !isDockerOrLinkLocalNet(net.ParseIP("169.254.1.2")) {
		t.Fatal("169.254.1.2 should be link-local")
	}
	if isDockerOrLinkLocalNet(net.ParseIP("10.0.0.1")) {
		t.Fatal("10.0.0.1 should not be docker/link-local")
	}
}
