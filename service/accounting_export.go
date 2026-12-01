package service

import (
	"backend-cashier/domain"
	"fmt"
	"strings"
	"time"

	"github.com/xuri/excelize/v2"
)

// ExportJournalsExcel mengekspor seluruh laporan Akuntansi & Laporan Keuangan SAK ke 1 file Excel (.xlsx)
// yang dipisahkan menjadi 7 sheet rapi:
//  1. Buku Harian (Jurnal Umum)
//  2. Rekapitulasi Jurnal (Neraca Saldo)
//  3. Buku Besar (General Ledger per Akun)
//  4. Bagan Akun (COA)
//  5. Piutang Dagang
//  6. Laba Rugi (Income Statement SAK)
//  7. Neraca (Balance Sheet SAK)
func (s *AccountingService) ExportJournalsExcel(f domain.JournalFilter) ([]byte, error) {
	if f.Month > 0 && f.Year > 0 && (f.StartDate == "" || f.EndDate == "") {
		firstDay := time.Date(f.Year, time.Month(f.Month), 1, 0, 0, 0, 0, time.Local)
		lastDay := firstDay.AddDate(0, 1, -1)
		f.StartDate = firstDay.Format("2006-01-02")
		f.EndDate = lastDay.Format("2006-01-02")
	} else if f.Year > 0 && (f.StartDate == "" || f.EndDate == "") {
		f.StartDate = fmt.Sprintf("%04d-01-01", f.Year)
		f.EndDate = fmt.Sprintf("%04d-12-31", f.Year)
	}

	locTitle := strings.TrimSpace(f.Location)
	if locTitle == "" || strings.EqualFold(locTitle, "Semua Toko") {
		locTitle = "Semua Toko"
	}

	periodeStr := "Semua Periode"
	if f.StartDate != "" && f.EndDate != "" {
		periodeStr = fmt.Sprintf("%s s/d %s", f.StartDate, f.EndDate)
	} else if f.StartDate != "" {
		periodeStr = fmt.Sprintf("Mulai %s", f.StartDate)
	} else if f.EndDate != "" {
		periodeStr = fmt.Sprintf("Hingga %s", f.EndDate)
	}

	fExcel := excelize.NewFile()
	defer func() { _ = fExcel.Close() }()

	titleStyle, _ := fExcel.NewStyle(&excelize.Style{
		Font: &excelize.Font{Bold: true, Size: 13, Color: "#0F172A"},
	})
	subtitleStyle, _ := fExcel.NewStyle(&excelize.Style{
		Font: &excelize.Font{Italic: true, Size: 10, Color: "#475569"},
	})
	headerStyle, _ := fExcel.NewStyle(&excelize.Style{
		Font:      &excelize.Font{Bold: true, Size: 10, Color: "#FFFFFF"},
		Fill:      excelize.Fill{Type: "pattern", Color: []string{"#1E3A8A"}, Pattern: 1},
		Alignment: &excelize.Alignment{Horizontal: "center", Vertical: "center", WrapText: true},
		Border: []excelize.Border{
			{Type: "left", Color: "#CBD5E1", Style: 1},
			{Type: "right", Color: "#CBD5E1", Style: 1},
			{Type: "top", Color: "#CBD5E1", Style: 1},
			{Type: "bottom", Color: "#CBD5E1", Style: 1},
		},
	})
	sectionStyle, _ := fExcel.NewStyle(&excelize.Style{
		Font: &excelize.Font{Bold: true, Size: 10, Color: "#1E3A8A"},
		Fill: excelize.Fill{Type: "pattern", Color: []string{"#EFF6FF"}, Pattern: 1},
		Border: []excelize.Border{
			{Type: "top", Color: "#93C5FD", Style: 1},
			{Type: "bottom", Color: "#93C5FD", Style: 1},
		},
	})
	totalLabelStyle, _ := fExcel.NewStyle(&excelize.Style{
		Font: &excelize.Font{Bold: true, Size: 10, Color: "#0F172A"},
		Fill: excelize.Fill{Type: "pattern", Color: []string{"#F1F5F9"}, Pattern: 1},
		Border: []excelize.Border{
			{Type: "top", Color: "#64748B", Style: 1},
			{Type: "bottom", Color: "#0F172A", Style: 2},
		},
	})
	totalNumStyle, _ := fExcel.NewStyle(&excelize.Style{
		Font:      &excelize.Font{Bold: true, Size: 10, Color: "#0F172A"},
		Fill:      excelize.Fill{Type: "pattern", Color: []string{"#F1F5F9"}, Pattern: 1},
		NumFmt:    3, // #,##0
		Alignment: &excelize.Alignment{Horizontal: "right"},
		Border: []excelize.Border{
			{Type: "top", Color: "#64748B", Style: 1},
			{Type: "bottom", Color: "#0F172A", Style: 2},
		},
	})
	numStyle, _ := fExcel.NewStyle(&excelize.Style{
		NumFmt:    3, // #,##0
		Alignment: &excelize.Alignment{Horizontal: "right"},
	})

	styles := excelExportStyles{
		title:      titleStyle,
		subtitle:   subtitleStyle,
		header:     headerStyle,
		section:    sectionStyle,
		totalLabel: totalLabelStyle,
		totalNum:   totalNumStyle,
		num:        numStyle,
	}

	selectedSheets, err := parseSelectedExportSheets(f.Sheets)
	if err != nil {
		return nil, err
	}

	for _, key := range selectedSheets {
		switch key {
		case "buku_harian":
			if err := s.writeBukuHarianSheet(fExcel, f, locTitle, periodeStr, styles); err != nil {
				return nil, err
			}
		case "rekapitulasi":
			if err := s.writeRekapitulasiSheet(fExcel, f, locTitle, periodeStr, styles); err != nil {
				return nil, err
			}
		case "buku_besar":
			if err := s.writeBukuBesarSheet(fExcel, f, locTitle, periodeStr, styles); err != nil {
				return nil, err
			}
		case "bagan_akun":
			if err := s.writeCOASheet(fExcel, locTitle, styles); err != nil {
				return nil, err
			}
		case "piutang":
			if err := s.writePiutangSheet(fExcel, f, locTitle, periodeStr, styles); err != nil {
				return nil, err
			}
		case "laba_rugi":
			if err := s.writeIncomeStatementSheet(fExcel, f, locTitle, periodeStr, styles); err != nil {
				return nil, err
			}
		case "neraca":
			if err := s.writeBalanceSheetSheet(fExcel, f, locTitle, styles); err != nil {
				return nil, err
			}
		}
	}

	_ = fExcel.DeleteSheet("Sheet1")
	fExcel.SetActiveSheet(0)

	buf, err := fExcel.WriteToBuffer()
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

type excelExportStyles struct {
	title      int
	subtitle   int
	header     int
	section    int
	totalLabel int
	totalNum   int
	num        int
}

func (s *AccountingService) writeBukuHarianSheet(fExcel *excelize.File, f domain.JournalFilter, locTitle, periodeStr string, st excelExportStyles) error {
	s.EnsureJournalShiftsSynced()
	sheetName := "Buku Harian"
	if _, err := fExcel.NewSheet(sheetName); err != nil {
		return err
	}

	query := s.DB.Model(&domain.JournalEntry{}).Preload("Items.Account")
	if f.StartDate != "" && f.EndDate != "" {
		query = query.Where("date BETWEEN ? AND ?", f.StartDate+" 00:00:00", f.EndDate+" 23:59:59")
	} else if f.StartDate != "" {
		query = query.Where("date >= ?", f.StartDate+" 00:00:00")
	} else if f.EndDate != "" {
		query = query.Where("date <= ?", f.EndDate+" 23:59:59")
	}
	if f.Search != "" {
		pattern := "%" + strings.ToLower(f.Search) + "%"
		query = query.Where("LOWER(description) LIKE ? OR LOWER(reference) LIKE ? OR LOWER(entry_number) LIKE ?", pattern, pattern, pattern)
	}
	if f.Location != "" && !strings.EqualFold(f.Location, "Semua Toko") {
		query = query.Where("location = ?", f.Location)
	}
	if strings.EqualFold(f.Status, "checked") {
		query = query.Where("is_checked = true")
	} else if strings.EqualFold(f.Status, "unchecked") {
		query = query.Where("is_checked = false")
	}
	if strings.TrimSpace(f.JournalStatus) != "" {
		query = query.Where("UPPER(status) = ?", strings.ToUpper(strings.TrimSpace(f.JournalStatus)))
	}
	if strings.EqualFold(f.Source, "manual") {
		query = query.Where("is_manual = true")
	} else if strings.EqualFold(f.Source, "auto") {
		query = query.Where("is_manual = false")
	}
	query = applyJournalShiftFilter(query, f.Shift)

	var entries []domain.JournalEntry
	if err := query.Order("date asc, id asc").Find(&entries).Error; err != nil {
		return err
	}
	populateJournalSourceLabels(entries)

	shiftTitle := "Semua Shift"
	if strings.TrimSpace(f.Shift) != "" {
		if strings.EqualFold(strings.TrimSpace(f.Shift), "unclosed") || strings.EqualFold(strings.TrimSpace(f.Shift), "none") {
			shiftTitle = "Belum Tutup / Non-Shift"
		} else {
			shiftTitle = "Shift " + strings.TrimSpace(f.Shift)
		}
	}

	_ = fExcel.SetCellValue(sheetName, "A1", "LAPORAN BUKU HARIAN (JURNAL UMUM)")
	_ = fExcel.SetCellStyle(sheetName, "A1", "A1", st.title)
	_ = fExcel.SetCellValue(sheetName, "A2", fmt.Sprintf("Toko: %s | Shift: %s | Periode: %s | Total Transaksi: %d", locTitle, shiftTitle, periodeStr, len(entries)))
	_ = fExcel.SetCellStyle(sheetName, "A2", "A2", st.subtitle)

	headers := []string{"No", "Tanggal", "No. Bukti", "Ref / Bukti", "Toko", "Shift", "Sumber Transaksi", "Kode Akun", "Nama Akun", "Keterangan", "Debet (Rp)", "Kredit (Rp)", "Mode Input", "Status Jurnal", "Markpoint"}
	for i, h := range headers {
		cell, _ := excelize.CoordinatesToCellName(i+1, 4)
		_ = fExcel.SetCellValue(sheetName, cell, h)
	}
	_ = fExcel.SetCellStyle(sheetName, "A4", "O4", st.header)
	_ = fExcel.SetRowHeight(sheetName, 4, 24)

	row := 5
	var totalDebet, totalKredit float64
	entryCounter := 1

	for _, entry := range entries {
		tglStr := entry.Date.Format("2006-01-02")
		checkStr := "Belum Dicek"
		if entry.IsChecked {
			checkStr = "Sudah Dicek"
		}
		modeStr := "Otomatis"
		if entry.IsManual {
			modeStr = "Manual"
		}
		shiftStr := FormatJournalShiftLabel(entry.Shift, entry.EntryType, entry.EntryNumber, entry.IsManual)
		sourceLabel := entry.SourceLabel
		jStatus := entry.Status
		if jStatus == "" {
			jStatus = "POSTED"
		}

		for itemIdx, item := range entry.Items {
			if itemIdx == 0 {
				_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("A%d", row), entryCounter)
				_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("B%d", row), tglStr)
				_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("C%d", row), entry.EntryNumber)
				_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("D%d", row), entry.Reference)
				_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("E%d", row), entry.Location)
				_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("M%d", row), modeStr)
				_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("N%d", row), jStatus)
				_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("O%d", row), checkStr)
			}

			accCode := ""
			accName := ""
			if item.Account.Code != "" {
				accCode = item.Account.Code
				accName = item.Account.Name
			}
			desc := item.Description
			if desc == "" {
				desc = entry.Description
			}

			isKasLine := accCode == "1101" || strings.EqualFold(item.Account.CashFlowCategory, "CASH") || strings.Contains(strings.ToUpper(accName), "KAS")
			if itemIdx == 0 || isKasLine {
				_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("F%d", row), shiftStr)
				_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("G%d", row), sourceLabel)
			}

			_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("H%d", row), accCode)
			_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("I%d", row), accName)
			_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("J%d", row), desc)
			_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("K%d", row), item.Debet)
			_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("L%d", row), item.Kredit)
			_ = fExcel.SetCellStyle(sheetName, fmt.Sprintf("K%d", row), fmt.Sprintf("L%d", row), st.num)

			totalDebet += item.Debet
			totalKredit += item.Kredit
			row++
		}
		entryCounter++
	}

	_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("A%d", row), "TOTAL")
	_ = fExcel.SetCellStyle(sheetName, fmt.Sprintf("A%d", row), fmt.Sprintf("J%d", row), st.totalLabel)
	_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("K%d", row), totalDebet)
	_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("L%d", row), totalKredit)
	_ = fExcel.SetCellStyle(sheetName, fmt.Sprintf("K%d", row), fmt.Sprintf("L%d", row), st.totalNum)
	_ = fExcel.SetCellStyle(sheetName, fmt.Sprintf("M%d", row), fmt.Sprintf("O%d", row), st.totalLabel)

	colWidths := map[string]float64{
		"A": 6, "B": 13, "C": 28, "D": 22, "E": 16, "F": 18, "G": 22, "H": 12, "I": 26, "J": 38, "K": 18, "L": 18, "M": 13, "N": 14, "O": 14,
	}
	for col, w := range colWidths {
		_ = fExcel.SetColWidth(sheetName, col, col, w)
	}
	return nil
}

