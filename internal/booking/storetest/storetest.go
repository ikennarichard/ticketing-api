package storetest

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"ticketing-api/internal/booking"
)

type Setup func(t *testing.T, labels ...string) (store booking.Store, eventID string, seatIDs map[string]string)

const (
	shortTTL      = 200 * time.Millisecond
	pastShortTTL  = 400 * time.Millisecond
	unknownHoldID = "00000000-0000-0000-0000-000000000000"
	buyers        = 100
)

func RunHoldTests(t *testing.T, setup Setup) {
	t.Run("hold then confirm", func(t *testing.T) { testHoldThenConfirm(t, setup) })
	t.Run("held seat is unavailable", func(t *testing.T) { testHeldSeatUnavailable(t, setup) })
	t.Run("hold errors", func(t *testing.T) { testHoldErrors(t, setup) })
	t.Run("expired hold", func(t *testing.T) { testExpiredHold(t, setup) })
	t.Run("release", func(t *testing.T) { testRelease(t, setup) })
	t.Run("reaper", func(t *testing.T) { testReaper(t, setup) })
	t.Run("concurrent holds", func(t *testing.T) { testConcurrentHolds(t, setup) })
	t.Run("concurrent confirms", func(t *testing.T) { testConcurrentConfirms(t, setup) })
	t.Run("holds race direct bookings", func(t *testing.T) { testHoldsRaceBookings(t, setup) })
}

func mustHold(t *testing.T, s booking.Store, eventID, seatID, userID string, ttl time.Duration) booking.Hold {
	t.Helper()
	h, err := s.Hold(t.Context(), eventID, seatID, userID, ttl)
	if err != nil {
		t.Fatalf("Hold(%s, %s) error = %v", seatID, userID, err)
	}
	return h
}

func wantErr(t *testing.T, what string, got, want error) {
	t.Helper()
	if !errors.Is(got, want) {
		t.Errorf("%s: error = %v, want %v", what, got, want)
	}
}

func seatStatus(t *testing.T, s booking.Store, eventID, seatID string) booking.SeatStatus {
	t.Helper()
	seats, err := s.ListSeats(t.Context(), eventID)
	if err != nil {
		t.Fatalf("ListSeats: %v", err)
	}
	for _, seat := range seats {
		if seat.ID == seatID {
			return seat.Status
		}
	}
	t.Fatalf("seat %s not in ListSeats", seatID)
	return ""
}

func testHoldThenConfirm(t *testing.T, setup Setup) {
	s, eventID, seats := setup(t, "A1")

	h := mustHold(t, s, eventID, seats["A1"], "alice", time.Minute)
	if h.ID == "" || h.SeatID != seats["A1"] || h.UserID != "alice" || !h.ExpiresAt.After(time.Now()) {
		t.Errorf("Hold() = %+v", h)
	}
	if got := seatStatus(t, s, eventID, seats["A1"]); got != booking.SeatHeld {
		t.Errorf("status after hold = %s, want held", got)
	}

	b, err := s.Confirm(t.Context(), h.ID, "alice")
	if err != nil {
		t.Fatalf("Confirm() error = %v", err)
	}
	if b.SeatID != seats["A1"] || b.EventID != eventID || b.UserID != "alice" {
		t.Errorf("Confirm() = %+v", b)
	}
	if got := seatStatus(t, s, eventID, seats["A1"]); got != booking.SeatBooked {
		t.Errorf("status after confirm = %s, want booked", got)
	}
	if _, err := s.GetBooking(t.Context(), b.ID); err != nil {
		t.Errorf("GetBooking() error = %v", err)
	}

	_, err = s.Confirm(t.Context(), h.ID, "alice")
	wantErr(t, "second Confirm", err, booking.ErrHoldConfirmed)
}

func testHeldSeatUnavailable(t *testing.T, setup Setup) {
	s, eventID, seats := setup(t, "A1")
	mustHold(t, s, eventID, seats["A1"], "alice", time.Minute)

	_, err := s.Hold(t.Context(), eventID, seats["A1"], "bob", time.Minute)
	wantErr(t, "Hold on held seat", err, booking.ErrSeatTaken)

	_, err = s.Book(t.Context(), eventID, seats["A1"], "bob")
	wantErr(t, "Book on held seat", err, booking.ErrSeatTaken)
}

func testHoldErrors(t *testing.T, setup Setup) {
	s, eventID, seats := setup(t, "A1")
	h := mustHold(t, s, eventID, seats["A1"], "alice", time.Minute)

	_, err := s.Confirm(t.Context(), h.ID, "bob")
	wantErr(t, "Confirm by another user", err, booking.ErrNotYourHold)

	_, err = s.Release(t.Context(), h.ID, "bob")
	wantErr(t, "Release by another user", err, booking.ErrNotYourHold)

	_, err = s.Confirm(t.Context(), unknownHoldID, "alice")
	wantErr(t, "Confirm unknown hold", err, booking.ErrNotFound)

	_, err = s.Hold(t.Context(), eventID, unknownHoldID, "alice", time.Minute)
	wantErr(t, "Hold unknown seat", err, booking.ErrNotFound)
}

