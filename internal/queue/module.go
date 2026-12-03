package queue

import "go.uber.org/fx"

var Module = fx.Module("queue",
	fx.Provide(NewStore),
	fx.Provide(NewRunner),
	// The runner registers its lifecycle hook in the constructor, so it must be
	// instantiated at startup even though nothing else depends on it.
	fx.Invoke(func(*Runner) {}),
)
