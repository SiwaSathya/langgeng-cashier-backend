package service

import (
	"backend-cashier/domain"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
)

// isCOGSAccount menentukan apakah akun termasuk kelompok Harga Pokok Penjualan (HPP / COGS).
func isCOGSAccount(acc domain.Account) bool {
	if strings.EqualFold(acc.Type, "COGS") || strings.EqualFold(acc.AccountGroup, "COGS") {
		return true
	}
	return strings.HasPrefix(strings.TrimSpace(acc.Code), "5")
}

// isTaxExpenseAccount menentukan apakah akun termasuk Beban Pajak Penghasilan (PPh 6115-6120).
func isTaxExpenseAccount(acc domain.Account) bool {
	if strings.EqualFold(acc.AccountGroup, "TAX_EXPENSE") {
		return true
	}
	nameUp := strings.ToUpper(acc.Name)
	return strings.Contains(nameUp, "PPH PASAL") || strings.Contains(nameUp, "PAJAK PENGHASILAN")
}

// isCashOrBankAccount menentukan apakah akun merupakan Kas atau Bank untuk Laporan Arus Kas.
func isCashOrBankAccount(acc domain.Account) bool {
	if strings.EqualFold(acc.CashFlowCategory, "CASH") {
		return true
	}
	code := strings.TrimSpace(acc.Code)
	if code == "1101" || (code >= "1107" && code <= "1113") {
		return true
	}
	nameUp := strings.ToUpper(acc.Name)
	return nameUp == "KAS" || strings.Contains(nameUp, "BRI") || strings.Contains(nameUp, "BNI") || strings.Contains(nameUp, "BCA") || strings.Contains(nameUp, "MANDIRI")
}

// classifyAccountGroup memberikan kelompok standar SAK jika account_group belum terisi.
func classifyAccountGroup(acc domain.Account) string {
	if strings.TrimSpace(acc.AccountGroup) != "" {
		return strings.ToUpper(strings.TrimSpace(acc.AccountGroup))
	}
	code := strings.TrimSpace(acc.Code)
	switch strings.ToUpper(acc.Type) {
	case "ASSET":
		if strings.HasPrefix(code, "12") {
			return "FIXED_ASSET"
		}
		if strings.HasPrefix(code, "13") {
			return "INVESTMENT"
		}
		return "CURRENT_ASSET"
	case "LIABILITY":
		if strings.HasPrefix(code, "22") {
			return "LONG_TERM_LIABILITY"
		}
		return "CURRENT_LIABILITY"
	case "EQUITY":
		return "EQUITY"
	case "REVENUE":
		return "REVENUE"
	case "COGS":
		return "COGS"
	case "EXPENSE":
		if isCOGSAccount(acc) {
			return "COGS"
		}
		if isTaxExpenseAccount(acc) {
			return "TAX_EXPENSE"
		}
		return "OPERATING_EXPENSE"
	}
	return "OTHER"
}

// ============================================================================
// 1. LAPORAN LABA RUGI (INCOME STATEMENT) — STANDAR SAK
// ============================================================================

