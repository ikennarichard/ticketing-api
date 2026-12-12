package actor_test

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"ticketing-api/internal/booking"
	"ticketing-api/internal/booking/storetest"
	"ticketing-api/internal/store/actor"
	"ticketing-api/internal/store/memory"
)

func newStore(t *testing.T, labels ...string) *actor.Store {
	t.Helper()
	return actor.New(t.Context(), actor.EventSeats{Event: booking.Event{ID: "e1"}, SeatIDs: labels})
}

func TestHolds(t *testing.T) {
	storetest.RunHoldTests(t, func(t *testing.T, labels ...string) (booking.Store, string, map[string]string) {
		seats := make(map[string]string, len(labels))
		for _, l := range labels {
			seats[l] = l
		}
		return newStore(t, labels...), "e1", seats
	})
}

func TestConcurrentBooking(t *testing.T) {
	const buyers = 100
	s := newStore(t, "A1")

	var (
		wg    sync.WaitGroup
		wins  atomic.Int64
		taken atomic.Int64
		start = make(chan struct{})
	)
	for i := range buyers {
		wg.Go(func() {
			<-start
			_, err := s.Book(t.Context(), "e1", "A1", fmt.Sprintf("user-%d", i))
			switch {
			case err == nil:
				wins.Add(1)
			case errors.Is(err, booking.ErrSeatTaken):
				taken.Add(1)
			default:
				t.Errorf("unexpected error: %v", err)
			}
		})
	}
	close(start)
	wg.Wait()

	if wins.Load() != 1 || taken.Load() != buyers-1 {
		t.Errorf("wins = %d, taken = %d; want 1 and %d", wins.Load(), taken.Load(), buyers-1)
	}
}

func TestUnknownIDs(t *testing.T) {
	s := newStore(t, "A1")
	cases := map[string]error{}
	_, cases["ListSeats unknown event"] = s.ListSeats(t.Context(), "nope")
	_, cases["Book unknown event"] = s.Book(t.Context(), "nope", "A1", "u")
	_, cases["GetBooking malformed id"] = s.GetBooking(t.Context(), "garbage")
	_, cases["GetBooking unknown event"] = s.GetBooking(t.Context(), "nope~b1")
	_, cases["GetBooking unknown booking"] = s.GetBooking(t.Context(), "e1~b99")
	_, cases["Confirm unknown event"] = s.Confirm(t.Context(), "nope~h1", "u")
	for name, err := range cases {
		if !errors.Is(err, booking.ErrNotFound) {
			t.Errorf("%s: error = %v, want ErrNotFound", name, err)
		}
	}
}

func TestStopsWhenContextIsCancelled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		s := actor.New(ctx, actor.EventSeats{Event: booking.Event{ID: "e1"}, SeatIDs: []string{"A1"}})

		cancel()
		synctest.Wait()

		if _, err := s.Book(t.Context(), "e1", "A1", "alice"); !errors.Is(err, actor.ErrStopped) {
			t.Errorf("Book after stop: error = %v, want ErrStopped", err)
		}
	})
}

func TestCallerContextCancelledBeforeHandOff(t *testing.T) {
	s := newStore(t, "A1")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := s.Book(ctx, "e1", "A1", "alice"); !errors.Is(err, context.Canceled) {
		t.Fatalf("Book with cancelled ctx: error = %v, want context.Canceled", err)
	}
	seats, err := s.ListSeats(t.Context(), "e1")
	if err != nil {
		t.Fatal(err)
	}
	if seats[0].Status != booking.SeatAvailable {
		t.Errorf("seat = %s after a cancelled Book, want available", seats[0].Status)
	}
}

func BenchmarkBookParallel(b *testing.B) {
	seatIDs := make([]string, 100)
	for i := range seatIDs {
		seatIDs[i] = fmt.Sprintf("S%d", i)
	}

	stores := map[string]func(events int) booking.Store{
		"mutex": func(events int) booking.Store {
			s := memory.New()
			for e := range events {
				s.AddEvent(booking.Event{ID: fmt.Sprintf("e%d", e)}, seatIDs...)
			}
			return s
		},
		"actor": func(events int) booking.Store {
			specs := make([]actor.EventSeats, events)
			for e := range specs {
				specs[e] = actor.EventSeats{Event: booking.Event{ID: fmt.Sprintf("e%d", e)}, SeatIDs: seatIDs}
			}
			return actor.New(b.Context(), specs...)
		},
	}

	for _, kind := range []string{"mutex", "actor"} {
		for _, events := range []int{1, 100} {
			b.Run(fmt.Sprintf("%s/events=%d", kind, events), func(b *testing.B) {
				s := stores[kind](events)
				eventIDs := make([]string, events)
				for e := range eventIDs {
					eventIDs[e] = fmt.Sprintf("e%d", e)
				}
				b.ReportAllocs()
				b.RunParallel(func(pb *testing.PB) {
					for pb.Next() {
						eventID := eventIDs[rand.IntN(events)]
						seatID := seatIDs[rand.IntN(len(seatIDs))]
						_, _ = s.Book(b.Context(), eventID, seatID, "u")
					}
				})
			})
		}
	}
}
