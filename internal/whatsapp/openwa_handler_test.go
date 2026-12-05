package whatsapp

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/profause/kupapaybot/pkg/config"
	"github.com/profause/kupapaybot/pkg/logger"
	"github.com/profause/kupapaybot/pkg/routing"
)

func TestReceiveOpenWA(t *testing.T) {
	tests := []struct {
		name        string
		payload     string
		status      int
		missing     string
		signingBody string
		secret      string
		idempotency string
		deliveryID  string
	}{
		{
			name:        "received message",
			payload:     `{"event":"message.received","timestamp":"2026-12-05T01:36:25.461Z","sessionId":"session-1","idempotencyKey":"msg-1","deliveryId":"delivery-1","data":{"id":"msg-1","from":"33973325549699@lid","to":"233508441429@c.us","chatId":"33973325549699@lid","body":"Hi","type":"text","timestamp":1796434585,"fromMe":false}}`,
			status:      fiber.StatusOK,
			idempotency: "msg-1",
			deliveryID:  "delivery-1",
		},
		{
			name:        "sent message",
			payload:     `{"event":"message.sent","timestamp":"2026-12-05T01:36:26.891Z","sessionId":"session-1","idempotencyKey":"msg-2","deliveryId":"delivery-2","data":{"id":"msg-2","body":"Welcome","fromMe":true}}`,
			status:      fiber.StatusOK,
			idempotency: "msg-2",
			deliveryID:  "delivery-2",
		},
		{
			name:        "acknowledgement",
			payload:     `{"event":"message.ack","timestamp":"2026-12-05T01:36:27.751Z","sessionId":"session-1","idempotencyKey":"ack-1","deliveryId":"delivery-3","data":{"id":"msg-2","messageId":"msg-2","status":"read","ack":3,"chatId":"33973325549699@lid"}}`,
			status:      fiber.StatusOK,
			idempotency: "ack-1",
			deliveryID:  "delivery-3",
		},
		{
			name:        "missing idempotency header",
			payload:     `{"event":"message.received","idempotencyKey":"msg-1","deliveryId":"delivery-1","data":{"id":"msg-1"}}`,
			missing:     "X-Openwa-Idempotency-Key",
			status:      fiber.StatusBadRequest,
			idempotency: "msg-1",
			deliveryID:  "delivery-1",
		},
		{
			name:        "payload header mismatch",
			payload:     `{"event":"message.received","idempotencyKey":"different","deliveryId":"delivery-1","data":{"id":"msg-1"}}`,
			status:      fiber.StatusBadRequest,
			idempotency: "msg-1",
			deliveryID:  "delivery-1",
		},
		{
			name:        "invalid signature",
			payload:     `{"event":"message.received","idempotencyKey":"msg-1","deliveryId":"delivery-1","data":{"id":"msg-1"}}`,
			signingBody: `{"event":"message.received","idempotencyKey":"tampered","deliveryId":"delivery-1","data":{"id":"msg-1"}}`,
			status:      fiber.StatusForbidden,
			idempotency: "msg-1",
			deliveryID:  "delivery-1",
		},
		{
			name:        "missing configured secret",
			payload:     `{"event":"message.received","idempotencyKey":"msg-1","deliveryId":"delivery-1","data":{"id":"msg-1"}}`,
			secret:      " ",
			status:      fiber.StatusServiceUnavailable,
			idempotency: "msg-1",
			deliveryID:  "delivery-1",
		},
		{
			name:        "malformed payload",
			payload:     `not-json`,
			status:      fiber.StatusBadRequest,
			idempotency: "msg-1",
			deliveryID:  "delivery-1",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			secret := tt.secret
			if secret == "" {
				secret = "openwa-secret"
			}
			app := openWATestApp(secret)
			signingBody := tt.payload
			if tt.signingBody != "" {
				signingBody = tt.signingBody
			}
			req := httptest.NewRequest(http.MethodPost, "/webhook/v1/openwa", bytes.NewBufferString(tt.payload))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Openwa-Idempotency-Key", tt.idempotency)
			req.Header.Set("X-Openwa-Delivery-Id", tt.deliveryID)
			req.Header.Set("X-Openwa-Signature", openWASignature(secret, []byte(signingBody)))
			if tt.missing != "" {
				req.Header.Del(tt.missing)
			}

			resp, err := app.Test(req)
			if err != nil {
				t.Fatalf("app.Test() error = %v", err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != tt.status {
				t.Fatalf("status = %d, want %d", resp.StatusCode, tt.status)
			}
		})
	}
}

func openWATestApp(secret string) *fiber.App {
	app := fiber.New()
	handler := &Handler{
		config: &config.Config{OpenWA: config.OpenWAConfig{WebhookSecret: secret}},
		log:    logger.NewNop(),
	}
	handler.Mount(routing.NewSurfaces(routing.Config{
		App:          app,
		WebhookGroup: "/webhook/v1",
	}))
	return app
}

func openWASignature(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write(body)
	return hex.EncodeToString(mac.Sum(nil))
}
