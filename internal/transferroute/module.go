package transferroute

import "go.uber.org/fx"

var Module = fx.Module("transferroute",
	fx.Provide(NewStore),
)
