package corewebhook

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/profause/kupapaybot/internal/queue"
	"github.com/profause/kupapaybot/internal/transferroute"
	"github.com/profause/kupapaybot/pkg/config"
	"github.com/profause/kupapaybot/pkg/logger"
	"github.com/profause/kupapaybot/pkg/routing"
	"go.uber.org/fx"
)

// SignatureHeader carries the HMAC-SHA256 of the raw body, computed with
// CORE_API_WEBHOOK_SECRET.
const SignatureHeader = "X-KupaPay-Signature"

// Event is the core API's transfer status notification. Both a flat and a
// nested ("data") shape are accepted so the contract can evolve without a
// coordinated deploy.
type Event struct {
	Event      string    `json:"event"`
	Reference  string    `json:"reference"`
	Status     string    `json:"status"`
	OccurredAt time.Time `json:"occurred_at"`
	Data       *struct {
		Reference  string    `json:"reference"`
		Status     string    `json:"status"`
		OccurredAt time.Time `json:"occurred_at"`
	} `json:"data"`
}

func (e Event) reference() string {
	if e.Reference != "" {
		return strings.TrimSpace(e.Reference)
	}
	if e.Data != nil {
		return strings.TrimSpace(e.Data.Reference)
	}
	return ""
}

func (e Event) status() string {
	if e.Status != "" {
		return strings.ToUpper(strings.TrimSpace(e.Status))
	}
	if e.Data != nil {
		return strings.ToUpper(strings.TrimSpace(e.Data.Status))
	}
	return ""
}

// Handler receives signed transfer-status webhooks from the core API and turns
// them into a proactive WhatsApp message. It reads no financial state: the
// event is rendered verbatim, and the reply is queued so a Graph API failure
// does not lose it.
type Handler struct {
	queue  *queue.Store
	routes *transferroute.Store
	config *config.Config
	log    *logger.Logger
}

type HandlerParams struct {
	fx.In

	Queue  *queue.Store
	Routes *transferroute.Store
	Config *config.Config
	Logger *logger.Logger
}

func NewHandler(p HandlerParams) (*Handler, error) {
	if p.Queue == nil {
		return nil, errors.New("queue store is required")
	}
	if p.Routes == nil {
		return nil, errors.New("transfer route store is required")
	}
	if p.Config == nil {
		return nil, errors.New("config is required")
	}
	if p.Logger == nil {
		p.Logger = logger.NewNop()
	}
	return &Handler{queue: p.Queue, routes: p.Routes, config: p.Config, log: p.Logger}, nil
}

var _ routing.Mountable = (*Handler)(nil)

func (h *Handler) Mount(s *routing.Surfaces) {
	g := s.Webhooks.Group("/core")
	g.Post("/transfers/status", h.TransferStatus)
}

// TransferStatus accepts a transfer status change.
// @Summary Receive core API transfer status
// @Tags CoreWebhook
// @Param X-KupaPay-Signature header string true "HMAC-SHA256 of the raw body"
// @Success 200 {string} string "ok"
// @Failure 403 {string} string "invalid signature"
// @Failure 503 {string} string "webhook disabled"
// @Router /webhook/v1/core/transfers/status [post]
func (h *Handler) TransferStatus(c fiber.Ctx) error {
	secret := strings.TrimSpace(h.config.CoreAPI.WebhookSecret)
	if secret == "" {
		h.log.Warnw("core api webhook received but CORE_API_WEBHOOK_SECRET is empty")
		return c.Status(fiber.StatusServiceUnavailable).SendString("webhook disabled")
	}

	body := c.Body()
	if !verify(secret, body, c.Get(SignatureHeader)) {
		h.log.Warnw("core api webhook signature rejected")
		return c.Status(fiber.StatusForbidden).SendString("invalid signature")
	}

	var event Event
	if err := json.Unmarshal(body, &event); err != nil {
		h.log.Errorw("failed to decode core api webhook", "error", err)
		return c.Status(fiber.StatusBadRequest).SendString("invalid payload")
	}

	reference := event.reference()
	status := event.status()
	if reference == "" || status == "" {
		h.log.Warnw("core api webhook missing reference or status")
		return c.Status(fiber.StatusBadRequest).SendString("invalid payload")
	}

	route, err := h.routes.GetByRef(c.Context(), reference)
	if errors.Is(err, transferroute.ErrNotFound) {
		// A webhook for a transfer this bot did not start: acknowledge so the
		// core API stops retrying, but do not invent a recipient.
		h.log.Warnw("core api webhook for unknown transfer", "reference", reference)
		return c.Status(fiber.StatusOK).SendString("ok")
	}
	if err != nil {
		h.log.Errorw("failed to resolve transfer route", "reference", reference, "error", err)
		return c.Status(fiber.StatusInternalServerError).SendString("lookup failed")
	}

	message := statusMessage(route.WaID, reference, status)
	if err := h.queue.Enqueue(c.Context(), queue.KindOutboundMessage, message, time.Time{}); err != nil {
		h.log.Errorw("failed to enqueue transfer status message", "reference", reference, "error", err)
		return c.Status(fiber.StatusInternalServerError).SendString("enqueue failed")
	}
	return c.Status(fiber.StatusOK).SendString("ok")
}

func statusMessage(waID, reference, status string) queue.OutboundMessage {
	body := "Update on transfer " + reference + ": " + humanStatus(status) + "."
	return queue.OutboundMessage{WaID: waID, Body: body}
}

func humanStatus(status string) string {
	switch status {
	case "AWAITING_PAYMENT":
		return "we are waiting for your payment"
	case "PAYMENT_RECEIVED":
		return "your payment was received"
	case "PROCESSING", "PAYOUT_PROCESSING":
		return "your transfer is being processed"
	case "COMPLETED":
		return "your transfer has been completed"
	case "FAILED":
		return "your transfer failed"
	case "CANCELLED":
		return "your transfer was cancelled"
	case "REFUNDED":
		return "your transfer was refunded"
	default:
		return "status " + status
	}
}

func verify(secret string, body []byte, header string) bool {
	header = strings.TrimSpace(header)
	if header == "" {
		return false
	}
	header = strings.TrimPrefix(header, "sha256=")
	provided, err := hex.DecodeString(header)
	if err != nil {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return hmac.Equal(mac.Sum(nil), provided)
}
