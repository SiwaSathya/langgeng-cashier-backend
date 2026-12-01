package service_test

import (
	"backend-cashier/db"
	"backend-cashier/domain"
	"backend-cashier/service"
	"bytes"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/xuri/excelize/v2"
)

func TestResolveJournalSourceAndShiftLabels(t *testing.T) {
	if got := service.ResolveJournalSourceLabel("AUTO_SALES", "JV-SALES-123", false); got != "Penjualan POS" {
		t.Fatalf("expected Penjualan POS, got %q", got)
	}
	if got := service.ResolveJournalSourceLabel("", "JV-PELUNASAN-123", false); got != "Pelunasan Piutang" {
		t.Fatalf("expected Pelunasan Piutang, got %q", got)
	}
	if got := service.ResolveJournalSourceLabel("AUTO_EXPENSE", "JV-EXP-ID10-123", false); got != "Pengeluaran Kas" {
		t.Fatalf("expected Pengeluaran Kas, got %q", got)
	}
	if got := service.ResolveJournalSourceLabel("GENERAL", "JV-MAN-123", true); got != "Jurnal Manual" {
		t.Fatalf("expected Jurnal Manual, got %q", got)
	}

	s1 := uint(1)
	if got := service.FormatJournalShiftLabel(&s1, "AUTO_SALES", "JV-SALES-123", false); got != "Shift 1" {
		t.Fatalf("expected Shift 1, got %q", got)
	}
	if got := service.FormatJournalShiftLabel(nil, "AUTO_SALES", "JV-SALES-123", false); got != "Belum Tutup Shift" {
		t.Fatalf("expected Belum Tutup Shift, got %q", got)
	}
	if got := service.FormatJournalShiftLabel(nil, "GENERAL", "JV-MAN-123", true); got != "Non-Shift (Manual)" {
		t.Fatalf("expected Non-Shift (Manual), got %q", got)
	}
}

