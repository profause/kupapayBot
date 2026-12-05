package chat

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/profause/kupapaybot/internal/conversation"
	"github.com/profause/kupapaybot/internal/coreapi"
	"github.com/profause/kupapaybot/internal/intent"
	"github.com/profause/kupapaybot/internal/queue"
	"github.com/profause/kupapaybot/pkg/logger"
	"github.com/shopspring/decimal"
	"go.uber.org/fx"
)

type Service interface {
	Handle(ctx context.Context, in queue.InboundMessage) error
}

type Enqueuer interface {
	Enqueue(ctx context.Context, kind queue.Kind, payload any, runAt time.Time) error
}

var _ Service = (*service)(nil)

type service struct {
	conversations conversation.Service
	intent        intent.Resolver
	core          coreapi.Client
	queue         Enqueuer
	log           *logger.Logger
}

type ServiceParams struct {
	fx.In

	Conversations conversation.Service
	Intent        intent.Resolver
	Core          coreapi.Client
	Queue         Enqueuer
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
	if p.Queue == nil {
		return nil, errors.New("queue store is required")
	}
	if p.Logger == nil {
		p.Logger = logger.NewNop()
	}

	return &service{
		conversations: p.Conversations,
		intent:        p.Intent,
		core:          p.Core,
		queue:         p.Queue,
		log:           p.Logger,
	}, nil
}

