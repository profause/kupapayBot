package whatsapp

import (
	"bytes"
	"crypto/subtle"
	"encoding/json"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/profause/kupapaybot/internal/queue"
	"github.com/profause/kupapaybot/pkg/config"
	"github.com/profause/kupapaybot/pkg/logger"
	"github.com/profause/kupapaybot/pkg/routing"
	"go.uber.org/fx"
)

// Handler owns the Meta webhook endpoints. It does the minimum work required
// to acknowledge Meta inside the 2s budget: verify, dedupe, persist, enqueue.
// Every conversation decision happens later in the worker.
type Handler struct {
	store  *EventStore
	queue  *queue.Store
	config *config.Config
	log    *logger.Logger
}

type HandlerParams struct {
	fx.In

	Store  *EventStore
	Queue  *queue.Store
	Config *config.Config
	Logger *logger.Logger
}

func NewHandler(p HandlerParams) (*Handler, error) {
	if p.Store == nil {
		return nil, fiber.ErrInternalServerError
	}
	if p.Queue == nil {
		return nil, fiber.ErrInternalServerError
	}
	if p.Config == nil {
		return nil, fiber.ErrInternalServerError
	}
	if p.Logger == nil {
		p.Logger = logger.NewNop()
	}
	return &Handler{store: p.Store, queue: p.Queue, config: p.Config, log: p.Logger}, nil
}

var _ routing.Mountable = (*Handler)(nil)

func (h *Handler) Mount(s *routing.Surfaces) {
	g := s.Webhooks.Group("/whatsapp")
	g.Get("", h.Verify)
	g.Post("", h.Receive)
	s.Webhooks.Post("/openwa", h.ReceiveOpenWA)
}

type openWAEvent struct {
	Event          string          `json:"event"`
	IdempotencyKey string          `json:"idempotencyKey"`
	DeliveryID     string          `json:"deliveryId"`
	Data           json.RawMessage `json:"data"`
}

// ReceiveOpenWA verifies and acknowledges OpenWA event deliveries. This
// endpoint is intentionally separate from the Meta webhook and does not feed
// events into the bot's conversation pipeline.
// @Summary Receive OpenWA webhook
// @Tags WhatsApp
// @Param X-Openwa-Idempotency-Key header string true "Event idempotency key"
// @Param X-Openwa-Signature header string true "HMAC-SHA256 of the raw body"
// @Param X-Openwa-Delivery-Id header string true "Delivery identifier"
// @Success 200 {string} string "EVENT_RECEIVED"
// @Failure 400 {string} string "invalid payload or headers"
// @Failure 403 {string} string "invalid signature"
// @Failure 503 {string} string "webhook disabled"
// @Router /webhook/v1/openwa [post]
func (h *Handler) ReceiveOpenWA(c fiber.Ctx) error {
	secret := strings.TrimSpace(h.config.OpenWA.WebhookSecret)
	if secret == "" {
		h.log.Warnw("openwa webhook received but OPENWA_WEBHOOK_SECRET is empty")
		return c.Status(fiber.StatusServiceUnavailable).SendString("webhook disabled")
	}

	idempotencyKey := strings.TrimSpace(c.Get("X-Openwa-Idempotency-Key"))
	signature := c.Get("X-Openwa-Signature")
	deliveryID := strings.TrimSpace(c.Get("X-Openwa-Delivery-Id"))
	if idempotencyKey == "" || strings.TrimSpace(signature) == "" || deliveryID == "" {
		return c.Status(fiber.StatusBadRequest).SendString("missing required headers")
	}

	body := c.Body()
	if !VerifyOpenWASignature(secret, body, signature) {
		h.log.Warnw("openwa webhook signature rejected")
		return c.Status(fiber.StatusForbidden).SendString("invalid signature")
	}

	var event openWAEvent
	if err := json.Unmarshal(body, &event); err != nil {
		h.log.Warnw("failed to decode openwa webhook", "error", err)
		return c.Status(fiber.StatusBadRequest).SendString("invalid payload")
	}
	data := bytes.TrimSpace(event.Data)
	if strings.TrimSpace(event.Event) == "" || len(data) == 0 || data[0] != '{' ||
		event.IdempotencyKey != idempotencyKey || event.DeliveryID != deliveryID {
		return c.Status(fiber.StatusBadRequest).SendString("invalid payload or headers")
	}

	h.log.Infow("openwa webhook acknowledged",
		"event", event.Event,
		"delivery_id", deliveryID,
	)
	return c.Status(fiber.StatusOK).SendString("EVENT_RECEIVED")
}

