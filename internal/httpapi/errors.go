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
	case errors.Is(err, booking.ErrNotFound):
		return http.StatusNotFound, "not_found", "resource not found"
	default:
		return http.StatusInternalServerError, "internal", "internal server error"
	}
}
