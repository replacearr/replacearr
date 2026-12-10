package applog

import (
	"fmt"
	"testing"
)

func resetForTest() {
	mu.Lock()
	defer mu.Unlock()
	ring = make([]Entry, 0, maxEntries)
	minLevel = "info"
}

func TestLoggingLevelsAndList(t *testing.T) {
	resetForTest()
	defer resetForTest()

	SetMinLevel("")
	if minLevel != "info" {
		t.Fatalf("expected default minLevel info, got %q", minLevel)
	}

	Debug("svc", "filtered-debug")
	Info("svc", "hello-info")
	Warn("svc", "hello-warn")
	Error("svc", "hello-error")

	all := List("", 0)
	if len(all) != 3 {
		t.Fatalf("expected 3 entries (debug filtered), got %d", len(all))
	}
	// List returns newest first.
	if all[0].Level != "error" || all[0].Message != "hello-error" {
		t.Fatalf("unexpected first entry: %+v", all[0])
	}
	if all[1].Level != "warn" || all[2].Level != "info" {
		t.Fatalf("unexpected order: %+v", all)
	}

	// Filter by level.
	warns := List("warn", 10)
	if len(warns) != 1 || warns[0].Message != "hello-warn" {
		t.Fatalf("expected 1 warn entry, got %+v", warns)
	}

	// Allow debug.
	SetMinLevel("debug")
	Debug("dbg", "now-visible")
	got := List("debug", 5)
	if len(got) != 1 || got[0].Message != "now-visible" || got[0].Logger != "dbg" {
		t.Fatalf("expected debug entry, got %+v", got)
	}

	// Limit clamping (> maxEntries falls back to 200).
	limited := List("", maxEntries+10)
	if len(limited) != 4 {
		t.Fatalf("expected 4 entries, got %d", len(limited))
	}
}

func TestRingBufferEviction(t *testing.T) {
	resetForTest()
	defer resetForTest()

	SetMinLevel("info")
	total := maxEntries + 25
	for i := 0; i < total; i++ {
		Info("ring", fmt.Sprintf("msg-%d", i))
	}

	entries := List("", maxEntries)
	if len(entries) != maxEntries {
		t.Fatalf("expected %d entries, got %d", maxEntries, len(entries))
	}
	if entries[0].Message != fmt.Sprintf("msg-%d", total-1) {
		t.Fatalf("expected newest msg-%d, got %s", total-1, entries[0].Message)
	}
	if entries[len(entries)-1].Message != "msg-25" {
		t.Fatalf("expected oldest retained msg-25, got %s", entries[len(entries)-1].Message)
	}
}
