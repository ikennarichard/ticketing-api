package postgres_test

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"ticketing-api/internal/booking"
	"ticketing-api/internal/booking/storetest"
	"ticketing-api/internal/httpapi"
	"ticketing-api/internal/store/postgres"
	"ticketing-api/migrations"
)

const buyers = 100

func newPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set; start Postgres with `docker compose up -d` and set it to run these tests")
	}
	pool, err := pgxpool.New(t.Context(), url)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(pool.Close)
	if err := pool.Ping(t.Context()); err != nil {
		t.Fatalf("ping: %v", err)
	}
	if err := postgres.Migrate(t.Context(), pool, migrations.FS); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return pool
}

func TestHolds(t *testing.T) {
	forEachStrategy(t, func(t *testing.T, s *postgres.Store, strategy postgres.Strategy) {
		storetest.RunHoldTests(t, func(t *testing.T, labels ...string) (booking.Store, string, map[string]string) {
			eventID, seats := newEvent(t, s, labels...)
			return s, eventID, seats
		})
	})
}

func TestMigrateIsIdempotent(t *testing.T) {
	pool := newPool(t)
	if err := postgres.Migrate(t.Context(), pool, migrations.FS); err != nil {
		t.Fatalf("second Migrate() error = %v", err)
	}
}

func newEvent(t *testing.T, s *postgres.Store, labels ...string) (eventID string, seatIDs map[string]string) {
	t.Helper()
	eventID, err := s.CreateEvent(t.Context(), t.Name(), labels...)
	if err != nil {
		t.Fatalf("CreateEvent: %v", err)
	}
	seats, err := s.ListSeats(t.Context(), eventID)
	if err != nil {
		t.Fatalf("ListSeats: %v", err)
	}
	seatIDs = make(map[string]string, len(seats))
	for _, seat := range seats {
		seatIDs[seat.Label] = seat.ID
	}
	return eventID, seatIDs
}

func forEachStrategy(t *testing.T, fn func(t *testing.T, s *postgres.Store, strategy postgres.Strategy)) {
	pool := newPool(t)
	for _, strategy := range postgres.Strategies {
		t.Run(string(strategy), func(t *testing.T) {
			fn(t, postgres.New(pool, strategy), strategy)
		})
	}
}

func TestBook(t *testing.T) {
	forEachStrategy(t, func(t *testing.T, s *postgres.Store, strategy postgres.Strategy) {
		eventID, seats := newEvent(t, s, "A1", "A2")
		otherEvent, _ := newEvent(t, s, "A1")

		b, err := s.Book(t.Context(), eventID, seats["A1"], "alice")
		if err != nil {
			t.Fatalf("Book() error = %v", err)
		}
		if b.SeatID != seats["A1"] || b.EventID != eventID || b.UserID != "alice" || b.ID == "" {
			t.Errorf("Book() = %+v", b)
		}

		if _, err := s.Book(t.Context(), eventID, seats["A1"], "bob"); !errors.Is(err, booking.ErrSeatTaken) {
			t.Errorf("second Book() error = %v, want ErrSeatTaken", err)
		}

		notFound := []struct{ name, eventID, seatID string }{
			{"malformed seat id", eventID, "A1"},
			{"malformed event id", "nope", seats["A2"]},
			{"seat from another event", otherEvent, seats["A2"]},
			{"unknown seat", eventID, "00000000-0000-0000-0000-000000000000"},
		}
		for _, tc := range notFound {
			if _, err := s.Book(t.Context(), tc.eventID, tc.seatID, "alice"); !errors.Is(err, booking.ErrNotFound) {
				t.Errorf("%s: Book() error = %v, want ErrNotFound", tc.name, err)
			}
		}

		got, err := s.GetBooking(t.Context(), b.ID)
		if err != nil {
			t.Fatalf("GetBooking() error = %v", err)
		}
		if got.ID != b.ID || got.SeatID != b.SeatID || got.EventID != b.EventID {
			t.Errorf("GetBooking() = %+v, want %+v", got, b)
		}

		list, err := s.ListSeats(t.Context(), eventID)
		if err != nil {
			t.Fatal(err)
		}
		if list[0].Status != booking.SeatBooked || list[1].Status != booking.SeatAvailable {
			t.Errorf("ListSeats() = %+v, want A1 booked and A2 available", list)
		}
	})
}

func TestConcurrentBooking(t *testing.T) {
	forEachStrategy(t, func(t *testing.T, s *postgres.Store, strategy postgres.Strategy) {
		eventID, seats := newEvent(t, s, "A1")

		var (
			wg    sync.WaitGroup
			wins  atomic.Int64
			taken atomic.Int64
			start = make(chan struct{})
		)
		for i := range buyers {
			wg.Go(func() {
				<-start
				_, err := s.Book(t.Context(), eventID, seats["A1"], fmt.Sprintf("user-%d", i))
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
			t.Errorf("successful bookings = %d, want exactly 1", got)
		}
		if got := taken.Load(); got != buyers-1 {
			t.Errorf("ErrSeatTaken count = %d, want %d", got, buyers-1)
		}
	})
}

func TestConcurrentBookingAcrossTwoInstances(t *testing.T) {
	forEachStrategy(t, func(t *testing.T, s *postgres.Store, strategy postgres.Strategy) {
		eventID, seats := newEvent(t, s, "A1")
		logger := slog.New(slog.NewTextHandler(io.Discard, nil))

		instances := make([]*httptest.Server, 2)
		for i := range instances {
			pool := newPool(t)
			h := httpapi.NewHandler(postgres.New(pool, strategy), postgres.NewIdempotency(pool), logger)
			instances[i] = httptest.NewServer(h)
			t.Cleanup(instances[i].Close)
		}

		var (
			wg        sync.WaitGroup
			created   atomic.Int64
			conflicts atomic.Int64
			start     = make(chan struct{})
		)
		for i := range buyers {
			srv := instances[i%len(instances)]
			wg.Go(func() {
				<-start
				body := fmt.Sprintf(`{"seat_id":%q,"user_id":"user-%d"}`, seats["A1"], i)
				resp, err := srv.Client().Post(srv.URL+"/events/"+eventID+"/bookings", "application/json", strings.NewReader(body))
				if err != nil {
					t.Errorf("POST: %v", err)
					return
				}
				defer resp.Body.Close()
				switch resp.StatusCode {
				case http.StatusCreated:
					created.Add(1)
				case http.StatusConflict:
					conflicts.Add(1)
				default:
					t.Errorf("unexpected status %d", resp.StatusCode)
				}
			})
		}
		close(start)
		wg.Wait()

		if got := created.Load(); got != 1 {
			t.Errorf("201 responses across both instances = %d, want exactly 1", got)
		}
		if got := conflicts.Load(); got != buyers-1 {
			t.Errorf("409 responses = %d, want %d", got, buyers-1)
		}
	})
}
