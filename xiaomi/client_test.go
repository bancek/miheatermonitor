package xiaomi

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestParseAccountResponse(t *testing.T) {
	body := []byte(`&&&START&&&{"code":0,"userId":123,"cUserId":"c","ssecurity":"SEC","location":"https://sts.example/sts","nonce":456}`)
	parsed, err := parseAccountResponse(body)
	if err != nil {
		t.Fatal(err)
	}
	if string(parsed.Code) != "0" {
		t.Fatalf("code = %q", parsed.Code)
	}
	if string(parsed.UserID) != "123" || string(parsed.CUserID) != "c" {
		t.Fatalf("unexpected ids: %+v", parsed)
	}
	if string(parsed.Nonce) != "456" {
		t.Fatalf("nonce = %q", parsed.Nonce)
	}
}

func TestIsAuthErrorCode(t *testing.T) {
	cases := []struct {
		code    string
		message string
		want    bool
	}{
		{"3", "", true},
		{"0", "auth err", true},
		{"0", "invalid signature", true},
		{"0", "SERVICETOKEN_EXPIRED", true},
		{"0", "ok", false},
	}
	for _, test := range cases {
		if got := isAuthErrorCode(test.code, test.message); got != test.want {
			t.Fatalf("isAuthErrorCode(%q, %q) = %t, want %t", test.code, test.message, got, test.want)
		}
	}
}

func TestRegionFromSTSLocation(t *testing.T) {
	cases := map[string]string{
		"https://sts.api.io.mi.com/sts?p_idc=Europe":        "de",
		"https://sts.api.io.mi.com/sts?p_idc=China":         "cn",
		"https://sts.api.io.mi.com/sts?p_idc=India":         "i2",
		"https://sts.api.io.mi.com/sts?p_idc=Russia":        "ru",
		"https://sts.api.io.mi.com/sts?p_idc=Singapore":     "sg",
		"https://sts.api.io.mi.com/sts?p_idc=Taiwan":        "tw",
		"https://sts.api.io.mi.com/sts?p_idc=United+States": "us",
		"https://sts.api.io.mi.com/sts?p_idc=Unknown":       "",
		"not a url": "",
	}
	for input, want := range cases {
		if got := regionFromSTSLocation(input); got != want {
			t.Fatalf("regionFromSTSLocation(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestAuthErrorReauthSentinel(t *testing.T) {
	if !errors.Is(&AuthError{ReauthRequired: true}, ErrReauthRequired) {
		t.Fatal("reauth AuthError does not wrap ErrReauthRequired")
	}
	if errors.Is(&AuthError{Message: "expired service token"}, ErrReauthRequired) {
		t.Fatal("ordinary AuthError wrapped ErrReauthRequired")
	}
}

func TestAuthenticateWithoutCredentialsRequiresReauth(t *testing.T) {
	client := NewClient(Config{})
	if !client.ReauthRequired() {
		t.Fatal("ReauthRequired() = false without credentials")
	}
	err := client.Authenticate(context.Background())
	if !errors.Is(err, ErrReauthRequired) {
		t.Fatalf("Authenticate() error = %v, want ErrReauthRequired", err)
	}
}

func TestSetCredentialsClearsReauth(t *testing.T) {
	client := NewClient(Config{PassToken: "old", UserID: "old"})
	client.markReauthRequired()
	if client.canRefresh() {
		t.Fatal("canRefresh() = true after markReauthRequired")
	}
	client.SetCredentials("new", "new")
	if !client.canRefresh() {
		t.Fatal("canRefresh() = false after SetCredentials")
	}
}

func TestSignSTSLocation(t *testing.T) {
	got := signSTSLocation("https://sts.example/sts?foo=1", "NONCE", "SEC")
	if !strings.Contains(got, "clientSign=") {
		t.Fatalf("signed location = %q", got)
	}
	if again := signSTSLocation(got, "NONCE", "SEC"); again != got {
		t.Fatalf("location was signed twice: %q", again)
	}
}
