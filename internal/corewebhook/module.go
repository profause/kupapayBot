package corewebhook

import "go.uber.org/fx"

var Module = fx.Module("corewebhook",
	fx.Provide(NewHandler),
)
