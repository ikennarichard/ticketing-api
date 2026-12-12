package cached_test

import (
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"ticketing-api/internal/booking"
	"ticketing-api/internal/store/cached"
	"ticketing-api/internal/store/memory"
)

func newRedis(t *testing.T) *redis.Client {
	t.Helper()
	url := os.Getenv("TEST_REDIS_URL")
	if url == "" {
		t.Skip("TEST_REDIS_URL not set; start Redis with `docker compose up -d` and set it to run these tests")
	}
	opts, err := redis.ParseURL(url)
	if err != nil {
		t.Fatal(err)
	}
	client := redis.NewClient(opts)
	t.Cleanup(func() { client.Close() })
	if err := client.Ping(t.Context()).Err(); err != nil {
		t.Fatalf("ping redis: %v", err)
	}
	return client
}

func TestRedisAdapter(t *testing.T) {
	client := newRedis(t)
	c := cached.NewRedis(client)
	key := fmt.Sprintf("test:%s:%d", t.Name(), time.Now().UnixNano())

	if _, err := c.Get(t.Context(), key); !errors.Is(err, cached.ErrMiss) {
		t.Fatalf("Get(missing) error = %v, want ErrMiss", err)
	}
	if err := c.Set(t.Context(), key, []byte("v1"), 10*time.Second); err != nil {
		t.Fatal(err)
	}
	got, err := c.Get(t.Context(), key)
	if err != nil || string(got) != "v1" {
		t.Fatalf("Get() = %q, %v; want v1", got, err)
	}
	if ttl := client.TTL(t.Context(), key).Val(); ttl <= 0 || ttl > 10*time.Second {
		t.Errorf("TTL = %v, want (0, 10s]", ttl)
	}
	if err := c.Del(t.Context(), key); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Get(t.Context(), key); !errors.Is(err, cached.ErrMiss) {
		t.Errorf("Get after Del error = %v, want ErrMiss", err)
	}
}

func TestRealRedisUnreachableFallsBack(t *testing.T) {
	client := redis.NewClient(&redis.Options{
		Addr:        "127.0.0.1:1",
		DialTimeout: 20 * time.Millisecond,
		MaxRetries:  -1,
	})
	defer client.Close()

	mem := memory.New()
	mem.AddEvent(booking.Event{ID: "e1"}, "A1")
	s := cached.New(mem, cached.NewRedis(client), quietLogger())

	if _, err := s.Hold(t.Context(), "e1", "A1", "alice", time.Minute); err != nil {
		t.Fatalf("Hold with Redis unreachable: %v", err)
	}
	if got := statusOf(t, s, "A1"); got != booking.SeatHeld {
		t.Errorf("status with Redis unreachable = %s, want held", got)
	}
	if s.Stats().Errors == 0 {
		t.Error("expected Redis errors to be counted")
	}
}
