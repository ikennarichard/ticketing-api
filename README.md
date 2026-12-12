# ticketing-api

A concurrent ticketing API in Go. The one rule it exists to enforce: **two buyers must never book the same seat**, however many requests arrive at once.

It's a learning project, built task by task to understand Go concurrency and backend design: goroutines and mutexes, then HTTP, then Postgres-level concurrency control, holds with expiry, idempotency, a Redis read cache, load testing and profiling, and finally a channel-based (actor) design for comparison.

Under load, every run ended with exactly one winner on a hot seat (10,000 requests, 100 concurrent workers) and exactly 1,000 winners across 1,000 seats. That held for all three locking strategies, with and without the cache, and across two API instances.

---

## Architecture

```
cmd/api            wiring, config, graceful shutdown, errgroup (server + reaper + debug server)
cmd/loadtest       load generator: throughput, p50/p99, Postgres tx, cache + pool stats
internal/booking   domain types, sentinel errors, Store and IdempotencyStore interfaces
internal/httpapi   handlers, JSON, error → status mapping, request logging, idempotency middleware
internal/store/
  memory           in-memory store: a lock per event (sync.RWMutex)
  actor            in-memory store: one goroutine per event, no locks
  postgres         Postgres store: 3 booking strategies, holds, idempotency keys, migrations
  cached           Redis cache-aside decorator for seat maps (singleflight, fail-open)
internal/notify    bounded worker pool for confirmation "emails" (decorator)
internal/background  ticker loop used by the reaper
migrations         embedded SQL, applied at startup under an advisory lock
```

The stores stack as decorators around one interface:

```
httpapi  →  notify.Store  →  cached.Store  →  postgres.Store   (or memory / actor)
```

Redis only ever speeds up reads. Holds, bookings and idempotency keys live in Postgres, and no write path reads the cache.

## Quick start

```bash
docker compose up -d --wait          # Postgres on 5434, Redis on 6380

export DATABASE_URL='postgres://ticketing:ticketing@127.0.0.1:5434/ticketing?sslmode=disable'
export REDIS_URL='redis://127.0.0.1:6380/0'
go run ./cmd/api
```

With no `DATABASE_URL` set, the API runs on an in-memory store with a demo event `e1` (seats A1–B3). With Postgres, the demo event ID is `00000000-0000-0000-0000-0000000000e1`.

```bash
EV=00000000-0000-0000-0000-0000000000e1
SEAT=$(curl -s "http://localhost:8080/events/$EV/seats" | jq -r '.[0].seat_id')

HOLD=$(curl -s -X POST "http://localhost:8080/events/$EV/holds" \
  -H 'X-User-ID: alice' -H 'Idempotency-Key: k1' \
  -H 'Content-Type: application/json' \
  -d "{\"seat_id\":\"$SEAT\"}" | jq -r '.hold_id')

curl -s -X POST "http://localhost:8080/holds/$HOLD/confirm" \
  -H 'X-User-ID: alice' -H 'Idempotency-Key: k2'
```

(Uses [`jq`](https://jqlang.org/) to pull fields out of the JSON.)

## API

| Method & path | Success | Errors |
|---|---|---|
| `GET /events/{id}/seats` | `200` seats with status (may be up to 5 s stale when cached) | `404` |
| `POST /events/{id}/holds` `{"seat_id"}` | `201` `{hold_id, expires_at, ...}` | `409` taken, `404`, `400` |
| `POST /holds/{id}/confirm` | `201` booking | `410` expired, `403` not yours, `404`, `409` already confirmed |
| `DELETE /holds/{id}` | `204` (releasing twice is fine) | `403`, `404`, `409` already confirmed |
| `POST /events/{id}/bookings` `{"seat_id","user_id"}` | `201` (direct booking, kept for strategy comparison) | `409`, `404`, `400` |
| `GET /bookings/{id}` | `200` | `404` |

- `X-User-ID` identifies the caller. `Idempotency-Key` is required on both hold and confirm POSTs. A retry with the same key replays the original response byte for byte, with the header `Idempotent-Replayed: true`.
- Errors always use this shape: `{"error": {"code": "seat_taken", "message": "..."}}`.

## Configuration

| Variable | Default | Purpose |
|---|---|---|
| `ADDR` | `:8080` | API listen address |
| `DATABASE_URL` | unset (in-memory) | Postgres connection string |
| `BOOKING_STRATEGY` | `for_update` | `unique`, `for_update` or `optimistic` (direct booking only) |
| `DB_MAX_CONNS` | pgxpool default | Connection pool size (16–32 measured best on the dev laptop) |
| `REDIS_URL` | unset (no cache) | Enables the seat-map cache |
| `REDIS_POOL_SIZE` / `CACHE_TIMEOUT` | `20` / `50ms` | Redis client tuning |
| `MEMORY_STORE` | `mutex` | `mutex` or `actor` when there's no database |
| `DEBUG_ADDR` | unset | pprof and expvar server, e.g. `127.0.0.1:6060` |

## Testing

```bash
go test -race ./...                                    # unit tests; DB/Redis tests skip
export TEST_DATABASE_URL=$DATABASE_URL
export TEST_REDIS_URL=$REDIS_URL
go test -race -count=3 ./...                           # everything, including integration
go test -bench . -benchmem ./internal/store/...        # mutex vs actor, lock granularity
```

---

## What I learned

This project takes one simple promise, "never sell the same seat twice", and keeps it true while thousands of people click "buy" at the same moment. That one rule forced me through almost everything a real backend deals with: crowds, crashes, retries, slow networks and more than one server.

- **Doing things at the same time is where bugs hide.** Code that works for one user can break badly for a hundred.
- **Let one trusted place make the final decision.** The database decides who gets the seat, not each server on its own.
- **Plan for things going wrong.** Requests get retried, servers restart and helpers go offline, and the app must still behave.

---

### 1. Taking a hold in one atomic statement

[internal/store/postgres/holds.go](internal/store/postgres/holds.go)

```go
err = s.pool.QueryRow(ctx, `
	UPDATE seats
	SET status = 'held', held_by = $3, hold_id = gen_random_uuid(),
	    held_until = now() + make_interval(secs => $4), version = version + 1
	WHERE id = $1 AND event_id = $2 AND `+seatIsFree+`
	RETURNING hold_id::text, held_until`,
	stID, evID, userID, ttl.Seconds(),
).Scan(&h.ID, &h.ExpiresAt)
```

The check and the act are one statement, so there's no gap for another buyer to slip into. `seatIsFree` treats an *expired* hold as available, so expiry is correct even if the reaper never runs. It uses the database clock (`now()`), so API servers with different clocks can't disagree. A hold costs one round trip with no explicit transaction.