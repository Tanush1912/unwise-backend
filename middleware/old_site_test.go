package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestOldSiteMovedOnlyStopsTheOldSite(t *testing.T) {
	handler := OldSiteMoved(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusTeapot) }))
	for origin, want := range map[string]int{oldSite: http.StatusGone, "https://" + newAddress: http.StatusTeapot, "": http.StatusTeapot} {
		r := httptest.NewRequest(http.MethodGet, "/api/groups", nil)
		r.Header.Set("Origin", origin)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != want {
			t.Errorf("origin %q: status %d, want %d", origin, w.Code, want)
		}
	}
}
