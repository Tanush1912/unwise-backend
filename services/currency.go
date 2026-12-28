package services

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strings"

	apperrors "unwise-backend/errors"
	"unwise-backend/models"
	"unwise-backend/repository"
)

// Keep in sync with the currencies table (migrations 016, 017 and 037).
// Those with three decimals, such as the Kuwaiti dinar, are missing on purpose: amounts have two.
var currencySymbols = map[string]string{
	"INR": "₹", "USD": "$", "EUR": "€", "GBP": "£", "JPY": "¥",
	"CAD": "C$", "AUD": "A$", "CNY": "¥", "THB": "฿", "SGD": "S$",
	"VND": "₫", "IDR": "Rp", "MYR": "RM", "PHP": "₱", "KHR": "៛",
	"LAK": "₭", "MMK": "K", "KRW": "₩", "HKD": "HK$", "TWD": "NT$",
	"NZD": "NZ$", "AED": "AED ", "CHF": "CHF ", "LKR": "Rs ", "NPR": "NRs ",
	"AFN": "AFN ", "ALL": "ALL ", "DZD": "DZD ", "AOA": "AOA ", "ARS": "ARS ",
	"AMD": "֏", "AWG": "AWG ", "AZN": "₼", "BSD": "BSD ", "BDT": "৳",
	"BBD": "BBD ", "BYN": "BYN ", "BZD": "BZD ", "BMD": "BMD ", "BTN": "BTN ",
	"BOB": "BOB ", "BAM": "BAM ", "BWP": "BWP ", "BRL": "R$", "BND": "BND ",
	"BIF": "BIF ", "CVE": "CVE ", "XCG": "XCG ", "KYD": "KYD ", "XAF": "XAF ",
	"XPF": "XPF ", "CLP": "CLP ", "COP": "COP ", "KMF": "KMF ", "CDF": "CDF ",
	"CRC": "₡", "CUP": "CUP ", "CZK": "Kč", "DKK": "DKK ", "DJF": "DJF ",
	"DOP": "DOP ", "XCD": "XCD ", "EGP": "EGP ", "ERN": "ERN ", "ETB": "ETB ",
	"FKP": "FKP ", "FJD": "FJD ", "GMD": "GMD ", "GEL": "₾", "GHS": "GH₵",
	"GIP": "GIP ", "GTQ": "GTQ ", "GNF": "GNF ", "GYD": "GYD ", "HTG": "HTG ",
	"HNL": "HNL ", "HUF": "Ft", "ISK": "ISK ", "IRR": "IRR ", "IQD": "IQD ",
	"ILS": "₪", "JMD": "JMD ", "KZT": "₸", "KES": "KES ", "KGS": "KGS ",
	"LBP": "LBP ", "LSL": "LSL ", "LRD": "LRD ", "MOP": "MOP ", "MKD": "MKD ",
	"MGA": "MGA ", "MWK": "MWK ", "MVR": "MVR ", "MRU": "MRU ", "MUR": "MUR ",
	"MXN": "MX$", "MDL": "MDL ", "MNT": "₮", "MAD": "MAD ", "MZN": "MZN ",
	"NAD": "NAD ", "NIO": "NIO ", "NGN": "₦", "NOK": "NOK ", "PKR": "PKR ",
	"PAB": "PAB ", "PGK": "PGK ", "PYG": "₲", "PEN": "PEN ", "PLN": "zł",
	"QAR": "QAR ", "RON": "RON ", "RUB": "₽", "RWF": "RWF ", "WST": "WST ",
	"STN": "STN ", "SAR": "SAR ", "RSD": "RSD ", "SCR": "SCR ", "SLE": "SLE ",
	"SBD": "SBD ", "SOS": "SOS ", "ZAR": "R", "SSP": "SSP ", "SHP": "SHP ",
	"SDG": "SDG ", "SRD": "SRD ", "SZL": "SZL ", "SEK": "SEK ", "SYP": "SYP ",
	"TJS": "TJS ", "TZS": "TZS ", "TOP": "TOP ", "TTD": "TTD ", "TRY": "₺",
	"TMT": "TMT ", "UGX": "UGX ", "UAH": "₴", "UYU": "UYU ", "UZS": "UZS ",
	"VUV": "VUV ", "VES": "VES ", "XOF": "XOF ", "YER": "YER ", "ZMW": "ZMW ",
	"ZWG": "ZWG ",
}

// Prices in these currencies are quoted in whole units.
var wholeUnitCurrencies = map[string]bool{
	"JPY": true, "KRW": true, "VND": true, "IDR": true, "KHR": true, "LAK": true, "MMK": true,
	"AFN": true, "ALL": true, "BIF": true, "XAF": true, "XPF": true, "CLP": true, "COP": true,
	"KMF": true, "DJF": true, "GNF": true, "HUF": true, "ISK": true, "IRR": true, "IQD": true,
	"LBP": true, "MGA": true, "PKR": true, "PYG": true, "RWF": true, "SOS": true, "SYP": true,
	"UGX": true, "VUV": true, "XOF": true, "YER": true,
}

// noSmallerUnit are those that have nothing smaller at all. A card can still be charged 100.50 forint.
// Keep in sync with lib/currency.ts of the site.
var noSmallerUnit = map[string]bool{
	"BIF": true, "CLP": true, "DJF": true, "GNF": true, "ISK": true, "JPY": true, "KMF": true, "KRW": true,
	"PYG": true, "RWF": true, "UGX": true, "VND": true, "VUV": true, "XAF": true, "XOF": true, "XPF": true,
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

// hasFraction reports an amount that nobody can pay, like 100.50 yen.
func hasFraction(amount float64, currency string) bool {
	return noSmallerUnit[currency] && math.Abs(amount-math.Round(amount)) > 0.001
}

func fractionError(currency string) error {
	return apperrors.InvalidRequest(currency + " has no smaller unit. Use whole amounts.")
}

// checkWholeUnits refuses new amounts with a fraction where there is none. Bills from before this
// was checked can still get another name or date.
func checkWholeUnits(expense *models.Expense, splits []models.ExpenseSplit, existing *models.Expense) error {
	if !noSmallerUnit[expense.Currency] {
		return nil
	}
	is := versionOf(expense, splits)
	if existing != nil {
		if was := versionOf(existing, existing.Splits); was.Amount == is.Amount && was.Currency == is.Currency && sameShares(was.Payers, is.Payers) && sameShares(was.Splits, is.Splits) {
			return nil
		}
	}
	if hasFraction(expense.TotalAmount, expense.Currency) {
		return fractionError(expense.Currency)
	}
	for _, share := range slices.Concat(is.Payers, is.Splits) {
		if hasFraction(share.Amount, expense.Currency) {
			return fractionError(expense.Currency)
		}
	}
	return nil
}

func sameShares(a, b []models.VersionShare) bool {
	return slices.EqualFunc(a, b, func(a, b models.VersionShare) bool { return a.UserID == b.UserID && a.Amount == b.Amount })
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
