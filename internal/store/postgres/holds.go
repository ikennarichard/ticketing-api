package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"ticketing-api/internal/booking"
)

func (s *Store) Hold(ctx context.Context, eventID, seatID, userID string, ttl time.Duration) (booking.Hold, error) {
	evID, err := parseID("event", eventID)
	if err != nil {
		return booking.Hold{}, err
	}
	stID, err := parseID("seat", seatID)
	if err != nil {
		return booking.Hold{}, err
	}

	h := booking.Hold{EventID: eventID, SeatID: seatID, UserID: userID}
	err = s.pool.QueryRow(ctx, `
		UPDATE seats
		SET status = 'held', held_by = $3, hold_id = gen_random_uuid(),
		    held_until = now() + make_interval(secs => $4), version = version + 1
		WHERE id = $1 AND event_id = $2 AND `+seatIsFree+`
		RETURNING hold_id::text, held_until`,
		stID, evID, userID, ttl.Seconds(),
	).Scan(&h.ID, &h.ExpiresAt)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return booking.Hold{}, s.whyHoldFailed(ctx, eventID, seatID)
	case err != nil:
		return booking.Hold{}, fmt.Errorf("hold seat: %w", err)
	}
	return h, nil
}

func (s *Store) whyHoldFailed(ctx context.Context, eventID, seatID string) error {
	var exists bool
	if err := s.pool.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM seats WHERE id = $1 AND event_id = $2)`, seatID, eventID,
	).Scan(&exists); err != nil {
		return fmt.Errorf("check seat: %w", err)
	}
	if !exists {
		return fmt.Errorf("seat %q in event %q: %w", seatID, eventID, booking.ErrNotFound)
	}
	return fmt.Errorf("seat %q: %w", seatID, booking.ErrSeatTaken)
}

func (s *Store) Confirm(ctx context.Context, holdID, userID string) (booking.Booking, error) {
	hID, err := parseID("hold", holdID)
	if err != nil {
		return booking.Booking{}, err
	}

	b := booking.Booking{UserID: userID}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `
			UPDATE seats SET status = 'booked', version = version + 1
			WHERE hold_id = $1 AND held_by = $2 AND status = 'held' AND held_until >= now()
			RETURNING id::text, event_id::text`,
			hID, userID,
		).Scan(&b.SeatID, &b.EventID)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return whyHoldUnusable(ctx, tx, holdID, userID)
		case err != nil:
			return fmt.Errorf("confirm hold: %w", err)
		}

		err = tx.QueryRow(ctx,
			`INSERT INTO bookings (seat_id, user_id) VALUES ($1, $2) RETURNING id::text, created_at`,
			b.SeatID, userID,
		).Scan(&b.ID, &b.CreatedAt)
		switch {
		case isUniqueViolation(err):
			return fmt.Errorf("seat %q: %w", b.SeatID, booking.ErrSeatTaken)
		case err != nil:
			return fmt.Errorf("insert booking: %w", err)
		}
		return nil
	})
	if err != nil {
		return booking.Booking{}, err
	}
	return b, nil
}

func (s *Store) Release(ctx context.Context, holdID, userID string) (booking.Hold, error) {
	hID, err := parseID("hold", holdID)
	if err != nil {
		return booking.Hold{}, err
	}

	h := booking.Hold{ID: holdID, UserID: userID}
	err = s.pool.QueryRow(ctx, `
		UPDATE seats SET status = 'available', version = version + 1
		WHERE hold_id = $1 AND held_by = $2 AND status = 'held'
		RETURNING event_id::text, id::text, held_until`,
		hID, userID,
	).Scan(&h.EventID, &h.SeatID, &h.ExpiresAt)
	switch {
	case err == nil:
		return h, nil
	case !errors.Is(err, pgx.ErrNoRows):
		return booking.Hold{}, fmt.Errorf("release hold: %w", err)
	}

	err = whyHoldUnusable(ctx, s.pool, holdID, userID)
	if errors.Is(err, booking.ErrHoldExpired) {
		return booking.Hold{}, nil
	}
	return booking.Hold{}, err
}

type querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func whyHoldUnusable(ctx context.Context, q querier, holdID, userID string) error {
	var (
		heldBy *string
		status booking.SeatStatus
	)
	err := q.QueryRow(ctx,
		`SELECT held_by, status FROM seats WHERE hold_id = $1`, holdID,
	).Scan(&heldBy, &status)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return fmt.Errorf("hold %q: %w", holdID, booking.ErrNotFound)
	case err != nil:
		return fmt.Errorf("look up hold: %w", err)
	case heldBy == nil || *heldBy != userID:
		return fmt.Errorf("hold %q: %w", holdID, booking.ErrNotYourHold)
	case status == booking.SeatBooked:
		return fmt.Errorf("hold %q: %w", holdID, booking.ErrHoldConfirmed)
	default:
		return fmt.Errorf("hold %q: %w", holdID, booking.ErrHoldExpired)
	}
}

func (s *Store) ReleaseExpiredHolds(ctx context.Context) ([]string, error) {
	rows, err := s.pool.Query(ctx, `
		WITH released AS (
			UPDATE seats SET status = 'available', version = version + 1
			WHERE status = 'held' AND held_until < now()
			RETURNING event_id
		)
		SELECT DISTINCT event_id::text FROM released`)
	if err != nil {
		return nil, fmt.Errorf("release expired holds: %w", err)
	}
	eventIDs, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("release expired holds: %w", err)
	}
	return eventIDs, nil
}
