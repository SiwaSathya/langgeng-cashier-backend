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

func TestSyncAllAccountingWipeAndRecreate(t *testing.T) {
	setupFeatureTestDB(t)
	database := db.Postgres.DB

	// Bersihkan jika ada sisa data test sebelumnya
	database.Unscoped().Where("sales_invoice LIKE ?", "%TEST-SYNC%").Delete(&domain.PiutangDagang{})
	database.Unscoped().Where("reference LIKE ?", "%TEST-SYNC%").Delete(&domain.JournalEntry{})
	database.Unscoped().Where("nota LIKE ?", "%TEST-SYNC%").Delete(&domain.Expense{})
	database.Unscoped().Where("nota LIKE ?", "%TEST-SYNC%").Delete(&domain.Purchase{})
	database.Unscoped().Where("invoice LIKE ?", "%TEST-SYNC%").Delete(&domain.Sales{})
	database.Unscoped().Where("kode LIKE ?", "%TEST-SYNC%").Delete(&domain.Product{})
	database.Unscoped().Where("id LIKE ?", "%USER-SYNC%").Delete(&domain.User{})

	accountingSvc := service.NewAccountingService(database)

	testSuffix := fmt.Sprintf("%d", time.Now().UnixNano())
	testInvoice := fmt.Sprintf("INV-TEST-SYNC-%s", testSuffix)
	testNotaPurchase := fmt.Sprintf("NOTA-TEST-SYNC-%s", testSuffix)
	testNotaExpense := fmt.Sprintf("EXP-TEST-SYNC-%s", testSuffix)

	var supplier domain.Supplier
	database.FirstOrCreate(&supplier, domain.Supplier{ID: "SUPP-SYNC", Name: "Supplier Sync"})

	var category domain.Category
	database.FirstOrCreate(&category, domain.Category{Name: "Kategori Sync"})

	var brand domain.Brand
	database.FirstOrCreate(&brand, domain.Brand{Name: "Brand Sync"})

	user := domain.User{
		ID:       fmt.Sprintf("USER-SYNC-%s", testSuffix),
		Name:     "User Sync",
		Username: fmt.Sprintf("usersync_%s", testSuffix),
		Role:     "kasir",
		Location: "Toko Utama",
	}
	if err := database.Create(&user).Error; err != nil {
		t.Fatalf("failed to create user: %v", err)
	}

	// Buat produk dummy
	dummyProduct := domain.Product{
		Model:      gorm.Model{CreatedAt: time.Now()},
		Nama:       "Produk Sync Test " + testSuffix,
		Kode:       "PROD-SYNC-" + testSuffix,
		Saldo:      10,
		HBeli:      100000,
		HJual:      150000,
		Satuan:     "PCS",
		SupplierID: supplier.ID,
		CategoryID: category.ID,
		BrandID:    brand.ID,
	}
	if err := database.Create(&dummyProduct).Error; err != nil {
		database.Unscoped().Delete(&user)
		t.Fatalf("failed to create dummy product: %v", err)
	}

	// Buat transaksi Sales dummy (Bon / DP)
	dummySale := domain.Sales{
		Model:         gorm.Model{CreatedAt: time.Now()},
		Invoice:       testInvoice,
		ProductID:     dummyProduct.ID,
		UserID:        user.ID,
		MemberName:    "Customer Sync Test",
		Qty:           1,
		HBeli:         100000,
		HJual:         150000,
		TotalNetto:    150000,
		AmountPaid:    50000,
		PaymentMethod: "Tunai",
		IsDp:          true,
		Status:        "Belum Lunas",
		Location:      "Toko Utama",
	}
	if err := database.Create(&dummySale).Error; err != nil {
		database.Unscoped().Where("kode = ?", dummyProduct.Kode).Delete(&domain.Product{})
		database.Unscoped().Delete(&user)
		t.Fatalf("failed to create dummy sale: %v", err)
	}

	// Buat transaksi Purchase dummy
	dummyPurchase := domain.Purchase{
		Model:     gorm.Model{CreatedAt: time.Now()},
		Nota:      testNotaPurchase,
		ProductID: dummyProduct.ID,
		Total:     200000,
		Location:  "Toko Utama",
		Tanggal:   time.Now(),
	}
	if err := database.Create(&dummyPurchase).Error; err != nil {
		database.Unscoped().Where("invoice = ?", testInvoice).Delete(&domain.Sales{})
		database.Unscoped().Where("kode = ?", dummyProduct.Kode).Delete(&domain.Product{})
		database.Unscoped().Delete(&user)
		t.Fatalf("failed to create dummy purchase: %v", err)
	}

	// Buat pengeluaran Expense dummy
	dummyExpense := domain.Expense{
		Model:     gorm.Model{CreatedAt: time.Now()},
		Nota:      testNotaExpense,
		Deskripsi: "Beban Listrik Operasional Toko Test",
		Kategori:  "Listrik",
		Total:     75000,
		Location:  "Toko Utama",
		Tanggal:   time.Now(),
		UserID:    user.ID,
	}
	if err := database.Create(&dummyExpense).Error; err != nil {
		database.Unscoped().Where("nota = ?", testNotaPurchase).Delete(&domain.Purchase{})
		database.Unscoped().Where("invoice = ?", testInvoice).Delete(&domain.Sales{})
		database.Unscoped().Where("kode = ?", dummyProduct.Kode).Delete(&domain.Product{})
		database.Unscoped().Delete(&user)
		t.Fatalf("failed to create dummy expense: %v", err)
	}

	defer func() {
		database.Unscoped().Where("sales_invoice = ?", testInvoice).Delete(&domain.PiutangDagang{})
		database.Unscoped().Where("reference IN ?", []string{testInvoice, testNotaPurchase, testNotaExpense}).Delete(&domain.JournalEntry{})
		database.Unscoped().Where("nota = ?", testNotaExpense).Delete(&domain.Expense{})
		database.Unscoped().Where("nota = ?", testNotaPurchase).Delete(&domain.Purchase{})
		database.Unscoped().Where("invoice = ?", testInvoice).Delete(&domain.Sales{})
		database.Unscoped().Where("kode = ?", dummyProduct.Kode).Delete(&domain.Product{})
		database.Unscoped().Delete(&user)
	}()

	// 1. Eksekusi pertama sinkronisasi akuntansi
	summary1, err := accountingSvc.SyncAllAccounting(database)
	if err != nil {
		t.Fatalf("SyncAllAccounting first run failed: %v", err)
	}

	if summary1.SalesSynced < 1 {
		t.Errorf("expected at least 1 sales synced, got %d", summary1.SalesSynced)
	}
	if summary1.PurchasesSynced < 1 {
		t.Errorf("expected at least 1 purchase synced, got %d", summary1.PurchasesSynced)
	}
	if summary1.ExpensesSynced < 1 {
		t.Errorf("expected at least 1 expense synced, got %d", summary1.ExpensesSynced)
	}
	if summary1.PiutangSynced < 1 {
		t.Errorf("expected at least 1 piutang synced, got %d", summary1.PiutangSynced)
	}

	// Verifikasi entri jurnal test benar-benar tersimpan
	var jvSales domain.JournalEntry
	if err := database.Where("reference = ?", testInvoice).First(&jvSales).Error; err != nil {
		t.Fatalf("expected sales journal entry created, err: %v", err)
	}

	// 2. Eksekusi kedua sinkronisasi akuntansi (Mekanisme Wipe-First & Re-Create)
	summary2, err := accountingSvc.SyncAllAccounting(database)
	if err != nil {
		t.Fatalf("SyncAllAccounting second run (wipe & recreate) failed: %v", err)
	}

	// Pada eksekusi kedua, data lama harus terhapus lebih dulu
	if summary2.DeletedJournals == 0 {
		t.Errorf("expected summary2.DeletedJournals > 0, got %d", summary2.DeletedJournals)
	}
	if summary2.DeletedItems == 0 {
		t.Errorf("expected summary2.DeletedItems > 0, got %d", summary2.DeletedItems)
	}

	// Dan jurnal berhasil di-generate kembali secara bersih
	var jvSalesRecreated domain.JournalEntry
	if err := database.Where("reference = ?", testInvoice).First(&jvSalesRecreated).Error; err != nil {
		t.Fatalf("expected sales journal entry recreated after wipe, err: %v", err)
	}
}

