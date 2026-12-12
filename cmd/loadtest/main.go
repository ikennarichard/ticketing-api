package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"ticketing-api/internal/store/postgres"
)

type config struct {
	base      string
	debug     string
	dbURL     string
	scenario  string
	label     string
	requests  int
	workers   int
	seats     int
	statsWait time.Duration
}

func main() {
	var cfg config
	flag.StringVar(&cfg.base, "base", "http://127.0.0.1:8080", "API base URL")
	flag.StringVar(&cfg.debug, "debug", "", "API debug server URL for expvar stats, e.g. http://127.0.0.1:6060")
	flag.StringVar(&cfg.dbURL, "db", os.Getenv("DATABASE_URL"), "Postgres URL, used to create a fresh event and to count transactions")
	flag.StringVar(&cfg.scenario, "scenario", "book-hot", "book-hot | book-spread | hold-hot | seatmap")
	flag.StringVar(&cfg.label, "label", "", "free-text label printed with the results")
	flag.IntVar(&cfg.requests, "n", 10_000, "total requests")
	flag.IntVar(&cfg.workers, "c", 100, "concurrent workers")
	flag.IntVar(&cfg.seats, "seats", 1000, "seats in the event (book-spread, seatmap)")
	flag.DurationVar(&cfg.statsWait, "stats-wait", 1500*time.Millisecond, "wait before reading Postgres stats, which are flushed about once a second")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	if err := run(ctx, cfg); err != nil {
		fmt.Fprintln(os.Stderr, "loadtest:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, cfg config) error {
	pool, err := pgxpool.New(ctx, cfg.dbURL)
	if err != nil {
		return fmt.Errorf("connect to postgres: %w", err)
	}
	defer pool.Close()

	seatCount := cfg.seats
	if cfg.scenario == "book-hot" || cfg.scenario == "hold-hot" {
		seatCount = 1
	}
	eventID, seatIDs, err := createEvent(ctx, pool, cfg.scenario, seatCount)
	if err != nil {
		return err
	}

	build, err := requestBuilder(cfg, eventID, seatIDs)
	if err != nil {
		return err
	}

	client := &http.Client{
		Timeout: 30 * time.Second,
		Transport: &http.Transport{
			MaxIdleConns:        cfg.workers,
			MaxIdleConnsPerHost: cfg.workers,
			IdleConnTimeout:     30 * time.Second,
		},
	}

	if cfg.scenario == "seatmap" {
		warm, _ := build(ctx, 0)
		if resp, err := client.Do(warm); err == nil {
			io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
		}
	}

	time.Sleep(cfg.statsWait)
	txBefore, err := transactions(ctx, pool)
	if err != nil {
		return err
	}
	varsBefore := debugVars(ctx, client, cfg.debug)

	res := hammer(ctx, client, cfg.requests, cfg.workers, build)

	time.Sleep(cfg.statsWait)
	txAfter, err := transactions(ctx, pool)
	if err != nil {
		return err
	}
	varsAfter := debugVars(ctx, client, cfg.debug)

	res.print(cfg, txAfter-txBefore, varsBefore, varsAfter)
	return nil
}

func createEvent(ctx context.Context, pool *pgxpool.Pool, scenario string, seats int) (string, []string, error) {
	labels := make([]string, seats)
	for i := range labels {
		labels[i] = fmt.Sprintf("S%04d", i)
	}
	store := postgres.New(pool, postgres.StrategyForUpdate)
	eventID, err := store.CreateEvent(ctx, "loadtest "+scenario, labels...)
	if err != nil {
		return "", nil, fmt.Errorf("create event: %w", err)
	}
	list, err := store.ListSeats(ctx, eventID)
	if err != nil {
		return "", nil, fmt.Errorf("list seats: %w", err)
	}
	ids := make([]string, len(list))
	for i, s := range list {
		ids[i] = s.ID
	}
	return eventID, ids, nil
}

type buildFunc func(ctx context.Context, i int) (*http.Request, error)

func requestBuilder(cfg config, eventID string, seatIDs []string) (buildFunc, error) {
	runID := time.Now().UnixNano()
	switch cfg.scenario {
	case "book-hot", "book-spread":
		url := cfg.base + "/events/" + eventID + "/bookings"
		return func(ctx context.Context, i int) (*http.Request, error) {
			body := fmt.Sprintf(`{"seat_id":%q,"user_id":"user-%d"}`, seatIDs[i%len(seatIDs)], i)
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader(body))
			if err == nil {
				req.Header.Set("Content-Type", "application/json")
			}
			return req, err
		}, nil
	case "hold-hot":
		url := cfg.base + "/events/" + eventID + "/holds"
		body := fmt.Sprintf(`{"seat_id":%q}`, seatIDs[0])
		return func(ctx context.Context, i int) (*http.Request, error) {
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader(body))
			if err == nil {
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("X-User-ID", fmt.Sprintf("user-%d", i))
				req.Header.Set("Idempotency-Key", fmt.Sprintf("lt-%d-%d", runID, i))
			}
			return req, err
		}, nil
	case "seatmap":
		url := cfg.base + "/events/" + eventID + "/seats"
		return func(ctx context.Context, _ int) (*http.Request, error) {
			return http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		}, nil
	default:
		return nil, fmt.Errorf("unknown scenario %q", cfg.scenario)
	}
}

