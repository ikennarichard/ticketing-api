package memory_test

import (
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"ticketing-api/internal/booking"
	"ticketing-api/internal/booking/storetest"
	"ticketing-api/internal/store/memory"
)

func TestHolds(t *testing.T) {
	storetest.RunHoldTests(t, func(t *testing.T, labels ...string) (booking.Store, string, map[string]string) {
		s := memory.New()
		s.AddEvent(booking.Event{ID: "e1"}, labels...)
		seats := make(map[string]string, len(labels))
		for _, l := range labels {
			seats[l] = l
		}
		return s, "e1", seats
	})
}

func TestHoldExpiresWithFakeClock(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := memory.New()
		s.AddEvent(booking.Event{ID: "e1"}, "A1")

		h, err := s.Hold(t.Context(), "e1", "A1", "alice", booking.DefaultHoldTTL)
		if err != nil {
			t.Fatal(err)
		}

		time.Sleep(booking.DefaultHoldTTL - time.Second)
		if _, err := s.Hold(t.Context(), "e1", "A1", "bob", time.Minute); !errors.Is(err, booking.ErrSeatTaken) {
			t.Fatalf("Hold one second before expiry: error = %v, want ErrSeatTaken", err)
		}

		time.Sleep(2 * time.Second)
		if _, err := s.Confirm(t.Context(), h.ID, "alice"); !errors.Is(err, booking.ErrHoldExpired) {
			t.Fatalf("Confirm after expiry: error = %v, want ErrHoldExpired", err)
		}
		if _, err := s.Hold(t.Context(), "e1", "A1", "bob", time.Minute); err != nil {
			t.Fatalf("Hold after expiry: error = %v", err)
		}
	})
}
