package xiaomi

import "crypto/rand"

const DefaultUserAgentTemplate = "Android-7.1.1-1.0.0-ONEPLUS A3010-136-%s APP/xiaomi.smarthome APPV/62830"

// Config is the only credential input the library needs.
type Config struct {
	PassToken string
	UserID    string
}

func randomString(length int) (string, error) {
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	out := make([]byte, length)
	if _, err := rand.Read(out); err != nil {
		return "", err
	}
	for i := range out {
		out[i] = alphabet[int(out[i])%len(alphabet)]
	}
	return string(out), nil
}
