package jinius

import (
	"strings"
)

// TaxCodes are Jinius's VAT categories ("taxPercentage") with the rate each one charges, in
// hundredths of a percent. Only these exist on Jinius: Cyprus's 19, 9, 5 and 3 percent bands,
// zero ("None") and the exempt / special categories, which charge nothing and need a reason.
var TaxCodes = map[string]int64{
	"NineteenPercent":   1900,
	"NinePercent":       900,
	"FivePercent":       500,
	"ThreePercent":      300,
	"None":              0,
	"Exempted":          0,
	"ReverseCharge":     0,
	"ExportItem":        0,
	"EeaIntraCommunity": 0,
	"OutsideVatScope":   0,
}

// TaxCodeForRate maps a plain rate in percent ("19", "19.00", "9.5" is invalid) to its category.
// Zero maps to "None"; "" and false mean the rate has no Jinius category.
func TaxCodeForRate(percent string) (string, bool) {
	switch strings.TrimRight(strings.TrimRight(strings.TrimSpace(percent), "0"), ".") {
	case "19":
		return "NineteenPercent", true
	case "9":
		return "NinePercent", true
	case "5":
		return "FivePercent", true
	case "3":
		return "ThreePercent", true
	case "", "0":
		return "None", true
	}
	return "", false
}

// RateHundredths is the VAT rate of a category in hundredths of a percent (1900 = 19%).
func RateHundredths(code string) (int64, bool) {
	r, ok := TaxCodes[code]
	return r, ok
}

// NeedsExemptionReason says whether a category must be explained in vatExemptionReasons.
func NeedsExemptionReason(code string) bool {
	switch code {
	case "Exempted", "ReverseCharge", "ExportItem", "EeaIntraCommunity", "OutsideVatScope":
		return true
	}
	return false
}

// DefaultExemptionReason is the text printed (and sent to Jinius) when the owner gave none.
func DefaultExemptionReason(code string) string {
	switch code {
	case "Exempted":
		return "Exempt from VAT"
	case "ReverseCharge":
		return "Reverse charge: VAT to be accounted for by the recipient"
	case "ExportItem":
		return "Zero-rated export outside the EU"
	case "EeaIntraCommunity":
		return "Intra-community supply, exempt from VAT"
	case "OutsideVatScope":
		return "Outside the scope of VAT"
	}
	return ""
}

// TaxLabel is how a category is printed on the invoice: "19%", "0%", "Exempt"…
func TaxLabel(code string) string {
	switch code {
	case "NineteenPercent":
		return "19%"
	case "NinePercent":
		return "9%"
	case "FivePercent":
		return "5%"
	case "ThreePercent":
		return "3%"
	case "None":
		return "0%"
	case "Exempted":
		return "Exempt"
	case "ReverseCharge":
		return "Reverse charge"
	case "ExportItem":
		return "Export 0%"
	case "EeaIntraCommunity":
		return "Intra-EU 0%"
	case "OutsideVatScope":
		return "Out of scope"
	}
	return code
}

// VATCents is round(net × rate) with halves away from zero, the same as the database's
// generated invoice_lines.vat_cents column.
func VATCents(netCents int64, code string) int64 {
	rate := TaxCodes[code]
	neg := netCents < 0
	if neg {
		netCents = -netCents
	}
	v := (netCents*rate + 5000) / 10000
	if neg {
		return -v
	}
	return v
}

// UnitCode maps Kerdos's units (hour, day, item, service, kg…) to Jinius's line item units.
func UnitCode(unit string) string {
	switch strings.ToLower(strings.TrimSpace(unit)) {
	case "hour", "hours", "h", "hr", "hrs":
		return "Hours"
	case "day", "days", "d":
		return "Days"
	case "month", "months":
		return "Months"
	case "item", "items", "piece", "pieces", "pcs", "pc", "unit", "units":
		return "Pieces"
	case "box", "boxes":
		return "Boxes"
	case "kg", "kilo", "kilos":
		return "Kilos"
	case "l", "litre", "litres", "liter", "liters":
		return "Litres"
	case "m", "meter", "meters", "metre", "metres":
		return "Meters"
	case "km":
		return "Kilometers"
	case "m2", "sqm":
		return "SquareMeters"
	case "m3":
		return "CubicMeters"
	case "kwh":
		return "KilowattHours"
	}
	return "Activity" // services and anything else
}
