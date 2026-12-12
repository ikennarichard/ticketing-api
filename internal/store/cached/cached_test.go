package cached_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"ticketing-api/internal/booking"
	"ticketing-api/internal/booking/storetest"
	"ticketing-api/internal/store/cached"
	"ticketing-api/internal/store/memory"
)

type fakeCache struct {
	mu      sync.Mutex
	entries map[string]fakeEntry
	failing atomic.Bool
	hang    atomic.Bool
}

type fakeEntry struct {
	value   []byte
	expires time.Time
}

func newFakeCache() *fakeCache {
	return &fakeCache{entries: make(map[string]fakeEntry)}
}

var errCacheDown = errors.New("connection refused")

func (f *fakeCache) unavailable(ctx context.Context) error {
	if f.hang.Load() {
		<-ctx.Done()
		return ctx.Err()
	}
	if f.failing.Load() {
		return errCacheDown
	}
	return nil
}

func (f *fakeCache) Get(ctx context.Context, key string) ([]byte, error) {
	if err := f.unavailable(ctx); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	e, ok := f.entries[key]
	if !ok || time.Now().After(e.expires) {
		return nil, cached.ErrMiss
	}
	return e.value, nil
}

func (f *fakeCache) Set(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	if err := f.unavailable(ctx); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.entries[key] = fakeEntry{value: value, expires: time.Now().Add(ttl)}
	return nil
}

func (f *fakeCache) Del(ctx context.Context, keys ...string) error {
	if err := f.unavailable(ctx); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, k := range keys {
		delete(f.entries, k)
	}
	return nil
}

func (f *fakeCache) has(key string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	e, ok := f.entries[key]
	return ok && time.Now().Before(e.expires)
}

func quietLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func newCachedMemory(labels ...string) (*cached.Store, *memory.Store, *fakeCache) {
	mem := memory.New()
	mem.AddEvent(booking.Event{ID: "e1"}, labels...)
	fc := newFakeCache()
	return cached.New(mem, fc, quietLogger()), mem, fc
}

func statusOf(t *testing.T, s booking.Store, seatID string) booking.SeatStatus {
	t.Helper()
	seats, err := s.ListSeats(t.Context(), "e1")
	if err != nil {
		t.Fatalf("ListSeats: %v", err)
	}
	for _, seat := range seats {
		if seat.ID == seatID {
			return seat.Status
		}
	}
	t.Fatalf("seat %s missing", seatID)
	return ""
}

func TestHoldContractWithCache(t *testing.T) {
	storetest.RunHoldTests(t, func(t *testing.T, labels ...string) (booking.Store, string, map[string]string) {
		s, _, _ := newCachedMemory(labels...)
		seats := make(map[string]string, len(labels))
		for _, l := range labels {
			seats[l] = l
		}
		return s, "e1", seats
	})
}

func TestMissThenHit(t *testing.T) {
	s, _, fc := newCachedMemory("A1", "A2")

	for range 3 {
		if got := statusOf(t, s, "A1"); got != booking.SeatAvailable {
			t.Fatalf("status = %s, want available", got)
		}
	}

	st := s.Stats()
	if st.Misses != 1 || st.Hits != 2 || st.Loads != 1 {
		t.Errorf("stats = %+v, want 1 miss, 2 hits, 1 load", st)
	}
	if !fc.has(cached.SeatsKey("e1")) {
		t.Error("seat map was not stored in the cache")
	}
}

func TestNotFoundIsNotCached(t *testing.T) {
	s, _, fc := newCachedMemory("A1")
	if _, err := s.ListSeats(t.Context(), "nope"); !errors.Is(err, booking.ErrNotFound) {
		t.Fatalf("ListSeats(unknown) error = %v, want ErrNotFound", err)
	}
	if fc.has(cached.SeatsKey("nope")) {
		t.Error("a not-found result was cached")
	}
}

