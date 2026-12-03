package coreapi

import (
	"time"

	"github.com/shopspring/decimal"
)

// Wire types for the separate KupaPay core API. The bot is a pure pass-through
// client: it never derives a rate, fee, amount or status, it only renders what
// this service returns.

type Rate struct {
	Base      string          `json:"base"`
	Quote     string          `json:"quote"`
	Rate      decimal.Decimal `json:"rate"`
	Source    string          `json:"source,omitempty"`
	AsOf      time.Time       `json:"as_of"`
	ExpiresAt *time.Time      `json:"expires_at,omitempty"`
}

type CreateOfferInput struct {
	SourceCurrency      string          `json:"source_currency"`
	DestinationCurrency string          `json:"destination_currency"`
	Amount              decimal.Decimal `json:"amount"`
	PayoutMethod        *string         `json:"payout_method"`
}

// Offer is the immutable, expiring quote produced by the core API. Every
// financial field here is a snapshot; the bot must not recalculate any of it.
type Offer struct {
	ID                  string          `json:"id"`
	Reference           string          `json:"reference"`
	SourceCurrency      string          `json:"source_currency"`
	DestinationCurrency string          `json:"destination_currency"`
	SourceAmount        decimal.Decimal `json:"source_amount"`
	ExchangeRate        decimal.Decimal `json:"exchange_rate"`
	DestinationAmount   decimal.Decimal `json:"destination_amount"`
	TransferFee         decimal.Decimal `json:"transfer_fee"`
	FeeCurrency         string          `json:"fee_currency"`
	TotalPayable        decimal.Decimal `json:"total_payable"`
	PayoutMethod        *string         `json:"payout_method"`
	Status              string          `json:"status"`
	ExpiresAt           time.Time       `json:"expires_at"`
}

type Beneficiary struct {
	Name         string `json:"name"`
	Phone        string `json:"phone"`
	PayoutMethod string `json:"payout_method"`
	Country      string `json:"country"`
}

type CreateTransferInput struct {
	OfferID         string       `json:"offer_id"`
	ClientReference string       `json:"client_reference"`
	Beneficiary     *Beneficiary `json:"beneficiary,omitempty"`
}

type PaymentInstructions struct {
	Reference     string          `json:"reference"`
	Amount        decimal.Decimal `json:"amount"`
	Currency      string          `json:"currency"`
	Channel       string          `json:"channel"`
	AccountName   string          `json:"account_name"`
	AccountNumber string          `json:"account_number"`
	ExpiresAt     *time.Time      `json:"expires_at,omitempty"`
}

type Transfer struct {
	ID                  string               `json:"id"`
	Reference           string               `json:"reference"`
	Status              string               `json:"status"`
	SourceCurrency      string               `json:"source_currency"`
	DestinationCurrency string               `json:"destination_currency"`
	SourceAmount        decimal.Decimal      `json:"source_amount"`
	DestinationAmount   decimal.Decimal      `json:"destination_amount"`
	PayoutMethod        string               `json:"payout_method"`
	Beneficiary         *Beneficiary         `json:"beneficiary,omitempty"`
	PaymentInstructions *PaymentInstructions `json:"payment_instructions,omitempty"`
	CreatedAt           time.Time            `json:"created_at"`
	UpdatedAt           time.Time            `json:"updated_at"`
}

// Offer statuses owned by the core API.
const (
	OfferStatusActive  = "ACTIVE"
	OfferStatusUsed    = "USED"
	OfferStatusExpired = "EXPIRED"
)

// Transfer statuses owned by the core API.
const (
	TransferAwaitingPayment  = "AWAITING_PAYMENT"
	TransferPaymentReceived  = "PAYMENT_RECEIVED"
	TransferProcessing       = "PROCESSING"
	TransferPayoutProcessing = "PAYOUT_PROCESSING"
	TransferCompleted        = "COMPLETED"
	TransferFailed           = "FAILED"
	TransferCancelled        = "CANCELLED"
	TransferRefunded         = "REFUNDED"
)
