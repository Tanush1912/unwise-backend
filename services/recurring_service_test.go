package services

import (
	"testing"
	"time"
)

func TestRepeatedDatesKeepTheirDay(t *testing.T) {
	for _, test := range []struct {
		start, every string
		want         []string
	}{
		{"2027-01-31", "month", []string{"2027-02-28", "2027-03-31", "2027-04-30"}},
		{"2027-12-01", "month", []string{"2028-01-01", "2028-02-01"}},
		{"2028-02-29", "year", []string{"2029-02-28", "2030-02-28", "2031-02-28", "2032-02-29"}},
		{"2026-12-28", "week", []string{"2027-01-04", "2027-01-11"}},
	} {
		start, _ := time.Parse(time.DateOnly, test.start)
		date := start
		for _, want := range test.want {
			if date = nextAfter(start, test.every, date); date.Format(time.DateOnly) != want {
				t.Errorf("%s every %s: got %s, want %s", test.start, test.every, date.Format(time.DateOnly), want)
			}
		}
	}
	now := time.Date(2026, 12, 31, 20, 0, 0, 0, time.UTC)
	if date, err := today(now, "Asia/Kolkata"); err != nil || date.Format(time.DateOnly) != "2027-01-01" {
		t.Errorf("in India it is already the new year, got %v, %v", date, err)
	}
}
