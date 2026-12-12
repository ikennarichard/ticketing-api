package booking

import (
	"context"
	"errors"
	"time"
)

var (
	ErrNotFound  = errors.New("not found")
	ErrSeatTaken = errors.New("seat already taken")
)

type SeatStatus string

const (
	SeatAvailable SeatStatus = "available"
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
}
