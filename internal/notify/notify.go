package notify

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"ticketing-api/internal/booking"
)

var ErrClosed = errors.New("mailer closed")

const sendTimeout = 10 * time.Second

type SendFunc func(ctx context.Context, b booking.Booking) error

type Mailer struct {
	slots  chan struct{}
	wg     sync.WaitGroup
	closed atomic.Bool
	send   SendFunc
	log    *slog.Logger
}

func NewMailer(workers int, send SendFunc, log *slog.Logger) *Mailer {
	return &Mailer{slots: make(chan struct{}, workers), send: send, log: log}
}

func LogSender(log *slog.Logger) SendFunc {
	return func(ctx context.Context, b booking.Booking) error {
		log.InfoContext(ctx, "confirmation email sent", "booking_id", b.ID, "user_id", b.UserID, "seat_id", b.SeatID)
		return nil
	}
}

func (m *Mailer) Notify(ctx context.Context, b booking.Booking) error {
	if m.closed.Load() {
		return ErrClosed
	}
	select {
	case m.slots <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}

	sendCtx := context.WithoutCancel(ctx)
	m.wg.Go(func() {
		defer func() { <-m.slots }()
		ctx, cancel := context.WithTimeout(sendCtx, sendTimeout)
		defer cancel()
		if err := m.send(ctx, b); err != nil {
			m.log.WarnContext(ctx, "confirmation email failed", "booking_id", b.ID, "err", err)
		}
	})
	return nil
}

func (m *Mailer) Close() {
	m.closed.Store(true)
	m.wg.Wait()
}

type Store struct {
	booking.Store
	mailer *Mailer
	log    *slog.Logger
}

func WithConfirmations(inner booking.Store, mailer *Mailer, log *slog.Logger) *Store {
	return &Store{Store: inner, mailer: mailer, log: log}
}

func (s *Store) Book(ctx context.Context, eventID, seatID, userID string) (booking.Booking, error) {
	b, err := s.Store.Book(ctx, eventID, seatID, userID)
	if err == nil {
		s.enqueue(ctx, b)
	}
	return b, err
}

func (s *Store) Confirm(ctx context.Context, holdID, userID string) (booking.Booking, error) {
	b, err := s.Store.Confirm(ctx, holdID, userID)
	if err == nil {
		s.enqueue(ctx, b)
	}
	return b, err
}

func (s *Store) enqueue(ctx context.Context, b booking.Booking) {
	if err := s.mailer.Notify(ctx, b); err != nil {
		s.log.WarnContext(ctx, "confirmation email not queued", "booking_id", b.ID, "err", err)
	}
}