func (s *AccountingService) writeRekapitulasiSheet(fExcel *excelize.File, f domain.JournalFilter, locTitle, periodeStr string, st excelExportStyles) error {
	sheetName := "Rekapitulasi Jurnal"
	_, err := fExcel.NewSheet(sheetName)
	if err != nil {
		return err
	}

	var accounts []domain.Account
	if err := s.DB.Where("is_header = false").Order("code asc").Find(&accounts).Error; err != nil {
		return err
	}

	type recapAgg struct {
		AccountID uint
		Debet     float64
		Kredit    float64
	}
	var aggs []recapAgg
	q := s.DB.Table("journal_items").
		Select("journal_items.account_id, COALESCE(SUM(journal_items.debet), 0) AS debet, COALESCE(SUM(journal_items.kredit), 0) AS kredit").
		Joins("JOIN journal_entries ON journal_entries.id = journal_items.journal_entry_id").
		Where("journal_items.deleted_at IS NULL AND journal_entries.deleted_at IS NULL").
		Where("journal_entries.status IN ('POSTED', 'VOIDED')")

	if f.StartDate != "" && f.EndDate != "" {
		q = q.Where("journal_entries.date BETWEEN ? AND ?", f.StartDate+" 00:00:00", f.EndDate+" 23:59:59")
	} else if f.StartDate != "" {
		q = q.Where("journal_entries.date >= ?", f.StartDate+" 00:00:00")
	} else if f.EndDate != "" {
		q = q.Where("journal_entries.date <= ?", f.EndDate+" 23:59:59")
	}
	if f.Location != "" && !strings.EqualFold(f.Location, "Semua Toko") {
		q = q.Where("journal_entries.location = ?", f.Location)
	}
	if err := q.Group("journal_items.account_id").Scan(&aggs).Error; err != nil {
		return err
	}

	aggMap := make(map[uint]recapAgg, len(aggs))
	for _, a := range aggs {
		aggMap[a.AccountID] = a
	}

	_ = fExcel.SetCellValue(sheetName, "A1", "REKAPITULASI JURNAL (NERACA SALDO)")
	_ = fExcel.SetCellStyle(sheetName, "A1", "A1", st.title)
	_ = fExcel.SetCellValue(sheetName, "A2", fmt.Sprintf("Toko: %s | Periode: %s", locTitle, periodeStr))
	_ = fExcel.SetCellStyle(sheetName, "A2", "A2", st.subtitle)

	headers := []string{"No", "Kode Akun", "Nama Akun", "Tipe Akun", "Total Debet (Rp)", "Total Kredit (Rp)"}
	for i, h := range headers {
		cell, _ := excelize.CoordinatesToCellName(i+1, 4)
		_ = fExcel.SetCellValue(sheetName, cell, h)
	}
	_ = fExcel.SetCellStyle(sheetName, "A4", "F4", st.header)
	_ = fExcel.SetRowHeight(sheetName, 4, 24)

	row := 5
	no := 1
	var grandDebet, grandKredit float64
	for _, acc := range accounts {
		a, ok := aggMap[acc.ID]
		if !ok || (a.Debet == 0 && a.Kredit == 0) {
			continue
		}
		_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("A%d", row), no)
		_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("B%d", row), acc.Code)
		_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("C%d", row), acc.Name)
		_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("D%d", row), acc.Type)
		_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("E%d", row), a.Debet)
		_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("F%d", row), a.Kredit)
		_ = fExcel.SetCellStyle(sheetName, fmt.Sprintf("E%d", row), fmt.Sprintf("F%d", row), st.num)
		grandDebet += a.Debet
		grandKredit += a.Kredit
		no++
		row++
	}

	_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("A%d", row), "TOTAL")
	_ = fExcel.SetCellStyle(sheetName, fmt.Sprintf("A%d", row), fmt.Sprintf("D%d", row), st.totalLabel)
	_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("E%d", row), grandDebet)
	_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("F%d", row), grandKredit)
	_ = fExcel.SetCellStyle(sheetName, fmt.Sprintf("E%d", row), fmt.Sprintf("F%d", row), st.totalNum)

	diff := grandDebet - grandKredit
	balanceStatus := "SEIMBANG (BALANCED)"
	if diff < -0.01 || diff > 0.01 {
		balanceStatus = fmt.Sprintf("TIDAK SEIMBANG (Selisih: Rp %.0f)", diff)
	}
	_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("A%d", row+2), "Status Neraca Saldo:")
	_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("C%d", row+2), balanceStatus)
	_ = fExcel.SetCellStyle(sheetName, fmt.Sprintf("A%d", row+2), fmt.Sprintf("C%d", row+2), st.subtitle)

	colWidths := map[string]float64{"A": 6, "B": 14, "C": 32, "D": 16, "E": 20, "F": 20}
	for col, w := range colWidths {
		_ = fExcel.SetColWidth(sheetName, col, col, w)
	}
	return nil
}

