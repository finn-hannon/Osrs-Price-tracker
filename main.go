package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"osrs-tracker/internal/api"
	"osrs-tracker/internal/cache"
	"osrs-tracker/internal/wiki"
)

// PriceJob is dispatched to worker goroutines for anomaly analysis.
type PriceJob struct {
	ItemID int
	Latest wiki.LatestRecord
}

const workerCount = 6

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))
	slog.SetDefault(logger)

	// Ctrl+C / SIGTERM cancels ctx, which unwinds every goroutine below cleanly.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	client := wiki.NewClient("OSRSMarketAnomalyTracker/0.1 (learning project; contact: you@example.com)")
	store := cache.New()

	// Startup: seed the mapping once. In a full build this writes to Postgres;
	// for now it just proves the endpoint and User-Agent work.
	mapping, err := client.FetchMapping(ctx)
	if err != nil {
		slog.Error("failed to fetch item mapping", "err", err)
		os.Exit(1)
	}
	store.SeedMapping(mapping)
	slog.Info("fetched item mapping", "count", len(mapping))

	// Buffered so the 60s dispatch loop never blocks waiting on workers -
	// an unbuffered channel here would stall ingestion if a batch takes
	// longer than 60s to drain.
	jobs := make(chan PriceJob, len(mapping))

	for i := 0; i < workerCount; i++ {
		go worker(ctx, i, jobs, store)
	}

	go runLatestLoop(ctx, client, store, jobs)
	go runVolumeLoop(ctx, client, store)

	srv := api.NewServer(store, ":8080")
	go func() {
		slog.Info("dashboard listening", "addr", srv.Addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("http server failed", "err", err)
		}
	}()

	slog.Info("pipeline running", "workers", workerCount)
	<-ctx.Done()
	slog.Info("shutdown signal received, draining goroutines")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		slog.Error("http server shutdown error", "err", err)
	}
	// Give in-flight workers a moment to finish before the process exits.
	time.Sleep(500 * time.Millisecond)
	slog.Info("shutdown complete")
}

// runLatestLoop polls /latest every 60s for instant high/low prices and
// dispatches each item as a job for the worker pool.
func runLatestLoop(ctx context.Context, client *wiki.Client, store *cache.Cache, jobs chan<- PriceJob) {
	ticker := time.NewTicker(60 * time.Second)
	defer ticker.Stop()

	fetch := func() {
		resp, err := client.FetchLatest(ctx)
		if err != nil {
			slog.Error("latest fetch failed", "err", err)
			return
		}
		for idStr, rec := range resp.Data {
			id, err := parseItemID(idStr)
			if err != nil {
				continue
			}
			select {
			case jobs <- PriceJob{ItemID: id, Latest: rec}:
			case <-ctx.Done():
				return
			}
		}
		slog.Info("latest tick processed", "items", len(resp.Data), "cache_size", store.Len())
	}

	fetch() // immediate fetch on startup so you see output right away
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			fetch()
		}
	}
}

// runVolumeLoop polls /5m every 5 minutes for volume data, which /latest
// does not provide. This is what the panic-dump / volume-spike checks
// should actually read from.
func runVolumeLoop(ctx context.Context, client *wiki.Client, store *cache.Cache) {
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()

	fetch := func() {
		resp, err := client.FetchFiveMin(ctx)
		if err != nil {
			slog.Error("5m fetch failed", "err", err)
			return
		}
		for idStr, rec := range resp.Data {
			id, err := parseItemID(idStr)
			if err != nil {
				continue
			}
			state, _ := store.Get(id)
			state.ID = id
			state.HighVolume = rec.HighPriceVolume
			state.LowVolume = rec.LowPriceVolume
			store.Set(id, state)
		}
		slog.Info("5m volume tick processed", "items", len(resp.Data))
	}

	fetch()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			fetch()
		}
	}
}

// worker consumes PriceJobs, updates the cache, and will eventually run
// anomaly checks (ATH/ATL, margin, panic-dump) — that logic is the next
// step once the pipeline itself is verified working end-to-end.
func worker(ctx context.Context, id int, jobs <-chan PriceJob, store *cache.Cache) {
	for {
		select {
		case <-ctx.Done():
			return
		case job, ok := <-jobs:
			if !ok {
				return
			}
			state, _ := store.Get(job.ItemID)
			state.ID = job.ItemID
			state.High = job.Latest.High
			state.HighTime = job.Latest.HighTime
			state.Low = job.Latest.Low
			state.LowTime = job.Latest.LowTime

			if state.AllTimeHigh == 0 || job.Latest.High > state.AllTimeHigh {
				state.AllTimeHigh = job.Latest.High
			}
			if state.AllTimeLow == 0 || (job.Latest.Low > 0 && job.Latest.Low < state.AllTimeLow) {
				state.AllTimeLow = job.Latest.Low
			}

			store.Set(job.ItemID, state)

			// NEXT STEP: run anomaly checks here (margin after 2% GE tax,
			// ATH/ATL breaks, panic-dump using state.HighVolume/LowVolume
			// from the 5m loop) and push results to a WebSocket broadcast
			// channel instead of just updating the cache.
		}
	}
}

func parseItemID(s string) (int, error) {
	return strconv.Atoi(s)
}
