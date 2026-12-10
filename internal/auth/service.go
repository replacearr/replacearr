package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/replacearr/replacearr/internal/config"
	"github.com/replacearr/replacearr/internal/db"
	"github.com/replacearr/replacearr/internal/domain"
	"golang.org/x/crypto/bcrypt"
)

const MasterKeyName = "System Master API Key"

// Session / remember-me JWT lifetimes. Cookie MaxAge tracks these.
const (
	SessionTokenTTL  = 24 * time.Hour
	RememberTokenTTL = 30 * 24 * time.Hour
)

var (
	ErrInvalidCredentials = errors.New("invalid username or password")
	ErrInactiveUser       = errors.New("user account is inactive")
	ErrInvalidToken       = errors.New("invalid or expired token")
	ErrInvalidAPIKey      = errors.New("invalid api key")
	ErrScopeMismatch      = errors.New("api key scope mismatch")
)

type Claims struct {
	UserID    int64  `json:"userId"`
	Username  string `json:"username"`
	Role      string `json:"role"`
	SessionID string `json:"sid,omitempty"`
	jwt.RegisteredClaims
}

// LoginOptions carries browser metadata for a new auth session.
type LoginOptions struct {
	RememberMe bool
	UserAgent  string
	IPAddress  string
}

type Service struct {
	store        *db.Store
	cfg          *config.Config
	mu           sync.RWMutex
	masterAPIKey string
	bfCfg        domain.BruteForceConfig
	limiter      *bruteForceLimiter
}

func NewService(store *db.Store, cfg *config.Config) (*Service, error) {
	if store == nil {
		return nil, errors.New("store is required")
	}
	if cfg == nil {
		cfg = config.Load()
	}
	if cfg.AdminUser == "" {
		cfg.AdminUser = "admin"
	}
	if cfg.AdminPass == "" {
		cfg.AdminPass = "replacearr"
	}
	if cfg.JWTSecret == "" {
		cfg.JWTSecret = "replacearr-default-jwt-secret-key-32b"
	}

	bfCfg := domain.DefaultAppConfig().Security.BruteForce
	if appCfg, err := store.GetAppConfig(); err == nil {
		bfCfg = appCfg.Security.BruteForce
	}
	bfCfg.Normalize()

	s := &Service{
		store:   store,
		cfg:     cfg,
		bfCfg:   bfCfg,
		limiter: newBruteForceLimiter(),
	}
	if err := s.EnsureBootstrap(); err != nil {
		return nil, err
	}
	return s, nil
}

// SetBruteForceConfig updates the active brute force protection rules.
// Disabling a bucket immediately clears any active lockouts for that bucket.
func (s *Service) SetBruteForceConfig(cfg domain.BruteForceConfig) {
	cfg.Normalize()
	s.mu.Lock()
	s.bfCfg = cfg
	s.mu.Unlock()
	if s.limiter != nil {
		if !cfg.Login.Enabled {
			s.limiter.Clear(bucketLogin)
		}
		if !cfg.API.Enabled {
			s.limiter.Clear(bucketAPI)
		}
	}
}

// ClearBruteForceLockouts clears all active login and API brute force lockouts.
func (s *Service) ClearBruteForceLockouts() {
	if s.limiter != nil {
		s.limiter.ClearAll()
	}
}

func (s *Service) bruteForceRule(bucket bruteForceBucket) domain.BruteForceRule {
	s.mu.RLock()
	cfg := s.bfCfg
	s.mu.RUnlock()
	if bucket == bucketAPI {
		return cfg.API
	}
	return cfg.Login
}

func (s *Service) checkBruteForce(bucket bruteForceBucket, ip string) (bool, time.Duration) {
	if s.limiter == nil {
		return true, 0
	}
	return s.limiter.Check(bucket, ip, s.bruteForceRule(bucket))
}

func (s *Service) recordBruteForceFailure(bucket bruteForceBucket, ip string) (bool, time.Duration) {
	if s.limiter == nil {
		return false, 0
	}
	return s.limiter.RecordFailure(bucket, ip, s.bruteForceRule(bucket))
}