func TestJournalShiftFilterAndSourceLabel(t *testing.T) {
	setupFeatureTestDB(t)
	database := db.Postgres.DB

	accountingSvc := service.NewAccountingService(database)
	txSvc := service.NewTransactionService(database, accountingSvc)
	expSvc := service.NewExpenseService(database, accountingSvc)

	if _, err := accountingSvc.EnsureStandardAccounts(database); err != nil {
		t.Fatalf("gagal memastikan akun standar: %v", err)
	}

	var kasAcc, bebanAcc domain.Account
	if err := database.Where("code = ?", "1101").First(&kasAcc).Error; err != nil {
		t.Fatalf("akun 1101 KAS tidak ditemukan: %v", err)
	}
	if err := database.Where("code = ?", "6104").First(&bebanAcc).Error; err != nil {
		t.Fatalf("akun 6104 tidak ditemukan: %v", err)
	}

	var product domain.Product
	var user domain.User
	if err := database.First(&product).Error; err != nil {
		t.Skip("skip karena tidak ada data product di DB test")
	}
	if err := database.First(&user).Error; err != nil {
		t.Skip("skip karena tidak ada data user di DB test")
	}

	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	testDate := time.Date(2026, 12, 5, 11, 0, 0, 0, time.Local)
	startDate := "2026-12-01"
	endDate := "2026-12-10"
	testLoc := "Toko Shift Test " + suffix

	inv1 := "INV-SH1-" + suffix
	inv2 := "INV-SH2-" + suffix

	// 1. Sales 1 (akan ditutup ke Shift 1)
	sale1 := domain.Sales{
		Invoice:       inv1,
		ProductID:     product.ID,
		UserID:        user.ID,
		MemberName:    "Customer Shift 1",
		Qty:           1,
		HJual:         300000,
		TotalNetto:    300000,
		AmountPaid:    300000,
		PaymentMethod: "Tunai",
		Status:        "Lunas",
		Location:      testLoc,
	}
	sale1.CreatedAt = testDate
	if err := database.Create(&sale1).Error; err != nil {
		t.Fatalf("gagal buat sale1: %v", err)
	}
	accountingSvc.AutoPostSalesJournal(database, inv1, "Tunai", 300000, 300000, false, testDate, testLoc)

	// 2. Sales 2 (akan ditutup ke Shift 2)
	sale2 := domain.Sales{
		Invoice:       inv2,
		ProductID:     product.ID,
		UserID:        user.ID,
		MemberName:    "Customer Shift 2",
		Qty:           1,
		HJual:         450000,
		TotalNetto:    450000,
		AmountPaid:    450000,
		PaymentMethod: "Tunai",
		Status:        "Lunas",
		Location:      testLoc,
	}
	sale2.CreatedAt = testDate
	if err := database.Create(&sale2).Error; err != nil {
		t.Fatalf("gagal buat sale2: %v", err)
	}
	accountingSvc.AutoPostSalesJournal(database, inv2, "Tunai", 450000, 450000, false, testDate, testLoc)

	// 3. Expense (akan ditutup ke Shift 2)
	exp := domain.Expense{
		Tanggal:   testDate,
		Nota:      "EXP-SH2-" + suffix,
		Deskripsi: "Bensin Kurir Shift 2 " + suffix,
		Kategori:  "Transport",
		Total:     50000,
		Location:  testLoc,
		UserID:    user.ID,
	}
	if err := database.Create(&exp).Error; err != nil {
		t.Fatalf("gagal buat expense: %v", err)
	}
	if err := accountingSvc.AutoPostExpenseJournal(database, exp.Nota, exp.Deskripsi, exp.Kategori, exp.Location, exp.Total, exp.Tanggal, exp.ID); err != nil {
		t.Fatalf("gagal AutoPostExpenseJournal: %v", err)
	}

	// 4. Jurnal Manual dengan Shift 1
	s1 := uint(1)
	manualJournal, err := accountingSvc.CreateJournalEntry(domain.CreateJournalRequest{
		Date:        "2026-12-05",
		Description: "Setoran Modal Kas Shift 1 " + suffix,
		Reference:   "MAN-SH1-" + suffix,
		Location:    testLoc,
		Shift:       &s1,
		Status:      "POSTED",
		Items: []domain.JournalItemRequest{
			{AccountID: kasAcc.ID, Description: "Kas masuk manual shift 1", Debet: 100000, Kredit: 0},
			{AccountID: bebanAcc.ID, Description: "Koreksi beban shift 1", Debet: 0, Kredit: 100000},
		},
	}, domain.AccountingActor{UserID: user.ID, Name: user.Name, Role: "akuntan"})
	if err != nil {
		t.Fatalf("gagal buat manual journal: %v", err)
	}

	t.Cleanup(func() {
		var jIDs []uint
		database.Model(&domain.JournalEntry{}).Where("location = ?", testLoc).Pluck("id", &jIDs)
		if len(jIDs) > 0 {
			database.Unscoped().Where("journal_entry_id IN ?", jIDs).Delete(&domain.JournalItem{})
			database.Unscoped().Where("id IN ?", jIDs).Delete(&domain.JournalEntry{})
		}
		database.Unscoped().Delete(&sale1)
		database.Unscoped().Delete(&sale2)
		database.Unscoped().Delete(&exp)
		if manualJournal != nil && manualJournal.ID > 0 {
			database.Unscoped().Where("journal_entry_id = ?", manualJournal.ID).Delete(&domain.JournalItem{})
			database.Unscoped().Delete(manualJournal)
		}
	})

	// Sebelum tutup shift: sale1, sale2, exp harus masuk filter shift=unclosed
	unclosedEntries, totalUnclosed, err := accountingSvc.GetAllJournalEntries(domain.JournalFilter{
		StartDate: startDate,
		EndDate:   endDate,
		Location:  testLoc,
		Shift:     "unclosed",
		Limit:     50,
	})
	if err != nil {
		t.Fatalf("GetAllJournalEntries unclosed error: %v", err)
	}
	if totalUnclosed != 3 || len(unclosedEntries) != 3 {
		t.Fatalf("expected 3 unclosed entries before CloseShift, got total=%d len=%d", totalUnclosed, len(unclosedEntries))
	}

	// Tutup Shift real-time: sale1 -> Shift 1, sale2 -> Shift 2, exp -> Shift 2
	if err := txSvc.CloseShiftByInvoice(inv1, 1); err != nil {
		t.Fatalf("CloseShiftByInvoice sale1 error: %v", err)
	}
	if err := txSvc.CloseShiftByInvoice(inv2, 2); err != nil {
		t.Fatalf("CloseShiftByInvoice sale2 error: %v", err)
	}
	if err := expSvc.CloseShiftByID(strconv.Itoa(int(exp.ID)), 2); err != nil {
		t.Fatalf("ExpenseService.CloseShiftByID error: %v", err)
	}

	// Filter Buku Harian Shift 1 -> harus berisi sale1 + manualJournal
	sh1Entries, totalSh1, err := accountingSvc.GetAllJournalEntries(domain.JournalFilter{
		StartDate: startDate,
		EndDate:   endDate,
		Location:  testLoc,
		Shift:     "1",
		Limit:     50,
	})
	if err != nil {
		t.Fatalf("GetAllJournalEntries shift=1 error: %v", err)
	}
	if totalSh1 != 2 {
		t.Fatalf("expected 2 entries in Shift 1 (sale1 + manual), got %d", totalSh1)
	}
	foundSale1 := false
	foundManual := false
	for _, e := range sh1Entries {
		if e.Shift == nil || *e.Shift != 1 {
			t.Fatalf("expected shift=1 on entry %s, got %v", e.EntryNumber, e.Shift)
		}
		if e.Reference == inv1 {
			foundSale1 = true
			if e.SourceLabel != "Penjualan POS" {
				t.Fatalf("expected SourceLabel 'Penjualan POS', got %q", e.SourceLabel)
			}
		}
		if e.Reference == "MAN-SH1-"+suffix {
			foundManual = true
			if e.SourceLabel != "Jurnal Manual" {
				t.Fatalf("expected SourceLabel 'Jurnal Manual', got %q", e.SourceLabel)
			}
		}
	}
	if !foundSale1 || !foundManual {
		t.Fatalf("missing expected Shift 1 entries: foundSale1=%v foundManual=%v", foundSale1, foundManual)
	}

	// Filter Buku Harian Shift 2 -> harus berisi sale2 + exp
	sh2Entries, totalSh2, err := accountingSvc.GetAllJournalEntries(domain.JournalFilter{
		StartDate: startDate,
		EndDate:   endDate,
		Location:  testLoc,
		Shift:     "2",
		Limit:     50,
	})
	if err != nil {
		t.Fatalf("GetAllJournalEntries shift=2 error: %v", err)
	}
	if totalSh2 != 2 {
		t.Fatalf("expected 2 entries in Shift 2 (sale2 + exp), got %d", totalSh2)
	}
	foundSale2 := false
	foundExp := false
	for _, e := range sh2Entries {
		if e.Shift == nil || *e.Shift != 2 {
			t.Fatalf("expected shift=2 on entry %s, got %v", e.EntryNumber, e.Shift)
		}
		if e.Reference == inv2 && e.SourceLabel == "Penjualan POS" {
			foundSale2 = true
		}
		if e.Reference == exp.Nota && e.SourceLabel == "Pengeluaran Kas" {
			foundExp = true
		}
	}
	if !foundSale2 || !foundExp {
		t.Fatalf("missing expected Shift 2 entries: foundSale2=%v foundExp=%v", foundSale2, foundExp)
	}

	// Cek Buku Besar 1101 KAS dengan filter Shift 2
	ledgerCardsSh2, err := accountingSvc.GetGeneralLedger(kasAcc.ID, startDate, endDate, testLoc, "2")
	if err != nil {
		t.Fatalf("GetGeneralLedger shift=2 error: %v", err)
	}
	if len(ledgerCardsSh2) != 1 {
		t.Fatalf("expected 1 ledger card for 1101 KAS, got %d", len(ledgerCardsSh2))
	}
	kasTxs := ledgerCardsSh2[0].Transactions
	if len(kasTxs) != 2 {
		t.Fatalf("expected 2 KAS transactions in Shift 2, got %d", len(kasTxs))
	}
	for _, txItem := range kasTxs {
		if txItem.Shift == nil || *txItem.Shift != 2 {
			t.Fatalf("expected KAS ledger shift=2, got %v", txItem.Shift)
		}
		if txItem.SourceLabel != "Penjualan POS" && txItem.SourceLabel != "Pengeluaran Kas" {
			t.Fatalf("unexpected KAS ledger SourceLabel: %q", txItem.SourceLabel)
		}
	}

	// Cek Export Excel Akuntansi dengan filter Shift 2
	xlsxBytes, err := accountingSvc.ExportJournalsExcel(domain.JournalFilter{
		StartDate: startDate,
		EndDate:   endDate,
		Location:  testLoc,
		Shift:     "2",
	})
	if err != nil {
		t.Fatalf("ExportJournalsExcel shift=2 error: %v", err)
	}
	wb, err := excelize.OpenReader(bytes.NewReader(xlsxBytes))
	if err != nil {
		t.Fatalf("gagal membaca workbook excel: %v", err)
	}
	defer wb.Close()

	rowsBH, err := wb.GetRows("Buku Harian")
	if err != nil {
		t.Fatalf("gagal baca sheet Buku Harian: %v", err)
	}
	joinedBH := ""
	for _, r := range rowsBH {
		joinedBH += strings.Join(r, " | ") + "\n"
	}
	if !strings.Contains(joinedBH, "Shift 2") || !strings.Contains(joinedBH, "Penjualan POS") || !strings.Contains(joinedBH, "Pengeluaran Kas") {
		t.Fatalf("sheet Buku Harian tidak memuat info Shift 2 / sumber transaksi yang diharapkan:\n%s", joinedBH)
	}
	if strings.Contains(joinedBH, "MAN-SH1-"+suffix) {
		t.Fatalf("sheet Buku Harian Shift 2 tidak boleh memuat transaksi Shift 1")
	}

	// Undo Shift sale1 -> shift di journal_entries harus kembali NULL
	if err := txSvc.UndoShiftByInvoice(inv1); err != nil {
		t.Fatalf("UndoShiftByInvoice sale1 error: %v", err)
	}
	afterUndoUnclosed, totalAfterUndo, err := accountingSvc.GetAllJournalEntries(domain.JournalFilter{
		StartDate: startDate,
		EndDate:   endDate,
		Location:  testLoc,
		Shift:     "unclosed",
		Limit:     50,
	})
	if err != nil {
		t.Fatalf("GetAllJournalEntries after undo error: %v", err)
	}
	if totalAfterUndo != 1 || len(afterUndoUnclosed) != 1 || afterUndoUnclosed[0].Reference != inv1 {
		t.Fatalf("expected sale1 back in unclosed after UndoShift, got total=%d", totalAfterUndo)
	}
}
