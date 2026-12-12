package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"ticketing-api/internal/booking"
)

type Strategy string

const (
	StrategyUniqueConstraint Strategy = "unique"
	StrategyForUpdate        Strategy = "for_update"
	StrategyOptimistic       Strategy = "optimistic"
)

var Strategies = []Strategy{StrategyUniqueConstraint, StrategyForUpdate, StrategyOptimistic}

func ParseStrategy(s string) (Strategy, error) {
	for _, st := range Strategies {
		if string(st) == s {
			return st, nil
		}
	}
	return "", fmt.Errorf("unknown booking strategy %q (want one of %v)", s, Strategies)
}

const uniqueViolation = "23505"

const (
	seatIsFree      = `(status = 'available' OR (status = 'held' AND held_until < now()))`
	effectiveStatus = `CASE WHEN status = 'held' AND held_until < now() THEN 'available' ELSE status END`
	markBooked      = `UPDATE seats SET status = 'booked', hold_id = NULL, held_by = NULL, version = version + 1 WHERE id = $1`
)

type Store struct {
	pool     *pgxpool.Pool
	strategy Strategy
}

var _ booking.Store = (*Store)(nil)

func New(pool *pgxpool.Pool, strategy Strategy) *Store {
	return &Store{pool: pool, strategy: strategy}
}

func parseID(kind, s string) (pgtype.UUID, error) {
	var id pgtype.UUID
	if err := id.Scan(s); err != nil {
		return id, fmt.Errorf("%s %q: %w", kind, s, booking.ErrNotFound)
	}
	return id, nil
}

func (s *Store) CreateEvent(ctx context.Context, name string, labels ...string) (string, error) {
	var eventID string
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx,
			`INSERT INTO events (name) VALUES ($1) RETURNING id::text`, name,
		).Scan(&eventID); err != nil {
			return fmt.Errorf("insert event: %w", err)
		}
		if _, err := tx.Exec(ctx,
			`INSERT INTO seats (event_id, label) SELECT $1, unnest($2::text[])`, eventID, labels,
		); err != nil {
			return fmt.Errorf("insert seats: %w", err)
		}
		return nil
	})
	return eventID, err
}

