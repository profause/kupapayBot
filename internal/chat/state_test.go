package chat

import (
	"testing"

	"github.com/profause/kupapaybot/internal/intent"
)

func TestResolveButtonIsDeterministic(t *testing.T) {
	tests := []struct {
		id         string
		wantIntent intent.Intent
		wantDir    string
		wantPayout string
	}{
		{id: btnMenuSend, wantIntent: intent.IntentStartTransfer},
		{id: btnMenuRate, wantIntent: intent.IntentCheckRate},
		{id: btnMenuStatus, wantIntent: intent.IntentTransferStatus},
		{id: btnConfirm, wantIntent: intent.IntentAffirm},
		{id: btnCancel, wantIntent: intent.IntentCancel},
		{id: "dir:" + intent.DirectionGHToCI, wantIntent: intent.IntentProvideInfo, wantDir: intent.DirectionGHToCI},
		{id: "dir:" + intent.DirectionCIToGH, wantIntent: intent.IntentProvideInfo, wantDir: intent.DirectionCIToGH},
		{id: "payout:" + intent.PayoutWave, wantIntent: intent.IntentProvideInfo, wantPayout: intent.PayoutWave},
		{id: "payout:" + intent.PayoutBankTransfer, wantIntent: intent.IntentProvideInfo, wantPayout: intent.PayoutBankTransfer},
	}

	for _, tt := range tests {
		t.Run(tt.id, func(t *testing.T) {
			got := resolveButton(tt.id)
			if got == nil {
				t.Fatalf("resolveButton(%q) = nil", tt.id)
			}
			if got.Intent != tt.wantIntent {
				t.Fatalf("intent = %q, want %q", got.Intent, tt.wantIntent)
			}
			if got.Confidence != 1 {
				t.Fatalf("confidence = %v, want 1", got.Confidence)
			}
			if tt.wantDir != "" && got.Entities.DirectionValue() != tt.wantDir {
				t.Fatalf("direction = %q, want %q", got.Entities.DirectionValue(), tt.wantDir)
			}
			if tt.wantPayout != "" {
				if got.Entities.PayoutMethod == nil || *got.Entities.PayoutMethod != tt.wantPayout {
					t.Fatalf("payout = %v, want %q", got.Entities.PayoutMethod, tt.wantPayout)
				}
			}
		})
	}

	for _, id := range []string{"", "unknown", "dir:", "payout:", "menu:other"} {
		if got := resolveButton(id); got != nil {
			t.Fatalf("resolveButton(%q) = %#v, want nil", id, got)
		}
	}
}

func TestAllowedIntentsAlwaysIncludeEscapes(t *testing.T) {
	steps := []string{
		StepIdle,
		StepAwaitingDirection,
		StepAwaitingAmount,
		StepAwaitingPayout,
		StepAwaitingBeneficiary,
		StepOfferShown,
		StepAwaitingConfirmation,
		StepAwaitingPayment,
		StepAwaitingReference,
		StepProcessing,
		StepCompleted,
		StepFailed,
		StepRefunded,
	}

	for _, step := range steps {
		allowed := allowedIntents(step)
		for _, escape := range intent.AlwaysAllowed() {
			if !contains(allowed, escape) {
				t.Fatalf("step %q is missing always-allowed intent %q", step, escape)
			}
		}
	}

	if !contains(allowedIntents(StepIdle), intent.IntentGreeting) {
		t.Fatal("IDLE should accept a greeting")
	}
	if contains(allowedIntents(StepAwaitingConfirmation), intent.IntentGetQuote) {
		t.Fatal("confirmation step must not accept a new quote request")
	}
}

func TestCorridorCurrencies(t *testing.T) {
	tests := []struct {
		direction string
		source    string
		dest      string
	}{
		{intent.DirectionGHToCI, "GHS", "XOF"},
		{intent.DirectionCIToGH, "XOF", "GHS"},
		{"", "GHS", "XOF"},
	}
	for _, tt := range tests {
		if got := sourceCurrency(tt.direction); got != tt.source {
			t.Fatalf("sourceCurrency(%q) = %q, want %q", tt.direction, got, tt.source)
		}
		if got := destinationCurrency(tt.direction); got != tt.dest {
			t.Fatalf("destinationCurrency(%q) = %q, want %q", tt.direction, got, tt.dest)
		}
	}
}

func TestFindReference(t *testing.T) {
	tests := []struct {
		text string
		want string
	}{
		{"status KPT-123 please", "KPT-123"},
		{"kpt-123", "KPT-123"},
		{"my reference is KP-4567", "KP-4567"},
		{"no reference here", ""},
		{"KPT-", ""},
	}
	for _, tt := range tests {
		if got := findReference(tt.text); got != tt.want {
			t.Fatalf("findReference(%q) = %q, want %q", tt.text, got, tt.want)
		}
	}
}

func TestNormalizePayout(t *testing.T) {
	if got := normalizePayout(nil); got != "" {
		t.Fatalf("normalizePayout(nil) = %q, want empty", got)
	}
	value := " wave "
	if got := normalizePayout(&value); got != intent.PayoutWave {
		t.Fatalf("normalizePayout(%q) = %q, want %q", value, got, intent.PayoutWave)
	}
	bad := "CASH"
	if got := normalizePayout(&bad); got != "" {
		t.Fatalf("normalizePayout(%q) = %q, want empty", bad, got)
	}
}

func contains(values []intent.Intent, target intent.Intent) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}
