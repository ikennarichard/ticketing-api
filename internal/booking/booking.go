package booking

import (
	"context"
	"errors"
	"time"
)

var (
	ErrNotFound      = errors.New("not found")
	ErrSeatTaken     = errors.New("seat already taken")
	ErrHoldExpired   = errors.New("hold expired or released")
	ErrNotYourHold   = errors.New("hold belongs to another user")
	ErrHoldConfirmed = errors.New("hold already confirmed")
	ErrKeyInProgress = errors.New("request with this idempotency key is still in progress")
	ErrKeyReused     = errors.New("idempotency key reused with a different request")
)

const (
	DefaultHoldTTL       = 5 * time.Minute
	IdempotencyKeyMaxAge = 24 * time.Hour
)

type SeatStatus string

const (
	SeatAvailable SeatStatus = "available"
	SeatHeld      SeatStatus = "held"
	SeatBooked    SeatStatus = "booked"
)

type Event struct {
	ID       string
	Name     string
	StartsAt time.Time
}

type Seat struct {
	ID      string
	EventID string
	Label   string
	Status  SeatStatus
}

type Hold struct {
	ID        string
	EventID   string
	SeatID    string
	UserID    string
	ExpiresAt time.Time
}

type Booking struct {
	ID        string
	EventID   string
	SeatID    string
	UserID    string
	CreatedAt time.Time
}

type Store interface {
	ListSeats(ctx context.Context, eventID string) ([]Seat, error)
	Book(ctx context.Context, eventID, seatID, userID string) (Booking, error)
	GetBooking(ctx context.Context, bookingID string) (Booking, error)

	Hold(ctx context.Context, eventID, seatID, userID string, ttl time.Duration) (Hold, error)
	Confirm(ctx context.Context, holdID, userID string) (Booking, error)
	Release(ctx context.Context, holdID, userID string) (Hold, error)
	ReleaseExpiredHolds(ctx context.Context) (eventIDs []string, err error)
}

type StoredResponse struct {
	Status int
	Body   []byte
}

type IdempotencyStore interface {
	Claim(ctx context.Context, userID, key, requestHash string) (*StoredResponse, error)
	Complete(ctx context.Context, userID, key string, resp StoredResponse) error
	Abandon(ctx context.Context, userID, key string) error
	DeleteExpired(ctx context.Context, maxAge time.Duration) (int64, error)
}