func testExpiredHold(t *testing.T, setup Setup) {
	s, eventID, seats := setup(t, "A1")
	h := mustHold(t, s, eventID, seats["A1"], "alice", shortTTL)
	time.Sleep(pastShortTTL)

	if got := seatStatus(t, s, eventID, seats["A1"]); got != booking.SeatAvailable {
		t.Errorf("status after expiry = %s, want available (lazy expiry)", got)
	}
	_, err := s.Confirm(t.Context(), h.ID, "alice")
	wantErr(t, "Confirm expired hold", err, booking.ErrHoldExpired)

	mustHold(t, s, eventID, seats["A1"], "bob", time.Minute)
	_, err = s.Confirm(t.Context(), h.ID, "alice")
	wantErr(t, "Confirm hold that was replaced", err, booking.ErrNotFound)
}

func testRelease(t *testing.T, setup Setup) {
	s, eventID, seats := setup(t, "A1")
	h := mustHold(t, s, eventID, seats["A1"], "alice", time.Minute)

	released, err := s.Release(t.Context(), h.ID, "alice")
	if err != nil {
		t.Fatalf("Release() error = %v", err)
	}
	if released.EventID != eventID || released.SeatID != seats["A1"] {
		t.Errorf("Release() = %+v, want hold on %s in %s", released, seats["A1"], eventID)
	}
	if got := seatStatus(t, s, eventID, seats["A1"]); got != booking.SeatAvailable {
		t.Errorf("status after release = %s, want available", got)
	}
	if again, err := s.Release(t.Context(), h.ID, "alice"); err != nil || again.EventID != "" {
		t.Errorf("second Release() = %+v, %v; want a no-op (release is idempotent)", again, err)
	}
	_, err = s.Confirm(t.Context(), h.ID, "alice")
	wantErr(t, "Confirm released hold", err, booking.ErrHoldExpired)
}

func testReaper(t *testing.T, setup Setup) {
	s, eventID, seats := setup(t, "A1", "A2")
	h := mustHold(t, s, eventID, seats["A1"], "alice", shortTTL)
	mustHold(t, s, eventID, seats["A2"], "alice", time.Minute)
	time.Sleep(pastShortTTL)

	changed, err := s.ReleaseExpiredHolds(t.Context())
	if err != nil {
		t.Fatalf("ReleaseExpiredHolds() error = %v", err)
	}
	if !slices.Contains(changed, eventID) {
		t.Errorf("ReleaseExpiredHolds() = %v, want it to include %s", changed, eventID)
	}
	if got := seatStatus(t, s, eventID, seats["A2"]); got != booking.SeatHeld {
		t.Errorf("unexpired hold status = %s, want held", got)
	}
	_, err = s.Confirm(t.Context(), h.ID, "alice")
	wantErr(t, "Confirm reaped hold", err, booking.ErrHoldExpired)
}

func testConcurrentHolds(t *testing.T, setup Setup) {
	s, eventID, seats := setup(t, "A1")
	wins, taken := race(t, buyers, func(i int) error {
		_, err := s.Hold(t.Context(), eventID, seats["A1"], fmt.Sprintf("user-%d", i), time.Minute)
		return err
	}, booking.ErrSeatTaken)
	if wins != 1 || taken != buyers-1 {
		t.Errorf("holds won = %d, taken = %d; want 1 and %d", wins, taken, buyers-1)
	}
}

func testConcurrentConfirms(t *testing.T, setup Setup) {
	s, eventID, seats := setup(t, "A1")
	h := mustHold(t, s, eventID, seats["A1"], "alice", time.Minute)

	wins, confirmed := race(t, buyers, func(int) error {
		_, err := s.Confirm(t.Context(), h.ID, "alice")
		return err
	}, booking.ErrHoldConfirmed)
	if wins != 1 || confirmed != buyers-1 {
		t.Errorf("confirms won = %d, already-confirmed = %d; want 1 and %d", wins, confirmed, buyers-1)
	}
}

func testHoldsRaceBookings(t *testing.T, setup Setup) {
	s, eventID, seats := setup(t, "A1")
	wins, taken := race(t, buyers, func(i int) error {
		user := fmt.Sprintf("user-%d", i)
		if i%2 == 0 {
			_, err := s.Hold(t.Context(), eventID, seats["A1"], user, time.Minute)
			return err
		}
		_, err := s.Book(t.Context(), eventID, seats["A1"], user)
		return err
	}, booking.ErrSeatTaken)
	if wins != 1 || taken != buyers-1 {
		t.Errorf("winners = %d, taken = %d; want 1 and %d", wins, taken, buyers-1)
	}
}

func race(t *testing.T, n int, attempt func(i int) error, expectedLoss error) (wins, losses int64) {
	t.Helper()
	var (
		wg    sync.WaitGroup
		won   atomic.Int64
		lost  atomic.Int64
		start = make(chan struct{})
	)
	for i := range n {
		wg.Go(func() {
			<-start
			err := attempt(i)
			switch {
			case err == nil:
				won.Add(1)
			case errors.Is(err, expectedLoss):
				lost.Add(1)
			default:
				t.Errorf("unexpected error: %v", err)
			}
		})
	}
	close(start)
	wg.Wait()
	return won.Load(), lost.Load()
}
