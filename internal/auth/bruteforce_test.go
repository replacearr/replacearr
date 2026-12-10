package auth

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/replacearr/replacearr/internal/domain"
)

func TestLoginBruteForceLockoutAndExpiry(t *testing.T) {
	svc, _, _ := setupTestService(t)
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	svc.limiter.now = func() time.Time { return now }

	mux := http.NewServeMux()
	svc.RegisterRoutes(mux)

	postLogin := func(ip, password string) *httptest.ResponseRecorder {
		body, _ := json.Marshal(map[string]any{
			"username": "admin",
			"password": password,
		})
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewReader(body))
		req.RemoteAddr = ip + ":54321"
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}

	// Default rule: 3 failed attempts -> 30 minute lockout.
	for i := 1; i <= 3; i++ {
		rec := postLogin("203.0.113.10", "wrong")
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d: expected 401, got %d: %s", i, rec.Code, rec.Body.String())
		}
	}

	// 4th attempt is locked out even with the valid password.
	rec := postLogin("203.0.113.10", "supersecret")
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 when locked out, got %d: %s", rec.Code, rec.Body.String())
	}
	retryAfter, err := strconv.Atoi(rec.Header().Get("Retry-After"))
	if err != nil || retryAfter != 1800 {
		t.Fatalf("expected Retry-After=1800, got %q (err=%v)", rec.Header().Get("Retry-After"), err)
	}

	// A different IP is not affected.
	other := postLogin("203.0.113.11", "supersecret")
	if other.Code != http.StatusOK {
		t.Fatalf("expected other IP to succeed with 200, got %d: %s", other.Code, other.Body.String())
	}

	// Still locked after 29m59s.
	now = now.Add(29*time.Minute + 59*time.Second)
	rec = postLogin("203.0.113.10", "supersecret")
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 before lockout expiry, got %d", rec.Code)
	}

	// Unlocked at 30m.
	now = now.Add(1 * time.Second)
	rec = postLogin("203.0.113.10", "supersecret")
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 after lockout expiry, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestLoginSuccessResetsFailureCount(t *testing.T) {
	svc, _, _ := setupTestService(t)
	mux := http.NewServeMux()
	svc.RegisterRoutes(mux)

	postLogin := func(password string) int {
		body, _ := json.Marshal(map[string]any{
			"username": "admin",
			"password": password,
		})
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewReader(body))
		req.RemoteAddr = "203.0.113.20:1234"
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec.Code
	}

	if code := postLogin("wrong"); code != http.StatusUnauthorized {
		t.Fatalf("attempt 1: expected 401, got %d", code)
	}
	if code := postLogin("wrong"); code != http.StatusUnauthorized {
		t.Fatalf("attempt 2: expected 401, got %d", code)
	}
	if code := postLogin("supersecret"); code != http.StatusOK {
		t.Fatalf("valid login: expected 200, got %d", code)
	}
	// Counter reset; two more failures should still not lock out.
	if code := postLogin("wrong"); code != http.StatusUnauthorized {
		t.Fatalf("post-reset attempt 1: expected 401, got %d", code)
	}
	if code := postLogin("wrong"); code != http.StatusUnauthorized {
		t.Fatalf("post-reset attempt 2: expected 401, got %d", code)
	}
	if code := postLogin("supersecret"); code != http.StatusOK {
		t.Fatalf("post-reset valid login: expected 200, got %d", code)
	}
}

