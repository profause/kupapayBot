package chat

import "github.com/profause/kupapaybot/internal/intent"

const (
	StepIdle                   = "IDLE"
	StepAwaitingDirection      = "AWAITING_DIRECTION"
	StepAwaitingQuoteDirection = "AWAITING_QUOTE_DIRECTION"
	StepAwaitingQuoteAmount    = "AWAITING_QUOTE_AMOUNT"
)

const (
	slotDirection = "direction"
	slotAmount    = "amount"
	slotLanguage  = "language"
)

func allowedIntents(step string) []intent.Intent {
	switch step {
	case StepAwaitingDirection, StepAwaitingQuoteDirection, StepAwaitingQuoteAmount:
		return append([]intent.Intent{
			intent.IntentProvideInfo,
			intent.IntentCheckRate,
			intent.IntentGetQuote,
		}, intent.AlwaysAllowed()...)
	default:
		return append([]intent.Intent{
			intent.IntentCheckRate,
			intent.IntentGetQuote,
			intent.IntentGreeting,
			intent.IntentOutOfScope,
		}, intent.AlwaysAllowed()...)
	}
}

func sourceCurrency(direction string) string {
	switch direction {
	case intent.DirectionCIToGH:
		return "XOF"
	default:
		return "GHS"
	}
}

func destinationCurrency(direction string) string {
	switch direction {
	case intent.DirectionCIToGH:
		return "GHS"
	default:
		return "XOF"
	}
}
