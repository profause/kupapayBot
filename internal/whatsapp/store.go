package whatsapp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/profause/kupapaybot/pkg/database"
	"github.com/uptrace/bun"
)

// InboundEvent is the durable record of a webhook delivery. Meta retries
// aggressively, so the unique message id is the idempotency boundary: the
// second delivery of the same message id is dropped before it reaches the
// queue.
type InboundEvent struct {
	ID        uuid.UUID       `json:"id"`
	MessageID string          `json:"messageId"`
	WaID      string          `json:"waId"`
	Payload   json.RawMessage `json:"payload"`
	CreatedAt time.Time       `json:"createdAt"`
}

type InboundEventModel struct {
	bun.BaseModel `bun:"table:whatsapp_events,alias:whatsapp_event"`

	ID        uuid.UUID       `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	MessageID string          `bun:"message_id,notnull,type:varchar,unique"`
	WaID      string          `bun:"wa_id,notnull,type:varchar"`
	Payload   json.RawMessage `bun:"payload,notnull,type:jsonb"`
	CreatedAt time.Time       `bun:"created_at,type:timestamp,notnull,nullzero,default:current_timestamp"`
}

type EventStore struct {
	db *bun.DB
}

func NewEventStore(db *database.PostgresSQL) (*EventStore, error) {
	if db == nil || db.DB == nil {
		return nil, errors.New("whatsapp event database is required")
	}

	store := &EventStore{db: db.DB}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if _, err := store.db.NewCreateTable().
		Model((*InboundEventModel)(nil)).
		IfNotExists().
		Exec(ctx); err != nil {
		return nil, fmt.Errorf("create whatsapp_events table: %w", err)
	}
	return store, nil
}

// RecordInbound returns true when the message id was new. A false result means
// the webhook was a duplicate and must not be processed again.
func (s *EventStore) RecordInbound(ctx context.Context, messageID, waID string, payload []byte) (bool, error) {
	model := &InboundEventModel{
		MessageID: messageID,
		WaID:      waID,
		Payload:   json.RawMessage(payload),
	}
	result, err := s.db.NewInsert().
		Model(model).
		On("CONFLICT (message_id) DO NOTHING").
		Exec(ctx)
	if err != nil {
		return false, fmt.Errorf("record whatsapp event: %w", err)
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("record whatsapp event rows affected: %w", err)
	}
	return rows > 0, nil
}

// DeleteByMessageID compensates for a failed enqueue. Without it a 200
// acknowledgement plus a stored event would make Meta's retry a no-op, and the
// customer's message would be lost.
func (s *EventStore) DeleteByMessageID(ctx context.Context, messageID string) error {
	if _, err := s.db.NewDelete().
		Model((*InboundEventModel)(nil)).
		Where("message_id = ?", messageID).
		Exec(ctx); err != nil {
		return fmt.Errorf("delete whatsapp event: %w", err)
	}
	return nil
}
