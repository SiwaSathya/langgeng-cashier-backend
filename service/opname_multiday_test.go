package service_test

import (
	"backend-cashier/db"
	"backend-cashier/domain"
	"backend-cashier/service"
	"fmt"
	"testing"
	"time"
)

func TestMultiDayDraftOpnameFullMovementsMetadataSyncAndPartialApprove(t *testing.T) {
	setupFeatureTestDB(t)
	database := db.Postgres.DB

	opnameSvc := service.NewOpnameService(database, service.NewStorageService())

	suffix := fmt.Sprintf("%d", time.Now().UnixNano()%1000000)

	var cat domain.Category
	database.FirstOrCreate(&cat, domain.Category{Name: "Cat MultiDay " + suffix})
	var brand domain.Brand
	database.FirstOrCreate(&brand, domain.Brand{Name: "Brand MultiDay " + suffix})
	var supp domain.Supplier
	database.FirstOrCreate(&supp, domain.Supplier{ID: "SUP-MD-" + suffix, Name: "Supp MultiDay"})

	prodA := domain.Product{
		Nama: "TV MultiDay A " + suffix, Kode: "MD-A-" + suffix,
		Saldo: 20, HBeli: 1000000, HJual: 1300000, Satuan: "UNIT",
		CategoryID: cat.ID, BrandID: brand.ID, SupplierID: supp.ID,
	}
	prodB := domain.Product{
		Nama: "Kulkas MultiDay B " + suffix, Kode: "MD-B-" + suffix,
		Saldo: 12, HBeli: 2000000, HJual: 2500000, Satuan: "UNIT",
		CategoryID: cat.ID, BrandID: brand.ID, SupplierID: supp.ID,
	}
	if err := database.Create(&prodA).Error; err != nil {
		t.Fatalf("create prodA failed: %v", err)
	}
	if err := database.Create(&prodB).Error; err != nil {
		t.Fatalf("create prodB failed: %v", err)
	}

	// Set initial branch stock di Toko Utama
	database.Create(&domain.ProductStock{ProductID: prodA.ID, Location: "Toko Utama", Saldo: 10})
	database.Create(&domain.ProductStock{ProductID: prodB.ID, Location: "Toko Utama", Saldo: 12})

	var createdProdIDs []uint
	createdProdIDs = append(createdProdIDs, prodA.ID, prodB.ID)
	var sessionIDs []uint

	defer func() {
		database.Unscoped().Where("product_id IN ?", createdProdIDs).Delete(&domain.StockMovement{})
		database.Unscoped().Where("product_id IN ?", createdProdIDs).Delete(&domain.StockOpnameItem{})
		database.Unscoped().Where("product_id IN ?", createdProdIDs).Delete(&domain.ProductStock{})
		if len(sessionIDs) > 0 {
			database.Unscoped().Where("id IN ?", sessionIDs).Delete(&domain.StockOpname{})
		}
		database.Unscoped().Where("id IN ?", createdProdIDs).Delete(&domain.Product{})
	}()

	// 1. Buka Sesi Draft di Hari 1
	sess, err := opnameSvc.CreateSession("Toko Utama", &cat.ID, "SUPERADMIN-MD", "SO Multi-Hari")
	if err != nil {
		t.Fatalf("CreateSession failed: %v", err)
	}
	sessionIDs = append(sessionIDs, sess.ID)

	if sess.TotalCounted != 0 {
		t.Fatalf("expected initial TotalCounted=0, got %d", sess.TotalCounted)
	}

	// 2. Hari 1: Petugas menghitung prodA = 10 unit
	itemA, err := opnameSvc.UpdateCountItem(sess.ID, prodA.ID, domain.UpdateOpnameItemRequest{
		PhysicalQty: 10,
		Reason:      "Cocok",
		Notes:       "Hitung Hari 1",
		CountedBy:   "STAFF-SO-1",
	})
	if err != nil {
		t.Fatalf("UpdateCountItem prodA failed: %v", err)
	}
	if !itemA.IsCounted || itemA.CountedAt == nil {
		t.Fatalf("expected itemA IsCounted=true and CountedAt!=nil")
	}
	originalCountedAt := *itemA.CountedAt

	time.Sleep(40 * time.Millisecond)

	// 3. Hari 2: Terjadi berbagai mutasi nyata di Toko Utama setelah prodA dihitung:
	//    SALE (-3), PURCHASE (+5), RETUR_CUSTOMER (+2), RETUR_DISTRIBUTOR (-1) => net delta = +3
	tx := database.Begin()
	for _, mv := range []struct {
		delta float64
		mtype string
		ref   string
	}{
		{-3, "SALE", "INV-MD-1"},
		{5, "PURCHASE", "PBL-MD-1"},
		{2, "RETUR_CUSTOMER", "RET-CUST-MD-1"},
		{-1, "RETUR_DISTRIBUTOR", "RET-DIST-MD-1"},
	} {
		if err := service.AdjustProductStock(tx, prodA.ID, "Toko Utama", mv.delta, mv.mtype, mv.ref, "Mutasi Hari 2", "KASIR-1"); err != nil {
			tx.Rollback()
			t.Fatalf("AdjustProductStock %s failed: %v", mv.mtype, err)
		}
	}
	// Juga ada transaksi di cabang lain (Toko Paye) -> TIDAK boleh mempengaruhi Toko Utama
	if err := service.AdjustProductStock(tx, prodA.ID, "Toko Paye", -4, "SALE", "INV-PAYE-MD", "Penjualan cabang lain", "KASIR-2"); err != nil {
		tx.Rollback()
		t.Fatalf("AdjustProductStock Paye failed: %v", err)
	}
	tx.Commit()

	time.Sleep(40 * time.Millisecond)

	// 4. Hari 2 sore: Petugas upload foto & tambah catatan pada prodA dengan MetadataOnly=true
	//    CountedAt TIDAK BOLEH bergeser, sehingga seluruh mutasi Hari 2 (+3) tetap terjaga!
	itemAMeta, err := opnameSvc.UpdateCountItem(sess.ID, prodA.ID, domain.UpdateOpnameItemRequest{
		PhysicalQty:  999, // harus diabaikan saat MetadataOnly=true
		Reason:       "Cocok",
		Notes:        "Hitung Hari 1 + Foto Susulan Hari 2",
		PhotoURL:     "/uploads/opname/photo_susulan.jpg",
		MetadataOnly: true,
	})
	if err != nil {
		t.Fatalf("MetadataOnly update failed: %v", err)
	}
	if itemAMeta.PhysicalQty != 10 {
		t.Errorf("MetadataOnly must not overwrite PhysicalQty: expected 10, got %.2f", itemAMeta.PhysicalQty)
	}
	if itemAMeta.CountedAt == nil || !itemAMeta.CountedAt.Equal(originalCountedAt) {
		t.Errorf("MetadataOnly shifted CountedAt! expected %v, got %v", originalCountedAt, itemAMeta.CountedAt)
	}
	if itemAMeta.PostCountDelta != 3 || itemAMeta.EstimatedFinalQty != 13 {
		t.Errorf("expected live PostCountDelta=+3 & EstimatedFinalQty=13, got delta=%.2f est=%.2f", itemAMeta.PostCountDelta, itemAMeta.EstimatedFinalQty)
	}

	// 5. Hari 2: Admin menambahkan produk baru prodC ke master produk -> SyncMissingProducts menariknya ke sesi Draft
	prodC := domain.Product{
		Nama: "AC Baru MultiDay C " + suffix, Kode: "MD-C-" + suffix,
		Saldo: 4, HBeli: 3000000, HJual: 3500000, Satuan: "UNIT",
		CategoryID: cat.ID, BrandID: brand.ID, SupplierID: supp.ID,
	}
	if err := database.Create(&prodC).Error; err != nil {
		t.Fatalf("create prodC failed: %v", err)
	}
	createdProdIDs = append(createdProdIDs, prodC.ID)
	database.Create(&domain.ProductStock{ProductID: prodC.ID, Location: "Toko Utama", Saldo: 4})

	syncRes, err := opnameSvc.SyncMissingProducts(sess.ID)
	if err != nil {
		t.Fatalf("SyncMissingProducts failed: %v", err)
	}
	if syncRes.AddedCount != 1 || syncRes.TotalItems != 3 || syncRes.TotalCounted != 1 {
		t.Errorf("unexpected SyncMissingProducts result: %+v", syncRes)
	}

	// 6. Cek GetSession live preview sebelum approval
	loadedSess, err := opnameSvc.GetSession(sess.ID)
	if err != nil {
		t.Fatalf("GetSession failed: %v", err)
	}
	if loadedSess.TotalCounted != 1 || len(loadedSess.Items) != 3 {
		t.Errorf("expected TotalCounted=1 & 3 items, got counted=%d len=%d", loadedSess.TotalCounted, len(loadedSess.Items))
	}
	for _, it := range loadedSess.Items {
		if it.ProductID == prodA.ID {
			if it.PostCountDelta != 3 || it.EstimatedFinalQty != 13 {
				t.Errorf("GetSession prodA live delta mismatch: delta=%.2f est=%.2f", it.PostCountDelta, it.EstimatedFinalQty)
			}
		}
	}

	// 7. Submit -> ReopenDraft -> Submit lagi
	if _, err := opnameSvc.SubmitForApproval(sess.ID, "Ajukan sementara"); err != nil {
		t.Fatalf("SubmitForApproval failed: %v", err)
	}
	reopened, err := opnameSvc.ReopenDraft(sess.ID)
	if err != nil {
		t.Fatalf("ReopenDraft failed: %v", err)
	}
	if reopened.Status != "Draft" {
		t.Errorf("expected status Draft after ReopenDraft, got %s", reopened.Status)
	}
	if _, err := opnameSvc.SubmitForApproval(sess.ID, "Ajukan final"); err != nil {
		t.Fatalf("second SubmitForApproval failed: %v", err)
	}

	// 8. Approve dengan OnlyCounted=true:
	//    - Hanya prodA (IsCounted=true) diterapkan -> saldo akhir harus 10 + 3 = 13!
	//    - prodB & prodC (IsCounted=false) ditandai Skipped=true & saldo cabang tetap utuh (12 & 4)!
	approved, err := opnameSvc.ApproveSessionWithOptions(sess.ID, "SUPERADMIN-MD", domain.ApproveOpnameRequest{
		OnlyCounted: true,
	})
	if err != nil {
		t.Fatalf("ApproveSessionWithOptions(OnlyCounted) failed: %v", err)
	}
	if approved.AppliedItemsCount != 1 || approved.SkippedItemsCount != 2 {
		t.Errorf("expected Applied=1 Skipped=2, got Applied=%d Skipped=%d", approved.AppliedItemsCount, approved.SkippedItemsCount)
	}

	var psA, psB, psC domain.ProductStock
	database.Where("product_id = ? AND location = ?", prodA.ID, "Toko Utama").First(&psA)
	database.Where("product_id = ? AND location = ?", prodB.ID, "Toko Utama").First(&psB)
	database.Where("product_id = ? AND location = ?", prodC.ID, "Toko Utama").First(&psC)

	if psA.Saldo != 13 {
		t.Errorf("prodA Toko Utama expected 13 (10 physical + 3 post-count movements), got %.2f", psA.Saldo)
	}
	if psB.Saldo != 12 {
		t.Errorf("prodB (skipped) expected untouched saldo 12, got %.2f", psB.Saldo)
	}
	if psC.Saldo != 4 {
		t.Errorf("prodC (skipped) expected untouched saldo 4, got %.2f", psC.Saldo)
	}

	// Pastikan item prodB & prodC tercatat Skipped=true di DB dan tidak ada OPNAME_ADJUST movement untuk keduanya
	var skippedCount int64
	database.Model(&domain.StockOpnameItem{}).Where("stock_opname_id = ? AND skipped = ?", sess.ID, true).Count(&skippedCount)
	if skippedCount != 2 {
		t.Errorf("expected 2 skipped items in DB, got %d", skippedCount)
	}
	var mvBCount int64
	database.Model(&domain.StockMovement{}).Where("product_id = ? AND movement_type = ?", prodB.ID, "OPNAME_ADJUST").Count(&mvBCount)
	if mvBCount != 0 {
		t.Errorf("expected 0 OPNAME_ADJUST movements for skipped prodB, got %d", mvBCount)
	}
}
