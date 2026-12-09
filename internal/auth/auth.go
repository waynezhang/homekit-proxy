package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// SessionTTL is how long a session stays valid, server side. The cookie uses the same lifetime.
	SessionTTL = 24 * time.Hour

	// Failed logins allowed from one client before it is locked out.
	maxFailedLogins = 5
	// First lockout; it doubles with every further failure, up to maxLockout.
	baseLockout = 1 * time.Minute
	maxLockout  = 1 * time.Hour
)

var (
	ErrInvalidCredentials = errors.New("invalid credentials")
	ErrTooManyAttempts    = errors.New("too many failed login attempts")
)

type AuthManager struct {
	username    string
	password    string
	staticToken string

	mu       sync.Mutex
	sessions map[string]*Session
	failures map[string]*loginFailures
}

type Session struct {
	Token     string
	ExpiresAt time.Time
}

type loginFailures struct {
	count       int
	lockedUntil time.Time
	lastFailure time.Time
}

// NewAuthManager returns nil when authentication is explicitly disabled with
// HOMEKIT_PROXY_NO_AUTH=true. Without credentials and without that opt-out it
// exits: the API can run shell commands, so it must not be open by accident.
func NewAuthManager() *AuthManager {
	username := os.Getenv("HOMEKIT_PROXY_USER")
	password := os.Getenv("HOMEKIT_PROXY_PASSWORD")
	staticToken := os.Getenv("HOMEKIT_PROXY_AUTH_TOKEN")

	if username == "" || password == "" {
		if noAuth, _ := strconv.ParseBool(os.Getenv("HOMEKIT_PROXY_NO_AUTH")); noAuth {
			slog.Warn("[Auth] HOMEKIT_PROXY_NO_AUTH is set - authentication disabled, the API is open to anyone who can reach it")
			return nil
		}
		slog.Error("[Auth] HOMEKIT_PROXY_USER and HOMEKIT_PROXY_PASSWORD are not set. Set them, or set HOMEKIT_PROXY_NO_AUTH=true to run without authentication")
		os.Exit(1)
	}

	return &AuthManager{
		username:    username,
		password:    password,
		staticToken: staticToken,
		sessions:    make(map[string]*Session),
		failures:    make(map[string]*loginFailures),
	}
}

func (am *AuthManager) IsEnabled() bool {
	return am != nil
}

// Login checks the credentials of a client identified by clientIP. Repeated
// failures from one client lock it out for a growing period.
func (am *AuthManager) Login(username, password, clientIP string) (string, error) {
	if !am.IsEnabled() {
		return "", fmt.Errorf("authentication not enabled")
	}

	am.mu.Lock()
	defer am.mu.Unlock()

	now := time.Now()
	am.cleanupLocked(now)

	if f := am.failures[clientIP]; f != nil && now.Before(f.lockedUntil) {
		slog.Warn("[Auth] Login rejected, client locked out", "ip", clientIP, "until", f.lockedUntil)
		return "", ErrTooManyAttempts
	}

	if subtle.ConstantTimeCompare([]byte(am.username), []byte(username)) != 1 ||
		subtle.ConstantTimeCompare([]byte(am.password), []byte(password)) != 1 {
		am.recordFailureLocked(clientIP, now)
		return "", ErrInvalidCredentials
	}

	delete(am.failures, clientIP)

	tokenBytes := make([]byte, 32)
	if _, err := rand.Read(tokenBytes); err != nil {
		return "", fmt.Errorf("failed to generate session token: %w", err)
	}

	token := base64.URLEncoding.EncodeToString(tokenBytes)
	am.sessions[token] = &Session{
		Token:     token,
		ExpiresAt: now.Add(SessionTTL),
	}

	slog.Info("[Auth] User logged in", "ip", clientIP)
	return token, nil
}

func (am *AuthManager) recordFailureLocked(clientIP string, now time.Time) {
	f := am.failures[clientIP]
	if f == nil {
		f = &loginFailures{}
		am.failures[clientIP] = f
	}
	f.count++
	f.lastFailure = now

	if f.count >= maxFailedLogins {
		lockout := baseLockout << (f.count - maxFailedLogins)
		if lockout > maxLockout || lockout <= 0 {
			lockout = maxLockout
		}
		f.lockedUntil = now.Add(lockout)
		slog.Warn("[Auth] Too many failed logins, locking out client", "ip", clientIP, "failures", f.count, "for", lockout)
	} else {
		slog.Warn("[Auth] Failed login", "ip", clientIP, "failures", f.count)
	}
}

func (am *AuthManager) ValidateSession(token string) bool {
	if !am.IsEnabled() {
		return true // Authentication disabled
	}

	if token == "" {
		return false
	}

	if am.validStaticToken(token) {
		return true
	}

	am.mu.Lock()
	defer am.mu.Unlock()

	session, exists := am.sessions[token]
	if !exists {
		return false
	}

	if time.Now().After(session.ExpiresAt) {
		delete(am.sessions, token)
		return false
	}

	return true
}

func (am *AuthManager) validStaticToken(token string) bool {
	return am.staticToken != "" && subtle.ConstantTimeCompare([]byte(am.staticToken), []byte(token)) == 1
}

func (am *AuthManager) Logout(token string) {
	if !am.IsEnabled() {
		return
	}

	am.mu.Lock()
	delete(am.sessions, token)
	am.mu.Unlock()
	slog.Info("[Auth] User logged out")
}

// cleanupLocked drops expired sessions and stale failure records. Caller holds am.mu.
func (am *AuthManager) cleanupLocked(now time.Time) {
	for token, session := range am.sessions {
		if now.After(session.ExpiresAt) {
			delete(am.sessions, token)
		}
	}
	for ip, f := range am.failures {
		if now.After(f.lockedUntil) && now.Sub(f.lastFailure) > maxLockout {
			delete(am.failures, ip)
		}
	}
}

func (am *AuthManager) RequireAuth(handler http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !am.IsEnabled() {
			handler(w, r)
			return
		}

		// Check session cookie
		cookie, err := r.Cookie("homekit_proxy_session")
		if err != nil {
			am.sendUnauthorized(w)
			return
		}

		if !am.ValidateSession(cookie.Value) {
			am.sendUnauthorized(w)
			return
		}

		handler(w, r)
	}
}

func (am *AuthManager) RequireAuthForAPI(handler http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !am.IsEnabled() {
			handler(w, r)
			return
		}

		// Check session cookie first
		cookie, err := r.Cookie("homekit_proxy_session")
		if err == nil && am.ValidateSession(cookie.Value) {
			handler(w, r)
			return
		}

		// Check Authorization header as fallback (static token only)
		authHeader := r.Header.Get("Authorization")
		if strings.HasPrefix(authHeader, "Bearer ") {
			if am.validStaticToken(strings.TrimPrefix(authHeader, "Bearer ")) {
				handler(w, r)
				return
			}
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		w.Write([]byte(`{"error": "unauthorized"}`))
	}
}

func (am *AuthManager) sendUnauthorized(w http.ResponseWriter) {
	w.Header().Set("Location", "/login")
	w.WriteHeader(http.StatusFound)
}

// ClientIP returns the IP of the direct peer. X-Forwarded-For is deliberately
// ignored: it is client-controlled and would let an attacker dodge the lockout.
// Behind a reverse proxy every client shares the proxy's IP, so the lockout
// then applies to all of them together, which fails safe.
func ClientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
