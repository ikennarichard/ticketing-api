package cached

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math/rand/v2"
	"slices"
	"sync/atomic"
	"time"

	"golang.org/x/sync/singleflight"

	"ticketing-api/internal/booking"
)

const (
	DefaultSeatsTTL    = 5 * time.Second
	DefaultCallTimeout = 50 * time.Millisecond
	loadTimeout        = 5 * time.Second
	ttlJitterFraction  = 0.2
	warnInterval       = time.Second
)

type Stats struct {
	Hits   int64
	Misses int64
	Errors int64
	Loads  int64
}

type Store struct {
	inner       booking.Store
	cache       Cache
	log         *slog.Logger
	seatsTTL    time.Duration
	callTimeout time.Duration

	loads singleflight.Group

	hits, misses, errs, dbLoads atomic.Int64

	lastWarn        atomic.Int64
	suppressedWarns atomic.Int64
}

var _ booking.Store = (*Store)(nil)

type Option func(*Store)

func WithCallTimeout(d time.Duration) Option {
	return func(s *Store) { s.callTimeout = d }
}

func New(inner booking.Store, cache Cache, log *slog.Logger, opts ...Option) *Store {
	s := &Store{
		inner:       inner,
		cache:       cache,
		log:         log,
		seatsTTL:    DefaultSeatsTTL,
		callTimeout: DefaultCallTimeout,
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

func (s *Store) Stats() Stats {
	return Stats{
		Hits:   s.hits.Load(),
		Misses: s.misses.Load(),
		Errors: s.errs.Load(),
		Loads:  s.dbLoads.Load(),
	}
}

func SeatsKey(eventID string) string {
	return "seats:v1:" + eventID
}

type cachedSeat struct {
	ID      string             `json:"seat_id"`
	EventID string             `json:"event_id"`
	Label   string             `json:"label"`
	Status  booking.SeatStatus `json:"status"`
}

func (s *Store) ListSeats(ctx context.Context, eventID string) ([]booking.Seat, error) {
	key := SeatsKey(eventID)
	if seats, ok := s.readCache(ctx, key); ok {
		return seats, nil
	}

	result := s.loads.DoChan(key, func() (any, error) {
		return s.loadSeats(context.WithoutCancel(ctx), key, eventID)
	})
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case res := <-result:
		if res.Err != nil {
			return nil, res.Err
		}
		return slices.Clone(res.Val.([]booking.Seat)), nil
	}
}

func (s *Store) readCache(ctx context.Context, key string) ([]booking.Seat, bool) {
	ctx, cancel := context.WithTimeout(ctx, s.callTimeout)
	defer cancel()

	raw, err := s.cache.Get(ctx, key)
	switch {
	case errors.Is(err, ErrMiss):
		s.misses.Add(1)
		return nil, false
	case err != nil:
		s.cacheFailed(ctx, "get", key, err)
		return nil, false
	}

	var cached []cachedSeat
	if err := json.Unmarshal(raw, &cached); err != nil {
		s.cacheFailed(ctx, "decode", key, err)
		return nil, false
	}
	s.hits.Add(1)

	seats := make([]booking.Seat, len(cached))
	for i, c := range cached {
		seats[i] = booking.Seat{ID: c.ID, EventID: c.EventID, Label: c.Label, Status: c.Status}
	}
	return seats, true
}

func (s *Store) loadSeats(ctx context.Context, key, eventID string) ([]booking.Seat, error) {
	ctx, cancel := context.WithTimeout(ctx, loadTimeout)
	defer cancel()

	s.dbLoads.Add(1)
	seats, err := s.inner.ListSeats(ctx, eventID)
	if err != nil {
		return nil, err
	}
	s.writeCache(ctx, key, seats)
	return seats, nil
}

func (s *Store) writeCache(ctx context.Context, key string, seats []booking.Seat) {
	cached := make([]cachedSeat, len(seats))
	for i, seat := range seats {
		cached[i] = cachedSeat{ID: seat.ID, EventID: seat.EventID, Label: seat.Label, Status: seat.Status}
	}
	raw, err := json.Marshal(cached)
	if err != nil {
		s.cacheFailed(ctx, "encode", key, err)
		return
	}

	ctx, cancel := context.WithTimeout(ctx, s.callTimeout)
	defer cancel()
	if err := s.cache.Set(ctx, key, raw, jitter(s.seatsTTL)); err != nil {
		s.cacheFailed(ctx, "set", key, err)
	}
}

func (s *Store) invalidate(ctx context.Context, eventIDs ...string) {
	if len(eventIDs) == 0 {
		return
	}
	keys := make([]string, len(eventIDs))
	for i, id := range eventIDs {
		keys[i] = SeatsKey(id)
	}

	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.callTimeout)
	defer cancel()
	if err := s.cache.Del(ctx, keys...); err != nil {
		s.cacheFailed(ctx, "del", keys[0], err)
	}
}

func (s *Store) cacheFailed(ctx context.Context, op, key string, err error) {
	s.errs.Add(1)

	now := time.Now().UnixNano()
	last := s.lastWarn.Load()
	if now-last < int64(warnInterval) || !s.lastWarn.CompareAndSwap(last, now) {
		s.suppressedWarns.Add(1)
		return
	}
	s.log.WarnContext(ctx, "cache operation failed, falling back",
		"op", op, "key", key, "err", err,
		"suppressed_since_last_warning", s.suppressedWarns.Swap(0))
}

func jitter(ttl time.Duration) time.Duration {
	spread := float64(ttl) * ttlJitterFraction
	return ttl + time.Duration((rand.Float64()*2-1)*spread)
}

func (s *Store) Book(ctx context.Context, eventID, seatID, userID string) (booking.Booking, error) {
	b, err := s.inner.Book(ctx, eventID, seatID, userID)
	if err == nil {
		s.invalidate(ctx, eventID)
	}
	return b, err
}

func (s *Store) Hold(ctx context.Context, eventID, seatID, userID string, ttl time.Duration) (booking.Hold, error) {
	h, err := s.inner.Hold(ctx, eventID, seatID, userID, ttl)
	if err == nil {
		s.invalidate(ctx, eventID)
	}
	return h, err
}

func (s *Store) Confirm(ctx context.Context, holdID, userID string) (booking.Booking, error) {
	b, err := s.inner.Confirm(ctx, holdID, userID)
	if err == nil {
		s.invalidate(ctx, b.EventID)
	}
	return b, err
}

func (s *Store) Release(ctx context.Context, holdID, userID string) (booking.Hold, error) {
	h, err := s.inner.Release(ctx, holdID, userID)
	if err == nil && h.EventID != "" {
		s.invalidate(ctx, h.EventID)
	}
	return h, err
}

func (s *Store) ReleaseExpiredHolds(ctx context.Context) ([]string, error) {
	eventIDs, err := s.inner.ReleaseExpiredHolds(ctx)
	s.invalidate(ctx, eventIDs...)
	return eventIDs, err
}

func (s *Store) GetBooking(ctx context.Context, bookingID string) (booking.Booking, error) {
	return s.inner.GetBooking(ctx, bookingID)
}
