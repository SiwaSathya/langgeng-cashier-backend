package service

import (
	"backend-cashier/domain"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/xuri/excelize/v2"
)

type salesExportStyles struct {
	title        int
	subtitle     int
	metaLabel    int
	metaVal      int
	header       int
	section      int
	text         int
	textCenter   int
	num          int
	qty          int
	pct          int
	statusLunas  int
	statusDP     int
	statusBon    int
	totalLabel   int
	totalNum     int
	totalQty     int
	totalPct     int
	kpiLabel     int
	kpiValNum    int
	kpiValPct    int
	kpiValText   int
	kpiHighlight int
	kpiWarnNum   int
	zebraText    int
	zebraCenter  int
	zebraNum     int
	zebraQty     int
	zebraPct     int
}

func buildSalesExportStyles(f *excelize.File) salesExportStyles {
	thinBorder := []excelize.Border{
		{Type: "left", Color: "#E2E8F0", Style: 1},
		{Type: "right", Color: "#E2E8F0", Style: 1},
		{Type: "top", Color: "#E2E8F0", Style: 1},
		{Type: "bottom", Color: "#E2E8F0", Style: 1},
	}
	headerBorder := []excelize.Border{
		{Type: "left", Color: "#3B82F6", Style: 1},
		{Type: "right", Color: "#3B82F6", Style: 1},
		{Type: "top", Color: "#1E3A8A", Style: 1},
		{Type: "bottom", Color: "#1E3A8A", Style: 2},
	}
	totalBorder := []excelize.Border{
		{Type: "left", Color: "#CBD5E1", Style: 1},
		{Type: "right", Color: "#CBD5E1", Style: 1},
		{Type: "top", Color: "#475569", Style: 1},
		{Type: "bottom", Color: "#0F172A", Style: 2},
	}

	title, _ := f.NewStyle(&excelize.Style{
		Font: &excelize.Font{Bold: true, Size: 14, Color: "#0F172A"},
	})
	subtitle, _ := f.NewStyle(&excelize.Style{
		Font: &excelize.Font{Italic: true, Size: 10, Color: "#475569"},
	})
	metaLabel, _ := f.NewStyle(&excelize.Style{
		Font:      &excelize.Font{Bold: true, Size: 9, Color: "#475569"},
		Fill:      excelize.Fill{Type: "pattern", Color: []string{"#F8FAFC"}, Pattern: 1},
		Border:    thinBorder,
		Alignment: &excelize.Alignment{Vertical: "center"},
	})
	metaVal, _ := f.NewStyle(&excelize.Style{
		Font:      &excelize.Font{Bold: true, Size: 9, Color: "#0F172A"},
		Border:    thinBorder,
		Alignment: &excelize.Alignment{Vertical: "center"},
	})
	header, _ := f.NewStyle(&excelize.Style{
		Font:      &excelize.Font{Bold: true, Size: 10, Color: "#FFFFFF"},
		Fill:      excelize.Fill{Type: "pattern", Color: []string{"#1E3A8A"}, Pattern: 1},
		Alignment: &excelize.Alignment{Horizontal: "center", Vertical: "center", WrapText: true},
		Border:    headerBorder,
	})
	section, _ := f.NewStyle(&excelize.Style{
		Font:      &excelize.Font{Bold: true, Size: 10, Color: "#1E3A8A"},
		Fill:      excelize.Fill{Type: "pattern", Color: []string{"#DBEAFE"}, Pattern: 1},
		Alignment: &excelize.Alignment{Vertical: "center"},
		Border: []excelize.Border{
			{Type: "top", Color: "#93C5FD", Style: 1},
			{Type: "bottom", Color: "#93C5FD", Style: 1},
			{Type: "left", Color: "#93C5FD", Style: 1},
			{Type: "right", Color: "#93C5FD", Style: 1},
		},
	})
	text, _ := f.NewStyle(&excelize.Style{
		Font:      &excelize.Font{Size: 9, Color: "#0F172A"},
		Alignment: &excelize.Alignment{Vertical: "center"},
		Border:    thinBorder,
	})
	textCenter, _ := f.NewStyle(&excelize.Style{
		Font:      &excelize.Font{Size: 9, Color: "#0F172A"},
		Alignment: &excelize.Alignment{Horizontal: "center", Vertical: "center"},
		Border:    thinBorder,
	})
	num, _ := f.NewStyle(&excelize.Style{
		Font:      &excelize.Font{Size: 9, Color: "#0F172A"},
		NumFmt:    3, // #,##0
		Alignment: &excelize.Alignment{Horizontal: "right", Vertical: "center"},
		Border:    thinBorder,
	})
	qty, _ := f.NewStyle(&excelize.Style{
		Font:      &excelize.Font{Size: 9, Color: "#0F172A"},
		NumFmt:    3,
		Alignment: &excelize.Alignment{Horizontal: "center", Vertical: "center"},
		Border:    thinBorder,
	})
	pctFmt := "0.00%"
	pct, _ := f.NewStyle(&excelize.Style{
		Font:         &excelize.Font{Size: 9, Color: "#0F172A"},
		CustomNumFmt: &pctFmt,
		Alignment:    &excelize.Alignment{Horizontal: "right", Vertical: "center"},
		Border:       thinBorder,
	})

	zebraFill := excelize.Fill{Type: "pattern", Color: []string{"#F8FAFC"}, Pattern: 1}
	zebraText, _ := f.NewStyle(&excelize.Style{
		Font:      &excelize.Font{Size: 9, Color: "#0F172A"},
		Fill:      zebraFill,
		Alignment: &excelize.Alignment{Vertical: "center"},
		Border:    thinBorder,
	})
	zebraCenter, _ := f.NewStyle(&excelize.Style{
		Font:      &excelize.Font{Size: 9, Color: "#0F172A"},
		Fill:      zebraFill,
		Alignment: &excelize.Alignment{Horizontal: "center", Vertical: "center"},
		Border:    thinBorder,
	})
	zebraNum, _ := f.NewStyle(&excelize.Style{
		Font:      &excelize.Font{Size: 9, Color: "#0F172A"},
		Fill:      zebraFill,
		NumFmt:    3,
		Alignment: &excelize.Alignment{Horizontal: "right", Vertical: "center"},
		Border:    thinBorder,
	})
	zebraQty, _ := f.NewStyle(&excelize.Style{
		Font:      &excelize.Font{Size: 9, Color: "#0F172A"},
		Fill:      zebraFill,
		NumFmt:    3,
		Alignment: &excelize.Alignment{Horizontal: "center", Vertical: "center"},
		Border:    thinBorder,
	})
	zebraPct, _ := f.NewStyle(&excelize.Style{
		Font:         &excelize.Font{Size: 9, Color: "#0F172A"},
		Fill:         zebraFill,
		CustomNumFmt: &pctFmt,
		Alignment:    &excelize.Alignment{Horizontal: "right", Vertical: "center"},
		Border:       thinBorder,
	})

	statusLunas, _ := f.NewStyle(&excelize.Style{
		Font:      &excelize.Font{Bold: true, Size: 9, Color: "#065F46"},
		Fill:      excelize.Fill{Type: "pattern", Color: []string{"#D1FAE5"}, Pattern: 1},
		Alignment: &excelize.Alignment{Horizontal: "center", Vertical: "center"},
		Border:    thinBorder,
	})
	statusDP, _ := f.NewStyle(&excelize.Style{
		Font:      &excelize.Font{Bold: true, Size: 9, Color: "#92400E"},
		Fill:      excelize.Fill{Type: "pattern", Color: []string{"#FEF3C7"}, Pattern: 1},
		Alignment: &excelize.Alignment{Horizontal: "center", Vertical: "center"},
		Border:    thinBorder,
	})
	statusBon, _ := f.NewStyle(&excelize.Style{
		Font:      &excelize.Font{Bold: true, Size: 9, Color: "#9F1239"},
		Fill:      excelize.Fill{Type: "pattern", Color: []string{"#FFE4E6"}, Pattern: 1},
		Alignment: &excelize.Alignment{Horizontal: "center", Vertical: "center"},
		Border:    thinBorder,
	})

	totalFill := excelize.Fill{Type: "pattern", Color: []string{"#E2E8F0"}, Pattern: 1}
	totalLabel, _ := f.NewStyle(&excelize.Style{
		Font:      &excelize.Font{Bold: true, Size: 10, Color: "#0F172A"},
		Fill:      totalFill,
		Alignment: &excelize.Alignment{Vertical: "center"},
		Border:    totalBorder,
	})
	totalNum, _ := f.NewStyle(&excelize.Style{
		Font:      &excelize.Font{Bold: true, Size: 10, Color: "#0F172A"},
		Fill:      totalFill,
		NumFmt:    3,
		Alignment: &excelize.Alignment{Horizontal: "right", Vertical: "center"},
		Border:    totalBorder,
	})
	totalQty, _ := f.NewStyle(&excelize.Style{
		Font:      &excelize.Font{Bold: true, Size: 10, Color: "#0F172A"},
		Fill:      totalFill,
		NumFmt:    3,
		Alignment: &excelize.Alignment{Horizontal: "center", Vertical: "center"},
		Border:    totalBorder,
	})
	totalPct, _ := f.NewStyle(&excelize.Style{
		Font:         &excelize.Font{Bold: true, Size: 10, Color: "#0F172A"},
		Fill:         totalFill,
		CustomNumFmt: &pctFmt,
		Alignment:    &excelize.Alignment{Horizontal: "right", Vertical: "center"},
		Border:       totalBorder,
	})

	kpiLabel, _ := f.NewStyle(&excelize.Style{
		Font:      &excelize.Font{Bold: true, Size: 10, Color: "#334155"},
		Fill:      excelize.Fill{Type: "pattern", Color: []string{"#F8FAFC"}, Pattern: 1},
		Alignment: &excelize.Alignment{Vertical: "center"},
		Border:    thinBorder,
	})
	kpiValNum, _ := f.NewStyle(&excelize.Style{
		Font:      &excelize.Font{Bold: true, Size: 10, Color: "#0F172A"},
		NumFmt:    3,
		Alignment: &excelize.Alignment{Horizontal: "right", Vertical: "center"},
		Border:    thinBorder,
	})
	kpiValPct, _ := f.NewStyle(&excelize.Style{
		Font:         &excelize.Font{Bold: true, Size: 10, Color: "#0F172A"},
		CustomNumFmt: &pctFmt,
		Alignment:    &excelize.Alignment{Horizontal: "right", Vertical: "center"},
		Border:       thinBorder,
	})
	kpiValText, _ := f.NewStyle(&excelize.Style{
		Font:      &excelize.Font{Bold: true, Size: 10, Color: "#0F172A"},
		Alignment: &excelize.Alignment{Horizontal: "right", Vertical: "center"},
		Border:    thinBorder,
	})
	kpiHighlight, _ := f.NewStyle(&excelize.Style{
		Font:      &excelize.Font{Bold: true, Size: 11, Color: "#065F46"},
		Fill:      excelize.Fill{Type: "pattern", Color: []string{"#ECFDF5"}, Pattern: 1},
		NumFmt:    3,
		Alignment: &excelize.Alignment{Horizontal: "right", Vertical: "center"},
		Border:    thinBorder,
	})
	kpiWarnNum, _ := f.NewStyle(&excelize.Style{
		Font:      &excelize.Font{Bold: true, Size: 10, Color: "#9F1239"},
		Fill:      excelize.Fill{Type: "pattern", Color: []string{"#FFF1F2"}, Pattern: 1},
		NumFmt:    3,
		Alignment: &excelize.Alignment{Horizontal: "right", Vertical: "center"},
		Border:    thinBorder,
	})

	return salesExportStyles{
		title:        title,
		subtitle:     subtitle,
		metaLabel:    metaLabel,
		metaVal:      metaVal,
		header:       header,
		section:      section,
		text:         text,
		textCenter:   textCenter,
		num:          num,
		qty:          qty,
		pct:          pct,
		statusLunas:  statusLunas,
		statusDP:     statusDP,
		statusBon:    statusBon,
		totalLabel:   totalLabel,
		totalNum:     totalNum,
		totalQty:     totalQty,
		totalPct:     totalPct,
		kpiLabel:     kpiLabel,
		kpiValNum:    kpiValNum,
		kpiValPct:    kpiValPct,
		kpiValText:   kpiValText,
		kpiHighlight: kpiHighlight,
		kpiWarnNum:   kpiWarnNum,
		zebraText:    zebraText,
		zebraCenter:  zebraCenter,
		zebraNum:     zebraNum,
		zebraQty:     zebraQty,
		zebraPct:     zebraPct,
	}
}

