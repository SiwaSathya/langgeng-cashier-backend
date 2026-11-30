package service_test

import (
	"backend-cashier/db"
	"backend-cashier/domain"
	"backend-cashier/service"
	"bytes"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/xuri/excelize/v2"
)

// TestBRIBNISeparationEDCvsTransferAndSync memverifikasi bahwa pembayaran BRI dan BNI
// dibedakan berdasarkan EDC vs Transfer baik saat transaksi langsung maupun setelah SyncAllAccounting:
//   - EDC - BRI      -> 1107 BRI 4560
//   - Transfer - BRI -> 1108 BRI 5563
//   - Transfer - BNI -> 1110 BNI 9442
//   - EDC - BNI      -> 1111 BNI 3815
func TestBRIBNISeparationEDCvsTransferAndSync(t *testing.T) {
	setupFeatureTestDB(t)
	database := db.Postgres.DB
	accountingSvc := service.NewAccountingService(database)

	var product domain.Product
	var user domain.User
	if err := database.First(&product).Error; err != nil {
		t.Skip("Tidak ada data produk di DB uji")
	}
	if err := database.First(&user).Error; err != nil {
		t.Skip("Tidak ada data user di DB uji")
	}

	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	testDate := time.Date(2027, 6, 15, 10, 0, 0, 0, time.Local)
	startDate := "2027-06-01"
	endDate := "2027-06-30"
	loc := "Toko Sudirman"

	cases := []struct {
		inv     string
		method  string
		amount  float64
		wantAcc string
	}{
		{"PJL-EDC-BRI-" + suffix, "EDC - BRI", 400000, "BRI 4560"},
		{"PJL-TRF-BRI-" + suffix, "Transfer - BRI", 600000, "BRI 5563"},
		{"PJL-EDC-BNI-" + suffix, "EDC - BNI", 350000, "BNI 3815"},
		{"PJL-TRF-BNI-" + suffix, "Transfer - BNI", 850000, "BNI 9442"},
	}

	var invs []string
	for _, tc := range cases {
		invs = append(invs, tc.inv)
	}

	t.Cleanup(func() {
		var sIDs []uint
		database.Model(&domain.Sales{}).Where("invoice IN ?", invs).Pluck("id", &sIDs)
		if len(sIDs) > 0 {
			database.Unscoped().Where("sales_id IN ?", sIDs).Delete(&domain.PaymentMethod{})
		}
		var jIDs []uint
		database.Model(&domain.JournalEntry{}).Where("reference IN ?", invs).Pluck("id", &jIDs)
		if len(jIDs) > 0 {
			database.Unscoped().Where("journal_entry_id IN ?", jIDs).Delete(&domain.JournalItem{})
		}
		database.Unscoped().Where("reference IN ?", invs).Delete(&domain.JournalEntry{})
		database.Unscoped().Where("invoice IN ?", invs).Delete(&domain.Sales{})
	})

	for _, tc := range cases {
		sale := domain.Sales{
			Invoice:       tc.inv,
			ProductID:     product.ID,
			UserID:        user.ID,
			MemberName:    "Customer BRIBNI " + suffix,
			Qty:           1,
			HJual:         tc.amount,
			TotalNetto:    tc.amount,
			AmountPaid:    tc.amount,
			PaymentMethod: tc.method,
			Status:        "Lunas",
			Location:      loc,
		}
		sale.CreatedAt = testDate
		if err := database.Create(&sale).Error; err != nil {
			t.Fatalf("gagal buat sales %s: %v", tc.inv, err)
		}
		pm := domain.PaymentMethod{
			SalesID: sale.ID,
			Type:    tc.method,
			Amount:  fmt.Sprintf("%.0f", tc.amount),
			Status:  "Lunas",
		}
		if err := database.Create(&pm).Error; err != nil {
			t.Fatalf("gagal buat payment_method %s: %v", tc.inv, err)
		}
	}

	// Jalankan SyncAllAccounting -> harus memetakan masing-masing ke 4 akun BRI & BNI terpisah!
	if _, err := accountingSvc.SyncAllAccounting(database); err != nil {
		t.Fatalf("SyncAllAccounting gagal: %v", err)
	}

	// Cek Rekapitulasi Jurnal untuk periode & lokasi uji
	recap, err := accountingSvc.GetRekapitulasi(startDate, endDate, loc)
	if err != nil {
		t.Fatalf("GetRekapitulasi gagal: %v", err)
	}
	if !recap.IsBalanced {
		t.Errorf("Rekapitulasi Jurnal harus seimbang, selisih=%.2f", recap.Difference)
	}

	recapByName := make(map[string]float64)
	for _, it := range recap.Items {
		recapByName[strings.ToUpper(it.AccountName)] = it.TotalDebet
	}

	for _, tc := range cases {
		got := recapByName[strings.ToUpper(tc.wantAcc)]
		if math.Abs(got-tc.amount) > 0.01 {
			t.Errorf("Rekapitulasi akun %q (dari %s): got %.0f, ingin %.0f (semua akun: %+v)", tc.wantAcc, tc.method, got, tc.amount, recapByName)
		}
	}

	// Cek Buku Besar untuk masing-masing 4 akun
	for _, tc := range cases {
		var acc domain.Account
		if err := database.Where("LOWER(name) = ?", strings.ToLower(tc.wantAcc)).First(&acc).Error; err != nil {
			t.Fatalf("akun %q tidak ditemukan di COA: %v", tc.wantAcc, err)
		}
		cards, err := accountingSvc.GetGeneralLedger(acc.ID, startDate, endDate, loc)
		if err != nil || len(cards) != 1 {
			t.Fatalf("GetGeneralLedger %q gagal: err=%v, len=%d", tc.wantAcc, err, len(cards))
		}
		if math.Abs(cards[0].TotalDebet-tc.amount) > 0.01 {
			t.Errorf("Buku Besar %q TotalDebet = %.0f, ingin %.0f", tc.wantAcc, cards[0].TotalDebet, tc.amount)
		}
	}
}

