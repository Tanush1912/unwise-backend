package services

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"unwise-backend/models"
)

func TestAssignItemsFromSpeechIgnoresGuessesAndSilence(t *testing.T) {
	var replies []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if len(replies) == 0 {
			t.Error("unexpected extra call to the model")
			return
		}
		text, _ := json.Marshal(replies[0])
		replies = replies[1:]
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"candidates":[{"content":{"parts":[{"text":`+string(text)+`}]}}]}`)
	}))
	defer server.Close()
	receipts := NewReceiptService(fakeGemini(t, server.URL))
	assign := func() map[int][]string {
		items := []models.ReceiptItemData{{Name: "Dosa"}, {Name: "Coffee"}}
		people := []models.UserInfo{{ID: "asha", Name: "Asha"}, {ID: "ben", Name: "Ben"}}
		got, err := receipts.AssignItemsFromSpeech(context.Background(), []byte("audio"), "audio/webm", items, people, "asha")
		if err != nil {
			t.Fatal(err)
		}
		return got
	}

	// Numbers outside the lists, repeats, and an item with no supporting words.
	replies = []string{`{"transcript":"Ben had the dosa"}`,
		`{"assignments":[{"item":0,"words":"Ben had the dosa","people":[1,1,9,-1]},{"item":7,"words":"x","people":[0]},{"item":1,"words":"","people":[0]}]}`}
	if got := assign(); !reflect.DeepEqual(got, map[int][]string{0: {"ben"}}) {
		t.Errorf("got %v, want only the dosa for Ben", got)
	}

	replies = []string{`{"transcript":""}`}
	if got := assign(); len(got) != 0 {
		t.Errorf("silence assigned %v", got)
	}
}
