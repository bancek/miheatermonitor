package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
)

func testAuth(t *testing.T) *Auth {
	t.Helper()
	hash, err := bcrypt.GenerateFromPassword([]byte("password"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	return NewAuth(
		string(hash),
		strings.Repeat("s", 32),
		time.Hour,
		false,
		5,
		time.Minute,
	)
}

func TestPassword(t *testing.T) {
	auth := testAuth(t)
	if !auth.CheckPassword("password") {
		t.Fatal("correct password rejected")
	}
	if auth.CheckPassword("wrong") {
		t.Fatal("wrong password accepted")
	}
}

func TestSessionRoundTrip(t *testing.T) {
	auth := testAuth(t)
	recorder := httptest.NewRecorder()
	session, err := auth.NewSession(recorder)
	if err != nil {
		t.Fatal(err)
	}
	cookies := recorder.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("cookies = %d, want 1", len(cookies))
	}
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	request.AddCookie(cookies[0])
	parsed, ok := auth.Session(request)
	if !ok {
		t.Fatal("session was rejected")
	}
	if parsed.CSRF != session.CSRF {
		t.Fatalf("CSRF = %q, want %q", parsed.CSRF, session.CSRF)
	}

	cookies[0].Value += "tampered"
	request = httptest.NewRequest(http.MethodGet, "/", nil)
	request.AddCookie(cookies[0])
	if _, ok := auth.Session(request); ok {
		t.Fatal("tampered session was accepted")
	}
}

func TestLoginCSRF(t *testing.T) {
	auth := testAuth(t)
	recorder := httptest.NewRecorder()
	token, err := auth.NewLoginCSRF(recorder)
	if err != nil {
		t.Fatal(err)
	}
	cookies := recorder.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("cookies = %d, want 1", len(cookies))
	}
	request := httptest.NewRequest(http.MethodPost, "/login", nil)
	request.AddCookie(cookies[0])
	if !auth.CheckLoginCSRF(request, token) {
		t.Fatal("login CSRF rejected")
	}
	if auth.CheckLoginCSRF(request, "wrong") {
		t.Fatal("wrong login CSRF accepted")
	}
}
