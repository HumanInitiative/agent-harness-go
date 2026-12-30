package httpapi

import (
	"errors"
	"math"
	"net/http"
	"strconv"
	"sync"
	"time"

	"golang.org/x/time/rate"

	"github.com/HumanInitiative/agent-harness-go/internal/platform/caller"
)

const maxTrackedIPs = 10_000

// RateLimiter applies a token-bucket limit per API key, so one client
// cannot exhaust the model budget or capacity that other clients share.
//
// Limits are counted in this process's memory: with N instances the
// effective limit is N times the configured one. That is acceptable for a
// single standalone instance; a scaled-out deployment should enforce limits
// in a shared store (e.g. Redis) or at the gateway in front of it.
type RateLimiter struct {
	every time.Duration
	burst int

	mu       sync.Mutex
	limiters map[string]*rate.Limiter // bounded by the number of API keys
}

// NewRateLimiter allows perMinute requests per minute per API key on
// average, with short bursts of up to burst requests.
func NewRateLimiter(perMinute, burst int) (*RateLimiter, error) {
	if perMinute < 1 || burst < 1 {
		return nil, errors.New("httpapi: rate limit and burst must both be >= 1")
	}
	return &RateLimiter{
		every:    time.Minute / time.Duration(perMinute),
		burst:    burst,
		limiters: make(map[string]*rate.Limiter),
	}, nil
}

// Middleware rejects over-limit requests with 429 and a Retry-After header.
// It must run after APIKeyAuth, which identifies the caller.
func (l *RateLimiter) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reservation := l.limiterFor(apiKeyIDFrom(r.Context())).Reserve()
		if delay := reservation.Delay(); delay > 0 {
			// Give the token back: this request is rejected, not queued.
			reservation.Cancel()
			w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(delay.Seconds()))))
			writeError(w, r, http.StatusTooManyRequests, codeRateLimited, "rate limit exceeded, retry later")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (l *RateLimiter) limiterFor(key string) *rate.Limiter {
	l.mu.Lock()
	defer l.mu.Unlock()
	lim, ok := l.limiters[key]
	if !ok {
		lim = rate.NewLimiter(rate.Every(l.every), l.burst)
		l.limiters[key] = lim
	}
	return lim
}

type ipBucket struct {
	limiter  *rate.Limiter
	lastSeen time.Time
}

// IPRateLimiter applies a bounded per-IP token-bucket limit for public routes
// and failed authentication attempts.
type IPRateLimiter struct {
	every time.Duration
	burst int
	maxIP int
	now   func() time.Time

	mu      sync.Mutex
	buckets map[string]*ipBucket
}

// NewIPRateLimiter builds a bounded per-IP rate limiter (at most 10,000 IPs).
func NewIPRateLimiter(perMinute, burst int) (*IPRateLimiter, error) {
	if perMinute < 1 || burst < 1 {
		return nil, errors.New("httpapi: IP rate limit and burst must both be >= 1")
	}
	return &IPRateLimiter{
		every:   time.Minute / time.Duration(perMinute),
		burst:   burst,
		maxIP:   maxTrackedIPs,
		now:     time.Now,
		buckets: make(map[string]*ipBucket),
	}, nil
}

// Allow reports whether ip may proceed, or returns the delay before retrying.
func (l *IPRateLimiter) Allow(ip string) (bool, time.Duration) {
	now := l.now()
	l.mu.Lock()
	b, ok := l.buckets[ip]
	if !ok {
		if len(l.buckets) >= l.maxIP {
			var oldestKey string
			var oldestTime time.Time
			for k, entry := range l.buckets {
				if oldestKey == "" || entry.lastSeen.Before(oldestTime) {
					oldestKey, oldestTime = k, entry.lastSeen
				}
			}
			if oldestKey != "" {
				delete(l.buckets, oldestKey)
			}
		}
		b = &ipBucket{limiter: rate.NewLimiter(rate.Every(l.every), l.burst)}
		l.buckets[ip] = b
	}
	b.lastSeen = now
	lim := b.limiter
	l.mu.Unlock()

	res := lim.ReserveN(now, 1)
	if delay := res.DelayFrom(now); delay > 0 {
		res.CancelAt(now)
		return false, delay
	}
	return true, 0
}

// Middleware rejects over-limit requests from one client IP with 429.
func (l *IPRateLimiter) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip := caller.ClientIP(r.Context())
		if ip == "" {
			ip = remoteHost(r.RemoteAddr)
		}
		if ok, delay := l.Allow(ip); !ok {
			w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(delay.Seconds()))))
			writeError(w, r, http.StatusTooManyRequests, codeRateLimited, "rate limit exceeded, retry later")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// ConcurrencyLimiter caps simultaneous expensive operations per key.
type ConcurrencyLimiter struct {
	maxPerKey int
	mu        sync.Mutex
	active    map[string]int
}

// NewConcurrencyLimiter builds a limiter allowing at most maxPerKey active calls.
func NewConcurrencyLimiter(maxPerKey int) *ConcurrencyLimiter {
	if maxPerKey < 1 {
		maxPerKey = 1
	}
	return &ConcurrencyLimiter{maxPerKey: maxPerKey, active: make(map[string]int)}
}

// TryAcquire reserves one slot for key, returning a release function on success.
func (c *ConcurrencyLimiter) TryAcquire(key string) (func(), bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.active[key] >= c.maxPerKey {
		return nil, false
	}
	c.active[key]++
	var once sync.Once
	return func() {
		once.Do(func() {
			c.mu.Lock()
			c.active[key]--
			if c.active[key] <= 0 {
				delete(c.active, key)
			}
			c.mu.Unlock()
		})
	}, true
}
