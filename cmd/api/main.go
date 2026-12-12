package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
	"golang.org/x/sync/errgroup"

	"ticketing-api/internal/background"
	"ticketing-api/internal/booking"
	"ticketing-api/internal/httpapi"
	"ticketing-api/internal/store/cached"
	"ticketing-api/internal/store/memory"
	"ticketing-api/internal/store/postgres"
	"ticketing-api/migrations"
)

const (
	defaultAddr     = ":8080"
	shutdownTimeout = 10 * time.Second
	reaperInterval  = 30 * time.Second
	redisPoolSize   = 20
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	slog.SetDefault(logger)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := run(ctx, logger); err != nil {
		logger.Error("server stopped", "err", err)
		os.Exit(1)
	}
	logger.Info("server stopped cleanly")
}

func run(ctx context.Context, logger *slog.Logger) error {
	addr := envOr("ADDR", defaultAddr)

	stores, err := openStores(ctx, logger)
	if err != nil {
		return err
	}
	stores, err = withCache(ctx, stores, logger)
	if err != nil {
		stores.close()
		return err
	}
	defer stores.close()

	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", addr, err)
	}

	srv := newServer(httpapi.NewHandler(stores.booking, stores.idem, logger), logger)
	logger.Info("starting api", "addr", ln.Addr().String())

	g, gctx := errgroup.WithContext(ctx)
	g.Go(func() error {
		return serve(gctx, srv, ln, logger)
	})
	g.Go(func() error {
		return background.RunEvery(gctx, reaperInterval, logger.With("task", "reaper"), stores.reap)
	})
	return g.Wait()
}

type stores struct {
	booking booking.Store
	idem    booking.IdempotencyStore
	close   func()
}

func (s stores) reap(ctx context.Context) error {
	events, err := s.booking.ReleaseExpiredHolds(ctx)
	if err != nil {
		return err
	}
	keys, err := s.idem.DeleteExpired(ctx, booking.IdempotencyKeyMaxAge)
	if err != nil {
		return err
	}
	if len(events) > 0 || keys > 0 {
		slog.Default().InfoContext(ctx, "reaper ran", "events_with_released_holds", len(events), "idempotency_keys_deleted", keys)
	}
	return nil
}

func withCache(ctx context.Context, s stores, logger *slog.Logger) (stores, error) {
	redisURL := os.Getenv("REDIS_URL")
	if redisURL == "" {
		logger.Info("REDIS_URL not set, seat-map cache disabled")
		return s, nil
	}

	redis.SetLogger(redisLogger{logger.With("component", "go-redis")})
	opts, err := redis.ParseURL(redisURL)
	if err != nil {
		return s, fmt.Errorf("parse REDIS_URL: %w", err)
	}
	opts.PoolSize = redisPoolSize
	opts.DialTimeout = 500 * time.Millisecond
	opts.ReadTimeout = cached.DefaultCallTimeout
	opts.WriteTimeout = cached.DefaultCallTimeout
	client := redis.NewClient(opts)

	pingCtx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	if err := client.Ping(pingCtx).Err(); err != nil {
		logger.Warn("redis unreachable at startup; serving from postgres until it recovers", "err", err)
	}

	logger.Info("seat-map cache enabled", "ttl", cached.DefaultSeatsTTL.String())
	closeInner := s.close
	return stores{
		booking: cached.New(s.booking, cached.NewRedis(client), logger),
		idem:    s.idem,
		close: func() {
			if err := client.Close(); err != nil {
				logger.Warn("close redis", "err", err)
			}
			closeInner()
		},
	}, nil
}

func openStores(ctx context.Context, logger *slog.Logger) (stores, error) {
	dbURL := os.Getenv("DATABASE_URL")
	if dbURL == "" {
		logger.Warn("DATABASE_URL not set, using in-memory store")
		store := memory.New()
		store.AddEvent(booking.Event{ID: "e1", Name: "Demo Concert"}, "A1", "A2", "A3", "B1", "B2", "B3")
		return stores{booking: store, idem: memory.NewIdempotency(), close: func() {}}, nil
	}

	strategy, err := postgres.ParseStrategy(envOr("BOOKING_STRATEGY", string(postgres.StrategyForUpdate)))
	if err != nil {
		return stores{}, err
	}

	pool, err := pgxpool.New(ctx, dbURL)
	if err != nil {
		return stores{}, fmt.Errorf("create pool: %w", err)
	}
	if err := prepareDatabase(ctx, pool); err != nil {
		pool.Close()
		return stores{}, err
	}

	logger.Info("using postgres store", "strategy", strategy)
	return stores{
		booking: postgres.New(pool, strategy),
		idem:    postgres.NewIdempotency(pool),
		close:   pool.Close,
	}, nil
}

func prepareDatabase(ctx context.Context, pool *pgxpool.Pool) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := pool.Ping(ctx); err != nil {
		return fmt.Errorf("ping postgres: %w", err)
	}
	if err := postgres.Migrate(ctx, pool, migrations.FS); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	return nil
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func newServer(h http.Handler, logger *slog.Logger) *http.Server {
	return &http.Server{
		Handler:           h,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       60 * time.Second,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelError),
	}
}

func serve(ctx context.Context, srv *http.Server, ln net.Listener, logger *slog.Logger) error {
	serveErr := make(chan error, 1)
	go func() {
		serveErr <- srv.Serve(ln)
	}()

	select {
	case err := <-serveErr:
		return fmt.Errorf("serve: %w", err)
	case <-ctx.Done():
	}

	logger.Info("shutting down", "timeout", shutdownTimeout.String())
	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()

	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("shutdown: %w", err)
	}
	if err := <-serveErr; !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("serve: %w", err)
	}
	return nil
}

type redisLogger struct {
	log *slog.Logger
}

func (l redisLogger) Printf(ctx context.Context, format string, v ...any) {
	l.log.DebugContext(ctx, fmt.Sprintf(format, v...))
}
