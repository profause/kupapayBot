package chat_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/profause/kupapaybot/internal/chat"
	"github.com/profause/kupapaybot/internal/conversation"
	"github.com/profause/kupapaybot/internal/coreapi"
	"github.com/profause/kupapaybot/internal/intent"
	"github.com/profause/kupapaybot/internal/queue"
	"github.com/profause/kupapaybot/pkg/logger"
	"github.com/shopspring/decimal"
)

type conversationStub struct {
	conv *conversation.Conversation
}

func (s *conversationStub) Load(_ context.Context, waID string) (*conversation.Conversation, error) {
	if s.conv == nil {
		s.conv = &conversation.Conversation{WaID: waID, Step: chat.StepIdle, Slots: map[string]any{}}
	}
	return s.conv, nil
}

func (s *conversationStub) Save(_ context.Context, conv *conversation.Conversation) (*conversation.Conversation, error) {
	s.conv = conv
	return conv, nil
}

func (s *conversationStub) Reset(_ context.Context, conv *conversation.Conversation) (*conversation.Conversation, error) {
	conv.Step = chat.StepIdle
	conv.Slots = map[string]any{}
	return conv, nil
}

func (s *conversationStub) Forget(context.Context, string) error { return nil }

type intentStub struct {
	classification *intent.Classification
	err            error
}

func (s *intentStub) Classify(context.Context, intent.Request) (*intent.Classification, error) {
	return s.classification, s.err
}

type coreStub struct {
	rate               *coreapi.Rate
	rateErr            error
	rateCalls          int
	quote              *coreapi.Quote
	quoteErr           error
	quoteCalls         int
	lastQuoteInput     coreapi.CreateQuoteInput
	lastIdempotencyKey string
}

func (s *coreStub) Rate(context.Context, string, string) (*coreapi.Rate, error) {
	s.rateCalls++
	return s.rate, s.rateErr
}

func (s *coreStub) CreateQuote(_ context.Context, input coreapi.CreateQuoteInput, idempotencyKey string) (*coreapi.Quote, error) {
	s.quoteCalls++
	s.lastQuoteInput = input
	s.lastIdempotencyKey = idempotencyKey
	if s.quoteErr != nil {
		return nil, s.quoteErr
	}
	if s.quote == nil {
		return nil, errors.New("unexpected CreateQuote call")
	}
	return s.quote, nil
}

func (*coreStub) CreateTransfer(context.Context, coreapi.CreateTransferInput, string) (*coreapi.Transfer, error) {
	return nil, errors.New("unexpected CreateTransfer call")
}

func (*coreStub) ListTransfers(context.Context) ([]coreapi.Transfer, error) {
	return nil, errors.New("unexpected ListTransfers call")
}

func (*coreStub) ListPaymentMethods(context.Context) ([]coreapi.PaymentMethod, error) {
	return nil, errors.New("unexpected ListPaymentMethods call")
}

func (*coreStub) GetPaymentInstructions(context.Context, coreapi.PaymentInstructionsInput) (*coreapi.PaymentInstructions, error) {
	return nil, errors.New("unexpected GetPaymentInstructions call")
}

type queueStub struct {
	messages []queue.OutboundMessage
}

func (s *queueStub) Enqueue(_ context.Context, kind queue.Kind, payload any, _ time.Time) error {
	if kind != queue.KindOutboundMessage {
		return errors.New("unexpected job kind")
	}
	message, ok := payload.(queue.OutboundMessage)
	if !ok {
		return errors.New("unexpected payload type")
	}
	s.messages = append(s.messages, message)
	return nil
}

func newService(
	t *testing.T,
	conv *conversation.Conversation,
	classification *intent.Classification,
	core *coreStub,
	out *queueStub,
) chat.Service {
	t.Helper()

	svc, err := chat.NewService(chat.ServiceParams{
		Conversations: &conversationStub{conv: conv},
		Intent:        &intentStub{classification: classification},
		Core:          core,
		Queue:         out,
		Logger:        logger.NewNop(),
	})
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}
	return svc
}

func decimalPtr(value string) *decimal.Decimal {
	parsed := decimal.RequireFromString(value)
	return &parsed
}

