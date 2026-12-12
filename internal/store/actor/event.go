package actor

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"ticketing-api/internal/booking"
)

type eventActor struct {
	ops     chan func(*eventState)
	stopped chan struct{}
	state   *eventState
}

func newEventActor(e EventSeats) *eventActor {
	st := &eventState{
		eventID:  e.Event.ID,
		seats:    make(map[string]*seat, len(e.SeatIDs)),
		holds:    make(map[string]string),
		bookings: make(map[string]booking.Booking),
	}
	for _, id := range e.SeatIDs {
		st.seats[id] = &seat{id: id, status: booking.SeatAvailable}
	}
	return &eventActor{
		ops:     make(chan func(*eventState)),
		stopped: make(chan struct{}),
		state:   st,
	}
}

func (a *eventActor) run(ctx context.Context) {
	defer close(a.stopped)
	for {
		select {
		case op := <-a.ops:
			op(a.state)
		case <-ctx.Done():
			return
		}
	}
}

func (a *eventActor) do(ctx context.Context, op func(*eventState)) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	finished := make(chan struct{})
	wrapped := func(st *eventState) {
		defer close(finished)
		op(st)
	}

	select {
	case a.ops <- wrapped:
	case <-ctx.Done():
		return ctx.Err()
	case <-a.stopped:
		return ErrStopped
	}

	<-finished
	return nil
}

type seat struct {
	id        string
	status    booking.SeatStatus
	holdID    string
	heldBy    string
	heldUntil time.Time
}

func (s *seat) holdExpired(now time.Time) bool {
	return s.status == booking.SeatHeld && now.After(s.heldUntil)
}

func (s *seat) free(now time.Time) bool {
	return s.status == booking.SeatAvailable || s.holdExpired(now)
}

type eventState struct {
	eventID  string
	seats    map[string]*seat
	holds    map[string]string
	bookings map[string]booking.Booking
	nextID   int
}

func (st *eventState) newID(kind string) string {
	st.nextID++
	return fmt.Sprintf("%s%s%s%d", st.eventID, idSeparator, kind, st.nextID)
}

func (st *eventState) snapshot(now time.Time) []booking.Seat {
	out := make([]booking.Seat, 0, len(st.seats))
	for _, s := range st.seats {
		status := s.status
		if s.holdExpired(now) {
			status = booking.SeatAvailable
		}
		out = append(out, booking.Seat{ID: s.id, EventID: st.eventID, Label: s.id, Status: status})
	}
	slices.SortFunc(out, func(a, b booking.Seat) int { return strings.Compare(a.Label, b.Label) })
	return out
}

func (st *eventState) seat(seatID string) (*seat, error) {
	s, ok := st.seats[seatID]
	if !ok {
		return nil, fmt.Errorf("seat %q: %w", seatID, booking.ErrNotFound)
	}
	return s, nil
}

func (st *eventState) book(seatID, userID string, now time.Time) (booking.Booking, error) {
	s, err := st.seat(seatID)
	if err != nil {
		return booking.Booking{}, err
	}
	if !s.free(now) {
		return booking.Booking{}, fmt.Errorf("seat %q: %w", seatID, booking.ErrSeatTaken)
	}
	s.status = booking.SeatBooked
	s.holdID, s.heldBy = "", ""
	return st.record(seatID, userID, now), nil
}

func (st *eventState) hold(seatID, userID string, ttl time.Duration, now time.Time) (booking.Hold, error) {
	s, err := st.seat(seatID)
	if err != nil {
		return booking.Hold{}, err
	}
	if !s.free(now) {
		return booking.Hold{}, fmt.Errorf("seat %q: %w", seatID, booking.ErrSeatTaken)
	}
	h := booking.Hold{ID: st.newID("h"), EventID: st.eventID, SeatID: seatID, UserID: userID, ExpiresAt: now.Add(ttl)}
	s.status = booking.SeatHeld
	s.holdID, s.heldBy, s.heldUntil = h.ID, userID, h.ExpiresAt
	st.holds[h.ID] = seatID
	return h, nil
}

func (st *eventState) heldSeat(holdID, userID string, now time.Time) (*seat, error) {
	seatID, ok := st.holds[holdID]
	s := st.seats[seatID]
	switch {
	case !ok || s == nil || s.holdID != holdID:
		return nil, fmt.Errorf("hold %q: %w", holdID, booking.ErrNotFound)
	case s.heldBy != userID:
		return nil, fmt.Errorf("hold %q: %w", holdID, booking.ErrNotYourHold)
	case s.status == booking.SeatBooked:
		return nil, fmt.Errorf("hold %q: %w", holdID, booking.ErrHoldConfirmed)
	case s.status != booking.SeatHeld || s.holdExpired(now):
		return s, fmt.Errorf("hold %q: %w", holdID, booking.ErrHoldExpired)
	}
	return s, nil
}

func (st *eventState) confirm(holdID, userID string, now time.Time) (booking.Booking, error) {
	s, err := st.heldSeat(holdID, userID, now)
	if err != nil {
		return booking.Booking{}, err
	}
	s.status = booking.SeatBooked
	return st.record(s.id, userID, now), nil
}

func (st *eventState) release(holdID, userID string, now time.Time) (booking.Hold, error) {
	s, err := st.heldSeat(holdID, userID, now)
	switch {
	case err == nil:
		s.status = booking.SeatAvailable
		return booking.Hold{ID: holdID, EventID: st.eventID, SeatID: s.id, UserID: userID, ExpiresAt: s.heldUntil}, nil
	case s != nil:
		return booking.Hold{}, nil
	default:
		return booking.Hold{}, err
	}
}

func (st *eventState) releaseExpired(now time.Time) int {
	n := 0
	for _, s := range st.seats {
		if s.holdExpired(now) {
			s.status = booking.SeatAvailable
			n++
		}
	}
	return n
}

func (st *eventState) record(seatID, userID string, now time.Time) booking.Booking {
	b := booking.Booking{ID: st.newID("b"), EventID: st.eventID, SeatID: seatID, UserID: userID, CreatedAt: now}
	st.bookings[b.ID] = b
	return b
}