func (s *AccountingService) writeBukuBesarSheet(fExcel *excelize.File, f domain.JournalFilter, locTitle, periodeStr string, st excelExportStyles) error {
	sheetName := "Buku Besar"
	_, err := fExcel.NewSheet(sheetName)
	if err != nil {
		return err
	}

	ledgerStart := f.StartDate
	ledgerEnd := f.EndDate
	if ledgerStart == "" || ledgerEnd == "" {
		var bounds struct {
			MinDate *time.Time
			MaxDate *time.Time
		}
		_ = s.DB.Table("journal_entries").
			Select("MIN(date) AS min_date, MAX(date) AS max_date").
			Where("deleted_at IS NULL AND status IN ('POSTED', 'VOIDED')").
			Scan(&bounds).Error
		if bounds.MinDate != nil && bounds.MaxDate != nil {
			if ledgerStart == "" {
				ledgerStart = bounds.MinDate.Format("2006-01-02")
			}
			if ledgerEnd == "" {
				ledgerEnd = bounds.MaxDate.Format("2006-01-02")
			}
		} else {
			now := time.Now()
			if ledgerStart == "" {
				ledgerStart = time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location()).Format("2006-01-02")
			}
			if ledgerEnd == "" {
				ledgerEnd = now.Format("2006-01-02")
			}
		}
	}

	cards, err := s.GetGeneralLedger(f.AccountID, ledgerStart, ledgerEnd, f.Location, f.Shift)
	if err != nil {
		return err
	}

	shiftTitle := "Semua Shift"
	if strings.TrimSpace(f.Shift) != "" {
		if strings.EqualFold(strings.TrimSpace(f.Shift), "unclosed") || strings.EqualFold(strings.TrimSpace(f.Shift), "none") {
			shiftTitle = "Belum Tutup / Non-Shift"
		} else {
			shiftTitle = "Shift " + strings.TrimSpace(f.Shift)
		}
	}

	_ = fExcel.SetCellValue(sheetName, "A1", "BUKU BESAR (GENERAL LEDGER)")
	_ = fExcel.SetCellStyle(sheetName, "A1", "A1", st.title)
	_ = fExcel.SetCellValue(sheetName, "A2", fmt.Sprintf("Toko: %s | Shift: %s | Periode: %s", locTitle, shiftTitle, periodeStr))
	_ = fExcel.SetCellStyle(sheetName, "A2", "A2", st.subtitle)

	headers := []string{"Tanggal", "No. Bukti", "Ref / Bukti", "Shift", "Sumber", "Keterangan", "Debet (Rp)", "Kredit (Rp)", "Saldo (Rp)"}
	row := 4
	activeAccountCount := 0

	for _, card := range cards {
		if len(card.Transactions) == 0 && card.StartingBalance == 0 && card.EndingBalance == 0 {
			continue
		}
		activeAccountCount++

		banner := fmt.Sprintf("[%s] %s  |  Tipe: %s (%s)  |  Saldo Awal: Rp %.0f", card.AccountCode, card.AccountName, card.AccountType, card.NormalPosition, card.StartingBalance)
		_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("A%d", row), banner)
		_ = fExcel.MergeCell(sheetName, fmt.Sprintf("A%d", row), fmt.Sprintf("I%d", row))
		_ = fExcel.SetCellStyle(sheetName, fmt.Sprintf("A%d", row), fmt.Sprintf("I%d", row), st.section)
		_ = fExcel.SetRowHeight(sheetName, row, 22)
		row++

		for i, h := range headers {
			cell, _ := excelize.CoordinatesToCellName(i+1, row)
			_ = fExcel.SetCellValue(sheetName, cell, h)
		}
		_ = fExcel.SetCellStyle(sheetName, fmt.Sprintf("A%d", row), fmt.Sprintf("I%d", row), st.header)
		row++

		_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("A%d", row), ledgerStart)
		_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("F%d", row), "Saldo Awal Periode")
		_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("I%d", row), card.StartingBalance)
		_ = fExcel.SetCellStyle(sheetName, fmt.Sprintf("G%d", row), fmt.Sprintf("I%d", row), st.num)
		row++

		for _, tx := range card.Transactions {
			_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("A%d", row), tx.Date.Format("2006-01-02"))
			_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("B%d", row), tx.EntryNumber)
			_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("C%d", row), tx.Reference)
			_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("D%d", row), FormatJournalShiftLabel(tx.Shift, tx.EntryType, tx.EntryNumber, tx.IsManual))
			_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("E%d", row), tx.SourceLabel)
			_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("F%d", row), tx.Description)
			_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("G%d", row), tx.Debet)
			_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("H%d", row), tx.Kredit)
			_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("I%d", row), tx.Balance)
			_ = fExcel.SetCellStyle(sheetName, fmt.Sprintf("G%d", row), fmt.Sprintf("I%d", row), st.num)
			row++
		}

		_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("A%d", row), fmt.Sprintf("TOTAL & SALDO AKHIR (%s - %s)", card.AccountCode, card.AccountName))
		_ = fExcel.MergeCell(sheetName, fmt.Sprintf("A%d", row), fmt.Sprintf("F%d", row))
		_ = fExcel.SetCellStyle(sheetName, fmt.Sprintf("A%d", row), fmt.Sprintf("F%d", row), st.totalLabel)
		_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("G%d", row), card.TotalDebet)
		_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("H%d", row), card.TotalKredit)
		_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("I%d", row), card.EndingBalance)
		_ = fExcel.SetCellStyle(sheetName, fmt.Sprintf("G%d", row), fmt.Sprintf("I%d", row), st.totalNum)
		row += 2
	}

	if activeAccountCount == 0 {
		_ = fExcel.SetCellValue(sheetName, "A4", "Tidak ada mutasi buku besar pada periode yang dipilih.")
		_ = fExcel.SetCellStyle(sheetName, "A4", "A4", st.subtitle)
	}

	colWidths := map[string]float64{"A": 14, "B": 28, "C": 22, "D": 18, "E": 20, "F": 40, "G": 18, "H": 18, "I": 20}
	for col, w := range colWidths {
		_ = fExcel.SetColWidth(sheetName, col, col, w)
	}
	return nil
}

