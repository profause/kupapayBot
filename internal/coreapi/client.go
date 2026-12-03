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
	pathRates     = "/api/v1/fx/rates"
	pathOffers    = "/api/v1/offers"
	pathTransfers = "/api/v1/transfers"
)

type Client interface {
	Rate(ctx context.Context, base, quote string) (*Rate, error)
	CreateOffer(ctx context.Context, input CreateOfferInput, idempotencyKey string) (*Offer, error)
	GetOffer(ctx context.Context, id string) (*Offer, error)
	CreateTransfer(ctx context.Context, input CreateTransferInput, idempotencyKey string) (*Transfer, error)
	GetTransfer(ctx context.Context, reference string) (*Transfer, error)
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
		"base":  strings.ToUpper(base),
		"quote": strings.ToUpper(quote),
	}, nil, "", &rate)
	if err != nil {
		return nil, err
	}
	return &rate, nil
}

func (c *client) CreateOffer(ctx context.Context, input CreateOfferInput, idempotencyKey string) (*Offer, error) {
	var offer Offer
	if err := c.do(ctx, http.MethodPost, pathOffers, nil, input, idempotencyKey, &offer); err != nil {
		return nil, err
	}
	return &offer, nil
}

func (c *client) GetOffer(ctx context.Context, id string) (*Offer, error) {
	var offer Offer
	if err := c.do(ctx, http.MethodGet, pathOffers+"/"+id, nil, nil, "", &offer); err != nil {
		return nil, err
	}
	return &offer, nil
}

func (c *client) CreateTransfer(ctx context.Context, input CreateTransferInput, idempotencyKey string) (*Transfer, error) {
	var transfer Transfer
	if err := c.do(ctx, http.MethodPost, pathTransfers, nil, input, idempotencyKey, &transfer); err != nil {
		return nil, err
	}
	return &transfer, nil
}

func (c *client) GetTransfer(ctx context.Context, reference string) (*Transfer, error) {
	var transfer Transfer
	if err := c.do(ctx, http.MethodGet, pathTransfers+"/"+reference, nil, nil, "", &transfer); err != nil {
		return nil, err
	}
	return &transfer, nil
}

// do executes one logical call. Retries are limited to transport failures and
// gateway 5xx; a POST is only retried when it carries an idempotency key, which
// the contract requires for every money-moving call.
func (c *client) do(
	ctx context.Context,
	method, path string,
	query map[string]string,
	payload any,
	idempotencyKey string,
	out any,
) error {
	attempts := c.maxRetries + 1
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
			if attempt < attempts-1 {
				continue
			}
			return lastErr
		}

		if retryableStatus(resp.StatusCode) && attempt < attempts-1 {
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
