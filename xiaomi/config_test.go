package xiaomi

import "testing"

func TestRandomString(t *testing.T) {
	value, err := randomString(16)
	if err != nil {
		t.Fatal(err)
	}
	if len(value) != 16 {
		t.Fatalf("length = %d, want 16", len(value))
	}
}
