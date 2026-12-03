package whatsapp

import (
	"context"
	"strconv"
	"strings"
	"time"
)

// Button is a reply button or an interactive-list row.
type Button struct {
	ID    string
	Title string
}

// Section is an interactive list section. Lists allow up to 10 rows, which is
// how the bot offers all five payout methods without a second question.
type Section struct {
	Title string
	Rows  []Button
}

type Message struct {
	Body     string
	Buttons  []Button
	Sections []Section
}

type Sender interface {
	Send(ctx context.Context, waID string, message Message) error
	SendTemplate(ctx context.Context, waID string, template Template) error
}

// Webhook is the Meta Cloud API inbound envelope. Only the fields the bot acts
// on are modelled; the full payload is persisted for audit.
type Webhook struct {
	Object string  `json:"object"`
	Entry  []Entry `json:"entry"`
}

type Entry struct {
	ID      string   `json:"id"`
	Changes []Change `json:"changes"`
}

type Change struct {
	Field string      `json:"field"`
	Value ChangeValue `json:"value"`
}

type ChangeValue struct {
	MessagingProduct string           `json:"messaging_product"`
	Metadata         Metadata         `json:"metadata"`
	Contacts         []Contact        `json:"contacts"`
	Messages         []InboundMessage `json:"messages"`
	Statuses         []Status         `json:"statuses"`
}

type Metadata struct {
	DisplayPhoneNumber string `json:"display_phone_number"`
	PhoneNumberID      string `json:"phone_number_id"`
}

type Contact struct {
	WaID    string `json:"wa_id"`
	Profile struct {
		Name string `json:"name"`
	} `json:"profile"`
}

type InboundMessage struct {
	From        string       `json:"from"`
	ID          string       `json:"id"`
	Timestamp   string       `json:"timestamp"`
	Type        string       `json:"type"`
	Text        *TextBody    `json:"text,omitempty"`
	Interactive *Interactive `json:"interactive,omitempty"`
	Button      *ButtonReply `json:"button,omitempty"`
}

type TextBody struct {
	Body string `json:"body"`
}

type Interactive struct {
	Type        string       `json:"type"`
	ButtonReply *ReplyOption `json:"button_reply,omitempty"`
	ListReply   *ReplyOption `json:"list_reply,omitempty"`
}

type ReplyOption struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

type ButtonReply struct {
	Payload string `json:"payload"`
	Text    string `json:"text"`
}

type Status struct {
	ID          string `json:"id"`
	Status      string `json:"status"`
	Timestamp   string `json:"timestamp"`
	RecipientID string `json:"recipient_id"`
	Errors      []struct {
		Code    int    `json:"code"`
		Title   string `json:"title"`
		Message string `json:"message"`
	} `json:"errors,omitempty"`
}

// Inbound is the normalised message the rest of the bot understands. Every
// channel-specific shape stops here.
type Inbound struct {
	MessageID     string
	WaID          string
	Text          string
	InteractiveID string
	Timestamp     time.Time
}

func (m InboundMessage) toInbound() Inbound {
	inbound := Inbound{
		MessageID: m.ID,
		WaID:      m.From,
		Text:      strings.TrimSpace(m.textBody()),
		Timestamp: parseTimestamp(m.Timestamp),
	}
	if m.Interactive != nil {
		if m.Interactive.ButtonReply != nil {
			inbound.InteractiveID = m.Interactive.ButtonReply.ID
			if inbound.Text == "" {
				inbound.Text = m.Interactive.ButtonReply.Title
			}
		}
		if m.Interactive.ListReply != nil {
			inbound.InteractiveID = m.Interactive.ListReply.ID
			if inbound.Text == "" {
				inbound.Text = m.Interactive.ListReply.Title
			}
		}
	}
	if m.Button != nil {
		inbound.InteractiveID = m.Button.Payload
		if inbound.Text == "" {
			inbound.Text = m.Button.Text
		}
	}
	return inbound
}

func (m InboundMessage) textBody() string {
	if m.Text == nil {
		return ""
	}
	return m.Text.Body
}

func parseTimestamp(raw string) time.Time {
	seconds, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil || seconds <= 0 {
		return time.Now().UTC()
	}
	return time.Unix(seconds, 0).UTC()
}
