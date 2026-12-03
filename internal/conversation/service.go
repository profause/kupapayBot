package conversation

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/profause/kupapaybot/pkg/config"
	"go.uber.org/fx"
)

type service struct {
	store repository
	ttl   time.Duration
	now   func() time.Time
}

type ServiceParams struct {
	fx.In

	Store  repository
	Config *config.Config
}

func NewService(p ServiceParams) (Service, error) {
	if p.Store == nil {
		return nil, errors.New("conversation store is required")
	}
	if p.Config == nil {
		return nil, errors.New("config is required")
	}
	return &service{
		store: p.Store,
		ttl:   time.Duration(p.Config.Bot.SessionTTL) * time.Minute,
		now:   func() time.Time { return time.Now().UTC() },
	}, nil
}

func (s *service) Load(ctx context.Context, waID string) (*Conversation, error) {
	stored, err := s.store.GetByWaID(ctx, waID)
	if errors.Is(err, ErrNotFound) {
		return s.fresh(waID), nil
	}
	if err != nil {
		return nil, err
	}

	if stored.Slots == nil {
		stored.Slots = map[string]any{}
	}
	if !stored.ExpiresAt.IsZero() && s.now().After(stored.ExpiresAt) {
		stored.Step = StepIdle
		stored.ClearSlots()
		stored.ExpiresAt = s.now().Add(s.ttl)
		return s.store.Update(ctx, stored, stored.Version)
	}
	return stored, nil
}

func (s *service) Save(ctx context.Context, conversation *Conversation) (*Conversation, error) {
	if conversation == nil {
		return nil, errors.New("conversation is required")
	}
	if conversation.WaID == "" {
		return nil, errors.New("conversation wa_id is required")
	}
	if conversation.Slots == nil {
		conversation.Slots = map[string]any{}
	}
	conversation.ExpiresAt = s.now().Add(s.ttl)

	if conversation.ID == uuid.Nil {
		return s.store.Create(ctx, conversation)
	}
	return s.store.Update(ctx, conversation, conversation.Version)
}

func (s *service) Reset(ctx context.Context, conversation *Conversation) (*Conversation, error) {
	conversation.Step = StepIdle
	conversation.ClearSlots()
	return s.Save(ctx, conversation)
}

func (s *service) Forget(ctx context.Context, waID string) error {
	return s.store.DeleteByWaID(ctx, waID)
}

func (s *service) fresh(waID string) *Conversation {
	return &Conversation{
		WaID:      waID,
		Step:      StepIdle,
		Slots:     map[string]any{},
		ExpiresAt: s.now().Add(s.ttl),
	}
}
