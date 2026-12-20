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

type TransferSender struct {
	Address      string `json:"address,omitempty"`
	MobileNumber string `json:"mobileNumber,omitempty"`
	Name         string `json:"name"`
}

type TransferBeneficiary struct {
	AccountNumber string         `json:"accountNumber"`
	Address       string         `json:"address"`
	Metadata      map[string]any `json:"metadata,omitempty"`
	Name          string         `json:"name"`
	PaymentMethod string         `json:"paymentMethod"`
}

type CreateTransferInput struct {
	Amount      decimal.Decimal     `json:"amount"`
	Beneficiary TransferBeneficiary `json:"beneficiary"`
	Direction   string              `json:"direction"`
	Identifier  string              `json:"identifier"`
	Reference   string              `json:"reference"`
	Sender      TransferSender      `json:"sender"`
}

func (input CreateTransferInput) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Amount      json.Number         `json:"amount"`
		Beneficiary TransferBeneficiary `json:"beneficiary"`
		Direction   string              `json:"direction"`
		Identifier  string              `json:"identifier"`
		Reference   string              `json:"reference"`
		Sender      TransferSender      `json:"sender"`
	}{
		Amount:      json.Number(input.Amount.String()),
		Beneficiary: input.Beneficiary,
		Direction:   input.Direction,
		Identifier:  input.Identifier,
		Reference:   input.Reference,
		Sender:      input.Sender,
	})
}

type TransferQuote struct {
	Amount          decimal.Decimal  `json:"amount"`
	Direction       string           `json:"direction"`
	ExchangeRate    *decimal.Decimal `json:"exchangeRate"`
	ExpiresAt       string           `json:"expiresAt"`
	Fee             *decimal.Decimal `json:"fee"`
	ID              string           `json:"id"`
	Identifier      string           `json:"identifier"`
	ReceiveAmount   *decimal.Decimal `json:"receiveAmount"`
	ReceiveCurrency string           `json:"receiveCurrency"`
	SendCurrency    string           `json:"sendCurrency"`
	TotalAmount     decimal.Decimal  `json:"totalAmount"`
}

type Transfer struct {
	Amount      decimal.Decimal     `json:"amount"`
	Beneficiary TransferBeneficiary `json:"beneficiary"`
	CreatedAt   string              `json:"createdAt"`
	Direction   string              `json:"direction"`
	ID          string              `json:"id"`
	Identifier  string              `json:"identifier"`
	Quote       *TransferQuote      `json:"quote"`
	Reference   string              `json:"reference"`
	Sender      TransferSender      `json:"sender"`
	Status      string              `json:"status"`
	UpdatedAt   string              `json:"updatedAt"`
}

type PaymentInstructionsInput struct {
	Direction         string `json:"direction"`
	Method            string `json:"method"`
	Identifier        string `json:"-"`
	TransferReference string `json:"-"`
}

type PaymentMethod struct {
	Alias           string `json:"alias"`
	ID              string `json:"id"`
	Name            string `json:"name"`
	ProviderID      string `json:"providerId"`
	ReferenceFormat string `json:"referenceFormat"`
	Type            string `json:"type"`
}

type PaymentInstructions struct {
	Account         string `json:"account"`
	Alias           string `json:"alias"`
	Currency        string `json:"currency"`
	Direction       string `json:"direction"`
	Method          string `json:"method"`
	ProviderName    string `json:"providerName"`
	ReferenceFormat string `json:"referenceFormat"`
	Type            string `json:"type"`
}

type PaymentMethodsFilter struct {
	Direction string `json:"direction,omitempty" example:"GHS_XOF,XOF_GHS"`
	Currency  string `json:"currency,omitempty" example:"GHS,XOF"`
}
