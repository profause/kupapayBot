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
	"github.com/profause/kupapaybot/internal/transferroute"
	"github.com/profause/kupapaybot/pkg/config"
	"github.com/profause/kupapaybot/pkg/logger"
	"github.com/shopspring/decimal"
)

type conversationStub struct {
	conv *conversation.Conversation
}

func (s *conversationStub) Load(_ context.Context, waID string) (*conversation.Conversation, error) {
	if s.conv == nil {
		s.conv = &conversation.Conversation{WaID: waID, Step: conversation.StepIdle, Slots: map[string]any{}}
	}
	return s.conv, nil
}

func (s *conversationStub) Save(_ context.Context, conv *conversation.Conversation) (*conversation.Conversation, error) {
	s.conv = conv
	return conv, nil
}

func (s *conversationStub) Reset(_ context.Context, conv *conversation.Conversation) (*conversation.Conversation, error) {
	conv.Step = conversation.StepIdle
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
	rate        *coreapi.Rate
	rateErr     error
	offer       *coreapi.Offer
	offerErr    error
	transfer    *coreapi.Transfer
	transferErr error

	rateCalls     int
	offerCalls    int
	transferCalls int
	statusRefs    []string
}

func (s *coreStub) Rate(context.Context, string, string) (*coreapi.Rate, error) {
	s.rateCalls++
	return s.rate, s.rateErr
}

func (s *coreStub) CreateOffer(context.Context, coreapi.CreateOfferInput, string) (*coreapi.Offer, error) {
	s.offerCalls++
	return s.offer, s.offerErr
}

func (s *coreStub) GetOffer(context.Context, string) (*coreapi.Offer, error) {
	return s.offer, s.offerErr
}

func (s *coreStub) CreateTransfer(context.Context, coreapi.CreateTransferInput, string) (*coreapi.Transfer, error) {
	s.transferCalls++
	return s.transfer, s.transferErr
}

func (s *coreStub) GetTransfer(_ context.Context, reference string) (*coreapi.Transfer, error) {
	s.statusRefs = append(s.statusRefs, reference)
	return s.transfer, s.transferErr
}

type routeStub struct {
	remembered []transferroute.Route
}

func (s *routeStub) Remember(_ context.Context, route transferroute.Route) error {
	s.remembered = append(s.remembered, route)
	return nil
}

func (s *routeStub) GetByRef(context.Context, string) (*transferroute.Route, error) {
	if len(s.remembered) == 0 {
		return nil, transferroute.ErrNotFound
	}
	return &s.remembered[0], nil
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

func newService(t *testing.T, conv *conversation.Conversation, classification *intent.Classification, core *coreStub, routes *routeStub, out *queueStub) chat.Service {
	t.Helper()

	svc, err := chat.NewService(chat.ServiceParams{
		Conversations: &conversationStub{conv: conv},
		Intent:        &intentStub{classification: classification},
		Core:          core,
		Routes:        routes,
		Queue:         out,
		Config:        &config.Config{},
		Logger:        logger.NewNop(),
	})
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}
	return svc
}

func TestGreetingAsksForDirection(t *testing.T) {
	conv := &conversation.Conversation{WaID: "233500000001", Step: conversation.StepIdle, Slots: map[string]any{}}
	out := &queueStub{}
	svc := newService(t, conv, &intent.Classification{
		Intent:     intent.IntentGreeting,
		Language:   "en",
		Confidence: 0.99,
	}, &coreStub{}, &routeStub{}, out)

	if err := svc.Handle(context.Background(), queue.InboundMessage{MessageID: "wamid.1", WaID: conv.WaID, Text: "hi"}); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if conv.Step != chat.StepAwaitingDirection {
		t.Fatalf("step = %q, want %q", conv.Step, chat.StepAwaitingDirection)
	}
	if len(out.messages) != 1 || !strings.Contains(out.messages[0].Body, "KupaPay") {
		t.Fatalf("unexpected replies: %#v", out.messages)
	}
}

