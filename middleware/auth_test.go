package middleware

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Tokens that name a made-up key must neither make the server ask again and again, nor hold up others.
func TestUnknownKeysHoldNobodyUp(t *testing.T) {
	var asked atomic.Int32
	keys := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if asked.Add(1) > 1 {
			time.Sleep(300 * time.Millisecond)
		}
		w.Write([]byte(`{"keys":[{"kid":"real","crv":"P-256","x":"AQ","y":"AQ"}]}`))
	}))
	defer keys.Close()
	m := NewAuthMiddleware("x", keys.URL)
	if _, err := m.getSupabasePublicKey("real"); err != nil {
		t.Fatal(err)
	}
	m.lastTry = time.Time{}
	var wait sync.WaitGroup
	for range 20 {
		wait.Go(func() {
			if _, err := m.getSupabasePublicKey("made up"); err == nil {
				t.Error("a made-up key was accepted")
			}
		})
	}
	time.Sleep(50 * time.Millisecond)
	start := time.Now()
	if _, err := m.getSupabasePublicKey("real"); err != nil || time.Since(start) > 100*time.Millisecond {
		t.Errorf("the real key took %v, %v", time.Since(start), err)
	}
	wait.Wait()
	if asked.Load() != 2 {
		t.Errorf("asked %d times", asked.Load())
	}
}
