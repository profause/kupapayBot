package intent

import "testing"

// TestNormalizeIsTheTrustBoundary covers the rules that protect the state
// machine from whatever the model returns: closed taxonomy, per-step allow
// list, always-allowed escapes, language whitelist and confidence clamping.
func TestNormalizeIsTheTrustBoundary(t *testing.T) {
	allowed := []Intent{IntentCheckRate, IntentGetQuote, IntentStartTransfer}

	tests := []struct {
		name               string
		classification     *Classification
		allowed            []Intent
		wantIntent         Intent
		wantLanguage       string
		wantClarification  bool
		wantConfidence     float64
		wantEntitiesIntact bool
	}{
		{
			name:              "nil becomes clarification",
			classification:    nil,
			allowed:           allowed,
			wantIntent:        IntentUnknown,
			wantLanguage:      "en",
			wantClarification: true,
		},
		{
			name:           "allowed intent survives",
			classification: &Classification{Intent: IntentCheckRate, Confidence: 0.91, Language: "en"},
			allowed:        allowed,
			wantIntent:     IntentCheckRate,
			wantLanguage:   "en",
		},
		{
			name:              "intent outside the step is rejected",
			classification:    &Classification{Intent: IntentTransferStatus, Confidence: 0.99, Language: "en"},
			allowed:           allowed,
			wantIntent:        IntentUnknown,
			wantLanguage:      "en",
			wantClarification: true,
		},
		{
			name:              "invented intent is rejected",
			classification:    &Classification{Intent: Intent("launch_missiles"), Confidence: 0.99, Language: "en"},
			allowed:           allowed,
			wantIntent:        IntentUnknown,
			wantLanguage:      "en",
			wantClarification: true,
		},
		{
			name:              "cancel is always allowed",
			classification:    &Classification{Intent: IntentCancel, Confidence: 0.6, Language: "en"},
			allowed:           allowed,
			wantIntent:        IntentCancel,
			wantLanguage:      "en",
			wantClarification: true,
		},
		{
			name:           "human handoff is always allowed",
			classification: &Classification{Intent: IntentHumanHandoff, Confidence: 0.99, Language: "en"},
			allowed:        allowed,
			wantIntent:     IntentHumanHandoff,
			wantLanguage:   "en",
		},
		{
			name:           "unknown language falls back to english",
			classification: &Classification{Intent: IntentGetQuote, Confidence: 0.9, Language: "es"},
			allowed:        allowed,
			wantIntent:     IntentGetQuote,
			wantLanguage:   "en",
		},
		{
			name:           "french is preserved case-insensitively",
			classification: &Classification{Intent: IntentGetQuote, Confidence: 0.9, Language: " FR "},
			allowed:        allowed,
			wantIntent:     IntentGetQuote,
			wantLanguage:   "fr",
		},
		{
			name:           "confidence above one is clamped",
			classification: &Classification{Intent: IntentGetQuote, Confidence: 1.7, Language: "en"},
			allowed:        allowed,
			wantIntent:     IntentGetQuote,
			wantLanguage:   "en",
			wantConfidence: 1,
		},
		{
			name:              "negative confidence is clamped",
			classification:    &Classification{Intent: IntentGetQuote, Confidence: -0.4, Language: "en"},
			allowed:           allowed,
			wantIntent:        IntentGetQuote,
			wantLanguage:      "en",
			wantClarification: true,
		},
		{
			name: "low confidence flags clarification but keeps intent",
			classification: &Classification{
				Intent:     IntentGetQuote,
				Confidence: 0.4,
				Language:   "en",
				Entities:   Entities{Amount: stringPtr("500")},
			},
			allowed:            allowed,
			wantIntent:         IntentGetQuote,
			wantLanguage:       "en",
			wantClarification:  true,
			wantEntitiesIntact: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := &service{minConfidence: 0.75}
			got := svc.normalize(tt.classification, tt.allowed)

			if got == nil {
				t.Fatal("normalize() returned nil")
			}
			if got.Intent != tt.wantIntent {
				t.Fatalf("intent = %q, want %q", got.Intent, tt.wantIntent)
			}
			if got.Language != tt.wantLanguage {
				t.Fatalf("language = %q, want %q", got.Language, tt.wantLanguage)
			}
			if got.NeedsClarification != tt.wantClarification {
				t.Fatalf("needsClarification = %v, want %v", got.NeedsClarification, tt.wantClarification)
			}
			if tt.wantConfidence != 0 && got.Confidence != tt.wantConfidence {
				t.Fatalf("confidence = %v, want %v", got.Confidence, tt.wantConfidence)
			}
			if tt.wantEntitiesIntact && got.Entities.AmountValue() != "500" {
				t.Fatalf("entities were dropped: %#v", got.Entities)
			}
		})
	}
}

func TestAllIntentsAreValidAndUnique(t *testing.T) {
	seen := make(map[Intent]bool)
	for _, candidate := range AllIntents() {
		if seen[candidate] {
			t.Fatalf("intent %q is declared twice", candidate)
		}
		seen[candidate] = true
		if !candidate.Valid() {
			t.Fatalf("intent %q is in AllIntents but not Valid()", candidate)
		}
	}
	if Intent("").Valid() {
		t.Fatal("empty intent should not be valid")
	}
}

func TestAmountDecimalRejectsNonPositiveInput(t *testing.T) {
	tests := []struct {
		name   string
		amount *string
		want   string
		ok     bool
	}{
		{name: "missing", amount: nil, ok: false},
		{name: "blank", amount: stringPtr("  "), ok: false},
		{name: "not a number", amount: stringPtr("lots"), ok: false},
		{name: "zero", amount: stringPtr("0"), ok: false},
		{name: "negative", amount: stringPtr("-10"), ok: false},
		{name: "positive", amount: stringPtr(" 1250.50 "), want: "1250.5", ok: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := Entities{Amount: tt.amount}.AmountDecimal()
			if ok != tt.ok {
				t.Fatalf("ok = %v, want %v", ok, tt.ok)
			}
			if ok && got.String() != tt.want {
				t.Fatalf("amount = %s, want %s", got, tt.want)
			}
		})
	}
}

func stringPtr(value string) *string { return &value }
