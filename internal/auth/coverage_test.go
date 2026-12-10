package auth

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/replacearr/replacearr/internal/config"
	"github.com/replacearr/replacearr/internal/db"
	"github.com/replacearr/replacearr/internal/domain"
)

func TestNewServiceValidationAndDefaults(t *testing.T) {
	if _, err := NewService(nil, nil); err == nil {
		t.Fatal("expected error for nil store")
	}

	tmpDir := t.TempDir()
	store, err := db.Open(filepath.Join(tmpDir, "defaults.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	cfg := &config.Config{ConfigDir: tmpDir}
	svc, err := NewService(store, cfg)
	if err != nil {
		t.Fatalf("NewService with empty defaults: %v", err)
	}
	if svc.cfg.AdminUser != "admin" || svc.cfg.AdminPass != "replacearr" || svc.cfg.JWTSecret == "" {
		t.Fatalf("expected defaults populated, got %+v", svc.cfg)
	}

	// Nil limiter helper paths
	svcNoLimiter := &Service{store: store, cfg: cfg}
	if ok, retry := svcNoLimiter.checkBruteForce(bucketLogin, "1.2.3.4"); !ok || retry != 0 {
		t.Fatalf("expected nil limiter check to allow, got %v %v", ok, retry)
	}
	if locked, retry := svcNoLimiter.recordBruteForceFailure(bucketLogin, "1.2.3.4"); locked || retry != 0 {
		t.Fatalf("expected nil limiter record to not lock, got %v %v", locked, retry)
	}
	svcNoLimiter.resetBruteForce(bucketLogin, "1.2.3.4")
}

func TestEnsureBootstrapBranches(t *testing.T) {
	// 1. Fresh DB with pre-existing api_key.txt reuses that key.
	tmpDir := t.TempDir()
	presetKey := "0123456789abcdef0123456789abcdef"
	if err := os.WriteFile(filepath.Join(tmpDir, "api_key.txt"), []byte(presetKey+"\n"), 0o600); err != nil {
		t.Fatalf("write preset key: %v", err)
	}
	store, err := db.Open(filepath.Join(tmpDir, "bootstrap.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	cfg := &config.Config{
		ConfigDir: tmpDir,
		JWTSecret: "bootstrap-test-secret",
		AdminUser: "admin",
		AdminPass: "secret",
	}
	svc, err := NewService(store, cfg)
	if err != nil {
		t.Fatalf("NewService preset key: %v", err)
	}
	if got := svc.GetMasterAPIKey(); got != presetKey {
		t.Fatalf("expected preset master key %q, got %q", presetKey, got)
	}

	// 2. Re-bootstrapping with existing users & master key reloads from DB and writes api_key.txt.
	_ = os.Remove(filepath.Join(tmpDir, "api_key.txt"))
	svc2, err := NewService(store, cfg)
	if err != nil {
		t.Fatalf("NewService reload existing master key: %v", err)
	}
	if got := svc2.GetMasterAPIKey(); got != presetKey {
		t.Fatalf("expected reloaded master key %q, got %q", presetKey, got)
	}
	if b, err := os.ReadFile(filepath.Join(tmpDir, "api_key.txt")); err != nil || string(b) != presetKey {
		t.Fatalf("expected api_key.txt rewritten with %q, got %q err=%v", presetKey, string(b), err)
	}

	// 3. Existing users without MasterKeyName falls back to first key in DB.
	masterRow, err := store.GetAPIKeyByName(MasterKeyName)
	if err != nil {
		t.Fatalf("get master key row: %v", err)
	}
	if err := store.DeleteAPIKey(masterRow.ID); err != nil {
		t.Fatalf("delete master key: %v", err)
	}
	altKey, err := svc2.GenerateAPIKey("Secondary", 1, "all", domain.AllPermissions)
	if err != nil {
		t.Fatalf("generate secondary key: %v", err)
	}
	svc3, err := NewService(store, cfg)
	if err != nil {
		t.Fatalf("NewService fallback to first key: %v", err)
	}
	if got := svc3.GetMasterAPIKey(); got != altKey.RawKey {
		t.Fatalf("expected fallback key %q, got %q", altKey.RawKey, got)
	}

	// 4. Existing users with no keys in DB falls back to api_key.txt on disk.
	if err := store.DeleteAPIKey(altKey.ID); err != nil {
		t.Fatalf("delete secondary key: %v", err)
	}
	diskKey := "fedcba9876543210fedcba9876543210"
	if err := os.WriteFile(filepath.Join(tmpDir, "api_key.txt"), []byte(diskKey), 0o600); err != nil {
		t.Fatalf("write disk key: %v", err)
	}
	svc4, err := NewService(store, cfg)
	if err != nil {
		t.Fatalf("NewService fallback to disk key: %v", err)
	}
	if got := svc4.GetMasterAPIKey(); got != diskKey {
		t.Fatalf("expected disk fallback key %q, got %q", diskKey, got)
	}
}

func TestRotateMasterAPIKey(t *testing.T) {
	svc, store, tmpDir := setupTestService(t)
	oldKey := svc.GetMasterAPIKey()

	newKey, err := svc.RotateMasterAPIKey()
	if err != nil {
		t.Fatalf("RotateMasterAPIKey: %v", err)
	}
	if newKey == "" || newKey == oldKey || len(newKey) != 32 {
		t.Fatalf("unexpected rotated key: old=%q new=%q", oldKey, newKey)
	}
	if svc.GetMasterAPIKey() != newKey {
		t.Fatalf("GetMasterAPIKey() = %q, want %q", svc.GetMasterAPIKey(), newKey)
	}
	if _, _, err := svc.ValidateAPIKey(oldKey, "all"); !errors.Is(err, ErrInvalidAPIKey) {
		t.Fatalf("expected old key invalid, got %v", err)
	}
	if _, _, err := svc.ValidateAPIKey(newKey, "all"); err != nil {
		t.Fatalf("expected new key valid, got %v", err)
	}
	diskBytes, err := os.ReadFile(filepath.Join(tmpDir, "api_key.txt"))
	if err != nil || string(diskBytes) != newKey {
		t.Fatalf("expected api_key.txt updated to %q, got %q err=%v", newKey, string(diskBytes), err)
	}

	// Deleting master key makes RotateMasterAPIKey return an error.
	masterRow, err := store.GetAPIKeyByName(MasterKeyName)
	if err != nil {
		t.Fatalf("get master key: %v", err)
	}
	_ = store.DeleteAPIKey(masterRow.ID)
	if _, err := svc.RotateMasterAPIKey(); err == nil {
		t.Fatal("expected error rotating missing master key")
	}
}

func TestUsersRolesAPIKeysHandlersCRUD(t *testing.T) {
	svc, store, _ := setupTestService(t)
	mux := http.NewServeMux()
	svc.RegisterRoutes(mux)

	apiKey := svc.GetMasterAPIKey()
	doReq := func(method, path string, body any) *httptest.ResponseRecorder {
		t.Helper()
		var reader *bytes.Reader
		switch v := body.(type) {
		case nil:
			reader = bytes.NewReader(nil)
		case string:
			reader = bytes.NewReader([]byte(v))
		default:
			b, err := json.Marshal(v)
			if err != nil {
				t.Fatalf("marshal body: %v", err)
			}
			reader = bytes.NewReader(b)
		}
		req := httptest.NewRequest(method, path, reader)
		req.Header.Set("X-Api-Key", apiKey)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}

	// Users: List
	rec := doReq(http.MethodGet, "/api/v1/users", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("list users status %d: %s", rec.Code, rec.Body.String())
	}

	// Users: Create validation errors
	if rec := doReq(http.MethodPost, "/api/v1/users", "{bad-json"); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on bad json create user, got %d", rec.Code)
	}
	if rec := doReq(http.MethodPost, "/api/v1/users", map[string]any{"username": "", "password": ""}); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on missing username/password, got %d", rec.Code)
	}
	if rec := doReq(http.MethodPost, "/api/v1/users", map[string]any{"username": "u1", "password": "pw", "roleName": "nonexistent"}); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on invalid roleName, got %d", rec.Code)
	}

	// Users: Create with default viewer role (empty roleId/roleName/role)
	rec = doReq(http.MethodPost, "/api/v1/users", map[string]any{
		"username": "alice",
		"email":    "alice@example.com",
		"password": "password123",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create alice status %d: %s", rec.Code, rec.Body.String())
	}
	var alice domain.User
	if err := json.Unmarshal(rec.Body.Bytes(), &alice); err != nil {
		t.Fatalf("unmarshal alice: %v", err)
	}

	// Users: Create with "role" fallback field
	rec = doReq(http.MethodPost, "/api/v1/users", map[string]any{
		"username": "bob",
		"email":    "bob@example.com",
		"password": "password123",
		"role":     "admin",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create bob status %d: %s", rec.Code, rec.Body.String())
	}

	// Users: Create duplicate username -> 400
	if rec := doReq(http.MethodPost, "/api/v1/users", map[string]any{
		"username": "alice",
		"password": "password123",
	}); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on duplicate username, got %d", rec.Code)
	}

	// Users: Update errors
	if rec := doReq(http.MethodPut, "/api/v1/users/notanid", map[string]any{}); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on bad user id, got %d", rec.Code)
	}
	if rec := doReq(http.MethodPut, "/api/v1/users/999999", map[string]any{}); rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 on missing user, got %d", rec.Code)
	}
	if rec := doReq(http.MethodPut, fmt.Sprintf("/api/v1/users/%d", alice.ID), "{bad"); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on bad json update user, got %d", rec.Code)
	}

	// Users: Update email, roleName, isActive, password
	rec = doReq(http.MethodPut, fmt.Sprintf("/api/v1/users/%d", alice.ID), map[string]any{
		"email":    "alice.new@example.com",
		"roleName": "admin",
		"isActive": false,
		"password": "newpassword123",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("update alice status %d: %s", rec.Code, rec.Body.String())
	}
	var updatedAlice domain.User
	_ = json.Unmarshal(rec.Body.Bytes(), &updatedAlice)
	if updatedAlice.Email != "alice.new@example.com" || updatedAlice.IsActive {
		t.Fatalf("unexpected updated alice: %+v", updatedAlice)
	}

	// Inactive user cannot authenticate
	if _, _, _, err := svc.Authenticate("alice", "newpassword123", LoginOptions{}); !errors.Is(err, ErrInactiveUser) {
		t.Fatalf("expected ErrInactiveUser, got %v", err)
	}

	// Users: Update via role field and roleId
	rec = doReq(http.MethodPut, fmt.Sprintf("/api/v1/users/%d", alice.ID), map[string]any{
		"role":     "viewer",
		"isActive": true,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("update alice via role field status %d: %s", rec.Code, rec.Body.String())
	}
	adminRole, _ := store.GetRoleByName("admin")
	rec = doReq(http.MethodPut, fmt.Sprintf("/api/v1/users/%d", alice.ID), map[string]any{
		"roleId": adminRole.ID,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("update alice via roleId status %d: %s", rec.Code, rec.Body.String())
	}

	// Users: Delete validation + success
	if rec := doReq(http.MethodDelete, "/api/v1/users/abc", nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on bad delete user id, got %d", rec.Code)
	}
	if rec := doReq(http.MethodDelete, fmt.Sprintf("/api/v1/users/%d", alice.ID), nil); rec.Code != http.StatusOK {
		t.Fatalf("delete alice status %d: %s", rec.Code, rec.Body.String())
	}

	// Roles: List, Create validation, Update validation + success
	if rec := doReq(http.MethodGet, "/api/v1/roles", nil); rec.Code != http.StatusOK {
		t.Fatalf("list roles status %d", rec.Code)
	}
	if rec := doReq(http.MethodPost, "/api/v1/roles", "{bad"); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on bad json create role, got %d", rec.Code)
	}
	if rec := doReq(http.MethodPost, "/api/v1/roles", map[string]any{"name": "   "}); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on empty role name, got %d", rec.Code)
	}
	rec = doReq(http.MethodPost, "/api/v1/roles", map[string]any{
		"name":        "operator",
		"description": "Ops",
		"permissions": []string{domain.PermTVRead},
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create role status %d: %s", rec.Code, rec.Body.String())
	}
	var opRole domain.Role
	_ = json.Unmarshal(rec.Body.Bytes(), &opRole)

	// Duplicate role name -> 400
	if rec := doReq(http.MethodPost, "/api/v1/roles", map[string]any{"name": "operator"}); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on duplicate role, got %d", rec.Code)
	}
	if rec := doReq(http.MethodPut, "/api/v1/roles/bad", map[string]any{}); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on bad role id, got %d", rec.Code)
	}
	if rec := doReq(http.MethodPut, fmt.Sprintf("/api/v1/roles/%d", opRole.ID), "{bad"); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on bad json update role, got %d", rec.Code)
	}
	if rec := doReq(http.MethodPut, fmt.Sprintf("/api/v1/roles/%d", opRole.ID), map[string]any{
		"description": "Updated ops",
		"permissions": []string{domain.PermTVRead, domain.PermMoviesRead},
	}); rec.Code != http.StatusOK {
		t.Fatalf("update role status %d: %s", rec.Code, rec.Body.String())
	}
	if rec := doReq(http.MethodPut, "/api/v1/roles/999999", map[string]any{"description": "missing"}); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on missing role update, got %d", rec.Code)
	}

	// API Keys: List, Create validation, Delete validation + success
	if rec := doReq(http.MethodGet, "/api/v1/apikeys", nil); rec.Code != http.StatusOK {
		t.Fatalf("list apikeys status %d", rec.Code)
	}
	if rec := doReq(http.MethodPost, "/api/v1/apikeys", "{bad"); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on bad json create apikey, got %d", rec.Code)
	}
	rec = doReq(http.MethodPost, "/api/v1/apikeys", map[string]any{
		"name":   "",
		"scope":  "",
		"userId": 1,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create default apikey status %d: %s", rec.Code, rec.Body.String())
	}
	var createdKey domain.APIKey
	_ = json.Unmarshal(rec.Body.Bytes(), &createdKey)
	if createdKey.Name != "API Key" || createdKey.Scope != "all" {
		t.Fatalf("expected defaulted name/scope, got %+v", createdKey)
	}
	if rec := doReq(http.MethodDelete, "/api/v1/apikeys/bad", nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on bad apikey id, got %d", rec.Code)
	}
	if rec := doReq(http.MethodDelete, fmt.Sprintf("/api/v1/apikeys/%d", createdKey.ID), nil); rec.Code != http.StatusOK {
		t.Fatalf("delete apikey status %d: %s", rec.Code, rec.Body.String())
	}
}

