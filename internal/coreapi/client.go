package coreapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/profause/kupapaybot/pkg/config"
	"github.com/profause/kupapaybot/pkg/httpclient"
	"github.com/profause/kupapaybot/pkg/logger"
	"go.uber.org/fx"
)

// Paths owned by the core API contract. Keep them in one place: when the
// upstream contract is versioned, this file is the only one that changes.
const (
	pathRates              = "/api/v1/rates/exchange"
	pathQuotes             = "/api/v1/quotes"
	pathTransfers          = "/api/v1/payment/transfers"
	pathPaymentInstruction = "/api/v1/payment/instruction"
	pathPaymentMethod      = "/api/v1/payment/methods/sm"
)

type Client interface {
	Rate(ctx context.Context, base, quote string) (*Rate, error)
	CreateQuote(ctx context.Context, input CreateQuoteInput, idempotencyKey string) (*Quote, error)
	CreateTransfer(ctx context.Context, input CreateTransferInput, idempotencyKey string) (*Transfer, error)
	ListPaymentMethods(ctx context.Context, input PaymentMethodsFilter) ([]PaymentMethod, error)
	GetPaymentInstructions(ctx context.Context, input PaymentInstructionsInput) (*PaymentInstructions, error)
}

var _ Client = (*client)(nil)

type client struct {
	http       *httpclient.Client
	apiKey     string
	maxRetries int
	backoff    time.Duration
	log        *logger.Logger
}

type ClientParams struct {
	fx.In

	Config *config.Config
	Logger *logger.Logger
}

func New(p ClientParams) (Client, error) {
	if p.Config == nil {
		return nil, errors.New("config is required")
	}
	if p.Logger == nil {
		p.Logger = logger.NewNop()
	}

	httpClient, err := httpclient.New(
		httpclient.WithBaseURL(strings.TrimRight(p.Config.CoreAPI.BaseURL, "/")),
		httpclient.WithTimeout(time.Duration(p.Config.CoreAPI.Timeout)*time.Second),
		httpclient.WithUserAgent("kupapaybot/1.0"),
		httpclient.WithLogger(p.Logger, httpclient.LogOptions{LogLatency: true}),
	)
	if err != nil {
		return nil, fmt.Errorf("init core api client: %w", err)
	}

	return &client{
		http:       httpClient,
		apiKey:     p.Config.CoreAPI.APIKey,
		maxRetries: max(0, p.Config.CoreAPI.MaxRetries),
		backoff:    time.Duration(p.Config.CoreAPI.RetryBackoff) * time.Millisecond,
		log:        p.Logger,
	}, nil
}

func (c *client) Rate(ctx context.Context, base, quote string) (*Rate, error) {
	var rate Rate
	err := c.do(ctx, http.MethodGet, pathRates, map[string]string{
		"fromCcy": strings.ToUpper(base),
		"toCcy":   strings.ToUpper(quote),
	}, nil, "", &rate)
	if err != nil {
		return nil, err
	}
	rate.Base = strings.ToUpper(base)
	rate.Quote = strings.ToUpper(quote)
	return &rate, nil
}

func (c *client) CreateQuote(ctx context.Context, input CreateQuoteInput, idempotencyKey string) (*Quote, error) {
	var quote Quote
	if err := c.do(ctx, http.MethodPost, pathQuotes, nil, input, idempotencyKey, &quote); err != nil {
		return nil, err
	}
	if !quote.Amount.IsPositive() || strings.TrimSpace(quote.Identifier) == "" {
		return nil, errors.New("decode core api quote: required amount or identifier is missing")
	}
	return &quote, nil
}

func (c *client) CreateTransfer(ctx context.Context, input CreateTransferInput, idempotencyKey string) (*Transfer, error) {
	if !input.Amount.IsPositive() {
		return nil, errors.New("create core api transfer: amount must be positive")
	}
	if input.Direction != "GHS_XOF" && input.Direction != "XOF_GHS" {
		return nil, errors.New("create core api transfer: unsupported direction")
	}
	if strings.TrimSpace(input.Identifier) == "" || strings.TrimSpace(input.Reference) == "" {
		return nil, errors.New("create core api transfer: identifier and reference are required")
	}
	if len(input.Identifier) > 128 || len(input.Reference) > 64 ||
		len(input.Sender.Name) > 128 ||
		len(input.Beneficiary.AccountNumber) > 64 || len(input.Beneficiary.Address) > 256 ||
		len(input.Beneficiary.Name) > 128 || len(input.Beneficiary.PaymentMethod) > 32 ||
		strings.TrimSpace(input.Sender.Name) == "" ||
		strings.TrimSpace(input.Beneficiary.AccountNumber) == "" ||
		strings.TrimSpace(input.Beneficiary.Address) == "" ||
		strings.TrimSpace(input.Beneficiary.Name) == "" ||
		strings.TrimSpace(input.Beneficiary.PaymentMethod) == "" {
		return nil, errors.New("create core api transfer: required transfer details are missing or exceed limits")
	}
	if strings.TrimSpace(idempotencyKey) == "" {
		return nil, errors.New("create core api transfer: idempotency key is required")
	}

	var transfer Transfer
	if err := c.do(ctx, http.MethodPost, pathTransfers, nil, input, idempotencyKey, &transfer); err != nil {
		return nil, err
	}
	return &transfer, nil
}

