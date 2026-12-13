package services

import (
	"sync"
	"time"
)

// Cache is a tiny TTL cache for proxied status payloads (30s for
// service cards, 5min for magpie). Safe for concurrent use.
type Cache[T any] struct {
	mu      sync.Mutex
	ttl     time.Duration
	entries map[string]cacheEntry[T]
	now     func() time.Time // test hook
}

type cacheEntry[T any] struct {
	value   T
	expires time.Time
}

func NewCache[T any](ttl time.Duration) *Cache[T] {
	return &Cache[T]{ttl: ttl, entries: map[string]cacheEntry[T]{}, now: time.Now}
}

// Get returns the cached value for key if still fresh.
func (c *Cache[T]) Get(key string) (T, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[key]
	if !ok || c.now().After(e.expires) {
		var zero T
		return zero, false
	}
	return e.value, true
}

// Set stores value under key for the cache TTL.
func (c *Cache[T]) Set(key string, value T) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries[key] = cacheEntry[T]{value: value, expires: c.now().Add(c.ttl)}
}

// SetWithTTL stores value under key for ttl instead of the cache TTL
// (e.g. a short negative-cache entry for a failed fetch).
func (c *Cache[T]) SetWithTTL(key string, value T, ttl time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries[key] = cacheEntry[T]{value: value, expires: c.now().Add(ttl)}
}

// Clear drops every entry (config changed).
func (c *Cache[T]) Clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries = map[string]cacheEntry[T]{}
}
