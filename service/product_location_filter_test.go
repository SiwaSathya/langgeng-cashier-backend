package service_test

import (
	"backend-cashier/db"
	"backend-cashier/domain"
	"backend-cashier/service"
	"fmt"
	"testing"
	"time"
)

func TestProductLocationFilterOnlyPositiveQty(t *testing.T) {
	setupFeatureTestDB(t)
	database := db.Postgres.DB

	prodSvc := service.NewProductService(database)
	suffix := fmt.Sprintf("LOCFLT-%d", time.Now().UnixNano())

	var cat domain.Category
	if err := database.First(&cat).Error; err != nil {
		cat = domain.Category{Name: "Kategori Uji " + suffix}
		if err := database.Create(&cat).Error; err != nil {
			t.Fatalf("gagal membuat kategori uji: %v", err)
		}
		t.Cleanup(func() {
			database.Unscoped().Delete(&cat)
		})
	}

	var brand domain.Brand
	if err := database.First(&brand).Error; err != nil {
		brand = domain.Brand{Name: "Brand Uji " + suffix}
		if err := database.Create(&brand).Error; err != nil {
			t.Fatalf("gagal membuat brand uji: %v", err)
		}
		t.Cleanup(func() {
			database.Unscoped().Delete(&brand)
		})
	}

	var supplier domain.Supplier
	if err := database.First(&supplier).Error; err != nil {
		supplier = domain.Supplier{ID: "SUP-" + suffix, Name: "Supplier Uji " + suffix}
		if err := database.Create(&supplier).Error; err != nil {
			t.Fatalf("gagal membuat supplier uji: %v", err)
		}
		t.Cleanup(func() {
			database.Unscoped().Delete(&supplier)
		})
	}

	productsToCreate := []domain.Product{
		{Kode: suffix + "-A", Nama: "Produk Sudirman Positif " + suffix, Satuan: "Unit", Saldo: 20, HBeli: 100000, HJual: 150000, CategoryID: cat.ID, BrandID: brand.ID, SupplierID: supplier.ID},
		{Kode: suffix + "-B", Nama: "Produk Sudirman Nol " + suffix, Satuan: "Unit", Saldo: 12, HBeli: 100000, HJual: 150000, CategoryID: cat.ID, BrandID: brand.ID, SupplierID: supplier.ID},
		{Kode: suffix + "-C", Nama: "Produk Sudirman Minus " + suffix, Satuan: "Unit", Saldo: 5, HBeli: 100000, HJual: 150000, CategoryID: cat.ID, BrandID: brand.ID, SupplierID: supplier.ID},
		{Kode: suffix + "-D", Nama: "Produk Tanpa Row Sudirman " + suffix, Satuan: "Unit", Saldo: 99, HBeli: 100000, HJual: 150000, CategoryID: cat.ID, BrandID: brand.ID, SupplierID: supplier.ID},
	}

	createdIDs := make([]uint, 0, len(productsToCreate))
	for i := range productsToCreate {
		if err := database.Create(&productsToCreate[i]).Error; err != nil {
			t.Fatalf("gagal membuat produk uji %d: %v", i, err)
		}
		createdIDs = append(createdIDs, productsToCreate[i].ID)
	}

	t.Cleanup(func() {
		database.Unscoped().Where("product_id IN ?", createdIDs).Delete(&domain.ProductStock{})
		database.Unscoped().Where("id IN ?", createdIDs).Delete(&domain.Product{})
	})

	stocks := []domain.ProductStock{
		// Produk A: Toko Sudirman = 7 (> 0), Toko Utama = 0
		{ProductID: productsToCreate[0].ID, Location: "Toko Sudirman", Saldo: 7},
		{ProductID: productsToCreate[0].ID, Location: "Toko Utama", Saldo: 0},
		// Produk B: Toko Sudirman = 0, Toko Utama = 12 (> 0)
		{ProductID: productsToCreate[1].ID, Location: "Toko Sudirman", Saldo: 0},
		{ProductID: productsToCreate[1].ID, Location: "Toko Utama", Saldo: 12},
		// Produk C: Toko Sudirman = -3 (< 0), Toko Utama = 5 (> 0)
		{ProductID: productsToCreate[2].ID, Location: "Toko Sudirman", Saldo: -3},
		{ProductID: productsToCreate[2].ID, Location: "Toko Utama", Saldo: 5},
		// Produk D: hanya di Toko Paye = 99 (tidak punya row Toko Sudirman)
		{ProductID: productsToCreate[3].ID, Location: "Toko Paye", Saldo: 99},
	}
	if err := database.Create(&stocks).Error; err != nil {
		t.Fatalf("gagal membuat stok uji: %v", err)
	}

	// 1. Filter "Toko Sudirman" -> hanya Produk A (saldo 7 > 0)
	resSudirman, totalSudirman, err := prodSvc.GetAll(suffix, 1, 20, "Toko Sudirman")
	if err != nil {
		t.Fatalf("GetAll Toko Sudirman gagal: %v", err)
	}
	if totalSudirman != 1 || len(resSudirman) != 1 || resSudirman[0].ID != productsToCreate[0].ID {
		t.Fatalf("expected hanya Produk A (total=1), got total=%d len=%d", totalSudirman, len(resSudirman))
	}

	// 2. Alias singkat "sudirman" -> juga hanya Produk A
	resAlias, totalAlias, err := prodSvc.GetAll(suffix, 1, 20, "sudirman")
	if err != nil {
		t.Fatalf("GetAll alias sudirman gagal: %v", err)
	}
	if totalAlias != 1 || len(resAlias) != 1 || resAlias[0].ID != productsToCreate[0].ID {
		t.Fatalf("expected alias sudirman mengembalikan hanya Produk A, got total=%d", totalAlias)
	}

	// 3. Filter "Toko Utama" -> Produk B (12) dan Produk C (5)
	resUtama, totalUtama, err := prodSvc.GetAll(suffix, 1, 20, "Toko Utama")
	if err != nil {
		t.Fatalf("GetAll Toko Utama gagal: %v", err)
	}
	if totalUtama != 2 || len(resUtama) != 2 {
		t.Fatalf("expected 2 produk di Toko Utama (B dan C), got total=%d", totalUtama)
	}

	// 4. Filter "Pusat" wajib ditolak
	if _, _, err := prodSvc.GetAll(suffix, 1, 20, "Pusat"); err == nil {
		t.Fatalf("expected error saat filter lokasi Pusat")
	}

	// 5. Historical Stock Report untuk "Toko Sudirman" -> hanya Produk A dengan qty 7 (bukan global 20)
	today := time.Now().Format("2006-01-02")
	histReport, err := prodSvc.GetHistoricalStockReport(today, "Toko Sudirman", suffix)
	if err != nil {
		t.Fatalf("GetHistoricalStockReport gagal: %v", err)
	}
	if histReport.TotalItems != 1 || len(histReport.Items) != 1 {
		t.Fatalf("expected 1 item di historical report Toko Sudirman, got %d", histReport.TotalItems)
	}
	if histReport.Items[0].ProductID != productsToCreate[0].ID || histReport.Items[0].QtyStok != 7 {
		t.Fatalf("expected Produk A qty=7 di historical report Toko Sudirman, got id=%d qty=%.0f", histReport.Items[0].ProductID, histReport.Items[0].QtyStok)
	}
}