func TestEveryWriteInvalidates(t *testing.T) {
	key := cached.SeatsKey("e1")
	warm := func(t *testing.T, s *cached.Store, fc *fakeCache) {
		t.Helper()
		statusOf(t, s, "A1")
		if !fc.has(key) {
			t.Fatal("cache not warm")
		}
	}

	tests := []struct {
		name  string
		write func(t *testing.T, s *cached.Store) error
		want  booking.SeatStatus
	}{
		{"book", func(t *testing.T, s *cached.Store) error {
			_, err := s.Book(t.Context(), "e1", "A1", "alice")
			return err
		}, booking.SeatBooked},
		{"hold", func(t *testing.T, s *cached.Store) error {
			_, err := s.Hold(t.Context(), "e1", "A1", "alice", time.Minute)
			return err
		}, booking.SeatHeld},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, _, fc := newCachedMemory("A1")
			warm(t, s, fc)
			if err := tt.write(t, s); err != nil {
				t.Fatal(err)
			}
			if fc.has(key) {
				t.Error("key still cached after write")
			}
			if got := statusOf(t, s, "A1"); got != tt.want {
				t.Errorf("status after write = %s, want %s", got, tt.want)
			}
		})
	}

	t.Run("confirm and release", func(t *testing.T) {
		s, _, fc := newCachedMemory("A1", "A2")
		h1, err := s.Hold(t.Context(), "e1", "A1", "alice", time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		h2, err := s.Hold(t.Context(), "e1", "A2", "alice", time.Minute)
		if err != nil {
			t.Fatal(err)
		}

		warm(t, s, fc)
		if _, err := s.Confirm(t.Context(), h1.ID, "alice"); err != nil {
			t.Fatal(err)
		}
		if fc.has(key) {
			t.Error("key still cached after confirm")
		}

		warm(t, s, fc)
		if _, err := s.Release(t.Context(), h2.ID, "alice"); err != nil {
			t.Fatal(err)
		}
		if fc.has(key) {
			t.Error("key still cached after release")
		}
		if got := statusOf(t, s, "A2"); got != booking.SeatAvailable {
			t.Errorf("A2 after release = %s, want available", got)
		}
	})

	t.Run("failed write keeps the cache", func(t *testing.T) {
		s, _, fc := newCachedMemory("A1")
		if _, err := s.Book(t.Context(), "e1", "A1", "alice"); err != nil {
			t.Fatal(err)
		}
		warm(t, s, fc)
		if _, err := s.Book(t.Context(), "e1", "A1", "bob"); !errors.Is(err, booking.ErrSeatTaken) {
			t.Fatalf("second Book error = %v", err)
		}
		if !fc.has(key) {
			t.Error("a rejected write should not invalidate")
		}
	})
}

func TestReaperInvalidates(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, _, fc := newCachedMemory("A1")
		if _, err := s.Hold(t.Context(), "e1", "A1", "alice", time.Second); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * time.Second)
		statusOf(t, s, "A1")

		events, err := s.ReleaseExpiredHolds(t.Context())
		if err != nil || len(events) != 1 {
			t.Fatalf("ReleaseExpiredHolds() = %v, %v", events, err)
		}
		if fc.has(cached.SeatsKey("e1")) {
			t.Error("key still cached after the reaper released a hold")
		}
	})
}

func TestCacheDownFallsBackToStore(t *testing.T) {
	s, _, fc := newCachedMemory("A1")
	fc.failing.Store(true)

	if got := statusOf(t, s, "A1"); got != booking.SeatAvailable {
		t.Errorf("status with cache down = %s", got)
	}
	if _, err := s.Hold(t.Context(), "e1", "A1", "alice", time.Minute); err != nil {
		t.Fatalf("Hold with cache down: %v", err)
	}
	if got := statusOf(t, s, "A1"); got != booking.SeatHeld {
		t.Errorf("status after hold with cache down = %s, want held", got)
	}
	if st := s.Stats(); st.Errors == 0 {
		t.Errorf("stats = %+v, want cache errors counted", st)
	}
}

func TestSlowCacheIsBoundedByTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, _, fc := newCachedMemory("A1")
		fc.hang.Store(true)

		start := time.Now()
		if got := statusOf(t, s, "A1"); got != booking.SeatAvailable {
			t.Errorf("status = %s", got)
		}
		elapsed := time.Since(start)
		if elapsed > 3*cached.DefaultCallTimeout {
			t.Errorf("ListSeats took %v with a hanging cache, want about %v (GET + SET timeouts)", elapsed, 2*cached.DefaultCallTimeout)
		}
	})
}

type gatedStore struct {
	booking.Store
	calls   atomic.Int64
	release chan struct{}
}

func (g *gatedStore) ListSeats(ctx context.Context, eventID string) ([]booking.Seat, error) {
	g.calls.Add(1)
	<-g.release
	return g.Store.ListSeats(ctx, eventID)
}

