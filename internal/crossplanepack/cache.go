package crossplanepack

import (
	"sync"
	"time"
)

// immutableSourceTTL is the cache lifetime for data addressed by an
// immutable ref (a specific tag/commit, as opposed to "latest").
const immutableSourceTTL = 30 * 24 * time.Hour

// ttlCache is a bounded, thread-safe TTL cache for successful remote
// fetches, keyed by an arbitrary comparable key.
//
// Unlike the Python original, entries aren't deep-copied on read: callers
// must treat returned values as read-only, since a cached value's slices are
// shared with previous and future callers.
type ttlCache struct {
	mu         sync.Mutex
	ttl        time.Duration
	maxEntries int
	entries    map[any]cacheEntry
	order      []any // oldest first, for max-entries eviction
}

type cacheEntry struct {
	expiresAt time.Time
	value     any
}

func newTTLCache(ttl time.Duration, maxEntries int) *ttlCache {
	return &ttlCache{
		ttl:        ttl,
		maxEntries: maxEntries,
		entries:    make(map[any]cacheEntry),
	}
}

// getOrLoad returns a cached value for key, or calls load and caches the
// result. A ttl of zero bypasses the cache entirely; a negative ttl uses the
// cache's default.
func getOrLoad[T any](c *ttlCache, key any, ttl time.Duration, load func() (T, error)) (T, error) {
	if ttl < 0 {
		ttl = c.ttl
	}
	if ttl == 0 {
		return load()
	}

	now := time.Now()
	c.mu.Lock()
	if entry, ok := c.entries[key]; ok && entry.expiresAt.After(now) {
		c.mu.Unlock()
		return entry.value.(T), nil
	}
	c.mu.Unlock()

	value, err := load()
	if err != nil {
		var zero T
		return zero, err
	}

	c.mu.Lock()
	if _, exists := c.entries[key]; !exists {
		c.order = append(c.order, key)
	}
	c.entries[key] = cacheEntry{expiresAt: now.Add(ttl), value: value}
	for len(c.entries) > c.maxEntries {
		oldest := c.order[0]
		c.order = c.order[1:]
		delete(c.entries, oldest)
	}
	c.mu.Unlock()

	return value, nil
}
