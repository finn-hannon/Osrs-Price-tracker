# OSRS Market Tracker — Phase 1/2 Scaffold

This is a working ingestion pipeline: it fetches the item mapping once at
startup, then runs two independent tickers — `/latest` every 60s (price)
and `/5m` every 5 min (volume) — feeding a worker pool that updates a
thread-safe in-memory cache.

## Run it

```
go run .
```

You should see log lines for the mapping fetch, then a "latest tick
processed" line every 60 seconds and a "5m volume tick processed" line
every 5 minutes. Ctrl+C triggers a clean shutdown.

## View the data

Open **http://localhost:8080** in a browser. There's a search box (name
search, case-insensitive, debounced) and a table showing current
high/low, all-time high/low, 5-minute volume, and buy limit per item.

Or hit the JSON API directly:

```
curl 'http://localhost:8080/api/items?name=whip'
curl 'http://localhost:8080/api/items?id=4151'
```

Note the table will be empty for the first ~60s after startup (before
the first `/latest` tick lands) even though the mapping loads
immediately — that's expected, prices just haven't arrived yet.

## What's deliberately included vs. left as a next step

**Included (and why, vs. the original plan):**
- `RWMutex` + plain map instead of `sync.Map` — see the comment in
  `internal/cache/cache.go`.
- Two separate tickers instead of one, because `/latest` has no volume
  field — see `internal/wiki/client.go`.
- Buffered job channel sized to item count, so the 60s tick never blocks
  on slow workers.
- Retry-with-backoff and `context`-based graceful shutdown in the client
  and `main.go`.
- `log/slog` for structured logging (stdlib, no dependency added).

**Left as your next step (Phase 3 in the original plan):**
- The actual anomaly checks (ATH/ATL breaks are half-wired — see
  `worker()` — but margin/tax and panic-dump logic aren't written yet).
- Writing to Postgres/Timescale (the mapping fetch just logs a count
  right now).
- The WebSocket hub and frontend (Phase 4).

## Try this first

Run it, watch the logs for a couple of ticks, then open
`internal/cache/cache.go` and add a `Snapshot()`-based print of the top 5
items by `AllTimeHigh - Low` spread right after each `latest tick
processed` log line. That's a good gentle first extension before jumping
into the full worker-pool anomaly logic.
