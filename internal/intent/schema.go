package intent

import (
	"context"
	"strings"

	"github.com/shopspring/decimal"
)

// Intent is the closed set of things the bot can understand. Keeping it small
// and versioned is deliberate: the model classifies, the state machine decides.
type Intent string

const (
	IntentCheckRate      Intent = "check_rate"
	IntentGetQuote       Intent = "get_quote"
	IntentStartTransfer  Intent = "start_transfer"
	IntentTransferStatus Intent = "transfer_status"
	IntentProvideInfo    Intent = "provide_info"
	IntentAffirm         Intent = "affirm"
	IntentDeny           Intent = "deny"
	IntentCancel         Intent = "cancel"
	IntentHumanHandoff   Intent = "human_handoff"
	IntentGreeting       Intent = "greeting"
	IntentUnknown        Intent = "unknown"
	IntentOutOfScope     Intent = "out_of_scope"
)

// AllIntents is the canonical list. The classifier schema is built from this,
// and tests assert it stays in sync with Valid.
func AllIntents() []Intent {
	return []Intent{
		IntentCheckRate,
		IntentGetQuote,
		IntentStartTransfer,
		IntentTransferStatus,
		IntentProvideInfo,
		IntentAffirm,
		IntentDeny,
		IntentCancel,
		IntentHumanHandoff,
		IntentGreeting,
		IntentUnknown,
		IntentOutOfScope,
	}
}

func (i Intent) Valid() bool {
	for _, candidate := range AllIntents() {
		if i == candidate {
			return true
		}
	}
	return false
}

// AlwaysAllowed intents must be reachable from every step, otherwise a user
// who wants to stop or reach a human gets trapped in a flow.
func AlwaysAllowed() []Intent {
	return []Intent{IntentCancel, IntentHumanHandoff, IntentUnknown}
}

const (
	DirectionGHToCI = "GH_TO_CI"
	DirectionCIToGH = "CI_TO_GH"
)

const (
	PayoutMTNMoMo      = "MTN_MOMO"
	PayoutOrangeMoney  = "ORANGE_MONEY"
	PayoutWave         = "WAVE"
	PayoutMoovMoney    = "MOOV_MONEY"
	PayoutBankTransfer = "BANK_TRANSFER"
)

func AllPayoutMethods() []string {
	return []string{PayoutMTNMoMo, PayoutOrangeMoney, PayoutWave, PayoutMoovMoney, PayoutBankTransfer}
}

type Entities struct {
	Direction         *string `json:"direction"`
	Amount            *string `json:"amount"`
	PayoutMethod      *string `json:"payout_method"`
	BeneficiaryName   *string `json:"beneficiary_name"`
	BeneficiaryPhone  *string `json:"beneficiary_phone"`
	TransferReference *string `json:"transfer_reference"`
}

func (e Entities) DirectionValue() string {
	if e.Direction == nil {
		return ""
	}
	return *e.Direction
}

func (e Entities) AmountValue() string {
	if e.Amount == nil {
		return ""
	}
	return *e.Amount
}

// AmountDecimal parses the model-extracted amount. It is user input, not a
// computed value: the core API still validates it and owns the money.
func (e Entities) AmountDecimal() (decimal.Decimal, bool) {
	raw := strings.TrimSpace(e.AmountValue())
	if raw == "" {
		return decimal.Zero, false
	}
	value, err := decimal.NewFromString(raw)
	if err != nil || !value.IsPositive() {
		return decimal.Zero, false
	}
	return value, true
}

type Classification struct {
	Intent             Intent   `json:"intent"`
	Confidence         float64  `json:"confidence"`
	Language           string   `json:"language"`
	Entities           Entities `json:"entities"`
	MissingSlots       []string `json:"missing_slots"`
	NeedsClarification bool     `json:"needs_clarification"`
}

// Turn is a short slice of conversation history, passed to the classifier so
// pronouns ("send it to Abidjan") resolve against the current step.
type Turn struct {
	Role string `json:"role"`
	Text string `json:"text"`
}

type Request struct {
	Text    string
	Step    string
	Allowed []Intent
	Recent  []Turn
	Locale  string
}

type Resolver interface {
	Classify(ctx context.Context, request Request) (*Classification, error)
}
