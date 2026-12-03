package intent

import (
	"context"
	"errors"
	"strings"

	"github.com/profause/kupapaybot/pkg/config"
	"github.com/profause/kupapaybot/pkg/logger"
	"go.uber.org/fx"
)

type service struct {
	client        *modelClient
	apiKey        string
	minConfidence float64
	log           *logger.Logger
}

type ServiceParams struct {
	fx.In

	Config *config.Config
	Logger *logger.Logger
}

func NewService(p ServiceParams) (Resolver, error) {
	if p.Config == nil {
		return nil, errors.New("config is required")
	}
	if p.Logger == nil {
		p.Logger = logger.NewNop()
	}

	client, err := newModelClient(p.Config)
	if err != nil {
		return nil, err
	}

	if strings.TrimSpace(p.Config.AI.APIKey) == "" {
		p.Logger.Warnw("intent model api key is empty; falling back to deterministic menus")
	}

	minConfidence := p.Config.AI.MinConfidence
	if minConfidence <= 0 || minConfidence > 1 {
		minConfidence = 0.75
	}

	return &service{
		client:        client,
		apiKey:        p.Config.AI.APIKey,
		minConfidence: minConfidence,
		log:           p.Logger,
	}, nil
}

func (s *service) Classify(ctx context.Context, request Request) (*Classification, error) {
	// No key means no NLU. Returning a clarification request is safer than
	// guessing, and keeps local development (and tests) fully deterministic.
	if strings.TrimSpace(s.apiKey) == "" {
		return s.clarify("en"), nil
	}

	allowed := request.Allowed
	if len(allowed) == 0 {
		allowed = append(AllIntents(), AlwaysAllowed()...)
	}
	request.Allowed = allowed

	classification, err := s.client.classify(ctx, request, s.apiKey)
	if err != nil {
		return nil, err
	}
	return s.normalize(classification, allowed), nil
}

// normalize is the trust boundary between the model and the rest of the bot.
// Anything the model returns that is not explicitly permitted becomes unknown.
func (s *service) normalize(classification *Classification, allowed []Intent) *Classification {
	if classification == nil {
		return s.clarify("en")
	}

	language := strings.ToLower(strings.TrimSpace(classification.Language))
	if language != "fr" {
		language = "en"
	}
	classification.Language = language

	if !classification.Intent.Valid() || !containsIntent(allowed, classification.Intent) {
		if !isAlwaysAllowed(classification.Intent) {
			return s.clarify(language)
		}
	}

	if classification.Confidence < 0 {
		classification.Confidence = 0
	}
	if classification.Confidence > 1 {
		classification.Confidence = 1
	}
	if classification.Confidence < s.minConfidence {
		classification.NeedsClarification = true
	}

	return classification
}

func (s *service) clarify(language string) *Classification {
	return &Classification{
		Intent:             IntentUnknown,
		Confidence:         0,
		Language:           language,
		MissingSlots:       []string{},
		NeedsClarification: true,
	}
}

func containsIntent(values []Intent, target Intent) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func isAlwaysAllowed(value Intent) bool {
	for _, allowed := range AlwaysAllowed() {
		if value == allowed {
			return true
		}
	}
	return false
}
