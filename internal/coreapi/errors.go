package coreapi

import (
	"errors"
	"fmt"
)

// ErrUnavailable means the core API could not be reached or kept failing with
// 5xx. The bot surfaces a generic "try again" reply; it never fabricates data.
var ErrUnavailable = errors.New("core api unavailable")

// ErrTransferNotEligibleForPaymentInstructions means the transfer does not match
// the requested customer, reference, direction, method, or eligible status.
var ErrTransferNotEligibleForPaymentInstructions = errors.New("transfer is not eligible for payment instructions")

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
