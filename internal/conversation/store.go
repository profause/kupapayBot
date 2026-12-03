package conversation

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/profause/kupapaybot/pkg/database"
	"github.com/uptrace/bun"
)

var (
	ErrNotFound = errors.New("conversation not found")
	ErrConflict = errors.New("conversation was modified concurrently")
)

type Store struct {
	db *bun.DB
}

func NewStore(db *database.PostgresSQL) (*Store, error) {
	if db == nil || db.DB == nil {
		return nil, errors.New("conversation database is required")
	}

	store := &Store{db: db.DB}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if _, err := store.db.NewCreateTable().
		Model((*ConversationModel)(nil)).
		IfNotExists().
		Exec(ctx); err != nil {
		return nil, fmt.Errorf("create conversations table: %w", err)
	}
	return store, nil
}

func (s *Store) GetByWaID(ctx context.Context, waID string) (*Conversation, error) {
	model := new(ConversationModel)
	err := s.db.NewSelect().
		Model(model).
		Where("conversation.wa_id = ?", waID).
		Scan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("select conversation: %w", err)
	}
	return model.toConversation(), nil
}

func (s *Store) Create(ctx context.Context, conversation *Conversation) (*Conversation, error) {
	model := conversationToModel(conversation)
	if model.ID == uuid.Nil {
		model.ID = uuid.New()
	}
	if model.Version == 0 {
		model.Version = 1
	}
	if _, err := s.db.NewInsert().Model(model).Exec(ctx); err != nil {
		if isUniqueViolation(err) {
			return nil, ErrConflict
		}
		return nil, fmt.Errorf("insert conversation: %w", err)
	}
	return model.toConversation(), nil
}

// Update uses the version column as an optimistic lock: two workers handling
// the same sender cannot silently overwrite each other's slots.
func (s *Store) Update(ctx context.Context, conversation *Conversation, expectedVersion int64) (*Conversation, error) {
	model := conversationToModel(conversation)

	result, err := s.db.NewUpdate().
		Model((*ConversationModel)(nil)).
		Set("step = ?", model.Step).
		Set("slots = ?", model.Slots).
		Set("expires_at = ?", model.ExpiresAt).
		Set("version = version + 1").
		Set("updated_at = current_timestamp").
		Where("wa_id = ?", model.WaID).
		Where("version = ?", expectedVersion).
		Exec(ctx)
	if err != nil {
		return nil, fmt.Errorf("update conversation: %w", err)
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return nil, fmt.Errorf("get updated conversation rows affected: %w", err)
	}
	if rows == 0 {
		return nil, ErrConflict
	}

	updated := *model
	updated.Version = expectedVersion + 1
	updated.UpdatedAt = time.Now().UTC()
	return updated.toConversation(), nil
}

func (s *Store) DeleteByWaID(ctx context.Context, waID string) error {
	if _, err := s.db.NewDelete().
		Model((*ConversationModel)(nil)).
		Where("wa_id = ?", waID).
		Exec(ctx); err != nil {
		return fmt.Errorf("delete conversation: %w", err)
	}
	return nil
}

// isUniqueViolation detects PostgreSQL 23505 without importing the driver's
// error type into every store.
func isUniqueViolation(err error) bool {
	var pgErr interface{ Field(byte) string }
	if errors.As(err, &pgErr) {
		return pgErr.Field('C') == "23505"
	}
	return false
}
