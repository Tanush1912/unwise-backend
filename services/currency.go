package services

import (
	"context"
	"fmt"
	"math"
	"strings"

	apperrors "unwise-backend/errors"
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
