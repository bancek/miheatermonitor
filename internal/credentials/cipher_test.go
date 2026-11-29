package credentials

import (
	"encoding/base64"
	"testing"
)

func testKey(fill byte) string {
	raw := make([]byte, 32)
	for i := range raw {
		raw[i] = fill
	}
	return base64.StdEncoding.EncodeToString(raw)
}

func TestRoundTrip(t *testing.T) {
	cipher, err := NewCipher(testKey(1))
	if err != nil {
		t.Fatal(err)
	}
	input := Credentials{PassToken: "pass", UserID: "user"}
	blob, err := cipher.Encrypt(input)
	if err != nil {
		t.Fatal(err)
	}
	output, err := cipher.Decrypt(blob)
	if err != nil {
		t.Fatal(err)
	}
	if output != input {
		t.Fatalf("output = %+v, want %+v", output, input)
	}
}

func TestWrongKeyFails(t *testing.T) {
	first, _ := NewCipher(testKey(1))
	second, _ := NewCipher(testKey(2))
	blob, err := first.Encrypt(Credentials{PassToken: "pass", UserID: "user"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := second.Decrypt(blob); err == nil {
		t.Fatal("expected decryption failure")
	}
}

func TestRejectsInvalidKey(t *testing.T) {
	if _, err := NewCipher("not-base64"); err == nil {
		t.Fatal("expected invalid key error")
	}
	if _, err := NewCipher(base64.StdEncoding.EncodeToString([]byte("short"))); err == nil {
		t.Fatal("expected key length error")
	}
}
