package api

import (
	"encoding/json"
	"errors"
	"net/http"

	"go.temporal.io/api/serviceerror"
	"go.temporal.io/sdk/temporal"

	"flightbooking/internal/shared"
)

// API error codes. The web app reads these from the error body.
const (
	CodeValidation         = "VALIDATION_ERROR"
	CodeFlightNotFound     = "FLIGHT_NOT_FOUND"
	CodeOrderNotFound      = "ORDER_NOT_FOUND"
	CodeInvalidSeat        = "INVALID_SEAT"
	CodeSeatUnavailable    = "SEAT_UNAVAILABLE"
	CodeInvalidState       = "INVALID_STATE"
	CodeBusy               = "BUSY"
	CodeInvalidPaymentCode = "INVALID_PAYMENT_CODE"
	CodeInternal           = "INTERNAL"
)

// apiError is what every error response looks like:
//
//	{"error": {"code": "SEAT_UNAVAILABLE", "message": "...", "details": {"seats": ["1A"]}}}
type apiError struct {
	Status  int            `json:"-"`
	Code    string         `json:"code"`
	Message string         `json:"message"`
	Details map[string]any `json:"details,omitempty"`
}

func (e *apiError) Error() string { return e.Code + ": " + e.Message }

func newAPIError(status int, code, msg string) *apiError {
	return &apiError{Status: status, Code: code, Message: msg}
}

// writeError sends an error response.
func writeError(w http.ResponseWriter, e *apiError) {
	writeJSON(w, e.Status, map[string]any{"error": e})
}

// writeJSON sends a JSON response with the given status code.
func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// fromTemporal turns an error from Temporal into an API error.
//
// Our workflows answer with ApplicationErrors whose Type says what went wrong
// (shared.Err*). Each type maps to one HTTP status. A missing workflow means
// the order doesn't exist. Anything else is an unexpected failure (500).
func fromTemporal(err error, notFoundCode, notFoundMsg string) *apiError {
	var notFound *serviceerror.NotFound
	if errors.As(err, &notFound) {
		return newAPIError(http.StatusNotFound, notFoundCode, notFoundMsg)
	}

	var appErr *temporal.ApplicationError
	if errors.As(err, &appErr) {
		switch appErr.Type() {
		case shared.ErrSeatUnavailable:
			e := newAPIError(http.StatusConflict, CodeSeatUnavailable, appErr.Message())
			var seats []string
			if appErr.HasDetails() && appErr.Details(&seats) == nil {
				e.Details = map[string]any{"seats": seats}
			}
			return e
		case shared.ErrInvalidSeat:
			return newAPIError(http.StatusBadRequest, CodeInvalidSeat, appErr.Message())
		case shared.ErrInvalidState:
			return newAPIError(http.StatusConflict, CodeInvalidState, appErr.Message())
		case shared.ErrBusy:
			return newAPIError(http.StatusConflict, CodeBusy, appErr.Message())
		case shared.ErrInvalidPaymentCode:
			return newAPIError(http.StatusBadRequest, CodeInvalidPaymentCode, appErr.Message())
		}
	}
	return newAPIError(http.StatusInternalServerError, CodeInternal,
		"Something went wrong on our side. Please try again in a moment.")
}
