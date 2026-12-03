package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/profause/kupapaybot/internal/queue"
	"github.com/profause/kupapaybot/internal/whatsapp"
	"github.com/profause/kupapaybot/pkg/logger"
	"go.uber.org/fx"
)

// Processor is the queue worker for the bot. Inbound jobs run the conversation
// engine; outbound jobs deliver the resulting WhatsApp messages. Both are keyed
// by sender, so a customer's messages are handled strictly in order.
type Processor struct {
	service Service
	sender  whatsapp.Sender
	log     *logger.Logger
}

type ProcessorParams struct {
	fx.In

	Service Service
	Sender  whatsapp.Sender
	Logger  *logger.Logger
}

func NewProcessor(p ProcessorParams) (*Processor, error) {
	if p.Service == nil {
		return nil, errors.New("chat service is required")
	}
	if p.Sender == nil {
		return nil, errors.New("whatsapp sender is required")
	}
	if p.Logger == nil {
		p.Logger = logger.NewNop()
	}
	return &Processor{service: p.Service, sender: p.Sender, log: p.Logger}, nil
}

var _ queue.Processor = (*Processor)(nil)
var _ queue.KeyedProcessor = (*Processor)(nil)

func (p *Processor) Process(ctx context.Context, job *queue.Job) error {
	switch job.Kind {
	case queue.KindInboundMessage:
		var inbound queue.InboundMessage
		if err := json.Unmarshal(job.Payload, &inbound); err != nil {
			return fmt.Errorf("decode inbound message: %w", err)
		}
		return p.service.Handle(ctx, inbound)

	case queue.KindOutboundMessage:
		var outbound queue.OutboundMessage
		if err := json.Unmarshal(job.Payload, &outbound); err != nil {
			return fmt.Errorf("decode outbound message: %w", err)
		}
		return p.deliver(ctx, outbound)

	default:
		return fmt.Errorf("unsupported job kind %q", job.Kind)
	}
}

func (p *Processor) LockKey(job *queue.Job) string {
	switch job.Kind {
	case queue.KindInboundMessage:
		var inbound queue.InboundMessage
		if err := json.Unmarshal(job.Payload, &inbound); err == nil {
			return inbound.WaID
		}
	case queue.KindOutboundMessage:
		var outbound queue.OutboundMessage
		if err := json.Unmarshal(job.Payload, &outbound); err == nil {
			return outbound.WaID
		}
	}
	return ""
}

func (p *Processor) deliver(ctx context.Context, outbound queue.OutboundMessage) error {
	if outbound.WaID == "" {
		return errors.New("outbound message has no recipient")
	}

	if outbound.TemplateName != "" {
		return p.sender.SendTemplate(ctx, outbound.WaID, whatsapp.Template{
			Name:     outbound.TemplateName,
			Language: outbound.TemplateLanguage,
			Params:   outbound.TemplateParams,
		})
	}

	message := whatsapp.Message{Body: outbound.Body}
	for _, item := range outbound.Buttons {
		message.Buttons = append(message.Buttons, whatsapp.Button{ID: item.ID, Title: item.Title})
	}
	for _, section := range outbound.Sections {
		converted := whatsapp.Section{Title: section.Title}
		for _, row := range section.Rows {
			converted.Rows = append(converted.Rows, whatsapp.Button{ID: row.ID, Title: row.Title})
		}
		message.Sections = append(message.Sections, converted)
	}

	if err := p.sender.Send(ctx, outbound.WaID, message); err != nil {
		p.log.Errorw("whatsapp delivery failed", "wa_id", outbound.WaID, "error", err)
		return err
	}
	return nil
}
