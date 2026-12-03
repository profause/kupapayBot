package chat

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/profause/kupapaybot/internal/conversation"
	"github.com/profause/kupapaybot/internal/coreapi"
	"github.com/profause/kupapaybot/internal/intent"
	"github.com/profause/kupapaybot/internal/queue"
	"github.com/profause/kupapaybot/internal/transferroute"
	"github.com/profause/kupapaybot/pkg/config"
	"github.com/profause/kupapaybot/pkg/logger"
	"github.com/shopspring/decimal"
	"go.uber.org/fx"
)

type Service interface {
	Handle(ctx context.Context, in queue.InboundMessage) error
}

// RouteStore remembers which WhatsApp number started a transfer. Narrow
// interfaces keep the service testable with hand-written stubs.
type RouteStore interface {
	Remember(ctx context.Context, route transferroute.Route) error
	GetByRef(ctx context.Context, transferRef string) (*transferroute.Route, error)
}

// Enqueuer is the outbox used for replies. The queue implementation is
// durable, so a reply is retried independently of the conversation turn.
type Enqueuer interface {
	Enqueue(ctx context.Context, kind queue.Kind, payload any, runAt time.Time) error
}

var _ Service = (*service)(nil)

type service struct {
	conversations conversation.Service
	intent        intent.Resolver
	core          coreapi.Client
	routes        RouteStore
	queue         Enqueuer
	config        *config.Config
	log           *logger.Logger
	now           func() time.Time
}

type ServiceParams struct {
	fx.In

	Conversations conversation.Service
	Intent        intent.Resolver
	Core          coreapi.Client
	Routes        RouteStore
	Queue         Enqueuer
	Config        *config.Config
	Logger        *logger.Logger
}

func NewService(p ServiceParams) (Service, error) {
	if p.Conversations == nil {
		return nil, errors.New("conversation service is required")
	}
	if p.Intent == nil {
		return nil, errors.New("intent resolver is required")
	}
	if p.Core == nil {
		return nil, errors.New("core api client is required")
	}
	if p.Routes == nil {
		return nil, errors.New("transfer route store is required")
	}
	if p.Queue == nil {
		return nil, errors.New("queue store is required")
	}
	if p.Config == nil {
		return nil, errors.New("config is required")
	}
	if p.Logger == nil {
		p.Logger = logger.NewNop()
	}

	return &service{
		conversations: p.Conversations,
		intent:        p.Intent,
		core:          p.Core,
		routes:        p.Routes,
		queue:         p.Queue,
		config:        p.Config,
		log:           p.Logger,
		now:           func() time.Time { return time.Now().UTC() },
	}, nil
}

// Handle runs one inbound message end to end: load state, classify, advance
// the state machine, persist, then queue the reply. Persisting before sending
// means a Graph API outage retries the reply, not the transfer.
func (s *service) Handle(ctx context.Context, in queue.InboundMessage) error {
	conv, err := s.conversations.Load(ctx, in.WaID)
	if err != nil {
		return fmt.Errorf("load conversation: %w", err)
	}

	classification := s.classify(ctx, conv.Step, in)
	applyEntities(conv, classification, in.Text)

	reply, err := s.advance(ctx, conv, classification, in)
	if err != nil {
		return err
	}

	saved, err := s.conversations.Save(ctx, conv)
	if err != nil {
		return fmt.Errorf("save conversation: %w", err)
	}
	s.log.Debugw("conversation advanced",
		"wa_id", saved.WaID,
		"step", saved.Step,
		"intent", string(classification.Intent),
		"version", saved.Version,
	)

	if reply == nil {
		return nil
	}
	return s.enqueue(ctx, in.WaID, *reply)
}

func (s *service) classify(ctx context.Context, step string, in queue.InboundMessage) *intent.Classification {
	if id := strings.TrimSpace(in.InteractiveID); id != "" {
		if classification := resolveButton(id); classification != nil {
			return classification
		}
	}

	classification, err := s.intent.Classify(ctx, intent.Request{
		Text:    in.Text,
		Step:    step,
		Allowed: allowedIntents(step),
	})
	if err != nil {
		s.log.Errorw("intent classification failed", "wa_id", in.WaID, "error", err)
		return &intent.Classification{
			Intent:             intent.IntentUnknown,
			Language:           "en",
			NeedsClarification: true,
		}
	}
	if classification == nil {
		return &intent.Classification{
			Intent:             intent.IntentUnknown,
			Language:           "en",
			NeedsClarification: true,
		}
	}
	return classification
}

