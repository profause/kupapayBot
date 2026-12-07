package mcpserver

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/gofiber/fiber/v3/middleware/adaptor"
	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/profause/kupapaybot/internal/coreapi"
	"github.com/profause/kupapaybot/pkg/config"
	"github.com/profause/kupapaybot/pkg/logger"
	"github.com/profause/kupapaybot/pkg/routing"
	"github.com/shopspring/decimal"
	"go.uber.org/fx"
)

type Handler struct {
	apiKey   string
	core     coreapi.Client
	server   *mcp.Server
	protocol http.Handler
	log      *logger.Logger
}

type HandlerParams struct {
	fx.In

	Config *config.Config
	Core   coreapi.Client
	Logger *logger.Logger
}

func NewHandler(p HandlerParams) (*Handler, error) {
	if p.Config == nil {
		return nil, errors.New("config is required")
	}
	if p.Core == nil {
		return nil, errors.New("core api client is required")
	}
	if p.Logger == nil {
		p.Logger = logger.NewNop()
	}

	h := &Handler{
		apiKey: strings.TrimSpace(p.Config.MCP.APIKey),
		core:   p.Core,
		log:    p.Logger,
	}
	h.server = mcp.NewServer(&mcp.Implementation{
		Name:    "kupapaybot",
		Version: "1.0.0",
	}, nil)
	mcp.AddTool(h.server, &mcp.Tool{
		Name:        "get_exchange_rate",
		Title:       "Get KupaPay exchange rate",
		Description: "Fetch the current buy, mid, sell, and cross rates from KupaPay. Supported pairs are GHS to XOF and XOF to GHS. Return the rates exactly as provided; do not calculate or infer financial values.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"base": map[string]any{
					"type":        "string",
					"enum":        []string{"GHS", "XOF"},
					"description": "Currency being converted from.",
				},
				"quote": map[string]any{
					"type":        "string",
					"enum":        []string{"GHS", "XOF"},
					"description": "Currency being converted to.",
				},
			},
			"required":             []string{"base", "quote"},
			"additionalProperties": false,
		},
	}, h.getExchangeRate)
	mcp.AddTool(h.server, &mcp.Tool{
		Name:        "list_payment_methods",
		Title:       "List KupaPay payment methods",
		Description: "Fetch the simplified payment-method list from KupaPay. Return only methods supplied by the Core API. The list is not direction-specific; do not promise a method works for a transfer direction until the Core API confirms it.",
		InputSchema: map[string]any{
			"type":                 "object",
			"properties":           map[string]any{},
			"additionalProperties": false,
		},
	}, h.listPaymentMethods)
	mcp.AddTool(h.server, &mcp.Tool{
		Name:        "create_quote",
		Title:       "Create a KupaPay exchange quote",
		Description: "Request a KupaPay quote for GHS/XOF or XOF/GHS. This creates a quote only; it does not initiate a transfer. Use the current WhatsApp sender ID as identifier. Return only the quote fields supplied by KupaPay; do not calculate a recipient amount or infer a fee currency.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"amount": map[string]any{
					"type":        "string",
					"description": "Positive decimal amount in the source currency.",
				},
				"source_currency": map[string]any{
					"type":        "string",
					"enum":        []string{"GHS", "XOF"},
					"description": "Currency the customer is sending.",
				},
				"destination_currency": map[string]any{
					"type":        "string",
					"enum":        []string{"GHS", "XOF"},
					"description": "Currency the customer is receiving.",
				},
				"identifier": map[string]any{
					"type":        "string",
					"description": "WhatsApp sender ID (wa_id) from trusted conversation metadata; never ask the customer to supply or invent this value.",
				},
			},
			"required":             []string{"amount", "source_currency", "destination_currency", "identifier"},
			"additionalProperties": false,
		},
	}, h.createQuote)
	mcp.AddTool(h.server, &mcp.Tool{
		Name:        "list_transfers",
		Title:       "List the current customer's KupaPay transfers",
		Description: "Retrieve transfers and return only records whose identifier exactly matches the current WhatsApp sender ID (wa_id). Never use another customer's identifier.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"identifier": map[string]any{
					"type":        "string",
					"description": "Current WhatsApp sender ID (wa_id) from trusted conversation metadata.",
				},
			},
			"required":             []string{"identifier"},
			"additionalProperties": false,
		},
	}, h.listTransfers)
	mcp.AddTool(h.server, &mcp.Tool{
		Name:        "create_transfer",
		Title:       "Create a KupaPay transfer",
		Description: "Create a transfer only after the customer explicitly confirms the complete transfer summary. A transfer starts in DRAFT. The server generates a stable reference and idempotency key. Use the current WhatsApp sender ID as identifier. Never set confirmed=true based on implied consent or before showing the final summary.",
		InputSchema: transferInputSchema(),
	}, h.createTransfer)
	mcp.AddTool(h.server, &mcp.Tool{
		Name:        "get_payment_instructions",
		Title:       "Get KupaPay payment instructions",
		Description: "Fetch the payment account and method details for a transfer that exists in DRAFT or AWAITING_PAYMENT. The server verifies the transfer reference and current WhatsApp identifier. These instructions do not confirm payment.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"direction": map[string]any{
					"type":        "string",
					"enum":        []string{"GHS_XOF", "XOF_GHS"},
					"description": "Transfer direction.",
				},
				"method": map[string]any{
					"type":        "string",
					"maxLength":   128,
					"description": "Payment method ID, alias, or name.",
				},
				"identifier": map[string]any{
					"type":        "string",
					"description": "Current WhatsApp sender ID (wa_id) from trusted conversation metadata.",
				},
				"transfer_reference": map[string]any{
					"type":        "string",
					"description": "Reference returned by create_transfer.",
				},
			},
			"required":             []string{"direction", "method", "identifier", "transfer_reference"},
			"additionalProperties": false,
		},
	}, h.getPaymentInstructions)

	streamable := mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return h.server },
		&mcp.StreamableHTTPOptions{
			JSONResponse: true,
		},
	)
	h.protocol = streamable

	if h.apiKey == "" {
		h.log.Warnw("MCP endpoint disabled because MCP_API_KEY is empty")
	}
	return h, nil
}