func (s *AccountingService) GetIncomeStatement(startDate, endDate, location, costCenter, compareStart, compareEnd string) (*domain.IncomeStatementResponse, error) {
	now := time.Now()
	if strings.TrimSpace(startDate) == "" || strings.TrimSpace(endDate) == "" {
		startDate = time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location()).Format("2006-01-02")
		endDate = now.Format("2006-01-02")
	}

	locLabel := strings.TrimSpace(location)
	if locLabel == "" || strings.EqualFold(locLabel, "Semua Toko") {
		locLabel = "Semua Toko"
	}

	var accounts []domain.Account
	if err := s.DB.Where("is_header = false").Order("code asc").Find(&accounts).Error; err != nil {
		return nil, err
	}

	queryPeriodAgg := func(sd, ed string) (map[uint][2]float64, error) {
		type aggRow struct {
			AccountID uint
			Debet     float64
			Kredit    float64
		}
		var rows []aggRow
		q := s.DB.Table("journal_items").
			Select("journal_items.account_id, COALESCE(SUM(journal_items.debet), 0) AS debet, COALESCE(SUM(journal_items.kredit), 0) AS kredit").
			Joins("JOIN journal_entries ON journal_entries.id = journal_items.journal_entry_id").
			Where("journal_items.deleted_at IS NULL AND journal_entries.deleted_at IS NULL").
			Where("journal_entries.status IN ('POSTED', 'VOIDED')").
			Where("journal_entries.entry_type <> 'CLOSING'").
			Where("journal_entries.date BETWEEN ? AND ?", sd+" 00:00:00", ed+" 23:59:59")

		if locLabel != "Semua Toko" {
			q = q.Where("journal_entries.location = ?", locLabel)
		}
		if strings.TrimSpace(costCenter) != "" {
			q = q.Where("COALESCE(NULLIF(journal_items.cost_center, ''), journal_entries.cost_center) = ?", strings.TrimSpace(costCenter))
		}
		if err := q.Group("journal_items.account_id").Scan(&rows).Error; err != nil {
			return nil, err
		}
		res := make(map[uint][2]float64, len(rows))
		for _, r := range rows {
			res[r.AccountID] = [2]float64{roundMoney(r.Debet), roundMoney(r.Kredit)}
		}
		return res, nil
	}

	curMap, err := queryPeriodAgg(startDate, endDate)
	if err != nil {
		return nil, err
	}

	hasCompare := strings.TrimSpace(compareStart) != "" && strings.TrimSpace(compareEnd) != ""
	var cmpMap map[uint][2]float64
	if hasCompare {
		cmpMap, err = queryPeriodAgg(compareStart, compareEnd)
		if err != nil {
			return nil, err
		}
	}

	revSec := domain.FinancialReportSection{Key: "revenue", Title: "Pendapatan Usaha"}
	cogsSec := domain.FinancialReportSection{Key: "cogs", Title: "Harga Pokok Penjualan (HPP)"}
	opexSec := domain.FinancialReportSection{Key: "operating_expenses", Title: "Beban Operasional"}
	taxSec := domain.FinancialReportSection{Key: "tax_expenses", Title: "Beban Pajak Penghasilan"}

	calcSigned := func(acc domain.Account, dk [2]float64, isRevenue bool) float64 {
		if isRevenue {
			// Pendapatan: Kredit positif, Debet (mis. Retur Penjualan 4105) negatif mengurangi pendapatan bersih
			return roundMoney(dk[1] - dk[0])
		}
		// HPP & Beban: Debet positif, Kredit (mis. Potongan Pembelian 5103) negatif mengurangi beban
		return roundMoney(dk[0] - dk[1])
	}

	for _, acc := range accounts {
		group := classifyAccountGroup(acc)
		if group != "REVENUE" && group != "COGS" && group != "OPERATING_EXPENSE" && group != "TAX_EXPENSE" {
			continue
		}

		isRev := group == "REVENUE"
		amt := calcSigned(acc, curMap[acc.ID], isRev)
		var cmpAmt float64
		if hasCompare {
			cmpAmt = calcSigned(acc, cmpMap[acc.ID], isRev)
		}
		if amt == 0 && cmpAmt == 0 {
			continue
		}

		line := domain.FinancialReportLine{
			AccountID:            acc.ID,
			AccountCode:          acc.Code,
			AccountName:          acc.Name,
			AccountType:          acc.Type,
			AccountGroup:         group,
			NormalPosition:       acc.NormalPosition,
			FiscalClassification: acc.FiscalClassification,
			Amount:               amt,
		}
		if hasCompare {
			line.CompareAmount = cmpAmt
			line.Variance = roundMoney(amt - cmpAmt)
			if math.Abs(cmpAmt) > 0.005 {
				line.VariancePercent = roundMoney(((amt - cmpAmt) / math.Abs(cmpAmt)) * 100)
			}
		}

		switch group {
		case "REVENUE":
			revSec.Lines = append(revSec.Lines, line)
			revSec.Subtotal = roundMoney(revSec.Subtotal + amt)
			revSec.CompareTotal = roundMoney(revSec.CompareTotal + cmpAmt)
		case "COGS":
			cogsSec.Lines = append(cogsSec.Lines, line)
			cogsSec.Subtotal = roundMoney(cogsSec.Subtotal + amt)
			cogsSec.CompareTotal = roundMoney(cogsSec.CompareTotal + cmpAmt)
		case "OPERATING_EXPENSE":
			opexSec.Lines = append(opexSec.Lines, line)
			opexSec.Subtotal = roundMoney(opexSec.Subtotal + amt)
			opexSec.CompareTotal = roundMoney(opexSec.CompareTotal + cmpAmt)
		case "TAX_EXPENSE":
			taxSec.Lines = append(taxSec.Lines, line)
			taxSec.Subtotal = roundMoney(taxSec.Subtotal + amt)
			taxSec.CompareTotal = roundMoney(taxSec.CompareTotal + cmpAmt)
		}
	}

	if hasCompare {
		revSec.Variance = roundMoney(revSec.Subtotal - revSec.CompareTotal)
		cogsSec.Variance = roundMoney(cogsSec.Subtotal - cogsSec.CompareTotal)
		opexSec.Variance = roundMoney(opexSec.Subtotal - opexSec.CompareTotal)
		taxSec.Variance = roundMoney(taxSec.Subtotal - taxSec.CompareTotal)
	}

	grossProfit := roundMoney(revSec.Subtotal - cogsSec.Subtotal)
	operatingProfit := roundMoney(grossProfit - opexSec.Subtotal)
	netProfit := roundMoney(operatingProfit - taxSec.Subtotal)

	resp := &domain.IncomeStatementResponse{
		StartDate:         startDate,
		EndDate:           endDate,
		CompareStartDate:  compareStart,
		CompareEndDate:    compareEnd,
		HasComparison:     hasCompare,
		Location:          locLabel,
		CostCenter:        strings.TrimSpace(costCenter),
		Revenue:           revSec,
		COGS:              cogsSec,
		GrossProfit:       grossProfit,
		OperatingExpenses: opexSec,
		OperatingProfit:   operatingProfit,
		TaxExpenses:       taxSec,
		NetProfit:         netProfit,
	}
	if hasCompare {
		resp.CompareGrossProfit = roundMoney(revSec.CompareTotal - cogsSec.CompareTotal)
		resp.CompareOperatingProfit = roundMoney(resp.CompareGrossProfit - opexSec.CompareTotal)
		resp.CompareNetProfit = roundMoney(resp.CompareOperatingProfit - taxSec.CompareTotal)
	}
	if math.Abs(revSec.Subtotal) > 0.005 {
		resp.GrossMarginPct = roundMoney((grossProfit / revSec.Subtotal) * 100)
		resp.NetMarginPct = roundMoney((netProfit / revSec.Subtotal) * 100)
	}

	return resp, nil
}

