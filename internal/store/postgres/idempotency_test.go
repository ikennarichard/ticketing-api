package postgres_test

import (
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"ticketing-api/internal/booking"
	"ticketing-api/internal/store/postgres"
)

func TestIdempotencyLifecycle(t *testing.T) {
	idem := postgres.NewIdempotency(newPool(t))
	user := fmt.Sprintf("user-%d", time.Now().UnixNano())

	stored, err := idem.Claim(t.Context(), user, "k1", "hash-a")
	if err != nil || stored != nil {
		t.Fatalf("first Claim() = %v, %v; want nil, nil", stored, err)
	}

	_, err = idem.Claim(t.Context(), user, "k1", "hash-a")
	wantIs(t, "Claim while in progress", err, booking.ErrKeyInProgress)

	_, err = idem.Claim(t.Context(), user, "k1", "hash-b")
	wantIs(t, "Claim with different hash", err, booking.ErrKeyReused)

	want := booking.StoredResponse{Status: 201, Body: []byte(`{"hold_id":"h1"}`)}
	if err := idem.Complete(t.Context(), user, "k1", want); err != nil {
		t.Fatal(err)
	}
	stored, err = idem.Claim(t.Context(), user, "k1", "hash-a")
	if err != nil || stored == nil || stored.Status != 201 || string(stored.Body) != string(want.Body) {
		t.Fatalf("Claim after Complete = %+v, %v; want stored 201 response", stored, err)
	}

	if _, err := idem.Claim(t.Context(), user, "k2", "hash-a"); err != nil {
		t.Fatal(err)
	}
	if err := idem.Abandon(t.Context(), user, "k2"); err != nil {
		t.Fatal(err)
	}
	if stored, err := idem.Claim(t.Context(), user, "k2", "hash-a"); err != nil || stored != nil {
		t.Errorf("Claim after Abandon = %v, %v; want a fresh claim", stored, err)
	}
}

func TestIdempotencyConcurrentClaims(t *testing.T) {
	idem := postgres.NewIdempotency(newPool(t))
	user := fmt.Sprintf("user-%d", time.Now().UnixNano())

	var (
		wg      sync.WaitGroup
		claimed atomic.Int64
		start   = make(chan struct{})
	)
	for range buyers {
		wg.Go(func() {
			<-start
			stored, err := idem.Claim(t.Context(), user, "same", "hash")
			switch {
			case err == nil && stored == nil:
				claimed.Add(1)
			case errors.Is(err, booking.ErrKeyInProgress):
			default:
				t.Errorf("Claim() = %v, %v", stored, err)
			}
		})
	}
	close(start)
	wg.Wait()

	if got := claimed.Load(); got != 1 {
		t.Errorf("successful claims = %d, want exactly 1", got)
	}
}

func wantIs(t *testing.T, what string, got, want error) {
	t.Helper()
	if !errors.Is(got, want) {
		t.Errorf("%s: error = %v, want %v", what, got, want)
	}
}
