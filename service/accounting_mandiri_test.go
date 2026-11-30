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

// TestMandiriEDCDanTransferEndToEnd memastikan pembayaran EDC - MANDIRI, Transfer - MANDIRI,
// split payment (Tunai + EDC - MANDIRI & Transfer - BCA + Transfer - MANDIRI), dan Pelunasan via EDC - MANDIRI
// tercatat akurat ke akun MANDIRI di COA, Buku Harian, Rekapitulasi Jurnal, Buku Besar, dan Export Excel.
func TestMandiriEDCDanTransferEndToEnd(t *testing.T) {
	setupFeatureTestDB(t)
	database := db.Postgres.DB
	accountingSvc := service.NewAccountingService(database)

	// 1. Pastikan EnsureStandardAccounts memastikan MANDIRI ada meski kode 1106 sudah terpakai akun lain (mis. BNI 9442)
	if _, err := accountingSvc.EnsureStandardAccounts(database); err != nil {
		t.Fatalf("EnsureStandardAccounts gagal: %v", err)
	}

	var mandiriAcc domain.Account
	if err := database.Where("LOWER(name) = ?", "mandiri").First(&mandiriAcc).Error; err != nil || mandiriAcc.ID == 0 {
		t.Fatalf("akun MANDIRI wajib tersedia di COA setelah EnsureStandardAccounts, err=%v", err)
	}

	// Cek juga akun PPN KELUARAN tidak bentrok dengan HUTANG BANK BNI
	var ppnAcc domain.Account
	if err := database.Where("LOWER(name) = ?", "ppn keluaran").First(&ppnAcc).Error; err != nil || ppnAcc.ID == 0 {
		t.Fatalf("akun PPN KELUARAN wajib tersedia di COA, err=%v", err)
	}

	var product domain.Product
	var user domain.User
	if err := database.First(&product).Error; err != nil {
		t.Skip("Tidak ada data produk di DB uji")
	}
	if err := database.First(&user).Error; err != nil {
		t.Skip("Tidak ada data user di DB uji")
	}

	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	// Gunakan rentang tanggal masa depan terisolasi agar angka Rekapitulasi & Buku Besar bersih dari data uji lain
	testDate := time.Date(2027, 4, 15, 11, 0, 0, 0, time.Local)
	startDate := "2027-04-01"
	endDate := "2027-04-30"
	loc := "Toko Paye"

	invEDC := "PJL-EDC-MDR-" + suffix
	invTrf := "PJL-TRF-MDR-" + suffix
	invSplitKasMdr := "PJL-SPL1-MDR-" + suffix
	invSplitBcaMdr := "PJL-SPL2-MDR-" + suffix
	invDP := "PJL-DP-MDR-" + suffix

	allInvoices := []string{invEDC, invTrf, invSplitKasMdr, invSplitBcaMdr, invDP}

	t.Cleanup(func() {
		var sIDs []uint
		database.Model(&domain.Sales{}).Where("invoice IN ?", allInvoices).Pluck("id", &sIDs)
		if len(sIDs) > 0 {
			database.Unscoped().Where("sales_id IN ?", sIDs).Delete(&domain.PaymentMethod{})
		}
		var jIDs []uint
		database.Model(&domain.JournalEntry{}).Where("reference IN ?", allInvoices).Pluck("id", &jIDs)
		if len(jIDs) > 0 {
			database.Unscoped().Where("journal_entry_id IN ?", jIDs).Delete(&domain.JournalItem{})
		}
		database.Unscoped().Where("reference IN ?", allInvoices).Delete(&domain.JournalEntry{})
		database.Unscoped().Where("sales_invoice IN ?", allInvoices).Delete(&domain.PiutangDagang{})
		database.Unscoped().Where("invoice IN ?", allInvoices).Delete(&domain.Sales{})
	})

	createSaleWithPMs := func(inv, pmStr string, total, paid float64, isDp bool, pms []domain.PaymentMethod) {
		sale := domain.Sales{
			Invoice:       inv,
			ProductID:     product.ID,
			UserID:        user.ID,
			MemberName:    "Customer Mandiri " + suffix,
			Qty:           1,
			HJual:         total,
			TotalNetto:    total,
			AmountPaid:    paid,
			PaymentMethod: pmStr,
			IsDp:          isDp,
			Status:        "Lunas",
			Location:      loc,
		}
		if isDp {
			sale.Status = "Belum Lunas"
		}
		if err := database.Create(&sale).Error; err != nil {
			t.Fatalf("gagal buat sales %s: %v", inv, err)
		}
		for _, pm := range pms {
			pm.SalesID = sale.ID
			if err := database.Create(&pm).Error; err != nil {
				t.Fatalf("gagal buat payment_method %s: %v", inv, err)
			}
		}
		accountingSvc.AutoPostSalesJournal(database, inv, pmStr, total, paid, isDp, testDate, loc)
	}

	// Kasus 1: Pembayaran tunggal EDC - MANDIRI (Rp 500.000)
	createSaleWithPMs(invEDC, "EDC - MANDIRI", 500000, 500000, false, []domain.PaymentMethod{
		{Type: "EDC - MANDIRI", Amount: "500000", Status: "Lunas"},
	})

	// Kasus 2: Pembayaran tunggal Transfer - MANDIRI (Rp 750.000)
	createSaleWithPMs(invTrf, "Transfer - MANDIRI", 750000, 750000, false, []domain.PaymentMethod{
		{Type: "Transfer - MANDIRI", Amount: "750000", Status: "Lunas"},
	})

	// Kasus 3: Split payment Tunai (Rp 200.000) + EDC - MANDIRI (Rp 300.000) = Rp 500.000
	createSaleWithPMs(invSplitKasMdr, "Tunai, EDC - MANDIRI", 500000, 500000, false, []domain.PaymentMethod{
		{Type: "Tunai", Amount: "200000", Status: "Lunas"},
		{Type: "EDC - MANDIRI", Amount: "300000", Status: "Lunas"},
	})

	// Kasus 4: Split payment Transfer - BCA (Rp 400.000) + Transfer - MANDIRI (Rp 600.000) = Rp 1.000.000
	// (Sebelumnya BUG: BCA menang if/else sehingga MANDIRI tidak masuk sama sekali!)
	createSaleWithPMs(invSplitBcaMdr, "Transfer - BCA, Transfer - MANDIRI", 1000000, 1000000, false, []domain.PaymentMethod{
		{Type: "Transfer - BCA", Amount: "400000", Status: "Lunas"},
		{Type: "Transfer - MANDIRI", Amount: "600000", Status: "Lunas"},
	})

	// Kasus 5: DP Tunai (Rp 100.000) lalu Pelunasan via EDC - MANDIRI (Rp 400.000) = Rp 500.000
	createSaleWithPMs(invDP, "Tunai", 500000, 100000, true, []domain.PaymentMethod{
		{Type: "Tunai", Amount: "100000", Status: "DP"},
	})
	accountingSvc.AutoPostPelunasanJournal(
		database,
		invDP,
		[]domain.PaymentMethod{{Type: "EDC - MANDIRI", Amount: "400000", Status: "Pelunasan"}},
		"EDC - MANDIRI",
		400000,
		500000,
		testDate,
		loc,
	)

	// Total MANDIRI yang diharapkan:
	// 500.000 (EDC) + 750.000 (Transfer) + 300.000 (Split Tunai+EDC) + 600.000 (Split BCA+Transfer) + 400.000 (Pelunasan EDC) = 2.550.000
	const expectedMandiri = 2550000.0
	const expectedKas = 300000.0 // 200.000 (Split) + 100.000 (DP)
	const expectedBCA = 400000.0 // 400.000 (Split BCA+Mandiri)

	// === VERIFIKASI 1: BUKU HARIAN ===
	entries, totalEntries, err := accountingSvc.GetAllJournalEntries(domain.JournalFilter{
		StartDate: startDate,
		EndDate:   endDate,
		Location:  loc,
		Page:      1,
		Limit:     50,
	})
	if err != nil {
		t.Fatalf("GetAllJournalEntries gagal: %v", err)
	}
	if totalEntries < 6 { // 5 JV-SALES + 1 JV-PELUNASAN
		t.Fatalf("Buku Harian seharusnya punya minimal 6 jurnal (5 sales + 1 pelunasan), got %d", totalEntries)
	}
	foundEDCTag := false
	foundTrfTag := false
	for _, e := range entries {
		for _, it := range e.Items {
			if strings.EqualFold(it.Account.Name, "MANDIRI") {
				if strings.Contains(it.Description, "EDC - MANDIRI") {
					foundEDCTag = true
				}
				if strings.Contains(it.Description, "Transfer - MANDIRI") {
					foundTrfTag = true
				}
			}
			// Pastikan PPN Keluaran TIDAK salah masuk ke HUTANG BANK BNI
			if strings.Contains(strings.ToUpper(it.Account.Name), "HUTANG BANK") {
				t.Errorf("PPN Keluaran salah masuk ke akun %s pada jurnal %s", it.Account.Name, e.EntryNumber)
			}
		}
	}
	if !foundEDCTag || !foundTrfTag {
		t.Errorf("Buku Harian harus memuat keterangan EDC - MANDIRI (%v) dan Transfer - MANDIRI (%v) pada akun MANDIRI", foundEDCTag, foundTrfTag)
	}

	// === VERIFIKASI 2: REKAPITULASI JURNAL ===
	recap, err := accountingSvc.GetRekapitulasi(startDate, endDate, loc)
	if err != nil {
		t.Fatalf("GetRekapitulasi gagal: %v", err)
	}
	if !recap.IsBalanced {
		t.Errorf("Rekapitulasi Jurnal harus BALANCE, selisih: %.2f", recap.Difference)
	}

	recapByName := make(map[string]domain.AccountingRecapItem)
	for _, it := range recap.Items {
		recapByName[strings.ToUpper(it.AccountName)] = it
	}

	if got := recapByName["MANDIRI"].TotalDebet; math.Abs(got-expectedMandiri) > 0.01 {
		t.Errorf("Rekapitulasi MANDIRI Debet = %.0f, ingin %.0f", got, expectedMandiri)
	}
	if got := recapByName["KAS"].TotalDebet; math.Abs(got-expectedKas) > 0.01 {
		t.Errorf("Rekapitulasi KAS Debet = %.0f, ingin %.0f", got, expectedKas)
	}
	if got := recapByName["BCA"].TotalDebet; math.Abs(got-expectedBCA) > 0.01 {
		t.Errorf("Rekapitulasi BCA Debet = %.0f, ingin %.0f", got, expectedBCA)
	}
	if recapByName["PPN KELUARAN"].TotalKredit <= 0 {
		t.Errorf("Rekapitulasi PPN KELUARAN harus > 0, got %.0f", recapByName["PPN KELUARAN"].TotalKredit)
	}

	// === VERIFIKASI 3: BUKU BESAR (GENERAL LEDGER) ===
	cards, err := accountingSvc.GetGeneralLedger(mandiriAcc.ID, startDate, endDate, loc)
	if err != nil {
		t.Fatalf("GetGeneralLedger MANDIRI gagal: %v", err)
	}
	if len(cards) != 1 {
		t.Fatalf("harus mengembalikan tepat 1 kartu Buku Besar MANDIRI, got %d", len(cards))
	}
	if math.Abs(cards[0].TotalDebet-expectedMandiri) > 0.01 {
		t.Errorf("Buku Besar MANDIRI TotalDebet = %.0f, ingin %.0f", cards[0].TotalDebet, expectedMandiri)
	}
	if len(cards[0].Transactions) != 5 {
		t.Errorf("Buku Besar MANDIRI harus punya 5 mutasi (EDC, Transfer, Split1, Split2, Pelunasan), got %d", len(cards[0].Transactions))
	}

	// === VERIFIKASI 4: EXPORT EXCEL 5 SHEET ===
	xlsxBytes, err := accountingSvc.ExportJournalsExcel(domain.JournalFilter{
		StartDate: startDate,
		EndDate:   endDate,
		Location:  loc,
	})
	if err != nil {
		t.Fatalf("ExportJournalsExcel gagal: %v", err)
	}
	wb, err := excelize.OpenReader(bytes.NewReader(xlsxBytes))
	if err != nil {
		t.Fatalf("gagal buka workbook xlsx: %v", err)
	}
	defer func() { _ = wb.Close() }()

	for _, sheet := range []string{"Buku Harian", "Rekapitulasi Jurnal", "Buku Besar", "Bagan Akun (COA)"} {
		rows, err := wb.GetRows(sheet)
		if err != nil {
			t.Fatalf("gagal baca sheet %s: %v", sheet, err)
		}
		found := false
		for _, r := range rows {
			for _, cell := range r {
				if strings.Contains(strings.ToUpper(cell), "MANDIRI") {
					found = true
					break
				}
			}
			if found {
				break
			}
		}
		if !found {
			t.Errorf("Sheet %q pada file Excel tidak memuat akun MANDIRI", sheet)
		}
	}
}

