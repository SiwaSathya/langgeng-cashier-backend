package service_test

import (
	"backend-cashier/db"
	"backend-cashier/domain"
	"backend-cashier/service"
	"fmt"
	"testing"
	"time"
)

func TestClassifyProductMovementThresholds(t *testing.T) {
	t.Run("FastMovingByQty30Days", func(t *testing.T) {
		res := service.ClassifyProductMovement(service.MovementClassificationInput{
			QtySold:       12,
			TxCount:       4,
			CurrentStock:  5,
			EffectiveDays: 30,
		})
		if res.MovementClass != domain.MovementFast {
			t.Fatalf("expected FAST_MOVING, got %s", res.MovementClass)
		}
		if res.MonthlyVelocityQty != 12.0 {
			t.Fatalf("expected monthly velocity 12.0, got %.2f", res.MonthlyVelocityQty)
		}
		if !res.NeedsUrgentRestock {
			t.Fatalf("expected NeedsUrgentRestock true for DOI %.1f", *res.DaysOfInventory)
		}
	})

	t.Run("FastMovingByFrequencyAndSellThrough", func(t *testing.T) {
		// 6 unit terjual dalam 6 nota (30 hari), sisa stok 4 -> sell-through 60% >= 50%, tx 6 >= 5 -> FAST
		res := service.ClassifyProductMovement(service.MovementClassificationInput{
			QtySold:       6,
			TxCount:       6,
			CurrentStock:  4,
			EffectiveDays: 30,
		})
		if res.MovementClass != domain.MovementFast {
			t.Fatalf("expected FAST_MOVING via freq+sell-through, got %s (sellThrough=%.1f)", res.MovementClass, res.SellThroughPct)
		}
	})

	t.Run("NormalMovingByQty", func(t *testing.T) {
		res := service.ClassifyProductMovement(service.MovementClassificationInput{
			QtySold:       5,
			TxCount:       2,
			CurrentStock:  20,
			EffectiveDays: 30,
		})
		if res.MovementClass != domain.MovementNormal {
			t.Fatalf("expected NORMAL_MOVING, got %s", res.MovementClass)
		}
		if res.IsDeadStock {
			t.Fatalf("expected IsDeadStock false")
		}
	})

	t.Run("NormalMovingByFrequencyAndSellThrough", func(t *testing.T) {
		// 2 unit terjual dalam 2 nota, stok 5 -> sell-through 28.6% >= 20%, tx 2 >= 2 -> NORMAL
		res := service.ClassifyProductMovement(service.MovementClassificationInput{
			QtySold:       2,
			TxCount:       2,
			CurrentStock:  5,
			EffectiveDays: 30,
		})
		if res.MovementClass != domain.MovementNormal {
			t.Fatalf("expected NORMAL_MOVING via freq+sell-through, got %s", res.MovementClass)
		}
	})

	t.Run("SlowMovingLowSales", func(t *testing.T) {
		res := service.ClassifyProductMovement(service.MovementClassificationInput{
			QtySold:       1,
			TxCount:       1,
			CurrentStock:  15,
			EffectiveDays: 30,
		})
		if res.MovementClass != domain.MovementSlow {
			t.Fatalf("expected SLOW_MOVING, got %s", res.MovementClass)
		}
		if res.IsDeadStock {
			t.Fatalf("expected IsDeadStock false because qty_sold=1")
		}
	})

	t.Run("SlowMovingDeadStockZeroSalesWithStock", func(t *testing.T) {
		res := service.ClassifyProductMovement(service.MovementClassificationInput{
			QtySold:       0,
			TxCount:       0,
			CurrentStock:  8,
			EffectiveDays: 30,
		})
		if res.MovementClass != domain.MovementSlow {
			t.Fatalf("expected SLOW_MOVING, got %s", res.MovementClass)
		}
		if !res.IsDeadStock {
			t.Fatalf("expected IsDeadStock true when qty=0 and stock=8")
		}
		if res.DaysOfInventory != nil {
			t.Fatalf("expected nil DOI when qty=0, got %v", *res.DaysOfInventory)
		}
	})

	t.Run("SlowMovingZeroSalesZeroStockNotDeadStock", func(t *testing.T) {
		res := service.ClassifyProductMovement(service.MovementClassificationInput{
			QtySold:       0,
			TxCount:       0,
			CurrentStock:  0,
			EffectiveDays: 30,
		})
		if res.MovementClass != domain.MovementSlow {
			t.Fatalf("expected SLOW_MOVING, got %s", res.MovementClass)
		}
		if res.IsDeadStock {
			t.Fatalf("expected IsDeadStock false when stock=0")
		}
	})

	t.Run("EarlyMonthGuardPreventsFalseFast", func(t *testing.T) {
		// 1 unit terjual dengan basis efektif 7 hari -> 4.3 unit/30 hr (NORMAL, bukan FAST!)
		res := service.ClassifyProductMovement(service.MovementClassificationInput{
			QtySold:       1,
			TxCount:       1,
			CurrentStock:  10,
			EffectiveDays: 7,
		})
		if res.MovementClass != domain.MovementNormal {
			t.Fatalf("expected NORMAL_MOVING on early month guard, got %s (vel=%.1f)", res.MovementClass, res.MonthlyVelocityQty)
		}
	})
}

