package httpapi

import (
	"net/http"
	"strings"
	"time"
)

const userIDHeader = "X-User-ID"

func requireUser(r *http.Request) (string, error) {
	userID := strings.TrimSpace(r.Header.Get(userIDHeader))
	if userID == "" {
		return "", invalid("%s header is required", userIDHeader)
	}
	return userID, nil
}

type createHoldRequest struct {
	SeatID string `json:"seat_id"`
}

type holdResponse struct {
	ID        string    `json:"hold_id"`
	EventID   string    `json:"event_id"`
	SeatID    string    `json:"seat_id"`
	ExpiresAt time.Time `json:"expires_at"`
}

func (s *Server) createHold(w http.ResponseWriter, r *http.Request) {
	userID, err := requireUser(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	var req createHoldRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, err)
		return
	}
	if strings.TrimSpace(req.SeatID) == "" {
		writeError(w, r, invalid("seat_id is required"))
		return
	}

	h, err := s.store.Hold(r.Context(), r.PathValue("id"), req.SeatID, userID, s.holdTTL)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusCreated, holdResponse{
		ID:        h.ID,
		EventID:   h.EventID,
		SeatID:    h.SeatID,
		ExpiresAt: h.ExpiresAt,
	})
}

func (s *Server) confirmHold(w http.ResponseWriter, r *http.Request) {
	userID, err := requireUser(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	b, err := s.store.Confirm(r.Context(), r.PathValue("id"), userID)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusCreated, toBookingResponse(b))
}

func (s *Server) releaseHold(w http.ResponseWriter, r *http.Request) {
	userID, err := requireUser(r)
	if err != nil {
		writeError(w, r, err)
		return
	}
	if _, err := s.store.Release(r.Context(), r.PathValue("id"), userID); err != nil {
		writeError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
