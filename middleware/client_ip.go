package middleware

import (
	"net/http"
	"strings"
)

// ClientIP puts the visitor's address in RemoteAddr, which the rate limits use. Cloud Run adds the
// real one at the end of X-Forwarded-For. Anything before it, and headers such as X-Real-IP, can
// be made up by the visitor.
func ClientIP(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		forwarded := strings.Join(r.Header.Values("X-Forwarded-For"), ",")
		if ip := strings.TrimSpace(forwarded[strings.LastIndex(forwarded, ",")+1:]); ip != "" {
			r.RemoteAddr = ip
		}
		next.ServeHTTP(w, r)
	})
}
