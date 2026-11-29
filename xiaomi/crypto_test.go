package xiaomi

import (
	"encoding/base64"
	"encoding/json"
	"reflect"
	"testing"
)

// These vectors were produced by the verified Python implementation.
func TestSignAndEncryptParity(t *testing.T) {
	const (
		ssecurity   = "MDEyMzQ1Njc4OWFiY2RlZg=="
		nonce       = "MDEyMzQ1Njc4OWFi"
		wantSigned  = "dYCeQionM3qdaorn4QHELnm40WZGRax7QPd8WyeRVv4="
		apiURL      = "https://de.api.io.mi.com/app/device/batchdevicedatas"
		data        = `[{"did":"650284190","props":["prop.2.1","prop.2.5","prop.4.7"]}]`
		wantHash    = "GqLh6SZZCU5jGY/rQjgfsFeLpjM="
		wantEncData = "Ihkwj6Z8IN+/L/kqJQpaQMTGnn05rQOQ0M3SfGf3CGV0w6nA+qQYEVwzroYs5boqHTCduWOPq5j1lnYdLCmTpw=="
		wantEncHash = "PhNeg/lLWL/eTPlwUGtBA6yc2zdomxSz0NS9ew=="
		wantSig     = "YivTRHvTiTVKcV8oB2izTMNKr4g="
	)

	signed, err := signedNonce(ssecurity, nonce)
	if err != nil {
		t.Fatal(err)
	}
	if signed != wantSigned {
		t.Fatalf("signedNonce = %q, want %q", signed, wantSigned)
	}

	params := []kv{{Key: "data", Value: data}}
	hash, err := sha1Sign("POST", apiURL, params, signed)
	if err != nil {
		t.Fatal(err)
	}
	if hash != wantHash {
		t.Fatalf("rc4 hash = %q, want %q", hash, wantHash)
	}

	params = append(params, kv{Key: "rc4_hash__", Value: hash})
	encrypted := make([]kv, len(params))
	for i, param := range params {
		encrypted[i].Key = param.Key
		encrypted[i].Value, err = encryptData(signed, param.Value)
		if err != nil {
			t.Fatal(err)
		}
	}
	if encrypted[0].Value != wantEncData {
		t.Fatalf("encrypted data = %q, want %q", encrypted[0].Value, wantEncData)
	}
	if encrypted[1].Value != wantEncHash {
		t.Fatalf("encrypted hash = %q, want %q", encrypted[1].Value, wantEncHash)
	}

	signature, err := sha1Sign("POST", apiURL, encrypted, signed)
	if err != nil {
		t.Fatal(err)
	}
	if signature != wantSig {
		t.Fatalf("signature = %q, want %q", signature, wantSig)
	}
}

func TestDecryptResponse(t *testing.T) {
	const (
		signed = "dYCeQionM3qdaorn4QHELnm40WZGRax7QPd8WyeRVv4="
		body   = "AkBxhKt9IN+9KeA6NV8LAo6X2zQ551Hdz9XSahz3CnJoxuuG9q8aRlx16dlu87w1ESKToTOG5pipzSgEPFrf2KI3JuXctmsCyhSAkkfuUmA6NVoPcMCqxAl/yZP+0XpusGSPBBCxN+7DeRgvZWHzyWfMJoc="
		want   = `{"code":0,"message":"ok","result":{"650284190":{"prop.2.1":"true","prop.2.5":"19.0","prop.4.7":"18.72"}}}`
	)
	plain, err := decryptData(signed, body)
	if err != nil {
		t.Fatal(err)
	}
	var gotValue, wantValue map[string]any
	if err := json.Unmarshal(plain, &gotValue); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(want), &wantValue); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotValue, wantValue) {
		t.Fatalf("decrypted = %s, want %s", plain, want)
	}
}

func TestGenNonce(t *testing.T) {
	nonce, err := genNonce()
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := base64.StdEncoding.DecodeString(nonce)
	if err != nil {
		t.Fatal(err)
	}
	if len(decoded) < 8 {
		t.Fatalf("nonce decoded length = %d, want >= 8", len(decoded))
	}
}
