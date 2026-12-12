package memory

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"ticketing-api/internal/booking"
)

type seatState struct {
	id        string
	label     string
	status    booking.SeatStatus
	holdID    string
	heldBy    string
	heldUntil time.Time
}

func (s *seatState) free(now time.Time) bool {
	return s.status == booking.SeatAvailable || s.holdExpired(now)
}

func (s *seatState) holdExpired(now time.Time) bool {
	return s.status == booking.SeatHeld && now.After(s.heldUntil)
}

type eventState struct {
	mu    sync.RWMutex
	event booking.Event
	seats map[string]*seatState
}

type holdRef struct {
	eventID string
	seatID  string
}

type Store struct {
	mu     sync.RWMutex
	events map[string]*eventState

	holdsMu sync.Mutex
	holds   map[string]holdRef

	bookingsMu sync.Mutex
	bookings   map[string]booking.Booking

	nextID atomic.Int64
}

var _ booking.Store = (*Store)(nil) // this ensures that Store implements the booking.Store interface at compile time

func New() *Store {
	return &Store{
		events:   make(map[string]*eventState),
		holds:    make(map[string]holdRef),
		bookings: make(map[string]booking.Booking),
	}
}

func (s *Store) newID(prefix string) string {
	return fmt.Sprintf("%s-%d", prefix, s.nextID.Add(1))
}

