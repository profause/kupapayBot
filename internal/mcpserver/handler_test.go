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
			Direction: "GHS_TO_XOF",
			BuyRate:   decimal.RequireFromString("15.1234567890123456789"),
			MidRate:   decimal.RequireFromString("15.234567890123456789"),
			SellRate:  decimal.RequireFromString("15.34567890123456789"),
			CrossRate: decimal.RequireFromString("15.4567890123456789"),
			UpdatedAt: asOf.Format(time.RFC3339Nano),
		},
		quote: &coreapi.Quote{
			ID:           "quote-1",
			Identifier:   "233500000001",
			Amount:       decimal.RequireFromString("3000"),
			Direction:    "GHS_TO_XOF",
			ExchangeRate: decimalPtr("52.35"),
			Fee:          decimalPtr("15"),
			ExpiresAt:    "2026-12-05T02:00:00Z",
		},
		transfers: []coreapi.Transfer{
			{ID: "transfer-own", Identifier: "233500000001", Reference: "KP-own", Amount: decimal.RequireFromString("3000"), Direction: "GHS_XOF", Status: "DRAFT"},
			{ID: "transfer-other", Identifier: "233500000002", Reference: "KP-other", Amount: decimal.RequireFromString("100"), Direction: "GHS_XOF", Status: "PAID"},
		},
		transfer: &coreapi.Transfer{
			ID:         "transfer-created",
			Identifier: "233500000001",
			Amount:     decimal.RequireFromString("3000"),
			Direction:  "GHS_XOF",
			Status:     "DRAFT",
		},
		instructions: &coreapi.PaymentInstructions{
			Account:      "0244000000",
			Currency:     "GHS",
			Direction:    "GHS_XOF",
			Method:       "MTN Mobile Money",
			ProviderName: "MTN Ghana",
		},
		paymentMethods: []coreapi.PaymentMethod{{
			ID:         "method-1",
			Alias:      "MTN",
			Name:       "MTN Mobile Money",
			Type:       "MOBILEMONEY",
			ProviderID: "provider-1",
		}},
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
	if len(tools.Tools) != 6 {
		t.Fatalf("tool count = %d, want exchange-rate, payment-method, quote, and transfer tools", len(tools.Tools))
	}
	foundTools := make(map[string]bool)
	for _, tool := range tools.Tools {
		foundTools[tool.Name] = true
	}
	for _, name := range []string{"get_exchange_rate", "list_payment_methods", "create_quote", "list_transfers", "create_transfer", "get_payment_instructions"} {
		if !foundTools[name] {
			t.Fatalf("tools = %#v, missing %s", tools.Tools, name)
		}
	}

	paymentMethodsResult, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "list_payment_methods",
		Arguments: map[string]any{},
	})
	if err != nil {
		t.Fatalf("CallTool(list_payment_methods) error = %v", err)
	}
	if paymentMethodsResult.IsError {
		t.Fatalf("CallTool(list_payment_methods) returned tool error: %v", paymentMethodsResult.GetError())
	}
	paymentMethodsOutput, ok := paymentMethodsResult.StructuredContent.([]any)
	if !ok || len(paymentMethodsOutput) != 1 {
		t.Fatalf("list_payment_methods output = %#v, want one method", paymentMethodsResult.StructuredContent)
	}
	paymentMethod, ok := paymentMethodsOutput[0].(map[string]any)
	if !ok || paymentMethod["id"] != "method-1" || paymentMethod["alias"] != "MTN" ||
		paymentMethod["name"] != "MTN Mobile Money" || paymentMethod["type"] != "MOBILEMONEY" {
		t.Fatalf("list_payment_methods output = %#v", paymentMethodsResult.StructuredContent)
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
	if output["buy_rate"] != "15.1234567890123456789" {
		t.Errorf("buy_rate = %v, want exact Core API decimal", output["buy_rate"])
	}
	if output["base"] != "GHS" || output["quote"] != "XOF" {
		t.Errorf("pair = %v/%v, want GHS/XOF", output["base"], output["quote"])
	}
	if output["mid_rate"] != "15.234567890123456789" || output["sell_rate"] != "15.34567890123456789" {
		t.Errorf("returned rates = %#v", output)
	}
	if output["updated_at"] != asOf.Format(time.RFC3339Nano) {
		t.Errorf("updated_at = %v, want %s", output["updated_at"], asOf.Format(time.RFC3339Nano))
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

	quoteResult, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "create_quote",
		Arguments: map[string]any{
			"amount":               "3000",
			"source_currency":      "GHS",
			"destination_currency": "XOF",
			"identifier":           "233500000001",
		},
	})
	if err != nil {
		t.Fatalf("CallTool(create_quote) error = %v", err)
	}
	if quoteResult.IsError {
		t.Fatalf("CallTool(create_quote) returned tool error: %v; result: %#v", quoteResult.GetError(), quoteResult)
	}
	quoteOutput, ok := quoteResult.StructuredContent.(map[string]any)
	if !ok {
		t.Fatalf("quote StructuredContent type = %T, want map[string]any", quoteResult.StructuredContent)
	}
	if quoteOutput["amount"] != "3000" || quoteOutput["source_currency"] != "GHS" ||
		quoteOutput["destination_currency"] != "XOF" || quoteOutput["exchange_rate"] != "52.35" ||
		quoteOutput["fee"] != "15" || quoteOutput["expires_at"] != "2026-12-05T02:00:00Z" {
		t.Errorf("quote output = %#v", quoteOutput)
	}
	if _, ok := quoteOutput["receive_amount"]; ok {
		t.Errorf("quote output included an absent receive amount: %#v", quoteOutput)
	}
	if _, ok := quoteOutput["total_amount"]; ok {
		t.Errorf("quote output included an absent total amount: %#v", quoteOutput)
	}
	if core.quoteCalls != 1 || core.lastQuoteInput.Identifier != "233500000001" ||
		core.lastQuoteInput.Amount.String() != "3000" ||
		core.lastQuoteInput.SourceCurrency != "GHS" || core.lastQuoteInput.DestinationCurrency != "XOF" ||
		core.lastIdempotencyKey == "" {
		t.Errorf("CreateQuote call = %#v (calls %d, key %q)", core.lastQuoteInput, core.quoteCalls, core.lastIdempotencyKey)
	}

	invalidQuote, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "create_quote",
		Arguments: map[string]any{
			"amount":               "0",
			"source_currency":      "GHS",
			"destination_currency": "XOF",
			"identifier":           "233500000001",
		},
	})
	if err != nil {
		t.Fatalf("CallTool(create_quote invalid amount) transport error = %v", err)
	}
	if !invalidQuote.IsError {
		t.Fatal("CallTool(create_quote invalid amount) expected an MCP tool error")
	}
	if core.quoteCalls != 1 {
		t.Errorf("Core API quote calls after invalid amount = %d, want 1", core.quoteCalls)
	}

	transferList, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "list_transfers",
		Arguments: map[string]any{
			"identifier": "233500000001",
		},
	})
	if err != nil {
		t.Fatalf("CallTool(list_transfers) error = %v", err)
	}
	if transferList.IsError {
		t.Fatalf("CallTool(list_transfers) returned tool error: %v", transferList.GetError())
	}
	transferListOutput, ok := transferList.StructuredContent.([]any)
	if !ok {
		t.Fatalf("list_transfers StructuredContent type = %T, want []any", transferList.StructuredContent)
	}
	if len(transferListOutput) != 1 {
		t.Fatalf("list_transfers returned %d records, want only matching identifier", len(transferListOutput))
	}
	ownTransfer, ok := transferListOutput[0].(map[string]any)
	if !ok || ownTransfer["id"] != "transfer-own" {
		t.Fatalf("list_transfers output = %#v, want matching transfer only", transferList.StructuredContent)
	}
	if _, hasIdentifier := ownTransfer["identifier"]; hasIdentifier {
		t.Fatalf("list_transfers exposed identifier: %#v", ownTransfer)
	}

	createdTransfer, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "create_transfer",
		Arguments: map[string]any{
			"amount":     "3000",
			"direction":  "GHS_XOF",
			"identifier": "233500000001",
			"confirmed":  true,
			"sender": map[string]any{
				"name": "Sender Name",
			},
			"beneficiary": map[string]any{
				"accountNumber": "0244000000",
				"address":       "Accra",
				"name":          "Recipient Name",
				"paymentMethod": "MTN",
			},
		},
	})
	if err != nil {
		t.Fatalf("CallTool(create_transfer) error = %v", err)
	}
	if createdTransfer.IsError {
		t.Fatalf("CallTool(create_transfer) returned tool error: %v", createdTransfer.GetError())
	}
	createdTransferOutput, ok := createdTransfer.StructuredContent.(map[string]any)
	if !ok || createdTransferOutput["id"] != "transfer-created" ||
		createdTransferOutput["status"] != "DRAFT" || createdTransferOutput["reference"] == "" {
		t.Fatalf("create_transfer output = %#v", createdTransfer.StructuredContent)
	}
	if core.transferCalls != 1 || core.lastTransferInput.Amount.String() != "3000" ||
		core.lastTransferInput.Identifier != "233500000001" ||
		core.lastTransferInput.Beneficiary.PaymentMethod != "MTN" ||
		core.lastTransferInput.Reference != core.lastTransferIdempotencyKey ||
		core.lastTransferIdempotencyKey == "" {
		t.Errorf("CreateTransfer call = %#v (calls %d, key %q)", core.lastTransferInput, core.transferCalls, core.lastTransferIdempotencyKey)
	}

	unconfirmed, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "create_transfer",
		Arguments: map[string]any{
			"amount":     "3000",
			"direction":  "GHS_XOF",
			"identifier": "233500000001",
			"confirmed":  false,
			"sender": map[string]any{
				"name": "Sender Name",
			},
			"beneficiary": map[string]any{
				"accountNumber": "0244000000",
				"address":       "Accra",
				"name":          "Recipient Name",
				"paymentMethod": "MTN",
			},
		},
	})
	if err != nil {
		t.Fatalf("CallTool(unconfirmed create_transfer) transport error = %v", err)
	}
	if !unconfirmed.IsError || core.transferCalls != 1 {
		t.Fatalf("unconfirmed transfer result = %#v; Core API calls = %d", unconfirmed, core.transferCalls)
	}

	createdReference, _ := createdTransferOutput["reference"].(string)
	instructionResult, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "get_payment_instructions",
		Arguments: map[string]any{
			"direction":          "GHS_XOF",
			"method":             "MTN",
			"identifier":         "233500000001",
			"transfer_reference": createdReference,
		},
	})
	if err != nil {
		t.Fatalf("CallTool(get_payment_instructions) error = %v", err)
	}
	if instructionResult.IsError {
		t.Fatalf("CallTool(get_payment_instructions) returned tool error: %v", instructionResult.GetError())
	}
	instructionOutput, ok := instructionResult.StructuredContent.(map[string]any)
	if !ok || instructionOutput["account"] != "0244000000" ||
		instructionOutput["provider_name"] != "MTN Ghana" {
		t.Fatalf("payment instruction output = %#v", instructionResult.StructuredContent)
	}
	if core.instructionCalls != 1 || core.lastInstructionInput.Direction != "GHS_XOF" ||
		core.lastInstructionInput.Method != "MTN" {
		t.Errorf("payment instruction request = %#v calls=%d", core.lastInstructionInput, core.instructionCalls)
	}

	unverifiedInstructions, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "get_payment_instructions",
		Arguments: map[string]any{
			"direction":          "GHS_XOF",
			"method":             "MTN",
			"identifier":         "233500000001",
			"transfer_reference": "not-a-transfer",
		},
	})
	if err != nil {
		t.Fatalf("CallTool(unverified payment instructions) transport error = %v", err)
	}
	if !unverifiedInstructions.IsError || core.instructionCalls != 1 {
		t.Fatalf("unverified instructions result = %#v; Core API calls = %d", unverifiedInstructions, core.instructionCalls)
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
	rate                       *coreapi.Rate
	rateErr                    error
	rateCalls                  int
	lastBase                   string
	lastQuote                  string
	quote                      *coreapi.Quote
	quoteErr                   error
	quoteCalls                 int
	lastQuoteInput             coreapi.CreateQuoteInput
	lastIdempotencyKey         string
	transfers                  []coreapi.Transfer
	transfersErr               error
	transferCalls              int
	lastTransferInput          coreapi.CreateTransferInput
	lastTransferIdempotencyKey string
	transfer                   *coreapi.Transfer
	transferErr                error
	instructions               *coreapi.PaymentInstructions
	instructionsErr            error
	instructionCalls           int
	lastInstructionInput       coreapi.PaymentInstructionsInput
	paymentMethods             []coreapi.PaymentMethod
	paymentMethodsErr          error
}

