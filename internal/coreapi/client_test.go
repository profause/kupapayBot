package coreapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/profause/kupapaybot/pkg/httpclient"
	"github.com/shopspring/decimal"
)

func testClient(t *testing.T, server *httptest.Server) *client {
	t.Helper()
	httpClient, err := httpclient.New(httpclient.WithBaseURL(server.URL))
	if err != nil {
		t.Fatalf("httpclient.New() error = %v", err)
	}
	return &client{http: httpClient, apiKey: "test-api-key"}
}

func TestRateUsesExchangeEndpointAndDecodesRates(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/v1/rates/exchange" {
			t.Errorf("request = %s %s, want GET /api/v1/rates/exchange", r.Method, r.URL.Path)
		}
		if r.URL.Query().Get("fromCcy") != "GHS" || r.URL.Query().Get("toCcy") != "XOF" {
			t.Errorf("query = %v, want fromCcy=GHS and toCcy=XOF", r.URL.Query())
		}
		if r.Header.Get("X-API-Key") != "test-api-key" {
			t.Errorf("X-API-Key = %q, want test-api-key", r.Header.Get("X-API-Key"))
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":true,"data":{"id":"rate-1","direction":"GHS_TO_XOF","buyRate":52.1,"midRate":52.35,"sellRate":52.6,"crossRate":52.4,"createdAt":"2026-12-05T01:00:00Z","updatedAt":"2026-12-05T01:30:00Z"}}`))
	}))
	defer server.Close()

	rate, err := testClient(t, server).Rate(context.Background(), "ghs", "xof")
	if err != nil {
		t.Fatalf("Rate() error = %v", err)
	}
	if rate.Base != "GHS" || rate.Quote != "XOF" {
		t.Errorf("pair = %s/%s, want GHS/XOF", rate.Base, rate.Quote)
	}
	if rate.BuyRate.String() != "52.1" || rate.MidRate.String() != "52.35" ||
		rate.SellRate.String() != "52.6" || rate.CrossRate.String() != "52.4" {
		t.Errorf("rates = %#v", rate)
	}
}

func TestCreateQuoteUsesDocumentedRequestAndDecodesResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/quotes" {
			t.Errorf("request = %s %s, want POST /api/v1/quotes", r.Method, r.URL.Path)
		}
		if r.Header.Get("X-API-Key") != "test-api-key" {
			t.Errorf("X-API-Key = %q, want test-api-key", r.Header.Get("X-API-Key"))
		}
		if r.Header.Get("Idempotency-Key") != "quote-key" {
			t.Errorf("Idempotency-Key = %q, want quote-key", r.Header.Get("Idempotency-Key"))
		}
		var body map[string]json.RawMessage
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request body: %v", err)
		}
		if string(body["amount"]) != "3000" {
			t.Errorf("amount JSON = %s, want unquoted number 3000", body["amount"])
		}
		for field, want := range map[string]string{
			"sourceCcy":      `"GHS"`,
			"destinationCcy": `"XOF"`,
			"identifier":     `"customer-123"`,
		} {
			if string(body[field]) != want {
				t.Errorf("%s = %s, want %s", field, body[field], want)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"status":true,"data":{"id":"quote-1","identifier":"customer-123","amount":3000,"direction":"GHS_TO_XOF","exchangeRate":52.35,"fee":15,"expiresAt":"2026-12-05T02:00:00Z"}}`))
	}))
	defer server.Close()

	quote, err := testClient(t, server).CreateQuote(context.Background(), CreateQuoteInput{
		Amount:              decimal.RequireFromString("3000"),
		SourceCurrency:      "GHS",
		DestinationCurrency: "XOF",
		Identifier:          "customer-123",
	}, "quote-key")
	if err != nil {
		t.Fatalf("CreateQuote() error = %v", err)
	}
	if quote.ID != "quote-1" || quote.Identifier != "customer-123" ||
		quote.Amount.String() != "3000" || quote.ExchangeRate == nil ||
		quote.ExchangeRate.String() != "52.35" || quote.Fee == nil ||
		quote.Fee.String() != "15" || quote.ExpiresAt != "2026-12-05T02:00:00Z" {
		t.Errorf("quote = %#v", quote)
	}
}

func TestCreateQuoteDoesNotRetryWithoutIdempotencyKey(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests++
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()

	c := testClient(t, server)
	c.maxRetries = 2
	_, err := c.CreateQuote(context.Background(), CreateQuoteInput{
		Amount:              decimal.NewFromInt(3000),
		SourceCurrency:      "GHS",
		DestinationCurrency: "XOF",
		Identifier:          "customer-123",
	}, "")
	if err == nil {
		t.Fatal("CreateQuote() error = nil, want unavailable error")
	}
	if requests != 1 {
		t.Errorf("request count = %d, want one attempt without idempotency key", requests)
	}
}

func TestCreateQuoteAllowsMissingOptionalFields(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":true,"data":{"identifier":"customer-123","amount":3000}}`))
	}))
	defer server.Close()

	quote, err := testClient(t, server).CreateQuote(context.Background(), CreateQuoteInput{
		Amount:              decimal.RequireFromString("3000"),
		SourceCurrency:      "GHS",
		DestinationCurrency: "XOF",
		Identifier:          "customer-123",
	}, "quote-key")
	if err != nil {
		t.Fatalf("CreateQuote() error = %v", err)
	}
	if quote.ExchangeRate != nil || quote.Fee != nil || quote.ExpiresAt != "" || quote.ID != "" {
		t.Errorf("optional quote fields were not empty: %#v", quote)
	}
}

func TestCreateQuoteRejectsMissingRequiredFields(t *testing.T) {
	for _, response := range []string{
		`{"status":true,"data":{"identifier":"customer-123"}}`,
		`{"status":true,"data":{"amount":3000}}`,
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(response))
		}))
		_, err := testClient(t, server).CreateQuote(context.Background(), CreateQuoteInput{
			Amount:              decimal.RequireFromString("3000"),
			SourceCurrency:      "GHS",
			DestinationCurrency: "XOF",
			Identifier:          "customer-123",
		}, "quote-key")
		server.Close()
		if err == nil {
			t.Errorf("CreateQuote() for response %s error = nil, want missing-required-field error", response)
		}
	}
}
