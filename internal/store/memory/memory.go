package memory

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"ticketing-api/internal/booking"
)

type Store struct {
	events   map[string]booking.Event
	seats    map[string]map[string]booking.Seat
	bookings map[string]booking.Booking
	nextID   int //can make this an atomic int if we want to support concurrent access in the future
}

var _ booking.Store = (*Store)(nil)

func New() *Store {
	return &Store{
		events:   make(map[string]booking.Event),
		seats:    make(map[string]map[string]booking.Seat),
		bookings: make(map[string]booking.Booking),
	}
}

func (s *Store) AddEvent(event booking.Event, seatIDs ...string) {
	s.events[event.ID] = event
	seats := make(map[string]booking.Seat, len(seatIDs))
	for _, id := range seatIDs {
		seats[id] = booking.Seat{ID: id, EventID: event.ID, Status: booking.SeatAvailable}
	}
	s.seats[event.ID] = seats
}

func (s *Store) ListSeats(ctx context.Context, eventID string) ([]booking.Seat, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	seats, ok := s.seats[eventID]
	if !ok {
		return nil, fmt.Errorf("event %q: %w", eventID, booking.ErrNotFound)
	}
	return slices.SortedFunc(maps.Values(seats), func(a, b booking.Seat) int {
		return strings.Compare(a.ID, b.ID)
	}), nil
}

func (s *Store) Book(ctx context.Context, eventID, seatID, userID string) (booking.Booking, error) {
	if err := ctx.Err(); err != nil {
		return booking.Booking{}, err
	}
	seats, ok := s.seats[eventID]
	if !ok {
		return booking.Booking{}, fmt.Errorf("event %q: %w", eventID, booking.ErrNotFound)
	}
	seat, ok := seats[seatID]
	if !ok {
		return booking.Booking{}, fmt.Errorf("seat %q: %w", seatID, booking.ErrNotFound)
	}

	if seat.Status != booking.SeatAvailable {
		return booking.Booking{}, fmt.Errorf("seat %q: %w", seatID, booking.ErrSeatTaken)
	}

	seat.Status = booking.SeatBooked
	seats[seatID] = seat

	s.nextID++
	b := booking.Booking{
		ID:        fmt.Sprintf("b-%d", s.nextID),
		EventID:   eventID,
		SeatID:    seatID,
		UserID:    userID,
		CreatedAt: time.Now(),
	}
	s.bookings[b.ID] = b
	return b, nil
}
