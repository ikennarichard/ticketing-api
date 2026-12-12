package main

import (
	"context"
	"expvar"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/pprof"
	"os"
	"runtime"
	"strconv"

	"github.com/jackc/pgx/v5/pgxpool"

	"ticketing-api/internal/store/cached"
)

const (
	mutexProfileFraction = 5
	blockProfileRateNs   = 10_000
)

func startDebugServer(addr string, logger *slog.Logger) (func(context.Context) error, error) {
	runtime.SetMutexProfileFraction(mutexProfileFraction)
	runtime.SetBlockProfileRate(blockProfileRateNs)

	mux := http.NewServeMux()
	mux.HandleFunc("/debug/pprof/", pprof.Index)
	mux.HandleFunc("/debug/pprof/cmdline", pprof.Cmdline)
	mux.HandleFunc("/debug/pprof/profile", pprof.Profile)
	mux.HandleFunc("/debug/pprof/symbol", pprof.Symbol)
	mux.HandleFunc("/debug/pprof/trace", pprof.Trace)
	mux.Handle("/debug/vars", expvar.Handler())

	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("listen on debug addr %s: %w", addr, err)
	}
	srv := newServer(mux, logger)
	srv.WriteTimeout = 0
	logger.Info("debug server (pprof, expvar) listening", "addr", ln.Addr().String())

	return func(ctx context.Context) error {
		return serve(ctx, srv, ln, logger.With("server", "debug"))
	}, nil
}

func publishPoolStats(pool *pgxpool.Pool) {
	expvar.Publish("pgxpool", expvar.Func(func() any {
		st := pool.Stat()
		return map[string]any{
			"max_conns":            st.MaxConns(),
			"total_conns":          st.TotalConns(),
			"acquired_conns":       st.AcquiredConns(),
			"acquire_count":        st.AcquireCount(),
			"empty_acquire_count":  st.EmptyAcquireCount(),
			"acquire_duration_ns":  st.AcquireDuration().Nanoseconds(),
			"canceled_acquire_cnt": st.CanceledAcquireCount(),
		}
	}))
}

func publishCacheStats(s *cached.Store) {
	expvar.Publish("cache", expvar.Func(func() any {
		return s.Stats()
	}))
}

func newPool(ctx context.Context, dbURL string) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(dbURL)
	if err != nil {
		return nil, fmt.Errorf("parse DATABASE_URL: %w", err)
	}
	maxConns, err := envInt("DB_MAX_CONNS", int(cfg.MaxConns))
	if err != nil {
		return nil, err
	}
	cfg.MaxConns = int32(maxConns)
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("create pool: %w", err)
	}
	publishPoolStats(pool)
	return pool, nil
}

func envInt(key string, fallback int) (int, error) {
	v := os.Getenv(key)
	if v == "" {
		return fallback, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 {
		return 0, fmt.Errorf("%s must be a positive integer, got %q", key, v)
	}
	return n, nil
}
