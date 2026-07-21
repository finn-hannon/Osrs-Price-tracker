// Package wiki provides a client for the OSRS Wiki Real-Time Prices API.
package wiki

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"time"
)

const baseURL = "https://prices.runescape.wiki/api/v1/osrs"

// Client wraps http.Client with the mandatory User-Agent and retry logic.
// The Wiki team explicitly blocks generic/blank User-Agents, so identify
// yourself and include contact info per their docs.
type Client struct {
	http      *http.Client
	userAgent string
}

func NewClient(userAgent string) *Client {
	return &Client{
		http:      &http.Client{Timeout: 15 * time.Second},
		userAgent: userAgent,
	}
}

// ItemMapping is the static item metadata from /mapping (fetch once at startup).
type ItemMapping struct {
	ID         int    `json:"id"`
	Name       string `json:"name"`
	Members    bool   `json:"members"`
	HighAlch   int    `json:"highalch"`
	BuyLimit   int    `json:"limit"`
	Icon       string `json:"icon"`
}

// LatestResponse is the /latest payload: instant high/low prices, no volume.
type LatestResponse struct {
	Data map[string]LatestRecord `json:"data"`
}

type LatestRecord struct {
	High     int64 `json:"high"`
	HighTime int64 `json:"highTime"`
	Low      int64 `json:"low"`
	LowTime  int64 `json:"lowTime"`
}

// FiveMinResponse is the /5m payload: includes volume, refreshes every 5 min.
// Use this (not /latest) for anything volume-based, like panic-dump detection.
type FiveMinResponse struct {
	Timestamp int64                    `json:"timestamp"`
	Data      map[string]FiveMinRecord `json:"data"`
}

type FiveMinRecord struct {
	AvgHighPrice    *int64 `json:"avgHighPrice"`
	HighPriceVolume int64  `json:"highPriceVolume"`
	AvgLowPrice     *int64 `json:"avgLowPrice"`
	LowPriceVolume  int64  `json:"lowPriceVolume"`
}

func (c *Client) doGet(ctx context.Context, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", c.userAgent)

	var lastErr error
	// Basic retry with backoff: the API occasionally blips or rate-limits.
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			backoff := time.Duration(attempt) * 2 * time.Second
			slog.Warn("retrying wiki request", "path", path, "attempt", attempt, "backoff", backoff)
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(backoff):
			}
		}

		resp, err := c.http.Do(req)
		if err != nil {
			lastErr = err
			continue
		}

		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			lastErr = fmt.Errorf("unexpected status %d for %s", resp.StatusCode, path)
			continue
		}

		err = json.NewDecoder(resp.Body).Decode(out)
		resp.Body.Close()
		if err != nil {
			lastErr = fmt.Errorf("decode %s: %w", path, err)
			continue
		}
		return nil
	}
	return lastErr
}

// FetchMapping retrieves the static item catalogue. Call once at startup
// to seed Postgres, not on the 60s hot loop.
func (c *Client) FetchMapping(ctx context.Context) ([]ItemMapping, error) {
	var out []ItemMapping
	err := c.doGet(ctx, "/mapping", &out)
	return out, err
}

// FetchLatest retrieves instant high/low prices for all tracked items.
func (c *Client) FetchLatest(ctx context.Context) (*LatestResponse, error) {
	var out LatestResponse
	err := c.doGet(ctx, "/latest", &out)
	return &out, err
}

// FetchFiveMin retrieves 5-minute aggregated price + volume data.
// This is what you actually need for volume-spike / panic-dump detection.
func (c *Client) FetchFiveMin(ctx context.Context) (*FiveMinResponse, error) {
	var out FiveMinResponse
	err := c.doGet(ctx, "/5m", &out)
	return &out, err
}
