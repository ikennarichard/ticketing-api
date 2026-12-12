package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"ticketing-api/internal/booking"
)

type Idempotency struct {
	pool *pgxpool.Pool
}

var _ booking.IdempotencyStore = (*Idempotency)(nil)

func NewIdempotency(pool *pgxpool.Pool) *Idempotency {
	return &Idempotency{pool: pool}
}

func (s *Idempotency) Claim(ctx context.Context, userID, key, requestHash string) (*booking.StoredResponse, error) {
	tag, err := s.pool.Exec(ctx, `
		INSERT INTO idempotency_keys (user_id, key, request_hash, status)
		VALUES ($1, $2, $3, 'in_progress')
		ON CONFLICT (user_id, key) DO NOTHING`,
		userID, key, requestHash,
	)
	if err != nil {
		return nil, fmt.Errorf("claim idempotency key: %w", err)
	}
	if tag.RowsAffected() == 1 {
		return nil, nil
	}

	var (
		storedHash string
		status     string
		code       *int
		body       []byte
	)
	err = s.pool.QueryRow(ctx, `
		SELECT request_hash, status, response_code, response_body
		FROM idempotency_keys WHERE user_id = $1 AND key = $2`,
		userID, key,
	).Scan(&storedHash, &status, &code, &body)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return nil, fmt.Errorf("key %q: %w", key, booking.ErrKeyInProgress)
	case err != nil:
		return nil, fmt.Errorf("read idempotency key: %w", err)
	case storedHash != requestHash:
		return nil, fmt.Errorf("key %q: %w", key, booking.ErrKeyReused)
	case status != "done" || code == nil:
		return nil, fmt.Errorf("key %q: %w", key, booking.ErrKeyInProgress)
	}
	return &booking.StoredResponse{Status: *code, Body: body}, nil
}

func (s *Idempotency) Complete(ctx context.Context, userID, key string, resp booking.StoredResponse) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE idempotency_keys
		SET status = 'done', response_code = $3, response_body = $4
		WHERE user_id = $1 AND key = $2`,
		userID, key, resp.Status, resp.Body,
	)
	if err != nil {
		return fmt.Errorf("complete idempotency key: %w", err)
	}
	return nil
}

func (s *Idempotency) Abandon(ctx context.Context, userID, key string) error {
	_, err := s.pool.Exec(ctx,
		`DELETE FROM idempotency_keys WHERE user_id = $1 AND key = $2 AND status = 'in_progress'`,
		userID, key,
	)
	if err != nil {
		return fmt.Errorf("abandon idempotency key: %w", err)
	}
	return nil
}

func (s *Idempotency) DeleteExpired(ctx context.Context, maxAge time.Duration) (int64, error) {
	tag, err := s.pool.Exec(ctx,
		`DELETE FROM idempotency_keys WHERE created_at < now() - make_interval(secs => $1)`,
		maxAge.Seconds(),
	)
	if err != nil {
		return 0, fmt.Errorf("delete expired idempotency keys: %w", err)
	}
	return tag.RowsAffected(), nil
}
