package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/profause/kupapaybot/internal/coreapi"
	"github.com/profause/kupapaybot/pkg/config"
	"github.com/profause/kupapaybot/pkg/logger"
	"github.com/profause/kupapaybot/pkg/routing"
	"github.com/shopspring/decimal"
)

func TestMCPExchangeRateTool(t *testing.T) {
	asOf := time.Date(2026, time.December, 5, 1, 0, 0, 0, time.UTC)
	core := &coreStub{
		rate: &coreapi.Rate{
			Base:      "GHS",
			Quote:     "XOF",
			Rate:      decimal.RequireFromString("15.1234567890123456789"),
			Source:    "core",
			AsOf:      asOf,
			ExpiresAt: ptr(asOf.Add(time.Hour)),
		},
	}
	handler := newTestHandler(t, core, "test-api-key")
	server := httptest.NewServer(handler)
	defer server.Close()

	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1.0.0"}, nil)
	transport := &mcp.StreamableClientTransport{
		Endpoint: server.URL,
		HTTPClient: &http.Client{
			Transport: bearerRoundTripper{apiKey: "test-api-key"},
		},
		DisableStandaloneSSE: true,
	}
	session, err := client.Connect(context.Background(), transport, nil)
	if err != nil {
		t.Fatalf("client.Connect() error = %v", err)
	}
	defer session.Close()

	tools, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("ListTools() error = %v", err)
	}
	if len(tools.Tools) != 1 || tools.Tools[0].Name != "get_exchange_rate" {
		t.Fatalf("tools = %#v, want only get_exchange_rate", tools.Tools)
	}

	result, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "get_exchange_rate",
		Arguments: map[string]any{
			"base":  "GHS",
			"quote": "XOF",
		},
	})
	if err != nil {
		t.Fatalf("CallTool() error = %v", err)
	}
	if result.IsError {
		t.Fatalf("CallTool() returned tool error: %v; result: %#v", result.GetError(), result)
	}
	output, ok := result.StructuredContent.(map[string]any)
	if !ok {
		t.Fatalf("StructuredContent type = %T, want map[string]any", result.StructuredContent)
	}
	if output["rate"] != "15.1234567890123456789" {
		t.Errorf("rate = %v, want exact Core API decimal", output["rate"])
	}
	if output["base"] != "GHS" || output["quote"] != "XOF" {
		t.Errorf("pair = %v/%v, want GHS/XOF", output["base"], output["quote"])
	}
	if output["as_of"] != asOf.Format(time.RFC3339Nano) {
		t.Errorf("as_of = %v, want %s", output["as_of"], asOf.Format(time.RFC3339Nano))
	}
	if core.rateCalls != 1 || core.lastBase != "GHS" || core.lastQuote != "XOF" {
		t.Errorf("Core API calls = %d (%s/%s), want one GHS/XOF call", core.rateCalls, core.lastBase, core.lastQuote)
	}

	invalid, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "get_exchange_rate",
		Arguments: map[string]any{
			"base":  "GHS",
			"quote": "USD",
		},
	})
	if err != nil {
		t.Fatalf("CallTool(invalid pair) transport error = %v", err)
	}
	if !invalid.IsError {
		t.Fatal("CallTool(invalid pair) expected an MCP tool error")
	}
	if core.rateCalls != 1 {
		t.Errorf("Core API calls after invalid pair = %d, want 1", core.rateCalls)
	}
}

func TestMCPAuthentication(t *testing.T) {
	tests := []struct {
		name          string
		apiKey        string
		authorization string
		wantStatus    int
	}{
		{name: "missing API key", apiKey: "secret", wantStatus: http.StatusUnauthorized},
		{name: "wrong API key", apiKey: "secret", authorization: "Bearer wrong", wantStatus: http.StatusUnauthorized},
		{name: "missing server API key disables endpoint", wantStatus: http.StatusServiceUnavailable},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handler := newTestHandler(t, &coreStub{}, tt.apiKey)
			request := httptest.NewRequest(http.MethodPost, "/api/v1/mcp", nil)
			request.Header.Set("Authorization", tt.authorization)
			response := httptest.NewRecorder()

			handler.ServeHTTP(response, request)

			if response.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d", response.Code, tt.wantStatus)
			}
		})
	}
}

func TestMCPRouteMountsOnPublicAPIPath(t *testing.T) {
	handler := newTestHandler(t, &coreStub{}, "secret")
	app := fiber.New()
	handler.Mount(routing.NewSurfaces(routing.Config{
		App:         app,
		PublicGroup: "/api/v1",
	}))

	response, err := app.Test(httptest.NewRequest(http.MethodPost, "/api/v1/mcp", nil))
	if err != nil {
		t.Fatalf("app.Test() error = %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", response.StatusCode, http.StatusUnauthorized)
	}

	body := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2026-07-28","capabilities":{},"clientInfo":{"name":"test-client","version":"1.0.0"}}}`
	request := httptest.NewRequest(http.MethodPost, "/api/v1/mcp", strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer secret")
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json, text/event-stream")
	response, err = app.Test(request)
	if err != nil {
		t.Fatalf("authorized app.Test() error = %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		responseBody, _ := io.ReadAll(response.Body)
		t.Fatalf("authorized status = %d, want %d; body: %s", response.StatusCode, http.StatusOK, responseBody)
	}
	responseBody, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("read MCP initialize response: %v", err)
	}
	var initializeResponse struct {
		Result json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(responseBody, &initializeResponse); err != nil {
		t.Fatalf("decode MCP initialize response: %v", err)
	}
	if len(initializeResponse.Result) == 0 {
		t.Fatalf("initialize response has no result: %s", bytes.TrimSpace(responseBody))
	}
}

func newTestHandler(t *testing.T, core coreapi.Client, apiKey string) *Handler {
	t.Helper()
	handler, err := NewHandler(HandlerParams{
		Config: &config.Config{MCP: config.MCPConfig{APIKey: apiKey}},
		Core:   core,
		Logger: logger.NewNop(),
	})
	if err != nil {
		t.Fatalf("NewHandler() error = %v", err)
	}
	return handler
}

type coreStub struct {
	rate      *coreapi.Rate
	rateErr   error
	rateCalls int
	lastBase  string
	lastQuote string
}

func (s *coreStub) Rate(_ context.Context, base, quote string) (*coreapi.Rate, error) {
	s.rateCalls++
	s.lastBase, s.lastQuote = base, quote
	return s.rate, s.rateErr
}

func (*coreStub) CreateOffer(context.Context, coreapi.CreateOfferInput, string) (*coreapi.Offer, error) {
	return nil, errors.New("unexpected CreateOffer call")
}

func (*coreStub) GetOffer(context.Context, string) (*coreapi.Offer, error) {
	return nil, errors.New("unexpected GetOffer call")
}

func (*coreStub) CreateTransfer(context.Context, coreapi.CreateTransferInput, string) (*coreapi.Transfer, error) {
	return nil, errors.New("unexpected CreateTransfer call")
}

func (*coreStub) GetTransfer(context.Context, string) (*coreapi.Transfer, error) {
	return nil, errors.New("unexpected GetTransfer call")
}

type bearerRoundTripper struct {
	apiKey string
}

func (rt bearerRoundTripper) RoundTrip(request *http.Request) (*http.Response, error) {
	cloned := request.Clone(request.Context())
	cloned.Header = request.Header.Clone()
	cloned.Header.Set("Authorization", "Bearer "+rt.apiKey)
	return http.DefaultTransport.RoundTrip(cloned)
}

func ptr[T any](value T) *T {
	return &value
}