func TestEnsureStandardAccountsWithSoftDeleted(t *testing.T) {
	setupFeatureTestDB(t)
	database := db.Postgres.DB
	accountingSvc := service.NewAccountingService(database)

	// Pastikan akun standar awal terbuat
	if _, err := accountingSvc.EnsureStandardAccounts(database); err != nil {
		t.Fatalf("failed initial EnsureStandardAccounts: %v", err)
	}

	// Soft-delete akun standar "PERSEDIAAN BARANG DAGANGAN" dan "BIAYA LAIN LAIN"
	namesToTest := []string{"PERSEDIAAN BARANG DAGANGAN", "BIAYA LAIN LAIN"}
	var codesToTest []string
	for _, name := range namesToTest {
		var acc domain.Account
		if err := database.Where("LOWER(name) = LOWER(?)", name).First(&acc).Error; err != nil {
			t.Fatalf("expected standard account %q to exist before soft-delete: %v", name, err)
		}
		codesToTest = append(codesToTest, acc.Code)

		if err := database.Where("code = ?", acc.Code).Delete(&domain.Account{}).Error; err != nil {
			t.Fatalf("failed to soft delete account %s (%s): %v", acc.Code, name, err)
		}

		// Verifikasi bahwa secara default (scoped), akun dianggap record not found
		var checkDeleted domain.Account
		if err := database.Where("code = ?", acc.Code).First(&checkDeleted).Error; err == nil {
			t.Fatalf("expected account %s to be soft-deleted and not found, but was found", acc.Code)
		}

		// Namun dengan Unscoped(), akun tetap ada dengan deleted_at != nil
		var checkUnscoped domain.Account
		if err := database.Unscoped().Where("code = ?", acc.Code).First(&checkUnscoped).Error; err != nil {
			t.Fatalf("expected account %s to exist in Unscoped(), err: %v", acc.Code, err)
		}
		if !checkUnscoped.DeletedAt.Valid {
			t.Fatalf("expected account %s to have DeletedAt.Valid == true", acc.Code)
		}
	}

	// Panggil kembali EnsureStandardAccounts - harus berhasil tanpa error pelanggaran unique constraint idx_accounts_code
	restoredCount, err := accountingSvc.EnsureStandardAccounts(database)
	if err != nil {
		t.Fatalf("EnsureStandardAccounts failed on soft-deleted accounts: %v", err)
	}
	t.Logf("EnsureStandardAccounts restored %d accounts successfully", restoredCount)

	// Verifikasi bahwa kedua akun telah dipulihkan (deleted_at kembali nil / scoped query menemukannya)
	for _, code := range codesToTest {
		var restored domain.Account
		if err := database.Where("code = ?", code).First(&restored).Error; err != nil {
			t.Fatalf("expected account %s to be restored, but query returned err: %v", code, err)
		}
		if restored.DeletedAt.Valid {
			t.Fatalf("expected restored account %s to have DeletedAt.Valid == false", code)
		}
	}
}


