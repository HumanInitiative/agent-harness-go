package websearch

import (
	"container/list"
	"sync"
	"time"
)

// Cache is a size-bounded, in-memory TTL cache. When full, the least
// recently used entry is evicted, so memory stays bounded no matter how
// many distinct queries or URLs are seen.
type Cache[V any] struct {
	ttl      time.Duration
	max      int
	maxBytes int64
	sizeOf   func(V) int64
	now      func() time.Time
	metrics  *Metrics
	name     string

	mu         sync.Mutex
	items      map[string]*list.Element
	order      *list.List // front = most recently used
	totalBytes int64
}

type cacheEntry[V any] struct {
	key     string
	value   V
	size    int64
	expires time.Time
}

// NewCache returns a cache holding up to max entries for ttl each. now may
// be nil (time.Now); metrics may be nil. name labels the cache's hit/miss
// counters.
func NewCache[V any](name string, ttl time.Duration, max int, now func() time.Time, metrics *Metrics) *Cache[V] {
	return NewBoundedCache[V](name, ttl, max, 0, nil, now, metrics)
}

// NewBoundedCache returns a cache bounded by both entry count and approximate
// total byte size (when maxBytes > 0 and sizeOf != nil). Single entries larger
// than maxBytes/4 are not cached so one giant document cannot thrash the cache.
func NewBoundedCache[V any](name string, ttl time.Duration, max int, maxBytes int64, sizeOf func(V) int64, now func() time.Time, metrics *Metrics) *Cache[V] {
	if now == nil {
		now = time.Now
	}
	if max < 1 {
		max = 1
	}
	return &Cache[V]{
		ttl: ttl, max: max, maxBytes: maxBytes, sizeOf: sizeOf, now: now, metrics: metrics, name: name,
		items: make(map[string]*list.Element), order: list.New(),
	}
}

// Get returns the cached value for key if present and not expired.
func (c *Cache[V]) Get(key string) (V, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	var zero V
	elem, ok := c.items[key]
	if !ok {
		c.metrics.Inc("cache." + c.name + ".miss")
		return zero, false
	}
	e := elem.Value.(*cacheEntry[V])
	if c.now().After(e.expires) {
		c.order.Remove(elem)
		delete(c.items, key)
		c.totalBytes -= e.size
		c.metrics.Inc("cache." + c.name + ".miss")
		return zero, false
	}
	c.order.MoveToFront(elem)
	c.metrics.Inc("cache." + c.name + ".hit")
	return e.value, true
}

// Set stores value under key, evicting the least recently used entries if the
// cache is full by count or byte budget.
func (c *Cache[V]) Set(key string, value V) {
	var sz int64
	if c.maxBytes > 0 && c.sizeOf != nil {
		sz = max(c.sizeOf(value), 0)
		if sz > c.maxBytes/4 {
			return
		}
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	expires := c.now().Add(c.ttl)
	if elem, ok := c.items[key]; ok {
		e := elem.Value.(*cacheEntry[V])
		c.totalBytes = c.totalBytes - e.size + sz
		e.value, e.size, e.expires = value, sz, expires
		c.order.MoveToFront(elem)
		c.evictOverflow()
		return
	}
	c.items[key] = c.order.PushFront(&cacheEntry[V]{key: key, value: value, size: sz, expires: expires})
	c.totalBytes += sz
	c.evictOverflow()
}

func (c *Cache[V]) evictOverflow() {
	for c.order.Len() > c.max || (c.maxBytes > 0 && c.totalBytes > c.maxBytes && c.order.Len() > 0) {
		oldest := c.order.Back()
		c.order.Remove(oldest)
		e := oldest.Value.(*cacheEntry[V])
		delete(c.items, e.key)
		c.totalBytes -= e.size
	}
}
