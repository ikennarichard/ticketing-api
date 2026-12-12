package memory

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"ticketing-api/internal/booking"
)

type eventState struct {
	mu    sync.RWMutex
	event booking.Event
	seats map[string]booking.Seat
}

type Store struct {
	mu     sync.RWMutex
	events map[string]*eventState

	bookingsMu sync.Mutex
	bookings   map[string]booking.Booking
	nextID     atomic.Int64
}

var _ booking.Store = (*Store)(nil) // this ensures that Store implements the booking.Store interface at compile time

func New() *Store {
	return &Store{
		events:   make(map[string]*eventState),
		bookings: make(map[string]booking.Booking),
	}
}

func (s *Store) AddEvent(event booking.Event, seatIDs ...string) {
	seats := make(map[string]booking.Seat, len(seatIDs))
	for _, id := range seatIDs {
		seats[id] = booking.Seat{ID: id, EventID: event.ID, Label: id, Status: booking.SeatAvailable}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.events[event.ID] = &eventState{event: event, seats: seats}
}

func (s *Store) event(eventID string) (*eventState, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	ev, ok := s.events[eventID]
	if !ok {
		return nil, fmt.Errorf("event %q: %w", eventID, booking.ErrNotFound)
	}
	return ev, nil
}

func (s *Store) ListSeats(ctx context.Context, eventID string) ([]booking.Seat, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	ev, err := s.event(eventID)
	if err != nil {
		return nil, err
	}

	ev.mu.RLock()
	defer ev.mu.RUnlock()
	return slices.SortedFunc(maps.Values(ev.seats), func(a, b booking.Seat) int {
		return strings.Compare(a.ID, b.ID)
	}), nil
}

func (s *Store) Book(ctx context.Context, eventID, seatID, userID string) (booking.Booking, error) {
	if err := ctx.Err(); err != nil {
		return booking.Booking{}, err
	}
	ev, err := s.event(eventID)
	if err != nil {
		return booking.Booking{}, err
	}

	ev.mu.Lock()
	defer ev.mu.Unlock()

	seat, ok := ev.seats[seatID]
	if !ok {
		return booking.Booking{}, fmt.Errorf("seat %q: %w", seatID, booking.ErrNotFound)
	}
	if seat.Status != booking.SeatAvailable {
		return booking.Booking{}, fmt.Errorf("seat %q: %w", seatID, booking.ErrSeatTaken)
	}

	seat.Status = booking.SeatBooked
	ev.seats[seatID] = seat

	b := booking.Booking{
		ID:        fmt.Sprintf("b-%d", s.nextID.Add(1)),
		EventID:   eventID,
		SeatID:    seatID,
		UserID:    userID,
		CreatedAt: time.Now(),
	}
	s.saveBooking(b)
	return b, nil
}

func (s *Store) GetBooking(ctx context.Context, bookingID string) (booking.Booking, error) {
	if err := ctx.Err(); err != nil {
		return booking.Booking{}, err
	}
	s.bookingsMu.Lock()
	defer s.bookingsMu.Unlock()
	b, ok := s.bookings[bookingID]
	if !ok {
		return booking.Booking{}, fmt.Errorf("booking %q: %w", bookingID, booking.ErrNotFound)
	}
	return b, nil
}

func (s *Store) saveBooking(b booking.Booking) {
	s.bookingsMu.Lock()
	defer s.bookingsMu.Unlock()
	s.bookings[b.ID] = b
}
