package postgres_test

import (
	"io"
	"log/slog"
	"os"
	"testing"

	"github.com/redis/go-redis/v9"

	"ticketing-api/internal/booking"
	"ticketing-api/internal/booking/storetest"
	"ticketing-api/internal/store/cached"
	"ticketing-api/internal/store/postgres"
)

func newRedisCache(t *testing.T) cached.Cache {
	t.Helper()
	url := os.Getenv("TEST_REDIS_URL")
	if url == "" {
		t.Skip("TEST_REDIS_URL not set")
	}
	opts, err := redis.ParseURL(url)
	if err != nil {
		t.Fatal(err)
	}
	client := redis.NewClient(opts)
	t.Cleanup(func() { client.Close() })
	return cached.NewRedis(client)
}

func TestHoldsWithRedisCache(t *testing.T) {
	cache := newRedisCache(t)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	forEachStrategy(t, func(t *testing.T, pg *postgres.Store, strategy postgres.Strategy) {
		s := cached.New(pg, cache, logger)
		storetest.RunHoldTests(t, func(t *testing.T, labels ...string) (booking.Store, string, map[string]string) {
			eventID, seats := newEvent(t, pg, labels...)
			return s, eventID, seats
		})
	})
}
