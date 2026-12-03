package coreapi

import (
	"errors"
	"fmt"
)

// ErrUnavailable means the core API could not be reached or kept failing with
// 5xx. The bot surfaces a generic "try again" reply; it never fabricates data.
var ErrUnavailable = errors.New("core api unavailable")

// APIError is a non-2xx response from the core API.
type APIError struct {
	StatusCode int
	Code       string
	Message    string
}

func (e *APIError) Error() string {
	if e.Code != "" {
		return fmt.Sprintf("core api %d (%s): %s", e.StatusCode, e.Code, e.Message)
	}
	return fmt.Sprintf("core api %d: %s", e.StatusCode, e.Message)
}

// Known business codes the bot maps to user-facing copy.
const (
	CodeOfferExpired          = "OFFER_EXPIRED"
	CodeOfferNotFound         = "OFFER_NOT_FOUND"
	CodeTransferNotFound      = "TRANSFER_NOT_FOUND"
	CodeRateUnavailable       = "RATE_UNAVAILABLE"
	CodeInsufficientLiquidity = "INSUFFICIENT_LIQUIDITY"
	CodeAmountOutOfRange      = "AMOUNT_OUT_OF_RANGE"
	CodeUnsupportedMethod     = "UNSUPPORTED_PAYOUT_METHOD"
	CodeDuplicate             = "DUPLICATE"
)

// IsCode reports whether err is an APIError carrying code.
func IsCode(err error, code string) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.Code == code
}

// CodeOf returns the business code of err, or "" when it is not an APIError.
func CodeOf(err error) string {
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return apiErr.Code
	}
	return ""
}