var _ routing.Mountable = (*Handler)(nil)
var _ http.Handler = (*Handler)(nil)

func (h *Handler) Mount(s *routing.Surfaces) {
	s.Public.All("/mcp", adaptor.HTTPHandlerWithContext(h))
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if h.apiKey == "" {
		http.Error(w, "MCP endpoint disabled", http.StatusServiceUnavailable)
		return
	}
	if !authorized(r.Header.Get("Authorization"), h.apiKey) {
		w.Header().Set("WWW-Authenticate", `Bearer realm="KupaPay MCP"`)
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	h.protocol.ServeHTTP(w, r)
}

type rateInput struct {
	Base  string `json:"base" jsonschema:"base currency code; supported codes are GHS and XOF"`
	Quote string `json:"quote" jsonschema:"quote currency code; supported codes are GHS and XOF"`
}

type rateOutput struct {
	Base      string `json:"base"`
	Quote     string `json:"quote"`
	Direction string `json:"direction"`
	BuyRate   string `json:"buy_rate" jsonschema:"exact decimal buy rate as returned by KupaPay"`
	MidRate   string `json:"mid_rate" jsonschema:"exact decimal mid rate as returned by KupaPay"`
	SellRate  string `json:"sell_rate" jsonschema:"exact decimal sell rate as returned by KupaPay"`
	CrossRate string `json:"cross_rate" jsonschema:"exact decimal cross rate as returned by KupaPay"`
	CreatedAt string `json:"created_at,omitempty"`
	UpdatedAt string `json:"updated_at,omitempty"`
}

type quoteInput struct {
	Amount              string `json:"amount" jsonschema:"positive decimal amount in the source currency"`
	SourceCurrency      string `json:"source_currency" jsonschema:"source currency code; supported codes are GHS and XOF"`
	DestinationCurrency string `json:"destination_currency" jsonschema:"destination currency code; supported codes are GHS and XOF"`
	Identifier          string `json:"identifier" jsonschema:"WhatsApp sender ID from trusted conversation metadata"`
}

type quoteOutput struct {
	ID                  string  `json:"id,omitempty"`
	Amount              string  `json:"amount"`
	SourceCurrency      string  `json:"source_currency"`
	DestinationCurrency string  `json:"destination_currency"`
	Direction           string  `json:"direction,omitempty"`
	ExchangeRate        *string `json:"exchange_rate,omitempty"`
	Fee                 *string `json:"fee,omitempty"`
	ExpiresAt           string  `json:"expires_at,omitempty"`
	TotalAmount         *string `json:"total_amount,omitempty"`
	ReceiveAmount       *string `json:"receive_amount,omitempty"`
	SendCurrency        string  `json:"send_currency,omitempty"`
	ReceiveCurrency     string  `json:"receive_currency,omitempty"`
}

type listTransfersInput struct {
	Identifier string `json:"identifier" jsonschema:"current WhatsApp sender ID from trusted conversation metadata"`
}

type transferSummary struct {
	ID              string  `json:"id,omitempty"`
	Reference       string  `json:"reference,omitempty"`
	Amount          string  `json:"amount,omitempty"`
	Direction       string  `json:"direction,omitempty"`
	Status          string  `json:"status,omitempty"`
	CreatedAt       string  `json:"created_at,omitempty"`
	UpdatedAt       string  `json:"updated_at,omitempty"`
	QuoteID         string  `json:"quote_id,omitempty"`
	ReceiveAmount   *string `json:"receive_amount,omitempty"`
	ReceiveCurrency string  `json:"receive_currency,omitempty"`
}

type transferPartyInput struct {
	Address      string `json:"address"`
	MobileNumber string `json:"mobileNumber"`
	Name         string `json:"name"`
}

type transferBeneficiaryInput struct {
	AccountNumber string         `json:"accountNumber"`
	Address       string         `json:"address"`
	Metadata      map[string]any `json:"metadata,omitempty"`
	Name          string         `json:"name"`
	PaymentMethod string         `json:"paymentMethod"`
}

type createTransferInput struct {
	Amount      string                   `json:"amount"`
	Beneficiary transferBeneficiaryInput `json:"beneficiary"`
	Confirmed   bool                     `json:"confirmed"`
	Direction   string                   `json:"direction"`
	Identifier  string                   `json:"identifier"`
	Sender      transferPartyInput       `json:"sender"`
}

type createTransferOutput struct {
	ID        string `json:"id,omitempty"`
	Reference string `json:"reference"`
	Amount    string `json:"amount"`
	Direction string `json:"direction"`
	Status    string `json:"status,omitempty"`
	CreatedAt string `json:"created_at,omitempty"`
}

type paymentInstructionsInput struct {
	Direction         string `json:"direction"`
	Method            string `json:"method"`
	Identifier        string `json:"identifier"`
	TransferReference string `json:"transfer_reference"`
}

type paymentInstructionsOutput struct {
	Account         string `json:"account"`
	Alias           string `json:"alias,omitempty"`
	Currency        string `json:"currency,omitempty"`
	Direction       string `json:"direction"`
	Method          string `json:"method"`
	ProviderName    string `json:"provider_name,omitempty"`
	ReferenceFormat string `json:"reference_format,omitempty"`
	Type            string `json:"type,omitempty"`
}

func (h *Handler) getExchangeRate(
	ctx context.Context,
	_ *mcp.CallToolRequest,
	input rateInput,
) (*mcp.CallToolResult, rateOutput, error) {
	base := strings.ToUpper(strings.TrimSpace(input.Base))
	quote := strings.ToUpper(strings.TrimSpace(input.Quote))
	if !supportedPair(base, quote) {
		return nil, rateOutput{}, errors.New("unsupported currency pair; use GHS/XOF or XOF/GHS")
	}

	rate, err := h.core.Rate(ctx, base, quote)
	if err != nil {
		h.log.Errorw("MCP exchange rate lookup failed", "base", base, "quote", quote, "error", err)
		return nil, rateOutput{}, errors.New("exchange rate is temporarily unavailable")
	}
	if rate == nil {
		h.log.Errorw("MCP exchange rate lookup returned an empty result", "base", base, "quote", quote)
		return nil, rateOutput{}, errors.New("exchange rate is temporarily unavailable")
	}

	result := rateOutput{
		Base:      base,
		Quote:     quote,
		Direction: rate.Direction,
		BuyRate:   rate.BuyRate.String(),
		MidRate:   rate.MidRate.String(),
		SellRate:  rate.SellRate.String(),
		CrossRate: rate.CrossRate.String(),
		CreatedAt: rate.CreatedAt,
		UpdatedAt: rate.UpdatedAt,
	}
	h.log.Infow("MCP exchange rate returned", "base", result.Base, "quote", result.Quote)
	return nil, result, nil
}

func (h *Handler) listPaymentMethods(
	ctx context.Context,
	_ *mcp.CallToolRequest,
	_ struct{},
) (*mcp.CallToolResult, []coreapi.PaymentMethod, error) {
	methods, err := h.core.ListPaymentMethods(ctx)
	if err != nil {
		h.log.Errorw("MCP payment method list failed", "error", err)
		return nil, nil, errors.New("payment methods are temporarily unavailable")
	}
	h.log.Infow("MCP payment methods returned", "count", len(methods))
	return nil, methods, nil
}

func (h *Handler) createQuote(
	ctx context.Context,
	_ *mcp.CallToolRequest,
	input quoteInput,
) (*mcp.CallToolResult, quoteOutput, error) {
	source := strings.ToUpper(strings.TrimSpace(input.SourceCurrency))
	destination := strings.ToUpper(strings.TrimSpace(input.DestinationCurrency))
	if !supportedPair(source, destination) {
		return nil, quoteOutput{}, errors.New("unsupported currency pair; use GHS/XOF or XOF/GHS")
	}

	amount, err := decimal.NewFromString(strings.TrimSpace(input.Amount))
	if err != nil || !amount.IsPositive() {
		return nil, quoteOutput{}, errors.New("amount must be a positive decimal")
	}
	identifier := strings.TrimSpace(input.Identifier)
	if identifier == "" {
		return nil, quoteOutput{}, errors.New("identifier is required")
	}

	quote, err := h.core.CreateQuote(ctx, coreapi.CreateQuoteInput{
		Amount:              amount,
		SourceCurrency:      source,
		DestinationCurrency: destination,
		Identifier:          identifier,
	}, uuid.NewString())
	if err != nil {
		h.log.Errorw("MCP quote creation failed", "source_currency", source, "destination_currency", destination, "error", err)
		return nil, quoteOutput{}, errors.New("quote is temporarily unavailable")
	}
	if quote == nil || !quote.Amount.IsPositive() || strings.TrimSpace(quote.Identifier) == "" {
		h.log.Errorw("MCP quote creation returned an invalid result", "source_currency", source, "destination_currency", destination)
		return nil, quoteOutput{}, errors.New("quote is temporarily unavailable")
	}

	result := quoteOutput{
		ID:                  quote.ID,
		Amount:              quote.Amount.String(),
		SourceCurrency:      source,
		DestinationCurrency: destination,
		Direction:           quote.Direction,
		ExpiresAt:           quote.ExpiresAt,
		SendCurrency:        quote.SendCurrency,
		ReceiveCurrency:     quote.ReceiveCurrency,
	}
	if quote.TotalAmount.IsPositive() {
		value := quote.TotalAmount.String()
		result.TotalAmount = &value
	}
	if quote.ReceiveAmount.IsPositive() {
		value := quote.ReceiveAmount.String()
		result.ReceiveAmount = &value
	}
	if quote.ExchangeRate != nil {
		value := quote.ExchangeRate.String()
		result.ExchangeRate = &value
	}
	if quote.Fee != nil {
		value := quote.Fee.String()
		result.Fee = &value
	}
	h.log.Infow("MCP quote returned", "source_currency", source, "destination_currency", destination)
	return nil, result, nil
}

func (h *Handler) listTransfers(
	ctx context.Context,
	_ *mcp.CallToolRequest,
	input listTransfersInput,
) (*mcp.CallToolResult, []transferSummary, error) {
	identifier := strings.TrimSpace(input.Identifier)
	if identifier == "" {
		return nil, nil, errors.New("identifier is required")
	}

	transfers, err := h.core.ListTransfers(ctx)
	if err != nil {
		h.log.Errorw("MCP transfer list failed", "error", err)
		return nil, nil, errors.New("transfers are temporarily unavailable")
	}
	result := make([]transferSummary, 0)
	for _, transfer := range transfers {
		if transfer.Identifier != identifier {
			continue
		}
		entry := transferSummary{
			ID:        transfer.ID,
			Reference: transfer.Reference,
			Direction: transfer.Direction,
			Status:    transfer.Status,
			CreatedAt: transfer.CreatedAt,
			UpdatedAt: transfer.UpdatedAt,
		}
		if transfer.Amount.IsPositive() {
			entry.Amount = transfer.Amount.String()
		}
		if transfer.Quote != nil {
			entry.QuoteID = transfer.Quote.ID
			if transfer.Quote.ReceiveAmount != nil && transfer.Quote.ReceiveAmount.IsPositive() {
				amount := transfer.Quote.ReceiveAmount.String()
				entry.ReceiveAmount = &amount
			}
			entry.ReceiveCurrency = transfer.Quote.ReceiveCurrency
		}
		result = append(result, entry)
	}
	h.log.Infow("MCP transfer list returned", "count", len(result))
	return nil, result, nil
}

func (h *Handler) createTransfer(
	ctx context.Context,
	request *mcp.CallToolRequest,
	input createTransferInput,
) (*mcp.CallToolResult, createTransferOutput, error) {
	if !input.Confirmed {
		return nil, createTransferOutput{}, errors.New("explicit customer confirmation is required")
	}

	amount, err := decimal.NewFromString(strings.TrimSpace(input.Amount))
	if err != nil || !amount.IsPositive() {
		return nil, createTransferOutput{}, errors.New("amount must be a positive decimal")
	}
	direction := strings.ToUpper(strings.TrimSpace(input.Direction))
	if !supportedTransferDirection(direction) {
		return nil, createTransferOutput{}, errors.New("unsupported transfer direction; use GHS_XOF or XOF_GHS")
	}
	identifier := strings.TrimSpace(input.Identifier)
	if identifier == "" {
		return nil, createTransferOutput{}, errors.New("identifier is required")
	}

	transferInput := coreapi.CreateTransferInput{
		Amount:     amount,
		Direction:  direction,
		Identifier: identifier,
		Sender: coreapi.TransferSender{
			Name:         strings.TrimSpace(input.Sender.Name),
			MobileNumber: strings.TrimSpace(input.Sender.MobileNumber),
			Address:      strings.TrimSpace(input.Sender.Address),
		},
		Beneficiary: coreapi.TransferBeneficiary{
			AccountNumber: strings.TrimSpace(input.Beneficiary.AccountNumber),
			Address:       strings.TrimSpace(input.Beneficiary.Address),
			Metadata:      input.Beneficiary.Metadata,
			Name:          strings.TrimSpace(input.Beneficiary.Name),
			PaymentMethod: strings.TrimSpace(input.Beneficiary.PaymentMethod),
		},
	}
	if err := validateTransferInput(transferInput); err != nil {
		return nil, createTransferOutput{}, err
	}

	reference, err := transferReference(request, transferInput)
	if err != nil {
		return nil, createTransferOutput{}, errors.New("could not prepare transfer request")
	}
	transferInput.Reference = reference

	transfer, err := h.core.CreateTransfer(ctx, transferInput, reference)
	if err != nil {
		h.log.Errorw("MCP transfer creation failed", "direction", direction, "error", err)
		return nil, createTransferOutput{}, errors.New("transfer could not be confirmed; check existing transfers before retrying")
	}
	if transfer == nil || (strings.TrimSpace(transfer.ID) == "" && strings.TrimSpace(transfer.Reference) == "") {
		h.log.Errorw("MCP transfer creation returned no confirmation", "direction", direction)
		return nil, createTransferOutput{}, errors.New("transfer result could not be confirmed; check existing transfers before retrying")
	}
	if transfer.Identifier != "" && transfer.Identifier != identifier {
		h.log.Errorw("MCP transfer response identifier mismatch", "direction", direction)
		return nil, createTransferOutput{}, errors.New("transfer result could not be verified; contact support")
	}

	result := createTransferOutput{
		ID:        transfer.ID,
		Reference: transfer.Reference,
		Amount:    amount.String(),
		Direction: direction,
		Status:    transfer.Status,
		CreatedAt: transfer.CreatedAt,
	}
	if result.Reference == "" {
		result.Reference = reference
	}
	if transfer.Amount.IsPositive() {
		result.Amount = transfer.Amount.String()
	}
	if normalized := normalizeTransferDirection(transfer.Direction); normalized != "" {
		result.Direction = normalized
	}
	h.log.Infow("MCP transfer created", "direction", direction, "status", result.Status)
	return nil, result, nil
}

func (h *Handler) getPaymentInstructions(
	ctx context.Context,
	_ *mcp.CallToolRequest,
	input paymentInstructionsInput,
) (*mcp.CallToolResult, paymentInstructionsOutput, error) {
	direction := strings.ToUpper(strings.TrimSpace(input.Direction))
	method := strings.TrimSpace(input.Method)
	identifier := strings.TrimSpace(input.Identifier)
	reference := strings.TrimSpace(input.TransferReference)
	if !supportedTransferDirection(direction) {
		return nil, paymentInstructionsOutput{}, errors.New("unsupported transfer direction; use GHS_XOF or XOF_GHS")
	}
	if method == "" || len(method) > 128 {
		return nil, paymentInstructionsOutput{}, errors.New("payment method is required")
	}
	if identifier == "" || reference == "" {
		return nil, paymentInstructionsOutput{}, errors.New("current identifier and transfer reference are required")
	}

	transfers, err := h.core.ListTransfers(ctx)
	if err != nil {
		h.log.Errorw("MCP transfer verification failed before payment instructions", "direction", direction, "error", err)
		return nil, paymentInstructionsOutput{}, errors.New("could not verify the transfer; payment instructions are unavailable")
	}
	if !hasEligibleTransfer(transfers, identifier, reference, direction, method) {
		return nil, paymentInstructionsOutput{}, errors.New("no matching transfer is eligible for payment instructions")
	}

	instructions, err := h.core.GetPaymentInstructions(ctx, coreapi.PaymentInstructionsInput{
		Direction: direction,
		Method:    method,
	})
	if err != nil {
		h.log.Errorw("MCP payment instructions lookup failed", "direction", direction, "error", err)
		return nil, paymentInstructionsOutput{}, errors.New("payment instructions are temporarily unavailable")
	}
	if instructions == nil || strings.TrimSpace(instructions.Account) == "" ||
		(instructions.Direction != "" && strings.ToUpper(strings.TrimSpace(instructions.Direction)) != direction) {
		h.log.Errorw("MCP payment instructions lookup returned no account", "direction", direction)
		return nil, paymentInstructionsOutput{}, errors.New("payment instructions are temporarily unavailable")
	}

	result := paymentInstructionsOutput{
		Account:         instructions.Account,
		Alias:           instructions.Alias,
		Currency:        instructions.Currency,
		Direction:       instructions.Direction,
		Method:          instructions.Method,
		ProviderName:    instructions.ProviderName,
		ReferenceFormat: instructions.ReferenceFormat,
		Type:            instructions.Type,
	}
	h.log.Infow("MCP payment instructions returned", "direction", direction)
	return nil, result, nil
}

func hasEligibleTransfer(
	transfers []coreapi.Transfer,
	identifier, reference, direction, method string,
) bool {
	for _, transfer := range transfers {
		if transfer.Identifier != identifier || transfer.Reference != reference ||
			normalizeTransferDirection(transfer.Direction) != direction {
			continue
		}
		status := strings.ToUpper(strings.TrimSpace(transfer.Status))
		if status != "DRAFT" && status != "AWAITING_PAYMENT" {
			continue
		}
		if !strings.EqualFold(strings.TrimSpace(transfer.Beneficiary.PaymentMethod), method) {
			continue
		}
		return true
	}
	return false
}

func normalizeTransferDirection(direction string) string {
	switch strings.ToUpper(strings.TrimSpace(direction)) {
	case "GHS_XOF", "GHS_TO_XOF", "GH_TO_CI":
		return "GHS_XOF"
	case "XOF_GHS", "XOF_TO_GHS", "CI_TO_GH":
		return "XOF_GHS"
	default:
		return ""
	}
}

func transferInputSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"amount": map[string]any{
				"type":        "string",
				"description": "Positive decimal amount in the source currency, copied from the confirmed quote.",
			},
			"direction": map[string]any{
				"type":        "string",
				"enum":        []string{"GHS_XOF", "XOF_GHS"},
				"description": "GHS_XOF for Ghana to Côte d'Ivoire; XOF_GHS for Côte d'Ivoire to Ghana.",
			},
			"identifier": map[string]any{
				"type":        "string",
				"description": "Current WhatsApp sender ID (wa_id) from trusted conversation metadata.",
			},
			"confirmed": map[string]any{
				"type":        "boolean",
				"description": "Set true only after the customer explicitly confirms the complete transfer summary.",
			},
			"sender": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"name":         map[string]any{"type": "string", "maxLength": 128},
					"mobileNumber": map[string]any{"type": "string"},
					"address":      map[string]any{"type": "string"},
				},
				"required":             []string{"name"},
				"additionalProperties": false,
			},
			"beneficiary": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"accountNumber": map[string]any{"type": "string", "maxLength": 64},
					"address":       map[string]any{"type": "string", "maxLength": 256},
					"metadata":      map[string]any{"type": "object", "additionalProperties": true},
					"name":          map[string]any{"type": "string", "maxLength": 128},
					"paymentMethod": map[string]any{"type": "string", "maxLength": 32},
				},
				"required":             []string{"accountNumber", "address", "name", "paymentMethod"},
				"additionalProperties": false,
			},
		},
		"required":             []string{"amount", "direction", "identifier", "confirmed", "sender", "beneficiary"},
		"additionalProperties": false,
	}
}

