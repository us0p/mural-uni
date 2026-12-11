package middleware

import "net/http"

// EdgeOwnedHeaders are set by this service on every response; copies coming
// from the legacy upstream must be dropped so browsers never see duplicates
// (a doubled Access-Control-Allow-Origin breaks CORS).
var EdgeOwnedHeaders = []string{
	"Access-Control-Allow-Origin",
	"Access-Control-Allow-Credentials",
	"Access-Control-Allow-Methods",
	"Access-Control-Allow-Headers",
	"Access-Control-Max-Age",
	"Access-Control-Expose-Headers",
	"Vary",
	"X-Content-Type-Options",
	"X-Frame-Options",
	"X-Xss-Protection",
	"Referrer-Policy",
	"Strict-Transport-Security",
	"Cache-Control",
	"Pragma",
	"Expires",
}

// SecurityHeaders sets the headers Spring Security added by default plus the
// ones configured in SecurityConfig. Handlers may override Cache-Control.
func SecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("X-XSS-Protection", "0")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		h.Set("Cache-Control", "no-cache, no-store, max-age=0, must-revalidate")
		h.Set("Pragma", "no-cache")
		h.Set("Expires", "0")
		if r.TLS != nil {
			h.Set("Strict-Transport-Security", "max-age=31536000 ; includeSubDomains")
		}
		next.ServeHTTP(w, r)
	})
}