// resolveButton turns a deterministic tap into a classification. This path
// never calls the model and never depends on its confidence.
func resolveButton(id string) *intent.Classification {
	id = strings.TrimSpace(id)
	base := &intent.Classification{Confidence: 1, Language: "en"}
	with := func(value intent.Intent) *intent.Classification {
		base.Intent = value
		return base
	}
	provide := func(key, value string) *intent.Classification {
		base.Intent = intent.IntentProvideInfo
		if key == "direction" {
			base.Entities.Direction = &value
		} else {
			base.Entities.PayoutMethod = &value
		}
		return base
	}

	switch {
	case id == btnMenuSend:
		return with(intent.IntentStartTransfer)
	case id == btnMenuRate:
		return with(intent.IntentCheckRate)
	case id == btnMenuStatus:
		return with(intent.IntentTransferStatus)
	case id == btnConfirm:
		return with(intent.IntentAffirm)
	case id == btnCancel:
		return with(intent.IntentCancel)
	case strings.HasPrefix(id, "dir:"):
		direction := strings.ToUpper(strings.TrimPrefix(id, "dir:"))
		if direction != intent.DirectionGHToCI && direction != intent.DirectionCIToGH {
			return nil
		}
		return provide("direction", direction)
	case strings.HasPrefix(id, btnPayoutPrefix):
		payout := strings.ToUpper(strings.TrimPrefix(id, btnPayoutPrefix))
		if normalizePayout(&payout) == "" {
			return nil
		}
		return provide("payout", payout)
	default:
		return nil
	}
}

// applyEntities copies only explicitly stated facts into slots. Nothing here is
// financial truth: the amount is re-parsed and validated by the core API.
func applyEntities(conv *conversation.Conversation, classification *intent.Classification, text string) {
	entities := classification.Entities

	if direction := strings.ToUpper(strings.TrimSpace(entities.DirectionValue())); direction == intent.DirectionGHToCI || direction == intent.DirectionCIToGH {
		conv.SetString(slotDirection, direction)
	}
	if value, ok := entities.AmountDecimal(); ok {
		conv.SetString(slotAmount, value.String())
	}
	if payout := normalizePayout(entities.PayoutMethod); payout != "" {
		conv.SetString(slotPayoutMethod, payout)
	}
	if name := strings.TrimSpace(valueOrEmpty(entities.BeneficiaryName)); name != "" {
		conv.SetString(slotBeneficiaryName, name)
	}
	if phone := strings.TrimSpace(valueOrEmpty(entities.BeneficiaryPhone)); phone != "" {
		conv.SetString(slotBeneficiaryPhone, phone)
	}

	reference := strings.TrimSpace(valueOrEmpty(entities.TransferReference))
	if reference == "" && (classification.Intent == intent.IntentTransferStatus || conv.Step == StepAwaitingReference) {
		reference = findReference(text)
	}
	if reference != "" {
		conv.SetString(slotTransferRef, strings.ToUpper(reference))
	}
}

var referencePattern = regexp.MustCompile(`\b[A-Z]{2,8}-[A-Z0-9]{3,}\b`)

// findReference is a deterministic fallback for the common "status KPT-123"
// message when the model does not extract the reference itself.
func findReference(text string) string {
	return referencePattern.FindString(strings.ToUpper(text))
}

func normalizePayout(value *string) string {
	if value == nil {
		return ""
	}
	candidate := strings.ToUpper(strings.TrimSpace(*value))
	for _, method := range intent.AllPayoutMethods() {
		if candidate == method {
			return method
		}
	}
	return ""
}

