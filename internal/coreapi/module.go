package coreapi

import "go.uber.org/fx"

var Module = fx.Module("coreapi",
	fx.Provide(New),
)