// Verify answers Meta's subscription handshake.
// @Summary Verify WhatsApp webhook
// @Tags WhatsApp
// @Param hub.mode query string true "subscribe"
// @Param hub.verify_token query string true "Configured verify token"
// @Param hub.challenge query string true "Challenge to echo"
// @Success 200 {string} string "challenge"
// @Failure 403 {string} string "forbidden"
// @Router /webhook/v1/whatsapp [get]
func (h *Handler) Verify(c fiber.Ctx) error {
	mode := c.Query("hub.mode")
	token := c.Query("hub.verify_token")
	challenge := c.Query("hub.challenge")

	expected := h.config.WhatsApp.VerifyToken
	if mode != "subscribe" || strings.TrimSpace(expected) == "" || subtle.ConstantTimeCompare([]byte(token), []byte(expected)) != 1 {
		h.log.Warnw("whatsapp webhook verification rejected", "mode", mode)
		return c.Status(fiber.StatusForbidden).SendString("forbidden")
	}
	return c.Status(fiber.StatusOK).SendString(challenge)
}

// Receive accepts an inbound webhook delivery.
// @Summary Receive WhatsApp webhook
// @Tags WhatsApp
// @Param X-Hub-Signature-256 header string true "HMAC of the raw body"
// @Success 200 {string} string "EVENT_RECEIVED"
// @Failure 403 {string} string "invalid signature"
// @Failure 500 {string} string "processing failed"
// @Router /webhook/v1/whatsapp [post]
func (h *Handler) Receive(c fiber.Ctx) error {
	body := c.Body()

	if !h.authorized(c, body) {
		h.log.Warnw("whatsapp webhook signature rejected",
			"signature_present", c.Get("X-Hub-Signature-256") != "",
		)
		return c.Status(fiber.StatusForbidden).SendString("invalid signature")
	}

	var webhook Webhook
	if err := json.Unmarshal(body, &webhook); err != nil {
		// Meta will not fix a malformed payload by retrying it.
		h.log.Errorw("failed to decode whatsapp webhook", "error", err)
		return c.Status(fiber.StatusOK).SendString("EVENT_RECEIVED")
	}

	maxAge := time.Duration(h.config.Bot.MaxMessageAge) * time.Second
	if maxAge <= 0 {
		maxAge = 5 * time.Minute
	}

	for _, entry := range webhook.Entry {
		for _, change := range entry.Changes {
			for _, message := range change.Value.Messages {
				h.handleMessage(c, message, maxAge)
			}
			// Delivery/read receipts are informational. The core API owns
			// transfer status, so the bot never treats these as truth.
			for _, status := range change.Value.Statuses {
				h.log.Debugw("whatsapp status receipt",
					"message_id", status.ID,
					"status", status.Status,
					"recipient", status.RecipientID,
				)
			}
		}
	}

	return c.Status(fiber.StatusOK).SendString("EVENT_RECEIVED")
}

func (h *Handler) handleMessage(c fiber.Ctx, message InboundMessage, maxAge time.Duration) {
	inbound := message.toInbound()
	if inbound.MessageID == "" || inbound.WaID == "" {
		return
	}
	if inbound.Text == "" && inbound.InteractiveID == "" {
		h.log.Debugw("ignoring unsupported whatsapp message type",
			"message_id", inbound.MessageID,
			"type", message.Type,
		)
		return
	}

	// Record before enqueueing: a crash between the two means the message is
	// dropped, which is safer than processing the same message twice.
	raw, err := json.Marshal(message)
	if err != nil {
		h.log.Errorw("failed to encode whatsapp event", "error", err)
		return
	}
	inserted, err := h.store.RecordInbound(c.Context(), inbound.MessageID, inbound.WaID, raw)
	if err != nil {
		h.log.Errorw("failed to record whatsapp event", "message_id", inbound.MessageID, "error", err)
		return
	}
	if !inserted {
		h.log.Debugw("dropping duplicate whatsapp message", "message_id", inbound.MessageID)
		return
	}

	if !inbound.Timestamp.IsZero() && time.Since(inbound.Timestamp) > maxAge {
		h.log.Warnw("dropping stale whatsapp message",
			"message_id", inbound.MessageID,
			"age", time.Since(inbound.Timestamp).String(),
		)
		return
	}

	if err := h.queue.Enqueue(c.Context(), queue.KindInboundMessage, queue.InboundMessage{
		MessageID:     inbound.MessageID,
		WaID:          inbound.WaID,
		Text:          inbound.Text,
		InteractiveID: inbound.InteractiveID,
		Timestamp:     inbound.Timestamp,
	}, time.Time{}); err != nil {
		h.log.Errorw("failed to enqueue whatsapp message", "message_id", inbound.MessageID, "error", err)
	}
}

// authorized enforces the HMAC signature. When no secret is configured the
// webhook is open in development so the endpoint can be exercised locally, but
// it fails closed in every deployed environment.
func (h *Handler) authorized(c fiber.Ctx, body []byte) bool {
	secret := strings.TrimSpace(h.config.WhatsApp.AppSecret)
	if secret == "" {
		if h.config.App.IsProduction() || h.config.App.IsSandbox() {
			return false
		}
		h.log.Warnw("WHATSAPP_APP_SECRET is empty; accepting unsigned webhook outside production")
		return true
	}
	return VerifySignature(secret, body, c.Get("X-Hub-Signature-256"))
}
