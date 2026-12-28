package middleware

import (
	"net/http"
	"time"

	"github.com/go-chi/httprate"
)

// LimitByUser does not count addresses: everyone at a table shares one.
func LimitByUser(perMinute int) func(http.Handler) http.Handler {
	return httprate.Limit(perMinute, time.Minute, httprate.WithKeyFuncs(func(r *http.Request) (string, error) {
		userID, _ := GetUserID(r.Context())
		return userID, nil
	}))
}