func TestGreetingOffersOnlyAvailableActions(t *testing.T) {
	conv := &conversation.Conversation{WaID: "233500000001", Step: conversation.StepIdle, Slots: map[string]any{}}
	out := &queueStub{}
	svc := newService(t, conv, &intent.Classification{
		Intent:     intent.IntentGreeting,
		Language:   "en",
		Confidence: 0.99,
	}, &coreStub{}, out)

	if err := svc.Handle(context.Background(), queue.InboundMessage{MessageID: "wamid.1", WaID: conv.WaID, Text: "hi"}); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if conv.Step != chat.StepIdle {
		t.Fatalf("step = %q, want %q", conv.Step, chat.StepIdle)
	}
	if len(out.messages) != 1 || !strings.Contains(out.messages[0].Body, "exchange rates") ||
		!strings.Contains(out.messages[0].Body, "Get a quote") {
		t.Fatalf("unexpected replies: %#v", out.messages)
	}
	if len(out.messages[0].Buttons) != 3 ||
		out.messages[0].Buttons[0].ID != "menu:rate" ||
		out.messages[0].Buttons[1].ID != "menu:quote" ||
		out.messages[0].Buttons[2].ID != "menu:support" {
		t.Fatalf("unsupported actions shown in greeting: %#v", out.messages[0].Buttons)
	}
}

func TestQuoteFlowCollectsDirectionAndAmountThenCreatesQuote(t *testing.T) {
	conv := &conversation.Conversation{WaID: "233500000007", Step: chat.StepIdle, Slots: map[string]any{}}
	out := &queueStub{}
	quote := &coreapi.Quote{
		ID:           "quote-7",
		Identifier:   conv.WaID,
		Amount:       decimal.RequireFromString("3000"),
		Direction:    "GHS_TO_XOF",
		ExchangeRate: decimalPtr("52.35"),
		Fee:          decimalPtr("15"),
		ExpiresAt:    "2026-12-05T02:00:00Z",
	}
	core := &coreStub{quote: quote}
	svc := newService(t, conv, &intent.Classification{
		Intent:     intent.IntentGetQuote,
		Language:   "en",
		Confidence: 0.99,
	}, core, out)

	if err := svc.Handle(context.Background(), queue.InboundMessage{MessageID: "wamid.quote.start", WaID: conv.WaID, Text: "quote"}); err != nil {
		t.Fatalf("Handle(quote request) error = %v", err)
	}
	if conv.Step != chat.StepAwaitingQuoteDirection || core.quoteCalls != 0 ||
		len(out.messages) != 1 || !strings.Contains(out.messages[0].Body, "Which direction") {
		t.Fatalf("expected direction prompt without API call: step=%q calls=%d replies=%#v", conv.Step, core.quoteCalls, out.messages)
	}

	if err := svc.Handle(context.Background(), queue.InboundMessage{MessageID: "wamid.quote.direction", WaID: conv.WaID, Text: "1"}); err != nil {
		t.Fatalf("Handle(direction choice) error = %v", err)
	}
	if conv.Step != chat.StepAwaitingQuoteAmount || core.quoteCalls != 0 ||
		len(out.messages) != 2 || !strings.Contains(out.messages[1].Body, "How much") {
		t.Fatalf("expected amount prompt without API call: step=%q calls=%d replies=%#v", conv.Step, core.quoteCalls, out.messages)
	}

	if err := svc.Handle(context.Background(), queue.InboundMessage{
		MessageID: "wamid.quote.amount",
		WaID:      conv.WaID,
		Text:      "3000 GHS",
	}); err != nil {
		t.Fatalf("Handle(amount) error = %v", err)
	}
	if core.quoteCalls != 1 || core.lastQuoteInput.Amount.String() != "3000" ||
		core.lastQuoteInput.SourceCurrency != "GHS" || core.lastQuoteInput.DestinationCurrency != "XOF" ||
		core.lastQuoteInput.Identifier != conv.WaID || core.lastIdempotencyKey != "chat-quote:wamid.quote.amount" {
		t.Fatalf("Core API quote input = %#v calls=%d key=%q", core.lastQuoteInput, core.quoteCalls, core.lastIdempotencyKey)
	}
	if conv.Step != chat.StepIdle || len(conv.Slots) != 0 {
		t.Fatalf("conversation not cleared after quote: step=%q slots=%#v", conv.Step, conv.Slots)
	}
	if len(out.messages) != 3 ||
		!strings.Contains(out.messages[2].Body, "KupaPay quote") ||
		!strings.Contains(out.messages[2].Body, "3000 GHS") ||
		!strings.Contains(out.messages[2].Body, "currency not specified") ||
		!strings.Contains(out.messages[2].Body, "Would you like help with anything else?") {
		t.Fatalf("unexpected quote reply: %#v", out.messages)
	}
}

