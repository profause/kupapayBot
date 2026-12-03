package whatsapp

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// VerifySignature checks X-Hub-Signature-256 against the raw request body.
// Meta signs sha256=<hex>; comparing the computed HMAC in constant time keeps
// the endpoint from becoming a signature oracle.
func VerifySignature(appSecret string, body []byte, header string) bool {
	if strings.TrimSpace(appSecret) == "" {
		return false
	}
	header = strings.TrimSpace(header)
	if header == "" {
		return false
	}
	const prefix = "sha256="
	if !strings.HasPrefix(header, prefix) {
		return false
	}
	provided, err := hex.DecodeString(strings.TrimPrefix(header, prefix))
	if err != nil {
		return false
	}

	mac := hmac.New(sha256.New, []byte(appSecret))
	mac.Write(body)
	return hmac.Equal(mac.Sum(nil), provided)
}
