package utils

import (
	"regexp"
	"strings"
)

var nonDigitRegex = regexp.MustCompile(`[^0-9]`)

// NormalizePhone normalizes a phone number to WhatsApp Evolution API standard (e.g. 5492604845789).
func NormalizePhone(phone string) string {
	clean := nonDigitRegex.ReplaceAllString(phone, "")

	if strings.HasPrefix(clean, "0") {
		clean = clean[1:]
	}

	if len(clean) == 10 {
		return "549" + clean
	}

	if len(clean) == 12 && strings.HasPrefix(clean, "54") {
		return "549" + clean[2:]
	}

	return clean
}

// PhoneLast10Digits returns up to the last 10 numeric digits of a phone number for tolerant suffix lookups.
func PhoneLast10Digits(phone string) string {
	clean := nonDigitRegex.ReplaceAllString(phone, "")
	if len(clean) > 10 {
		return clean[len(clean)-10:]
	}
	return clean
}

