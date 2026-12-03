package whatsapp

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"testing"
)

func TestVerifySignature(t *testing.T) {
	secret := "app-secret"
	body := []byte(`{"object":"whatsapp_business_account"}`)

	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	header := "sha256=" + hex.EncodeToString(mac.Sum(nil))

	if !VerifySignature(secret, body, header) {
		t.Fatal("expected a valid signature to be accepted")
	}
	if VerifySignature(secret, []byte(`{"tampered":true}`), header) {
		t.Fatal("expected a tampered body to be rejected")
	}
	if VerifySignature(secret, body, "sha256=deadbeef") {
		t.Fatal("expected a malformed signature to be rejected")
	}
	if VerifySignature("", body, header) {
		t.Fatal("expected an empty secret to be rejected")
	}
	if VerifySignature(secret, body, "md5="+hex.EncodeToString(mac.Sum(nil))) {
		t.Fatal("expected a non-sha256 prefix to be rejected")
	}
}