func (s *AccountingService) writeCOASheet(fExcel *excelize.File, locTitle string, st excelExportStyles) error {
	sheetName := "Bagan Akun (COA)"
	_, err := fExcel.NewSheet(sheetName)
	if err != nil {
		return err
	}

	var accounts []domain.Account
	if err := s.DB.Order("code asc").Find(&accounts).Error; err != nil {
		return err
	}

	_ = fExcel.SetCellValue(sheetName, "A1", "BAGAN AKUN STANDAR (CHART OF ACCOUNTS)")
	_ = fExcel.SetCellStyle(sheetName, "A1", "A1", st.title)
	_ = fExcel.SetCellValue(sheetName, "A2", fmt.Sprintf("Toko: %s | Total Akun: %d", locTitle, len(accounts)))
	_ = fExcel.SetCellStyle(sheetName, "A2", "A2", st.subtitle)

	headers := []string{"No", "Kode Akun", "Nama Akun", "Level", "Tipe Akun", "Posisi Normal", "Klasifikasi Fiskal", "Saldo Awal (Rp)", "Sumber", "Keterangan"}
	for i, h := range headers {
		cell, _ := excelize.CoordinatesToCellName(i+1, 4)
		_ = fExcel.SetCellValue(sheetName, cell, h)
	}
	_ = fExcel.SetCellStyle(sheetName, "A4", "J4", st.header)
	_ = fExcel.SetRowHeight(sheetName, 4, 24)

	row := 5
	for idx, acc := range accounts {
		sourceStr := "Otomatis"
		if acc.IsManual {
			sourceStr = "Manual"
		}
		levelStr := "Detail"
		if acc.IsHeader {
			levelStr = "Header / Grup"
		}
		fiscal := acc.FiscalClassification
		if fiscal == "" {
			fiscal = "DEDUCTIBLE"
		}
		_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("A%d", row), idx+1)
		_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("B%d", row), acc.Code)
		_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("C%d", row), acc.Name)
		_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("D%d", row), levelStr)
		_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("E%d", row), acc.Type)
		_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("F%d", row), acc.NormalPosition)
		_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("G%d", row), fiscal)
		_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("H%d", row), acc.InitialBalance)
		_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("I%d", row), sourceStr)
		_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("J%d", row), acc.Description)
		_ = fExcel.SetCellStyle(sheetName, fmt.Sprintf("H%d", row), fmt.Sprintf("H%d", row), st.num)
		row++
	}

	colWidths := map[string]float64{"A": 6, "B": 12, "C": 34, "D": 15, "E": 14, "F": 15, "G": 18, "H": 18, "I": 13, "J": 38}
	for col, w := range colWidths {
		_ = fExcel.SetColWidth(sheetName, col, col, w)
	}
	return nil
}