func (s *Service) resetBruteForce(bucket bruteForceBucket, ip string) {
	if s.limiter == nil {
		return
	}
	s.limiter.Reset(bucket, ip)
}

func (s *Service) EnsureBootstrap() error {
	users, err := s.store.ListUsers()
	if err != nil {
		return fmt.Errorf("list users: %w", err)
	}

	keyFilePath := ""
	if s.cfg.ConfigDir != "" {
		_ = os.MkdirAll(s.cfg.ConfigDir, 0o755)
		keyFilePath = filepath.Join(s.cfg.ConfigDir, "api_key.txt")
	}

	if len(users) == 0 {
		adminRole, err := s.store.GetRoleByName("admin")
		if err != nil {
			return fmt.Errorf("get admin role: %w", err)
		}

		passHash, err := s.HashPassword(s.cfg.AdminPass)
		if err != nil {
			return fmt.Errorf("hash admin password: %w", err)
		}

		adminUser, err := s.store.CreateUser(s.cfg.AdminUser, "admin@replacearr.local", passHash, adminRole.ID)
		if err != nil {
			return fmt.Errorf("create bootstrap admin user: %w", err)
		}

		rawKey := ""
		if keyFilePath != "" {
			if b, err := os.ReadFile(keyFilePath); err == nil {
				candidate := strings.TrimSpace(string(b))
				if len(candidate) >= 16 {
					rawKey = candidate
				}
			}
		}
		if rawKey == "" {
			generated, err := generateRandomHex(16) // 32 hex chars
			if err != nil {
				return fmt.Errorf("generate master api key: %w", err)
			}
			rawKey = generated
		}

		if keyFilePath != "" {
			_ = os.WriteFile(keyFilePath, []byte(rawKey), 0o600)
		}

		keyHash := hashKey(rawKey)
		keyPrefix := prefixKey(rawKey)
		if _, err := s.store.CreateAPIKey(MasterKeyName, keyHash, keyPrefix, rawKey, adminUser.ID, "all", domain.AllPermissions); err != nil {
			return fmt.Errorf("create master api key: %w", err)
		}

		s.mu.Lock()
		s.masterAPIKey = rawKey
		s.mu.Unlock()
		return nil
	}

	// Users already exist; load existing master API key from DB or disk
	keys, err := s.store.ListAPIKeys()
	if err == nil {
		for _, k := range keys {
			if k.Name == MasterKeyName && k.RawKey != "" {
				s.mu.Lock()
				s.masterAPIKey = k.RawKey
				s.mu.Unlock()
				if keyFilePath != "" {
					_ = os.WriteFile(keyFilePath, []byte(k.RawKey), 0o600)
				}
				return nil
			}
		}
		if len(keys) > 0 && keys[0].RawKey != "" {
			s.mu.Lock()
			s.masterAPIKey = keys[0].RawKey
			s.mu.Unlock()
			return nil
		}
	}

	if keyFilePath != "" {
		if b, err := os.ReadFile(keyFilePath); err == nil {
			s.mu.Lock()
			s.masterAPIKey = strings.TrimSpace(string(b))
			s.mu.Unlock()
		}
	}

	return nil
}

func (s *Service) HashPassword(plain string) (string, error) {
	b, err := bcrypt.GenerateFromPassword([]byte(plain), bcrypt.DefaultCost)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func (s *Service) VerifyPassword(hash, plain string) bool {
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(plain)) == nil
}

