package services

import (
	"context"
	"fmt"
	"math"
	"strings"

	apperrors "unwise-backend/errors"
	"unwise-backend/repository"
)

// Keep in sync with the currencies table (migrations 016 and 017).
var currencySymbols = map[string]string{
	"INR": "₹", "USD": "$", "EUR": "€", "GBP": "£", "JPY": "¥",
	"CAD": "C$", "AUD": "A$", "CNY": "¥", "THB": "฿", "SGD": "S$",
	"VND": "₫", "IDR": "Rp", "MYR": "RM", "PHP": "₱", "KHR": "៛",
	"LAK": "₭", "MMK": "K", "KRW": "₩", "HKD": "HK$", "TWD": "NT$",
	"NZD": "NZ$", "AED": "AED ", "CHF": "CHF ", "LKR": "Rs ", "NPR": "NRs ",
}

// Prices in these currencies are quoted in whole units.
var wholeUnitCurrencies = map[string]bool{
	"JPY": true, "KRW": true, "VND": true, "IDR": true, "KHR": true, "LAK": true, "MMK": true,
}

func formatMoney(amount float64, currency string) string {
	symbol, ok := currencySymbols[currency]
	if !ok {
		symbol = currency + " "
	}
	whole, fraction, _ := strings.Cut(fmt.Sprintf("%.2f", amount), ".")
	// Rupees group the last three digits, then pairs: 12,34,567.
	size := 3
	for i := len(whole) - size; i > 0; i -= size {
		whole = whole[:i] + "," + whole[i:]
		if currency == "INR" {
			size = 2
		}
	}
	// An uneven split can still leave a fraction, which has to stay visible.
	if wholeUnitCurrencies[currency] && amount == math.Trunc(amount) {
		return symbol + whole
	}
	return symbol + whole + "." + fraction
}

func normalizeCurrency(code string) string {
	return strings.ToUpper(strings.TrimSpace(code))
}

// resolveCurrency validates a requested currency, or falls back to the group's default.
func resolveCurrency(ctx context.Context, groups repository.GroupRepository, groupID, requested string) (string, error) {
	currency := normalizeCurrency(requested)
	if currency == "" {
		group, err := groups.GetByID(ctx, groupID)
		if err != nil {
			return "", apperrors.DatabaseError("getting group for currency", err)
		}
		return group.DefaultCurrency, nil
	}
	if _, ok := currencySymbols[currency]; !ok {
		return "", apperrors.InvalidRequest("Unsupported currency.")
	}
	return currency, nil
}