func (s *AccountingService) writePiutangSheet(fExcel *excelize.File, f domain.JournalFilter, locTitle, periodeStr string, st excelExportStyles) error {
	sheetName := "Piutang Dagang"
	_, err := fExcel.NewSheet(sheetName)
	if err != nil {
		return err
	}

	q := s.DB.Model(&domain.PiutangDagang{}).Preload("Customer")
	if f.StartDate != "" && f.EndDate != "" {
		q = q.Where("tanggal BETWEEN ? AND ?", f.StartDate+" 00:00:00", f.EndDate+" 23:59:59")
	} else if f.StartDate != "" {
		q = q.Where("tanggal >= ?", f.StartDate+" 00:00:00")
	} else if f.EndDate != "" {
		q = q.Where("tanggal <= ?", f.EndDate+" 23:59:59")
	}
	if f.Location != "" && !strings.EqualFold(f.Location, "Semua Toko") {
		if strings.EqualFold(f.Location, "Toko Utama") || strings.EqualFold(f.Location, "Pusat") {
			q = q.Where("sales_invoice IN (SELECT DISTINCT invoice FROM sales WHERE deleted_at IS NULL AND (location = 'Toko Utama' OR location = 'Pusat' OR location = '' OR location IS NULL))")
		} else {
			q = q.Where("sales_invoice IN (SELECT DISTINCT invoice FROM sales WHERE deleted_at IS NULL AND location = ?)", f.Location)
		}
	}

	var records []domain.PiutangDagang
	if err := q.Order("tanggal desc, id desc").Find(&records).Error; err != nil {
		return err
	}

	_ = fExcel.SetCellValue(sheetName, "A1", "BUKU PEMBANTU PIUTANG DAGANG")
	_ = fExcel.SetCellStyle(sheetName, "A1", "A1", st.title)
	_ = fExcel.SetCellValue(sheetName, "A2", fmt.Sprintf("Toko: %s | Periode: %s | Total Data: %d", locTitle, periodeStr, len(records)))
	_ = fExcel.SetCellStyle(sheetName, "A2", "A2", st.subtitle)

	headers := []string{"No", "Tanggal", "Nama Pelanggan", "No. HP", "No. Invoice", "Saldo Awal (Rp)", "Debet / Tagihan (Rp)", "Kredit / Bayar (Rp)", "Saldo Akhir (Rp)", "Status", "Sumber", "Keterangan"}
	for i, h := range headers {
		cell, _ := excelize.CoordinatesToCellName(i+1, 4)
		_ = fExcel.SetCellValue(sheetName, cell, h)
	}
	_ = fExcel.SetCellStyle(sheetName, "A4", "L4", st.header)
	_ = fExcel.SetRowHeight(sheetName, 4, 24)

	row := 5
	var sumAwal, sumDebet, sumKredit, sumAkhir float64
	for idx, p := range records {
		custName := p.CustomerName
		if custName == "" && p.Customer.ID > 0 {
			custName = p.Customer.Name
		}
		custPhone := p.CustomerPhone
		if custPhone == "" && p.Customer.ID > 0 {
			custPhone = p.Customer.PhoneNumber
		}

		_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("A%d", row), idx+1)
		_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("B%d", row), p.Tanggal.Format("2006-01-02"))
		_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("C%d", row), custName)
		_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("D%d", row), custPhone)
		_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("E%d", row), p.SalesInvoice)
		_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("F%d", row), p.SaldoAwal)
		_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("G%d", row), p.Debet)
		_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("H%d", row), p.Kredit)
		_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("I%d", row), p.SaldoAkhir)
		pSource := "Otomatis"
		if p.IsManual {
			pSource = "Manual"
		}
		_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("J%d", row), p.Status)
		_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("K%d", row), pSource)
		_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("L%d", row), p.Keterangan)
		_ = fExcel.SetCellStyle(sheetName, fmt.Sprintf("F%d", row), fmt.Sprintf("I%d", row), st.num)

		sumAwal += p.SaldoAwal
		sumDebet += p.Debet
		sumKredit += p.Kredit
		sumAkhir += p.SaldoAkhir
		row++
	}

	_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("A%d", row), "TOTAL")
	_ = fExcel.SetCellStyle(sheetName, fmt.Sprintf("A%d", row), fmt.Sprintf("E%d", row), st.totalLabel)
	_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("F%d", row), sumAwal)
	_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("G%d", row), sumDebet)
	_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("H%d", row), sumKredit)
	_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("I%d", row), sumAkhir)
	_ = fExcel.SetCellStyle(sheetName, fmt.Sprintf("F%d", row), fmt.Sprintf("I%d", row), st.totalNum)
	_ = fExcel.SetCellStyle(sheetName, fmt.Sprintf("J%d", row), fmt.Sprintf("L%d", row), st.totalLabel)

	colWidths := map[string]float64{
		"A": 6, "B": 13, "C": 26, "D": 16, "E": 22, "F": 18, "G": 20, "H": 20, "I": 18, "J": 14, "K": 13, "L": 34,
	}
	for col, w := range colWidths {
		_ = fExcel.SetColWidth(sheetName, col, col, w)
	}
	return nil
}