func (s *Service) Authenticate(username, password string, opts LoginOptions) (*domain.User, string, *domain.AuthSession, error) {
	u, err := s.store.GetUserByUsername(strings.TrimSpace(username))
	if err != nil {
		return nil, "", nil, ErrInvalidCredentials
	}
	if !u.IsActive {
		return nil, "", nil, ErrInactiveUser
	}
	if !s.VerifyPassword(u.PasswordHash, password) {
		return nil, "", nil, ErrInvalidCredentials
	}

	s.store.TouchUserLogin(u.ID)
	now := time.Now().UTC()
	u.LastLoginAt = &now

	ttl := SessionTokenTTL
	if opts.RememberMe {
		ttl = RememberTokenTTL
	}

	sessionID, err := generateRandomHex(16)
	if err != nil {
		return nil, "", nil, fmt.Errorf("generate session id: %w", err)
	}

	sess := &domain.AuthSession{
		ID:         sessionID,
		UserID:     u.ID,
		CreatedAt:  now,
		LastSeenAt: now,
		ExpiresAt:  now.Add(ttl),
		RememberMe: opts.RememberMe,
		UserAgent:  truncateMeta(opts.UserAgent, 512),
		IPAddress:  truncateMeta(opts.IPAddress, 64),
	}
	if err := s.store.CreateAuthSession(sess); err != nil {
		return nil, "", nil, err
	}

	claims := Claims{
		UserID:    u.ID,
		Username:  u.Username,
		Role:      u.RoleName,
		SessionID: sessionID,
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   fmt.Sprintf("%d", u.ID),
			ID:        sessionID,
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(sess.ExpiresAt),
			Issuer:    "replacearr",
		},
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	signed, err := token.SignedString([]byte(s.cfg.JWTSecret))
	if err != nil {
		return nil, "", nil, fmt.Errorf("sign jwt: %w", err)
	}

	return u, signed, sess, nil
}

func (s *Service) ValidateToken(tokenStr, requestIP string) (*domain.User, *domain.AuthSession, error) {
	tokenStr = strings.TrimSpace(tokenStr)
	if tokenStr == "" {
		return nil, nil, ErrInvalidToken
	}
	requestIP = strings.TrimSpace(requestIP)

	claims := &Claims{}
	token, err := jwt.ParseWithClaims(tokenStr, claims, func(t *jwt.Token) (any, error) {
		if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("unexpected signing method: %v", t.Header["alg"])
		}
		return []byte(s.cfg.JWTSecret), nil
	})
	if err != nil || !token.Valid || claims.UserID <= 0 {
		return nil, nil, ErrInvalidToken
	}

	var sess *domain.AuthSession
	sessionID := claims.SessionID
	if sessionID == "" {
		sessionID = claims.ID
	}
	if sessionID != "" {
		row, err := s.store.GetAuthSession(sessionID)
		if err != nil || row.UserID != claims.UserID || row.RevokedAt != nil {
			return nil, nil, ErrInvalidToken
		}
		if time.Now().UTC().After(row.ExpiresAt) {
			return nil, nil, ErrInvalidToken
		}
		sess = row
		// Throttle last-seen writes to avoid SQLite churn on every request.
		// Refresh IP when it changes so Settings → Sessions shows the current
		// client address behind nginx/Cloudflare without revoking the login.
		ipChanged := requestIP != "" && requestIP != row.IPAddress
		if ipChanged || time.Since(row.LastSeenAt) > 5*time.Minute {
			_ = s.store.TouchAuthSession(row.ID, time.Now().UTC(), requestIP)
			sess.LastSeenAt = time.Now().UTC()
			if requestIP != "" {
				sess.IPAddress = requestIP
			}
		}
	}

	u, err := s.store.GetUserByID(claims.UserID)
	if err != nil {
		return nil, nil, ErrInvalidToken
	}
	if !u.IsActive {
		return nil, nil, ErrInactiveUser
	}
	return u, sess, nil
}

func (s *Service) RevokeSession(sessionID string) error {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return ErrInvalidToken
	}
	return s.store.RevokeAuthSession(sessionID, time.Now().UTC())
}

func (s *Service) RevokeOtherSessions(userID int64, keepSessionID string) (int64, error) {
	return s.store.RevokeOtherAuthSessions(userID, keepSessionID, time.Now().UTC())
}

func (s *Service) ListSessions(userID int64) ([]domain.AuthSession, error) {
	return s.store.ListAuthSessionsForUser(userID)
}

