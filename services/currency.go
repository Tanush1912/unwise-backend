package services

import (
	"fmt"
	"math"
	"strings"
)

// Keep in sync with the currencies table (migration 016).
var currencySymbols = map[string]string{
	"INR": "₹", "USD": "$", "EUR": "€", "GBP": "£", "JPY": "¥",
	"CAD": "C$", "AUD": "A$", "CNY": "¥", "THB": "฿", "SGD": "S$",
}

func formatMoney(amount float64, currency string) string {
	symbol, ok := currencySymbols[currency]
	if !ok {
		symbol = currency + " "
	}
	// Yen has no minor unit, but an uneven split can still leave a fraction.
	if currency == "JPY" && amount == math.Trunc(amount) {
		return fmt.Sprintf("%s%.0f", symbol, amount)
	}
	return fmt.Sprintf("%s%.2f", symbol, amount)
}

func normalizeCurrency(code string) string {
	return strings.ToUpper(strings.TrimSpace(code))
}
