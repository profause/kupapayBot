package conversation

import (
	"time"

	"github.com/google/uuid"
	"github.com/uptrace/bun"
)

// Step values are owned by the chatbot state machine, but persisted here.
const (
	StepIdle = "IDLE"
)

// Conversation is the bot's only durable conversational state. It holds no
// money and no financial authority: slots are render inputs and reference ids
// returned by the core API.
type Conversation struct {
	ID        uuid.UUID      `json:"id"`
	WaID      string         `json:"waId"`
	Step      string         `json:"step"`
	Slots     map[string]any `json:"slots"`
	Version   int64          `json:"version"`
	ExpiresAt time.Time      `json:"expiresAt"`
	CreatedAt time.Time      `json:"createdAt"`
	UpdatedAt time.Time      `json:"updatedAt"`
}

type ConversationModel struct {
	bun.BaseModel `bun:"table:conversations,alias:conversation"`

	ID        uuid.UUID      `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	WaID      string         `bun:"wa_id,notnull,type:varchar,unique"`
	Step      string         `bun:"step,notnull,type:varchar"`
	Slots     map[string]any `bun:"slots,type:jsonb"`
	Version   int64          `bun:"version,notnull,default:1"`
	ExpiresAt time.Time      `bun:"expires_at,type:timestamp,notnull"`
	CreatedAt time.Time      `bun:"created_at,type:timestamp,notnull,nullzero,default:current_timestamp"`
	UpdatedAt time.Time      `bun:"updated_at,type:timestamp,notnull,nullzero,default:current_timestamp"`
}

func (m *ConversationModel) toConversation() *Conversation {
	slots := m.Slots
	if slots == nil {
		slots = map[string]any{}
	}
	return &Conversation{
		ID:        m.ID,
		WaID:      m.WaID,
		Step:      m.Step,
		Slots:     slots,
		Version:   m.Version,
		ExpiresAt: m.ExpiresAt,
		CreatedAt: m.CreatedAt,
		UpdatedAt: m.UpdatedAt,
	}
}

func conversationToModel(c *Conversation) *ConversationModel {
	slots := c.Slots
	if slots == nil {
		slots = map[string]any{}
	}
	return &ConversationModel{
		ID:        c.ID,
		WaID:      c.WaID,
		Step:      c.Step,
		Slots:     slots,
		Version:   c.Version,
		ExpiresAt: c.ExpiresAt,
	}
}

// GetString reads a string slot without panicking on type drift.
func (c *Conversation) GetString(key string) string {
	if c.Slots == nil {
		return ""
	}
	value, _ := c.Slots[key].(string)
	return value
}

// SetString writes a string slot, creating the map when needed.
func (c *Conversation) SetString(key, value string) {
	if c.Slots == nil {
		c.Slots = map[string]any{}
	}
	c.Slots[key] = value
}

// ClearSlots drops every collected slot. Called when a flow ends or restarts.
func (c *Conversation) ClearSlots() {
	c.Slots = map[string]any{}
}