func valueOrEmpty(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func (s *service) advance(ctx context.Context, conv *conversation.Conversation, c *intent.Classification, in queue.InboundMessage) (*queue.OutboundMessage, error) {
	lang := c.Language

	switch c.Intent {
	case intent.IntentCancel:
		conv.Step = StepIdle
		conv.ClearSlots()
		reply := msgCancel(lang)
		return &reply, nil
	case intent.IntentHumanHandoff:
		conv.Step = StepIdle
		conv.ClearSlots()
		reply := msgHandoff(lang)
		return &reply, nil
	case intent.IntentGreeting:
		if conv.Step == StepIdle || isTerminal(conv.Step) {
			conv.Step = StepAwaitingDirection
			conv.ClearSlots()
			reply := msgGreeting(lang)
			return &reply, nil
		}
	}

	switch conv.Step {
	case StepAwaitingDirection:
		return s.stepDirection(ctx, conv, c, in)
	case StepAwaitingAmount:
		return s.stepAmount(ctx, conv, c, in)
	case StepAwaitingPayout:
		return s.stepPayout(ctx, conv, c, in)
	case StepAwaitingBeneficiary:
		return s.stepBeneficiary(ctx, conv, c, in)
	case StepOfferShown, StepAwaitingConfirmation:
		return s.stepConfirmation(ctx, conv, c, in)
	case StepAwaitingPayment:
		return s.stepPayment(ctx, conv, c, in)
	case StepAwaitingReference:
		return s.stepReference(ctx, conv, c, in)
	case StepProcessing, StepCompleted, StepFailed, StepRefunded:
		return s.stepPostTransfer(ctx, conv, c, in)
	default:
		return s.stepIdle(ctx, conv, c, in)
	}
}

func (s *service) stepIdle(ctx context.Context, conv *conversation.Conversation, c *intent.Classification, in queue.InboundMessage) (*queue.OutboundMessage, error) {
	lang := c.Language

	switch c.Intent {
	case intent.IntentCheckRate:
		return s.rateReply(ctx, conv, lang)
	case intent.IntentGetQuote, intent.IntentStartTransfer:
		return s.startMoneyFlow(ctx, conv, c, in)
	case intent.IntentTransferStatus:
		return s.statusReply(ctx, conv, lang)
	case intent.IntentOutOfScope:
		reply := msgOutOfScope(lang)
		return &reply, nil
	default:
		reply := msgClarify(lang)
		return &reply, nil
	}
}

func (s *service) stepDirection(ctx context.Context, conv *conversation.Conversation, c *intent.Classification, in queue.InboundMessage) (*queue.OutboundMessage, error) {
	lang := c.Language
	if c.Intent == intent.IntentCheckRate {
		return s.rateReply(ctx, conv, lang)
	}
	if conv.GetString(slotDirection) == "" {
		reply := msgAskDirection(lang)
		return &reply, nil
	}
	return s.startMoneyFlow(ctx, conv, c, in)
}

func (s *service) stepAmount(ctx context.Context, conv *conversation.Conversation, c *intent.Classification, in queue.InboundMessage) (*queue.OutboundMessage, error) {
	lang := c.Language
	if conv.GetString(slotAmount) == "" {
		reply := msgAskAmount(lang, conv.GetString(slotDirection))
		return &reply, nil
	}
	return s.startMoneyFlow(ctx, conv, c, in)
}

func (s *service) stepPayout(ctx context.Context, conv *conversation.Conversation, c *intent.Classification, in queue.InboundMessage) (*queue.OutboundMessage, error) {
	lang := c.Language
	if conv.GetString(slotPayoutMethod) == "" {
		reply := msgAskPayout(lang)
		return &reply, nil
	}
	return s.startMoneyFlow(ctx, conv, c, in)
}

func (s *service) stepBeneficiary(ctx context.Context, conv *conversation.Conversation, c *intent.Classification, in queue.InboundMessage) (*queue.OutboundMessage, error) {
	lang := c.Language
	missingName := conv.GetString(slotBeneficiaryName) == ""
	missingPhone := conv.GetString(slotBeneficiaryPhone) == ""
	if missingName || missingPhone {
		reply := msgAskBeneficiary(lang, missingName, missingPhone)
		return &reply, nil
	}
	return s.startMoneyFlow(ctx, conv, c, in)
}

func (s *service) stepConfirmation(ctx context.Context, conv *conversation.Conversation, c *intent.Classification, in queue.InboundMessage) (*queue.OutboundMessage, error) {
	lang := c.Language
	switch c.Intent {
	case intent.IntentAffirm:
		return s.createTransfer(ctx, conv, lang, in)
	case intent.IntentDeny:
		conv.Step = StepIdle
		conv.ClearSlots()
		reply := msgCancel(lang)
		return &reply, nil
	default:
		reply := msgConfirmAgain(lang)
		return &reply, nil
	}
}

func (s *service) stepPayment(ctx context.Context, conv *conversation.Conversation, c *intent.Classification, in queue.InboundMessage) (*queue.OutboundMessage, error) {
	lang := c.Language
	if c.Intent == intent.IntentTransferStatus || c.Intent == intent.IntentAffirm {
		return s.statusReply(ctx, conv, lang)
	}
	reply := msgWaitingPayment(lang)
	return &reply, nil
}

func (s *service) stepReference(ctx context.Context, conv *conversation.Conversation, c *intent.Classification, in queue.InboundMessage) (*queue.OutboundMessage, error) {
	lang := c.Language
	if conv.GetString(slotTransferRef) == "" {
		reply := msgAskReference(lang)
		return &reply, nil
	}
	return s.statusReply(ctx, conv, lang)
}

func (s *service) stepPostTransfer(ctx context.Context, conv *conversation.Conversation, c *intent.Classification, in queue.InboundMessage) (*queue.OutboundMessage, error) {
	lang := c.Language
	switch c.Intent {
	case intent.IntentTransferStatus:
		return s.statusReply(ctx, conv, lang)
	case intent.IntentCheckRate:
		return s.rateReply(ctx, conv, lang)
	case intent.IntentGetQuote, intent.IntentStartTransfer:
		conv.ClearSlots()
		conv.Step = StepIdle
		return s.startMoneyFlow(ctx, conv, c, in)
	default:
		if conv.GetString(slotTransferRef) != "" {
			return s.statusReply(ctx, conv, lang)
		}
		reply := msgGreeting(lang)
		return &reply, nil
	}
}

// startMoneyFlow walks the deterministic slot-filling path. Each step asks for
// exactly one missing fact, so a partial answer never loses earlier input.
func (s *service) startMoneyFlow(ctx context.Context, conv *conversation.Conversation, c *intent.Classification, in queue.InboundMessage) (*queue.OutboundMessage, error) {
	lang := c.Language
	direction := conv.GetString(slotDirection)

	if direction == "" {
		conv.Step = StepAwaitingDirection
		reply := msgAskDirection(lang)
		return &reply, nil
	}
	if conv.GetString(slotAmount) == "" {
		conv.Step = StepAwaitingAmount
		reply := msgAskAmount(lang, direction)
		return &reply, nil
	}
	if conv.GetString(slotPayoutMethod) == "" {
		conv.Step = StepAwaitingPayout
		reply := msgAskPayout(lang)
		return &reply, nil
	}
	missingName := conv.GetString(slotBeneficiaryName) == ""
	missingPhone := conv.GetString(slotBeneficiaryPhone) == ""
	if missingName || missingPhone {
		conv.Step = StepAwaitingBeneficiary
		reply := msgAskBeneficiary(lang, missingName, missingPhone)
		return &reply, nil
	}
	return s.createOffer(ctx, conv, lang, in)
}

func (s *service) createOffer(ctx context.Context, conv *conversation.Conversation, lang string, in queue.InboundMessage) (*queue.OutboundMessage, error) {
	direction := conv.GetString(slotDirection)
	value, err := decimal.NewFromString(conv.GetString(slotAmount))
	if err != nil || !value.IsPositive() {
		conv.Step = StepAwaitingAmount
		reply := msgAmountInvalid(lang)
		return &reply, nil
	}

	payout := conv.GetString(slotPayoutMethod)
	offer, err := s.core.CreateOffer(ctx, coreapi.CreateOfferInput{
		SourceCurrency:      sourceCurrency(direction),
		DestinationCurrency: destinationCurrency(direction),
		Amount:              value,
		PayoutMethod:        &payout,
	}, in.MessageID+":offer")
	if err != nil {
		return s.offerErrorReply(conv, lang, err)
	}

	conv.SetString(slotOfferID, offer.ID)
	conv.Step = StepAwaitingConfirmation
	reply := msgOffer(lang, offer)
	return &reply, nil
}

func (s *service) offerErrorReply(conv *conversation.Conversation, lang string, err error) (*queue.OutboundMessage, error) {
	s.log.Errorw("core api offer failed", "step", conv.Step, "error", err)

	switch {
	case coreapi.IsCode(err, coreapi.CodeAmountOutOfRange):
		conv.Step = StepAwaitingAmount
		reply := msgAmountInvalid(lang)
		return &reply, nil
	case coreapi.IsCode(err, coreapi.CodeOfferExpired):
		conv.Step = StepAwaitingAmount
		reply := msgStaleOffer(lang)
		return &reply, nil
	case coreapi.IsCode(err, coreapi.CodeInsufficientLiquidity):
		reply := msgLiquidity(lang)
		return &reply, nil
	default:
		reply := msgUnavailable(lang)
		return &reply, nil
	}
}

func (s *service) createTransfer(ctx context.Context, conv *conversation.Conversation, lang string, in queue.InboundMessage) (*queue.OutboundMessage, error) {
	offerID := conv.GetString(slotOfferID)
	if offerID == "" {
		conv.Step = StepIdle
		conv.ClearSlots()
		return s.startMoneyFlow(ctx, conv, &intent.Classification{Language: lang}, in)
	}

	payout := conv.GetString(slotPayoutMethod)
	beneficiary := &coreapi.Beneficiary{
		Name:         conv.GetString(slotBeneficiaryName),
		Phone:        conv.GetString(slotBeneficiaryPhone),
		PayoutMethod: payout,
	}

	transfer, err := s.core.CreateTransfer(ctx, coreapi.CreateTransferInput{
		OfferID:         offerID,
		ClientReference: in.MessageID,
		Beneficiary:     beneficiary,
	}, in.MessageID+":transfer")
	if err != nil {
		s.log.Errorw("core api transfer failed", "wa_id", conv.WaID, "error", err)
		if coreapi.IsCode(err, coreapi.CodeOfferExpired) {
			conv.Step = StepAwaitingAmount
			conv.Slots = map[string]any{
				slotDirection:    conv.GetString(slotDirection),
				slotAmount:       conv.GetString(slotAmount),
				slotPayoutMethod: payout,
			}
			reply := msgStaleOffer(lang)
			return &reply, nil
		}
		reply := msgUnavailable(lang)
		return &reply, nil
	}

	if err := s.routes.Remember(ctx, transferroute.Route{
		TransferRef:     transfer.Reference,
		WaID:            conv.WaID,
		OfferID:         offerID,
		ClientReference: in.MessageID,
	}); err != nil {
		// Retrying is safe: the next CreateTransfer with the same
		// Idempotency-Key returns this same transfer.
		return nil, fmt.Errorf("remember transfer route: %w", err)
	}

	conv.SetString(slotTransferRef, transfer.Reference)
	conv.Step = stepForStatus(transfer.Status)

	if transfer.Status == coreapi.TransferAwaitingPayment {
		reply := msgPayment(lang, transfer)
		return &reply, nil
	}
	reply := msgStatus(lang, transfer)
	return &reply, nil
}

func (s *service) statusReply(ctx context.Context, conv *conversation.Conversation, lang string) (*queue.OutboundMessage, error) {
	reference := conv.GetString(slotTransferRef)
	if reference == "" {
		conv.Step = StepAwaitingReference
		reply := msgAskReference(lang)
		return &reply, nil
	}

	transfer, err := s.core.GetTransfer(ctx, reference)
	if err != nil {
		if coreapi.IsCode(err, coreapi.CodeTransferNotFound) {
			reply := msgReferenceUnknown(lang)
			return &reply, nil
		}
		s.log.Errorw("core api transfer status failed", "reference", reference, "error", err)
		reply := msgUnavailable(lang)
		return &reply, nil
	}

	conv.Step = stepForStatus(transfer.Status)
	reply := msgStatus(lang, transfer)
	return &reply, nil
}

func (s *service) rateReply(ctx context.Context, conv *conversation.Conversation, lang string) (*queue.OutboundMessage, error) {
	direction := conv.GetString(slotDirection)
	if direction == "" {
		direction = intent.DirectionGHToCI
	}

	rate, err := s.core.Rate(ctx, sourceCurrency(direction), destinationCurrency(direction))
	if err != nil {
		s.log.Errorw("core api rate failed", "direction", direction, "error", err)
		reply := msgUnavailable(lang)
		return &reply, nil
	}

	reply := msgRate(lang, rate, direction)
	return &reply, nil
}

func (s *service) enqueue(ctx context.Context, waID string, message queue.OutboundMessage) error {
	message.WaID = waID
	if err := s.queue.Enqueue(ctx, queue.KindOutboundMessage, message, time.Time{}); err != nil {
		return fmt.Errorf("enqueue reply: %w", err)
	}
	return nil
}