func TestSingleflightCollapsesConcurrentMisses(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const readers = 1000
		mem := memory.New()
		mem.AddEvent(booking.Event{ID: "e1"}, "A1")
		gate := &gatedStore{Store: mem, release: make(chan struct{})}
		s := cached.New(gate, newFakeCache(), quietLogger())

		var wg sync.WaitGroup
		for range readers {
			wg.Go(func() {
				if _, err := s.ListSeats(t.Context(), "e1"); err != nil {
					t.Errorf("ListSeats: %v", err)
				}
			})
		}
		synctest.Wait()
		close(gate.release)
		wg.Wait()

		if got := gate.calls.Load(); got != 1 {
			t.Errorf("database loads for %d concurrent misses = %d, want 1", readers, got)
		}
	})
}

func TestCallerCanGiveUpOnSharedLoad(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		mem := memory.New()
		mem.AddEvent(booking.Event{ID: "e1"}, "A1")
		gate := &gatedStore{Store: mem, release: make(chan struct{})}
		s := cached.New(gate, newFakeCache(), quietLogger())

		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		if _, err := s.ListSeats(ctx, "e1"); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("ListSeats with deadline = %v, want DeadlineExceeded", err)
		}
		close(gate.release)
	})
}

type pausingStore struct {
	booking.Store
	once    sync.Once
	loaded  chan struct{}
	proceed chan struct{}
	pausing atomic.Bool
}

func (p *pausingStore) ListSeats(ctx context.Context, eventID string) ([]booking.Seat, error) {
	seats, err := p.Store.ListSeats(ctx, eventID)
	if p.pausing.Load() {
		p.once.Do(func() {
			close(p.loaded)
			<-p.proceed
		})
	}
	return seats, err
}

func TestStaleSetAfterDeleteIsBoundedByTTL(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		mem := memory.New()
		mem.AddEvent(booking.Event{ID: "e1"}, "A1")
		paused := &pausingStore{Store: mem, loaded: make(chan struct{}), proceed: make(chan struct{})}
		paused.pausing.Store(true)
		s := cached.New(paused, newFakeCache(), quietLogger())

		readerDone := make(chan struct{})
		go func() {
			defer close(readerDone)
			if _, err := s.ListSeats(t.Context(), "e1"); err != nil {
				t.Errorf("reader: %v", err)
			}
		}()

		<-paused.loaded
		if _, err := s.Hold(t.Context(), "e1", "A1", "alice", time.Hour); err != nil {
			t.Fatal(err)
		}
		close(paused.proceed)
		<-readerDone

		if got := statusOf(t, s, "A1"); got != booking.SeatAvailable {
			t.Fatalf("expected the race to leave a stale 'available' in the cache, got %s", got)
		}

		time.Sleep(cached.DefaultSeatsTTL * 13 / 10)
		if got := statusOf(t, s, "A1"); got != booking.SeatHeld {
			t.Errorf("after the TTL the seat shows %s, want held", got)
		}
	})
}

type countingHandler struct {
	slog.Handler
	warnings   atomic.Int64
	suppressed atomic.Int64
}

func (h *countingHandler) Enabled(context.Context, slog.Level) bool { return true }

func (h *countingHandler) Handle(_ context.Context, r slog.Record) error {
	if r.Level == slog.LevelWarn {
		h.warnings.Add(1)
		r.Attrs(func(a slog.Attr) bool {
			if a.Key == "suppressed_since_last_warning" {
				h.suppressed.Store(a.Value.Int64())
			}
			return true
		})
	}
	return nil
}

func TestCacheWarningsAreRateLimited(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		mem := memory.New()
		mem.AddEvent(booking.Event{ID: "e1"}, "A1")
		fc := newFakeCache()
		fc.failing.Store(true)
		h := &countingHandler{}
		s := cached.New(mem, fc, slog.New(h))

		var wg sync.WaitGroup
		for range 500 {
			wg.Go(func() {
				if _, err := s.ListSeats(t.Context(), "e1"); err != nil {
					t.Errorf("ListSeats: %v", err)
				}
			})
		}
		wg.Wait()

		if got := h.warnings.Load(); got != 1 {
			t.Errorf("warnings for a burst of failures = %d, want 1", got)
		}
		if errs := s.Stats().Errors; errs < 500 {
			t.Errorf("errors counted = %d, want every failure counted (>= 500)", errs)
		}

		time.Sleep(time.Second)
		if _, err := s.ListSeats(t.Context(), "e1"); err != nil {
			t.Fatal(err)
		}
		if got := h.warnings.Load(); got != 2 {
			t.Errorf("warnings after one second = %d, want 2", got)
		}
		if got := h.suppressed.Load(); got < 499 {
			t.Errorf("second warning reports %d suppressed, want the burst counted", got)
		}
	})
}
