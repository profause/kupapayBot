package main

import (
	"fmt"

	"github.com/joho/godotenv"
	"github.com/profause/kupapaybot/internal/fx"
	"github.com/shopspring/decimal"
	uberfx "go.uber.org/fx"
)

// @title KupaPay WhatsApp Bot
// @version 1.0
// @description WhatsApp channel and conversation engine for KupaPay. It owns no financial state; rates, offers, transfers and payments come from the core API.
// @BasePath /
func main() {
	configureDecimalJSON()

	if err := godotenv.Load(); err != nil {
		fmt.Println(".env not found")
	}

	app := uberfx.New(
		fx.AppModule,
		uberfx.Provide(registerRoutes),
		uberfx.Invoke(startServer),
	)
	app.Run()
}

// configureDecimalJSON makes shopspring/decimal marshal as a JSON number. The
// core API is the only place that produces money, but the bot must not alter
// the wire representation when it decodes and re-encodes values.
func configureDecimalJSON() {
	decimal.MarshalJSONWithoutQuotes = true
}
