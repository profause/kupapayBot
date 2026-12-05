package whatsapp

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// VerifyOpenWASignature checks the HMAC-SHA256 signature of the raw request
// body. The signature may be bare hexadecimal or prefixed with "sha256=".
func VerifyOpenWASignature(secret string, body []byte, header string) bool {
	if strings.TrimSpace(secret) == "" {
		return false
	}

	header = strings.TrimSpace(header)
	header = strings.TrimPrefix(header, "sha256=")
	provided, err := hex.DecodeString(header)
	if err != nil {
		return false
	}

	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write(body)
	return hmac.Equal(mac.Sum(nil), provided)
}
