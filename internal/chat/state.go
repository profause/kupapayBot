package chat

import "github.com/profause/kupapaybot/internal/intent"

// Steps are the deterministic conversation states. The model may propose an
// intent, but only this state machine decides which step comes next.
const (
	StepIdle = "IDLE"

	StepAwaitingDirection = "AWAITING_DIRECTION"
	StepAwaitingAmount    = "AWAITING_AMOUNT"
	StepAwaitingPayout    = "AWAITING_PAYOUT"

	StepAwaitingBeneficiary  = "AWAITING_BENEFICIARY"
	StepOfferShown           = "OFFER_SHOWN"
	StepAwaitingConfirmation = "AWAITING_CONFIRMATION"
	StepAwaitingPayment      = "AWAITING_PAYMENT"
	StepAwaitingReference    = "AWAITING_REFERENCE"

	StepProcessing = "PROCESSING"
	StepCompleted  = "COMPLETED"
	StepFailed     = "FAILED"
	StepRefunded   = "REFUNDED"
)

// Slot keys. Only identifiers and user-provided facts live here; amounts stay
// as the literal the customer typed and are re-validated by the core API.
const (
	slotDirection        = "direction"
	slotAmount           = "amount"
	slotPayoutMethod     = "payout_method"
	slotBeneficiaryName  = "beneficiary_name"
	slotBeneficiaryPhone = "beneficiary_phone"
	slotOfferID          = "offer_id"
	slotTransferRef      = "transfer_ref"
)

// allowedIntents limits what the classifier can return at each step. A model
// that is told "you may only choose these" is far less likely to hallucinate a
// transition the state machine cannot honour.
func allowedIntents(step string) []intent.Intent {
	var allowed []intent.Intent
	switch step {
	case StepAwaitingDirection:
		allowed = []intent.Intent{intent.IntentProvideInfo, intent.IntentCheckRate, intent.IntentStartTransfer, intent.IntentGetQuote}
	case StepAwaitingAmount:
		allowed = []intent.Intent{intent.IntentProvideInfo, intent.IntentGetQuote, intent.IntentStartTransfer}
	case StepAwaitingPayout:
		allowed = []intent.Intent{intent.IntentProvideInfo, intent.IntentGetQuote, intent.IntentStartTransfer}
	case StepAwaitingBeneficiary:
		allowed = []intent.Intent{intent.IntentProvideInfo, intent.IntentStartTransfer}
	case StepOfferShown, StepAwaitingConfirmation:
		allowed = []intent.Intent{intent.IntentAffirm, intent.IntentDeny}
	case StepAwaitingPayment:
		allowed = []intent.Intent{intent.IntentTransferStatus, intent.IntentAffirm}
	case StepAwaitingReference:
		allowed = []intent.Intent{intent.IntentProvideInfo, intent.IntentTransferStatus}
	case StepProcessing, StepCompleted, StepFailed, StepRefunded:
		allowed = []intent.Intent{intent.IntentTransferStatus, intent.IntentCheckRate, intent.IntentGetQuote, intent.IntentStartTransfer}
	default:
		allowed = []intent.Intent{
			intent.IntentCheckRate,
			intent.IntentGetQuote,
			intent.IntentStartTransfer,
			intent.IntentTransferStatus,
			intent.IntentGreeting,
			intent.IntentOutOfScope,
		}
	}
	return append(allowed, intent.AlwaysAllowed()...)
}

func isTerminal(step string) bool {
	switch step {
	case StepCompleted, StepFailed, StepRefunded:
		return true
	default:
		return false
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