// TestSyncAllAccountingPreservesManualEntriesAndPiutang memastikan:
//  1. Seluruh 69 akun COA fix dari StandardCOAAccounts() tersedia aktif setelah EnsureStandardAccounts.
//  2. Akun COA, Jurnal, dan Piutang yang dibuat manual (CreateAccount / CreateJournalEntry / CreatePiutang)
//     otomatis mendapat flag is_manual = true.
//  3. Saat SyncAllAccounting dijalankan, HANYA data otomatis (is_manual = false) yang di-wipe & di-generate ulang;
//     seluruh data manual (is_manual = true) pada COA, Jurnal, dan Piutang tetap utuh dengan ID dan isi yang sama.
//  4. Filter source=manual vs source=auto dan kolom "Sumber" pada Export Excel (Sheet 1, Sheet 4 COA, Sheet 5 Piutang) bekerja akurat.
func TestSyncAllAccountingPreservesManualEntriesAndPiutang(t *testing.T) {
	setupFeatureTestDB(t)
	database := db.Postgres.DB
	accountingSvc := service.NewAccountingService(database)

	if _, err := accountingSvc.EnsureStandardAccounts(database); err != nil {
		t.Fatalf("EnsureStandardAccounts gagal: %v", err)
	}

	// 0. Pastikan seluruh 69 akun COA fix terdaftar aktif di database
	stdAccounts := service.StandardCOAAccounts()
	if len(stdAccounts) != 69 {
		t.Fatalf("StandardCOAAccounts harus berisi tepat 69 akun COA fix, got %d", len(stdAccounts))
	}
	for _, std := range stdAccounts {
		var found domain.Account
		if err := database.Where("LOWER(name) = ?", strings.ToLower(std.Name)).First(&found).Error; err != nil || found.ID == 0 {
			t.Errorf("akun COA fix %s (%s) tidak ditemukan setelah EnsureStandardAccounts: %v", std.Code, std.Name, err)
		}
	}

	var kasAcc, bebanAcc domain.Account
	if err := database.Where("LOWER(name) = ?", "kas").First(&kasAcc).Error; err != nil {
		t.Fatalf("akun KAS tidak ditemukan: %v", err)
	}
	if err := database.Where("LOWER(name) = ?", "biaya lain lain").First(&bebanAcc).Error; err != nil {
		t.Fatalf("akun BIAYA LAIN LAIN tidak ditemukan: %v", err)
	}

	var product domain.Product
	var user domain.User
	if err := database.First(&product).Error; err != nil {
		t.Skip("Tidak ada produk di DB uji")
	}
	if err := database.First(&user).Error; err != nil {
		t.Skip("Tidak ada user di DB uji")
	}

	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	testDateStr := "2027-07-15"
	testDate := time.Date(2027, 7, 15, 9, 30, 0, 0, time.Local)
	loc := "Toko Paye"

	// 1. Buat 1 Akun COA MANUAL oleh Akuntan
	manualCode := fmt.Sprintf("99%s", suffix[len(suffix)-4:])
	manualAccount, err := accountingSvc.CreateAccount(domain.AccountRequest{
		Code:           manualCode,
		Name:           "AKUN MANUAL TEST " + suffix,
		Type:           "EXPENSE",
		NormalPosition: "DEBET",
		InitialBalance: 50000,
		Description:    "Akun tambahan manual oleh akuntan",
	})
	if err != nil {
		t.Fatalf("CreateAccount manual gagal: %v", err)
	}
	if !manualAccount.IsManual {
		t.Fatalf("akun buatan CreateAccount wajib memiliki IsManual = true")
	}

	// 2. Buat 1 Jurnal MANUAL oleh Akuntan
	manualJournal, err := accountingSvc.CreateJournalEntry(domain.CreateJournalRequest{
		Date:        testDateStr,
		Description: "Penyesuaian Manual Akuntan " + suffix,
		Reference:   "ADJ-MANUAL-" + suffix,
		Location:    loc,
		Items: []domain.JournalItemRequest{
			{AccountID: bebanAcc.ID, Description: "Penyesuaian Biaya Manual", Debet: 175000, Kredit: 0},
			{AccountID: kasAcc.ID, Description: "Penyesuaian Kas Manual", Debet: 0, Kredit: 175000},
		},
	})
	if err != nil {
		t.Fatalf("CreateJournalEntry manual gagal: %v", err)
	}
	if !manualJournal.IsManual {
		t.Fatalf("jurnal buatan CreateJournalEntry wajib memiliki IsManual = true")
	}

	// 3. Buat 1 Piutang MANUAL oleh Akuntan
	manualPiutang, err := accountingSvc.CreatePiutang(domain.PiutangDagangRequest{
		CustomerName:  "Pelanggan Piutang Manual " + suffix,
		CustomerPhone: "089900011122",
		SalesInvoice:  "MANUAL-AR-" + suffix,
		Tanggal:       testDateStr,
		SaldoAwal:     0,
		Debet:         250000,
		Kredit:        0,
		Keterangan:    "Saldo Awal Piutang Manual " + suffix,
	})
	if err != nil {
		t.Fatalf("CreatePiutang manual gagal: %v", err)
	}
	if !manualPiutang.IsManual {
		t.Fatalf("piutang buatan CreatePiutang wajib memiliki IsManual = true")
	}

	// 4. Buat 1 Penjualan DP otomatis (menghasilkan jurnal otomatis + piutang otomatis)
	autoInv := "PJL-AUTO-SYNC-" + suffix
	autoSale := domain.Sales{
		Invoice:       autoInv,
		ProductID:     product.ID,
		UserID:        user.ID,
		MemberName:    "Pelanggan Otomatis " + suffix,
		Qty:           1,
		HJual:         500000,
		TotalNetto:    500000,
		AmountPaid:    100000,
		PaymentMethod: "Transfer - MANDIRI",
		IsDp:          true,
		Status:        "Belum Lunas",
		Location:      loc,
	}
	autoSale.CreatedAt = testDate
	if err := database.Create(&autoSale).Error; err != nil {
		t.Fatalf("gagal buat sales otomatis: %v", err)
	}

	t.Cleanup(func() {
		database.Unscoped().Delete(&domain.Account{}, manualAccount.ID)
		database.Unscoped().Where("journal_entry_id = ?", manualJournal.ID).Delete(&domain.JournalItem{})
		database.Unscoped().Delete(&domain.JournalEntry{}, manualJournal.ID)
		database.Unscoped().Delete(&domain.PiutangDagang{}, manualPiutang.ID)
		var autoJIDs []uint
		database.Model(&domain.JournalEntry{}).Where("reference = ?", autoInv).Pluck("id", &autoJIDs)
		if len(autoJIDs) > 0 {
			database.Unscoped().Where("journal_entry_id IN ?", autoJIDs).Delete(&domain.JournalItem{})
		}
		database.Unscoped().Where("reference = ?", autoInv).Delete(&domain.JournalEntry{})
		database.Unscoped().Where("sales_invoice = ?", autoInv).Delete(&domain.PiutangDagang{})
		database.Unscoped().Delete(&autoSale)
	})

	// 5. Jalankan SyncAllAccounting -> seluruh data manual (COA, Jurnal, Piutang) WAJIB tetap utuh!
	summary, err := accountingSvc.SyncAllAccounting(database)
	if err != nil {
		t.Fatalf("SyncAllAccounting gagal: %v", err)
	}
	if summary.PreservedManualAccounts < 1 {
		t.Errorf("summary.PreservedManualAccounts harus >= 1, got %d", summary.PreservedManualAccounts)
	}
	if summary.PreservedManualJournals < 1 {
		t.Errorf("summary.PreservedManualJournals harus >= 1, got %d", summary.PreservedManualJournals)
	}
	if summary.PreservedManualPiutang < 1 {
		t.Errorf("summary.PreservedManualPiutang harus >= 1, got %d", summary.PreservedManualPiutang)
	}

	// Pastikan Akun COA Manual masih utuh dengan ID, Code, InitialBalance, dan IsManual = true
	var checkManualAcc domain.Account
	if err := database.First(&checkManualAcc, manualAccount.ID).Error; err != nil {
		t.Fatalf("Akun COA manual ID=%d terhapus saat SyncAllAccounting! err=%v", manualAccount.ID, err)
	}
	if !checkManualAcc.IsManual || checkManualAcc.Code != manualCode || math.Abs(checkManualAcc.InitialBalance-50000) > 0.01 {
		t.Errorf("Akun COA manual berubah setelah sync: %+v", checkManualAcc)
	}

	// Pastikan Jurnal Manual masih utuh dengan ID yang SAMA dan 2 items utuh
	var checkManualJ domain.JournalEntry
	if err := database.Preload("Items").First(&checkManualJ, manualJournal.ID).Error; err != nil {
		t.Fatalf("Jurnal manual ID=%d terhapus saat SyncAllAccounting! err=%v", manualJournal.ID, err)
	}
	if !checkManualJ.IsManual || len(checkManualJ.Items) != 2 {
		t.Errorf("Jurnal manual berubah setelah sync: is_manual=%v, items=%d", checkManualJ.IsManual, len(checkManualJ.Items))
	}

	// Pastikan Piutang Manual masih utuh dengan ID yang SAMA
	var checkManualP domain.PiutangDagang
	if err := database.First(&checkManualP, manualPiutang.ID).Error; err != nil {
		t.Fatalf("Piutang manual ID=%d terhapus saat SyncAllAccounting! err=%v", manualPiutang.ID, err)
	}
	if !checkManualP.IsManual || math.Abs(checkManualP.Debet-250000) > 0.01 {
		t.Errorf("Piutang manual berubah setelah sync: is_manual=%v, debet=%.0f", checkManualP.IsManual, checkManualP.Debet)
	}

	// Pastikan Jurnal Otomatis & Piutang Otomatis berhasil di-generate dengan is_manual = false
	var checkAutoJ domain.JournalEntry
	if err := database.Where("reference = ? AND is_manual = false", autoInv).First(&checkAutoJ).Error; err != nil {
		t.Fatalf("Jurnal otomatis untuk %s tidak terbentuk saat SyncAllAccounting: %v", autoInv, err)
	}
	var checkAutoP domain.PiutangDagang
	if err := database.Where("sales_invoice = ? AND is_manual = false", autoInv).First(&checkAutoP).Error; err != nil {
		t.Fatalf("Piutang otomatis untuk %s tidak terbentuk saat SyncAllAccounting: %v", autoInv, err)
	}

	// 6. Cek Filter Source ("manual" vs "auto") pada GetAllAccounts & GetAllJournalEntries
	manualAccs, err := accountingSvc.GetAllAccounts("manual")
	if err != nil {
		t.Fatalf("GetAllAccounts('manual') gagal: %v", err)
	}
	foundManualAcc := false
	for _, a := range manualAccs {
		if !a.IsManual {
			t.Errorf("GetAllAccounts('manual') mengembalikan akun otomatis ID=%d (%s)", a.ID, a.Name)
		}
		if a.ID == manualAccount.ID {
			foundManualAcc = true
		}
	}
	if !foundManualAcc {
		t.Errorf("GetAllAccounts('manual') tidak menemukan akun manual ID=%d", manualAccount.ID)
	}

	autoAccs, err := accountingSvc.GetAllAccounts("auto")
	if err != nil {
		t.Fatalf("GetAllAccounts('auto') gagal: %v", err)
	}
	for _, a := range autoAccs {
		if a.IsManual {
			t.Errorf("GetAllAccounts('auto') tidak boleh mengembalikan akun manual ID=%d (%s)", a.ID, a.Name)
		}
	}

	manualList, _, err := accountingSvc.GetAllJournalEntries(domain.JournalFilter{
		StartDate: "2027-07-01", EndDate: "2027-07-31", Location: loc, Source: "manual", Page: 1, Limit: 50,
	})
	if err != nil {
		t.Fatalf("GetAllJournalEntries source=manual gagal: %v", err)
	}
	if len(manualList) != 1 || manualList[0].ID != manualJournal.ID {
		t.Errorf("filter source=manual seharusnya hanya mengembalikan jurnal manual ID=%d, got %d items", manualJournal.ID, len(manualList))
	}

	autoList, _, err := accountingSvc.GetAllJournalEntries(domain.JournalFilter{
		StartDate: "2027-07-01", EndDate: "2027-07-31", Location: loc, Source: "auto", Page: 1, Limit: 50,
	})
	if err != nil {
		t.Fatalf("GetAllJournalEntries source=auto gagal: %v", err)
	}
	for _, it := range autoList {
		if it.IsManual {
			t.Errorf("filter source=auto tidak boleh mengembalikan jurnal manual (ID=%d)", it.ID)
		}
	}

	// 7. Cek Export Excel memuat label "Manual" dan "Otomatis" di Buku Harian, Bagan Akun (COA), & Piutang Dagang
	xlsxBytes, err := accountingSvc.ExportJournalsExcel(domain.JournalFilter{
		StartDate: "2027-07-01",
		EndDate:   "2027-07-31",
	})
	if err != nil {
		t.Fatalf("ExportJournalsExcel gagal: %v", err)
	}
	wb, err := excelize.OpenReader(bytes.NewReader(xlsxBytes))
	if err != nil {
		t.Fatalf("gagal baca workbook xlsx: %v", err)
	}
	defer func() { _ = wb.Close() }()

	sheetHas := func(sheet, needle string) bool {
		rows, _ := wb.GetRows(sheet)
		for _, r := range rows {
			for _, c := range r {
				if c == needle {
					return true
				}
			}
		}
		return false
	}

	if !sheetHas("Buku Harian", "Manual") || !sheetHas("Buku Harian", "Otomatis") {
		t.Errorf("Sheet Buku Harian di Excel harus memuat label sumber Manual dan Otomatis")
	}
	if !sheetHas("Bagan Akun (COA)", "Manual") || !sheetHas("Bagan Akun (COA)", "Otomatis") {
		t.Errorf("Sheet Bagan Akun (COA) di Excel harus memuat label sumber Manual dan Otomatis")
	}
	if !sheetHas("Piutang Dagang", "Manual") || !sheetHas("Piutang Dagang", "Otomatis") {
		t.Errorf("Sheet Piutang Dagang di Excel harus memuat label sumber Manual dan Otomatis")
	}
}
