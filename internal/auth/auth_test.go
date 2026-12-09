package auth

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

const testTTL = 30 * 24 * time.Hour

func init() { credentialIterations = 1_000 } // keep tests fast

func newTestManager(t *testing.T, path, user, pass string) *AuthManager {
	t.Helper()
	am, err := newAuthManager(user, pass, "static-token", path, testTTL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { am.sessions.close() })
	return am
}

func storePath(t *testing.T) string {
	return filepath.Join(t.TempDir(), "sessions.db")
}

func login(t *testing.T, am *AuthManager) string {
	t.Helper()
	token, err := am.Login("u", "p", "10.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	return token
}

// setExpiry moves a session's expiry, as if time had passed.
func setExpiry(t *testing.T, am *AuthManager, token string, expires time.Time) {
	t.Helper()
	if err := am.sessions.extend(token, expires); err != nil {
		t.Fatal(err)
	}
}

func TestSessionSurvivesRestart(t *testing.T) {
	path := storePath(t)
	first := newTestManager(t, path, "u", "p")
	token := login(t, first)
	first.sessions.close()

	second := newTestManager(t, path, "u", "p")
	if !second.ValidateSession(token) {
		t.Fatal("session lost across restart")
	}
}

func TestCredentialChangeSignsEveryoneOut(t *testing.T) {
	path := storePath(t)
	first := newTestManager(t, path, "u", "p")
	token := login(t, first)
	first.sessions.close()

	changed := newTestManager(t, path, "u", "new password")
	if changed.ValidateSession(token) {
		t.Fatal("session still valid after the password changed")
	}
}

func TestTokenIsNotStoredInTheClear(t *testing.T) {
	path := storePath(t)
	am := newTestManager(t, path, "u", "secret-password")
	token, err := am.Login("u", "secret-password", "10.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	am.sessions.close()

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{token, "secret-password"} {
		if bytes.Contains(data, []byte(s)) {
			t.Errorf("session store contains %q in the clear", s)
		}
	}
}

func TestSessionSlidesForward(t *testing.T) {
	am := newTestManager(t, storePath(t), "u", "p")
	token := login(t, am)

	// Just logged in: valid, nothing to extend.
	if ok, refreshed := am.checkSession(token); !ok || refreshed {
		t.Fatalf("fresh session: ok=%v refreshed=%v", ok, refreshed)
	}

	// Last used a day ago: valid, and extended to a full TTL again.
	setExpiry(t, am, token, time.Now().Add(testTTL-24*time.Hour))
	if ok, refreshed := am.checkSession(token); !ok || !refreshed {
		t.Fatalf("day-old session: ok=%v refreshed=%v", ok, refreshed)
	}
	expires, _, _ := am.sessions.expiry(token)
	if left := time.Until(expires); left < testTTL-time.Minute {
		t.Errorf("session not extended: %v left", left)
	}
}

func TestExpiredSessionIsRejectedAndRemoved(t *testing.T) {
	am := newTestManager(t, storePath(t), "u", "p")
	token := login(t, am)
	setExpiry(t, am, token, time.Now().Add(-time.Second))

	if am.ValidateSession(token) {
		t.Fatal("expired session accepted")
	}
	if _, found, _ := am.sessions.expiry(token); found {
		t.Error("expired session not removed")
	}
}

func TestLogout(t *testing.T) {
	am := newTestManager(t, storePath(t), "u", "p")
	token := login(t, am)
	am.Logout(token)
	if am.ValidateSession(token) {
		t.Fatal("session valid after logout")
	}
}

func TestStaticTokenAndUnknownTokens(t *testing.T) {
	am := newTestManager(t, storePath(t), "u", "p")
	if !am.ValidateSession("static-token") {
		t.Error("static token rejected")
	}
	for _, tok := range []string{"", "nope", "static-token "} {
		if am.ValidateSession(tok) {
			t.Errorf("token %q accepted", tok)
		}
	}
}

func TestLockoutStillApplies(t *testing.T) {
	am := newTestManager(t, storePath(t), "u", "p")
	for i := 0; i < maxFailedLogins; i++ {
		if _, err := am.Login("u", "wrong", "10.0.0.9"); !errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("attempt %d: %v", i, err)
		}
	}
	if _, err := am.Login("u", "p", "10.0.0.9"); !errors.Is(err, ErrTooManyAttempts) {
		t.Fatalf("correct password during lockout: %v", err)
	}
}

func TestMiddlewareRenewsCookieWhenSessionSlides(t *testing.T) {
	am := newTestManager(t, storePath(t), "u", "p")
	token := login(t, am)
	handler := am.RequireAuthForAPI(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) })

	request := func() *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/s/all", nil)
		req.AddCookie(&http.Cookie{Name: SessionCookieName, Value: token})
		rec := httptest.NewRecorder()
		handler(rec, req)
		return rec
	}

	if rec := request(); rec.Code != http.StatusNoContent || len(rec.Result().Cookies()) != 0 {
		t.Fatalf("fresh session: code=%d cookies=%v", rec.Code, rec.Result().Cookies())
	}

	setExpiry(t, am, token, time.Now().Add(testTTL-24*time.Hour))
	rec := request()
	cookies := rec.Result().Cookies()
	if rec.Code != http.StatusNoContent || len(cookies) != 1 {
		t.Fatalf("day-old session: code=%d cookies=%v", rec.Code, cookies)
	}
	c := cookies[0]
	if c.Value != token || c.MaxAge != int(testTTL/time.Second) || !c.HttpOnly || c.SameSite != http.SameSiteLaxMode {
		t.Errorf("renewed cookie = %+v", c)
	}
}

func TestConcurrentUse(t *testing.T) {
	am := newTestManager(t, storePath(t), "u", "p")
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			token, err := am.Login("u", "p", "10.0.0.2")
			if err != nil {
				t.Error(err)
				return
			}
			setExpiry(t, am, token, time.Now().Add(testTTL-24*time.Hour))
			if !am.ValidateSession(token) {
				t.Error("session invalid")
			}
			am.Logout(token)
		}()
	}
	wg.Wait()
}