func TestConfirmationCreatesTransferAndRemembersRoute(t *testing.T) {
	conv := &conversation.Conversation{
		WaID: "233500000002",
		Step: chat.StepAwaitingConfirmation,
		Slots: map[string]any{
			"direction":         intent.DirectionGHToCI,
			"amount":            "100",
			"payout_method":     intent.PayoutMTNMoMo,
			"beneficiary_name":  "Ama Mensah",
			"beneficiary_phone": "2250700000000",
			"offer_id":          "offer-1",
		},
	}
	out := &queueStub{}
	routes := &routeStub{}
	core := &coreStub{transfer: &coreapi.Transfer{
		Reference: "KPT-123",
		Status:    coreapi.TransferAwaitingPayment,
		PaymentInstructions: &coreapi.PaymentInstructions{
			Reference:     "KPT-123",
			Currency:      "GHS",
			Channel:       "mobile_money",
			AccountName:   "KupaPay",
			AccountNumber: "0244000000",
		},
	}}
	svc := newService(t, conv, &intent.Classification{
		Intent:     intent.IntentAffirm,
		Language:   "en",
		Confidence: 0.99,
	}, core, routes, out)

	if err := svc.Handle(context.Background(), queue.InboundMessage{MessageID: "wamid.2", WaID: conv.WaID, Text: "yes"}); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if core.transferCalls != 1 {
		t.Fatalf("CreateTransfer calls = %d, want 1", core.transferCalls)
	}
	if len(routes.remembered) != 1 || routes.remembered[0].TransferRef != "KPT-123" {
		t.Fatalf("route not remembered: %#v", routes.remembered)
	}
	if conv.Step != chat.StepAwaitingPayment {
		t.Fatalf("step = %q, want %q", conv.Step, chat.StepAwaitingPayment)
	}
	if len(out.messages) != 1 || !strings.Contains(out.messages[0].Body, "KPT-123") {
		t.Fatalf("unexpected replies: %#v", out.messages)
	}
}

func TestOfferFailureKeepsSlotsAndExplainsLiquidity(t *testing.T) {
	conv := &conversation.Conversation{
		WaID: "233500000003",
		Step: chat.StepAwaitingBeneficiary,
		Slots: map[string]any{
			"direction":         intent.DirectionGHToCI,
			"amount":            "1000000",
			"payout_method":     intent.PayoutMTNMoMo,
			"beneficiary_name":  "Ama Mensah",
			"beneficiary_phone": "2250700000000",
		},
	}
	out := &queueStub{}
	core := &coreStub{offerErr: &coreapi.APIError{
		StatusCode: 422,
		Code:       coreapi.CodeInsufficientLiquidity,
		Message:    "not enough liquidity",
	}}
	svc := newService(t, conv, &intent.Classification{
		Intent:     intent.IntentProvideInfo,
		Language:   "en",
		Confidence: 0.99,
	}, core, &routeStub{}, out)

	if err := svc.Handle(context.Background(), queue.InboundMessage{MessageID: "wamid.3", WaID: conv.WaID, Text: "Ama Mensah 2250700000000"}); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if core.offerCalls != 1 {
		t.Fatalf("CreateOffer calls = %d, want 1", core.offerCalls)
	}
	if got := conv.GetString("offer_id"); got != "" {
		t.Fatalf("offer_id = %q, want empty on failure", got)
	}
	if conv.GetString("amount") != "1000000" {
		t.Fatalf("amount slot was lost: %#v", conv.Slots)
	}
	if len(out.messages) != 1 || !strings.Contains(out.messages[0].Body, "can't cover") {
		t.Fatalf("unexpected replies: %#v", out.messages)
	}
}

func TestCancelClearsFlow(t *testing.T) {
	conv := &conversation.Conversation{
		WaID: "233500000004",
		Step: chat.StepAwaitingAmount,
		Slots: map[string]any{
			"direction": intent.DirectionGHToCI,
			"amount":    "250",
		},
	}
	out := &queueStub{}
	svc := newService(t, conv, &intent.Classification{
		Intent:     intent.IntentCancel,
		Language:   "en",
		Confidence: 0.99,
	}, &coreStub{}, &routeStub{}, out)

	if err := svc.Handle(context.Background(), queue.InboundMessage{MessageID: "wamid.4", WaID: conv.WaID, Text: "cancel"}); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if conv.Step != chat.StepIdle {
		t.Fatalf("step = %q, want %q", conv.Step, chat.StepIdle)
	}
	if len(conv.Slots) != 0 {
		t.Fatalf("slots were not cleared: %#v", conv.Slots)
	}
	if len(out.messages) != 1 {
		t.Fatalf("replies = %d, want 1", len(out.messages))
	}
}

