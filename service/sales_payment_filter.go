package service

import (
	"backend-cashier/domain"
	"math"
	"strconv"
	"strings"
)

// parseMethodFilterParts memecah string filter metode pembayaran seperti:
// - "EDC - BRI"      -> ("edc", "bri")
// - "Transfer - BCA" -> ("transfer", "bca")
// - "Kredit - FIF"   -> ("kredit", "fif")
// - "FIF"            -> ("kredit", "fif")
// - "EDC"            -> ("edc", "")
// - "Tunai"          -> ("tunai", "")
func parseMethodFilterParts(filterMethod string) (string, string) {
	raw := strings.ToLower(strings.TrimSpace(filterMethod))
	if raw == "" {
		return "", ""
	}
	if raw == "fif" || raw == "adira" || raw == "hci" {
		return "kredit", raw
	}
	if raw == "bayar tunai" || raw == "cash" {
		return "tunai", ""
	}
	if raw == "bon" || raw == "bon / utang" || raw == "utang" {
		return "bon", ""
	}
	if idx := strings.Index(raw, "-"); idx >= 0 {
		cat := strings.TrimSpace(raw[:idx])
		sub := strings.TrimSpace(raw[idx+1:])
		if cat == "leasing" {
			cat = "kredit"
		}
		return cat, sub
	}
	if raw == "leasing" {
		return "kredit", ""
	}
	return raw, ""
}

// MatchPaymentMethodFilter menentukan apakah 1 metode pembayaran (misal "EDC - BRI", "Tunai", "Kredit - FIF")
// cocok dengan filter metode pembayaran yang dipilih pengguna.
func MatchPaymentMethodFilter(pmType, filterMethod string, isBon bool) bool {
	cat, sub := parseMethodFilterParts(filterMethod)
	if cat == "" {
		return true
	}

	t := strings.ToLower(strings.TrimSpace(pmType))

	if cat == "tunai" {
		if t == "" {
			return !isBon
		}
		return strings.Contains(t, "tunai") || strings.Contains(t, "cash")
	}

	if cat == "bon" {
		return isBon || strings.Contains(t, "bon") || strings.Contains(t, "utang")
	}

	if sub != "" {
		// Untuk leasing spesifik (FIF / ADIRA / HCI), cukup pastikan mengandung nama leasing-nya
		// agar cocok baik dengan "Kredit - FIF" maupun data legacy "FIF".
		if cat == "kredit" {
			return strings.Contains(t, sub)
		}
		// Untuk EDC - BRI, Transfer - BCA, dll.: pastikan kategori (edc/transfer) DAN bank (bri/bca)
		// keduanya cocok pada 1 leg pembayaran agar tidak false-positive lintas metode.
		compact := strings.ReplaceAll(t, " ", "")
		if strings.Contains(compact, cat+"-"+sub) {
			return true
		}
		return strings.Contains(t, cat) && strings.Contains(t, sub) && !strings.Contains(t, ",") && !strings.Contains(t, "+")
	}

	switch cat {
	case "edc":
		return strings.Contains(t, "edc")
	case "transfer":
		return strings.Contains(t, "transfer")
	case "kredit":
		return strings.Contains(t, "kredit") ||
			strings.Contains(t, "leasing") ||
			strings.Contains(t, "fif") ||
			strings.Contains(t, "adira") ||
			strings.Contains(t, "hci")
	default:
		return strings.Contains(t, cat)
	}
}

// ComputeFilteredPaymentSummary menghitung nominal yang dibayarkan KHUSUS untuk metode pembayaran yang difilter.
// Pada transaksi Split Payment (misal Tunai 2jt + EDC - BRI 3jt), jika filter = "EDC - BRI",
// maka yang dikembalikan hanya porsi EDC - BRI (3jt), bukan total bayar nota (5jt).
// Kembalian (change) selalu diperhitungkan pada leg Tunai terlebih dahulu.
func ComputeFilteredPaymentSummary(g domain.SalesTransactionGroup, filterMethod string) (matchedBruto, matchedChange, matchedNet float64, matchedLegs int, isSplit bool) {
	isSplit = len(g.PaymentMethods) > 1
	hasFilter := strings.TrimSpace(filterMethod) != ""

	if len(g.PaymentMethods) > 0 {
		remainingChange := g.Change
		if remainingChange < 0 {
			remainingChange = 0
		}
		for _, pm := range g.PaymentMethods {
			amt, _ := strconv.ParseFloat(strings.TrimSpace(pm.Amount), 64)
			pmType := strings.TrimSpace(pm.Type)
			if pmType == "" {
				pmType = "Tunai"
			}
			ded := 0.0
			if isCashMethodName(pmType) && remainingChange > 0 {
				ded = math.Min(amt, remainingChange)
				remainingChange -= ded
			}
			netAmt := amt - ded
			if netAmt < 0 {
				netAmt = 0
			}

			if !hasFilter || MatchPaymentMethodFilter(pmType, filterMethod, false) {
				matchedBruto += amt
				matchedChange += ded
				matchedNet += netAmt
				matchedLegs++
			}
		}
		// Khusus filter Bon/Utang pada nota yang punya DP/payment_methods tapi is_bon = true
		cat, _ := parseMethodFilterParts(filterMethod)
		if hasFilter && matchedLegs == 0 && cat == "bon" && g.IsBon {
			matchedLegs = 1
		}
		return matchedBruto, matchedChange, matchedNet, matchedLegs, isSplit
	}

	// Fallback untuk transaksi lama / single-payment tanpa baris detail payment_methods
	if !hasFilter || MatchPaymentMethodFilter(g.PaymentMethod, filterMethod, g.IsBon) {
		netAmt := g.AmountPaid - g.Change
		if netAmt < 0 {
			netAmt = 0
		}
		return g.AmountPaid, g.Change, netAmt, 1, false
	}

	return 0, 0, 0, 0, false
}

// AnnotateGroupsForPaymentFilter menandai transaksi Split Payment dan mengisi nominal khusus metode filter.
// Jika filter metode aktif, grup yang ternyata tidak cocok secara presisi (false positive SQL) akan disaring keluar.
func AnnotateGroupsForPaymentFilter(groups []domain.SalesTransactionGroup, filterMethod string) []domain.SalesTransactionGroup {
	trimmed := strings.TrimSpace(filterMethod)
	if len(groups) == 0 {
		return groups
	}

	result := make([]domain.SalesTransactionGroup, 0, len(groups))
	for _, g := range groups {
		g.IsSplitPayment = len(g.PaymentMethods) > 1
		if trimmed != "" {
			bruto, _, netAmt, matchedLegs, isSplit := ComputeFilteredPaymentSummary(g, trimmed)
			if matchedLegs == 0 {
				continue
			}
			g.IsSplitPayment = isSplit
			g.FilteredMethod = trimmed
			g.FilteredMethodPaid = bruto
			g.FilteredMethodNet = netAmt
		}
		result = append(result, g)
	}
	return result
}
