package mcpserver

import (
	"context"
	"crypto/subtle"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3/middleware/adaptor"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/profause/kupapaybot/internal/coreapi"
	"github.com/profause/kupapaybot/pkg/config"
	"github.com/profause/kupapaybot/pkg/logger"
	"github.com/profause/kupapaybot/pkg/routing"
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
		Description: "Fetch the current exchange rate from KupaPay. Supported pairs are GHS to XOF and XOF to GHS. Return the rate exactly as provided; do not calculate or infer financial values.",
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
	Base      string  `json:"base"`
	Quote     string  `json:"quote"`
	Rate      string  `json:"rate" jsonschema:"exact decimal rate as returned by KupaPay"`
	Source    string  `json:"source,omitempty"`
	AsOf      string  `json:"as_of" jsonschema:"UTC timestamp when the rate was effective"`
	ExpiresAt *string `json:"expires_at,omitempty"`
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
		Base:   rate.Base,
		Quote:  rate.Quote,
		Rate:   rate.Rate.String(),
		Source: rate.Source,
		AsOf:   rate.AsOf.UTC().Format(time.RFC3339Nano),
	}
	if rate.ExpiresAt != nil {
		expiresAt := rate.ExpiresAt.UTC().Format(time.RFC3339Nano)
		result.ExpiresAt = &expiresAt
	}
	h.log.Infow("MCP exchange rate returned", "base", result.Base, "quote", result.Quote)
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
