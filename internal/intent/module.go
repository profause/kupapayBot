package intent

import "go.uber.org/fx"

var Module = fx.Module("intent",
	fx.Provide(NewService),
)