type results struct {
	elapsed   time.Duration
	latencies []time.Duration
	statuses  map[int]int
	failures  int
}

type workerResult struct {
	latencies []time.Duration
	statuses  map[int]int
	failures  int
}

func hammer(ctx context.Context, client *http.Client, n, workers int, build buildFunc) results {
	jobs := make(chan int)
	perWorker := make([]workerResult, workers)

	start := time.Now()
	var wg sync.WaitGroup
	for w := range workers {
		wg.Go(func() {
			mine := workerResult{statuses: map[int]int{}}
			for i := range jobs {
				req, err := build(ctx, i)
				if err != nil {
					mine.failures++
					continue
				}
				t0 := time.Now()
				resp, err := client.Do(req)
				if err != nil {
					mine.failures++
					continue
				}
				io.Copy(io.Discard, resp.Body)
				resp.Body.Close()
				mine.latencies = append(mine.latencies, time.Since(t0))
				mine.statuses[resp.StatusCode]++
			}
			perWorker[w] = mine
		})
	}

feed:
	for i := range n {
		select {
		case jobs <- i:
		case <-ctx.Done():
			break feed
		}
	}
	close(jobs)
	wg.Wait()

	res := results{elapsed: time.Since(start), statuses: map[int]int{}}
	for _, w := range perWorker {
		res.latencies = append(res.latencies, w.latencies...)
		res.failures += w.failures
		for code, count := range w.statuses {
			res.statuses[code] += count
		}
	}
	slices.Sort(res.latencies)
	return res
}

func (r results) percentile(p float64) time.Duration {
	if len(r.latencies) == 0 {
		return 0
	}
	idx := int(float64(len(r.latencies)-1) * p)
	return r.latencies[idx]
}

func (r results) print(cfg config, tx int64, before, after map[string]map[string]float64) {
	done := len(r.latencies)
	fmt.Printf("== %s %s  (n=%d, c=%d)\n", cfg.scenario, cfg.label, cfg.requests, cfg.workers)
	fmt.Printf("   throughput  %.0f req/s over %v\n", float64(done)/r.elapsed.Seconds(), r.elapsed.Round(time.Millisecond))
	fmt.Printf("   latency     p50 %v  p90 %v  p99 %v  max %v\n",
		ms(r.percentile(0.50)), ms(r.percentile(0.90)), ms(r.percentile(0.99)), ms(r.percentile(1)))

	codes := slices.Sorted(func(yield func(int) bool) {
		for c := range r.statuses {
			if !yield(c) {
				return
			}
		}
	})
	parts := make([]string, 0, len(codes))
	for _, c := range codes {
		parts = append(parts, fmt.Sprintf("%d×%d", c, r.statuses[c]))
	}
	fmt.Printf("   statuses    %s  transport-errors %d\n", strings.Join(parts, "  "), r.failures)
	fmt.Printf("   postgres    %d transactions (%.2f per request, %.0f tx/s)\n",
		tx, float64(tx)/float64(max(done, 1)), float64(tx)/r.elapsed.Seconds())

	if d := delta(before, after, "cache"); d != nil {
		lookups := d["Hits"] + d["Misses"] + d["Errors"]
		hitRatio := 0.0
		if lookups > 0 {
			hitRatio = d["Hits"] / lookups
		}
		fmt.Printf("   cache       hits %.0f  misses %.0f  errors %.0f  db-loads %.0f  hit-ratio %.1f%%\n",
			d["Hits"], d["Misses"], d["Errors"], d["Loads"], hitRatio*100)
	}
	if d := delta(before, after, "pgxpool"); d != nil {
		acquires := max(d["acquire_count"], 1)
		fmt.Printf("   pgxpool     max %.0f  acquires %.0f  had-to-wait %.0f (%.1f%%)  avg-acquire %v\n",
			after["pgxpool"]["max_conns"], d["acquire_count"], d["empty_acquire_count"],
			100*d["empty_acquire_count"]/acquires,
			ms(time.Duration(d["acquire_duration_ns"]/acquires)))
	}
	fmt.Println()
}

func ms(d time.Duration) string {
	return fmt.Sprintf("%.1fms", float64(d.Microseconds())/1000)
}

func transactions(ctx context.Context, pool *pgxpool.Pool) (int64, error) {
	var n int64
	err := pool.QueryRow(ctx,
		`SELECT xact_commit + xact_rollback FROM pg_stat_database WHERE datname = current_database()`,
	).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("read pg_stat_database: %w", err)
	}
	return n, nil
}

func debugVars(ctx context.Context, client *http.Client, debugURL string) map[string]map[string]float64 {
	if debugURL == "" {
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, debugURL+"/debug/vars", nil)
	if err != nil {
		return nil
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()

	var raw map[string]json.RawMessage
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return nil
	}
	out := map[string]map[string]float64{}
	for _, name := range []string{"cache", "pgxpool"} {
		var m map[string]float64
		if json.Unmarshal(raw[name], &m) == nil && m != nil {
			out[name] = m
		}
	}
	return out
}

func delta(before, after map[string]map[string]float64, name string) map[string]float64 {
	a, ok := after[name]
	if !ok {
		return nil
	}
	d := make(map[string]float64, len(a))
	for k, v := range a {
		d[k] = v - before[name][k]
	}
	return d
}
