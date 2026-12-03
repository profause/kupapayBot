package whatsapp

import (
	"context"
	"errors"

	"github.com/profause/kupapaybot/pkg/logger"
	"go.uber.org/fx"
)

// ErrDisabled is returned by the disabled sender when WhatsApp credentials are
// absent. The bot still boots (health checks, local development) but nothing is
// silently swallowed: the send job fails and is retried, then logged.
var ErrDisabled = errors.New("whatsapp channel is not configured")

type disabledSender struct{}

func (disabledSender) Send(context.Context, string, Message) error {
	return ErrDisabled
}

func (disabledSender) SendTemplate(context.Context, string, Template) error {
	return ErrDisabled
}

var Module = fx.Module("whatsapp",
	fx.Provide(NewEventStore),
	fx.Provide(NewHandler),
	fx.Provide(func(p SenderParams) (Sender, error) {
		if !p.Config.WhatsApp.Enabled() {
			if p.Logger == nil {
				p.Logger = logger.NewNop()
			}
			p.Logger.Warnw("whatsapp credentials are missing; outbound sends will fail")
			return disabledSender{}, nil
		}
		return NewSender(p)
	}),
)