func TestQuoteFailureDoesNotReportSuccess(t *testing.T) {
	direction := intent.DirectionGHToCI
	amount := "3000"
	conv := &conversation.Conversation{WaID: "233500000008", Step: chat.StepIdle, Slots: map[string]any{}}
	out := &queueStub{}
	core := &coreStub{quoteErr: errors.New("upstream unavailable")}
	svc := newService(t, conv, &intent.Classification{
		Intent:     intent.IntentGetQuote,
		Language:   "en",
		Confidence: 0.99,
		Entities: intent.Entities{
			Direction: &direction,
			Amount:    &amount,
		},
	}, core, out)

	if err := svc.Handle(context.Background(), queue.InboundMessage{MessageID: "wamid.quote.fail", WaID: conv.WaID, Text: "quote 3000 GHS to XOF"}); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if len(out.messages) != 1 ||
		!strings.Contains(out.messages[0].Body, "couldn't get a quote") ||
		strings.Contains(out.messages[0].Body, "KupaPay quote") {
		t.Fatalf("unexpected reply after quote failure: %#v", out.messages)
	}
	if conv.Step != chat.StepAwaitingQuoteAmount || core.quoteCalls != 1 {
		t.Fatalf("step=%q quote calls=%d, want retryable quote state after one call", conv.Step, core.quoteCalls)
	}
}

func TestRateWithoutDirectionAsksForDirection(t *testing.T) {
	conv := &conversation.Conversation{WaID: "233500000002", Step: chat.StepIdle, Slots: map[string]any{}}
	out := &queueStub{}
	core := &coreStub{}
	svc := newService(t, conv, &intent.Classification{
		Intent:     intent.IntentCheckRate,
		Language:   "en",
		Confidence: 0.99,
	}, core, out)

	if err := svc.Handle(context.Background(), queue.InboundMessage{MessageID: "wamid.2", WaID: conv.WaID, Text: "exchange rate"}); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if conv.Step != chat.StepAwaitingDirection {
		t.Fatalf("step = %q, want %q", conv.Step, chat.StepAwaitingDirection)
	}
	if core.rateCalls != 0 {
		t.Fatalf("Rate calls = %d, want 0 until direction is selected", core.rateCalls)
	}
	if len(out.messages) != 1 || !strings.Contains(out.messages[0].Body, "Which exchange rate") {
		t.Fatalf("unexpected replies: %#v", out.messages)
	}
}

func TestDirectionSelectionReadsRateFromCoreAPI(t *testing.T) {
	conv := &conversation.Conversation{WaID: "233500000003", Step: chat.StepAwaitingDirection, Slots: map[string]any{}}
	out := &queueStub{}
	core := &coreStub{rate: &coreapi.Rate{
		Base:     "GHS",
		Quote:    "XOF",
		BuyRate:  decimal.RequireFromString("52.10"),
		MidRate:  decimal.RequireFromString("52.35"),
		SellRate: decimal.RequireFromString("52.60"),
	}}
	svc := newService(t, conv, nil, core, out)

	if err := svc.Handle(context.Background(), queue.InboundMessage{
		MessageID: "wamid.3",
		WaID:      conv.WaID,
		Text:      "1",
	}); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if core.rateCalls != 1 {
		t.Fatalf("Rate calls = %d, want 1", core.rateCalls)
	}
	if conv.Step != chat.StepIdle || len(conv.Slots) != 0 {
		t.Fatalf("conversation not cleared after result: step=%q slots=%#v", conv.Step, conv.Slots)
	}
	if len(out.messages) != 1 || !strings.Contains(out.messages[0].Body, "52.3500") {
		t.Fatalf("unexpected replies: %#v", out.messages)
	}
}