func TestHandlersEdgeCasesAndSessionRevocation(t *testing.T) {
	svc, _, _ := setupTestService(t)
	mux := http.NewServeMux()
	svc.RegisterRoutes(mux)

	// Bad JSON on login
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader("{bad"))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on bad login json, got %d", rec.Code)
	}

	// Direct calls to handlers without user/session in context -> 401
	for _, tc := range []struct {
		name    string
		handler http.HandlerFunc
	}{
		{"me", svc.handleMe},
		{"listSessions", svc.handleListSessions},
		{"revokeSession", svc.handleRevokeSession},
		{"revokeOtherSessions", svc.handleRevokeOtherSessions},
	} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		tc.handler(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s without user expected 401, got %d", tc.name, rec.Code)
		}
	}

	// API key auth has user but no session -> revoke-others returns 401
	req = httptest.NewRequest(http.MethodPost, "/api/v1/auth/sessions/revoke-others", nil)
	req.Header.Set("X-Api-Key", svc.GetMasterAPIKey())
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on revoke-others without session, got %d", rec.Code)
	}

	// Login to get a real session, then test revoke nonexistent and revoke current session
	_, token, sess, err := svc.Authenticate("admin", "supersecret", LoginOptions{
		UserAgent: strings.Repeat("A", 600),
		IPAddress: strings.Repeat("1", 100),
	})
	if err != nil {
		t.Fatalf("Authenticate: %v", err)
	}
	if len(sess.UserAgent) != 512 || len(sess.IPAddress) != 64 {
		t.Fatalf("expected truncated metadata, got ua=%d ip=%d", len(sess.UserAgent), len(sess.IPAddress))
	}

	// Revoke nonexistent session -> 404
	req = httptest.NewRequest(http.MethodDelete, "/api/v1/auth/sessions/does-not-exist", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 on nonexistent session, got %d", rec.Code)
	}

	// Revoke current session -> 200 and clears cookie
	req = httptest.NewRequest(http.MethodDelete, "/api/v1/auth/sessions/"+sess.ID, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 revoking current session, got %d: %s", rec.Code, rec.Body.String())
	}
	var cleared bool
	for _, c := range rec.Result().Cookies() {
		if c.Name == "replacearr_token" && c.MaxAge < 0 {
			cleared = true
		}
	}
	if !cleared {
		t.Fatal("expected replacearr_token cookie to be cleared when revoking current session")
	}

	// Logout with cookie and without any token exercises extractBearerOrCookieToken branches
	_, token2, _, err := svc.Authenticate("admin", "supersecret", LoginOptions{})
	if err != nil {
		t.Fatalf("Authenticate 2: %v", err)
	}
	req = httptest.NewRequest(http.MethodPost, "/api/v1/auth/logout", nil)
	req.AddCookie(&http.Cookie{Name: "replacearr_token", Value: token2})
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("logout with cookie status %d", rec.Code)
	}

	req = httptest.NewRequest(http.MethodPost, "/api/v1/auth/logout", nil)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("logout without token status %d", rec.Code)
	}
}

