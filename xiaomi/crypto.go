package xiaomi

import (
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"net/url"
	"strings"
	"time"
)

type kv struct {
	Key   string
	Value string
}

func genNonce() (string, error) {
	var randomPart [8]byte
	if _, err := rand.Read(randomPart[:]); err != nil {
		return "", err
	}

	part2 := uint64(time.Now().UnixMilli() / 60000)
	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], part2)
	start := 0
	for start < 7 && buf[start] == 0 {
		start++
	}

	raw := append(append([]byte{}, randomPart[:]...), buf[start:]...)
	return base64.StdEncoding.EncodeToString(raw), nil
}

func signedNonce(ssecurity, nonce string) (string, error) {
	secret, err := base64.StdEncoding.DecodeString(ssecurity)
	if err != nil {
		return "", fmt.Errorf("decode ssecurity: %w", err)
	}
	decodedNonce, err := base64.StdEncoding.DecodeString(nonce)
	if err != nil {
		return "", fmt.Errorf("decode nonce: %w", err)
	}

	digest := sha256.New()
	digest.Write(secret)
	digest.Write(decodedNonce)
	return base64.StdEncoding.EncodeToString(digest.Sum(nil)), nil
}

func sha1Sign(method, rawURL string, params []kv, signed string) (string, error) {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return "", fmt.Errorf("parse API URL: %w", err)
	}
	path := parsed.Path
	if strings.HasPrefix(path, "/app/") {
		path = path[4:]
	}

	parts := []string{strings.ToUpper(method), path}
	for _, param := range params {
		parts = append(parts, param.Key+"="+param.Value)
	}
	parts = append(parts, signed)

	sum := sha1.Sum([]byte(strings.Join(parts, "&")))
	return base64.StdEncoding.EncodeToString(sum[:]), nil
}

func encryptData(signed, data string) (string, error) {
	key, err := base64.StdEncoding.DecodeString(signed)
	if err != nil {
		return "", fmt.Errorf("decode signed nonce: %w", err)
	}
	cipher := newRC4(key)
	return base64.StdEncoding.EncodeToString(cipher.crypt([]byte(data))), nil
}

func decryptData(signed, data string) ([]byte, error) {
	key, err := base64.StdEncoding.DecodeString(signed)
	if err != nil {
		return nil, fmt.Errorf("decode signed nonce: %w", err)
	}
	payload, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		return nil, fmt.Errorf("decode encrypted payload: %w", err)
	}
	return newRC4(key).crypt(payload), nil
}

type rc4Cipher struct {
	s [256]byte
	i byte
	j byte
}

func newRC4(key []byte) *rc4Cipher {
	if len(key) == 0 {
		panic("empty RC4 key")
	}
	c := &rc4Cipher{}
	for i := range 256 {
		c.s[i] = byte(i)
	}
	var j byte
	for i := range 256 {
		j += c.s[i] + key[i%len(key)]
		c.s[i], c.s[j] = c.s[j], c.s[i]
	}
	c.crypt(make([]byte, 1024))
	return c
}

func (c *rc4Cipher) crypt(data []byte) []byte {
	out := make([]byte, len(data))
	for n, value := range data {
		c.i++
		c.j += c.s[c.i]
		c.s[c.i], c.s[c.j] = c.s[c.j], c.s[c.i]
		out[n] = value ^ c.s[byte(int(c.s[c.i])+int(c.s[c.j]))]
	}
	return out
}
