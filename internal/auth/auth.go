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
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// SessionCookieName is the cookie that carries the session token.
	SessionCookieName = "homekit_proxy_session"

	// defaultSessionDays is how many days of inactivity end a session, unless
	// HOMEKIT_PROXY_SESSION_DAYS says otherwise. Each use extends the session.
	defaultSessionDays = 30
	// A session (and its cookie) is extended at most this often, not on every
	// request.
	sessionRefreshInterval = time.Hour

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
	sessionTTL  time.Duration
	sessions    *sessionStore

	mu       sync.Mutex // guards failures
	failures map[string]*loginFailures
}

type loginFailures struct {
	count       int
	lockedUntil time.Time
	lastFailure time.Time
}

// NewAuthManager returns nil when authentication is explicitly disabled with
// HOMEKIT_PROXY_NO_AUTH=true. Without credentials and without that opt-out it
// exits: the API can run shell commands, so it must not be open by accident.
// Sessions are kept in sessions.db in dbPath, so they survive restarts.
func NewAuthManager(dbPath string) *AuthManager {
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

	days := defaultSessionDays
	if v := os.Getenv("HOMEKIT_PROXY_SESSION_DAYS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			slog.Error("[Auth] HOMEKIT_PROXY_SESSION_DAYS must be a whole number of days, 1 or more", "value", v)
			os.Exit(1)
		}
		days = n
	}

	am, err := newAuthManager(username, password, staticToken,
		filepath.Join(dbPath, "sessions.db"), time.Duration(days)*24*time.Hour)
	if err != nil {
		slog.Error("[Auth] Failed to open the session store", "err", err)
		os.Exit(1)
	}
	slog.Info("[Auth] Sessions end after a period of inactivity", "days", days)
	return am
}

func newAuthManager(username, password, staticToken, storePath string, ttl time.Duration) (*AuthManager, error) {
	store, err := openSessionStore(storePath)
	if err != nil {
		return nil, err
	}
	removed, err := store.checkCredentials(username, password)
	if err != nil {
		store.close()
		return nil, fmt.Errorf("check credentials: %w", err)
	}
	if removed > 0 {
		slog.Warn("[Auth] Username or password changed, signed out all sessions", "sessions", removed)
	}

	return &AuthManager{
		username:    username,
		password:    password,
		staticToken: staticToken,
		sessionTTL:  ttl,
		sessions:    store,
		failures:    make(map[string]*loginFailures),
	}, nil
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
	if err := am.sessions.removeExpired(now); err != nil {
		slog.Error("[Auth] Failed to remove expired sessions", "err", err)
	}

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
	if err := am.sessions.add(token, now, now.Add(am.sessionTTL)); err != nil {
		return "", fmt.Errorf("failed to store session: %w", err)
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

// ValidateSession reports whether token is the static token or a live session.
func (am *AuthManager) ValidateSession(token string) bool {
	ok, _ := am.checkSession(token)
	return ok
}

// checkSession validates token and, for a session, slides its expiry forward
// (at most once per sessionRefreshInterval). refreshed reports that it did, so
// the caller can renew the cookie to match.
func (am *AuthManager) checkSession(token string) (ok, refreshed bool) {
	if !am.IsEnabled() {
		return true, false // Authentication disabled
	}
	if token == "" {
		return false, false
	}
	if am.validStaticToken(token) {
		return true, false
	}

	expires, found, err := am.sessions.expiry(token)
	if err != nil {
		slog.Error("[Auth] Failed to read session", "err", err)
		return false, false
	}
	if !found {
		return false, false
	}

	now := time.Now()
	if !now.Before(expires) {
		am.sessions.remove(token)
		return false, false
	}

	if expires.Sub(now) < am.sessionTTL-sessionRefreshInterval {
		if err := am.sessions.extend(token, now.Add(am.sessionTTL)); err != nil {
			slog.Error("[Auth] Failed to extend session", "err", err)
			return true, false
		}
		return true, true
	}
	return true, false
}

func (am *AuthManager) validStaticToken(token string) bool {
	return am.staticToken != "" && subtle.ConstantTimeCompare([]byte(am.staticToken), []byte(token)) == 1
}

func (am *AuthManager) Logout(token string) {
	if !am.IsEnabled() {
		return
	}

	if err := am.sessions.remove(token); err != nil {
		slog.Error("[Auth] Failed to remove session", "err", err)
	}
	slog.Info("[Auth] User logged out")
}

// SetSessionCookie sends the session cookie, lasting as long as the session.
//
// SameSite is Lax rather than Strict: Strict cookies are left out when the
// page is opened from another app or site, which shows the login page to an
// installed web app although its session is valid. Lax still keeps the cookie
// off cross-site POSTs, and every request that changes anything is a POST.
func (am *AuthManager) SetSessionCookie(w http.ResponseWriter, token string) {
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(am.sessionTTL / time.Second),
	})
}

// ClearSessionCookie tells the browser to drop the session cookie.
func ClearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
}

// cleanupLocked drops stale failure records. Caller holds am.mu.
func (am *AuthManager) cleanupLocked(now time.Time) {
	for ip, f := range am.failures {
		if now.After(f.lockedUntil) && now.Sub(f.lastFailure) > maxLockout {
			delete(am.failures, ip)
		}
	}
}

// sessionFromCookie validates the request's session cookie and renews the
// cookie when the session was extended.
func (am *AuthManager) sessionFromCookie(w http.ResponseWriter, r *http.Request) bool {
	cookie, err := r.Cookie(SessionCookieName)
	if err != nil {
		return false
	}
	ok, refreshed := am.checkSession(cookie.Value)
	if refreshed {
		am.SetSessionCookie(w, cookie.Value)
	}
	return ok
}

func (am *AuthManager) RequireAuth(handler http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !am.IsEnabled() {
			handler(w, r)
			return
		}

		if !am.sessionFromCookie(w, r) {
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
		if am.sessionFromCookie(w, r) {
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