func (s *Service) SessionIDFromToken(tokenStr string) string {
	tokenStr = strings.TrimSpace(tokenStr)
	if tokenStr == "" {
		return ""
	}
	claims := &Claims{}
	token, err := jwt.ParseWithClaims(tokenStr, claims, func(t *jwt.Token) (any, error) {
		if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("unexpected signing method: %v", t.Header["alg"])
		}
		return []byte(s.cfg.JWTSecret), nil
	})
	if err != nil || !token.Valid {
		return ""
	}
	if claims.SessionID != "" {
		return claims.SessionID
	}
	return claims.ID
}

func truncateMeta(v string, max int) string {
	v = strings.TrimSpace(v)
	if max > 0 && len(v) > max {
		return v[:max]
	}
	return v
}

func (s *Service) GenerateAPIKey(name string, userID int64, scope string, permissions []string) (*domain.APIKey, error) {
	if strings.TrimSpace(name) == "" {
		name = "API Key"
	}
	if scope == "" {
		scope = "all"
	}
	if permissions == nil {
		permissions = []string{}
	}

	rawKey, err := generateRandomHex(16) // 32 hex chars
	if err != nil {
		return nil, fmt.Errorf("generate api key: %w", err)
	}

	keyHash := hashKey(rawKey)
	keyPrefix := prefixKey(rawKey)

	apiKey, err := s.store.CreateAPIKey(name, keyHash, keyPrefix, rawKey, userID, scope, permissions)
	if err != nil {
		return nil, err
	}
	apiKey.RawKey = rawKey
	return apiKey, nil
}

func (s *Service) ValidateAPIKey(rawKey string, requiredScope string) (*domain.APIKey, *domain.User, error) {
	rawKey = strings.TrimSpace(rawKey)
	if rawKey == "" {
		return nil, nil, ErrInvalidAPIKey
	}

	keyHash := hashKey(rawKey)
	apiKey, user, err := s.store.GetAPIKeyByHash(keyHash)
	if err != nil {
		return nil, nil, ErrInvalidAPIKey
	}
	if user == nil || !user.IsActive {
		return nil, nil, ErrInactiveUser
	}

	if !(apiKey.Scope == "all" || apiKey.Scope == requiredScope || requiredScope == "") {
		return nil, nil, ErrScopeMismatch
	}

	return apiKey, user, nil
}

func (s *Service) GetMasterAPIKey() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.masterAPIKey
}

func (s *Service) RotateMasterAPIKey() (string, error) {
	key, err := s.store.GetAPIKeyByName(MasterKeyName)
	if err != nil {
		return "", err
	}
	rawKey, err := generateRandomHex(16)
	if err != nil {
		return "", fmt.Errorf("generate master api key: %w", err)
	}
	if err := s.store.ReplaceAPIKeySecret(key.ID, hashKey(rawKey), prefixKey(rawKey), rawKey); err != nil {
		return "", err
	}
	s.mu.Lock()
	s.masterAPIKey = rawKey
	s.mu.Unlock()
	if s.cfg != nil && s.cfg.ConfigDir != "" {
		path := filepath.Join(s.cfg.ConfigDir, "api_key.txt")
		if err := os.WriteFile(path, []byte(rawKey), 0o600); err != nil {
			return "", err
		}
		if err := os.Chmod(path, 0o600); err != nil {
			return "", err
		}
	}
	return rawKey, nil
}

func (s *Service) HasPermission(user *domain.User, apiKey *domain.APIKey, perm string) bool {
	if perm == "" {
		return true
	}
	if user == nil || !user.IsActive {
		return false
	}

	if !sliceHasPerm(user.Permissions, perm) {
		return false
	}

	if apiKey != nil && len(apiKey.Permissions) > 0 {
		if !sliceHasPerm(apiKey.Permissions, perm) {
			return false
		}
	}

	return true
}

func sliceHasPerm(perms []string, target string) bool {
	for _, p := range perms {
		if p == domain.PermAdminAll || p == target {
			return true
		}
	}
	if target == domain.PermAdminAll && len(perms) >= len(domain.AllPermissions) {
		return true
	}
	return false
}

func generateRandomHex(numBytes int) (string, error) {
	b := make([]byte, numBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func hashKey(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func prefixKey(raw string) string {
	if len(raw) >= 8 {
		return raw[:8]
	}
	return raw
}
