package conversation

import "go.uber.org/fx"

var Module = fx.Module("conversation",
	fx.Provide(NewStore),
	fx.Provide(func(store *Store) repository { return store }),
	fx.Provide(NewService),
)
