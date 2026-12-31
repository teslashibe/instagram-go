package instagram

import (
	"errors"
	"fmt"
)

var (
	ErrInvalidAuth = errors.New("instagram: invalid auth")

	ErrSessionExpired = errors.New("instagram: session expired or invalidated")

	ErrRateLimited = errors.New("instagram: rate limited")

	ErrWriteSoftBlock = errors.New("instagram: write soft-blocked")

	ErrChallengeRequired = errors.New("instagram: checkpoint / challenge required")

	ErrFeedbackRequired = errors.New("instagram: feedback required")

	ErrProcessingFailed = errors.New("instagram: media processing failed")

	ErrProcessingTimeout = errors.New("instagram: media processing timed out")

	ErrPartialUpload = errors.New("instagram: partial upload")

	ErrUploadTooLarge = errors.New("instagram: upload too large")

	ErrInvalidPublishInput = errors.New("instagram: invalid publishing input")

	ErrPublishingCaptureRequired = errors.New("instagram: verified publishing capture required")

	ErrNotFound = errors.New("instagram: not found")

	ErrPrivateAccount = errors.New("instagram: private account")

	ErrMediaUnavailable = errors.New("instagram: media unavailable")

	ErrCSRF = errors.New("instagram: csrf token rejected")

	ErrAccountMismatch = errors.New("instagram: authenticated account mismatch")

	ErrMutationPrecondition = errors.New("instagram: mutation precondition failed")

	ErrUnexpectedResponse = errors.New("instagram: unexpected response")
)

type AccountMismatchError struct {
	ExpectedAccountID string
	ActualAccountID   string
}

func (e *AccountMismatchError) Error() string {
	return fmt.Sprintf("%s: expected account %q, got %q", ErrAccountMismatch, e.ExpectedAccountID, e.ActualAccountID)
}

func (e *AccountMismatchError) Unwrap() error { return ErrAccountMismatch }

type MutationPreconditionError struct {
	Field  string
	Reason string
}

func (e *MutationPreconditionError) Error() string {
	if e.Field == "" {
		return fmt.Sprintf("%s: %s", ErrMutationPrecondition, e.Reason)
	}
	return fmt.Sprintf("%s: %s: %s", ErrMutationPrecondition, e.Field, e.Reason)
}

func (e *MutationPreconditionError) Unwrap() error { return ErrMutationPrecondition }

type APIError struct {
	StatusCode int
	Status     string
	Method     string
	URL        string
	Body       string
}

func (e *APIError) Error() string {
	body := e.Body
	if len(body) > 240 {
		body = body[:240] + "…"
	}
	return fmt.Sprintf("instagram: %s %s -> %d %s: %s", e.Method, e.URL, e.StatusCode, e.Status, body)
}
