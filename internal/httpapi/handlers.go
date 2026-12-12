package httpapi

import (
	"log/slog"
	"net/http"
	"strings"
	"time"

	"ticketing-api/internal/booking"
)

type Server struct {
	store   booking.Store
	idem    booking.IdempotencyStore
	holdTTL time.Duration
}

func NewHandler(store booking.Store, idem booking.IdempotencyStore, log *slog.Logger) http.Handler {
	s := &Server{store: store, idem: idem, holdTTL: booking.DefaultHoldTTL}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /events/{id}/seats", s.listSeats)
	mux.HandleFunc("POST /events/{id}/bookings", s.createBooking)
	mux.HandleFunc("GET /bookings/{id}", s.getBooking)
	mux.HandleFunc("POST /events/{id}/holds", s.idempotent(s.createHold))
	mux.HandleFunc("POST /holds/{id}/confirm", s.idempotent(s.confirmHold))
	mux.HandleFunc("DELETE /holds/{id}", s.releaseHold)

	return withRequestLogging(log, mux)
}

type seatResponse struct {
	ID     string `json:"seat_id"`
	Label  string `json:"label"`
	Status string `json:"status"`
}

type bookingResponse struct {
	ID        string    `json:"booking_id"`
	EventID   string    `json:"event_id"`
	SeatID    string    `json:"seat_id"`
	UserID    string    `json:"user_id"`
	CreatedAt time.Time `json:"created_at"`
}

func toBookingResponse(b booking.Booking) bookingResponse {
	return bookingResponse{
		ID:        b.ID,
		EventID:   b.EventID,
		SeatID:    b.SeatID,
		UserID:    b.UserID,
		CreatedAt: b.CreatedAt,
	}
}

func (s *Server) listSeats(w http.ResponseWriter, r *http.Request) {
	seats, err := s.store.ListSeats(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, r, err)
		return
	}

	resp := make([]seatResponse, len(seats))
	for i, seat := range seats {
		resp[i] = seatResponse{ID: seat.ID, Label: seat.Label, Status: string(seat.Status)}
	}
	writeJSON(w, r, http.StatusOK, resp)
}

type createBookingRequest struct {
	SeatID string `json:"seat_id"`
	UserID string `json:"user_id"`
}

func (req createBookingRequest) validate() error {
	switch {
	case strings.TrimSpace(req.SeatID) == "":
		return invalid("seat_id is required")
	case strings.TrimSpace(req.UserID) == "":
		return invalid("user_id is required")
	}
	return nil
}

func (s *Server) createBooking(w http.ResponseWriter, r *http.Request) {
	var req createBookingRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, err)
		return
	}
	if err := req.validate(); err != nil {
		writeError(w, r, err)
		return
	}

	b, err := s.store.Book(r.Context(), r.PathValue("id"), req.SeatID, req.UserID)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusCreated, toBookingResponse(b))
}

func (s *Server) getBooking(w http.ResponseWriter, r *http.Request) {
	b, err := s.store.GetBooking(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, toBookingResponse(b))
}
