package memory

import (
	"context"
	"fmt"
	"sync"
	"time"

	"ticketing-api/internal/booking"
)

type idemKey struct {
	userID string
	key    string
}

type idemEntry struct {
	requestHash string
	done        bool
	response    booking.StoredResponse
	createdAt   time.Time
}

type Idempotency struct {
	mu      sync.Mutex
	entries map[idemKey]*idemEntry
}

var _ booking.IdempotencyStore = (*Idempotency)(nil)

func NewIdempotency() *Idempotency {
	return &Idempotency{entries: make(map[idemKey]*idemEntry)}
}

func (s *Idempotency) Claim(ctx context.Context, userID, key, requestHash string) (*booking.StoredResponse, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	k := idemKey{userID: userID, key: key}
	e, ok := s.entries[k]
	switch {
	case !ok:
		s.entries[k] = &idemEntry{requestHash: requestHash, createdAt: time.Now()}
		return nil, nil
	case e.requestHash != requestHash:
		return nil, fmt.Errorf("key %q: %w", key, booking.ErrKeyReused)
	case !e.done:
		return nil, fmt.Errorf("key %q: %w", key, booking.ErrKeyInProgress)
	}
	resp := e.response
	return &resp, nil
}

func (s *Idempotency) Complete(ctx context.Context, userID, key string, resp booking.StoredResponse) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e, ok := s.entries[idemKey{userID: userID, key: key}]; ok {
		e.done = true
		e.response = resp
	}
	return nil
}

func (s *Idempotency) Abandon(ctx context.Context, userID, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	k := idemKey{userID: userID, key: key}
	if e, ok := s.entries[k]; ok && !e.done {
		delete(s.entries, k)
	}
	return nil
}

func (s *Idempotency) DeleteExpired(ctx context.Context, maxAge time.Duration) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cutoff := time.Now().Add(-maxAge)
	var n int64
	for k, e := range s.entries {
		if e.createdAt.Before(cutoff) {
			delete(s.entries, k)
			n++
		}
	}
	return n, nil
}