func TestQuoteFlowPreservesFrenchAcrossNumberedDirection(t *testing.T) {
	conv := &conversation.Conversation{WaID: "233500000009", Step: chat.StepIdle, Slots: map[string]any{}}
	out := &queueStub{}
	core := &coreStub{}
	svc := newService(t, conv, &intent.Classification{
		Intent:     intent.IntentGetQuote,
		Language:   "fr",
		Confidence: 0.99,
	}, core, out)

	if err := svc.Handle(context.Background(), queue.InboundMessage{MessageID: "wamid.quote.fr", WaID: conv.WaID, Text: "devis"}); err != nil {
		t.Fatalf("Handle(quote request) error = %v", err)
	}
	if len(out.messages) != 1 || !strings.Contains(out.messages[0].Body, "Dans quel sens") {
		t.Fatalf("unexpected direction prompt: %#v", out.messages)
	}

	if err := svc.Handle(context.Background(), queue.InboundMessage{MessageID: "wamid.quote.fr.direction", WaID: conv.WaID, Text: "1"}); err != nil {
		t.Fatalf("Handle(direction choice) error = %v", err)
	}
	if len(out.messages) != 2 || !strings.Contains(out.messages[1].Body, "Quel montant") {
		t.Fatalf("language was not preserved: %#v", out.messages)
	}
	if core.quoteCalls != 0 {
		t.Fatalf("CreateQuote calls = %d, want 0 before an amount is provided", core.quoteCalls)
	}
}

func TestRateFailureDoesNotReportSuccess(t *testing.T) {
	conv := &conversation.Conversation{WaID: "233500000004", Step: chat.StepIdle, Slots: map[string]any{
		"direction": intent.DirectionCIToGH,
	}}
	out := &queueStub{}
	svc := newService(t, conv, &intent.Classification{
		Intent:     intent.IntentCheckRate,
		Language:   "en",
		Confidence: 0.99,
	}, &coreStub{rateErr: errors.New("upstream unavailable")}, out)

	if err := svc.Handle(context.Background(), queue.InboundMessage{MessageID: "wamid.4", WaID: conv.WaID, Text: "rate"}); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if len(out.messages) != 1 || !strings.Contains(out.messages[0].Body, "couldn't retrieve") {
		t.Fatalf("unexpected replies: %#v", out.messages)
	}
	if strings.Contains(out.messages[0].Body, "Exchange rates") {
		t.Fatalf("reported a rate despite API failure: %#v", out.messages[0])
	}
}

func TestCancelClearsRateSelection(t *testing.T) {
	conv := &conversation.Conversation{
		WaID: "233500000005",
		Step: chat.StepAwaitingDirection,
		Slots: map[string]any{
			"direction": intent.DirectionGHToCI,
		},
	}
	out := &queueStub{}
	svc := newService(t, conv, &intent.Classification{
		Intent:     intent.IntentCancel,
		Language:   "en",
		Confidence: 0.99,
	}, &coreStub{}, out)

	if err := svc.Handle(context.Background(), queue.InboundMessage{MessageID: "wamid.5", WaID: conv.WaID, Text: "cancel"}); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if conv.Step != chat.StepIdle || len(conv.Slots) != 0 {
		t.Fatalf("conversation not cleared: step=%q slots=%#v", conv.Step, conv.Slots)
	}
}

func TestUnknownIntentAsksForClarification(t *testing.T) {
	conv := &conversation.Conversation{WaID: "233500000006", Step: conversation.StepIdle, Slots: map[string]any{}}
	out := &queueStub{}
	svc := newService(t, conv, &intent.Classification{
		Intent:     intent.IntentUnknown,
		Language:   "en",
		Confidence: 0.2,
	}, &coreStub{}, out)

	if err := svc.Handle(context.Background(), queue.InboundMessage{MessageID: "wamid.6", WaID: conv.WaID, Text: "hmm"}); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if conv.Step != chat.StepIdle {
		t.Fatalf("step = %q, want %q", conv.Step, chat.StepIdle)
	}
	if len(out.messages) != 1 || !strings.Contains(out.messages[0].Body, "exchange rates") {
		t.Fatalf("unexpected replies: %#v", out.messages)
	}
}
