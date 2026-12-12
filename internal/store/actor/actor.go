package actor

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"ticketing-api/internal/booking"
)

var ErrStopped = errors.New("store stopped")

const idSeparator = "~"

type EventSeats struct {
	Event   booking.Event
	SeatIDs []string
}

type Store struct {
	actors map[string]*eventActor
}

var _ booking.Store = (*Store)(nil)

func New(ctx context.Context, events ...EventSeats) *Store {
	s := &Store{actors: make(map[string]*eventActor, len(events))}
	for _, e := range events {
		a := newEventActor(e)
		s.actors[e.Event.ID] = a
		go a.run(ctx)
	}
	return s
}

func (s *Store) actorFor(eventID string) (*eventActor, error) {
	a, ok := s.actors[eventID]
	if !ok {
		return nil, fmt.Errorf("event %q: %w", eventID, booking.ErrNotFound)
	}
	return a, nil
}

func (s *Store) actorForID(kind, id string) (*eventActor, error) {
	i := strings.LastIndex(id, idSeparator)
	if i < 0 {
		return nil, fmt.Errorf("%s %q: %w", kind, id, booking.ErrNotFound)
	}
	a, ok := s.actors[id[:i]]
	if !ok {
		return nil, fmt.Errorf("%s %q: %w", kind, id, booking.ErrNotFound)
	}
	return a, nil
}

func (s *Store) ListSeats(ctx context.Context, eventID string) ([]booking.Seat, error) {
	a, err := s.actorFor(eventID)
	if err != nil {
		return nil, err
	}
	var seats []booking.Seat
	err = a.do(ctx, func(st *eventState) {
		seats = st.snapshot(time.Now())
	})
	return seats, err
}

func (s *Store) Book(ctx context.Context, eventID, seatID, userID string) (booking.Booking, error) {
	a, err := s.actorFor(eventID)
	if err != nil {
		return booking.Booking{}, err
	}
	var (
		b     booking.Booking
		opErr error
	)
	if err := a.do(ctx, func(st *eventState) {
		b, opErr = st.book(seatID, userID, time.Now())
	}); err != nil {
		return booking.Booking{}, err
	}
	return b, opErr
}

func (s *Store) Hold(ctx context.Context, eventID, seatID, userID string, ttl time.Duration) (booking.Hold, error) {
	a, err := s.actorFor(eventID)
	if err != nil {
		return booking.Hold{}, err
	}
	var (
		h     booking.Hold
		opErr error
	)
	if err := a.do(ctx, func(st *eventState) {
		h, opErr = st.hold(seatID, userID, ttl, time.Now())
	}); err != nil {
		return booking.Hold{}, err
	}
	return h, opErr
}

func (s *Store) Confirm(ctx context.Context, holdID, userID string) (booking.Booking, error) {
	a, err := s.actorForID("hold", holdID)
	if err != nil {
		return booking.Booking{}, err
	}
	var (
		b     booking.Booking
		opErr error
	)
	if err := a.do(ctx, func(st *eventState) {
		b, opErr = st.confirm(holdID, userID, time.Now())
	}); err != nil {
		return booking.Booking{}, err
	}
	return b, opErr
}

func (s *Store) Release(ctx context.Context, holdID, userID string) (booking.Hold, error) {
	a, err := s.actorForID("hold", holdID)
	if err != nil {
		return booking.Hold{}, err
	}
	var (
		h     booking.Hold
		opErr error
	)
	if err := a.do(ctx, func(st *eventState) {
		h, opErr = st.release(holdID, userID, time.Now())
	}); err != nil {
		return booking.Hold{}, err
	}
	return h, opErr
}

func (s *Store) ReleaseExpiredHolds(ctx context.Context) ([]string, error) {
	var changed []string
	for eventID, a := range s.actors {
		var released int
		if err := a.do(ctx, func(st *eventState) {
			released = st.releaseExpired(time.Now())
		}); err != nil {
			return changed, err
		}
		if released > 0 {
			changed = append(changed, eventID)
		}
	}
	slices.Sort(changed)
	return changed, nil
}

func (s *Store) GetBooking(ctx context.Context, bookingID string) (booking.Booking, error) {
	a, err := s.actorForID("booking", bookingID)
	if err != nil {
		return booking.Booking{}, err
	}
	var (
		b  booking.Booking
		ok bool
	)
	if err := a.do(ctx, func(st *eventState) {
		b, ok = st.bookings[bookingID]
	}); err != nil {
		return booking.Booking{}, err
	}
	if !ok {
		return booking.Booking{}, fmt.Errorf("booking %q: %w", bookingID, booking.ErrNotFound)
	}
	return b, nil
}
