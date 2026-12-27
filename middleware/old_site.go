package middleware

import (
	"encoding/json"
	"net/http"
)

const (
	oldSite    = "https://better-splitwise-frontend.vercel.app"
	newAddress = "unwise.scaffold.workers.dev"
)

// OldSiteMoved closes the old website and tells its visitors where to go.
//
// workaround: Vercel locked us out, so the old website can be neither deleted nor redirected;
// remove when it is gone.
func OldSiteMoved(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Origin") != oldSite {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")

		// Its home screen hides error messages, so the notice has to look like a group and activity.
		if r.Method == http.MethodGet && r.URL.Path == "/api/dashboard" {
			const at = "2026-12-27T12:00:00Z"
			activity := func(id, title, text string) map[string]any {
				return map[string]any{"id": id, "type": "PAYMENT", "amount": 0, "description": title, "action_text": text, "created_at": at}
			}
			json.NewEncoder(w).Encode(map[string]any{
				"user":    map[string]any{"id": "moved", "name": "Unwise"},
				"metrics": map[string]any{"total_net_balance": 0, "total_you_owe": 0, "total_you_are_owed": 0},
				"groups":  []any{map[string]any{"id": "moved", "name": "Unwise has moved!", "my_balance_in_group": 0, "last_activity_at": at}},
				"recent_activity": []any{
					activity("address", "Unwise has moved", "Open "+newAddress),
					activity("safe", "Nothing is lost", "Sign in there as usual to see your balances"),
				},
			})
			return
		}
		w.WriteHeader(http.StatusGone)
		json.NewEncoder(w).Encode(map[string]string{"error": "Unwise has moved. Open https://" + newAddress, "code": "MOVED"})
	})
}