func validateTransferInput(input coreapi.CreateTransferInput) error {
	if len(input.Identifier) > 128 ||
		len(input.Sender.Name) > 128 ||
		len(input.Beneficiary.AccountNumber) > 64 ||
		len(input.Beneficiary.Address) > 256 ||
		len(input.Beneficiary.Name) > 128 ||
		len(input.Beneficiary.PaymentMethod) > 32 {
		return errors.New("one or more transfer details exceed the Core API limits")
	}
	if input.Sender.Name == "" || input.Beneficiary.AccountNumber == "" ||
		input.Beneficiary.Address == "" || input.Beneficiary.Name == "" ||
		input.Beneficiary.PaymentMethod == "" {
		return errors.New("sender name and all beneficiary details are required")
	}
	return nil
}

func transferReference(request *mcp.CallToolRequest, input coreapi.CreateTransferInput) (string, error) {
	requestID := uuid.NewString()
	if request != nil {
		id := request.GetID()
		if id.IsValid() {
			requestID = fmt.Sprint(id.Raw())
		}
	}
	payload, err := json.Marshal(input)
	if err != nil {
		return "", err
	}
	seed := append([]byte(requestID+"\n"), payload...)
	hash := sha256.Sum256(seed)
	return "KP-" + hex.EncodeToString(hash[:16]), nil
}

func supportedTransferDirection(direction string) bool {
	return direction == "GHS_XOF" || direction == "XOF_GHS"
}

func supportedPair(base, quote string) bool {
	return (base == "GHS" && quote == "XOF") || (base == "XOF" && quote == "GHS")
}

func authorized(header, expected string) bool {
	parts := strings.Fields(header)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return false
	}
	provided := parts[1]
	return len(provided) == len(expected) &&
		subtle.ConstantTimeCompare([]byte(provided), []byte(expected)) == 1
}
