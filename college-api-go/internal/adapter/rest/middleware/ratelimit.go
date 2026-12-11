package middleware

import (
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

// RateLimit allows Capacity requests per Period with continuous ("greedy") refill,
// matching bucket4j's refillGreedy.
type RateLimit struct {
	Capacity int
	Period   time.Duration
}

// DefaultPolicies are the hard-coded limits of the Java RateLimitFilter, keyed
// by exact request path (any HTTP method).
var DefaultPolicies = map[string]RateLimit{
	"/api/auth/login":           {Capacity: 5, Period: time.Minute},
	"/api/auth/set-password":    {Capacity: 10, Period: time.Minute},
	"/api/auth/forgot-password": {Capacity: 3, Period: time.Hour},
}

const rateLimitBody = `{"status":429,"detail":"Too many requests. Please try again later."}`

type bucket struct {
	limiter  *rate.Limiter
	lastSeen time.Time
	idleTTL  time.Duration
}

// RateLimiter is an in-memory per-(path, client IP) limiter. Unlike the Java
// version, idle buckets are evicted so memory stays bounded.
type RateLimiter struct {
	policies  map[string]RateLimit
	now       func() time.Time
	mu        sync.Mutex
	buckets   map[string]*bucket
	lastSweep time.Time
}

// NewRateLimiter builds a limiter for the given policies.
func NewRateLimiter(policies map[string]RateLimit, now func() time.Time) *RateLimiter {
	if now == nil {
		now = time.Now
	}
	return &RateLimiter{policies: policies, now: now, buckets: map[string]*bucket{}, lastSweep: now()}
}

// Allow consumes a token for the request, reporting whether it may proceed.
func (l *RateLimiter) Allow(r *http.Request) bool {
	policy, ok := l.policies[r.URL.Path]
	if !ok {
		return true
	}
	key := r.URL.Path + ":" + ClientIP(r)
	now := l.now()

	l.mu.Lock()
	defer l.mu.Unlock()
	l.sweep(now)
	b, ok := l.buckets[key]
	if !ok {
		every := policy.Period / time.Duration(policy.Capacity)
		b = &bucket{limiter: rate.NewLimiter(rate.Every(every), policy.Capacity), idleTTL: policy.Period}
		l.buckets[key] = b
	}
	b.lastSeen = now
	return b.limiter.AllowN(now, 1)
}

// A bucket idle for a whole period has fully refilled, so dropping it is
// indistinguishable from keeping it.
func (l *RateLimiter) sweep(now time.Time) {
	if now.Sub(l.lastSweep) < time.Minute {
		return
	}
	l.lastSweep = now
	for k, b := range l.buckets {
		if now.Sub(b.lastSeen) >= b.idleTTL {
			delete(l.buckets, k)
		}
	}
}

// Middleware answers 429 with the legacy JSON body and Retry-After: 60.
func (l *RateLimiter) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !l.Allow(r) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Retry-After", "60")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(rateLimitBody))
			return
		}
		next.ServeHTTP(w, r)
	})
}

// ClientIP returns the first X-Forwarded-For entry, else the peer address.
// NOTE: X-Forwarded-For is client-controlled; this mirrors the Java behavior
// and is listed as a post-cutover fix in PLAN.md.
func ClientIP(r *http.Request) string {
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		first, _, _ := strings.Cut(xff, ",")
		if first = strings.TrimSpace(first); first != "" {
			return first
		}
	}
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return host
	}
	return r.RemoteAddr
}