func TestTokenValidationAndHelperEdgeCases(t *testing.T) {
	svc, store, _ := setupTestService(t)

	// Context helpers with nil
	if UserFromContext(nil) != nil || APIKeyFromContext(nil) != nil || SessionFromContext(nil) != nil {
		t.Fatal("expected nil from nil context helpers")
	}

	// clientIP / remoteIP / isTrustedProxy edge cases
	if got := clientIP(nil); got != "" {
		t.Fatalf("clientIP(nil) = %q, want empty", got)
	}
	if got := remoteIP(""); got != "" {
		t.Fatalf("remoteIP(\"\") = %q, want empty", got)
	}
	if got := remoteIP("203.0.113.5"); got != "203.0.113.5" {
		t.Fatalf("remoteIP bare IP = %q", got)
	}
	if got := remoteIP("not-an-ip"); got != "not-an-ip" {
		t.Fatalf("remoteIP non-IP = %q", got)
	}
	if got := remoteIP("not-an-ip:8080"); got != "not-an-ip" {
		t.Fatalf("remoteIP host:port non-IP = %q", got)
	}
	if isTrustedProxy("invalid") {
		t.Fatal("invalid IP should not be trusted proxy")
	}
	if !isTrustedProxy("100.64.0.1") {
		t.Fatal("CGNAT IP should be trusted proxy")
	}

	// prefixKey short string
	if got := prefixKey("abc"); got != "abc" {
		t.Fatalf("prefixKey short = %q, want abc", got)
	}

	// RevokeSession empty
	if err := svc.RevokeSession("   "); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("expected ErrInvalidToken for empty session id, got %v", err)
	}

	// ValidateToken edge cases
	if _, _, err := svc.ValidateToken("   ", ""); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("expected ErrInvalidToken for blank token, got %v", err)
	}
	if _, _, err := svc.ValidateToken("not-a-jwt", ""); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("expected ErrInvalidToken for malformed token, got %v", err)
	}
	if sid := svc.SessionIDFromToken(""); sid != "" {
		t.Fatalf("expected empty sid for blank token, got %q", sid)
	}
	if sid := svc.SessionIDFromToken("not-a-jwt"); sid != "" {
		t.Fatalf("expected empty sid for malformed token, got %q", sid)
	}

	// Wrong signing method (RS256)
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate rsa key: %v", err)
	}
	rsaTok, err := jwt.NewWithClaims(jwt.SigningMethodRS256, Claims{UserID: 1}).SignedString(rsaKey)
	if err != nil {
		t.Fatalf("sign rsa token: %v", err)
	}
	if _, _, err := svc.ValidateToken(rsaTok, ""); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("expected ErrInvalidToken for RS256 token, got %v", err)
	}
	if sid := svc.SessionIDFromToken(rsaTok); sid != "" {
		t.Fatalf("expected empty sid for RS256 token, got %q", sid)
	}

	// Token with only RegisteredClaims.ID (no Claims.SessionID) and expired session
	expiredSess := &domain.AuthSession{
		ID:         "expired-session-id",
		UserID:     1,
		CreatedAt:  time.Now().UTC().Add(-2 * time.Hour),
		LastSeenAt: time.Now().UTC().Add(-2 * time.Hour),
		ExpiresAt:  time.Now().UTC().Add(-1 * time.Hour),
	}
	if err := store.CreateAuthSession(expiredSess); err != nil {
		t.Fatalf("create expired session: %v", err)
	}
	fallbackTok, err := jwt.NewWithClaims(jwt.SigningMethodHS256, Claims{
		UserID: 1,
		RegisteredClaims: jwt.RegisteredClaims{
			ID:        expiredSess.ID,
			ExpiresAt: jwt.NewNumericDate(time.Now().UTC().Add(time.Hour)),
		},
	}).SignedString([]byte(svc.cfg.JWTSecret))
	if err != nil {
		t.Fatalf("sign fallback token: %v", err)
	}
	if sid := svc.SessionIDFromToken(fallbackTok); sid != expiredSess.ID {
		t.Fatalf("SessionIDFromToken fallback = %q, want %q", sid, expiredSess.ID)
	}
	if _, _, err := svc.ValidateToken(fallbackTok, ""); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("expected ErrInvalidToken for expired session row, got %v", err)
	}

	// ValidateToken with inactive user & ValidateAPIKey with empty/unknown/inactive user
	viewerRole, _ := store.GetRoleByName("viewer")
	passHash, _ := svc.HashPassword("pw")
	u, err := store.CreateUser("inactive_u", "in@example.com", passHash, viewerRole.ID)
	if err != nil {
		t.Fatalf("create inactive_u: %v", err)
	}
	_, tok, _, err := svc.Authenticate("inactive_u", "pw", LoginOptions{})
	if err != nil {
		t.Fatalf("auth inactive_u: %v", err)
	}
	uKey, err := svc.GenerateAPIKey("inactive-key", u.ID, "all", nil)
	if err != nil {
		t.Fatalf("generate inactive key: %v", err)
	}
	if _, err := store.UpdateUser(u.ID, u.Email, u.RoleID, false, ""); err != nil {
		t.Fatalf("deactivate user: %v", err)
	}
	if _, _, err := svc.ValidateToken(tok, ""); !errors.Is(err, ErrInactiveUser) {
		t.Fatalf("expected ErrInactiveUser on token validation, got %v", err)
	}
	if _, _, err := svc.ValidateAPIKey("", "all"); !errors.Is(err, ErrInvalidAPIKey) {
		t.Fatalf("expected ErrInvalidAPIKey on empty key, got %v", err)
	}
	if _, _, err := svc.ValidateAPIKey(uKey.RawKey, "all"); !errors.Is(err, ErrInactiveUser) {
		t.Fatalf("expected ErrInactiveUser on inactive user's key, got %v", err)
	}

	// HasPermission edge cases
	if !svc.HasPermission(nil, nil, "") {
		t.Fatal("empty permission should always be allowed")
	}
	if svc.HasPermission(nil, nil, domain.PermTVRead) {
		t.Fatal("nil user should be denied")
	}
	allPermsUser := &domain.User{IsActive: true, Permissions: domain.AllPermissions}
	if !svc.HasPermission(allPermsUser, nil, domain.PermAdminAll) {
		t.Fatal("user with all permissions should satisfy PermAdminAll")
	}
}

