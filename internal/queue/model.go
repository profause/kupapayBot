package queue

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"github.com/uptrace/bun"
)

type Kind string

const (
	KindInboundMessage  Kind = "inbound_message"
	KindOutboundMessage Kind = "outbound_message"
)

const (
	StatusPending = "PENDING"
	StatusRunning = "RUNNING"
	StatusDone    = "DONE"
	StatusFailed  = "FAILED"
)

// InboundMessage is the payload of a KindInboundMessage job. It is the only
// thing the webhook hands to the worker.
type InboundMessage struct {
	MessageID     string    `json:"messageId"`
	WaID          string    `json:"waId"`
	Text          string    `json:"text"`
	InteractiveID string    `json:"interactiveId,omitempty"`
	Timestamp     time.Time `json:"timestamp"`
}

// OutboundButton mirrors a WhatsApp reply button without importing the channel
// package (the channel imports this one, so the dependency has to point here).
type OutboundButton struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

// OutboundSection is an interactive list section. Lists are used when more
// than three choices exist (payout methods), where reply buttons are capped.
type OutboundSection struct {
	Title string           `json:"title"`
	Rows  []OutboundButton `json:"rows"`
}

// OutboundMessage is the payload of a KindOutboundMessage job. Treating the
// queue as the outbox means a reply survives a crash between "conversation
// saved" and "message delivered", and a Graph API 5xx is retried instead of
// losing the reply.
type OutboundMessage struct {
	WaID             string            `json:"waId"`
	Body             string            `json:"body,omitempty"`
	Buttons          []OutboundButton  `json:"buttons,omitempty"`
	Sections         []OutboundSection `json:"sections,omitempty"`
	TemplateName     string            `json:"templateName,omitempty"`
	TemplateLanguage string            `json:"templateLanguage,omitempty"`
	TemplateParams   []string          `json:"templateParams,omitempty"`
}

// Job is a claimed unit of work.
type Job struct {
	ID          uuid.UUID       `json:"id"`
	Kind        Kind            `json:"kind"`
	Payload     json.RawMessage `json:"payload"`
	Attempts    int             `json:"attempts"`
	MaxAttempts int             `json:"maxAttempts"`
}

type JobModel struct {
	bun.BaseModel `bun:"table:jobs,alias:job"`

	ID          uuid.UUID       `bun:"id,pk,type:uuid,default:gen_random_uuid()"`
	Kind        string          `bun:"kind,notnull,type:varchar"`
	Payload     json.RawMessage `bun:"payload,notnull,type:jsonb"`
	Status      string          `bun:"status,notnull,type:varchar"`
	Attempts    int             `bun:"attempts,notnull,default:0"`
	MaxAttempts int             `bun:"max_attempts,notnull,default:5"`
	RunAt       time.Time       `bun:"run_at,type:timestamp,notnull"`
	LockedAt    *time.Time      `bun:"locked_at,type:timestamp,nullzero"`
	LastError   string          `bun:"last_error,type:text"`
	CreatedAt   time.Time       `bun:"created_at,type:timestamp,notnull,nullzero,default:current_timestamp"`
	UpdatedAt   time.Time       `bun:"updated_at,type:timestamp,notnull,nullzero,default:current_timestamp"`
}

func (m *JobModel) toJob() *Job {
	return &Job{
		ID:          m.ID,
		Kind:        Kind(m.Kind),
		Payload:     m.Payload,
		Attempts:    m.Attempts,
		MaxAttempts: m.MaxAttempts,
	}
}
