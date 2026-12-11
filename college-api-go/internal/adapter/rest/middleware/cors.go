// Package middleware holds the cross-cutting HTTP concerns the service applies
// to every request, including those proxied to the legacy API: security
// headers, CORS, rate limiting, authentication and authorization.
package middleware

import (
	"net/http"
	"slices"
	"strings"
)

var (
	corsMethods = []string{"GET", "POST", "PUT", "DELETE", "PATCH", "OPTIONS"}
	corsHeaders = []string{"authorization", "content-type"}
)

const corsMaxAge = "3600"

// CORS reproduces Spring's DefaultCorsProcessor with the legacy configuration:
// exact allowed origins, credentials, the fixed method list, the Authorization
// and Content-Type headers, and a one-hour preflight cache. Cross-origin
// requests from origins not on the list get 403, as in Spring.
func CORS(allowedOrigins []string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			origin := r.Header.Get("Origin")
			if origin == "" || isSameOrigin(r, origin) {
				next.ServeHTTP(w, r)
				return
			}

			h := w.Header()
			h.Add("Vary", "Origin")
			h.Add("Vary", "Access-Control-Request-Method")
			h.Add("Vary", "Access-Control-Request-Headers")

			preflight := r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != ""
			if !slices.Contains(allowedOrigins, origin) {
				rejectCORS(w)
				return
			}
			if preflight {
				if !slices.Contains(corsMethods, r.Header.Get("Access-Control-Request-Method")) {
					rejectCORS(w)
					return
				}
				requested, ok := allowedRequestHeaders(r.Header.Values("Access-Control-Request-Headers"))
				if !ok {
					rejectCORS(w)
					return
				}
				h.Set("Access-Control-Allow-Origin", origin)
				h.Set("Access-Control-Allow-Methods", strings.Join(corsMethods, ","))
				if requested != "" {
					h.Set("Access-Control-Allow-Headers", requested)
				}
				h.Set("Access-Control-Allow-Credentials", "true")
				h.Set("Access-Control-Max-Age", corsMaxAge)
				w.WriteHeader(http.StatusOK)
				return
			}

			h.Set("Access-Control-Allow-Origin", origin)
			h.Set("Access-Control-Allow-Credentials", "true")
			next.ServeHTTP(w, r)
		})
	}
}

func rejectCORS(w http.ResponseWriter) {
	w.WriteHeader(http.StatusForbidden)
	_, _ = w.Write([]byte("Invalid CORS request"))
}

func allowedRequestHeaders(values []string) (string, bool) {
	var out []string
	for _, v := range values {
		for _, name := range strings.Split(v, ",") {
			name = strings.TrimSpace(name)
			if name == "" {
				continue
			}
			if !slices.Contains(corsHeaders, strings.ToLower(name)) {
				return "", false
			}
			out = append(out, name)
		}
	}
	return strings.Join(out, ", "), true
}

func isSameOrigin(r *http.Request, origin string) bool {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return strings.EqualFold(origin, scheme+"://"+r.Host)
}