func (c *client) ListPaymentMethods(ctx context.Context, input PaymentMethodsFilter) ([]PaymentMethod, error) {
	var methods []PaymentMethod
	var query map[string]string
	if strings.TrimSpace(input.Currency) != "" {
		query = map[string]string{"currency": strings.ToUpper(strings.TrimSpace(input.Currency))}
	}
	if strings.TrimSpace(input.Direction) != "" {
		if query == nil {
			query = make(map[string]string)
		}
		query["direction"] = strings.ToUpper(strings.TrimSpace(input.Direction))
	}

	if err := c.do(ctx, http.MethodGet, pathPaymentMethod, query, nil, "", &methods); err != nil {
		return nil, err
	}
	return methods, nil
}

func (c *client) GetPaymentInstructions(ctx context.Context, input PaymentInstructionsInput) (*PaymentInstructions, error) {
	direction := strings.ToUpper(strings.TrimSpace(input.Direction))
	method := strings.TrimSpace(input.Method)
	identifier := strings.TrimSpace(input.Identifier)
	reference := strings.TrimSpace(input.TransferReference)
	if direction != "GHS_XOF" && direction != "XOF_GHS" {
		return nil, errors.New("get core api payment instructions: unsupported direction")
	}
	if method == "" || len(method) > 128 {
		return nil, errors.New("get core api payment instructions: method is required")
	}
	if identifier == "" || reference == "" {
		return nil, errors.New("get core api payment instructions: identifier and transfer reference are required")
	}
	if len(identifier) > 128 || len(reference) > 64 {
		return nil, errors.New("get core api payment instructions: identifier or reference exceeds limits")
	}

	eligible, err := c.paymentTransferEligible(ctx, identifier, reference, direction, method)
	if err != nil {
		return nil, fmt.Errorf("verify core api transfer before payment instructions: %w", err)
	}
	if !eligible {
		return nil, ErrTransferNotEligibleForPaymentInstructions
	}

	var instructions PaymentInstructions
	request := struct {
		Direction string `json:"direction"`
		Method    string `json:"method"`
	}{
		Direction: direction,
		Method:    method,
	}
	if err := c.do(ctx, http.MethodPost, pathPaymentInstruction, nil, request, "", &instructions); err != nil {
		return nil, err
	}
	return &instructions, nil
}

func (c *client) paymentTransferEligible(
	ctx context.Context,
	identifier, reference, direction, method string,
) (bool, error) {
	var transfers []Transfer
	if err := c.do(ctx, http.MethodGet, pathTransfers, nil, nil, "", &transfers); err != nil {
		return false, err
	}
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
		return true, nil
	}
	return false, nil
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

// do executes one logical call. Retries are limited to transport failures and
// gateway errors; POSTs are retried only when they carry an idempotency key.
func (c *client) do(
	ctx context.Context,
	method, path string,
	query map[string]string,
	payload any,
	idempotencyKey string,
	out any,
) error {
	attempts := c.maxRetries + 1
	retryAllowed := method != http.MethodPost || idempotencyKey != ""
	var lastErr error

	for attempt := 0; attempt < attempts; attempt++ {
		if attempt > 0 {
			if err := sleep(ctx, c.backoff*time.Duration(1<<uint(attempt-1))); err != nil {
				return err
			}
		}

		resp, err := c.roundTrip(ctx, method, path, query, payload, idempotencyKey)
		if err != nil {
			lastErr = fmt.Errorf("%w: %v", ErrUnavailable, err)
			if retryAllowed && attempt < attempts-1 {
				continue
			}
			return lastErr
		}

		if retryAllowed && retryableStatus(resp.StatusCode) && attempt < attempts-1 {
			lastErr = fmt.Errorf("%w: status %d", ErrUnavailable, resp.StatusCode)
			continue
		}

		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return parseError(resp.StatusCode, resp.Body)
		}
		return decode(resp.Body, out)
	}
	return lastErr
}

func (c *client) roundTrip(
	ctx context.Context,
	method, path string,
	query map[string]string,
	payload any,
	idempotencyKey string,
) (*httpclient.Response, error) {
	opts := []httpclient.RequestOption{
		httpclient.Header("Accept", "application/json"),
		httpclient.Header("X-Request-ID", uuid.NewString()),
	}
	if c.apiKey != "" {
		opts = append(opts, httpclient.Header("X-API-Key", c.apiKey))
	}
	if len(query) > 0 {
		opts = append(opts, httpclient.Query(query))
	}
	if idempotencyKey != "" {
		opts = append(opts, httpclient.Header("Idempotency-Key", idempotencyKey))
	}
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			return nil, fmt.Errorf("encode request body: %w", err)
		}
		opts = append(opts, httpclient.Body(raw), httpclient.Header("Content-Type", "application/json"))
	}

	return c.http.Do(ctx, method, path, opts...)
}

func parseError(status int, body []byte) error {
	var envelope struct {
		Status  bool   `json:"status"`
		Code    string `json:"code"`
		Message string `json:"message"`
		Error   string `json:"error"`
	}
	_ = json.Unmarshal(body, &envelope)

	message := envelope.Message
	if message == "" {
		message = envelope.Error
	}
	if message == "" {
		message = http.StatusText(status)
	}
	return &APIError{StatusCode: status, Code: envelope.Code, Message: message}
}

func decode(body []byte, out any) error {
	if out == nil || len(body) == 0 {
		return nil
	}
	var envelope struct {
		Status  bool            `json:"status"`
		Data    json.RawMessage `json:"data"`
		Message string          `json:"message"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return fmt.Errorf("decode core api response: %w", err)
	}
	if len(envelope.Data) == 0 || string(envelope.Data) == "null" {
		return nil
	}
	if err := json.Unmarshal(envelope.Data, out); err != nil {
		return fmt.Errorf("decode core api data: %w", err)
	}
	return nil
}

func retryableStatus(status int) bool {
	switch status {
	case http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout, http.StatusTooManyRequests:
		return true
	default:
		return false
	}
}

func sleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