func resolveExportCOAAccount(method string) string {
	m := strings.ToUpper(strings.TrimSpace(method))
	switch {
	case m == "" || strings.Contains(m, "TUNAI") || strings.Contains(m, "CASH"):
		return "1101 - KAS"
	case strings.Contains(m, "BRI"):
		if strings.Contains(m, "EDC") {
			return "1107 - BRI 4560 (EDC)"
		}
		return "1108 - BRI 5563 (Transfer)"
	case strings.Contains(m, "BNI"):
		if strings.Contains(m, "EDC") {
			return "1111 - BNI 3815 (EDC)"
		}
		return "1110 - BNI 9442 (Transfer)"
	case strings.Contains(m, "BCA"):
		return "1112 - BCA"
	case strings.Contains(m, "MANDIRI"):
		return "1113 - BANK MANDIRI"
	case strings.Contains(m, "FIF") || strings.Contains(m, "ADIRA") || strings.Contains(m, "HCI") || strings.Contains(m, "KREDIT") || strings.Contains(m, "LEASING"):
		return "1102 - PIUTANG DAGANG (Leasing)"
	case strings.Contains(m, "BON") || strings.Contains(m, "UTANG") || strings.Contains(m, "BELUM LUNAS"):
		return "1102 - PIUTANG DAGANG (Bon)"
	default:
		return "1101 - KAS / Lainnya"
	}
}

func normalizeSaleStatusLabel(g domain.SalesTransactionGroup) string {
	st := strings.TrimSpace(g.Status)
	if g.IsBon || strings.EqualFold(st, "Bon") || strings.EqualFold(st, "Belum Lunas") {
		return "Bon / Utang"
	}
	if g.IsDp || strings.EqualFold(st, "DP") {
		return "DP"
	}
	if st == "" {
		return "Lunas"
	}
	return st
}

func formatShiftLabel(shift *uint) string {
	if shift == nil || *shift == 0 {
		return "Belum Tutup Shift"
	}
	return fmt.Sprintf("Shift %d", *shift)
}

func isCashMethodName(method string) bool {
	m := strings.ToUpper(strings.TrimSpace(method))
	return m == "" || strings.Contains(m, "TUNAI") || strings.Contains(m, "CASH")
}

