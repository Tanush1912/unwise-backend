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

func TestSplitwisePreviewRequiresGroupCurrency(t *testing.T) {
	s := &importService{groupRepo: &euroGroupRepo{}}
	header := "Date,Description,Category,Cost,Currency,Ana,Ben\n"

	if _, err := s.PreviewSplitwiseCSV(context.Background(), "g", "u", strings.NewReader(header+"2026-01-01,Lunch,Food,20,eur,10,-10\n")); err != nil {
		t.Errorf("matching currency rejected: %v", err)
	}
	if _, err := s.PreviewSplitwiseCSV(context.Background(), "g", "u", strings.NewReader(header+"2026-01-01,Lunch,Food,20,INR,10,-10\n")); err == nil {
		t.Error("INR file accepted into a EUR group")
	}
}

func TestFormatMoney(t *testing.T) {
	for _, tt := range []struct {
		amount   float64
		currency string
		want     string
	}{{5, "EUR", "€5.00"}, {1200, "JPY", "¥1200"}, {333.33, "JPY", "¥333.33"}, {7.5, "CHF", "CHF 7.50"}} {
		if got := formatMoney(tt.amount, tt.currency); got != tt.want {
			t.Errorf("formatMoney(%v, %s) = %q, want %q", tt.amount, tt.currency, got, tt.want)
		}
	}
}
