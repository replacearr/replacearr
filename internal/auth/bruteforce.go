package auth

import (
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/replacearr/replacearr/internal/domain"
)

type bruteForceBucket string

const (
	bucketLogin bruteForceBucket = "login"
	bucketAPI   bruteForceBucket = "api"
)

const bruteForcePruneThreshold = 1024

type bruteForceEntry struct {
	failures    int
	lastFailure time.Time
	lockedUntil time.Time
}

type bruteForceLimiter struct {
	mu      sync.Mutex
	now     func() time.Time
	entries map[bruteForceBucket]map[string]*bruteForceEntry
}

func newBruteForceLimiter() *bruteForceLimiter {
	return &bruteForceLimiter{
		now: time.Now,
		entries: map[bruteForceBucket]map[string]*bruteForceEntry{
			bucketLogin: {},
			bucketAPI:   {},
		},
	}
}

func normalizeIPKey(ip string) string {
	ip = strings.TrimSpace(ip)
	if ip == "" {
		return "unknown"
	}
	return ip
}

// Check returns whether a request from ip is allowed under rule.
// When blocked, retryAfter is the remaining lockout duration.
func (l *bruteForceLimiter) Check(bucket bruteForceBucket, ip string, rule domain.BruteForceRule) (bool, time.Duration) {
	if !rule.Enabled {
		return true, 0
	}
	key := normalizeIPKey(ip)
	now := l.now()

	l.mu.Lock()
	defer l.mu.Unlock()

	bucketMap := l.entries[bucket]
	if bucketMap == nil {
		return true, 0
	}
	entry, ok := bucketMap[key]
	if !ok {
		return true, 0
	}
	if !entry.lockedUntil.IsZero() {
		if now.Before(entry.lockedUntil) {
			return false, entry.lockedUntil.Sub(now)
		}
		delete(bucketMap, key)
	}
	return true, 0
}

// RecordFailure records a failed authentication attempt for ip and returns true
// along with the lockout duration if this failure triggered a lockout.
func (l *bruteForceLimiter) RecordFailure(bucket bruteForceBucket, ip string, rule domain.BruteForceRule) (bool, time.Duration) {
	if !rule.Enabled {
		return false, 0
	}
	rule.Normalize()
	key := normalizeIPKey(ip)
	now := l.now()
	window := time.Duration(rule.LockoutMinutes) * time.Minute

	l.mu.Lock()
	defer l.mu.Unlock()

	bucketMap := l.entries[bucket]
	if bucketMap == nil {
		bucketMap = map[string]*bruteForceEntry{}
		l.entries[bucket] = bucketMap
	}

	entry, ok := bucketMap[key]
	if !ok {
		entry = &bruteForceEntry{}
		bucketMap[key] = entry
	}

	if !entry.lockedUntil.IsZero() && !now.Before(entry.lockedUntil) {
		entry.failures = 0
		entry.lockedUntil = time.Time{}
	}
	if !entry.lastFailure.IsZero() && now.Sub(entry.lastFailure) >= window {
		entry.failures = 0
	}

	entry.failures++
	entry.lastFailure = now

	if len(bucketMap) > bruteForcePruneThreshold {
		l.pruneLocked(bucketMap, now, window)
	}

	if entry.failures >= rule.MaxAttempts {
		entry.lockedUntil = now.Add(window)
		entry.failures = 0
		return true, window
	}
	return false, 0
}

// Reset clears failure state for ip after a successful authentication.
func (l *bruteForceLimiter) Reset(bucket bruteForceBucket, ip string) {
	key := normalizeIPKey(ip)
	l.mu.Lock()
	defer l.mu.Unlock()
	if bucketMap := l.entries[bucket]; bucketMap != nil {
		delete(bucketMap, key)
	}
}

// Clear removes all tracked entries for a single bucket.
func (l *bruteForceLimiter) Clear(bucket bruteForceBucket) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.entries[bucket] = map[string]*bruteForceEntry{}
}

// ClearAll removes all tracked entries across all buckets.
func (l *bruteForceLimiter) ClearAll() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.entries[bucketLogin] = map[string]*bruteForceEntry{}
	l.entries[bucketAPI] = map[string]*bruteForceEntry{}
}

func (l *bruteForceLimiter) pruneLocked(bucketMap map[string]*bruteForceEntry, now time.Time, window time.Duration) {
	for k, e := range bucketMap {
		locked := !e.lockedUntil.IsZero() && now.Before(e.lockedUntil)
		if locked {
			continue
		}
		if now.Sub(e.lastFailure) >= window {
			delete(bucketMap, k)
		}
	}
}

func writeRateLimited(w http.ResponseWriter, kind string, retryAfter time.Duration) {
	secs := int(math.Ceil(retryAfter.Seconds()))
	if secs < 1 {
		secs = 1
	}
	w.Header().Set("Retry-After", strconv.Itoa(secs))
	writeJSON(w, http.StatusTooManyRequests, map[string]any{
		"error":             fmt.Sprintf("too many failed %s attempts; try again in %s", kind, formatRetryDuration(retryAfter)),
		"retryAfterSeconds": secs,
	})
}

func formatRetryDuration(d time.Duration) string {
	secs := int(math.Ceil(d.Seconds()))
	if secs < 1 {
		secs = 1
	}
	if secs < 60 {
		return fmt.Sprintf("%ds", secs)
	}
	mins := secs / 60
	rem := secs % 60
	if rem == 0 {
		return fmt.Sprintf("%dm", mins)
	}
	return fmt.Sprintf("%dm %ds", mins, rem)
}