// ============================================================================
// 2. NERACA (BALANCE SHEET) — STANDAR SAK: ASET = LIABILITAS + EKUITAS
// ============================================================================

func (s *AccountingService) GetBalanceSheet(asOfDate, location, costCenter string) (*domain.BalanceSheetResponse, error) {
	if strings.TrimSpace(asOfDate) == "" {
		asOfDate = time.Now().Format("2006-01-02")
	}
	locLabel := strings.TrimSpace(location)
	if locLabel == "" || strings.EqualFold(locLabel, "Semua Toko") {
		locLabel = "Semua Toko"
	}

	var accounts []domain.Account
	if err := s.DB.Where("is_header = false").Order("code asc").Find(&accounts).Error; err != nil {
		return nil, err
	}

	type aggRow struct {
		AccountID uint
		Debet     float64
		Kredit    float64
	}
	var rows []aggRow
	q := s.DB.Table("journal_items").
		Select("journal_items.account_id, COALESCE(SUM(journal_items.debet), 0) AS debet, COALESCE(SUM(journal_items.kredit), 0) AS kredit").
		Joins("JOIN journal_entries ON journal_entries.id = journal_items.journal_entry_id").
		Where("journal_items.deleted_at IS NULL AND journal_entries.deleted_at IS NULL").
		Where("journal_entries.status IN ('POSTED', 'VOIDED')").
		Where("journal_entries.date <= ?", asOfDate+" 23:59:59")

	if locLabel != "Semua Toko" {
		q = q.Where("journal_entries.location = ?", locLabel)
	}
	if strings.TrimSpace(costCenter) != "" {
		q = q.Where("COALESCE(NULLIF(journal_items.cost_center, ''), journal_entries.cost_center) = ?", strings.TrimSpace(costCenter))
	}
	if err := q.Group("journal_items.account_id").Scan(&rows).Error; err != nil {
		return nil, err
	}

	aggMap := make(map[uint]aggRow, len(rows))
	for _, r := range rows {
		aggMap[r.AccountID] = r
	}

	curAssetSec := domain.FinancialReportSection{Key: "current_assets", Title: "Aset Lancar"}
	fixAssetSec := domain.FinancialReportSection{Key: "fixed_assets", Title: "Aset Tetap"}
	othAssetSec := domain.FinancialReportSection{Key: "other_assets", Title: "Investasi & Aset Lainnya"}
	curLiabSec := domain.FinancialReportSection{Key: "current_liabilities", Title: "Liabilitas Jangka Pendek"}
	ltLiabSec := domain.FinancialReportSection{Key: "long_term_liabilities", Title: "Liabilitas Jangka Panjang"}
	equitySec := domain.FinancialReportSection{Key: "equity", Title: "Ekuitas"}

	var unclosedEarnings float64

	for _, acc := range accounts {
		agg := aggMap[acc.ID]
		// Hitung saldo berbasis posisi normal, lalu konversi ke kontribusi tanda di sisi Neraca
		// Untuk Aset: Debet positif, Kredit negatif (mis. Akumulasi Penyusutan 1203 mengurangi Aset Tetap)
		// Untuk Liabilitas & Ekuitas: Kredit positif, Debet negatif (mis. Prive 3102 mengurangi Ekuitas)
		var initDebet, initKredit float64
		if locLabel == "Semua Toko" && strings.TrimSpace(costCenter) == "" {
			if strings.EqualFold(acc.NormalPosition, "DEBET") {
				initDebet = acc.InitialBalance
			} else {
				initKredit = acc.InitialBalance
			}
		}

		netDebet := roundMoney((initDebet + agg.Debet) - (initKredit + agg.Kredit))
		netKredit := roundMoney(-netDebet)
		group := classifyAccountGroup(acc)

		switch group {
		case "CURRENT_ASSET":
			if netDebet == 0 {
				continue
			}
			curAssetSec.Lines = append(curAssetSec.Lines, buildReportLine(acc, group, netDebet))
			curAssetSec.Subtotal = roundMoney(curAssetSec.Subtotal + netDebet)
		case "FIXED_ASSET":
			if netDebet == 0 {
				continue
			}
			fixAssetSec.Lines = append(fixAssetSec.Lines, buildReportLine(acc, group, netDebet))
			fixAssetSec.Subtotal = roundMoney(fixAssetSec.Subtotal + netDebet)
		case "INVESTMENT":
			if netDebet == 0 {
				continue
			}
			othAssetSec.Lines = append(othAssetSec.Lines, buildReportLine(acc, group, netDebet))
			othAssetSec.Subtotal = roundMoney(othAssetSec.Subtotal + netDebet)
		case "CURRENT_LIABILITY":
			if netKredit == 0 {
				continue
			}
			curLiabSec.Lines = append(curLiabSec.Lines, buildReportLine(acc, group, netKredit))
			curLiabSec.Subtotal = roundMoney(curLiabSec.Subtotal + netKredit)
		case "LONG_TERM_LIABILITY":
			if netKredit == 0 {
				continue
			}
			ltLiabSec.Lines = append(ltLiabSec.Lines, buildReportLine(acc, group, netKredit))
			ltLiabSec.Subtotal = roundMoney(ltLiabSec.Subtotal + netKredit)
		case "EQUITY":
			if netKredit == 0 {
				continue
			}
			equitySec.Lines = append(equitySec.Lines, buildReportLine(acc, group, netKredit))
			equitySec.Subtotal = roundMoney(equitySec.Subtotal + netKredit)
		case "REVENUE", "COGS", "OPERATING_EXPENSE", "TAX_EXPENSE":
			// Akun Laba/Rugi yang belum ditutup otomatis terakumulasi ke Laba Tahun Berjalan (Kredit - Debet)
			unclosedEarnings = roundMoney(unclosedEarnings + netKredit)
		}
	}

	totalAssets := roundMoney(curAssetSec.Subtotal + fixAssetSec.Subtotal + othAssetSec.Subtotal)
	totalLiabilities := roundMoney(curLiabSec.Subtotal + ltLiabSec.Subtotal)
	totalEquity := roundMoney(equitySec.Subtotal + unclosedEarnings)
	totalLiabAndEquity := roundMoney(totalLiabilities + totalEquity)
	diff := roundMoney(totalAssets - totalLiabAndEquity)

	return &domain.BalanceSheetResponse{
		AsOfDate:                  asOfDate,
		Location:                  locLabel,
		CostCenter:                strings.TrimSpace(costCenter),
		CurrentAssets:             curAssetSec,
		FixedAssets:               fixAssetSec,
		OtherAssets:               othAssetSec,
		TotalAssets:               totalAssets,
		CurrentLiabilities:        curLiabSec,
		LongTermLiabilities:       ltLiabSec,
		TotalLiabilities:          totalLiabilities,
		Equity:                    equitySec,
		CurrentYearEarnings:       unclosedEarnings,
		TotalEquity:               totalEquity,
		TotalLiabilitiesAndEquity: totalLiabAndEquity,
		Difference:                diff,
		IsBalanced:                math.Abs(diff) < 0.01,
	}, nil
}

