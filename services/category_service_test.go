package services

import (
	"testing"

	"unwise-backend/models"
)

func TestKnownCategory(t *testing.T) {
	for _, tt := range []struct{ name, chosen, want string }{
		{"December Rent", "", "home"},
		{"Uber to airport", "", "travel"},
		{"Team dinner", "", "food"},
		{"Dinner", "fun", "fun"},
		{"Current", "", ""},
		{"Business cards", "", ""},
		{"Barbour jacket", "", ""},
	} {
		if got := knownCategory(models.UncategorisedBill{Description: tt.name, Chosen: tt.chosen}); got != tt.want {
			t.Errorf("%q: got %q, want %q", tt.name, got, tt.want)
		}
	}
}
