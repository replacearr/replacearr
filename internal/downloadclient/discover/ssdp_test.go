package discover

import (
	"context"
	"fmt"
	"net"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestParseSSDPLocation(t *testing.T) {
	raw := "HTTP/1.1 200 OK\r\nCACHE-CONTROL: max-age=120\r\nLOCATION: http://192.168.1.50:1400/xml/device_description.xml\r\nST: upnp:rootdevice\r\n\r\n"
	host, port, loc := parseSSDPLocation(raw)
	if host != "192.168.1.50" || port != 1400 {
		t.Fatalf("got %s:%d", host, port)
	}
	if !strings.Contains(loc, "device_description.xml") {
		t.Fatalf("location %q", loc)
	}
}

func TestParseSSDPLocationCaseInsensitive(t *testing.T) {
	raw := "HTTP/1.1 200 OK\r\nLocation: http://10.0.0.2:8080/rootDesc.xml\r\n\r\n"
	host, port, _ := parseSSDPLocation(raw)
	if host != "10.0.0.2" || port != 8080 {
		t.Fatalf("got %s:%d", host, port)
	}
}

func TestParseSSDPLocationMissing(t *testing.T) {
	host, port, loc := parseSSDPLocation("HTTP/1.1 200 OK\r\nST: ssdp:all\r\n\r\n")
	if host != "" || port != 0 || loc != "" {
		t.Fatalf("expected empty, got %s:%d %q", host, port, loc)
	}
}

func TestAppendUniquePort(t *testing.T) {
	ports := appendUniquePort(nil, 8080)
	ports = appendUniquePort(ports, 8080)
	ports = appendUniquePort(ports, 9091)
	ports = appendUniquePort(ports, 0)
	ports = appendUniquePort(ports, 70000)
	if len(ports) != 2 || ports[0] != 8080 || ports[1] != 9091 {
		t.Fatalf("got %#v", ports)
	}
}

func TestParseSSDPLocationMalformedURL(t *testing.T) {
	raw := "HTTP/1.1 200 OK\r\nLOCATION: ://bad-url\r\n\r\n"
	host, port, loc := parseSSDPLocation(raw)
	if host != "" || port != 0 || loc != "" {
		t.Fatalf("expected empty for malformed URL, got %s:%d %q", host, port, loc)
	}
}

func TestRecordSSDPReplyAndFinishSSDP(t *testing.T) {
	var mu sync.Mutex
	byHost := map[string]*HostHint{}
	locations := map[string]struct{}{}

	recordSSDPReply(&mu, byHost, locations, "HTTP/1.1 200 OK\r\nLOCATION: http://10.0.0.1:1900/desc.xml\r\n\r\n")
	recordSSDPReply(&mu, byHost, locations, "HTTP/1.1 200 OK\r\nLOCATION: http://10.0.0.1:8080/other.xml\r\n\r\n")
	recordSSDPReply(&mu, byHost, locations, "HTTP/1.1 200 OK\r\nST: ssdp:all\r\n\r\n")

	// Fill up to ssdpMaxHosts + 2 to exercise the cap.
	for i := 0; i < ssdpMaxHosts+2; i++ {
		raw := fmt.Sprintf("HTTP/1.1 200 OK\r\nLOCATION: http://10.1.0.%d:1900/d.xml\r\n\r\n", i+1)
		recordSSDPReply(&mu, byHost, locations, raw)
	}

	res := finishSSDP(byHost, locations)
	if len(res.Hosts) != ssdpMaxHosts {
		t.Fatalf("expected capped at %d hosts, got %d", ssdpMaxHosts, len(res.Hosts))
	}
	if len(res.LocationURLs) == 0 {
		t.Fatal("expected recorded location URLs")
	}
	h := byHost["10.0.0.1"]
	if h == nil || len(h.Ports) != 2 {
		t.Fatalf("expected 10.0.0.1 with 2 ports, got %#v", h)
	}
}

func TestDrainSSDPReceivesPacketAndRespectsCancel(t *testing.T) {
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	sender, err := net.DialUDP("udp4", nil, c.LocalAddr().(*net.UDPAddr))
	if err != nil {
		t.Fatal(err)
	}
	defer sender.Close()

	var mu sync.Mutex
	byHost := map[string]*HostHint{}
	locations := map[string]struct{}{}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		drainSSDP(ctx, c, &mu, byHost, locations, time.Now().Add(2*time.Second))
	}()

	payload := "HTTP/1.1 200 OK\r\nLOCATION: http://192.168.50.10:5000/rootDesc.xml\r\n\r\n"
	if _, err := sender.Write([]byte(payload)); err != nil {
		t.Fatal(err)
	}

	// Wait briefly for packet to be processed, then cancel.
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		_, ok := byHost["192.168.50.10"]
		mu.Unlock()
		if ok {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	<-done

	if _, ok := byHost["192.168.50.10"]; !ok {
		t.Fatalf("expected drainSSDP to record 192.168.50.10, got %#v", byHost)
	}
}

func TestDiscoverSSDPShortWindowAndExpiredCtx(t *testing.T) {
	// Expired context returns immediately.
	expiredCtx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	got := discoverSSDP(expiredCtx, 50*time.Millisecond)
	if len(got.Hosts) != 0 || len(got.LocationURLs) != 0 {
		t.Fatalf("expected empty result on expired ctx, got %#v", got)
	}

	// Very short wait exercises socket setup, send, localIPv4Addrs, and drain.
	ctx, cancel2 := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel2()
	_ = discoverSSDP(ctx, 0)

	// Already-canceled context with future deadline hits ctx.Done() in loop.
	ctx3, cancel3 := context.WithTimeout(context.Background(), time.Second)
	cancel3()
	_ = discoverSSDP(ctx3, 200*time.Millisecond)
}