func (s *AccountingService) writeIncomeStatementSheet(fExcel *excelize.File, f domain.JournalFilter, locTitle, periodeStr string, st excelExportStyles) error {
	sheetName := "Laba Rugi"
	_, err := fExcel.NewSheet(sheetName)
	if err != nil {
		return err
	}

	rep, err := s.GetIncomeStatement(f.StartDate, f.EndDate, f.Location, f.CostCenter, "", "")
	if err != nil {
		return err
	}

	_ = fExcel.SetCellValue(sheetName, "A1", "LAPORAN LABA RUGI KOMERSIAL (STANDAR SAK)")
	_ = fExcel.SetCellStyle(sheetName, "A1", "A1", st.title)
	_ = fExcel.SetCellValue(sheetName, "A2", fmt.Sprintf("Toko: %s | Periode: %s s/d %s", locTitle, rep.StartDate, rep.EndDate))
	_ = fExcel.SetCellStyle(sheetName, "A2", "A2", st.subtitle)

	headers := []string{"Kode Akun", "Nama Akun / Pos", "Klasifikasi Fiskal", "Nominal (Rp)"}
	for i, h := range headers {
		cell, _ := excelize.CoordinatesToCellName(i+1, 4)
		_ = fExcel.SetCellValue(sheetName, cell, h)
	}
	_ = fExcel.SetCellStyle(sheetName, "A4", "D4", st.header)
	_ = fExcel.SetRowHeight(sheetName, 4, 24)

	row := 5
	writeSection := func(sec domain.FinancialReportSection) {
		_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("A%d", row), strings.ToUpper(sec.Title))
		_ = fExcel.MergeCell(sheetName, fmt.Sprintf("A%d", row), fmt.Sprintf("D%d", row))
		_ = fExcel.SetCellStyle(sheetName, fmt.Sprintf("A%d", row), fmt.Sprintf("D%d", row), st.section)
		row++
		for _, ln := range sec.Lines {
			_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("A%d", row), ln.AccountCode)
			_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("B%d", row), ln.AccountName)
			_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("C%d", row), ln.FiscalClassification)
			_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("D%d", row), ln.Amount)
			_ = fExcel.SetCellStyle(sheetName, fmt.Sprintf("D%d", row), fmt.Sprintf("D%d", row), st.num)
			row++
		}
		_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("A%d", row), fmt.Sprintf("Total %s", sec.Title))
		_ = fExcel.MergeCell(sheetName, fmt.Sprintf("A%d", row), fmt.Sprintf("C%d", row))
		_ = fExcel.SetCellStyle(sheetName, fmt.Sprintf("A%d", row), fmt.Sprintf("C%d", row), st.totalLabel)
		_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("D%d", row), sec.Subtotal)
		_ = fExcel.SetCellStyle(sheetName, fmt.Sprintf("D%d", row), fmt.Sprintf("D%d", row), st.totalNum)
		row += 2
	}

	writeSummary := func(label string, val float64) {
		_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("A%d", row), label)
		_ = fExcel.MergeCell(sheetName, fmt.Sprintf("A%d", row), fmt.Sprintf("C%d", row))
		_ = fExcel.SetCellStyle(sheetName, fmt.Sprintf("A%d", row), fmt.Sprintf("C%d", row), st.totalLabel)
		_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("D%d", row), val)
		_ = fExcel.SetCellStyle(sheetName, fmt.Sprintf("D%d", row), fmt.Sprintf("D%d", row), st.totalNum)
		row += 2
	}

	writeSection(rep.Revenue)
	writeSection(rep.COGS)
	writeSummary("LABA KOTOR (GROSS PROFIT)", rep.GrossProfit)
	writeSection(rep.OperatingExpenses)
	writeSummary("LABA OPERASIONAL (EBIT)", rep.OperatingProfit)
	if len(rep.TaxExpenses.Lines) > 0 {
		writeSection(rep.TaxExpenses)
	}
	writeSummary("LABA BERSIH (NET PROFIT)", rep.NetProfit)

	colWidths := map[string]float64{"A": 14, "B": 40, "C": 20, "D": 22}
	for col, w := range colWidths {
		_ = fExcel.SetColWidth(sheetName, col, col, w)
	}
	return nil
}

