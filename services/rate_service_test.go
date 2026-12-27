package services

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"unwise-backend/models"
)

func TestSimplifyNetsEachPairAndKeepsExactParts(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		io.WriteString(w, `{"result":"success","time_next_update_unix":1,"rates":{"USD":1,"THB":40,"SGD":1.25}}`)
	}))
	defer server.Close()

	ben, asha, zoe := models.UserInfo{ID: "ben"}, models.UserInfo{ID: "asha"}, models.UserInfo{ID: "zoe"}
	debts := []models.DebtEdge{
		{FromUser: ben, ToUser: asha, Amount: 400, Currency: "THB"},   // $10
		{FromUser: asha, ToUser: ben, Amount: 31.25, Currency: "SGD"}, // $25 the other way
		{FromUser: zoe, ToUser: ben, Amount: 7.77, Currency: "USD"},
	}
	rates := &RateService{url: server.URL}
	for range 2 {
		got, err := rates.Simplify(context.Background(), debts, "USD")
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 2 || got[0].FromUser != asha || got[0].ToUser != ben || got[0].Amount != 15 || got[1].Amount != 7.77 {
			t.Fatalf("got %+v, want Asha owes Ben 15 and Zoe owes Ben 7.77", got)
		}
		if p := got[0].Parts; len(p) != 2 || p[0].Amount != 400 || p[0].FromUserID != "ben" || p[1].Amount != 31.25 {
			t.Fatalf("exact parts changed: %+v", p)
		}
	}
	if calls != 1 {
		t.Errorf("fetched rates %d times, want 1", calls)
	}
}