func TestAPIBruteForceLockoutIndependentOfLogin(t *testing.T) {
	svc, _, _ := setupTestService(t)
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	svc.limiter.now = func() time.Time { return now }

	mux := http.NewServeMux()
	svc.RegisterRoutes(mux)

	const attackerIP = "198.51.100.77"
	callAPI := func(apiKey string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
		req.RemoteAddr = attackerIP + ":9000"
		if apiKey != "" {
			req.Header.Set("X-Api-Key", apiKey)
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}

	// Missing credentials do not increment failure count.
	for i := 0; i < 4; i++ {
		if rec := callAPI(""); rec.Code != http.StatusUnauthorized {
			t.Fatalf("no-cred request %d: expected 401, got %d", i+1, rec.Code)
		}
	}

	// 3 bad API keys trigger 30m API lockout.
	for i := 1; i <= 3; i++ {
		rec := callAPI("bad-key-" + strconv.Itoa(i))
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("bad key %d: expected 401, got %d", i, rec.Code)
		}
	}

	// 4th API request is blocked with 429 even with the valid master API key.
	rec := callAPI(svc.GetMasterAPIKey())
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 when API locked out, got %d: %s", rec.Code, rec.Body.String())
	}

	// Login bucket is independent: login from the same IP still succeeds.
	loginBody, _ := json.Marshal(map[string]any{
		"username": "admin",
		"password": "supersecret",
	})
	loginReq := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewReader(loginBody))
	loginReq.RemoteAddr = attackerIP + ":9001"
	loginRec := httptest.NewRecorder()
	mux.ServeHTTP(loginRec, loginReq)
	if loginRec.Code != http.StatusOK {
		t.Fatalf("expected login bucket to remain unlocked, got %d: %s", loginRec.Code, loginRec.Body.String())
	}

	// Clear lockouts via admin endpoint from another IP.
	clearReq := httptest.NewRequest(http.MethodPost, "/api/v1/auth/lockouts/clear", nil)
	clearReq.RemoteAddr = "198.51.100.1:9002"
	clearReq.Header.Set("X-Api-Key", svc.GetMasterAPIKey())
	clearRec := httptest.NewRecorder()
	mux.ServeHTTP(clearRec, clearReq)
	if clearRec.Code != http.StatusOK {
		t.Fatalf("expected 200 clearing lockouts, got %d: %s", clearRec.Code, clearRec.Body.String())
	}

	// Now valid API key works again from attackerIP.
	rec = callAPI(svc.GetMasterAPIKey())
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 after clearing lockouts, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestBruteForceConfigUpdateAndDisable(t *testing.T) {
	svc, _, _ := setupTestService(t)
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	svc.limiter.now = func() time.Time { return now }

	// Custom rule: 2 attempts, 10 minute lockout for API; login disabled.
	svc.SetBruteForceConfig(domain.BruteForceConfig{
		Login: domain.BruteForceRule{Enabled: false, MaxAttempts: 2, LockoutMinutes: 10},
		API:   domain.BruteForceRule{Enabled: true, MaxAttempts: 2, LockoutMinutes: 10},
	})

	mux := http.NewServeMux()
	svc.RegisterRoutes(mux)

	// Login disabled: 5 bad attempts never lock out.
	for i := 0; i < 5; i++ {
		body, _ := json.Marshal(map[string]any{"username": "admin", "password": "wrong"})
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewReader(body))
		req.RemoteAddr = "203.0.113.50:1111"
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("disabled login attempt %d: expected 401, got %d", i+1, rec.Code)
		}
	}

	// API: 2 bad attempts lock out for 10m (600s).
	for i := 0; i < 2; i++ {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me?apikey=wrong", nil)
		req.RemoteAddr = "203.0.113.50:1111"
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("api attempt %d: expected 401, got %d", i+1, rec.Code)
		}
	}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	req.RemoteAddr = "203.0.113.50:1111"
	req.Header.Set("X-Api-Key", svc.GetMasterAPIKey())
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 on 3rd API call, got %d", rec.Code)
	}
	if rec.Header().Get("Retry-After") != "600" {
		t.Fatalf("expected Retry-After=600, got %q", rec.Header().Get("Retry-After"))
	}

	// Disabling API protection immediately unlocks.
	svc.SetBruteForceConfig(domain.BruteForceConfig{
		Login: domain.BruteForceRule{Enabled: false, MaxAttempts: 2, LockoutMinutes: 10},
		API:   domain.BruteForceRule{Enabled: false, MaxAttempts: 2, LockoutMinutes: 10},
	})
	req = httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	req.RemoteAddr = "203.0.113.50:1111"
	req.Header.Set("X-Api-Key", svc.GetMasterAPIKey())
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 after disabling API brute force protection, got %d", rec.Code)
	}
}