// ExportSalesExcel mengekspor riwayat transaksi penjualan ke file Excel (.xlsx) multi-sheet
// yang sangat informatif untuk tim Akuntansi & Super Admin:
//  1. Ringkasan Eksekutif (KPI Omset, DPP, PPN 11%, HPP, Laba Kotor, Margin, Rekap Toko, Status, Shift)
//  2. Rekap Per Nota (1 baris per invoice lengkap dengan DPP, PPN, HPP, Laba, Pembayaran & Piutang)
//  3. Detail Item Penjualan (rincian tiap produk terjual lengkap dengan Kategori, Brand, HPP & Laba)
//  4. Rekap Metode Bayar (rekonsiliasi Kas/Bank/EDC/Transfer/Leasing beserta mapping Akun COA tujuan)
//  5. Rekap Harian (tren penjualan harian: Nota, Omset, DPP, PPN, HPP, Laba, Tunai vs Non-Tunai)
//  6. Piutang DP & Bon (daftar khusus transaksi DP & Bon beserta identitas lengkap pelanggan)
func (s *TransactionService) ExportSalesExcel(f domain.SalesFilter, exportedBy string) ([]byte, error) {
	if f.StartDate != "" && f.EndDate == "" {
		f.EndDate = f.StartDate
	} else if f.StartDate == "" && f.EndDate != "" {
		f.StartDate = f.EndDate
	}

	if f.StartDate != "" && f.EndDate != "" {
		tStart, err1 := time.Parse("2006-01-02", f.StartDate)
		tEnd, err2 := time.Parse("2006-01-02", f.EndDate)
		if err1 != nil || err2 != nil {
			return nil, fmt.Errorf("format tanggal tidak valid, gunakan YYYY-MM-DD")
		}
		if tStart.After(tEnd) {
			return nil, fmt.Errorf("tanggal mulai (%s) tidak boleh melebihi tanggal akhir (%s)", f.StartDate, f.EndDate)
		}
	}

	var sales []domain.Sales
	q := s.DB.Model(&domain.Sales{}).
		Preload("Product").
		Preload("Product.Category").
		Preload("Product.Brand").
		Preload("Customer").
		Preload("User").
		Preload("PaymentMethods")

	q = applySalesFilters(q, f)
	if err := q.Order("created_at asc, id asc").Find(&sales).Error; err != nil {
		return nil, fmt.Errorf("gagal mengambil data penjualan: %w", err)
	}

	groups := GroupSalesByInvoice(sales)

	// Sort kronologis (terlama -> terbaru) agar mudah dibaca & dicocokkan dengan buku harian akuntansi
	sort.SliceStable(groups, func(i, j int) bool {
		if groups[i].CreatedAt.Equal(groups[j].CreatedAt) {
			return groups[i].Invoice < groups[j].Invoice
		}
		return groups[i].CreatedAt.Before(groups[j].CreatedAt)
	})

	locTitle := strings.TrimSpace(f.Location)
	if locTitle == "" || strings.EqualFold(locTitle, "Semua Toko") || strings.EqualFold(locTitle, "Semua Lokasi") {
		locTitle = "Semua Toko"
	}

	periodeStr := "Semua Periode"
	if f.StartDate != "" && f.EndDate != "" {
		if f.StartDate == f.EndDate {
			periodeStr = f.StartDate
		} else {
			periodeStr = fmt.Sprintf("%s s/d %s", f.StartDate, f.EndDate)
		}
	}

	if strings.TrimSpace(exportedBy) == "" {
		exportedBy = "Super Admin / Akuntan"
	}

	var filterBadges []string
	if strings.TrimSpace(f.Status) != "" {
		filterBadges = append(filterBadges, "Status: "+f.Status)
	}
	if strings.TrimSpace(f.Method) != "" {
		filterBadges = append(filterBadges, "Metode: "+f.Method)
	}
	if f.Shift > 0 {
		filterBadges = append(filterBadges, fmt.Sprintf("Shift: %d", f.Shift))
	} else if strings.TrimSpace(f.ShiftStatus) != "" {
		filterBadges = append(filterBadges, "Shift: "+f.ShiftStatus)
	}
	if strings.TrimSpace(f.Search) != "" {
		filterBadges = append(filterBadges, "Cari: "+f.Search)
	}
	if strings.TrimSpace(f.ProductSearch) != "" {
		filterBadges = append(filterBadges, "Produk: "+f.ProductSearch)
	}
	filterSummary := "Tidak ada filter tambahan"
	if len(filterBadges) > 0 {
		filterSummary = strings.Join(filterBadges, " | ")
	}

	// Precompute invoice-level derived metrics once so all 6 sheets are 100% mathematically consistent
	type invoiceMetrics struct {
		group           domain.SalesTransactionGroup
		statusLabel     string
		shiftLabel      string
		cashierName     string
		customerName    string
		customerPhone   string
		customerKTP     string
		customerAddress string
		bruto           float64
		discount        float64
		netto           float64
		dpp             float64
		ppn             float64
		hpp             float64
		grossProfit     float64
		marginPct       float64
		paidAmount      float64 // Nominal dibayar (jika filter metode aktif pada Split Payment, hanya porsi metode terpilih)
		changeAmount    float64 // Kembalian terkait metode terpilih
		receivedNet     float64 // Uang bersih masuk (khusus metode terpilih jika filter metode aktif)
		remaining       float64
		isSplit         bool
		displayMethod   string
	}

	type storeAgg struct {
		location    string
		count       int
		qty         float64
		netto       float64
		hpp         float64
		profit      float64
		receivedNet float64
		remaining   float64
	}
	type statusAgg struct {
		status    string
		count     int
		netto     float64
		paid      float64
		remaining float64
	}
	type shiftAgg struct {
		shift       string
		count       int
		netto       float64
		receivedNet float64
	}
	type paymentAgg struct {
		method      string
		coa         string
		count       int
		bruto       float64
		changeDed   float64
		netReceived float64
	}
	type storePayAgg struct {
		location    string
		method      string
		coa         string
		count       int
		netReceived float64
	}
	type dailyAgg struct {
		date       string
		count      int
		qty        float64
		netto      float64
		dpp        float64
		ppn        float64
		hpp        float64
		profit     float64
		cashNet    float64
		nonCashNet float64
		remaining  float64
	}

	metricsList := make([]invoiceMetrics, 0, len(groups))
	storeMap := make(map[string]*storeAgg)
	statusMap := make(map[string]*statusAgg)
	shiftMap := make(map[string]*shiftAgg)
	paymentMap := make(map[string]*paymentAgg)
	storePayMap := make(map[string]*storePayAgg)
	dailyMap := make(map[string]*dailyAgg)

	var (
		grandBruto       float64
		grandDiscount    float64
		grandNetto       float64
		grandDPP         float64
		grandPPN         float64
		grandHPP         float64
		grandProfit      float64
		grandPaid        float64
		grandChange      float64
		grandReceivedNet float64
		grandRemaining   float64
		grandQty         float64
		grandReturQty    float64
		countLunas       int
		countDP          int
		countBon         int
	)

	hasMethodFilter := strings.TrimSpace(f.Method) != ""
	trimmedMethodFilter := strings.TrimSpace(f.Method)

	for _, g := range groups {
		matchedBruto, matchedChange, matchedNet, matchedLegs, isSplit := ComputeFilteredPaymentSummary(g, trimmedMethodFilter)
		if hasMethodFilter && matchedLegs == 0 {
			continue
		}

		stLabel := normalizeSaleStatusLabel(g)
		shLabel := formatShiftLabel(g.Shift)

		switch stLabel {
		case "Bon / Utang":
			countBon++
		case "DP":
			countDP++
		default:
			countLunas++
		}

		cashier := strings.TrimSpace(g.User.Name)
		if cashier == "" {
			cashier = strings.TrimSpace(g.MemberName)
		}
		if cashier == "" {
			cashier = "-"
		}

		custName := strings.TrimSpace(g.Customer.Name)
		if custName == "" {
			custName = "-"
		}
		custPhone := strings.TrimSpace(g.Customer.PhoneNumber)
		if custPhone == "" {
			custPhone = "-"
		}
		custKTP := strings.TrimSpace(g.Customer.IdentityNumber)
		if custKTP == "" {
			custKTP = "-"
		}
		custAddr := strings.TrimSpace(g.Customer.Address)
		if custAddr == "" {
			custAddr = "-"
		}

		var bruto, disc, hpp float64
		for _, it := range g.Items {
			lineGross := it.HJual * it.Qty
			bruto += lineGross
			disc += it.Discount
			costUnit := it.HBeli
			if costUnit <= 0 && it.Product.HBeli > 0 {
				costUnit = it.Product.HBeli
			}
			hpp += costUnit * it.Qty
		}

		netto := g.TotalNetto
		if bruto <= 0 && netto > 0 {
			bruto = netto + disc
		}
		dpp := math.Round(netto / 1.11)
		ppn := netto - dpp
		profit := netto - hpp
		margin := 0.0
		if netto > 0 {
			margin = profit / netto
		}

		paidAmt := g.AmountPaid
		changeAmt := g.Change
		receivedNet := g.AmountPaid - g.Change
		if receivedNet < 0 {
			receivedNet = 0
		}
		displayMethod := g.PaymentMethod
		if hasMethodFilter {
			paidAmt = matchedBruto
			changeAmt = matchedChange
			receivedNet = matchedNet
			if isSplit {
				displayMethod = fmt.Sprintf("%s [Split dari: %s]", trimmedMethodFilter, g.PaymentMethod)
			}
		}

		m := invoiceMetrics{
			group:           g,
			statusLabel:     stLabel,
			shiftLabel:      shLabel,
			cashierName:     cashier,
			customerName:    custName,
			customerPhone:   custPhone,
			customerKTP:     custKTP,
			customerAddress: custAddr,
			bruto:           bruto,
			discount:        disc,
			netto:           netto,
			dpp:             dpp,
			ppn:             ppn,
			hpp:             hpp,
			grossProfit:     profit,
			marginPct:       margin,
			paidAmount:      paidAmt,
			changeAmount:    changeAmt,
			receivedNet:     receivedNet,
			remaining:       g.RemainingAmount,
			isSplit:         isSplit,
			displayMethod:   displayMethod,
		}
		metricsList = append(metricsList, m)

		grandBruto += bruto
		grandDiscount += disc
		grandNetto += netto
		grandDPP += dpp
		grandPPN += ppn
		grandHPP += hpp
		grandProfit += profit
		grandPaid += paidAmt
		grandChange += changeAmt
		grandReceivedNet += receivedNet
		grandRemaining += g.RemainingAmount
		grandQty += g.TotalQty
		grandReturQty += g.TotalReturnedQty

		// Store aggregation
		sa, ok := storeMap[g.Location]
		if !ok {
			sa = &storeAgg{location: g.Location}
			storeMap[g.Location] = sa
		}
		sa.count++
		sa.qty += g.TotalQty
		sa.netto += netto
		sa.hpp += hpp
		sa.profit += profit
		sa.receivedNet += receivedNet
		sa.remaining += g.RemainingAmount

		// Status aggregation
		sta, ok := statusMap[stLabel]
		if !ok {
			sta = &statusAgg{status: stLabel}
			statusMap[stLabel] = sta
		}
		sta.count++
		sta.netto += netto
		sta.paid += receivedNet
		sta.remaining += g.RemainingAmount

		// Shift aggregation
		sha, ok := shiftMap[shLabel]
		if !ok {
			sha = &shiftAgg{shift: shLabel}
			shiftMap[shLabel] = sha
		}
		sha.count++
		sha.netto += netto
		sha.receivedNet += receivedNet

		// Daily aggregation
		dateKey := g.CreatedAt.Format("2006-01-02")
		da, ok := dailyMap[dateKey]
		if !ok {
			da = &dailyAgg{date: dateKey}
			dailyMap[dateKey] = da
		}
		da.count++
		da.qty += g.TotalQty
		da.netto += netto
		da.dpp += dpp
		da.ppn += ppn
		da.hpp += hpp
		da.profit += profit
		da.remaining += g.RemainingAmount

		// Payment method breakdown (handles split payment + change deduction on cash)
		changeToDeduct := g.Change
		if len(g.PaymentMethods) > 0 {
			for _, pm := range g.PaymentMethods {
				amt, _ := strconv.ParseFloat(strings.TrimSpace(pm.Amount), 64)
				pmType := strings.TrimSpace(pm.Type)
				if pmType == "" {
					pmType = "Tunai"
				}
				if strings.EqualFold(strings.TrimSpace(pm.Status), "Pelunasan") {
					pmType = pmType + " (Pelunasan)"
				}
				ded := 0.0
				if isCashMethodName(pmType) && changeToDeduct > 0 {
					ded = math.Min(amt, changeToDeduct)
					changeToDeduct -= ded
				}
				netAmt := amt - ded
				if netAmt < 0 {
					netAmt = 0
				}

				// Jika filter metode pembayaran aktif, pada Split Payment HANYA ambil porsi metode yang cocok
				if hasMethodFilter && !MatchPaymentMethodFilter(pm.Type, trimmedMethodFilter, false) {
					continue
				}

				coa := resolveExportCOAAccount(pmType)
				pa, ok := paymentMap[pmType]
				if !ok {
					pa = &paymentAgg{method: pmType, coa: coa}
					paymentMap[pmType] = pa
				}
				pa.count++
				pa.bruto += amt
				pa.changeDed += ded
				pa.netReceived += netAmt

				spKey := g.Location + "||" + pmType
				spa, ok := storePayMap[spKey]
				if !ok {
					spa = &storePayAgg{location: g.Location, method: pmType, coa: coa}
					storePayMap[spKey] = spa
				}
				spa.count++
				spa.netReceived += netAmt

				if isCashMethodName(pmType) {
					da.cashNet += netAmt
				} else {
					da.nonCashNet += netAmt
				}
			}
		} else {
			pmType := strings.TrimSpace(g.PaymentMethod)
			if pmType == "" {
				if g.IsBon {
					pmType = "Bon / Utang"
				} else {
					pmType = "Tunai"
				}
			}
			coa := resolveExportCOAAccount(pmType)
			pa, ok := paymentMap[pmType]
			if !ok {
				pa = &paymentAgg{method: pmType, coa: coa}
				paymentMap[pmType] = pa
			}
			pa.count++
			pa.bruto += g.AmountPaid
			pa.changeDed += g.Change
			pa.netReceived += receivedNet

			spKey := g.Location + "||" + pmType
			spa, ok := storePayMap[spKey]
			if !ok {
				spa = &storePayAgg{location: g.Location, method: pmType, coa: coa}
				storePayMap[spKey] = spa
			}
			spa.count++
			spa.netReceived += receivedNet

			if isCashMethodName(pmType) {
				da.cashNet += receivedNet
			} else {
				da.nonCashNet += receivedNet
			}
		}
	}

	// Build workbook
	fExcel := excelize.NewFile()
	defer func() { _ = fExcel.Close() }()
	st := buildSalesExportStyles(fExcel)

	printedAt := time.Now().Format("02 Jan 2006 15:04:05 WIB")

	// =========================================================================
	// SHEET 1: RINGKASAN EKSEKUTIF
	// =========================================================================
	shSummary := "Ringkasan Eksekutif"
	_ = fExcel.SetSheetName("Sheet1", shSummary)
	_ = fExcel.SetCellValue(shSummary, "A1", "LAPORAN RIWAYAT PENJUALAN — LANGGENG ELEKTRONIKA")
	_ = fExcel.MergeCell(shSummary, "A1", "I1")
	_ = fExcel.SetCellStyle(shSummary, "A1", "I1", st.title)
	_ = fExcel.SetRowHeight(shSummary, 1, 24)

	_ = fExcel.SetCellValue(shSummary, "A2", "Dokumen Rekapitulasi & Audit Penjualan untuk Tim Akuntansi dan Super Admin")
	_ = fExcel.MergeCell(shSummary, "A2", "I2")
	_ = fExcel.SetCellStyle(shSummary, "A2", "I2", st.subtitle)

	metaRows := [][]string{
		{"Periode Laporan", periodeStr, "Lokasi Toko", locTitle},
		{"Filter Aktif", filterSummary, "Dicetak Oleh", exportedBy},
		{"Waktu Export", printedAt, "Total Nota Terdata", fmt.Sprintf("%d Nota (%d Lunas, %d DP, %d Bon)", len(metricsList), countLunas, countDP, countBon)},
	}
	for i, mr := range metaRows {
		r := 4 + i
		_ = fExcel.SetCellValue(shSummary, fmt.Sprintf("A%d", r), mr[0])
		_ = fExcel.SetCellValue(shSummary, fmt.Sprintf("B%d", r), mr[1])
		_ = fExcel.MergeCell(shSummary, fmt.Sprintf("B%d", r), fmt.Sprintf("D%d", r))
		_ = fExcel.SetCellValue(shSummary, fmt.Sprintf("E%d", r), mr[2])
		_ = fExcel.SetCellValue(shSummary, fmt.Sprintf("F%d", r), mr[3])
		_ = fExcel.MergeCell(shSummary, fmt.Sprintf("F%d", r), fmt.Sprintf("I%d", r))

		_ = fExcel.SetCellStyle(shSummary, fmt.Sprintf("A%d", r), fmt.Sprintf("A%d", r), st.metaLabel)
		_ = fExcel.SetCellStyle(shSummary, fmt.Sprintf("B%d", r), fmt.Sprintf("D%d", r), st.metaVal)
		_ = fExcel.SetCellStyle(shSummary, fmt.Sprintf("E%d", r), fmt.Sprintf("E%d", r), st.metaLabel)
		_ = fExcel.SetCellStyle(shSummary, fmt.Sprintf("F%d", r), fmt.Sprintf("I%d", r), st.metaVal)
		_ = fExcel.SetRowHeight(shSummary, r, 19)
	}

	// Section A: KPI Ringkasan Keuangan
	row := 8
	_ = fExcel.SetCellValue(shSummary, fmt.Sprintf("A%d", row), "A. RINGKASAN KEUANGAN & PERFORMA PENJUALAN")
	_ = fExcel.MergeCell(shSummary, fmt.Sprintf("A%d", row), fmt.Sprintf("I%d", row))
	_ = fExcel.SetCellStyle(shSummary, fmt.Sprintf("A%d", row), fmt.Sprintf("I%d", row), st.section)
	_ = fExcel.SetRowHeight(shSummary, row, 22)
	row++

	grandMargin := 0.0
	if grandNetto > 0 {
		grandMargin = grandProfit / grandNetto
	}

	type kpiPair struct {
		leftLabel  string
		leftVal    interface{}
		leftStyle  int
		rightLabel string
		rightVal   interface{}
		rightStyle int
	}
	kpiPairs := []kpiPair{
		{"Total Nota Transaksi", len(metricsList), st.kpiValNum, "Total Unit Terjual (Qty)", grandQty, st.kpiValNum},
		{"Penjualan Bruto (Sebelum Diskon)", grandBruto, st.kpiValNum, "Total Unit Diretur", grandReturQty, st.kpiValNum},
		{"Total Diskon / Potongan", grandDiscount, st.kpiValNum, func() string {
			if hasMethodFilter {
				return fmt.Sprintf("Total Diterima (%s)", trimmedMethodFilter)
			}
			return "Total Uang Diterima Bersih"
		}(), grandReceivedNet, st.kpiHighlight},
		{"TOTAL PENJUALAN NETTO (OMSET)", grandNetto, st.kpiHighlight, "Total Sisa Piutang (DP & Bon)", grandRemaining, st.kpiWarnNum},
		{"Estimasi DPP Penjualan (Netto / 1,11)", grandDPP, st.kpiValNum, "Total HPP / Modal Pokok", grandHPP, st.kpiValNum},
		{"Estimasi PPN Keluaran (11% Inklusif)", grandPPN, st.kpiValNum, "Estimasi Laba Kotor (Netto - HPP)", grandProfit, st.kpiHighlight},
		{"Komposisi Nota (Lunas / DP / Bon)", fmt.Sprintf("%d / %d / %d", countLunas, countDP, countBon), st.kpiValText, "Margin Laba Kotor (%)", grandMargin, st.kpiValPct},
	}

	for _, kp := range kpiPairs {
		_ = fExcel.SetCellValue(shSummary, fmt.Sprintf("A%d", row), kp.leftLabel)
		_ = fExcel.MergeCell(shSummary, fmt.Sprintf("A%d", row), fmt.Sprintf("B%d", row))
		_ = fExcel.SetCellValue(shSummary, fmt.Sprintf("C%d", row), kp.leftVal)
		_ = fExcel.MergeCell(shSummary, fmt.Sprintf("C%d", row), fmt.Sprintf("D%d", row))

		_ = fExcel.SetCellValue(shSummary, fmt.Sprintf("E%d", row), kp.rightLabel)
		_ = fExcel.MergeCell(shSummary, fmt.Sprintf("E%d", row), fmt.Sprintf("G%d", row))
		_ = fExcel.SetCellValue(shSummary, fmt.Sprintf("H%d", row), kp.rightVal)
		_ = fExcel.MergeCell(shSummary, fmt.Sprintf("H%d", row), fmt.Sprintf("I%d", row))

		_ = fExcel.SetCellStyle(shSummary, fmt.Sprintf("A%d", row), fmt.Sprintf("B%d", row), st.kpiLabel)
		_ = fExcel.SetCellStyle(shSummary, fmt.Sprintf("C%d", row), fmt.Sprintf("D%d", row), kp.leftStyle)
		_ = fExcel.SetCellStyle(shSummary, fmt.Sprintf("E%d", row), fmt.Sprintf("G%d", row), st.kpiLabel)
		_ = fExcel.SetCellStyle(shSummary, fmt.Sprintf("H%d", row), fmt.Sprintf("I%d", row), kp.rightStyle)
		_ = fExcel.SetRowHeight(shSummary, row, 20)
		row++
	}

	// Section B: Rekap per Toko / Cabang
	row++
	_ = fExcel.SetCellValue(shSummary, fmt.Sprintf("A%d", row), "B. REKAPITULASI PENJUALAN PER TOKO / CABANG")
	_ = fExcel.MergeCell(shSummary, fmt.Sprintf("A%d", row), fmt.Sprintf("I%d", row))
	_ = fExcel.SetCellStyle(shSummary, fmt.Sprintf("A%d", row), fmt.Sprintf("I%d", row), st.section)
	_ = fExcel.SetRowHeight(shSummary, row, 22)
	row++

	storeHeaders := []string{"Toko / Cabang", "Jml Nota", "Total Qty", "Penjualan Netto (Rp)", "Total HPP (Rp)", "Laba Kotor (Rp)", "Margin (%)", "Uang Diterima (Rp)", "Sisa Piutang (Rp)"}
	for i, h := range storeHeaders {
		cell, _ := excelize.CoordinatesToCellName(i+1, row)
		_ = fExcel.SetCellValue(shSummary, cell, h)
		_ = fExcel.SetCellStyle(shSummary, cell, cell, st.header)
	}
	_ = fExcel.SetRowHeight(shSummary, row, 24)
	row++

	var storeList []*storeAgg
	for _, sa := range storeMap {
		storeList = append(storeList, sa)
	}
	sort.Slice(storeList, func(i, j int) bool { return storeList[i].netto > storeList[j].netto })

	for idx, sa := range storeList {
		margin := 0.0
		if sa.netto > 0 {
			margin = sa.profit / sa.netto
		}
		txSt, qSt, nSt, pSt := st.text, st.qty, st.num, st.pct
		if idx%2 == 1 {
			txSt, qSt, nSt, pSt = st.zebraText, st.zebraQty, st.zebraNum, st.zebraPct
		}
		_ = fExcel.SetCellValue(shSummary, fmt.Sprintf("A%d", row), sa.location)
		_ = fExcel.SetCellValue(shSummary, fmt.Sprintf("B%d", row), sa.count)
		_ = fExcel.SetCellValue(shSummary, fmt.Sprintf("C%d", row), sa.qty)
		_ = fExcel.SetCellValue(shSummary, fmt.Sprintf("D%d", row), sa.netto)
		_ = fExcel.SetCellValue(shSummary, fmt.Sprintf("E%d", row), sa.hpp)
		_ = fExcel.SetCellValue(shSummary, fmt.Sprintf("F%d", row), sa.profit)
		_ = fExcel.SetCellValue(shSummary, fmt.Sprintf("G%d", row), margin)
		_ = fExcel.SetCellValue(shSummary, fmt.Sprintf("H%d", row), sa.receivedNet)
		_ = fExcel.SetCellValue(shSummary, fmt.Sprintf("I%d", row), sa.remaining)

		_ = fExcel.SetCellStyle(shSummary, fmt.Sprintf("A%d", row), fmt.Sprintf("A%d", row), txSt)
		_ = fExcel.SetCellStyle(shSummary, fmt.Sprintf("B%d", row), fmt.Sprintf("C%d", row), qSt)
		_ = fExcel.SetCellStyle(shSummary, fmt.Sprintf("D%d", row), fmt.Sprintf("F%d", row), nSt)
		_ = fExcel.SetCellStyle(shSummary, fmt.Sprintf("G%d", row), fmt.Sprintf("G%d", row), pSt)
		_ = fExcel.SetCellStyle(shSummary, fmt.Sprintf("H%d", row), fmt.Sprintf("I%d", row), nSt)
		row++
	}
	_ = fExcel.SetCellValue(shSummary, fmt.Sprintf("A%d", row), "TOTAL SEMUA TOKO")
	_ = fExcel.SetCellValue(shSummary, fmt.Sprintf("B%d", row), len(metricsList))
	_ = fExcel.SetCellValue(shSummary, fmt.Sprintf("C%d", row), grandQty)
	_ = fExcel.SetCellValue(shSummary, fmt.Sprintf("D%d", row), grandNetto)
	_ = fExcel.SetCellValue(shSummary, fmt.Sprintf("E%d", row), grandHPP)
	_ = fExcel.SetCellValue(shSummary, fmt.Sprintf("F%d", row), grandProfit)
	_ = fExcel.SetCellValue(shSummary, fmt.Sprintf("G%d", row), grandMargin)
	_ = fExcel.SetCellValue(shSummary, fmt.Sprintf("H%d", row), grandReceivedNet)
	_ = fExcel.SetCellValue(shSummary, fmt.Sprintf("I%d", row), grandRemaining)
	_ = fExcel.SetCellStyle(shSummary, fmt.Sprintf("A%d", row), fmt.Sprintf("A%d", row), st.totalLabel)
	_ = fExcel.SetCellStyle(shSummary, fmt.Sprintf("B%d", row), fmt.Sprintf("C%d", row), st.totalQty)
	_ = fExcel.SetCellStyle(shSummary, fmt.Sprintf("D%d", row), fmt.Sprintf("F%d", row), st.totalNum)
	_ = fExcel.SetCellStyle(shSummary, fmt.Sprintf("G%d", row), fmt.Sprintf("G%d", row), st.totalPct)
	_ = fExcel.SetCellStyle(shSummary, fmt.Sprintf("H%d", row), fmt.Sprintf("I%d", row), st.totalNum)
	_ = fExcel.SetRowHeight(shSummary, row, 21)
	row += 2

	// Section C: Rekap per Status Pembayaran & Shift Kasir (side by side)
	_ = fExcel.SetCellValue(shSummary, fmt.Sprintf("A%d", row), "C. REKAP PER STATUS PEMBAYARAN")
	_ = fExcel.MergeCell(shSummary, fmt.Sprintf("A%d", row), fmt.Sprintf("E%d", row))
	_ = fExcel.SetCellStyle(shSummary, fmt.Sprintf("A%d", row), fmt.Sprintf("E%d", row), st.section)

	_ = fExcel.SetCellValue(shSummary, fmt.Sprintf("F%d", row), "D. REKAP PER SHIFT KASIR")
	_ = fExcel.MergeCell(shSummary, fmt.Sprintf("F%d", row), fmt.Sprintf("I%d", row))
	_ = fExcel.SetCellStyle(shSummary, fmt.Sprintf("F%d", row), fmt.Sprintf("I%d", row), st.section)
	_ = fExcel.SetRowHeight(shSummary, row, 22)
	row++

	stHeaders := []string{"Status Bayar", "Jml Nota", "Total Netto (Rp)", "Uang Diterima (Rp)", "Sisa Piutang (Rp)"}
	for i, h := range stHeaders {
		cell, _ := excelize.CoordinatesToCellName(i+1, row)
		_ = fExcel.SetCellValue(shSummary, cell, h)
		_ = fExcel.SetCellStyle(shSummary, cell, cell, st.header)
	}
	shHeaders := []string{"Shift Kasir", "Jml Nota", "Total Netto (Rp)", "Uang Diterima (Rp)"}
	for i, h := range shHeaders {
		cell, _ := excelize.CoordinatesToCellName(6+i, row)
		_ = fExcel.SetCellValue(shSummary, cell, h)
		_ = fExcel.SetCellStyle(shSummary, cell, cell, st.header)
	}
	_ = fExcel.SetRowHeight(shSummary, row, 22)
	row++

	statusOrder := []string{"Lunas", "DP", "Bon / Utang"}
	shiftOrder := []string{"Shift 1", "Shift 2", "Belum Tutup Shift"}
	maxSideRows := len(statusOrder)
	if len(shiftOrder) > maxSideRows {
		maxSideRows = len(shiftOrder)
	}
	for i := 0; i < maxSideRows; i++ {
		if i < len(statusOrder) {
			k := statusOrder[i]
			v := statusMap[k]
			if v == nil {
				v = &statusAgg{status: k}
			}
			_ = fExcel.SetCellValue(shSummary, fmt.Sprintf("A%d", row), v.status)
			_ = fExcel.SetCellValue(shSummary, fmt.Sprintf("B%d", row), v.count)
			_ = fExcel.SetCellValue(shSummary, fmt.Sprintf("C%d", row), v.netto)
			_ = fExcel.SetCellValue(shSummary, fmt.Sprintf("D%d", row), v.paid)
			_ = fExcel.SetCellValue(shSummary, fmt.Sprintf("E%d", row), v.remaining)
			badgeSt := st.statusLunas
			if k == "DP" {
				badgeSt = st.statusDP
			} else if k == "Bon / Utang" {
				badgeSt = st.statusBon
			}
			_ = fExcel.SetCellStyle(shSummary, fmt.Sprintf("A%d", row), fmt.Sprintf("A%d", row), badgeSt)
			_ = fExcel.SetCellStyle(shSummary, fmt.Sprintf("B%d", row), fmt.Sprintf("B%d", row), st.qty)
			_ = fExcel.SetCellStyle(shSummary, fmt.Sprintf("C%d", row), fmt.Sprintf("E%d", row), st.num)
		}
		if i < len(shiftOrder) {
			k := shiftOrder[i]
			v := shiftMap[k]
			if v == nil {
				v = &shiftAgg{shift: k}
			}
			_ = fExcel.SetCellValue(shSummary, fmt.Sprintf("F%d", row), v.shift)
			_ = fExcel.SetCellValue(shSummary, fmt.Sprintf("G%d", row), v.count)
			_ = fExcel.SetCellValue(shSummary, fmt.Sprintf("H%d", row), v.netto)
			_ = fExcel.SetCellValue(shSummary, fmt.Sprintf("I%d", row), v.receivedNet)
			_ = fExcel.SetCellStyle(shSummary, fmt.Sprintf("F%d", row), fmt.Sprintf("F%d", row), st.textCenter)
			_ = fExcel.SetCellStyle(shSummary, fmt.Sprintf("G%d", row), fmt.Sprintf("G%d", row), st.qty)
			_ = fExcel.SetCellStyle(shSummary, fmt.Sprintf("H%d", row), fmt.Sprintf("I%d", row), st.num)
		}
		row++
	}

	summaryWidths := map[string]float64{
		"A": 26, "B": 13, "C": 13, "D": 21, "E": 20, "F": 20, "G": 13, "H": 21, "I": 20,
	}
	for col, w := range summaryWidths {
		_ = fExcel.SetColWidth(shSummary, col, col, w)
	}

	// =========================================================================
	// SHEET 2: REKAP PER NOTA (INVOICE LEDGER)
	// =========================================================================
	shNota := "Rekap Per Nota"
	_, _ = fExcel.NewSheet(shNota)
	_ = fExcel.SetCellValue(shNota, "A1", "REKAPITULASI PENJUALAN PER NOTA (INVOICE)")
	_ = fExcel.MergeCell(shNota, "A1", "Z1")
	_ = fExcel.SetCellStyle(shNota, "A1", "Z1", st.title)
	notaSubExtra := ""
	if hasMethodFilter {
		notaSubExtra = fmt.Sprintf(" | Filter Metode: %s (Split Payment hanya menghitung nominal %s)", trimmedMethodFilter, trimmedMethodFilter)
	}
	_ = fExcel.SetCellValue(shNota, "A2", fmt.Sprintf("Periode: %s | Toko: %s | Total: %d Nota%s | Dicetak: %s", periodeStr, locTitle, len(metricsList), notaSubExtra, printedAt))
	_ = fExcel.MergeCell(shNota, "A2", "Z2")
	_ = fExcel.SetCellStyle(shNota, "A2", "Z2", st.subtitle)

	notaHeaders := []string{
		"No", "Tanggal", "Jam", "No. Invoice", "Toko / Cabang", "Shift", "Kasir",
		"Nama Pelanggan", "No. HP", "Status Bayar", "Metode Pembayaran",
		"Jml Item", "Total Qty", "Qty Retur",
		"Bruto (Rp)", "Diskon (Rp)", "Total Netto (Rp)", "DPP (Rp)", "PPN 11% (Rp)",
		"Total HPP (Rp)", "Laba Kotor (Rp)", "Margin (%)",
		func() string {
			if hasMethodFilter {
				return fmt.Sprintf("Dibayar %s (Rp)", trimmedMethodFilter)
			}
			return "Dibayar (Rp)"
		}(), "Kembalian (Rp)", func() string {
			if hasMethodFilter {
				return fmt.Sprintf("Diterima %s (Rp)", trimmedMethodFilter)
			}
			return "Diterima Bersih (Rp)"
		}(), "Sisa Piutang (Rp)",
	}
	for i, h := range notaHeaders {
		cell, _ := excelize.CoordinatesToCellName(i+1, 4)
		_ = fExcel.SetCellValue(shNota, cell, h)
		_ = fExcel.SetCellStyle(shNota, cell, cell, st.header)
	}
	_ = fExcel.SetRowHeight(shNota, 4, 26)

	notaRow := 5
	for idx, m := range metricsList {
		txSt, cSt, qSt, nSt, pSt := st.text, st.textCenter, st.qty, st.num, st.pct
		if idx%2 == 1 {
			txSt, cSt, qSt, nSt, pSt = st.zebraText, st.zebraCenter, st.zebraQty, st.zebraNum, st.zebraPct
		}
		stBadge := st.statusLunas
		if m.statusLabel == "DP" {
			stBadge = st.statusDP
		} else if m.statusLabel == "Bon / Utang" {
			stBadge = st.statusBon
		}

		vals := []interface{}{
			idx + 1,
			m.group.CreatedAt.Format("2006-01-02"),
			m.group.CreatedAt.Format("15:04:05"),
			m.group.Invoice,
			m.group.Location,
			m.shiftLabel,
			m.cashierName,
			m.customerName,
			m.customerPhone,
			m.statusLabel,
			m.displayMethod,
			len(m.group.Items),
			m.group.TotalQty,
			m.group.TotalReturnedQty,
			m.bruto,
			m.discount,
			m.netto,
			m.dpp,
			m.ppn,
			m.hpp,
			m.grossProfit,
			m.marginPct,
			m.paidAmount,
			m.changeAmount,
			m.receivedNet,
			m.remaining,
		}
		for c, v := range vals {
			cell, _ := excelize.CoordinatesToCellName(c+1, notaRow)
			_ = fExcel.SetCellValue(shNota, cell, v)
		}
		_ = fExcel.SetCellStyle(shNota, fmt.Sprintf("A%d", notaRow), fmt.Sprintf("C%d", notaRow), cSt)
		_ = fExcel.SetCellStyle(shNota, fmt.Sprintf("D%d", notaRow), fmt.Sprintf("E%d", notaRow), txSt)
		_ = fExcel.SetCellStyle(shNota, fmt.Sprintf("F%d", notaRow), fmt.Sprintf("F%d", notaRow), cSt)
		_ = fExcel.SetCellStyle(shNota, fmt.Sprintf("G%d", notaRow), fmt.Sprintf("I%d", notaRow), txSt)
		_ = fExcel.SetCellStyle(shNota, fmt.Sprintf("J%d", notaRow), fmt.Sprintf("J%d", notaRow), stBadge)
		_ = fExcel.SetCellStyle(shNota, fmt.Sprintf("K%d", notaRow), fmt.Sprintf("K%d", notaRow), txSt)
		_ = fExcel.SetCellStyle(shNota, fmt.Sprintf("L%d", notaRow), fmt.Sprintf("N%d", notaRow), qSt)
		_ = fExcel.SetCellStyle(shNota, fmt.Sprintf("O%d", notaRow), fmt.Sprintf("U%d", notaRow), nSt)
		_ = fExcel.SetCellStyle(shNota, fmt.Sprintf("V%d", notaRow), fmt.Sprintf("V%d", notaRow), pSt)
		_ = fExcel.SetCellStyle(shNota, fmt.Sprintf("W%d", notaRow), fmt.Sprintf("Z%d", notaRow), nSt)
		notaRow++
	}

	// Grand total row on Sheet 2
	_ = fExcel.SetCellValue(shNota, fmt.Sprintf("A%d", notaRow), fmt.Sprintf("TOTAL (%d NOTA)", len(metricsList)))
	_ = fExcel.MergeCell(shNota, fmt.Sprintf("A%d", notaRow), fmt.Sprintf("K%d", notaRow))
	_ = fExcel.SetCellValue(shNota, fmt.Sprintf("L%d", notaRow), len(sales))
	_ = fExcel.SetCellValue(shNota, fmt.Sprintf("M%d", notaRow), grandQty)
	_ = fExcel.SetCellValue(shNota, fmt.Sprintf("N%d", notaRow), grandReturQty)
	_ = fExcel.SetCellValue(shNota, fmt.Sprintf("O%d", notaRow), grandBruto)
	_ = fExcel.SetCellValue(shNota, fmt.Sprintf("P%d", notaRow), grandDiscount)
	_ = fExcel.SetCellValue(shNota, fmt.Sprintf("Q%d", notaRow), grandNetto)
	_ = fExcel.SetCellValue(shNota, fmt.Sprintf("R%d", notaRow), grandDPP)
	_ = fExcel.SetCellValue(shNota, fmt.Sprintf("S%d", notaRow), grandPPN)
	_ = fExcel.SetCellValue(shNota, fmt.Sprintf("T%d", notaRow), grandHPP)
	_ = fExcel.SetCellValue(shNota, fmt.Sprintf("U%d", notaRow), grandProfit)
	_ = fExcel.SetCellValue(shNota, fmt.Sprintf("V%d", notaRow), grandMargin)
	_ = fExcel.SetCellValue(shNota, fmt.Sprintf("W%d", notaRow), grandPaid)
	_ = fExcel.SetCellValue(shNota, fmt.Sprintf("X%d", notaRow), grandChange)
	_ = fExcel.SetCellValue(shNota, fmt.Sprintf("Y%d", notaRow), grandReceivedNet)
	_ = fExcel.SetCellValue(shNota, fmt.Sprintf("Z%d", notaRow), grandRemaining)

	_ = fExcel.SetCellStyle(shNota, fmt.Sprintf("A%d", notaRow), fmt.Sprintf("K%d", notaRow), st.totalLabel)
	_ = fExcel.SetCellStyle(shNota, fmt.Sprintf("L%d", notaRow), fmt.Sprintf("N%d", notaRow), st.totalQty)
	_ = fExcel.SetCellStyle(shNota, fmt.Sprintf("O%d", notaRow), fmt.Sprintf("U%d", notaRow), st.totalNum)
	_ = fExcel.SetCellStyle(shNota, fmt.Sprintf("V%d", notaRow), fmt.Sprintf("V%d", notaRow), st.totalPct)
	_ = fExcel.SetCellStyle(shNota, fmt.Sprintf("W%d", notaRow), fmt.Sprintf("Z%d", notaRow), st.totalNum)
	_ = fExcel.SetRowHeight(shNota, notaRow, 22)

	_ = fExcel.AutoFilter(shNota, fmt.Sprintf("A4:Z%d", maxInt(4, notaRow-1)), nil)
	_ = fExcel.SetPanes(shNota, &excelize.Panes{Freeze: true, Split: false, XSplit: 4, YSplit: 4, TopLeftCell: "E5", ActivePane: "bottomRight"})

	notaWidths := map[string]float64{
		"A": 6, "B": 12, "C": 10, "D": 24, "E": 16, "F": 17, "G": 16,
		"H": 20, "I": 15, "J": 14, "K": 24, "L": 9, "M": 10, "N": 10,
		"O": 16, "P": 14, "Q": 17, "R": 16, "S": 15, "T": 16, "U": 16, "V": 11,
		"W": 16, "X": 14, "Y": 17, "Z": 16,
	}
	for col, w := range notaWidths {
		_ = fExcel.SetColWidth(shNota, col, col, w)
	}

	// =========================================================================
	// SHEET 3: DETAIL ITEM PENJUALAN (LINE-ITEM BREAKDOWN)
	// =========================================================================
	shItems := "Detail Item Penjualan"
	_, _ = fExcel.NewSheet(shItems)
	_ = fExcel.SetCellValue(shItems, "A1", "DETAIL RINCIAN ITEM PENJUALAN (PER PRODUK)")
	_ = fExcel.MergeCell(shItems, "A1", "V1")
	_ = fExcel.SetCellStyle(shItems, "A1", "V1", st.title)
	_ = fExcel.SetCellValue(shItems, "A2", fmt.Sprintf("Periode: %s | Toko: %s | Total: %d Baris Item | Dicetak: %s", periodeStr, locTitle, len(sales), printedAt))
	_ = fExcel.MergeCell(shItems, "A2", "V2")
	_ = fExcel.SetCellStyle(shItems, "A2", "V2", st.subtitle)

	itemHeaders := []string{
		"No", "Tanggal", "No. Invoice", "Toko", "Shift", "Kasir", "Pelanggan", "Status", "Metode Bayar",
		"Kode Produk", "Nama Produk", "Kategori", "Brand",
		"Qty", "Qty Retur", "HPP Satuan (Rp)", "Harga Jual (Rp)", "Diskon (Rp)",
		"Subtotal Netto (Rp)", "Total HPP (Rp)", "Laba Kotor (Rp)", "Margin (%)",
	}
	for i, h := range itemHeaders {
		cell, _ := excelize.CoordinatesToCellName(i+1, 4)
		_ = fExcel.SetCellValue(shItems, cell, h)
		_ = fExcel.SetCellStyle(shItems, cell, cell, st.header)
	}
	_ = fExcel.SetRowHeight(shItems, 4, 26)

	itemRow := 5
	itemNo := 0
	var itemTotalQty, itemTotalRetur, itemTotalDisc, itemTotalNetto, itemTotalHPP, itemTotalProfit float64
	for _, m := range metricsList {
		for _, it := range m.group.Items {
			itemNo++
			txSt, cSt, qSt, nSt, pSt := st.text, st.textCenter, st.qty, st.num, st.pct
			if itemNo%2 == 0 {
				txSt, cSt, qSt, nSt, pSt = st.zebraText, st.zebraCenter, st.zebraQty, st.zebraNum, st.zebraPct
			}

			pCode := strings.TrimSpace(it.Product.Kode)
			if pCode == "" {
				pCode = "-"
			}
			pName := strings.TrimSpace(it.Product.Nama)
			if pName == "" {
				pName = fmt.Sprintf("Produk #%d", it.ProductID)
			}
			catName := strings.TrimSpace(it.Product.Category.Name)
			if catName == "" {
				catName = "-"
			}
			brandName := strings.TrimSpace(it.Product.Brand.Name)
			if brandName == "" {
				brandName = "-"
			}

			costUnit := it.HBeli
			if costUnit <= 0 && it.Product.HBeli > 0 {
				costUnit = it.Product.HBeli
			}
			lineHPP := costUnit * it.Qty
			lineNetto := it.TotalNetto
			lineProfit := lineNetto - lineHPP
			lineMargin := 0.0
			if lineNetto > 0 {
				lineMargin = lineProfit / lineNetto
			}

			itemTotalQty += it.Qty
			itemTotalRetur += it.ReturnedQty
			itemTotalDisc += it.Discount
			itemTotalNetto += lineNetto
			itemTotalHPP += lineHPP
			itemTotalProfit += lineProfit

			vals := []interface{}{
				itemNo,
				m.group.CreatedAt.Format("2006-01-02 15:04"),
				m.group.Invoice,
				m.group.Location,
				m.shiftLabel,
				m.cashierName,
				m.customerName,
				m.statusLabel,
				m.group.PaymentMethod,
				pCode,
				pName,
				catName,
				brandName,
				it.Qty,
				it.ReturnedQty,
				costUnit,
				it.HJual,
				it.Discount,
				lineNetto,
				lineHPP,
				lineProfit,
				lineMargin,
			}
			for c, v := range vals {
				cell, _ := excelize.CoordinatesToCellName(c+1, itemRow)
				_ = fExcel.SetCellValue(shItems, cell, v)
			}
			_ = fExcel.SetCellStyle(shItems, fmt.Sprintf("A%d", itemRow), fmt.Sprintf("B%d", itemRow), cSt)
			_ = fExcel.SetCellStyle(shItems, fmt.Sprintf("C%d", itemRow), fmt.Sprintf("D%d", itemRow), txSt)
			_ = fExcel.SetCellStyle(shItems, fmt.Sprintf("E%d", itemRow), fmt.Sprintf("E%d", itemRow), cSt)
			_ = fExcel.SetCellStyle(shItems, fmt.Sprintf("F%d", itemRow), fmt.Sprintf("M%d", itemRow), txSt)
			_ = fExcel.SetCellStyle(shItems, fmt.Sprintf("N%d", itemRow), fmt.Sprintf("O%d", itemRow), qSt)
			_ = fExcel.SetCellStyle(shItems, fmt.Sprintf("P%d", itemRow), fmt.Sprintf("U%d", itemRow), nSt)
			_ = fExcel.SetCellStyle(shItems, fmt.Sprintf("V%d", itemRow), fmt.Sprintf("V%d", itemRow), pSt)
			itemRow++
		}
	}

	itemGrandMargin := 0.0
	if itemTotalNetto > 0 {
		itemGrandMargin = itemTotalProfit / itemTotalNetto
	}
	_ = fExcel.SetCellValue(shItems, fmt.Sprintf("A%d", itemRow), fmt.Sprintf("TOTAL (%d BARIS ITEM)", itemNo))
	_ = fExcel.MergeCell(shItems, fmt.Sprintf("A%d", itemRow), fmt.Sprintf("M%d", itemRow))
	_ = fExcel.SetCellValue(shItems, fmt.Sprintf("N%d", itemRow), itemTotalQty)
	_ = fExcel.SetCellValue(shItems, fmt.Sprintf("O%d", itemRow), itemTotalRetur)
	_ = fExcel.SetCellValue(shItems, fmt.Sprintf("R%d", itemRow), itemTotalDisc)
	_ = fExcel.SetCellValue(shItems, fmt.Sprintf("S%d", itemRow), itemTotalNetto)
	_ = fExcel.SetCellValue(shItems, fmt.Sprintf("T%d", itemRow), itemTotalHPP)
	_ = fExcel.SetCellValue(shItems, fmt.Sprintf("U%d", itemRow), itemTotalProfit)
	_ = fExcel.SetCellValue(shItems, fmt.Sprintf("V%d", itemRow), itemGrandMargin)

	_ = fExcel.SetCellStyle(shItems, fmt.Sprintf("A%d", itemRow), fmt.Sprintf("M%d", itemRow), st.totalLabel)
	_ = fExcel.SetCellStyle(shItems, fmt.Sprintf("N%d", itemRow), fmt.Sprintf("O%d", itemRow), st.totalQty)
	_ = fExcel.SetCellStyle(shItems, fmt.Sprintf("P%d", itemRow), fmt.Sprintf("U%d", itemRow), st.totalNum)
	_ = fExcel.SetCellStyle(shItems, fmt.Sprintf("V%d", itemRow), fmt.Sprintf("V%d", itemRow), st.totalPct)
	_ = fExcel.SetRowHeight(shItems, itemRow, 22)

	_ = fExcel.AutoFilter(shItems, fmt.Sprintf("A4:V%d", maxInt(4, itemRow-1)), nil)
	_ = fExcel.SetPanes(shItems, &excelize.Panes{Freeze: true, Split: false, XSplit: 3, YSplit: 4, TopLeftCell: "D5", ActivePane: "bottomRight"})

	itemWidths := map[string]float64{
		"A": 6, "B": 17, "C": 24, "D": 15, "E": 17, "F": 15, "G": 18, "H": 13, "I": 22,
		"J": 16, "K": 34, "L": 16, "M": 15, "N": 8, "O": 10,
		"P": 15, "Q": 15, "R": 13, "S": 17, "T": 16, "U": 16, "V": 11,
	}
	for col, w := range itemWidths {
		_ = fExcel.SetColWidth(shItems, col, col, w)
	}

	// =========================================================================
	// SHEET 4: REKAP METODE BAYAR & MAPPING AKUN COA
	// =========================================================================
	shPay := "Rekap Metode Bayar"
	_, _ = fExcel.NewSheet(shPay)
	_ = fExcel.SetCellValue(shPay, "A1", "REKAPITULASI METODE PEMBAYARAN & REKONSILIASI AKUN COA")
	_ = fExcel.MergeCell(shPay, "A1", "G1")
	_ = fExcel.SetCellStyle(shPay, "A1", "G1", st.title)
	_ = fExcel.SetCellValue(shPay, "A2", fmt.Sprintf("Periode: %s | Toko: %s | Panduan Rekonsiliasi Kas, Rekening Bank, EDC, Transfer & Leasing", periodeStr, locTitle))
	_ = fExcel.MergeCell(shPay, "A2", "G2")
	_ = fExcel.SetCellStyle(shPay, "A2", "G2", st.subtitle)

	payRow := 4
	_ = fExcel.SetCellValue(shPay, fmt.Sprintf("A%d", payRow), "A. RINGKASAN PER METODE PEMBAYARAN & AKUN COA TUJUAN")
	_ = fExcel.MergeCell(shPay, fmt.Sprintf("A%d", payRow), fmt.Sprintf("G%d", payRow))
	_ = fExcel.SetCellStyle(shPay, fmt.Sprintf("A%d", payRow), fmt.Sprintf("G%d", payRow), st.section)
	_ = fExcel.SetRowHeight(shPay, payRow, 22)
	payRow++

	payHeaders := []string{"Metode Pembayaran", "Akun COA Tujuan", "Jml Pembayaran", "Nominal Bruto (Rp)", "Kembalian Tunai (Rp)", "Penerimaan Bersih (Rp)", "Porsi (%)"}
	for i, h := range payHeaders {
		cell, _ := excelize.CoordinatesToCellName(i+1, payRow)
		_ = fExcel.SetCellValue(shPay, cell, h)
		_ = fExcel.SetCellStyle(shPay, cell, cell, st.header)
	}
	_ = fExcel.SetRowHeight(shPay, payRow, 24)
	payRow++

	var payList []*paymentAgg
	var totalPayBruto, totalPayDed, totalPayNet float64
	var totalPayCount int
	for _, pa := range paymentMap {
		payList = append(payList, pa)
		totalPayCount += pa.count
		totalPayBruto += pa.bruto
		totalPayDed += pa.changeDed
		totalPayNet += pa.netReceived
	}
	sort.Slice(payList, func(i, j int) bool { return payList[i].netReceived > payList[j].netReceived })

	for idx, pa := range payList {
		txSt, qSt, nSt, pSt := st.text, st.qty, st.num, st.pct
		if idx%2 == 1 {
			txSt, qSt, nSt, pSt = st.zebraText, st.zebraQty, st.zebraNum, st.zebraPct
		}
		share := 0.0
		if totalPayNet > 0 {
			share = pa.netReceived / totalPayNet
		}
		_ = fExcel.SetCellValue(shPay, fmt.Sprintf("A%d", payRow), pa.method)
		_ = fExcel.SetCellValue(shPay, fmt.Sprintf("B%d", payRow), pa.coa)
		_ = fExcel.SetCellValue(shPay, fmt.Sprintf("C%d", payRow), pa.count)
		_ = fExcel.SetCellValue(shPay, fmt.Sprintf("D%d", payRow), pa.bruto)
		_ = fExcel.SetCellValue(shPay, fmt.Sprintf("E%d", payRow), pa.changeDed)
		_ = fExcel.SetCellValue(shPay, fmt.Sprintf("F%d", payRow), pa.netReceived)
		_ = fExcel.SetCellValue(shPay, fmt.Sprintf("G%d", payRow), share)

		_ = fExcel.SetCellStyle(shPay, fmt.Sprintf("A%d", payRow), fmt.Sprintf("B%d", payRow), txSt)
		_ = fExcel.SetCellStyle(shPay, fmt.Sprintf("C%d", payRow), fmt.Sprintf("C%d", payRow), qSt)
		_ = fExcel.SetCellStyle(shPay, fmt.Sprintf("D%d", payRow), fmt.Sprintf("F%d", payRow), nSt)
		_ = fExcel.SetCellStyle(shPay, fmt.Sprintf("G%d", payRow), fmt.Sprintf("G%d", payRow), pSt)
		payRow++
	}
	_ = fExcel.SetCellValue(shPay, fmt.Sprintf("A%d", payRow), "TOTAL PENERIMAAN PEMBAYARAN")
	_ = fExcel.MergeCell(shPay, fmt.Sprintf("A%d", payRow), fmt.Sprintf("B%d", payRow))
	_ = fExcel.SetCellValue(shPay, fmt.Sprintf("C%d", payRow), totalPayCount)
	_ = fExcel.SetCellValue(shPay, fmt.Sprintf("D%d", payRow), totalPayBruto)
	_ = fExcel.SetCellValue(shPay, fmt.Sprintf("E%d", payRow), totalPayDed)
	_ = fExcel.SetCellValue(shPay, fmt.Sprintf("F%d", payRow), totalPayNet)
	_ = fExcel.SetCellValue(shPay, fmt.Sprintf("G%d", payRow), 1.0)
	_ = fExcel.SetCellStyle(shPay, fmt.Sprintf("A%d", payRow), fmt.Sprintf("B%d", payRow), st.totalLabel)
	_ = fExcel.SetCellStyle(shPay, fmt.Sprintf("C%d", payRow), fmt.Sprintf("C%d", payRow), st.totalQty)
	_ = fExcel.SetCellStyle(shPay, fmt.Sprintf("D%d", payRow), fmt.Sprintf("F%d", payRow), st.totalNum)
	_ = fExcel.SetCellStyle(shPay, fmt.Sprintf("G%d", payRow), fmt.Sprintf("G%d", payRow), st.totalPct)
	_ = fExcel.SetRowHeight(shPay, payRow, 22)
	payRow += 2

	// Table B: Per Toko x Metode Bayar
	_ = fExcel.SetCellValue(shPay, fmt.Sprintf("A%d", payRow), "B. RINCIAN METODE PEMBAYARAN PER TOKO / CABANG")
	_ = fExcel.MergeCell(shPay, fmt.Sprintf("A%d", payRow), fmt.Sprintf("G%d", payRow))
	_ = fExcel.SetCellStyle(shPay, fmt.Sprintf("A%d", payRow), fmt.Sprintf("G%d", payRow), st.section)
	_ = fExcel.SetRowHeight(shPay, payRow, 22)
	payRow++

	spHeaders := []string{"Toko / Cabang", "Metode Pembayaran", "Akun COA Tujuan", "Jml Pembayaran", "Penerimaan Bersih (Rp)"}
	for i, h := range spHeaders {
		cell, _ := excelize.CoordinatesToCellName(i+1, payRow)
		_ = fExcel.SetCellValue(shPay, cell, h)
		_ = fExcel.SetCellStyle(shPay, cell, cell, st.header)
	}
	_ = fExcel.SetRowHeight(shPay, payRow, 24)
	payRow++

	var spList []*storePayAgg
	for _, spa := range storePayMap {
		spList = append(spList, spa)
	}
	sort.Slice(spList, func(i, j int) bool {
		if spList[i].location == spList[j].location {
			return spList[i].netReceived > spList[j].netReceived
		}
		return spList[i].location < spList[j].location
	})
	for idx, spa := range spList {
		txSt, qSt, nSt := st.text, st.qty, st.num
		if idx%2 == 1 {
			txSt, qSt, nSt = st.zebraText, st.zebraQty, st.zebraNum
		}
		_ = fExcel.SetCellValue(shPay, fmt.Sprintf("A%d", payRow), spa.location)
		_ = fExcel.SetCellValue(shPay, fmt.Sprintf("B%d", payRow), spa.method)
		_ = fExcel.SetCellValue(shPay, fmt.Sprintf("C%d", payRow), spa.coa)
		_ = fExcel.SetCellValue(shPay, fmt.Sprintf("D%d", payRow), spa.count)
		_ = fExcel.SetCellValue(shPay, fmt.Sprintf("E%d", payRow), spa.netReceived)

		_ = fExcel.SetCellStyle(shPay, fmt.Sprintf("A%d", payRow), fmt.Sprintf("C%d", payRow), txSt)
		_ = fExcel.SetCellStyle(shPay, fmt.Sprintf("D%d", payRow), fmt.Sprintf("D%d", payRow), qSt)
		_ = fExcel.SetCellStyle(shPay, fmt.Sprintf("E%d", payRow), fmt.Sprintf("E%d", payRow), nSt)
		payRow++
	}

	payWidths := map[string]float64{"A": 26, "B": 30, "C": 26, "D": 20, "E": 22, "F": 22, "G": 13}
	for col, w := range payWidths {
		_ = fExcel.SetColWidth(shPay, col, col, w)
	}

	// =========================================================================
	// SHEET 5: REKAP HARIAN
	// =========================================================================
	shDaily := "Rekap Harian"
	_, _ = fExcel.NewSheet(shDaily)
	_ = fExcel.SetCellValue(shDaily, "A1", "REKAPITULASI PENJUALAN HARIAN")
	_ = fExcel.MergeCell(shDaily, "A1", "L1")
	_ = fExcel.SetCellStyle(shDaily, "A1", "L1", st.title)
	_ = fExcel.SetCellValue(shDaily, "A2", fmt.Sprintf("Periode: %s | Toko: %s | Ringkasan Omset, Pajak, HPP, Laba & Komposisi Kas per Hari", periodeStr, locTitle))
	_ = fExcel.MergeCell(shDaily, "A2", "L2")
	_ = fExcel.SetCellStyle(shDaily, "A2", "L2", st.subtitle)

	dailyHeaders := []string{
		"Tanggal", "Jml Nota", "Total Qty", "Penjualan Netto (Rp)", "DPP (Rp)", "PPN 11% (Rp)",
		"Total HPP (Rp)", "Laba Kotor (Rp)", "Margin (%)", "Tunai Bersih (Rp)", "Non-Tunai / Bank / Leasing (Rp)", "Sisa Piutang (Rp)",
	}
	for i, h := range dailyHeaders {
		cell, _ := excelize.CoordinatesToCellName(i+1, 4)
		_ = fExcel.SetCellValue(shDaily, cell, h)
		_ = fExcel.SetCellStyle(shDaily, cell, cell, st.header)
	}
	_ = fExcel.SetRowHeight(shDaily, 4, 26)

	var dailyList []*dailyAgg
	for _, da := range dailyMap {
		dailyList = append(dailyList, da)
	}
	sort.Slice(dailyList, func(i, j int) bool { return dailyList[i].date < dailyList[j].date })

	dRow := 5
	var sumCashDaily, sumNonCashDaily float64
	for idx, da := range dailyList {
		cSt, qSt, nSt, pSt := st.textCenter, st.qty, st.num, st.pct
		if idx%2 == 1 {
			cSt, qSt, nSt, pSt = st.zebraCenter, st.zebraQty, st.zebraNum, st.zebraPct
		}
		margin := 0.0
		if da.netto > 0 {
			margin = da.profit / da.netto
		}
		sumCashDaily += da.cashNet
		sumNonCashDaily += da.nonCashNet

		_ = fExcel.SetCellValue(shDaily, fmt.Sprintf("A%d", dRow), da.date)
		_ = fExcel.SetCellValue(shDaily, fmt.Sprintf("B%d", dRow), da.count)
		_ = fExcel.SetCellValue(shDaily, fmt.Sprintf("C%d", dRow), da.qty)
		_ = fExcel.SetCellValue(shDaily, fmt.Sprintf("D%d", dRow), da.netto)
		_ = fExcel.SetCellValue(shDaily, fmt.Sprintf("E%d", dRow), da.dpp)
		_ = fExcel.SetCellValue(shDaily, fmt.Sprintf("F%d", dRow), da.ppn)
		_ = fExcel.SetCellValue(shDaily, fmt.Sprintf("G%d", dRow), da.hpp)
		_ = fExcel.SetCellValue(shDaily, fmt.Sprintf("H%d", dRow), da.profit)
		_ = fExcel.SetCellValue(shDaily, fmt.Sprintf("I%d", dRow), margin)
		_ = fExcel.SetCellValue(shDaily, fmt.Sprintf("J%d", dRow), da.cashNet)
		_ = fExcel.SetCellValue(shDaily, fmt.Sprintf("K%d", dRow), da.nonCashNet)
		_ = fExcel.SetCellValue(shDaily, fmt.Sprintf("L%d", dRow), da.remaining)

		_ = fExcel.SetCellStyle(shDaily, fmt.Sprintf("A%d", dRow), fmt.Sprintf("A%d", dRow), cSt)
		_ = fExcel.SetCellStyle(shDaily, fmt.Sprintf("B%d", dRow), fmt.Sprintf("C%d", dRow), qSt)
		_ = fExcel.SetCellStyle(shDaily, fmt.Sprintf("D%d", dRow), fmt.Sprintf("H%d", dRow), nSt)
		_ = fExcel.SetCellStyle(shDaily, fmt.Sprintf("I%d", dRow), fmt.Sprintf("I%d", dRow), pSt)
		_ = fExcel.SetCellStyle(shDaily, fmt.Sprintf("J%d", dRow), fmt.Sprintf("L%d", dRow), nSt)
		dRow++
	}
	_ = fExcel.SetCellValue(shDaily, fmt.Sprintf("A%d", dRow), fmt.Sprintf("TOTAL (%d HARI)", len(dailyList)))
	_ = fExcel.SetCellValue(shDaily, fmt.Sprintf("B%d", dRow), len(metricsList))
	_ = fExcel.SetCellValue(shDaily, fmt.Sprintf("C%d", dRow), grandQty)
	_ = fExcel.SetCellValue(shDaily, fmt.Sprintf("D%d", dRow), grandNetto)
	_ = fExcel.SetCellValue(shDaily, fmt.Sprintf("E%d", dRow), grandDPP)
	_ = fExcel.SetCellValue(shDaily, fmt.Sprintf("F%d", dRow), grandPPN)
	_ = fExcel.SetCellValue(shDaily, fmt.Sprintf("G%d", dRow), grandHPP)
	_ = fExcel.SetCellValue(shDaily, fmt.Sprintf("H%d", dRow), grandProfit)
	_ = fExcel.SetCellValue(shDaily, fmt.Sprintf("I%d", dRow), grandMargin)
	_ = fExcel.SetCellValue(shDaily, fmt.Sprintf("J%d", dRow), sumCashDaily)
	_ = fExcel.SetCellValue(shDaily, fmt.Sprintf("K%d", dRow), sumNonCashDaily)
	_ = fExcel.SetCellValue(shDaily, fmt.Sprintf("L%d", dRow), grandRemaining)

	_ = fExcel.SetCellStyle(shDaily, fmt.Sprintf("A%d", dRow), fmt.Sprintf("A%d", dRow), st.totalLabel)
	_ = fExcel.SetCellStyle(shDaily, fmt.Sprintf("B%d", dRow), fmt.Sprintf("C%d", dRow), st.totalQty)
	_ = fExcel.SetCellStyle(shDaily, fmt.Sprintf("D%d", dRow), fmt.Sprintf("H%d", dRow), st.totalNum)
	_ = fExcel.SetCellStyle(shDaily, fmt.Sprintf("I%d", dRow), fmt.Sprintf("I%d", dRow), st.totalPct)
	_ = fExcel.SetCellStyle(shDaily, fmt.Sprintf("J%d", dRow), fmt.Sprintf("L%d", dRow), st.totalNum)
	_ = fExcel.SetRowHeight(shDaily, dRow, 22)

	_ = fExcel.AutoFilter(shDaily, fmt.Sprintf("A4:L%d", maxInt(4, dRow-1)), nil)
	_ = fExcel.SetPanes(shDaily, &excelize.Panes{Freeze: true, Split: false, XSplit: 1, YSplit: 4, TopLeftCell: "B5", ActivePane: "bottomRight"})

	dailyWidths := map[string]float64{
		"A": 14, "B": 11, "C": 11, "D": 20, "E": 18, "F": 16,
		"G": 18, "H": 18, "I": 11, "J": 19, "K": 26, "L": 18,
	}
	for col, w := range dailyWidths {
		_ = fExcel.SetColWidth(shDaily, col, col, w)
	}

	// =========================================================================
	// SHEET 6: PIUTANG DP & BON
	// =========================================================================
	shAR := "Piutang DP & Bon"
	_, _ = fExcel.NewSheet(shAR)
	_ = fExcel.SetCellValue(shAR, "A1", "DAFTAR TRANSAKSI PIUTANG (DP & BON / UTANG)")
	_ = fExcel.MergeCell(shAR, "A1", "N1")
	_ = fExcel.SetCellStyle(shAR, "A1", "N1", st.title)
	_ = fExcel.SetCellValue(shAR, "A2", fmt.Sprintf("Periode: %s | Toko: %s | Daftar Lengkap Pelanggan dengan Transaksi DP atau Bon", periodeStr, locTitle))
	_ = fExcel.MergeCell(shAR, "A2", "N2")
	_ = fExcel.SetCellStyle(shAR, "A2", "N2", st.subtitle)

	arHeaders := []string{
		"No", "Tanggal", "No. Invoice", "Toko", "Jenis",
		"Nama Pelanggan", "No. HP", "No. KTP", "Alamat", "Kasir",
		"Total Tagihan (Rp)", "Sudah Dibayar (Rp)", "Sisa Piutang (Rp)", "Metode Bayar",
	}
	for i, h := range arHeaders {
		cell, _ := excelize.CoordinatesToCellName(i+1, 4)
		_ = fExcel.SetCellValue(shAR, cell, h)
		_ = fExcel.SetCellStyle(shAR, cell, cell, st.header)
	}
	_ = fExcel.SetRowHeight(shAR, 4, 26)

	arRow := 5
	arNo := 0
	var arTotalBill, arTotalPaid, arTotalRemain float64
	for _, m := range metricsList {
		if m.statusLabel != "DP" && m.statusLabel != "Bon / Utang" && m.remaining <= 0 {
			continue
		}
		arNo++
		txSt, cSt, nSt := st.text, st.textCenter, st.num
		if arNo%2 == 0 {
			txSt, cSt, nSt = st.zebraText, st.zebraCenter, st.zebraNum
		}
		badge := st.statusDP
		if m.statusLabel == "Bon / Utang" {
			badge = st.statusBon
		}

		arTotalBill += m.netto
		arTotalPaid += m.receivedNet
		arTotalRemain += m.remaining

		vals := []interface{}{
			arNo,
			m.group.CreatedAt.Format("2006-01-02 15:04"),
			m.group.Invoice,
			m.group.Location,
			m.statusLabel,
			m.customerName,
			m.customerPhone,
			m.customerKTP,
			m.customerAddress,
			m.cashierName,
			m.netto,
			m.receivedNet,
			m.remaining,
			m.group.PaymentMethod,
		}
		for c, v := range vals {
			cell, _ := excelize.CoordinatesToCellName(c+1, arRow)
			_ = fExcel.SetCellValue(shAR, cell, v)
		}
		_ = fExcel.SetCellStyle(shAR, fmt.Sprintf("A%d", arRow), fmt.Sprintf("B%d", arRow), cSt)
		_ = fExcel.SetCellStyle(shAR, fmt.Sprintf("C%d", arRow), fmt.Sprintf("D%d", arRow), txSt)
		_ = fExcel.SetCellStyle(shAR, fmt.Sprintf("E%d", arRow), fmt.Sprintf("E%d", arRow), badge)
		_ = fExcel.SetCellStyle(shAR, fmt.Sprintf("F%d", arRow), fmt.Sprintf("J%d", arRow), txSt)
		_ = fExcel.SetCellStyle(shAR, fmt.Sprintf("K%d", arRow), fmt.Sprintf("M%d", arRow), nSt)
		_ = fExcel.SetCellStyle(shAR, fmt.Sprintf("N%d", arRow), fmt.Sprintf("N%d", arRow), txSt)
		arRow++
	}

	if arNo == 0 {
		_ = fExcel.SetCellValue(shAR, "A5", "Tidak ada transaksi DP atau Bon / Utang pada periode dan filter yang dipilih.")
		_ = fExcel.MergeCell(shAR, "A5", "N5")
		_ = fExcel.SetCellStyle(shAR, "A5", "N5", st.subtitle)
		arRow = 6
	} else {
		_ = fExcel.SetCellValue(shAR, fmt.Sprintf("A%d", arRow), fmt.Sprintf("TOTAL PIUTANG (%d NOTA)", arNo))
		_ = fExcel.MergeCell(shAR, fmt.Sprintf("A%d", arRow), fmt.Sprintf("J%d", arRow))
		_ = fExcel.SetCellValue(shAR, fmt.Sprintf("K%d", arRow), arTotalBill)
		_ = fExcel.SetCellValue(shAR, fmt.Sprintf("L%d", arRow), arTotalPaid)
		_ = fExcel.SetCellValue(shAR, fmt.Sprintf("M%d", arRow), arTotalRemain)
		_ = fExcel.SetCellStyle(shAR, fmt.Sprintf("A%d", arRow), fmt.Sprintf("J%d", arRow), st.totalLabel)
		_ = fExcel.SetCellStyle(shAR, fmt.Sprintf("K%d", arRow), fmt.Sprintf("M%d", arRow), st.totalNum)
		_ = fExcel.SetCellStyle(shAR, fmt.Sprintf("N%d", arRow), fmt.Sprintf("N%d", arRow), st.totalLabel)
		_ = fExcel.SetRowHeight(shAR, arRow, 22)
		_ = fExcel.AutoFilter(shAR, fmt.Sprintf("A4:N%d", arRow-1), nil)
	}
	_ = fExcel.SetPanes(shAR, &excelize.Panes{Freeze: true, Split: false, XSplit: 3, YSplit: 4, TopLeftCell: "D5", ActivePane: "bottomRight"})

	arWidths := map[string]float64{
		"A": 6, "B": 17, "C": 24, "D": 15, "E": 14,
		"F": 22, "G": 16, "H": 18, "I": 28, "J": 16,
		"K": 18, "L": 18, "M": 18, "N": 22,
	}
	for col, w := range arWidths {
		_ = fExcel.SetColWidth(shAR, col, col, w)
	}

	// Set Ringkasan Eksekutif as active sheet
	if idx, err := fExcel.GetSheetIndex(shSummary); err == nil && idx >= 0 {
		fExcel.SetActiveSheet(idx)
	}

	buf, err := fExcel.WriteToBuffer()
	if err != nil {
		return nil, fmt.Errorf("gagal menulis file excel: %w", err)
	}
	return buf.Bytes(), nil
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
