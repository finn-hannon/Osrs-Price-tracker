// Package api exposes the in-memory cache over HTTP: a JSON endpoint that
// supports lookup by exact item ID or fuzzy name search, and a plain HTML
// page so you can actually browse the data in a browser instead of curling
// JSON. No framework, no build step — stdlib net/http + vanilla JS, in
// keeping with the rest of the project.
package api

import (
	"encoding/json"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"osrs-tracker/internal/cache"
)

type Server struct {
	store *cache.Cache
}

// NewServer builds an *http.Server ready to ListenAndServe. Kept separate
// from main.go so main only owns startup/shutdown orchestration.
func NewServer(store *cache.Cache, addr string) *http.Server {
	s := &Server{store: store}
	mux := http.NewServeMux()
	mux.HandleFunc("/", s.handleIndex)
	mux.HandleFunc("/api/items", s.handleItems)
	return &http.Server{Addr: addr, Handler: mux}
}

// handleItems serves GET /api/items
//
//	?id=4151        -> exact match, single object, 404 if unknown
//	?name=whip      -> case-insensitive substring match, up to 100 results
//	(no params)     -> first 100 items alphabetically, as a browsing default
func (s *Server) handleItems(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	w.Header().Set("Content-Type", "application/json")

	if idStr := q.Get("id"); idStr != "" {
		id, err := strconv.Atoi(idStr)
		if err != nil {
			http.Error(w, `{"error":"invalid id"}`, http.StatusBadRequest)
			return
		}
		item, ok := s.store.Get(id)
		if !ok || item.Name == "" {
			http.Error(w, `{"error":"item not found"}`, http.StatusNotFound)
			return
		}
		json.NewEncoder(w).Encode(item)
		return
	}

	name := strings.ToLower(strings.TrimSpace(q.Get("name")))

	all := s.store.Snapshot()
	results := make([]cache.ItemState, 0, len(all))
	for _, item := range all {
		if item.Name == "" {
			continue // mapping hasn't seeded this entry yet
		}
		if name != "" && !strings.Contains(strings.ToLower(item.Name), name) {
			continue
		}
		results = append(results, item)
	}

	sort.Slice(results, func(i, j int) bool { return results[i].Name < results[j].Name })

	const maxResults = 100
	if len(results) > maxResults {
		results = results[:maxResults]
	}

	json.NewEncoder(w).Encode(results)
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write([]byte(indexHTML))
}

const indexHTML = `<!doctype html>
<html>
<head>
<meta charset="utf-8">
<title>OSRS Market Tracker</title>
<style>
  body { font-family: -apple-system, Segoe UI, Roboto, sans-serif; margin: 2rem; background: #f7f7f5; color: #1a1a1a; }
  h1 { font-size: 1.3rem; margin-bottom: 0.75rem; }
  input { width: 320px; padding: 0.5rem; font-size: 1rem; border: 1px solid #ccc; border-radius: 4px; }
  table { border-collapse: collapse; width: 100%; margin-top: 1rem; background: white; }
  th, td { text-align: left; padding: 0.5rem 0.75rem; border-bottom: 1px solid #eee; font-size: 0.9rem; }
  th { background: #f0f0ee; position: sticky; top: 0; }
  tr:hover { background: #fafaf7; }
  .num { text-align: right; font-variant-numeric: tabular-nums; }
  .muted { color: #888; font-size: 0.85rem; }
</style>
</head>
<body>
  <h1>OSRS Market Tracker</h1>
  <input id="search" type="text" placeholder="Search by item name (e.g. whip, rune)..." autofocus>
  <p class="muted" id="status">Loading...</p>
  <table>
    <thead>
      <tr>
        <th>Name</th><th>ID</th>
        <th class="num">Low</th><th class="num">High</th>
        <th class="num">ATL</th><th class="num">ATH</th>
        <th class="num">High Vol (5m)</th><th class="num">Low Vol (5m)</th>
        <th class="num">Buy Limit</th>
      </tr>
    </thead>
    <tbody id="rows"></tbody>
  </table>

<script>
const searchBox = document.getElementById('search');
const rowsEl = document.getElementById('rows');
const statusEl = document.getElementById('status');

function fmt(n) {
  if (n === undefined || n === null || n === 0) return '-';
  return n.toLocaleString();
}

async function load(query) {
  statusEl.textContent = 'Loading...';
  const url = query ? '/api/items?name=' + encodeURIComponent(query) : '/api/items';
  try {
    const res = await fetch(url);
    if (!res.ok) throw new Error(res.status);
    const items = await res.json();
    render(items);
  } catch (err) {
    statusEl.textContent = 'Failed to load: ' + err;
  }
}

function render(items) {
  rowsEl.innerHTML = '';
  for (const it of items) {
    const tr = document.createElement('tr');
    tr.innerHTML =
      '<td>' + it.Name + '</td>' +
      '<td class="muted">' + it.ID + '</td>' +
      '<td class="num">' + fmt(it.Low) + '</td>' +
      '<td class="num">' + fmt(it.High) + '</td>' +
      '<td class="num">' + fmt(it.AllTimeLow) + '</td>' +
      '<td class="num">' + fmt(it.AllTimeHigh) + '</td>' +
      '<td class="num">' + fmt(it.HighVolume) + '</td>' +
      '<td class="num">' + fmt(it.LowVolume) + '</td>' +
      '<td class="num">' + fmt(it.BuyLimit) + '</td>';
    rowsEl.appendChild(tr);
  }
  statusEl.textContent = items.length + ' item(s) shown' + (items.length === 100 ? ' (capped at 100 - refine your search)' : '');
}

// Debounce so we're not firing a request on every keystroke.
let debounceTimer;
searchBox.addEventListener('input', () => {
  clearTimeout(debounceTimer);
  debounceTimer = setTimeout(() => load(searchBox.value), 250);
});

load('');
</script>
</body>
</html>`
