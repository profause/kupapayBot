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
	}{
		{id: btnMenuRate, wantIntent: intent.IntentCheckRate},
		{id: btnMenuQuote, wantIntent: intent.IntentGetQuote},
		{id: btnMenuSupport, wantIntent: intent.IntentHumanHandoff},
		{id: "dir:" + intent.DirectionGHToCI, wantIntent: intent.IntentProvideInfo, wantDir: intent.DirectionGHToCI},
		{id: "dir:" + intent.DirectionCIToGH, wantIntent: intent.IntentProvideInfo, wantDir: intent.DirectionCIToGH},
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
			if got.Entities.DirectionValue() != tt.wantDir {
				t.Fatalf("direction = %q, want %q", got.Entities.DirectionValue(), tt.wantDir)
			}
		})
	}

	for _, id := range []string{"", "unknown", "dir:", "menu:other"} {
		if got := resolveButton(id); got != nil {
			t.Fatalf("resolveButton(%q) = %#v, want nil", id, got)
		}
	}
}

func TestResolveNumberChoiceMatchesCurrentMenu(t *testing.T) {
	tests := []struct {
		step       string
		text       string
		wantIntent intent.Intent
		wantDir    string
	}{
		{step: StepIdle, text: "1", wantIntent: intent.IntentCheckRate},
		{step: StepIdle, text: " 2 ", wantIntent: intent.IntentGetQuote},
		{step: StepIdle, text: "3", wantIntent: intent.IntentHumanHandoff},
		{step: StepAwaitingDirection, text: "1", wantIntent: intent.IntentProvideInfo, wantDir: intent.DirectionGHToCI},
		{step: StepAwaitingDirection, text: "2", wantIntent: intent.IntentProvideInfo, wantDir: intent.DirectionCIToGH},
		{step: StepAwaitingQuoteDirection, text: "1", wantIntent: intent.IntentProvideInfo, wantDir: intent.DirectionGHToCI},
		{step: StepAwaitingQuoteDirection, text: "2", wantIntent: intent.IntentProvideInfo, wantDir: intent.DirectionCIToGH},
	}

	for _, tt := range tests {
		got := resolveNumberChoice(tt.step, tt.text)
		if got == nil {
			t.Fatalf("resolveNumberChoice(%q, %q) = nil", tt.step, tt.text)
		}
		if got.Intent != tt.wantIntent || got.Entities.DirectionValue() != tt.wantDir {
			t.Errorf("resolveNumberChoice(%q, %q) = %#v, want intent=%q direction=%q",
				tt.step, tt.text, got, tt.wantIntent, tt.wantDir)
		}
	}

	if got := resolveNumberChoice(StepAwaitingDirection, "3"); got != nil {
		t.Fatalf("resolveNumberChoice for invalid choice = %#v, want nil", got)
	}
}

func TestAllowedIntentsAlwaysIncludeEscapes(t *testing.T) {
	for _, step := range []string{StepIdle, StepAwaitingDirection, StepAwaitingQuoteDirection, StepAwaitingQuoteAmount} {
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
	if !contains(allowedIntents(StepIdle), intent.IntentGetQuote) {
		t.Fatal("IDLE should accept a quote request")
	}
	if contains(allowedIntents(StepIdle), intent.Intent("start_transfer")) ||
		contains(allowedIntents(StepIdle), intent.Intent("transfer_status")) {
		t.Fatal("IDLE must not accept unsupported transfer intents")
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

func contains(values []intent.Intent, target intent.Intent) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}
