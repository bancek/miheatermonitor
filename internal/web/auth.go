package web

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"
)

const (
	sessionCookieName = "miheatermonitor_session"
	loginCSRFCookie   = "miheatermonitor_login_csrf"
	loginCSRFMaxAge   = 10 * time.Minute
)

type sessionData struct {
	ExpiresAt int64  `json:"exp"`
	CSRF      string `json:"csrf"`
}

// Auth implements the single shared-password session and CSRF model. Session
// state lives only in a signed cookie; there is no sessions table.
type Auth struct {
	secret       []byte
	passwordHash []byte
	ttl          time.Duration
	cookieSecure bool
	maxAttempts  int
	window       time.Duration

	mu       sync.Mutex
	attempts map[string][]time.Time
}

// NewAuth creates the password/session manager.
func NewAuth(passwordHash string, sessionSecret string, ttl time.Duration, cookieSecure bool, maxAttempts int, window time.Duration) *Auth {
	return &Auth{
		secret:       []byte(sessionSecret),
		passwordHash: []byte(passwordHash),
		ttl:          ttl,
		cookieSecure: cookieSecure,
		maxAttempts:  maxAttempts,
		window:       window,
		attempts:     map[string][]time.Time{},
	}
}

// CheckPassword compares a submitted password with the bcrypt hash.
func (a *Auth) CheckPassword(password string) bool {
	return bcrypt.CompareHashAndPassword(a.passwordHash, []byte(password)) == nil
}

// RateLimited reports whether the IP has used its login attempts in the
// current window. Attempts are kept in memory only.
func (a *Auth) RateLimited(ip string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	cutoff := time.Now().Add(-a.window)
	values := a.attempts[ip]
	kept := values[:0]
	for _, value := range values {
		if value.After(cutoff) {
			kept = append(kept, value)
		}
	}
	if len(kept) == 0 {
		delete(a.attempts, ip)
	} else {
		a.attempts[ip] = kept
	}
	return len(kept) >= a.maxAttempts
}

// RecordFailure records a failed login for the IP.
func (a *Auth) RecordFailure(ip string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.attempts[ip] = append(a.attempts[ip], time.Now())
}

// ResetFailures clears failed login attempts after a success.
func (a *Auth) ResetFailures(ip string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.attempts, ip)
}

// NewSession creates a signed session cookie and returns its CSRF token.
func (a *Auth) NewSession(w http.ResponseWriter) (sessionData, error) {
	csrf, err := randomToken(24)
	if err != nil {
		return sessionData{}, err
	}
	now := time.Now()
	data := sessionData{
		ExpiresAt: now.Add(a.ttl).Unix(),
		CSRF:      csrf,
	}
	payload, err := json.Marshal(data)
	if err != nil {
		return sessionData{}, err
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    encodeSigned(payload, a.secret),
		Path:     "/",
		HttpOnly: true,
		Secure:   a.cookieSecure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(a.ttl.Seconds()),
	})
	return data, nil
}

// ClearSession expires the session cookie.
func (a *Auth) ClearSession(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   a.cookieSecure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
}

// Session verifies the signed cookie and returns its payload.
func (a *Auth) Session(r *http.Request) (sessionData, bool) {
	cookie, err := r.Cookie(sessionCookieName)
	if err != nil {
		return sessionData{}, false
	}
	payload, ok := decodeSigned(cookie.Value, a.secret)
	if !ok {
		return sessionData{}, false
	}
	var data sessionData
	if err := json.Unmarshal(payload, &data); err != nil {
		return sessionData{}, false
	}
	if data.ExpiresAt <= time.Now().Unix() || data.CSRF == "" {
		return sessionData{}, false
	}
	return data, true
}

// CheckCSRF compares the form token with the token in the session payload.
func (a *Auth) CheckCSRF(r *http.Request, session sessionData) bool {
	if err := r.ParseForm(); err != nil {
		return false
	}
	value := r.PostFormValue("csrf")
	return subtle.ConstantTimeCompare([]byte(value), []byte(session.CSRF)) == 1
}

// NewLoginCSRF creates a short-lived signed cookie for the pre-auth login form.
func (a *Auth) NewLoginCSRF(w http.ResponseWriter) (string, error) {
	token, err := randomToken(24)
	if err != nil {
		return "", err
	}
	http.SetCookie(w, &http.Cookie{
		Name:     loginCSRFCookie,
		Value:    encodeSigned([]byte(token), a.secret),
		Path:     "/",
		HttpOnly: true,
		Secure:   a.cookieSecure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(loginCSRFMaxAge.Seconds()),
	})
	return token, nil
}

// CheckLoginCSRF validates the login form token against its signed cookie.
func (a *Auth) CheckLoginCSRF(r *http.Request, formValue string) bool {
	cookie, err := r.Cookie(loginCSRFCookie)
	if err != nil {
		return false
	}
	token, ok := decodeSigned(cookie.Value, a.secret)
	if !ok {
		return false
	}
	return subtle.ConstantTimeCompare(token, []byte(formValue)) == 1
}

// ClearLoginCSRF expires the pre-auth CSRF cookie.
func (a *Auth) ClearLoginCSRF(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     loginCSRFCookie,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   a.cookieSecure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
}

func encodeSigned(payload, secret []byte) string {
	body := base64.RawURLEncoding.EncodeToString(payload)
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(body))
	signature := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return body + "." + signature
}

func decodeSigned(value string, secret []byte) ([]byte, bool) {
	body, signature, ok := strings.Cut(value, ".")
	if !ok {
		return nil, false
	}
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(body))
	expected := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	if subtle.ConstantTimeCompare([]byte(signature), []byte(expected)) != 1 {
		return nil, false
	}
	payload, err := base64.RawURLEncoding.DecodeString(body)
	if err != nil {
		return nil, false
	}
	return payload, true
}

func randomToken(size int) (string, error) {
	buffer := make([]byte, size)
	if _, err := io.ReadFull(rand.Reader, buffer); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buffer), nil
}

func requestIP(r *http.Request, trustForwarded bool) string {
	if trustForwarded {
		if value := r.Header.Get("X-Forwarded-For"); value != "" {
			if index := strings.IndexByte(value, ','); index >= 0 {
				value = value[:index]
			}
			value = strings.TrimSpace(value)
			if value != "" {
				return value
			}
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func safeNext(value string) string {
	if value == "" || !strings.HasPrefix(value, "/") || strings.HasPrefix(value, "//") {
		return "/"
	}
	return value
}

func jsonError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	fmt.Fprintf(w, `{"error":%q}`+"\n", message)
}
