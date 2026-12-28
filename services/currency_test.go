package services

import (
	"context"
	"strings"
	"testing"

	"unwise-backend/models"
)

type euroGroupRepo struct{ mockGroupRepo }

func (euroGroupRepo) GetByID(ctx context.Context, id string) (*models.Group, error) {
	return &models.Group{ID: id, DefaultCurrency: "EUR"}, nil
}

func TestSplitwisePreviewKeepsCurrenciesApart(t *testing.T) {
	csv := "Date,Description,Category,Cost,Currency,Ana,Ben\n" +
		"2026-01-01,Lunch,Food,20,THB,10,-10\n" +
		"2026-01-02,Taxi,Travel,5,,2.5,-2.5\n"
	preview, err := (&importService{expenseRepo: &mockExpenseRepo{}, groupRepo: &euroGroupRepo{}}).PreviewSplitwiseCSV(context.Background(), "g", "u", strings.NewReader(csv))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]float64{}
	for _, total := range preview.Totals {
		got[total.Currency] = total.Amount
	}
	if len(got) != 2 || got["THB"] != 20 || got["EUR"] != 5 {
		t.Errorf("totals = %v, want THB 20 and EUR 5 (the group default)", got)
	}
}

func TestFormatMoney(t *testing.T) {
	for _, tt := range []struct {
		amount   float64
		currency string
		want     string
	}{{5, "EUR", "€5.00"}, {50000, "VND", "₫50,000"}, {1234567.5, "INR", "₹12,34,567.50"}, {1234567.5, "USD", "$1,234,567.50"}, {999, "INR", "₹999.00"}, {333.33, "JPY", "¥333.33"}, {7.5, "CHF", "CHF 7.50"}} {
		if got := formatMoney(tt.amount, tt.currency); got != tt.want {
			t.Errorf("formatMoney(%v, %s) = %q, want %q", tt.amount, tt.currency, got, tt.want)
		}
	}
}
