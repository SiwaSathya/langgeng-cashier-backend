package service_test

import (
	"backend-cashier/db"
	"backend-cashier/domain"
	"backend-cashier/service"
	"bytes"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/xuri/excelize/v2"
)

func TestExportAccountingExcelMultiSheet(t *testing.T) {
	setupFeatureTestDB(t)
	database := db.Postgres.DB
	accountingSvc := service.NewAccountingService(database)

	if _, err := accountingSvc.EnsureStandardAccounts(database); err != nil {
		t.Fatalf("gagal memastikan akun standar: %v", err)
	}

	var kasAcc, bebanAcc domain.Account
	if err := database.Where("code = ?", "1101").First(&kasAcc).Error; err != nil {
		t.Fatalf("akun 1101 tidak ditemukan: %v", err)
	}
	if err := database.Where("code = ?", "6104").First(&bebanAcc).Error; err != nil {
		t.Fatalf("akun 6104 tidak ditemukan: %v", err)
	}

	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	testDate := time.Date(2026, 11, 15, 10, 0, 0, 0, time.Local)
	testRef := "EXP-XLS-" + suffix
	testInv := "INV-XLS-" + suffix
	testLoc := "Toko Sudirman"
	testCustomer := "Pelanggan Export Excel " + suffix

	// 1. Buat 1 jurnal uji seimbang (Debet Beban 125.000, Kredit Kas 125.000)
	journal := domain.JournalEntry{
		EntryNumber: "JV-XLS-" + suffix,
		Date:        testDate,
		Description: "Biaya Operasional Uji Export " + suffix,
		Reference:   testRef,
		Location:    testLoc,
		Status:      "POSTED",
		IsChecked:   true,
		Items: []domain.JournalItem{
			{
				AccountID:   bebanAcc.ID,
				Description: "Listrik Toko Sudirman " + suffix,
				Debet:       125000,
				Kredit:      0,
			},
			{
				AccountID:   kasAcc.ID,
				Description: "Pembayaran Kas " + suffix,
				Debet:       0,
				Kredit:      125000,
			},
		},
	}
	if err := database.Create(&journal).Error; err != nil {
		t.Fatalf("gagal membuat jurnal uji: %v", err)
	}

	// 2. Buat 1 sales + piutang dagang uji di lokasi yang sama agar muncul di sheet Piutang Dagang
	var product domain.Product
	var user domain.User
	hasSalesFixtures := database.First(&product).Error == nil && database.First(&user).Error == nil

	var sale domain.Sales
	if hasSalesFixtures {
		sale = domain.Sales{
			Invoice:       testInv,
			ProductID:     product.ID,
			UserID:        user.ID,
			MemberName:    testCustomer,
			Qty:           1,
			HJual:         500000,
			TotalNetto:    500000,
			AmountPaid:    200000,
			PaymentMethod: "Tunai",
			IsDp:          true,
			Status:        "Belum Lunas",
			Location:      testLoc,
		}
		if err := database.Create(&sale).Error; err != nil {
			t.Fatalf("gagal membuat sales uji: %v", err)
		}
	}

	piutang := domain.PiutangDagang{
		Tanggal:       testDate,
		CustomerName:  testCustomer,
		CustomerPhone: "08123456789",
		SalesInvoice:  testInv,
		SaldoAwal:     0,
		Debet:         500000,
		Kredit:        200000,
		SaldoAkhir:    300000,
		Status:        "Belum Lunas",
		Keterangan:    "DP Piutang Uji Export " + suffix,
	}
	if err := database.Create(&piutang).Error; err != nil {
		t.Fatalf("gagal membuat piutang uji: %v", err)
	}

	t.Cleanup(func() {
		database.Unscoped().Where("journal_entry_id = ?", journal.ID).Delete(&domain.JournalItem{})
		database.Unscoped().Delete(&journal)
		database.Unscoped().Delete(&piutang)
		if hasSalesFixtures && sale.ID > 0 {
			database.Unscoped().Delete(&sale)
		}
	})

	filter := domain.JournalFilter{
		StartDate: "2026-11-01",
		EndDate:   "2026-11-30",
	}
	if hasSalesFixtures {
		filter.Location = testLoc
	}

	rawBytes, err := accountingSvc.ExportJournalsExcel(filter)
	if err != nil {
		t.Fatalf("ExportJournalsExcel gagal: %v", err)
	}
	if len(rawBytes) == 0 {
		t.Fatalf("ExportJournalsExcel mengembalikan byte kosong")
	}

	wb, err := excelize.OpenReader(bytes.NewReader(rawBytes))
	if err != nil {
		t.Fatalf("gagal membaca file xlsx hasil export: %v", err)
	}
	defer func() { _ = wb.Close() }()

	// Verifikasi tepat 7 sheet dengan nama & urutan sesuai modul Akuntansi Fase 1
	expectedSheets := []string{
		"Buku Harian",
		"Rekapitulasi Jurnal",
		"Buku Besar",
		"Bagan Akun (COA)",
		"Piutang Dagang",
		"Laba Rugi",
		"Neraca",
	}
	actualSheets := wb.GetSheetList()
	if len(actualSheets) != len(expectedSheets) {
		t.Fatalf("jumlah sheet harus %d (%v), got %d (%v)", len(expectedSheets), expectedSheets, len(actualSheets), actualSheets)
	}
	for i, want := range expectedSheets {
		if actualSheets[i] != want {
			t.Errorf("sheet[%d] = %q, ingin %q", i, actualSheets[i], want)
		}
	}

	// Sheet aktif default harus Buku Harian
	activeName := wb.GetSheetName(wb.GetActiveSheetIndex())
	if activeName != "Buku Harian" {
		t.Errorf("active sheet = %q, ingin \"Buku Harian\"", activeName)
	}

	// Helper untuk cek keberadaan teks di sebuah sheet
	sheetContains := func(sheet, needle string) bool {
		rows, err := wb.GetRows(sheet)
		if err != nil {
			t.Fatalf("gagal baca baris sheet %q: %v", sheet, err)
		}
		for _, r := range rows {
			for _, cell := range r {
				if strings.Contains(cell, needle) {
					return true
				}
			}
		}
		return false
	}

	// Sheet 1: Buku Harian
	if !sheetContains("Buku Harian", "LAPORAN BUKU HARIAN") {
		t.Errorf("sheet Buku Harian tidak memiliki judul laporan")
	}
	if !sheetContains("Buku Harian", testRef) {
		t.Errorf("sheet Buku Harian tidak memuat referensi jurnal uji %q", testRef)
	}

	// Sheet 2: Rekapitulasi Jurnal
	if !sheetContains("Rekapitulasi Jurnal", "REKAPITULASI JURNAL") {
		t.Errorf("sheet Rekapitulasi Jurnal tidak memiliki judul laporan")
	}
	if !sheetContains("Rekapitulasi Jurnal", "1101") || !sheetContains("Rekapitulasi Jurnal", "6104") {
		t.Errorf("sheet Rekapitulasi Jurnal tidak memuat akun 1101 dan 6104")
	}
	if !sheetContains("Rekapitulasi Jurnal", "SEIMBANG (BALANCED)") {
		t.Errorf("sheet Rekapitulasi Jurnal seharusnya menunjukkan status SEIMBANG (BALANCED)")
	}

	// Sheet 3: Buku Besar
	if !sheetContains("Buku Besar", "BUKU BESAR") {
		t.Errorf("sheet Buku Besar tidak memiliki judul laporan")
	}
	if !sheetContains("Buku Besar", testRef) {
		t.Errorf("sheet Buku Besar tidak memuat mutasi jurnal uji %q", testRef)
	}
	if !sheetContains("Buku Besar", "Saldo Awal Periode") {
		t.Errorf("sheet Buku Besar tidak memuat baris Saldo Awal Periode")
	}

	// Sheet 4: Bagan Akun (COA)
	if !sheetContains("Bagan Akun (COA)", "BAGAN AKUN STANDAR") {
		t.Errorf("sheet Bagan Akun (COA) tidak memiliki judul laporan")
	}
	if !sheetContains("Bagan Akun (COA)", "1101") {
		t.Errorf("sheet Bagan Akun (COA) tidak memuat akun standar 1101")
	}

	// Sheet 5: Piutang Dagang
	if !sheetContains("Piutang Dagang", "BUKU PEMBANTU PIUTANG DAGANG") {
		t.Errorf("sheet Piutang Dagang tidak memiliki judul laporan")
	}
	if !sheetContains("Piutang Dagang", testInv) || !sheetContains("Piutang Dagang", testCustomer) {
		t.Errorf("sheet Piutang Dagang tidak memuat invoice uji %q / pelanggan %q", testInv, testCustomer)
	}

	// Sheet 6: Laba Rugi
	if !sheetContains("Laba Rugi", "LAPORAN LABA RUGI") {
		t.Errorf("sheet Laba Rugi tidak memiliki judul laporan")
	}
	if !sheetContains("Laba Rugi", "LABA BERSIH") {
		t.Errorf("sheet Laba Rugi tidak memuat baris LABA BERSIH")
	}

	// Sheet 7: Neraca
	if !sheetContains("Neraca", "NERACA") {
		t.Errorf("sheet Neraca tidak memiliki judul laporan")
	}
	if !sheetContains("Neraca", "TOTAL ASET") || !sheetContains("Neraca", "TOTAL LIABILITAS") {
		t.Errorf("sheet Neraca tidak memuat ringkasan ASET dan LIABILITAS")
	}
}

