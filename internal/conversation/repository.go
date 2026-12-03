package conversation

import "context"

type repository interface {
	GetByWaID(ctx context.Context, waID string) (*Conversation, error)
	Create(ctx context.Context, conversation *Conversation) (*Conversation, error)
	Update(ctx context.Context, conversation *Conversation, expectedVersion int64) (*Conversation, error)
	DeleteByWaID(ctx context.Context, waID string) error
}

var _ repository = (*Store)(nil)

type Service interface {
	// Load returns the stored conversation, or a fresh IDLE one when the
	// sender has never been seen. Expired conversations are reset in place.
	Load(ctx context.Context, waID string) (*Conversation, error)
	// Save persists the conversation, creating it on first write.
	Save(ctx context.Context, conversation *Conversation) (*Conversation, error)
	// Reset returns the conversation to IDLE with no slots.
	Reset(ctx context.Context, conversation *Conversation) (*Conversation, error)
	// Forget deletes the conversation (support/erasure path).
	Forget(ctx context.Context, waID string) error
}

var _ Service = (*service)(nil)
