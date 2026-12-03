package fx_test

import (
	"testing"

	"github.com/profause/kupapaybot/internal/fx"
	uberfx "go.uber.org/fx"
)

func TestAppModuleDependenciesAreResolvable(t *testing.T) {
	if err := uberfx.ValidateApp(fx.AppModule); err != nil {
		t.Fatalf("ValidateApp() error = %v", err)
	}
}
