package intent

import "context"

type Intent string

const (
	IntentCheckRate    Intent = "check_rate"
	IntentGetQuote     Intent = "get_quote"
	IntentProvideInfo  Intent = "provide_info"
	IntentCancel       Intent = "cancel"
	IntentHumanHandoff Intent = "human_handoff"
	IntentGreeting     Intent = "greeting"
	IntentUnknown      Intent = "unknown"
	IntentOutOfScope   Intent = "out_of_scope"
)

func AllIntents() []Intent {
	return []Intent{
		IntentCheckRate,
		IntentGetQuote,
		IntentProvideInfo,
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

func AlwaysAllowed() []Intent {
	return []Intent{IntentCancel, IntentHumanHandoff, IntentUnknown}
}

const (
	DirectionGHToCI = "GH_TO_CI"
	DirectionCIToGH = "CI_TO_GH"
)

type Entities struct {
	Direction *string `json:"direction"`
	Amount    *string `json:"amount"`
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

type Classification struct {
	Intent             Intent   `json:"intent"`
	Confidence         float64  `json:"confidence"`
	Language           string   `json:"language"`
	Entities           Entities `json:"entities"`
	MissingSlots       []string `json:"missing_slots"`
	NeedsClarification bool     `json:"needs_clarification"`
}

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