func buildReportLine(acc domain.Account, group string, amount float64) domain.FinancialReportLine {
	return domain.FinancialReportLine{
		AccountID:            acc.ID,
		AccountCode:          acc.Code,
		AccountName:          acc.Name,
		AccountType:          acc.Type,
		AccountGroup:         group,
		NormalPosition:       acc.NormalPosition,
		FiscalClassification: acc.FiscalClassification,
		Amount:               roundMoney(amount),
	}
}

// ============================================================================
// 3. LAPORAN ARUS KAS (CASH FLOW STATEMENT)
// ============================================================================

func (s *AccountingService) GetCashFlowStatement(startDate, endDate, location string) (*domain.CashFlowResponse, error) {
	now := time.Now()
	if strings.TrimSpace(startDate) == "" || strings.TrimSpace(endDate) == "" {
		startDate = time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location()).Format("2006-01-02")
		endDate = now.Format("2006-01-02")
	}
	locLabel := strings.TrimSpace(location)
	if locLabel == "" || strings.EqualFold(locLabel, "Semua Toko") {
		locLabel = "Semua Toko"
	}

	var accounts []domain.Account
	if err := s.DB.Where("is_header = false").Find(&accounts).Error; err != nil {
		return nil, err
	}

	accMap := make(map[uint]domain.Account, len(accounts))
	var cashAccountIDs []uint
	var initCashBalance float64
	for _, a := range accounts {
		accMap[a.ID] = a
		if isCashOrBankAccount(a) {
			cashAccountIDs = append(cashAccountIDs, a.ID)
			if locLabel == "Semua Toko" {
				initCashBalance = roundMoney(initCashBalance + a.InitialBalance)
			}
		}
	}

	if len(cashAccountIDs) == 0 {
		return &domain.CashFlowResponse{
			StartDate:  startDate,
			EndDate:    endDate,
			Location:   locLabel,
			Operating:  domain.CashFlowSection{Title: "Arus Kas dari Aktivitas Operasi"},
			Investing:  domain.CashFlowSection{Title: "Arus Kas dari Aktivitas Investasi"},
			Financing:  domain.CashFlowSection{Title: "Arus Kas dari Aktivitas Pendanaan"},
			Reconciled: true,
		}, nil
	}

	// 1. Saldo Kas & Bank sebelum periode
	var priorCash struct {
		Debet  float64
		Kredit float64
	}
	priorQ := s.DB.Table("journal_items").
		Select("COALESCE(SUM(journal_items.debet), 0) AS debet, COALESCE(SUM(journal_items.kredit), 0) AS kredit").
		Joins("JOIN journal_entries ON journal_entries.id = journal_items.journal_entry_id").
		Where("journal_items.deleted_at IS NULL AND journal_entries.deleted_at IS NULL").
		Where("journal_entries.status IN ('POSTED', 'VOIDED')").
		Where("journal_items.account_id IN ? AND journal_entries.date < ?", cashAccountIDs, startDate+" 00:00:00")
	if locLabel != "Semua Toko" {
		priorQ = priorQ.Where("journal_entries.location = ?", locLabel)
	}
	_ = priorQ.Scan(&priorCash).Error
	beginningCash := roundMoney(initCashBalance + (priorCash.Debet - priorCash.Kredit))

	// 2. Ambil seluruh jurnal periode yang menyentuh akun Kas/Bank
	var entryIDs []uint
	idQ := s.DB.Table("journal_items").
		Distinct("journal_items.journal_entry_id").
		Joins("JOIN journal_entries ON journal_entries.id = journal_items.journal_entry_id").
		Where("journal_items.deleted_at IS NULL AND journal_entries.deleted_at IS NULL").
		Where("journal_entries.status IN ('POSTED', 'VOIDED')").
		Where("journal_items.account_id IN ? AND journal_entries.date BETWEEN ? AND ?", cashAccountIDs, startDate+" 00:00:00", endDate+" 23:59:59")
	if locLabel != "Semua Toko" {
		idQ = idQ.Where("journal_entries.location = ?", locLabel)
	}
	_ = idQ.Pluck("journal_items.journal_entry_id", &entryIDs).Error

	opBuckets := make(map[string]float64)
	invBuckets := make(map[string]float64)
	finBuckets := make(map[string]float64)

	if len(entryIDs) > 0 {
		var entries []domain.JournalEntry
		if err := s.DB.Preload("Items").Where("id IN ?", entryIDs).Find(&entries).Error; err != nil {
			return nil, err
		}

		for _, entry := range entries {
			var netCash float64
			type cp struct {
				acc    domain.Account
				weight float64
			}
			var counterparts []cp
			var totalWeight float64

			for _, it := range entry.Items {
				acc := accMap[it.AccountID]
				if isCashOrBankAccount(acc) {
					netCash = roundMoney(netCash + (it.Debet - it.Kredit))
				} else {
					w := math.Abs(it.Debet - it.Kredit)
					if w > 0 {
						counterparts = append(counterparts, cp{acc: acc, weight: w})
						totalWeight += w
					}
				}
			}

			// Transfer antar Kas/Bank internal -> netCash == 0, abaikan
			if math.Abs(netCash) < 0.005 {
				continue
			}

			if len(counterparts) == 0 || totalWeight <= 0 {
				opBuckets["Aktivitas Operasi Lainnya"] = roundMoney(opBuckets["Aktivitas Operasi Lainnya"] + netCash)
				continue
			}

			allocated := 0.0
			for idx, c := range counterparts {
				var share float64
				if idx == len(counterparts)-1 {
					share = roundMoney(netCash - allocated)
				} else {
					share = roundMoney(netCash * (c.weight / totalWeight))
					allocated = roundMoney(allocated + share)
				}
				if math.Abs(share) < 0.005 {
					continue
				}

				cat := strings.ToUpper(strings.TrimSpace(c.acc.CashFlowCategory))
				if cat == "" || cat == "NONE" || cat == "CASH" {
					grp := classifyAccountGroup(c.acc)
					switch grp {
					case "FIXED_ASSET", "INVESTMENT":
						cat = "INVESTING"
					case "EQUITY", "LONG_TERM_LIABILITY":
						cat = "FINANCING"
					default:
						cat = "OPERATING"
					}
				}

				prefix := "Pembayaran — "
				if share > 0 {
					prefix = "Penerimaan — "
				}
				label := fmt.Sprintf("%s%s", prefix, c.acc.Name)
				switch cat {
				case "INVESTING":
					invBuckets[label] = roundMoney(invBuckets[label] + share)
				case "FINANCING":
					finBuckets[label] = roundMoney(finBuckets[label] + share)
				default:
					opBuckets[label] = roundMoney(opBuckets[label] + share)
				}
			}
		}
	}

	buildCFSection := func(title string, buckets map[string]float64) domain.CashFlowSection {
		keys := make([]string, 0, len(buckets))
		for k, v := range buckets {
			if math.Abs(v) >= 0.005 {
				keys = append(keys, k)
			}
		}
		sort.Strings(keys)
		sec := domain.CashFlowSection{Title: title}
		for _, k := range keys {
			v := roundMoney(buckets[k])
			sec.Items = append(sec.Items, domain.CashFlowItem{Label: k, Amount: v})
			sec.Subtotal = roundMoney(sec.Subtotal + v)
		}
		return sec
	}

	opSec := buildCFSection("Arus Kas dari Aktivitas Operasi", opBuckets)
	invSec := buildCFSection("Arus Kas dari Aktivitas Investasi", invBuckets)
	finSec := buildCFSection("Arus Kas dari Aktivitas Pendanaan", finBuckets)
	netChange := roundMoney(opSec.Subtotal + invSec.Subtotal + finSec.Subtotal)
	endingCash := roundMoney(beginningCash + netChange)

	// Verifikasi terhadap saldo aktual Buku Besar Kas/Bank per endDate
	var actualEnd struct {
		Debet  float64
		Kredit float64
	}
	endQ := s.DB.Table("journal_items").
		Select("COALESCE(SUM(journal_items.debet), 0) AS debet, COALESCE(SUM(journal_items.kredit), 0) AS kredit").
		Joins("JOIN journal_entries ON journal_entries.id = journal_items.journal_entry_id").
		Where("journal_items.deleted_at IS NULL AND journal_entries.deleted_at IS NULL").
		Where("journal_entries.status IN ('POSTED', 'VOIDED')").
		Where("journal_items.account_id IN ? AND journal_entries.date <= ?", cashAccountIDs, endDate+" 23:59:59")
	if locLabel != "Semua Toko" {
		endQ = endQ.Where("journal_entries.location = ?", locLabel)
	}
	_ = endQ.Scan(&actualEnd).Error
	actualLedgerCash := roundMoney(initCashBalance + (actualEnd.Debet - actualEnd.Kredit))

	return &domain.CashFlowResponse{
		StartDate:        startDate,
		EndDate:          endDate,
		Location:         locLabel,
		BeginningCash:    beginningCash,
		Operating:        opSec,
		Investing:        invSec,
		Financing:        finSec,
		NetCashChange:    netChange,
		EndingCash:       endingCash,
		ActualLedgerCash: actualLedgerCash,
		Reconciled:       math.Abs(endingCash-actualLedgerCash) < 0.01,
	}, nil
}