func TestSyncAllAccountingExpensesWithHyphenShortAndDuplicateNota(t *testing.T) {
	setupFeatureTestDB(t)
	database := db.Postgres.DB
	accountingSvc := service.NewAccountingService(database)

	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	tag := "EXP-HYPHEN-BUG-" + suffix

	var user domain.User
	if err := database.First(&user).Error; err != nil {
		user = domain.User{ID: "U-EXP-SYNC-" + suffix, Name: "Tester", Username: "u_exp_" + suffix, Password: "x", Role: "superadmin", Location: "Toko Utama"}
		if err := database.Create(&user).Error; err != nil {
			t.Fatalf("gagal buat user: %v", err)
		}
		t.Cleanup(func() { database.Unscoped().Delete(&user) })
	}

	var product domain.Product
	if err := database.First(&product).Error; err != nil {
		t.Skip("Tidak ada produk di DB uji")
	}

	// Buat 1 sales supaya JV-SALES-... ada di journal_entries sebelum Step 5 (seperti kondisi production)
	sale := domain.Sales{
		Invoice:       "PJL-SYNC-BUG-" + suffix,
		ProductID:     product.ID,
		UserID:        user.ID,
		MemberName:    tag,
		Qty:           1,
		HJual:         100000,
		TotalNetto:    100000,
		AmountPaid:    100000,
		PaymentMethod: "Tunai",
		Status:        "Lunas",
		Location:      "Toko Utama",
	}
	if err := database.Create(&sale).Error; err != nil {
		t.Fatalf("gagal buat sales uji: %v", err)
	}

	// Buat 4 pengeluaran yang sebelumnya SELALU hilang/terlewati saat sync-all:
	// 1. Nota "-" (dulu cocok LIKE '%-%' ke JV-SALES-...)
	// 2. Nota "1" (dulu cocok LIKE '%1%' ke JV-SALES-...1...)
	// 3 & 4. Dua pengeluaran berbeda yang sama-sama pakai nota "EXP-001"
	cases := []struct {
		nota string
		desc string
		loc  string
		tot  float64
	}{
		{"-", tag + " Bensin Nota Strip", "Toko Utama", 35000},
		{"1", tag + " Makan Nota Angka Pendek", "Toko Sudirman", 45000},
		{"EXP-001", tag + " Listrik Nota Duplikat A", "Toko Paye", 120000},
		{"EXP-001", tag + " Internet Nota Duplikat B", "Toko Utama", 80000},
	}

	var createdExps []domain.Expense
	for _, tc := range cases {
		e := domain.Expense{
			Nota:      tc.nota,
			Kategori:  "Operasional",
			Deskripsi: tc.desc,
			Total:     tc.tot,
			Tanggal:   time.Now(),
			UserID:    user.ID,
			Location:  tc.loc,
		}
		if err := database.Create(&e).Error; err != nil {
			t.Fatalf("gagal buat expense uji (%s): %v", tc.desc, err)
		}
		createdExps = append(createdExps, e)
	}

	t.Cleanup(func() {
		for _, e := range createdExps {
			database.Unscoped().Where("entry_number LIKE ?", fmt.Sprintf("JV-EXP-ID%d-%%", e.ID)).Delete(&domain.JournalEntry{})
			database.Unscoped().Delete(&e)
		}
		database.Unscoped().Where("reference = ?", sale.Invoice).Delete(&domain.JournalEntry{})
		database.Unscoped().Delete(&sale)
	})

	// 1. Jalankan SyncAllAccounting
	if _, err := accountingSvc.SyncAllAccounting(database); err != nil {
		t.Fatalf("SyncAllAccounting gagal: %v", err)
	}

	// Pastikan KEEMPAT pengeluaran semua memiliki tepat 1 jurnal pengeluaran (tidak ada yang hilang!)
	for _, e := range createdExps {
		var cnt int64
		database.Model(&domain.JournalEntry{}).
			Where("entry_number LIKE ?", fmt.Sprintf("JV-EXP-ID%d-%%", e.ID)).
			Count(&cnt)
		if cnt != 1 {
			t.Fatalf("pengeluaran ID=%d nota=%q (%s) harus punya tepat 1 jurnal setelah sync-all, got %d", e.ID, e.Nota, e.Deskripsi, cnt)
		}
	}

	// 2. Jalankan SyncMissingExpenseJournals ulang -> harus idempoten (0 duplikat baru untuk 4 expense tadi)
	if _, err := accountingSvc.SyncMissingExpenseJournals(database); err != nil {
		t.Fatalf("SyncMissingExpenseJournals gagal: %v", err)
	}
	for _, e := range createdExps {
		var cnt int64
		database.Model(&domain.JournalEntry{}).
			Where("entry_number LIKE ?", fmt.Sprintf("JV-EXP-ID%d-%%", e.ID)).
			Count(&cnt)
		if cnt != 1 {
			t.Fatalf("pengeluaran ID=%d terduplikasi setelah SyncMissingExpenseJournals, got %d", e.ID, cnt)
		}
	}
}