func (s *AccountingService) writeBalanceSheetSheet(fExcel *excelize.File, f domain.JournalFilter, locTitle string, st excelExportStyles) error {
	sheetName := "Neraca"
	_, err := fExcel.NewSheet(sheetName)
	if err != nil {
		return err
	}

	asOf := f.EndDate
	if asOf == "" {
		asOf = time.Now().Format("2006-01-02")
	}
	rep, err := s.GetBalanceSheet(asOf, f.Location, f.CostCenter)
	if err != nil {
		return err
	}

	_ = fExcel.SetCellValue(sheetName, "A1", "NERACA KOMERSIAL (BALANCE SHEET — STANDAR SAK)")
	_ = fExcel.SetCellStyle(sheetName, "A1", "A1", st.title)
	_ = fExcel.SetCellValue(sheetName, "A2", fmt.Sprintf("Toko: %s | Per Tanggal: %s", locTitle, rep.AsOfDate))
	_ = fExcel.SetCellStyle(sheetName, "A2", "A2", st.subtitle)

	headers := []string{"Kode Akun", "Nama Akun / Pos", "Kelompok", "Saldo (Rp)"}
	for i, h := range headers {
		cell, _ := excelize.CoordinatesToCellName(i+1, 4)
		_ = fExcel.SetCellValue(sheetName, cell, h)
	}
	_ = fExcel.SetCellStyle(sheetName, "A4", "D4", st.header)
	_ = fExcel.SetRowHeight(sheetName, 4, 24)

	row := 5
	writeSec := func(sec domain.FinancialReportSection) {
		_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("A%d", row), strings.ToUpper(sec.Title))
		_ = fExcel.MergeCell(sheetName, fmt.Sprintf("A%d", row), fmt.Sprintf("D%d", row))
		_ = fExcel.SetCellStyle(sheetName, fmt.Sprintf("A%d", row), fmt.Sprintf("D%d", row), st.section)
		row++
		for _, ln := range sec.Lines {
			_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("A%d", row), ln.AccountCode)
			_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("B%d", row), ln.AccountName)
			_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("C%d", row), ln.AccountGroup)
			_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("D%d", row), ln.Amount)
			_ = fExcel.SetCellStyle(sheetName, fmt.Sprintf("D%d", row), fmt.Sprintf("D%d", row), st.num)
			row++
		}
		_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("A%d", row), fmt.Sprintf("Subtotal %s", sec.Title))
		_ = fExcel.MergeCell(sheetName, fmt.Sprintf("A%d", row), fmt.Sprintf("C%d", row))
		_ = fExcel.SetCellStyle(sheetName, fmt.Sprintf("A%d", row), fmt.Sprintf("C%d", row), st.totalLabel)
		_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("D%d", row), sec.Subtotal)
		_ = fExcel.SetCellStyle(sheetName, fmt.Sprintf("D%d", row), fmt.Sprintf("D%d", row), st.totalNum)
		row += 2
	}

	writeTotal := func(label string, val float64) {
		_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("A%d", row), label)
		_ = fExcel.MergeCell(sheetName, fmt.Sprintf("A%d", row), fmt.Sprintf("C%d", row))
		_ = fExcel.SetCellStyle(sheetName, fmt.Sprintf("A%d", row), fmt.Sprintf("C%d", row), st.totalLabel)
		_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("D%d", row), val)
		_ = fExcel.SetCellStyle(sheetName, fmt.Sprintf("D%d", row), fmt.Sprintf("D%d", row), st.totalNum)
		row += 2
	}

	writeSec(rep.CurrentAssets)
	writeSec(rep.FixedAssets)
	if len(rep.OtherAssets.Lines) > 0 {
		writeSec(rep.OtherAssets)
	}
	writeTotal("TOTAL ASET", rep.TotalAssets)

	writeSec(rep.CurrentLiabilities)
	if len(rep.LongTermLiabilities.Lines) > 0 {
		writeSec(rep.LongTermLiabilities)
	}
	writeTotal("TOTAL LIABILITAS", rep.TotalLiabilities)

	writeSec(rep.Equity)
	_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("A%d", row), "3104")
	_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("B%d", row), "LABA (RUGI) TAHUN BERJALAN (OTOMATIS)")
	_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("C%d", row), "EQUITY")
	_ = fExcel.SetCellValue(sheetName, fmt.Sprintf("D%d", row), rep.CurrentYearEarnings)
	_ = fExcel.SetCellStyle(sheetName, fmt.Sprintf("D%d", row), fmt.Sprintf("D%d", row), st.num)
	row++
	writeTotal("TOTAL EKUITAS", rep.TotalEquity)
	writeTotal("TOTAL LIABILITAS + EKUITAS", rep.TotalLiabilitiesAndEquity)

	colWidths := map[string]float64{"A": 14, "B": 42, "C": 22, "D": 22}
	for col, w := range colWidths {
		_ = fExcel.SetColWidth(sheetName, col, col, w)
	}
	return nil
}