func TestRateReadsOnlyFromCoreAPI(t *testing.T) {
	conv := &conversation.Conversation{WaID: "233500000005", Step: chat.StepIdle, Slots: map[string]any{}}
	out := &queueStub{}
	core := &coreStub{rate: &coreapi.Rate{
		Base:  "GHS",
		Quote: "XOF",
		Rate:  decimal.RequireFromString("52.35"),
	}}
	svc := newService(t, conv, &intent.Classification{
		Intent:     intent.IntentCheckRate,
		Language:   "en",
		Confidence: 0.99,
	}, core, &routeStub{}, out)

	if err := svc.Handle(context.Background(), queue.InboundMessage{MessageID: "wamid.5", WaID: conv.WaID, Text: "rate"}); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if core.rateCalls != 1 {
		t.Fatalf("Rate calls = %d, want 1", core.rateCalls)
	}
	if len(out.messages) != 1 || !strings.Contains(out.messages[0].Body, "52.35") {
		t.Fatalf("unexpected replies: %#v", out.messages)
	}
}

func TestStatusFallsBackToReferenceInText(t *testing.T) {
	conv := &conversation.Conversation{WaID: "233500000006", Step: chat.StepIdle, Slots: map[string]any{}}
	out := &queueStub{}
	core := &coreStub{transfer: &coreapi.Transfer{
		Reference:           "KPT-123",
		Status:              coreapi.TransferProcessing,
		SourceCurrency:      "GHS",
		DestinationCurrency: "XOF",
	}}
	svc := newService(t, conv, &intent.Classification{
		Intent:     intent.IntentTransferStatus,
		Language:   "en",
		Confidence: 0.99,
	}, core, &routeStub{}, out)

	if err := svc.Handle(context.Background(), queue.InboundMessage{MessageID: "wamid.6", WaID: conv.WaID, Text: "status KPT-123"}); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if len(core.statusRefs) != 1 || core.statusRefs[0] != "KPT-123" {
		t.Fatalf("status lookups = %#v, want [KPT-123]", core.statusRefs)
	}
	if conv.GetString("transfer_ref") != "KPT-123" {
		t.Fatalf("transfer_ref = %q, want KPT-123", conv.GetString("transfer_ref"))
	}
	if len(out.messages) != 1 || !strings.Contains(out.messages[0].Body, "KPT-123") {
		t.Fatalf("unexpected replies: %#v", out.messages)
	}
}

func TestUnknownIntentAsksForClarification(t *testing.T) {
	conv := &conversation.Conversation{WaID: "233500000007", Step: chat.StepIdle, Slots: map[string]any{}}
	out := &queueStub{}
	svc := newService(t, conv, &intent.Classification{
		Intent:     intent.IntentUnknown,
		Language:   "en",
		Confidence: 0.2,
	}, &coreStub{}, &routeStub{}, out)

	if err := svc.Handle(context.Background(), queue.InboundMessage{MessageID: "wamid.7", WaID: conv.WaID, Text: "hmm"}); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if conv.Step != chat.StepIdle {
		t.Fatalf("step = %q, want %q", conv.Step, chat.StepIdle)
	}
	if len(out.messages) != 1 || !strings.Contains(strings.ToLower(out.messages[0].Body), "didn't") {
		t.Fatalf("unexpected replies: %#v", out.messages)
	}
}

func TestExpiredOfferDuringTransferKeepsCollectedSlots(t *testing.T) {
	conv := &conversation.Conversation{
		WaID: "233500000008",
		Step: chat.StepAwaitingConfirmation,
		Slots: map[string]any{
			"direction":         intent.DirectionGHToCI,
			"amount":            "100",
			"payout_method":     intent.PayoutMTNMoMo,
			"beneficiary_name":  "Ama Mensah",
			"beneficiary_phone": "2250700000000",
			"offer_id":          "offer-old",
		},
	}
	out := &queueStub{}
	core := &coreStub{transferErr: &coreapi.APIError{
		StatusCode: 409,
		Code:       coreapi.CodeOfferExpired,
		Message:    "offer expired",
	}}
	svc := newService(t, conv, &intent.Classification{
		Intent:     intent.IntentAffirm,
		Language:   "en",
		Confidence: 0.99,
	}, core, &routeStub{}, out)

	if err := svc.Handle(context.Background(), queue.InboundMessage{MessageID: "wamid.8", WaID: conv.WaID, Text: "yes"}); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if conv.Step != chat.StepAwaitingAmount {
		t.Fatalf("step = %q, want %q", conv.Step, chat.StepAwaitingAmount)
	}
	if conv.GetString("offer_id") != "" {
		t.Fatalf("offer_id = %q, want cleared", conv.GetString("offer_id"))
	}
	for _, slot := range []string{"direction", "amount", "payout_method"} {
		if conv.GetString(slot) == "" {
			t.Fatalf("slot %q was lost: %#v", slot, conv.Slots)
		}
	}
}
