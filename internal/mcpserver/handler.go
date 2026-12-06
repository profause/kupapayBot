package mcpserver

import (
	"context"
	"crypto/subtle"
	"errors"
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

	streamable := mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return h.server },
		&mcp.StreamableHTTPOptions{
			Stateless:    true,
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
	TotalAmount         string  `json:"total_amount,omitempty"`
	ReceiveAmount       string  `json:"receive_amount,omitempty"`
	SendCurrency        string  `json:"send_currency,omitempty"`
	ReceiveCurrency     string  `json:"receive_currency,omitempty"`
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
		TotalAmount:         quote.TotalAmount.String(),
		ReceiveAmount:       quote.ReceiveAmount.String(),
		SendCurrency:        quote.SendCurrency,
		ReceiveCurrency:     quote.ReceiveCurrency,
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