func TestExportAccountingExcelSelectiveSheets(t *testing.T) {
	setupFeatureTestDB(t)
	database := db.Postgres.DB
	accountingSvc := service.NewAccountingService(database)

	if _, err := accountingSvc.EnsureStandardAccounts(database); err != nil {
		t.Fatalf("gagal memastikan akun standar: %v", err)
	}

	// 1. Export 1 sheet saja (Buku Besar) tanpa Buku Harian -> Sheet1 tidak boleh tersisa
	singleBytes, err := accountingSvc.ExportJournalsExcel(domain.JournalFilter{
		StartDate: "2026-11-01",
		EndDate:   "2026-11-30",
		Sheets:    "buku_besar",
	})
	if err != nil {
		t.Fatalf("ExportJournalsExcel single sheet gagal: %v", err)
	}
	wb1, err := excelize.OpenReader(bytes.NewReader(singleBytes))
	if err != nil {
		t.Fatalf("gagal buka workbook single sheet: %v", err)
	}
	defer wb1.Close()
	list1 := wb1.GetSheetList()
	if len(list1) != 1 || list1[0] != "Buku Besar" {
		t.Fatalf("expected exactly [Buku Besar], got %v", list1)
	}

	// 2. Export 2 sheet pilihan (Buku Harian + Laba Rugi)
	multiBytes, err := accountingSvc.ExportJournalsExcel(domain.JournalFilter{
		StartDate: "2026-11-01",
		EndDate:   "2026-11-30",
		Sheets:    "laba_rugi,buku_harian",
	})
	if err != nil {
		t.Fatalf("ExportJournalsExcel multi sheet gagal: %v", err)
	}
	wb2, err := excelize.OpenReader(bytes.NewReader(multiBytes))
	if err != nil {
		t.Fatalf("gagal buka workbook multi sheet: %v", err)
	}
	defer wb2.Close()
	list2 := wb2.GetSheetList()
	if len(list2) != 2 || list2[0] != "Buku Harian" || list2[1] != "Laba Rugi" {
		t.Fatalf("expected [Buku Harian, Laba Rugi], got %v", list2)
	}

	// 3. Daftar sheet tidak valid harus error
	if _, err := accountingSvc.ExportJournalsExcel(domain.JournalFilter{
		Sheets: "sheet_tidak_ada",
	}); err == nil {
		t.Fatalf("expected error for invalid sheets list, got nil")
	}
}