// TestEnsureStandardAccountsLegacyCodeCollision memastikan akun MANDIRI tetap dibuat secara otomatis
// meskipun kode default "1106" sudah dipakai oleh akun lain (misalnya "BNI 9442") di database lama.
func TestEnsureStandardAccountsLegacyCodeCollision(t *testing.T) {
	setupFeatureTestDB(t)
	database := db.Postgres.DB
	accountingSvc := service.NewAccountingService(database)

	// Simulasikan DB yang tidak memiliki akun bernama MANDIRI (rename sementara jika ada)
	var prevMandiri domain.Account
	hadMandiri := database.Unscoped().Where("LOWER(name) = ?", "mandiri").First(&prevMandiri).Error == nil && prevMandiri.ID > 0
	tempName := fmt.Sprintf("MANDIRI_BACKUP_%d", time.Now().UnixNano())
	if hadMandiri {
		if err := database.Unscoped().Model(&domain.Account{}).Where("id = ?", prevMandiri.ID).Update("name", tempName).Error; err != nil {
			t.Fatalf("gagal rename sementara MANDIRI: %v", err)
		}
	}

	// Pastikan kode 1106 sudah terisi (di DB legacy isinya BNI 9442)
	var createdTemp1106 bool
	var acc1106 domain.Account
	if err := database.Unscoped().Where("code = ?", "1106").First(&acc1106).Error; err != nil {
		acc1106 = domain.Account{Code: "1106", Name: "BNI 9442 TEMP", Type: "ASSET", NormalPosition: "DEBET"}
		if err := database.Create(&acc1106).Error; err != nil {
			t.Fatalf("gagal buat dummy 1106: %v", err)
		}
		createdTemp1106 = true
	}

	var newlyCreatedMandiriID uint
	t.Cleanup(func() {
		if newlyCreatedMandiriID > 0 {
			database.Unscoped().Where("id = ?", newlyCreatedMandiriID).Delete(&domain.Account{})
		}
		if createdTemp1106 && acc1106.ID > 0 {
			database.Unscoped().Where("id = ?", acc1106.ID).Delete(&domain.Account{})
		}
		if hadMandiri {
			database.Unscoped().Model(&domain.Account{}).Where("id = ?", prevMandiri.ID).Update("name", prevMandiri.Name)
		}
	})

	// Jalankan EnsureStandardAccounts -> HARUS berhasil membuat akun MANDIRI baru dengan kode bebas bentrok!
	if _, err := accountingSvc.EnsureStandardAccounts(database); err != nil {
		t.Fatalf("EnsureStandardAccounts gagal saat 1106 bentrok: %v", err)
	}

	var created domain.Account
	if err := database.Where("LOWER(name) = ?", "mandiri").First(&created).Error; err != nil || created.ID == 0 {
		t.Fatalf("EnsureStandardAccounts seharusnya membuat akun MANDIRI meski kode 1106 terpakai, err=%v", err)
	}
	newlyCreatedMandiriID = created.ID

	if created.Code == "1106" {
		t.Errorf("MANDIRI seharusnya mendapat kode bebas bentrok karena 1106 sudah terpakai")
	}
}
