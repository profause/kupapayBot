package intent

import "testing"

func TestNormalizeIsTheTrustBoundary(t *testing.T) {
	allowed := []Intent{IntentCheckRate, IntentProvideInfo}

	tests := []struct {
		name              string
		classification    *Classification
		allowed           []Intent
		wantIntent        Intent
		wantLanguage      string
		wantClarification bool
		wantConfidence    float64
		wantDirection     string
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
			name:              "removed transfer intent is rejected",
			classification:    &Classification{Intent: Intent("transfer_status"), Confidence: 0.99, Language: "en"},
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
			classification: &Classification{Intent: IntentCheckRate, Confidence: 0.9, Language: "es"},
			allowed:        allowed,
			wantIntent:     IntentCheckRate,
			wantLanguage:   "en",
		},
		{
			name:           "french is preserved case-insensitively",
			classification: &Classification{Intent: IntentCheckRate, Confidence: 0.9, Language: " FR "},
			allowed:        allowed,
			wantIntent:     IntentCheckRate,
			wantLanguage:   "fr",
		},
		{
			name:           "confidence above one is clamped",
			classification: &Classification{Intent: IntentCheckRate, Confidence: 1.7, Language: "en"},
			allowed:        allowed,
			wantIntent:     IntentCheckRate,
			wantLanguage:   "en",
			wantConfidence: 1,
		},
		{
			name:              "negative confidence is clamped",
			classification:    &Classification{Intent: IntentCheckRate, Confidence: -0.4, Language: "en"},
			allowed:           allowed,
			wantIntent:        IntentCheckRate,
			wantLanguage:      "en",
			wantClarification: true,
		},
		{
			name: "low confidence flags clarification but keeps intent",
			classification: &Classification{
				Intent:     IntentProvideInfo,
				Confidence: 0.4,
				Language:   "en",
				Entities:   Entities{Direction: stringPtr(DirectionGHToCI)},
			},
			allowed:           allowed,
			wantIntent:        IntentProvideInfo,
			wantLanguage:      "en",
			wantClarification: true,
			wantDirection:     DirectionGHToCI,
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
			if got.Entities.DirectionValue() != tt.wantDirection {
				t.Fatalf("direction = %q, want %q", got.Entities.DirectionValue(), tt.wantDirection)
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
	for _, removed := range []Intent{"start_transfer", "transfer_status"} {
		if removed.Valid() {
			t.Fatalf("removed intent %q should be invalid", removed)
		}
	}
}

func stringPtr(value string) *string { return &value }
