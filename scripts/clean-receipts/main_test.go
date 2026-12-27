package main

import (
	"testing"
	"time"
)

func TestUnusedKeepsEverythingThatMayStillBeNeeded(t *testing.T) {
	now := time.Now()
	at := func(days int, minutes int) time.Time {
		return now.AddDate(0, 0, -days).Add(time.Duration(minutes) * time.Minute)
	}
	used := "https://x.supabase.co/storage/v1/object/public/receipts/used"
	photos := []photo{
		{Name: "used", CreatedAt: at(90, 0)}, {Name: "still-editing", CreatedAt: at(1, 0)},
		{Name: "lost-by-a-bill", CreatedAt: at(60, 0)}, {Name: "leftover", CreatedAt: at(30, 0)},
	}
	bills := []bill{
		{SplitMethod: "ITEMIZED", Photo: &used, CreatedAt: at(30, 5)},
		{SplitMethod: "ITEMIZED", CreatedAt: at(60, 2)},
		{SplitMethod: "EQUAL", CreatedAt: at(30, 2)},
	}
	got := unused(photos, bills, now)
	if len(got) != 1 || got[0].Name != "leftover" {
		t.Errorf("unused = %v, want only the leftover", got)
	}
}
