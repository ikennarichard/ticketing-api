package memory_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"

	"ticketing-api/internal/booking"
	"ticketing-api/internal/store/memory"
)

func newStoreWithEvent(t *testing.T, seatIDs ...string) *memory.Store {
	t.Helper()
	s := memory.New()
	s.AddEvent(booking.Event{ID: "e1", Name: "Concert"}, seatIDs...)
	return s
}

func TestBook(t *testing.T) {
	tests := []struct {
		name    string
		eventID string
		seatID  string
		wantErr error
	}{
		{name: "available seat", eventID: "e1", seatID: "A1"},
		{name: "unknown event", eventID: "nope", seatID: "A1", wantErr: booking.ErrNotFound},
		{name: "unknown seat", eventID: "e1", seatID: "Z9", wantErr: booking.ErrNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newStoreWithEvent(t, "A1", "A2")

			b, err := s.Book(t.Context(), tt.eventID, tt.seatID, "alice")

			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("Book() error = %v, want %v", err, tt.wantErr)
			}
			if tt.wantErr == nil && (b.SeatID != tt.seatID || b.UserID != "alice" || b.ID == "") {
				t.Errorf("Book() = %+v, want booking of %s for alice", b, tt.seatID)
			}
		})
	}
}

func TestBookSameSeatTwice(t *testing.T) {
	s := newStoreWithEvent(t, "A1")

	if _, err := s.Book(t.Context(), "e1", "A1", "alice"); err != nil {
		t.Fatalf("first Book() error = %v", err)
	}
	_, err := s.Book(t.Context(), "e1", "A1", "bob")

	if !errors.Is(err, booking.ErrSeatTaken) {
		t.Fatalf("second Book() error = %v, want %v", err, booking.ErrSeatTaken)
	}
}

func TestListSeats(t *testing.T) {
	s := newStoreWithEvent(t, "B1", "A1", "A2")
	if _, err := s.Book(t.Context(), "e1", "A2", "alice"); err != nil {
		t.Fatal(err)
	}

	seats, err := s.ListSeats(t.Context(), "e1")
	if err != nil {
		t.Fatal(err)
	}

	got := make([]string, len(seats))
	for i, seat := range seats {
		got[i] = fmt.Sprintf("%s:%s", seat.ID, seat.Status)
	}
	want := []string{"A1:available", "A2:booked", "B1:available"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("ListSeats() = %v, want %v", got, want)
	}
}

func TestBookCancelledContext(t *testing.T) {
	s := newStoreWithEvent(t, "A1")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_, err := s.Book(ctx, "e1", "A1", "alice")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Book() error = %v, want %v", err, context.Canceled)
	}

	seats, err := s.ListSeats(t.Context(), "e1")
	if err != nil {
		t.Fatal(err)
	}
	if seats[0].Status != booking.SeatAvailable {
		t.Errorf("seat status = %s after cancelled Book, want available", seats[0].Status)
	}
}

func TestConcurrentBooking(t *testing.T) {
	const buyers = 100
	s := newStoreWithEvent(t, "A1")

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

	if got := wins.Load(); got != 1 {
		t.Errorf("successful bookings = %d, want exactly 1 (seat was double-booked)", got)
	}
	if got := taken.Load(); got != buyers-1 {
		t.Errorf("ErrSeatTaken count = %d, want %d", got, buyers-1)
	}
}