func (s *Store) ListSeats(ctx context.Context, eventID string) ([]booking.Seat, error) {
	evID, err := parseID("event", eventID)
	if err != nil {
		return nil, err
	}

	var exists bool
	if err := s.pool.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM events WHERE id = $1)`, evID,
	).Scan(&exists); err != nil {
		return nil, fmt.Errorf("check event: %w", err)
	}
	if !exists {
		return nil, fmt.Errorf("event %q: %w", eventID, booking.ErrNotFound)
	}

	rows, err := s.pool.Query(ctx,
		`SELECT id::text, event_id::text, label, `+effectiveStatus+` FROM seats WHERE event_id = $1 ORDER BY label`, evID)
	if err != nil {
		return nil, fmt.Errorf("list seats: %w", err)
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (booking.Seat, error) {
		var seat booking.Seat
		err := row.Scan(&seat.ID, &seat.EventID, &seat.Label, &seat.Status)
		return seat, err
	})
}

func (s *Store) Book(ctx context.Context, eventID, seatID, userID string) (booking.Booking, error) {
	evID, err := parseID("event", eventID)
	if err != nil {
		return booking.Booking{}, err
	}
	stID, err := parseID("seat", seatID)
	if err != nil {
		return booking.Booking{}, err
	}

	req := bookRequest{eventID: eventID, seatID: seatID, userID: userID, evUUID: evID, seatUUID: stID}
	switch s.strategy {
	case StrategyUniqueConstraint:
		return s.bookByUniqueConstraint(ctx, req)
	case StrategyForUpdate:
		return s.bookByForUpdate(ctx, req)
	case StrategyOptimistic:
		return s.bookByOptimistic(ctx, req)
	default:
		return booking.Booking{}, fmt.Errorf("unknown booking strategy %q", s.strategy)
	}
}

type bookRequest struct {
	eventID, seatID, userID string
	evUUID, seatUUID        pgtype.UUID
}

func (r bookRequest) notFound() error {
	return fmt.Errorf("seat %q in event %q: %w", r.seatID, r.eventID, booking.ErrNotFound)
}

func (r bookRequest) taken() error {
	return fmt.Errorf("seat %q: %w", r.seatID, booking.ErrSeatTaken)
}

func (s *Store) bookByUniqueConstraint(ctx context.Context, req bookRequest) (booking.Booking, error) {
	var b booking.Booking
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `
			INSERT INTO bookings (seat_id, user_id)
			SELECT id, $3 FROM seats WHERE id = $1 AND event_id = $2
			RETURNING id::text, created_at`,
			req.seatUUID, req.evUUID, req.userID,
		).Scan(&b.ID, &b.CreatedAt)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return req.notFound()
		case isUniqueViolation(err):
			return req.taken()
		case err != nil:
			return fmt.Errorf("insert booking: %w", err)
		}

		tag, err := tx.Exec(ctx, markBooked+` AND `+seatIsFree, req.seatUUID)
		if err != nil {
			return fmt.Errorf("mark seat booked: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return req.taken()
		}
		return nil
	})
	if err != nil {
		return booking.Booking{}, err
	}
	return req.complete(b), nil
}

func (s *Store) bookByForUpdate(ctx context.Context, req bookRequest) (booking.Booking, error) {
	var b booking.Booking
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var free bool
		err := tx.QueryRow(ctx,
			`SELECT `+seatIsFree+` FROM seats WHERE id = $1 AND event_id = $2 FOR UPDATE`,
			req.seatUUID, req.evUUID,
		).Scan(&free)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return req.notFound()
		case err != nil:
			return fmt.Errorf("lock seat: %w", err)
		case !free:
			return req.taken()
		}

		if _, err := tx.Exec(ctx, markBooked, req.seatUUID); err != nil {
			return fmt.Errorf("mark seat booked: %w", err)
		}
		b, err = insertBooking(ctx, tx, req)
		return err
	})
	if err != nil {
		return booking.Booking{}, err
	}
	return req.complete(b), nil
}

func (s *Store) bookByOptimistic(ctx context.Context, req bookRequest) (booking.Booking, error) {
	var (
		free    bool
		version int
	)
	err := s.pool.QueryRow(ctx,
		`SELECT `+seatIsFree+`, version FROM seats WHERE id = $1 AND event_id = $2`,
		req.seatUUID, req.evUUID,
	).Scan(&free, &version)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return booking.Booking{}, req.notFound()
	case err != nil:
		return booking.Booking{}, fmt.Errorf("read seat: %w", err)
	case !free:
		return booking.Booking{}, req.taken()
	}

	var b booking.Booking
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx,
			markBooked+` AND version = $2`,
			req.seatUUID, version,
		)
		if err != nil {
			return fmt.Errorf("compare-and-set seat: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return req.taken()
		}
		b, err = insertBooking(ctx, tx, req)
		return err
	})
	if err != nil {
		return booking.Booking{}, err
	}
	return req.complete(b), nil
}

func insertBooking(ctx context.Context, tx pgx.Tx, req bookRequest) (booking.Booking, error) {
	var b booking.Booking
	err := tx.QueryRow(ctx,
		`INSERT INTO bookings (seat_id, user_id) VALUES ($1, $2) RETURNING id::text, created_at`,
		req.seatUUID, req.userID,
	).Scan(&b.ID, &b.CreatedAt)
	switch {
	case isUniqueViolation(err):
		return b, req.taken()
	case err != nil:
		return b, fmt.Errorf("insert booking: %w", err)
	}
	return b, nil
}

func (r bookRequest) complete(b booking.Booking) booking.Booking {
	b.EventID = r.eventID
	b.SeatID = r.seatID
	b.UserID = r.userID
	return b
}

func (s *Store) GetBooking(ctx context.Context, bookingID string) (booking.Booking, error) {
	id, err := parseID("booking", bookingID)
	if err != nil {
		return booking.Booking{}, err
	}

	var b booking.Booking
	err = s.pool.QueryRow(ctx, `
		SELECT b.id::text, s.event_id::text, b.seat_id::text, b.user_id, b.created_at
		FROM bookings b JOIN seats s ON s.id = b.seat_id
		WHERE b.id = $1`, id,
	).Scan(&b.ID, &b.EventID, &b.SeatID, &b.UserID, &b.CreatedAt)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return booking.Booking{}, fmt.Errorf("booking %q: %w", bookingID, booking.ErrNotFound)
	case err != nil:
		return booking.Booking{}, fmt.Errorf("get booking: %w", err)
	}
	return b, nil
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == uniqueViolation
}