func (s *Store) AddEvent(event booking.Event, seatIDs ...string) {
	seats := make(map[string]*seatState, len(seatIDs))
	for _, id := range seatIDs {
		seats[id] = &seatState{id: id, label: id, status: booking.SeatAvailable}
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
	now := time.Now()
	seats := make([]booking.Seat, 0, len(ev.seats))
	for seat := range maps.Values(ev.seats) {
		status := seat.status
		if seat.holdExpired(now) {
			status = booking.SeatAvailable
		}
		seats = append(seats, booking.Seat{ID: seat.id, EventID: eventID, Label: seat.label, Status: status})
	}
	slices.SortFunc(seats, func(a, b booking.Seat) int { return strings.Compare(a.Label, b.Label) })
	return seats, nil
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
	if !seat.free(time.Now()) {
		return booking.Booking{}, fmt.Errorf("seat %q: %w", seatID, booking.ErrSeatTaken)
	}

	seat.status = booking.SeatBooked
	seat.holdID, seat.heldBy = "", ""
	return s.recordBooking(eventID, seatID, userID), nil
}

func (s *Store) Hold(ctx context.Context, eventID, seatID, userID string, ttl time.Duration) (booking.Hold, error) {
	if err := ctx.Err(); err != nil {
		return booking.Hold{}, err
	}
	ev, err := s.event(eventID)
	if err != nil {
		return booking.Hold{}, err
	}

	ev.mu.Lock()
	defer ev.mu.Unlock()

	seat, ok := ev.seats[seatID]
	if !ok {
		return booking.Hold{}, fmt.Errorf("seat %q: %w", seatID, booking.ErrNotFound)
	}
	now := time.Now()
	if !seat.free(now) {
		return booking.Hold{}, fmt.Errorf("seat %q: %w", seatID, booking.ErrSeatTaken)
	}

	h := booking.Hold{
		ID:        s.newID("h"),
		EventID:   eventID,
		SeatID:    seatID,
		UserID:    userID,
		ExpiresAt: now.Add(ttl),
	}
	seat.status = booking.SeatHeld
	seat.holdID, seat.heldBy, seat.heldUntil = h.ID, userID, h.ExpiresAt
	s.indexHold(h.ID, holdRef{eventID: eventID, seatID: seatID})
	return h, nil
}

func (s *Store) Confirm(ctx context.Context, holdID, userID string) (booking.Booking, error) {
	if err := ctx.Err(); err != nil {
		return booking.Booking{}, err
	}
	ev, seat, unlock, err := s.lockHeldSeat(holdID)
	if err != nil {
		return booking.Booking{}, err
	}
	defer unlock()

	if err := checkHolder(seat, holdID, userID); err != nil {
		return booking.Booking{}, err
	}
	seat.status = booking.SeatBooked
	return s.recordBooking(ev.event.ID, seat.id, userID), nil
}

func (s *Store) Release(ctx context.Context, holdID, userID string) (booking.Hold, error) {
	if err := ctx.Err(); err != nil {
		return booking.Hold{}, err
	}
	ev, seat, unlock, err := s.lockHeldSeat(holdID)
	if err != nil {
		return booking.Hold{}, err
	}
	defer unlock()

	err = checkHolder(seat, holdID, userID)
	switch {
	case err == nil:
		seat.status = booking.SeatAvailable
		return booking.Hold{
			ID:        holdID,
			EventID:   ev.event.ID,
			SeatID:    seat.id,
			UserID:    userID,
			ExpiresAt: seat.heldUntil,
		}, nil
	case errors.Is(err, booking.ErrHoldExpired):
		return booking.Hold{}, nil
	default:
		return booking.Hold{}, err
	}
}

func checkHolder(seat *seatState, holdID, userID string) error {
	switch {
	case seat.heldBy != userID:
		return fmt.Errorf("hold %q: %w", holdID, booking.ErrNotYourHold)
	case seat.status == booking.SeatBooked:
		return fmt.Errorf("hold %q: %w", holdID, booking.ErrHoldConfirmed)
	case seat.status != booking.SeatHeld || seat.holdExpired(time.Now()):
		return fmt.Errorf("hold %q: %w", holdID, booking.ErrHoldExpired)
	}
	return nil
}

func (s *Store) lockHeldSeat(holdID string) (*eventState, *seatState, func(), error) {
	notFound := fmt.Errorf("hold %q: %w", holdID, booking.ErrNotFound)

	ref, ok := s.lookupHold(holdID)
	if !ok {
		return nil, nil, nil, notFound
	}
	ev, err := s.event(ref.eventID)
	if err != nil {
		return nil, nil, nil, notFound
	}

	ev.mu.Lock()
	seat := ev.seats[ref.seatID]
	if seat == nil || seat.holdID != holdID {
		ev.mu.Unlock()
		return nil, nil, nil, notFound
	}
	return ev, seat, ev.mu.Unlock, nil
}

func (s *Store) ReleaseExpiredHolds(ctx context.Context) ([]string, error) {
	s.mu.RLock()
	events := slices.Collect(maps.Values(s.events))
	s.mu.RUnlock()

	var changed []string
	for _, ev := range events {
		if err := ctx.Err(); err != nil {
			return changed, err
		}
		if releaseExpired(ev, time.Now()) > 0 {
			changed = append(changed, ev.event.ID)
		}
	}
	return changed, nil
}

func releaseExpired(ev *eventState, now time.Time) int64 {
	ev.mu.Lock()
	defer ev.mu.Unlock()
	var n int64
	for _, seat := range ev.seats {
		if seat.holdExpired(now) {
			seat.status = booking.SeatAvailable
			n++
		}
	}
	return n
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

func (s *Store) recordBooking(eventID, seatID, userID string) booking.Booking {
	b := booking.Booking{
		ID:        s.newID("b"),
		EventID:   eventID,
		SeatID:    seatID,
		UserID:    userID,
		CreatedAt: time.Now(),
	}
	s.bookingsMu.Lock()
	defer s.bookingsMu.Unlock()
	s.bookings[b.ID] = b
	return b
}

func (s *Store) indexHold(holdID string, ref holdRef) {
	s.holdsMu.Lock()
	defer s.holdsMu.Unlock()
	s.holds[holdID] = ref
}

func (s *Store) lookupHold(holdID string) (holdRef, bool) {
	s.holdsMu.Lock()
	defer s.holdsMu.Unlock()
	ref, ok := s.holds[holdID]
	return ref, ok
}
