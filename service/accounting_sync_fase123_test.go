package service_test

import (
	"backend-cashier/db"
	"backend-cashier/domain"
	"backend-cashier/service"
	"fmt"
	"testing"
	"time"

	"gorm.io/gorm"
)

// TestSyncAllFase123ProtectionAndProgress memastikan Sync-All yang telah di-upgrade:
//  1. Melindungi jurnal sistem Fase 2 & 3 (DEPRECIATION, CLOSING, OPNAME_ADJUST) meski is_manual = false
//  2. Melindungi UtangDagang manual (is_manual = true) sambil menyinkronkan UtangDagang otomatis dari Purchase
//  3. Mengisi Location & DueDate (+30 hari) pada PiutangDagang hasil sync (untuk AR Aging)
//  4. Memastikan 8 Master Tarif Pajak & Periode Tahun Buku historis tersedia
//  5. Mengirimkan rangkaian event progres real-time hingga 100% (Done = true).
func TestSyncAllFase123ProtectionAndProgress(t *testing.T) {
	setupFeatureTestDB(t)
	database := db.Postgres.DB

	if err := database.AutoMigrate(
		&domain.UtangDagang{},
		&domain.TaxRate{},
		&domain.AccountingPeriod{},
		&domain.AccountingAuditLog{},
	); err != nil {
		t.Fatalf("AutoMigrate gagal: %v", err)
	}

	accSvc := service.NewAccountingService(database)
	if _, err := accSvc.EnsureStandardAccounts(database); err != nil {
		t.Fatalf("EnsureStandardAccounts gagal: %v", err)
	}

	kasAcc := mustFindAccountByCode(t, "1101")
	expAcc := mustFindAccountByCode(t, "6102")

	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	invNo := "INV-SYNC123-" + suffix
	notaNo := "NOTA-SYNC123-" + suffix
	manualUtangNota := "UTANG-MAN-" + suffix
	depEntryNo := "JV-DEP-SYNC123-" + suffix
	closeEntryNo := "JV-CLOSE-SYNC123-" + suffix
	opnameEntryNo := "JV-OPNAME-SYNC123-" + suffix

	var supplier domain.Supplier
	database.FirstOrCreate(&supplier, domain.Supplier{ID: "SUPP-SYNC123", Name: "Supplier Sync 123"})
	var category domain.Category
	database.FirstOrCreate(&category, domain.Category{Name: "Kategori Sync 123"})
	var brand domain.Brand
	database.FirstOrCreate(&brand, domain.Brand{Name: "Brand Sync 123"})

	user := domain.User{
		ID:       "USR-SYNC123-" + suffix,
		Name:     "Kasir Sync 123",
		Username: "usync123_" + suffix,
		Role:     "kasir",
		Location: "Toko Sudirman",
	}
	if err := database.Create(&user).Error; err != nil {
		t.Fatalf("create user gagal: %v", err)
	}

	prod := domain.Product{
		Model:      gorm.Model{CreatedAt: time.Now()},
		Nama:       "Produk Sync 123 " + suffix,
		Kode:       "PRD-SYNC123-" + suffix,
		Saldo:      10,
		HBeli:      100000,
		HJual:      180000,
		Satuan:     "PCS",
		SupplierID: supplier.ID,
		CategoryID: category.ID,
		BrandID:    brand.ID,
	}
	if err := database.Create(&prod).Error; err != nil {
		t.Fatalf("create product gagal: %v", err)
	}

	saleDate := time.Date(2026, 6, 10, 10, 0, 0, 0, time.Local)
	sale := domain.Sales{
		Model:         gorm.Model{CreatedAt: saleDate},
		Invoice:       invNo,
		ProductID:     prod.ID,
		UserID:        user.ID,
		MemberName:    "Pelanggan Sudirman",
		Qty:           1,
		HBeli:         100000,
		HJual:         180000,
		TotalNetto:    180000,
		AmountPaid:    50000,
		PaymentMethod: "Tunai",
		IsDp:          true,
		Status:        "Belum Lunas",
		Location:      "Toko Sudirman",
	}
	if err := database.Create(&sale).Error; err != nil {
		t.Fatalf("create sale gagal: %v", err)
	}

	suppID := supplier.ID
	purchase := domain.Purchase{
		Model:      gorm.Model{CreatedAt: saleDate},
		Nota:       notaNo,
		ProductID:  prod.ID,
		SupplierID: &suppID,
		Qty:        2,
		HBeli:      100000,
		Total:      200000,
		Location:   "Toko Sudirman",
		Tanggal:    saleDate,
	}
	if err := database.Create(&purchase).Error; err != nil {
		t.Fatalf("create purchase gagal: %v", err)
	}

	// Buat 3 jurnal sistem Fase 2 & 3 ber-is_manual = false yang WAJIB dilindungi saat Sync-All
	now := time.Now()
	protectedEntries := []domain.JournalEntry{
		{
			EntryNumber: depEntryNo,
			Date:        saleDate,
			Description: "Penyusutan Aset Tetap Test",
			Reference:   "2026-06",
			Location:    "Toko Utama",
			Status:      "POSTED",
			EntryType:   "DEPRECIATION",
			IsManual:    false,
			CreatedBy:   "SYSTEM",
			PostedBy:    "SYSTEM",
			PostedAt:    &now,
			Items: []domain.JournalItem{
				{AccountID: expAcc.ID, Debet: 100000, Kredit: 0},
				{AccountID: kasAcc.ID, Debet: 0, Kredit: 100000},
			},
		},
		{
			EntryNumber: closeEntryNo,
			Date:        time.Date(2025, 12, 31, 23, 59, 0, 0, time.Local),
			Description: "Tutup Buku Tahunan Test",
			Reference:   "2025",
			Location:    "Semua Toko",
			Status:      "POSTED",
			EntryType:   "CLOSING",
			IsManual:    false,
			CreatedBy:   "SYSTEM",
			PostedBy:    "SYSTEM",
			PostedAt:    &now,
			Items: []domain.JournalItem{
				{AccountID: expAcc.ID, Debet: 50000, Kredit: 0},
				{AccountID: kasAcc.ID, Debet: 0, Kredit: 50000},
			},
		},
		{
			EntryNumber: opnameEntryNo,
			Date:        saleDate,
			Description: "Penyesuaian Stock Opname Test",
			Reference:   "OPN-TEST-" + suffix,
			Location:    "Toko Utama",
			Status:      "POSTED",
			EntryType:   "OPNAME_ADJUST",
			IsManual:    false,
			CreatedBy:   "SYSTEM",
			PostedBy:    "SYSTEM",
			PostedAt:    &now,
			Items: []domain.JournalItem{
				{AccountID: expAcc.ID, Debet: 25000, Kredit: 0},
				{AccountID: kasAcc.ID, Debet: 0, Kredit: 25000},
			},
		},
	}
	var protectedIDs []uint
	for i := range protectedEntries {
		if err := database.Create(&protectedEntries[i]).Error; err != nil {
			t.Fatalf("create protected journal %s gagal: %v", protectedEntries[i].EntryNumber, err)
		}
		protectedIDs = append(protectedIDs, protectedEntries[i].ID)
	}

	// Buat 1 UtangDagang manual yang WAJIB tetap utuh
	manualUtang := domain.UtangDagang{
		SupplierName: "Vendor Manual Test",
		PurchaseNota: manualUtangNota,
		Tanggal:      saleDate,
		Kredit:       750000,
		SaldoAkhir:   750000,
		Status:       "Belum Lunas",
		Location:     "Toko Utama",
		IsManual:     true,
	}
	if err := database.Create(&manualUtang).Error; err != nil {
		t.Fatalf("create manual utang gagal: %v", err)
	}

	t.Cleanup(func() {
		database.Unscoped().Where("sales_invoice = ?", invNo).Delete(&domain.PiutangDagang{})
		database.Unscoped().Where("purchase_nota IN ?", []string{notaNo, manualUtangNota}).Delete(&domain.UtangDagang{})
		var jes []domain.JournalEntry
		database.Unscoped().Where("reference IN ? OR entry_number IN ?",
			[]string{invNo, notaNo}, []string{depEntryNo, closeEntryNo, opnameEntryNo}).Find(&jes)
		for _, j := range jes {
			database.Unscoped().Where("journal_entry_id = ?", j.ID).Delete(&domain.JournalItem{})
			database.Unscoped().Delete(&domain.JournalEntry{}, j.ID)
		}
		database.Unscoped().Where("nota = ?", notaNo).Delete(&domain.Purchase{})
		database.Unscoped().Where("invoice = ?", invNo).Delete(&domain.Sales{})
		database.Unscoped().Delete(&domain.Product{}, prod.ID)
		database.Unscoped().Where("id = ?", user.ID).Delete(&domain.User{})
	})

	// Jalankan SyncAllAccountingWithProgress & kumpulkan seluruh event progres real-time
	var events []domain.SyncProgressEvent
	summary, err := accSvc.SyncAllAccountingWithProgress(database, func(evt domain.SyncProgressEvent) {
		events = append(events, evt)
	}, domain.AccountingActor{UserID: "sa-test", Name: "Superadmin Test", Role: "superadmin"})
	if err != nil {
		t.Fatalf("SyncAllAccountingWithProgress gagal: %v", err)
	}

	// 1. Validasi stream progres real-time
	if len(events) < 5 {
		t.Fatalf("diharapkan minimal 5 event progres real-time, got %d", len(events))
	}
	lastEvt := events[len(events)-1]
	if !lastEvt.Done || lastEvt.Percent != 100 || lastEvt.Summary == nil {
		t.Fatalf("event terakhir wajib Done=true, Percent=100, Summary!=nil; got %+v", lastEvt)
	}
	for i := 1; i < len(events); i++ {
		if events[i].Percent < events[i-1].Percent {
			t.Fatalf("persentase progres mundur dari %d%% ke %d%%", events[i-1].Percent, events[i].Percent)
		}
	}

	// 2. Validasi seluruh jurnal sistem Fase 2 & 3 (DEPRECIATION, CLOSING, OPNAME_ADJUST) tetap utuh!
	for _, pid := range protectedIDs {
		var chk domain.JournalEntry
		if err := database.Preload("Items").First(&chk, pid).Error; err != nil {
			t.Fatalf("jurnal sistem dilindungi ID=%d TERHAPUS saat Sync-All! err=%v", pid, err)
		}
		if len(chk.Items) != 2 {
			t.Fatalf("item jurnal sistem %s berubah setelah Sync-All: got %d items", chk.EntryNumber, len(chk.Items))
		}
	}
	if summary.PreservedSystemJournals < 3 {
		t.Fatalf("PreservedSystemJournals diharapkan >= 3, got %d", summary.PreservedSystemJournals)
	}

	// 3. Validasi PiutangDagang hasil sync menyimpan Location & DueDate (+30 hari)
	var syncedPiutang domain.PiutangDagang
	if err := database.Where("sales_invoice = ?", invNo).First(&syncedPiutang).Error; err != nil {
		t.Fatalf("PiutangDagang untuk %s tidak terbentuk: %v", invNo, err)
	}
	if syncedPiutang.Location != "Toko Sudirman" {
		t.Fatalf("PiutangDagang.Location diharapkan 'Toko Sudirman', got %q", syncedPiutang.Location)
	}
	if syncedPiutang.DueDate == nil || syncedPiutang.DueDate.Format("2006-01-02") != saleDate.AddDate(0, 0, 30).Format("2006-01-02") {
		t.Fatalf("PiutangDagang.DueDate diharapkan %s, got %v", saleDate.AddDate(0, 0, 30).Format("2006-01-02"), syncedPiutang.DueDate)
	}

	// 4. Validasi UtangDagang manual dilindungi & UtangDagang dari Purchase tersinkron
	var chkManualUtang domain.UtangDagang
	if err := database.First(&chkManualUtang, manualUtang.ID).Error; err != nil {
		t.Fatalf("UtangDagang manual terhapus saat Sync-All: %v", err)
	}
	var syncedUtang domain.UtangDagang
	if err := database.Where("purchase_nota = ?", notaNo).First(&syncedUtang).Error; err != nil {
		t.Fatalf("UtangDagang untuk Purchase %s tidak tersinkron saat Sync-All: %v", notaNo, err)
	}
	if syncedUtang.IsManual || syncedUtang.SaldoAkhir != 200000 || syncedUtang.DueDate == nil {
		t.Fatalf("UtangDagang hasil sync tidak valid: %+v", syncedUtang)
	}

	// 5. Validasi Master Tarif Pajak & Periode Tahun Buku
	if summary.TaxRatesEnsured < 8 {
		t.Fatalf("TaxRatesEnsured diharapkan >= 8, got %d", summary.TaxRatesEnsured)
	}
	if summary.PeriodsEnsured < 12 {
		t.Fatalf("PeriodsEnsured diharapkan >= 12, got %d", summary.PeriodsEnsured)
	}
}