func (s *coreStub) Rate(_ context.Context, base, quote string) (*coreapi.Rate, error) {
	s.rateCalls++
	s.lastBase, s.lastQuote = base, quote
	return s.rate, s.rateErr
}

func (s *coreStub) CreateQuote(_ context.Context, input coreapi.CreateQuoteInput, idempotencyKey string) (*coreapi.Quote, error) {
	s.quoteCalls++
	s.lastQuoteInput = input
	s.lastIdempotencyKey = idempotencyKey
	if s.quoteErr != nil {
		return nil, s.quoteErr
	}
	if s.quote == nil {
		return nil, errors.New("unexpected CreateQuote call")
	}
	return s.quote, nil
}

func (s *coreStub) CreateTransfer(_ context.Context, input coreapi.CreateTransferInput, idempotencyKey string) (*coreapi.Transfer, error) {
	s.transferCalls++
	s.lastTransferInput = input
	s.lastTransferIdempotencyKey = idempotencyKey
	if s.transferErr != nil {
		return nil, s.transferErr
	}
	if s.transfer == nil {
		return nil, errors.New("unexpected CreateTransfer call")
	}
	created := *s.transfer
	created.Identifier = input.Identifier
	created.Reference = input.Reference
	created.Direction = input.Direction
	created.Beneficiary = input.Beneficiary
	s.transfers = append(s.transfers, created)
	return s.transfer, nil
}

func (s *coreStub) ListTransfers(context.Context) ([]coreapi.Transfer, error) {
	if s.transfersErr != nil {
		return nil, s.transfersErr
	}
	return s.transfers, nil
}

func (s *coreStub) ListPaymentMethods(context.Context) ([]coreapi.PaymentMethod, error) {
	if s.paymentMethodsErr != nil {
		return nil, s.paymentMethodsErr
	}
	return s.paymentMethods, nil
}

func (s *coreStub) GetPaymentInstructions(_ context.Context, input coreapi.PaymentInstructionsInput) (*coreapi.PaymentInstructions, error) {
	s.instructionCalls++
	s.lastInstructionInput = input
	if s.instructionsErr != nil {
		return nil, s.instructionsErr
	}
	if s.instructions == nil {
		return nil, errors.New("unexpected GetPaymentInstructions call")
	}
	return s.instructions, nil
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

func decimalPtr(value string) *decimal.Decimal {
	parsed := decimal.RequireFromString(value)
	return &parsed
}