func TestBruteForcePruneAndFormattingEdgeCases(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	l := newBruteForceLimiter()
	l.now = func() time.Time { return now }

	// Empty IP normalizes to "unknown"
	if got := normalizeIPKey("   "); got != "unknown" {
		t.Fatalf("normalizeIPKey blank = %q, want unknown", got)
	}

	// Nil bucketMap handling in Check and RecordFailure
	l.entries = map[bruteForceBucket]map[string]*bruteForceEntry{}
	rule := domain.BruteForceRule{Enabled: true, MaxAttempts: 2, LockoutMinutes: 5}
	if ok, _ := l.Check(bucketLogin, "1.1.1.1", rule); !ok {
		t.Fatal("expected Check on missing bucketMap to allow")
	}
	if locked, _ := l.RecordFailure(bucketLogin, "1.1.1.1", rule); locked {
		t.Fatal("first failure should not lock")
	}
	if locked, _ := l.RecordFailure(bucketLogin, "1.1.1.1", rule); !locked {
		t.Fatal("second failure should lock")
	}

	// Advance past lockout and record another failure -> resets lockedUntil & failures
	now = now.Add(6 * time.Minute)
	if locked, _ := l.RecordFailure(bucketLogin, "1.1.1.1", rule); locked {
		t.Fatal("first failure after expired lockout should not immediately lock")
	}

	// Populate > bruteForcePruneThreshold entries (mix of old and active locked) to trigger pruneLocked
	l.ClearAll()
	// Add one actively locked entry that must survive pruning
	l.RecordFailure(bucketLogin, "locked-ip", rule)
	l.RecordFailure(bucketLogin, "locked-ip", rule)

	// Add stale entries from 10 minutes ago
	oldTime := now.Add(-10 * time.Minute)
	l.mu.Lock()
	for i := 0; i <= bruteForcePruneThreshold; i++ {
		l.entries[bucketLogin][fmt.Sprintf("10.0.%d.%d", i/256, i%256)] = &bruteForceEntry{
			failures:    1,
			lastFailure: oldTime,
		}
	}
	l.mu.Unlock()

	// Next failure triggers pruneLocked
	l.RecordFailure(bucketLogin, "fresh-ip", rule)
	l.mu.Lock()
	remaining := len(l.entries[bucketLogin])
	_, lockedSurvives := l.entries[bucketLogin]["locked-ip"]
	l.mu.Unlock()
	if !lockedSurvives {
		t.Fatal("expected actively locked IP to survive pruneLocked")
	}
	if remaining > 5 {
		t.Fatalf("expected stale entries to be pruned, remaining=%d", remaining)
	}

	// formatRetryDuration and writeRateLimited edge cases
	if got := formatRetryDuration(0); got != "1s" {
		t.Fatalf("formatRetryDuration(0) = %q, want 1s", got)
	}
	if got := formatRetryDuration(45 * time.Second); got != "45s" {
		t.Fatalf("formatRetryDuration(45s) = %q, want 45s", got)
	}
	if got := formatRetryDuration(2 * time.Minute); got != "2m" {
		t.Fatalf("formatRetryDuration(2m) = %q, want 2m", got)
	}
	if got := formatRetryDuration(2*time.Minute + 15*time.Second); got != "2m 15s" {
		t.Fatalf("formatRetryDuration(2m15s) = %q, want 2m 15s", got)
	}

	rec := httptest.NewRecorder()
	writeRateLimited(rec, "login", 0)
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") != "1" {
		t.Fatalf("unexpected writeRateLimited(0): status=%d retry=%q", rec.Code, rec.Header().Get("Retry-After"))
	}
}