var allAccountingExportSheetOrder = []string{
	"buku_harian",
	"rekapitulasi",
	"buku_besar",
	"bagan_akun",
	"piutang",
	"laba_rugi",
	"neraca",
}

func normalizeAccountingExportSheetKey(token string) string {
	switch strings.ToLower(strings.TrimSpace(token)) {
	case "buku_harian", "buku-harian", "jurnal", "tab-jurnal", "jurnal_umum":
		return "buku_harian"
	case "rekapitulasi", "rekap", "tab-rekap", "neraca_saldo", "rekapitulasi_jurnal":
		return "rekapitulasi"
	case "buku_besar", "buku-besar", "ledger", "tab-ledger":
		return "buku_besar"
	case "bagan_akun", "bagan-akun", "coa", "tab-coa":
		return "bagan_akun"
	case "piutang", "tab-piutang", "piutang_dagang", "ar":
		return "piutang"
	case "laba_rugi", "laba-rugi", "income_statement", "profit_loss", "lr":
		return "laba_rugi"
	case "neraca", "balance_sheet", "bs":
		return "neraca"
	default:
		return ""
	}
}

func parseSelectedExportSheets(raw string) ([]string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.EqualFold(trimmed, "all") || strings.EqualFold(trimmed, "semua") {
		return append([]string(nil), allAccountingExportSheetOrder...), nil
	}
	chosen := make(map[string]bool)
	for _, part := range strings.Split(trimmed, ",") {
		if k := normalizeAccountingExportSheetKey(part); k != "" {
			chosen[k] = true
		}
	}
	var result []string
	for _, canonical := range allAccountingExportSheetOrder {
		if chosen[canonical] {
			result = append(result, canonical)
		}
	}
	if len(result) == 0 {
		return nil, fmt.Errorf("minimal pilih 1 sheet laporan yang valid untuk di-export")
	}
	return result, nil
}