func TestGetProductMovementAnalysisIntegration(t *testing.T) {
	setupFeatureTestDB(t)
	database := db.Postgres.DB

	var user domain.User
	if err := database.First(&user).Error; err != nil {
		t.Skip("skip karena tidak ada data user di DB test")
	}

	var supplier domain.Supplier
	if err := database.First(&supplier).Error; err != nil {
		t.Skip("skip karena tidak ada data supplier di DB test")
	}

	var brand domain.Brand
	if err := database.First(&brand).Error; err != nil {
		t.Skip("skip karena tidak ada data brand di DB test")
	}

	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	testLoc := "Toko MoveTest " + suffix

	cat := domain.Category{Name: "CatMove-" + suffix}
	if err := database.Create(&cat).Error; err != nil {
		t.Fatalf("gagal create category: %v", err)
	}

	// Buat 4 produk: Fast, Normal, Slow (1 terjual), Dead Stock (0 terjual, stok 7 di lokasi)
	pFast := domain.Product{Kode: "MV-FAST-" + suffix, Nama: "Kabel HDMI Fast " + suffix, Satuan: "PCS", Saldo: 5, HBeli: 20000, HJual: 35000, SupplierID: supplier.ID, CategoryID: cat.ID, BrandID: brand.ID}
	pNorm := domain.Product{Kode: "MV-NORM-" + suffix, Nama: "Rice Cooker Normal " + suffix, Satuan: "UNIT", Saldo: 12, HBeli: 200000, HJual: 300000, SupplierID: supplier.ID, CategoryID: cat.ID, BrandID: brand.ID}
	pSlow := domain.Product{Kode: "MV-SLOW-" + suffix, Nama: "Blender Slow " + suffix, Satuan: "UNIT", Saldo: 9, HBeli: 150000, HJual: 220000, SupplierID: supplier.ID, CategoryID: cat.ID, BrandID: brand.ID}
	pDead := domain.Product{Kode: "MV-DEAD-" + suffix, Nama: "Radio Antik Dead " + suffix, Satuan: "UNIT", Saldo: 10, HBeli: 100000, HJual: 150000, SupplierID: supplier.ID, CategoryID: cat.ID, BrandID: brand.ID}

	for _, p := range []*domain.Product{&pFast, &pNorm, &pSlow, &pDead} {
		if err := database.Create(p).Error; err != nil {
			t.Fatalf("gagal create product %s: %v", p.Kode, err)
		}
	}

	// Buat stok lokasi spesifik di product_stocks
	stocks := []domain.ProductStock{
		{ProductID: pFast.ID, Location: testLoc, Saldo: 3},
		{ProductID: pNorm.ID, Location: testLoc, Saldo: 10},
		{ProductID: pSlow.ID, Location: testLoc, Saldo: 6},
		{ProductID: pDead.ID, Location: testLoc, Saldo: 7},
	}
	for i := range stocks {
		if err := database.Create(&stocks[i]).Error; err != nil {
			t.Fatalf("gagal create product_stock: %v", err)
		}
	}

	// Buat penjualan dalam 30 hari terakhir pada testLoc
	now := time.Now()
	salesData := []domain.Sales{
		// pFast: 12 unit terjual (3 nota) -> monthly velocity = 12 >= 10 -> FAST_MOVING
		{Invoice: "INV-MV-F1-" + suffix, ProductID: pFast.ID, Qty: 5, UserID: user.ID, Location: testLoc, HBeli: 20000, HJual: 35000, TotalNetto: 175000, PaymentMethod: "Tunai", AmountPaid: 175000, Status: "Lunas"},
		{Invoice: "INV-MV-F2-" + suffix, ProductID: pFast.ID, Qty: 4, UserID: user.ID, Location: testLoc, HBeli: 20000, HJual: 35000, TotalNetto: 140000, PaymentMethod: "Tunai", AmountPaid: 140000, Status: "Lunas"},
		{Invoice: "INV-MV-F3-" + suffix, ProductID: pFast.ID, Qty: 3, UserID: user.ID, Location: testLoc, HBeli: 20000, HJual: 35000, TotalNetto: 105000, PaymentMethod: "Tunai", AmountPaid: 105000, Status: "Lunas"},
		// pNorm: 4 unit terjual (2 nota) -> monthly velocity = 4 -> NORMAL_MOVING
		{Invoice: "INV-MV-N1-" + suffix, ProductID: pNorm.ID, Qty: 2, UserID: user.ID, Location: testLoc, HBeli: 200000, HJual: 300000, TotalNetto: 600000, PaymentMethod: "Tunai", AmountPaid: 600000, Status: "Lunas"},
		{Invoice: "INV-MV-N2-" + suffix, ProductID: pNorm.ID, Qty: 2, UserID: user.ID, Location: testLoc, HBeli: 200000, HJual: 300000, TotalNetto: 600000, PaymentMethod: "Tunai", AmountPaid: 600000, Status: "Lunas"},
		// pSlow: 1 unit terjual (1 nota) -> monthly velocity = 1 -> SLOW_MOVING (bukan dead stock)
		{Invoice: "INV-MV-S1-" + suffix, ProductID: pSlow.ID, Qty: 1, UserID: user.ID, Location: testLoc, HBeli: 150000, HJual: 220000, TotalNetto: 220000, PaymentMethod: "Tunai", AmountPaid: 220000, Status: "Lunas"},
		// Retur sales (harus di-ignore!)
		{Invoice: "INV-MV-R1-" + suffix, ProductID: pDead.ID, Qty: 20, UserID: user.ID, Location: testLoc, HBeli: 100000, HJual: 150000, TotalNetto: 3000000, PaymentMethod: "Tunai", AmountPaid: 3000000, Status: "Retur", IsReturs: true},
	}
	for i := range salesData {
		salesData[i].CreatedAt = now.AddDate(0, 0, -2)
		if err := database.Create(&salesData[i]).Error; err != nil {
			t.Fatalf("gagal create sales: %v", err)
		}
	}

	t.Cleanup(func() {
		database.Unscoped().Where("location = ?", testLoc).Delete(&domain.Sales{})
		database.Unscoped().Where("location = ?", testLoc).Delete(&domain.ProductStock{})
		database.Unscoped().Where("id IN ?", []uint{pFast.ID, pNorm.ID, pSlow.ID, pDead.ID}).Delete(&domain.Product{})
		database.Unscoped().Delete(&cat)
	})

	svc := service.NewAnalyticsService(database)
	resp, err := svc.GetProductMovementAnalysis(domain.ProductMovementFilter{
		Period:     "last-30-days",
		Location:   testLoc,
		CategoryID: cat.ID,
		Page:       1,
		Limit:      20,
	})
	if err != nil {
		t.Fatalf("GetProductMovementAnalysis error: %v", err)
	}

	if resp.Summary.TotalSKU != 4 {
		t.Fatalf("expected 4 SKU in test category, got %d", resp.Summary.TotalSKU)
	}
	if resp.Summary.FastMoving.SKUCount != 1 {
		t.Fatalf("expected 1 fast moving SKU, got %d", resp.Summary.FastMoving.SKUCount)
	}
	if resp.Summary.NormalMoving.SKUCount != 1 {
		t.Fatalf("expected 1 normal moving SKU, got %d", resp.Summary.NormalMoving.SKUCount)
	}
	if resp.Summary.SlowMoving.SKUCount != 2 {
		t.Fatalf("expected 2 slow moving SKU, got %d", resp.Summary.SlowMoving.SKUCount)
	}
	if resp.Summary.DeadStockCount != 1 {
		t.Fatalf("expected 1 dead stock SKU, got %d", resp.Summary.DeadStockCount)
	}
	// Dead stock value di testLoc: 7 * 100000 = 700000
	if resp.Summary.DeadStockValue != 700000 {
		t.Fatalf("expected dead stock value 700000, got %.0f", resp.Summary.DeadStockValue)
	}

	// Cek filter movement = DEAD_STOCK
	deadResp, err := svc.GetProductMovementAnalysis(domain.ProductMovementFilter{
		Period:     "last-30-days",
		Location:   testLoc,
		CategoryID: cat.ID,
		Movement:   "DEAD_STOCK",
	})
	if err != nil {
		t.Fatalf("GetProductMovementAnalysis DEAD_STOCK error: %v", err)
	}
	if len(deadResp.Items) != 1 || deadResp.Items[0].ProductID != pDead.ID {
		t.Fatalf("expected only pDead in DEAD_STOCK filter, got %+v", deadResp.Items)
	}
	if deadResp.Items[0].CurrentStock != 7 {
		t.Fatalf("expected branch stock 7 for pDead, got %.1f", deadResp.Items[0].CurrentStock)
	}
}
