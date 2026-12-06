package coreapi

import (
	"encoding/json"

	"github.com/shopspring/decimal"
)

// Wire types for the separate KupaPay core API. The bot is a pass-through
// client and never derives financial values.

type Rate struct {
	ID        string          `json:"id"`
	Base      string          `json:"-"`
	Quote     string          `json:"-"`
	Direction string          `json:"direction"`
	BuyRate   decimal.Decimal `json:"buyRate"`
	MidRate   decimal.Decimal `json:"midRate"`
	SellRate  decimal.Decimal `json:"sellRate"`
	CrossRate decimal.Decimal `json:"crossRate"`
	CreatedAt string          `json:"createdAt"`
	UpdatedAt string          `json:"updatedAt"`
}

type CreateQuoteInput struct {
	Amount              decimal.Decimal `json:"amount"`
	DestinationCurrency string          `json:"destinationCcy"`
	Identifier          string          `json:"identifier"`
	SourceCurrency      string          `json:"sourceCcy"`
}

func (input CreateQuoteInput) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Amount              json.Number `json:"amount"`
		DestinationCurrency string      `json:"destinationCcy"`
		Identifier          string      `json:"identifier"`
		SourceCurrency      string      `json:"sourceCcy"`
	}{
		Amount:              json.Number(input.Amount.String()),
		DestinationCurrency: input.DestinationCurrency,
		Identifier:          input.Identifier,
		SourceCurrency:      input.SourceCurrency,
	})
}

type Quote struct {
	Amount          decimal.Decimal  `json:"amount"`
	Direction       string           `json:"direction"`
	ExchangeRate    *decimal.Decimal `json:"exchangeRate"`
	ExpiresAt       string           `json:"expiresAt"`
	Fee             *decimal.Decimal `json:"fee"`
	ID              string           `json:"id"`
	Identifier      string           `json:"identifier"`
	TotalAmount     decimal.Decimal  `json:"totalAmount"`
	ReceiveAmount   decimal.Decimal  `json:"receiveAmount,omitempty"`
	SendCurrency    string           `json:"sendCurrency,omitempty"`
	ReceiveCurrency string           `json:"receiveCurrency,omitempty"`
}
