package chat

import (
	"github.com/profause/kupapaybot/internal/queue"
	"github.com/profause/kupapaybot/internal/transferroute"
	"go.uber.org/fx"
)

var Module = fx.Module("chat",
	fx.Provide(func(store *transferroute.Store) RouteStore { return store }),
	fx.Provide(func(store *queue.Store) Enqueuer { return store }),
	fx.Provide(NewService),
	fx.Provide(NewProcessor),
	fx.Provide(func(p *Processor) queue.Processor { return p }),
)
