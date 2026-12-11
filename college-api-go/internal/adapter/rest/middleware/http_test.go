package middleware

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

var ok = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })

func TestCORS(t *testing.T) {
	h := CORS([]string{"http://localhost:3000"})(ok)

	t.Run("preflight allowed", func(t *testing.T) {
		req := httptest.NewRequest("OPTIONS", "/api/notices", http.NoBody)
		req.Header.Set("Origin", "http://localhost:3000")
		req.Header.Set("Access-Control-Request-Method", "PUT")
		req.Header.Set("Access-Control-Request-Headers", "content-type")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		hdr := rec.Header()
		if rec.Code != 200 ||
			hdr.Get("Access-Control-Allow-Origin") != "http://localhost:3000" ||
			hdr.Get("Access-Control-Allow-Credentials") != "true" ||
			hdr.Get("Access-Control-Allow-Methods") != "GET,POST,PUT,DELETE,PATCH,OPTIONS" ||
			hdr.Get("Access-Control-Allow-Headers") != "content-type" ||
			hdr.Get("Access-Control-Max-Age") != "3600" {
			t.Fatalf("unexpected preflight %d %v", rec.Code, hdr)
		}
	})

	reject := map[string]func(*http.Request){
		"unknown origin": func(r *http.Request) { r.Header.Set("Origin", "https://evil.example") },
		"method not allowed": func(r *http.Request) {
			r.Method = "OPTIONS"
			r.Header.Set("Origin", "http://localhost:3000")
			r.Header.Set("Access-Control-Request-Method", "TRACE")
		},
		"header not allowed": func(r *http.Request) {
			r.Method = "OPTIONS"
			r.Header.Set("Origin", "http://localhost:3000")
			r.Header.Set("Access-Control-Request-Method", "GET")
			r.Header.Set("Access-Control-Request-Headers", "x-custom")
		},
	}
	for name, prep := range reject {
		t.Run(name, func(t *testing.T) {
			req := httptest.NewRequest("GET", "/api/x", http.NoBody)
			prep(req)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusForbidden || rec.Header().Get("Access-Control-Allow-Origin") != "" {
				t.Fatalf("expected 403 without ACAO, got %d %v", rec.Code, rec.Header())
			}
		})
	}

	t.Run("actual request gets credentials headers", func(t *testing.T) {
		req := httptest.NewRequest("GET", "/api/x", http.NoBody)
		req.Header.Set("Origin", "http://localhost:3000")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Header().Get("Access-Control-Allow-Origin") != "http://localhost:3000" ||
			rec.Header().Get("Access-Control-Allow-Credentials") != "true" {
			t.Fatalf("missing CORS headers %v", rec.Header())
		}
	})

	t.Run("same-origin and no-origin requests pass untouched", func(t *testing.T) {
		for _, origin := range []string{"", "http://example.com"} {
			req := httptest.NewRequest("POST", "http://example.com/api/x", http.NoBody)
			if origin != "" {
				req.Header.Set("Origin", origin)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != 200 || rec.Header().Get("Access-Control-Allow-Origin") != "" {
				t.Fatalf("origin %q: %d %v", origin, rec.Code, rec.Header())
			}
		}
	})
}

func TestSecurityHeaders(t *testing.T) {
	rec := httptest.NewRecorder()
	SecurityHeaders(ok).ServeHTTP(rec, httptest.NewRequest("GET", "/", http.NoBody))
	for k, v := range map[string]string{
		"X-Content-Type-Options": "nosniff",
		"X-Frame-Options":        "DENY",
		"Referrer-Policy":        "strict-origin-when-cross-origin",
	} {
		if got := rec.Header().Get(k); got != v {
			t.Errorf("%s = %q, want %q", k, got, v)
		}
	}
	if rec.Header().Get("Strict-Transport-Security") != "" {
		t.Error("HSTS must only be sent over TLS")
	}

	req := httptest.NewRequest("GET", "/", http.NoBody)
	req.TLS = &tls.ConnectionState{}
	rec = httptest.NewRecorder()
	SecurityHeaders(ok).ServeHTTP(rec, req)
	if !strings.HasPrefix(rec.Header().Get("Strict-Transport-Security"), "max-age=31536000") {
		t.Error("HSTS missing on TLS request")
	}
}

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func TestRateLimiter(t *testing.T) {
	c := &clock{t: time.Unix(0, 0)}
	l := NewRateLimiter(DefaultPolicies, c.now)
	h := l.Middleware(ok)

	hit := func(path, ip string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", path, http.NoBody)
		req.Header.Set("X-Forwarded-For", ip+", 10.0.0.1")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	for i := range 5 {
		if rec := hit("/api/auth/login", "1.1.1.1"); rec.Code != 200 {
			t.Fatalf("request %d limited too early", i+1)
		}
	}
	rec := hit("/api/auth/login", "1.1.1.1")
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("6th request: %d", rec.Code)
	}
	if rec.Header().Get("Retry-After") != "60" || rec.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("headers %v", rec.Header())
	}
	if rec.Body.String() != `{"status":429,"detail":"Too many requests. Please try again later."}` {
		t.Fatalf("body %s", rec.Body)
	}

	if hit("/api/auth/login", "2.2.2.2").Code != 200 {
		t.Fatal("other IPs must have their own bucket")
	}
	if hit("/api/auth/set-password", "1.1.1.1").Code != 200 {
		t.Fatal("other paths must have their own bucket")
	}
	if hit("/api/notices", "1.1.1.1").Code != 200 {
		t.Fatal("unlisted paths are not limited")
	}

	c.t = c.t.Add(12 * time.Second) // greedy refill: one token every 60s/5
	if hit("/api/auth/login", "1.1.1.1").Code != 200 {
		t.Fatal("expected one refilled token")
	}
	if hit("/api/auth/login", "1.1.1.1").Code != http.StatusTooManyRequests {
		t.Fatal("expected only one refilled token")
	}

	for range 3 {
		hit("/api/auth/forgot-password", "3.3.3.3")
	}
	c.t = c.t.Add(5 * time.Minute)
	if hit("/api/auth/forgot-password", "3.3.3.3").Code != http.StatusTooManyRequests {
		t.Fatal("forgot-password refills over an hour, not a minute")
	}
}

func TestRateLimiterEvictsIdleBuckets(t *testing.T) {
	c := &clock{t: time.Unix(0, 0)}
	l := NewRateLimiter(DefaultPolicies, c.now)
	l.Allow(httptest.NewRequest("POST", "/api/auth/login", http.NoBody))
	c.t = c.t.Add(2 * time.Minute)
	l.Allow(httptest.NewRequest("POST", "/api/auth/set-password", http.NoBody))
	if _, ok := l.buckets["/api/auth/login:192.0.2.1"]; ok || len(l.buckets) != 1 {
		t.Fatalf("idle bucket not evicted: %v", l.buckets)
	}
}

func TestClientIP(t *testing.T) {
	req := httptest.NewRequest("GET", "/", http.NoBody)
	if got := ClientIP(req); got != "192.0.2.1" {
		t.Fatalf("remote addr: %s", got)
	}
	req.Header.Set("X-Forwarded-For", " 203.0.113.9 , 10.0.0.1")
	if got := ClientIP(req); got != "203.0.113.9" {
		t.Fatalf("xff: %s", got)
	}
}
