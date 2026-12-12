package httpapi

import (
	"errors"
	"net/http"

	"ticketing-api/internal/booking"
)

func classify(err error) (status int, code, message string) {
	var verr *validationError
	switch {
	case errors.As(err, &verr):
		return http.StatusBadRequest, "invalid_request", verr.msg
	case errors.Is(err, booking.ErrSeatTaken):
		return http.StatusConflict, "seat_taken", "seat is already taken"
	case errors.Is(err, booking.ErrHoldConfirmed):
		return http.StatusConflict, "hold_confirmed", "hold has already been confirmed"
	case errors.Is(err, booking.ErrKeyInProgress):
		return http.StatusConflict, "request_in_progress", "a request with this idempotency key is in progress; retry later"
	case errors.Is(err, booking.ErrKeyReused):
		return http.StatusUnprocessableEntity, "idempotency_key_reused", "idempotency key was already used for a different request"
	case errors.Is(err, booking.ErrHoldExpired):
		return http.StatusGone, "hold_expired", "hold has expired or was released"
	case errors.Is(err, booking.ErrNotYourHold):
		return http.StatusForbidden, "forbidden", "hold belongs to another user"
	case errors.Is(err, booking.ErrNotFound):
		return http.StatusNotFound, "not_found", "resource not found"
	default:
		return http.StatusInternalServerError, "internal", "internal server error"
	}
}
