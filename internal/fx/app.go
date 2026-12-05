package fx

import (
	"github.com/profause/kupapaybot/internal/chat"
	"github.com/profause/kupapaybot/internal/conversation"
	"github.com/profause/kupapaybot/internal/coreapi"
	"github.com/profause/kupapaybot/internal/corewebhook"
	"github.com/profause/kupapaybot/internal/intent"
	"github.com/profause/kupapaybot/internal/mcpserver"
	"github.com/profause/kupapaybot/internal/queue"
	"github.com/profause/kupapaybot/internal/transferroute"
	"github.com/profause/kupapaybot/internal/whatsapp"
	"go.uber.org/fx"
)

var AppModule = fx.Module("app",
	InfraModule,
	conversation.Module,
	queue.Module,
	transferroute.Module,
	intent.Module,
	coreapi.Module,
	mcpserver.Module,
	chat.Module,
	whatsapp.Module,
	corewebhook.Module,
)