func (s *service) Handle(ctx context.Context, in queue.InboundMessage) error {
	conv, err := s.conversations.Load(ctx, in.WaID)
	if err != nil {
		return fmt.Errorf("load conversation: %w", err)
	}

	classification := s.classify(ctx, conv, in)
	applyEntities(conv, classification)

	reply := s.advance(ctx, conv, classification, in)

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

func (s *service) classify(ctx context.Context, conv *conversation.Conversation, in queue.InboundMessage) *intent.Classification {
	step := conv.Step
	if id := strings.TrimSpace(in.InteractiveID); id != "" {
		if classification := resolveButton(id); classification != nil {
			return inheritLanguage(classification, conv.GetString(slotLanguage))
		}
	}
	if classification := resolveNumberChoice(step, in.Text); classification != nil {
		return inheritLanguage(classification, conv.GetString(slotLanguage))
	}
	if step == StepAwaitingQuoteAmount {
		if classification := resolveAmountText(in.Text); classification != nil {
			return inheritLanguage(classification, conv.GetString(slotLanguage))
		}
	}

	classification, err := s.intent.Classify(ctx, intent.Request{
		Text:    in.Text,
		Step:    conv.Step,
		Allowed: allowedIntents(conv.Step),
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

func inheritLanguage(classification *intent.Classification, language string) *intent.Classification {
	if language == "en" || language == "fr" {
		classification.Language = language
	}
	return classification
}

func resolveNumberChoice(step, text string) *intent.Classification {
	base := &intent.Classification{Confidence: 1, Language: "en"}
	switch step {
	case StepIdle:
		switch strings.TrimSpace(text) {
		case "1":
			base.Intent = intent.IntentCheckRate
			return base
		case "2":
			base.Intent = intent.IntentGetQuote
			return base
		case "3":
			base.Intent = intent.IntentHumanHandoff
			return base
		}
	case StepAwaitingDirection, StepAwaitingQuoteDirection:
		switch strings.TrimSpace(text) {
		case "1":
			return directionChoice(base, intent.DirectionGHToCI)
		case "2":
			return directionChoice(base, intent.DirectionCIToGH)
		}
	}
	return nil
}

func resolveAmountText(text string) *intent.Classification {
	amountText := strings.TrimSpace(text)
	upper := strings.ToUpper(amountText)
	for _, currency := range []string{"GHS", "XOF"} {
		if strings.HasPrefix(upper, currency) {
			amountText = strings.TrimSpace(amountText[len(currency):])
			upper = strings.ToUpper(amountText)
		}
		if strings.HasSuffix(upper, currency) {
			amountText = strings.TrimSpace(amountText[:len(amountText)-len(currency)])
			upper = strings.ToUpper(amountText)
		}
	}
	amount, err := decimal.NewFromString(amountText)
	if err != nil {
		return nil
	}
	value := amount.String()
	return &intent.Classification{
		Intent:     intent.IntentProvideInfo,
		Confidence: 1,
		Language:   "en",
		Entities:   intent.Entities{Amount: &value},
	}
}

func directionChoice(classification *intent.Classification, direction string) *intent.Classification {
	classification.Intent = intent.IntentProvideInfo
	classification.Entities.Direction = &direction
	return classification
}

func resolveButton(id string) *intent.Classification {
	base := &intent.Classification{Confidence: 1, Language: "en"}
	switch strings.TrimSpace(id) {
	case btnMenuRate:
		base.Intent = intent.IntentCheckRate
		return base
	case btnMenuQuote:
		base.Intent = intent.IntentGetQuote
		return base
	case btnMenuSupport:
		base.Intent = intent.IntentHumanHandoff
		return base
	}

	if !strings.HasPrefix(id, "dir:") {
		return nil
	}
	direction := strings.ToUpper(strings.TrimPrefix(id, "dir:"))
	if direction != intent.DirectionGHToCI && direction != intent.DirectionCIToGH {
		return nil
	}
	base.Intent = intent.IntentProvideInfo
	base.Entities.Direction = &direction
	return base
}

func applyEntities(conv *conversation.Conversation, classification *intent.Classification) {
	if classification.Language == "en" || classification.Language == "fr" {
		conv.SetString(slotLanguage, classification.Language)
	}
	direction := strings.ToUpper(strings.TrimSpace(classification.Entities.DirectionValue()))
	if direction == intent.DirectionGHToCI || direction == intent.DirectionCIToGH {
		conv.SetString(slotDirection, direction)
	}
	if amount := strings.TrimSpace(classification.Entities.AmountValue()); amount != "" {
		conv.SetString(slotAmount, amount)
	}
}

func (s *service) advance(
	ctx context.Context,
	conv *conversation.Conversation,
	classification *intent.Classification,
	in queue.InboundMessage,
) *queue.OutboundMessage {
	lang := classification.Language
	switch classification.Intent {
	case intent.IntentCancel:
		conv.Step = StepIdle
		conv.ClearSlots()
		reply := msgCancel(lang)
		return &reply
	case intent.IntentHumanHandoff:
		conv.Step = StepIdle
		conv.ClearSlots()
		reply := msgHandoff(lang)
		return &reply
	case intent.IntentGreeting:
		conv.Step = StepIdle
		conv.ClearSlots()
		reply := msgGreeting(lang)
		return &reply
	case intent.IntentCheckRate:
		return s.rateReply(ctx, conv, lang)
	case intent.IntentGetQuote:
		return s.quoteReply(ctx, conv, lang, &in)
	case intent.IntentProvideInfo:
		if conv.Step == StepAwaitingDirection {
			return s.rateReply(ctx, conv, lang)
		}
		if conv.Step == StepAwaitingQuoteDirection || conv.Step == StepAwaitingQuoteAmount {
			return s.quoteReply(ctx, conv, lang, &in)
		}
	case intent.IntentOutOfScope:
		conv.Step = StepIdle
		conv.ClearSlots()
		reply := msgOutOfScope(lang)
		return &reply
	}

	conv.Step = StepIdle
	conv.ClearSlots()
	reply := msgClarify(lang)
	return &reply
}

func (s *service) rateReply(
	ctx context.Context,
	conv *conversation.Conversation,
	lang string,
) *queue.OutboundMessage {
	direction := conv.GetString(slotDirection)
	if direction == "" {
		conv.Step = StepAwaitingDirection
		reply := msgAskRateDirection(lang)
		return &reply
	}

	rate, err := s.core.Rate(ctx, sourceCurrency(direction), destinationCurrency(direction))
	if err != nil {
		s.log.Errorw("core api rate failed", "direction", direction, "error", err)
		reply := msgUnavailable(lang)
		return &reply
	}

	conv.Step = StepIdle
	conv.ClearSlots()
	reply := msgRate(lang, rate, direction)
	return &reply
}

func (s *service) quoteReply(
	ctx context.Context,
	conv *conversation.Conversation,
	lang string,
	in *queue.InboundMessage,
) *queue.OutboundMessage {
	direction := conv.GetString(slotDirection)
	if direction != intent.DirectionGHToCI && direction != intent.DirectionCIToGH {
		conv.SetString(slotDirection, "")
		conv.Step = StepAwaitingQuoteDirection
		reply := msgAskQuoteDirection(lang)
		return &reply
	}

	amount, err := decimal.NewFromString(strings.TrimSpace(conv.GetString(slotAmount)))
	if err != nil || !amount.IsPositive() {
		conv.Step = StepAwaitingQuoteAmount
		reply := msgAskQuoteAmount(lang, direction)
		return &reply
	}

	identifier := strings.TrimSpace(conv.WaID)
	if in != nil {
		identifier = strings.TrimSpace(in.WaID)
	}
	if identifier == "" {
		conv.Step = StepAwaitingQuoteAmount
		reply := msgQuoteUnavailable(lang)
		return &reply
	}

	idempotencyKey := uuid.NewString()
	if in != nil && strings.TrimSpace(in.MessageID) != "" {
		idempotencyKey = "chat-quote:" + strings.TrimSpace(in.MessageID)
	}
	quote, err := s.core.CreateQuote(ctx, coreapi.CreateQuoteInput{
		Amount:              amount,
		SourceCurrency:      sourceCurrency(direction),
		DestinationCurrency: destinationCurrency(direction),
		Identifier:          identifier,
	}, idempotencyKey)
	if err != nil {
		s.log.Errorw("core api quote creation failed", "direction", direction, "error", err)
		conv.Step = StepAwaitingQuoteAmount
		reply := msgQuoteUnavailable(lang)
		return &reply
	}
	if quote == nil || !quote.Amount.IsPositive() || strings.TrimSpace(quote.Identifier) == "" {
		s.log.Errorw("core api quote creation returned an invalid result", "direction", direction)
		conv.Step = StepAwaitingQuoteAmount
		reply := msgQuoteUnavailable(lang)
		return &reply
	}

	conv.Step = StepIdle
	conv.ClearSlots()
	reply := msgQuote(lang, quote, direction)
	return &reply
}

func (s *service) enqueue(ctx context.Context, waID string, message queue.OutboundMessage) error {
	message.WaID = waID
	if err := s.queue.Enqueue(ctx, queue.KindOutboundMessage, message, time.Time{}); err != nil {
		return fmt.Errorf("enqueue reply: %w", err)
	}
	return nil
}
