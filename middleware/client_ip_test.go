package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestClientIPIgnoresMadeUpAddresses(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.Header.Add("X-Forwarded-For", "1.1.1.1, 2.2.2.2")
	r.Header.Add("X-Forwarded-For", "203.0.113.7")
	r.Header.Set("X-Real-IP", "3.3.3.3")
	ClientIP(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		if r.RemoteAddr != "203.0.113.7" {
			t.Errorf("got %s", r.RemoteAddr)
		}
	})).ServeHTTP(httptest.NewRecorder(), r)
}