// ============================================================================
// 4. LAPORAN PERUBAHAN EKUITAS (STATEMENT OF CHANGES IN EQUITY)
// ============================================================================

func (s *AccountingService) GetEquityChanges(startDate, endDate, location string) (*domain.EquityChangesResponse, error) {
	now := time.Now()
	if strings.TrimSpace(startDate) == "" || strings.TrimSpace(endDate) == "" {
		startDate = time.Date(now.Year(), 1, 1, 0, 0, 0, 0, now.Location()).Format("2006-01-02")
		endDate = now.Format("2006-01-02")
	}
	locLabel := strings.TrimSpace(location)
	if locLabel == "" || strings.EqualFold(locLabel, "Semua Toko") {
		locLabel = "Semua Toko"
	}

	// Hitung Ekuitas Awal dari Neraca sehari sebelum startDate
	sdTime, err := time.Parse("2006-01-02", startDate)
	if err != nil {
		sdTime = time.Date(now.Year(), 1, 1, 0, 0, 0, 0, now.Location())
	}
	prevDayStr := sdTime.AddDate(0, 0, -1).Format("2006-01-02")
	prevBS, err := s.GetBalanceSheet(prevDayStr, locLabel, "")
	if err != nil {
		return nil, err
	}
	curIS, err := s.GetIncomeStatement(startDate, endDate, locLabel, "", "", "")
	if err != nil {
		return nil, err
	}

	var equityAccounts []domain.Account
	if err := s.DB.Where("is_header = false AND UPPER(type) = 'EQUITY'").Order("code asc").Find(&equityAccounts).Error; err != nil {
		return nil, err
	}

	type aggRow struct {
		AccountID uint
		Debet     float64
		Kredit    float64
	}
	queryAgg := func(whereDate string, args ...interface{}) map[uint]aggRow {
		var rows []aggRow
		q := s.DB.Table("journal_items").
			Select("journal_items.account_id, COALESCE(SUM(journal_items.debet), 0) AS debet, COALESCE(SUM(journal_items.kredit), 0) AS kredit").
			Joins("JOIN journal_entries ON journal_entries.id = journal_items.journal_entry_id").
			Where("journal_items.deleted_at IS NULL AND journal_entries.deleted_at IS NULL").
			Where("journal_entries.status IN ('POSTED', 'VOIDED')").
			Where("journal_entries.entry_type <> 'CLOSING'").
			Where(whereDate, args...)
		if locLabel != "Semua Toko" {
			q = q.Where("journal_entries.location = ?", locLabel)
		}
		_ = q.Group("journal_items.account_id").Scan(&rows).Error
		m := make(map[uint]aggRow, len(rows))
		for _, r := range rows {
			m[r.AccountID] = r
		}
		return m
	}

	priorMap := queryAgg("journal_entries.date < ?", startDate+" 00:00:00")
	periodMap := queryAgg("journal_entries.date BETWEEN ? AND ?", startDate+" 00:00:00", endDate+" 23:59:59")

	var components []domain.EquityComponentSummary
	var capitalAdd, drawings float64

	for _, acc := range equityAccounts {
		var initKredit float64
		if locLabel == "Semua Toko" {
			if strings.EqualFold(acc.NormalPosition, "DEBET") {
				initKredit = -acc.InitialBalance
			} else {
				initKredit = acc.InitialBalance
			}
		}
		pr := priorMap[acc.ID]
		pd := periodMap[acc.ID]
		beg := roundMoney(initKredit + (pr.Kredit - pr.Debet))
		add := roundMoney(pd.Kredit)
		ded := roundMoney(pd.Debet)
		end := roundMoney(beg + add - ded)

		if strings.Contains(strings.ToUpper(acc.Name), "PRIVE") || strings.Contains(strings.ToUpper(acc.Name), "DIVIDEN") {
			drawings = roundMoney(drawings + (pd.Debet - pd.Kredit))
		} else {
			capitalAdd = roundMoney(capitalAdd + (pd.Kredit - pd.Debet))
		}

		components = append(components, domain.EquityComponentSummary{
			AccountCode:      acc.Code,
			AccountName:      acc.Name,
			BeginningBalance: beg,
			Additions:        add,
			Deductions:       ded,
			EndingBalance:    end,
		})
	}

	endingEquity := roundMoney(prevBS.TotalEquity + capitalAdd - drawings + curIS.NetProfit)

	return &domain.EquityChangesResponse{
		StartDate:        startDate,
		EndDate:          endDate,
		Location:         locLabel,
		BeginningEquity:  prevBS.TotalEquity,
		CapitalAdditions: capitalAdd,
		DrawingsPrive:    drawings,
		NetProfitPeriod:  curIS.NetProfit,
		EndingEquity:     endingEquity,
		Components:       components,
	}, nil
}
