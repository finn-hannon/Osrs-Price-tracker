// Package cache holds the live in-memory state of all tracked items.
//
// Deliberately a plain map + sync.RWMutex rather than sync.Map: our access
// pattern is "read ~4000 keys constantly, overwrite most of them every 60s",
// which is exactly the case where sync.Map's internal read/dirty-map
// bookkeeping loses to a plain map guarded by a mutex. sync.Map shines for
// append-mostly or disjoint-key-per-goroutine workloads, neither of which
// applies here.
package cache

import (
	"sync"

	"osrs-tracker/internal/wiki"
)

type ItemState struct {
	ID       int
	High     int64
	HighTime int64
	Low      int64
	LowTime  int64

	// Populated from /5m, not /latest.
	HighVolume int64
	LowVolume  int64

	// Tracked for ATH/ATL anomaly checks.
	AllTimeHigh int64
	AllTimeLow  int64

	// Populated once from /mapping via SeedMapping. Empty Name means the
	// mapping hasn't loaded yet — callers should skip such entries rather
	// than show a blank row.
	Name     string
	HighAlch int
	BuyLimit int
}

type Cache struct {
	mu    sync.RWMutex
	items map[int]ItemState
}

func New() *Cache {
	return &Cache{items: make(map[int]ItemState)}
}

// Get returns a copy of the item's state and whether it exists.
func (c *Cache) Get(id int) (ItemState, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	s, ok := c.items[id]
	return s, ok
}

// Set overwrites (or inserts) an item's state.
func (c *Cache) Set(id int, s ItemState) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.items[id] = s
}

// Snapshot returns a shallow copy of every item's state, safe to range over
// without holding the lock. Use for dispatching work to the worker pool.
func (c *Cache) Snapshot() map[int]ItemState {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make(map[int]ItemState, len(c.items))
	for k, v := range c.items {
		out[k] = v
	}
	return out
}

func (c *Cache) Len() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return len(c.items)
}

// SeedMapping joins static item metadata (name, buy limit, high alch) into
// the cache, preserving any price data already present for that ID. Call
// once at startup right after FetchMapping.
func (c *Cache) SeedMapping(mapping []wiki.ItemMapping) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, m := range mapping {
		s := c.items[m.ID] // zero value if not yet present
		s.ID = m.ID
		s.Name = m.Name
		s.HighAlch = m.HighAlch
		s.BuyLimit = m.BuyLimit
		c.items[m.ID] = s
	}
}
