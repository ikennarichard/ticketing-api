package notify_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"ticketing-api/internal/booking"
	"ticketing-api/internal/notify"
	"ticketing-api/internal/store/memory"
)

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

type slowSender struct {
	running, peak, sent atomic.Int64
}

func (s *slowSender) send(ctx context.Context, b booking.Booking) error {
	now := s.running.Add(1)
	for {
		peak := s.peak.Load()
		if now <= peak || s.peak.CompareAndSwap(peak, now) {
			break
		}
	}
	time.Sleep(time.Second)
	s.running.Add(-1)
	s.sent.Add(1)
	return nil
}

func TestMailerBoundsConcurrency(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const workers, emails = 3, 20
		sender := &slowSender{}
		m := notify.NewMailer(workers, sender.send, quiet())

		var wg sync.WaitGroup
		for i := range emails {
			wg.Go(func() {
				if err := m.Notify(t.Context(), booking.Booking{ID: fmt.Sprint(i)}); err != nil {
					t.Errorf("Notify: %v", err)
				}
			})
		}
		wg.Wait()
		m.Close()

		if got := sender.peak.Load(); got != workers {
			t.Errorf("peak concurrent sends = %d, want %d", got, workers)
		}
		if got := sender.sent.Load(); got != emails {
			t.Errorf("sent = %d, want %d (Close must wait for in-flight sends)", got, emails)
		}
	})
}

func TestNotifyRespectsCallerContextWhenFull(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		sender := &slowSender{}
		m := notify.NewMailer(1, sender.send, quiet())
		defer m.Close()

		if err := m.Notify(t.Context(), booking.Booking{ID: "1"}); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
		defer cancel()
		if err := m.Notify(ctx, booking.Booking{ID: "2"}); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("Notify with full pool = %v, want DeadlineExceeded", err)
		}
	})
}

func TestNotifyAfterClose(t *testing.T) {
	m := notify.NewMailer(1, (&slowSender{}).send, quiet())
	m.Close()
	if err := m.Notify(t.Context(), booking.Booking{}); !errors.Is(err, notify.ErrClosed) {
		t.Errorf("Notify after Close = %v, want ErrClosed", err)
	}
}

func TestStoreSendsOnlyForSuccessfulBookings(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		mem := memory.New()
		mem.AddEvent(booking.Event{ID: "e1"}, "A1", "A2")
		sender := &slowSender{}
		m := notify.NewMailer(2, sender.send, quiet())
		s := notify.WithConfirmations(mem, m, quiet())

		if _, err := s.Book(t.Context(), "e1", "A1", "alice"); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Book(t.Context(), "e1", "A1", "bob"); !errors.Is(err, booking.ErrSeatTaken) {
			t.Fatal(err)
		}
		h, err := s.Hold(t.Context(), "e1", "A2", "carol", time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.Confirm(t.Context(), h.ID, "carol"); err != nil {
			t.Fatal(err)
		}
		m.Close()

		if got := sender.sent.Load(); got != 2 {
			t.Errorf("emails sent = %d, want 2 (one Book, one Confirm; none for the rejected Book)", got)
		}
	})
}
