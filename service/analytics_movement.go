package service

import (
	"backend-cashier/domain"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
)

const (
	MovementNormWindowDays  = 30
	MovementMinEffectiveDay = 7

	FastMinMonthlyQty       = 10.0
	FastMinMonthlyTx        = 5.0
	FastMinSellThroughPct   = 50.0
	NormalMinMonthlyQty     = 3.0
	NormalMinMonthlyTx      = 2.0
	NormalMinSellThroughPct = 20.0
)

type MovementClassificationInput struct {
	QtySold       float64
	TxCount       int64
	CurrentStock  float64
	EffectiveDays int
}

type MovementClassificationOutput struct {
	AvgDailySold         float64
	MonthlyVelocityQty   float64
	MonthlyVelocityTx    float64
	SellThroughPct       float64
	DaysOfInventory      *float64
	MovementClass        string
	MovementLabel        string
	IsDeadStock          bool
	NeedsUrgentRestock   bool
	ClassificationReason string
	Recommendation       string
}

func roundFloat(val float64, precision int) float64 {
	if math.IsNaN(val) || math.IsInf(val, 0) {
		return 0
	}
	pow := math.Pow(10, float64(precision))
	return math.Round(val*pow) / pow
}

func BuildMovementCriteria(periodDays, effectiveDays int) domain.ProductMovementCriteria {
	periodNote := ""
	if periodDays < MovementMinEffectiveDay {
		periodNote = fmt.Sprintf(
			"Periode berjalan baru %d hari, sehingga proyeksi kecepatan 30 hari distabilkan memakai basis minimum %d hari agar penjualan awal bulan tidak memicu klasifikasi Fast Moving semu.",
			periodDays,
			effectiveDays,
		)
	}

	return domain.ProductMovementCriteria{
		PeriodDays:              periodDays,
		EffectiveDays:           effectiveDays,
		NormalizedWindowDays:    MovementNormWindowDays,
		FastMinMonthlyQty:       FastMinMonthlyQty,
		FastMinMonthlyTx:        FastMinMonthlyTx,
		FastMinSellThroughPct:   FastMinSellThroughPct,
		NormalMinMonthlyQty:     NormalMinMonthlyQty,
		NormalMinMonthlyTx:      NormalMinMonthlyTx,
		NormalMinSellThroughPct: NormalMinSellThroughPct,
		PeriodNote:              periodNote,
		Rules: []domain.MovementRuleExplanation{
			{
				Class:           domain.MovementFast,
				Label:           "Fast Moving",
				ShortRule:       "≥ 10 unit / 30 hari ATAU (≥ 5 nota / 30 hari & Rasio Laku ≥ 50%)",
				DetailRule:      "Barang masuk kategori Fast Moving jika rata-rata kecepatan terjualnya minimal 10 unit per 30 hari, ATAU dibeli minimal 5 transaksi per 30 hari dengan rasio laku (terjual ÷ [terjual + sisa stok]) minimal 50%.",
				BusinessMeaning: "Produk paling diminati pelanggan, perputaran uang cepat, dan paling berisiko kehilangan omset jika kehabisan stok (stockout).",
				ActionGuide:     "Prioritaskan ketersediaan stok (safety stock) dan segera restock saat estimasi habis (DOI) ≤ 14 hari.",
			},
			{
				Class:           domain.MovementNormal,
				Label:           "Normal Moving",
				ShortRule:       "3 s/d < 10 unit / 30 hari ATAU (≥ 2 nota / 30 hari & Rasio Laku ≥ 20%)",
				DetailRule:      "Barang masuk kategori Normal Moving jika tidak memenuhi syarat Fast Moving, namun terjual 3 hingga di bawah 10 unit per 30 hari, ATAU dibeli minimal 2 transaksi per 30 hari dengan rasio laku minimal 20%.",
				BusinessMeaning: "Produk dengan permintaan stabil dan sehat yang menjadi penopang operasional harian toko.",
				ActionGuide:     "Pertahankan ritme pembelian rutin; restock secukupnya agar stok tidak kosong namun tidak menumpuk.",
			},
			{
				Class:           domain.MovementSlow,
				Label:           "Slow Moving",
				ShortRule:       "< 3 unit / 30 hari (termasuk Dead Stock jika 0 terjual & stok > 0)",
				DetailRule:      "Barang masuk kategori Slow Moving jika kecepatan terjualnya di bawah 3 unit per 30 hari dan tidak memenuhi syarat Normal Moving. Jika terjual 0 unit padahal stok masih > 0, sistem menandainya khusus sebagai Dead Stock (Stok Mengendap).",
				BusinessMeaning: "Perputaran lambat, menahan modal kerja dan ruang rak/gudang dalam waktu lama.",
				ActionGuide:     "Tahan pembelian baru; evaluasi diskon cuci gudang, paket bundling dengan barang Fast Moving, atau pindahkan ke display depan.",
			},
		},
	}
}

// ClassifyProductMovement menghitung metrik perputaran & menentukan kelas Fast / Normal / Slow Moving secara deterministik.
func ClassifyProductMovement(in MovementClassificationInput) MovementClassificationOutput {
	effectiveDays := in.EffectiveDays
	if effectiveDays < 1 {
		effectiveDays = MovementMinEffectiveDay
	}

	qtySold := in.QtySold
	if qtySold < 0 {
		qtySold = 0
	}
	txCount := in.TxCount
	if txCount < 0 {
		txCount = 0
	}
	stock := in.CurrentStock
	nonNegStock := stock
	if nonNegStock < 0 {
		nonNegStock = 0
	}

	avgDailySold := qtySold / float64(effectiveDays)
	monthlyQty := avgDailySold * float64(MovementNormWindowDays)
	monthlyTx := (float64(txCount) / float64(effectiveDays)) * float64(MovementNormWindowDays)

	sellThroughPct := 0.0
	if qtySold+nonNegStock > 0 {
		sellThroughPct = (qtySold / (qtySold + nonNegStock)) * 100.0
	}

	var doiPtr *float64
	if avgDailySold > 0 {
		doi := roundFloat(nonNegStock/avgDailySold, 1)
		doiPtr = &doi
	}

	out := MovementClassificationOutput{
		AvgDailySold:       roundFloat(avgDailySold, 2),
		MonthlyVelocityQty: roundFloat(monthlyQty, 1),
		MonthlyVelocityTx:  roundFloat(monthlyTx, 1),
		SellThroughPct:     roundFloat(sellThroughPct, 1),
		DaysOfInventory:    doiPtr,
	}

	// 1. FAST MOVING
	fastByQty := monthlyQty >= FastMinMonthlyQty
	fastByFreq := monthlyTx >= FastMinMonthlyTx && sellThroughPct >= FastMinSellThroughPct
	if fastByQty || fastByFreq {
		out.MovementClass = domain.MovementFast
		out.MovementLabel = "Fast Moving"
		if fastByQty && fastByFreq {
			out.ClassificationReason = fmt.Sprintf(
				"Kecepatan jual tinggi (%.1f unit/30 hr ≥ 10) & frekuensi rutin (%.1f nota/30 hr, rasio laku %.0f%%)",
				out.MonthlyVelocityQty, out.MonthlyVelocityTx, out.SellThroughPct,
			)
		} else if fastByQty {
			out.ClassificationReason = fmt.Sprintf(
				"Kecepatan jual mencapai %.1f unit/30 hari (memenuhi syarat ≥ %.0f unit/30 hari)",
				out.MonthlyVelocityQty, FastMinMonthlyQty,
			)
		} else {
			out.ClassificationReason = fmt.Sprintf(
				"Frekuensi beli tinggi (%.1f nota/30 hari ≥ %.0f) dengan rasio laku %.0f%% (≥ %.0f%%)",
				out.MonthlyVelocityTx, FastMinMonthlyTx, out.SellThroughPct, FastMinSellThroughPct,
			)
		}

		out.NeedsUrgentRestock = stock <= 2 || (doiPtr != nil && *doiPtr <= 14)
		switch {
		case stock <= 0:
			out.Recommendation = "Stok HABIS! Segera restock prioritas agar tidak kehilangan omset"
		case doiPtr != nil && *doiPtr <= 14:
			out.Recommendation = fmt.Sprintf("Segera restock — estimasi stok habis dalam ±%.0f hari", math.Ceil(*doiPtr))
		case stock <= 2:
			out.Recommendation = fmt.Sprintf("Stok menipis (sisa %.0f) — siapkan pembelian ulang segera", stock)
		default:
			out.Recommendation = "Pertahankan stok pengaman & pantau tren permintaan"
		}
		return out
	}

	// 2. NORMAL MOVING
	normalByQty := monthlyQty >= NormalMinMonthlyQty
	normalByFreq := monthlyTx >= NormalMinMonthlyTx && sellThroughPct >= NormalMinSellThroughPct
	if normalByQty || normalByFreq {
		out.MovementClass = domain.MovementNormal
		out.MovementLabel = "Normal Moving"
		if normalByQty {
			out.ClassificationReason = fmt.Sprintf(
				"Kecepatan jual stabil %.1f unit/30 hari (rentang normal 3 s/d < 10 unit/30 hari)",
				out.MonthlyVelocityQty,
			)
		} else {
			out.ClassificationReason = fmt.Sprintf(
				"Frekuensi terjual %.1f nota/30 hari (≥ %.0f) dengan rasio laku %.0f%% (≥ %.0f%%)",
				out.MonthlyVelocityTx, NormalMinMonthlyTx, out.SellThroughPct, NormalMinSellThroughPct,
			)
		}

		switch {
		case stock <= 0:
			out.Recommendation = "Stok kosong — jadwalkan restock rutin agar permintaan stabil terjaga"
		case doiPtr != nil && *doiPtr <= 14:
			out.Recommendation = fmt.Sprintf("Stok tersisa ±%.0f hari — masukkan ke daftar belanja rutin", math.Ceil(*doiPtr))
		case doiPtr != nil && *doiPtr >= 120:
			out.Recommendation = fmt.Sprintf("Stok masih cukup panjang (±%.0f hari) — tunda restock dulu", math.Round(*doiPtr))
		default:
			out.Recommendation = "Permintaan stabil — pertahankan jadwal restock berkala"
		}
		return out
	}

	// 3. SLOW MOVING (+ Dead Stock flag)
	out.MovementClass = domain.MovementSlow
	out.MovementLabel = "Slow Moving"
	out.IsDeadStock = qtySold <= 0 && stock > 0

	switch {
	case out.IsDeadStock:
		out.ClassificationReason = fmt.Sprintf(
			"0 terjual pada periode ini dengan sisa stok %.0f unit (Dead Stock / Stok Mengendap)",
			stock,
		)
		out.Recommendation = "Tahan pembelian baru; pertimbangkan promo diskon atau bundling untuk mencairkan modal"
	case qtySold <= 0 && stock <= 0:
		out.ClassificationReason = "Belum ada transaksi penjualan dan saldo stok saat ini 0"
		out.Recommendation = "Evaluasi relevansi produk — restock hanya jika masih ada permintaan"
	default:
		out.ClassificationReason = fmt.Sprintf(
			"Kecepatan jual lambat (%.1f unit/30 hari < %.0f unit, rasio laku %.0f%%)",
			out.MonthlyVelocityQty, NormalMinMonthlyQty, out.SellThroughPct,
		)
		if stock > 0 {
			out.Recommendation = "Tahan restock; dorong perputaran lewat display strategis atau promo paket"
		} else {
			out.Recommendation = "Permintaan sangat rendah — pesan ulang hanya saat ada pesanan pelanggan"
		}
	}

	return out
}

func resolveMovementPeriod(period string, now time.Time) (normPeriod, label string, startTime, endTime time.Time, periodDays, effectiveDays int) {
	loc := now.Location()
	todayEnd := time.Date(now.Year(), now.Month(), now.Day(), 23, 59, 59, 0, loc)

	switch strings.TrimSpace(strings.ToLower(period)) {
	case "last-month":
		firstOfThisMonth := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, loc)
		lastOfLastMonth := firstOfThisMonth.AddDate(0, 0, -1)
		startTime = time.Date(lastOfLastMonth.Year(), lastOfLastMonth.Month(), 1, 0, 0, 0, 0, loc)
		endTime = time.Date(lastOfLastMonth.Year(), lastOfLastMonth.Month(), lastOfLastMonth.Day(), 23, 59, 59, 0, loc)
		normPeriod = "last-month"
		label = "Bulan Lalu"
	case "last-30-days":
		startDay := now.AddDate(0, 0, -29)
		startTime = time.Date(startDay.Year(), startDay.Month(), startDay.Day(), 0, 0, 0, 0, loc)
		endTime = todayEnd
		normPeriod = "last-30-days"
		label = "30 Hari Terakhir"
	case "last-90-days":
		startDay := now.AddDate(0, 0, -89)
		startTime = time.Date(startDay.Year(), startDay.Month(), startDay.Day(), 0, 0, 0, 0, loc)
		endTime = todayEnd
		normPeriod = "last-90-days"
		label = "90 Hari Terakhir"
	case "this-year":
		startTime = time.Date(now.Year(), 1, 1, 0, 0, 0, 0, loc)
		endTime = todayEnd
		normPeriod = "this-year"
		label = "Tahun Ini"
	case "this-month":
		fallthrough
	default:
		startTime = time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, loc)
		endTime = todayEnd
		normPeriod = "this-month"
		label = "Bulan Ini"
	}

	// Hitung jumlah hari inklusif (berbasis tanggal kalender, bukan durasi jam)
	startMidnight := time.Date(startTime.Year(), startTime.Month(), startTime.Day(), 0, 0, 0, 0, loc)
	endMidnight := time.Date(endTime.Year(), endTime.Month(), endTime.Day(), 0, 0, 0, 0, loc)
	periodDays = int(endMidnight.Sub(startMidnight).Hours()/24) + 1
	if periodDays < 1 {
		periodDays = 1
	}

	effectiveDays = periodDays
	if effectiveDays < MovementMinEffectiveDay {
		effectiveDays = MovementMinEffectiveDay
	}

	return normPeriod, label, startTime, endTime, periodDays, effectiveDays
}

// GetProductMovementAnalysis menganalisa seluruh produk aktif menjadi Fast Moving, Normal Moving, dan Slow Moving (+ Dead Stock).
func (s *AnalyticsService) GetProductMovementAnalysis(filter domain.ProductMovementFilter) (*domain.ProductMovementResponse, error) {
	now := time.Now()
	normPeriod, periodLabel, startTime, endTime, periodDays, effectiveDays := resolveMovementPeriod(filter.Period, now)
	startDate := startTime.Format("2006-01-02")
	endDate := endTime.Format("2006-01-02")
	startFull := startDate + " 00:00:00"
	endFull := endDate + " 23:59:59"

	location := strings.TrimSpace(filter.Location)
	isFilteredLocation := location != "" && !strings.EqualFold(location, "Semua Toko") && !strings.EqualFold(location, "All")
	displayLocation := "Semua Toko"
	stockScope := "Stok Global (Semua Lokasi)"
	if isFilteredLocation {
		displayLocation = location
		stockScope = fmt.Sprintf("Stok Cabang (%s)", location)
	}

	// 1. Ambil seluruh produk aktif beserta kategori, brand, dan stok (global atau per lokasi)
	type productRow struct {
		ID           uint
		Kode         string
		Nama         string
		Satuan       string
		CategoryID   uint
		CategoryName string
		BrandName    string
		HBeli        float64
		HPokok       float64
		HJual        float64
		CurrentStock float64
	}

	var productRows []productRow
	prodQ := s.DB.Table("products").
		Where("products.deleted_at IS NULL")

	if isFilteredLocation {
		prodQ = prodQ.
			Select(`
				products.id,
				products.kode,
				products.nama,
				COALESCE(products.satuan, '') AS satuan,
				COALESCE(products.category_id, 0) AS category_id,
				COALESCE(categories.name, 'Tanpa Kategori') AS category_name,
				COALESCE(brands.name, '') AS brand_name,
				COALESCE(products.h_beli, 0) AS h_beli,
				COALESCE(products.h_pokok, 0) AS h_pokok,
				COALESCE(products.h_jual, 0) AS h_jual,
				COALESCE(ps.saldo, 0) AS current_stock
			`).
			Joins("LEFT JOIN categories ON categories.id = products.category_id").
			Joins("LEFT JOIN brands ON brands.id = products.brand_id").
			Joins("LEFT JOIN product_stocks ps ON ps.product_id = products.id AND ps.location = ? AND ps.deleted_at IS NULL", location)
	} else {
		prodQ = prodQ.
			Select(`
				products.id,
				products.kode,
				products.nama,
				COALESCE(products.satuan, '') AS satuan,
				COALESCE(products.category_id, 0) AS category_id,
				COALESCE(categories.name, 'Tanpa Kategori') AS category_name,
				COALESCE(brands.name, '') AS brand_name,
				COALESCE(products.h_beli, 0) AS h_beli,
				COALESCE(products.h_pokok, 0) AS h_pokok,
				COALESCE(products.h_jual, 0) AS h_jual,
				COALESCE(products.saldo, 0) AS current_stock
			`).
			Joins("LEFT JOIN categories ON categories.id = products.category_id").
			Joins("LEFT JOIN brands ON brands.id = products.brand_id")
	}

	if err := prodQ.Scan(&productRows).Error; err != nil {
		return nil, fmt.Errorf("gagal mengambil data produk: %w", err)
	}

	// 2. Agregasi penjualan periode ini per product_id (exclude retur & soft-delete)
	type periodSalesRow struct {
		ProductID uint
		QtySold   float64
		TxCount   int64
		Omset     float64
	}
	var salesRows []periodSalesRow
	salesQ := s.DB.Table("sales").
		Select(`
			sales.product_id,
			COALESCE(SUM(GREATEST(sales.qty - COALESCE(sales.returned_qty, 0), 0)), 0) AS qty_sold,
			COUNT(DISTINCT sales.invoice) AS tx_count,
			COALESCE(SUM(sales.total_netto), 0) AS omset
		`).
		Where("sales.deleted_at IS NULL AND sales.is_returs = ? AND sales.created_at BETWEEN ? AND ?", false, startFull, endFull)
	if isFilteredLocation {
		salesQ = salesQ.Where("sales.location = ?", location)
	}
	if err := salesQ.Group("sales.product_id").Scan(&salesRows).Error; err != nil {
		return nil, fmt.Errorf("gagal mengambil agregasi penjualan periode: %w", err)
	}

	salesMap := make(map[uint]periodSalesRow, len(salesRows))
	for _, r := range salesRows {
		salesMap[r.ProductID] = r
	}

	// 3. Ambil tanggal terakhir terjual sepanjang waktu per product_id (sesuai lokasi jika dipilih)
	type lastSoldRow struct {
		ProductID  uint
		LastSoldAt *time.Time
	}
	var lastSoldRows []lastSoldRow
	lastQ := s.DB.Table("sales").
		Select("sales.product_id, MAX(sales.created_at) AS last_sold_at").
		Where("sales.deleted_at IS NULL AND sales.is_returs = ?", false)
	if isFilteredLocation {
		lastQ = lastQ.Where("sales.location = ?", location)
	}
	if err := lastQ.Group("sales.product_id").Scan(&lastSoldRows).Error; err != nil {
		return nil, fmt.Errorf("gagal mengambil histori terakhir terjual: %w", err)
	}

	lastSoldMap := make(map[uint]*time.Time, len(lastSoldRows))
	for i := range lastSoldRows {
		if lastSoldRows[i].LastSoldAt != nil {
			t := *lastSoldRows[i].LastSoldAt
			lastSoldMap[lastSoldRows[i].ProductID] = &t
		}
	}

	// 4. Rakit item, kumpulkan opsi kategori, dan hitung ringkasan
	categoryCounts := make(map[uint]domain.ProductMovementCategoryOption)
	allItems := make([]domain.ProductMovementItem, 0, len(productRows))

	for _, p := range productRows {
		if p.CategoryID > 0 {
			opt := categoryCounts[p.CategoryID]
			opt.ID = p.CategoryID
			opt.Name = p.CategoryName
			opt.Count++
			categoryCounts[p.CategoryID] = opt
		}

		if filter.CategoryID > 0 && p.CategoryID != filter.CategoryID {
			continue
		}

		sr := salesMap[p.ID]
		if filter.OnlyInStock && p.CurrentStock <= 0 && sr.QtySold <= 0 {
			continue
		}

		costPrice := p.HBeli
		if costPrice <= 0 {
			costPrice = p.HPokok
		}
		stockValue := 0.0
		if p.CurrentStock > 0 && costPrice > 0 {
			stockValue = p.CurrentStock * costPrice
		}

		cls := ClassifyProductMovement(MovementClassificationInput{
			QtySold:       sr.QtySold,
			TxCount:       sr.TxCount,
			CurrentStock:  p.CurrentStock,
			EffectiveDays: effectiveDays,
		})

		lastSoldAt := lastSoldMap[p.ID]
		var daysSinceLastSold *int
		if lastSoldAt != nil {
			diff := int(now.Sub(*lastSoldAt).Hours() / 24)
			if diff < 0 {
				diff = 0
			}
			daysSinceLastSold = &diff
		}

		allItems = append(allItems, domain.ProductMovementItem{
			ProductID:            p.ID,
			ProductCode:          p.Kode,
			ProductName:          p.Nama,
			Unit:                 p.Satuan,
			CategoryID:           p.CategoryID,
			CategoryName:         p.CategoryName,
			BrandName:            p.BrandName,
			QtySold:              roundFloat(sr.QtySold, 2),
			TxCount:              sr.TxCount,
			Omset:                roundFloat(sr.Omset, 0),
			HBeli:                costPrice,
			HJual:                p.HJual,
			CurrentStock:         roundFloat(p.CurrentStock, 2),
			StockValue:           roundFloat(stockValue, 0),
			AvgDailySold:         cls.AvgDailySold,
			MonthlyVelocityQty:   cls.MonthlyVelocityQty,
			MonthlyVelocityTx:    cls.MonthlyVelocityTx,
			SellThroughPct:       cls.SellThroughPct,
			DaysOfInventory:      cls.DaysOfInventory,
			LastSoldAt:           lastSoldAt,
			DaysSinceLastSold:    daysSinceLastSold,
			MovementClass:        cls.MovementClass,
			MovementLabel:        cls.MovementLabel,
			IsDeadStock:          cls.IsDeadStock,
			NeedsUrgentRestock:   cls.NeedsUrgentRestock,
			ClassificationReason: cls.ClassificationReason,
			Recommendation:       cls.Recommendation,
		})
	}

	// Hitung summary sebelum filter movement/search agar kartu KPI tetap menunjukkan total utuh
	summary := domain.ProductMovementSummary{
		TotalSKU: len(allItems),
	}
	for _, it := range allItems {
		summary.TotalOmset += it.Omset
		summary.TotalStockValue += it.StockValue

		nonNegStock := it.CurrentStock
		if nonNegStock < 0 {
			nonNegStock = 0
		}

		switch it.MovementClass {
		case domain.MovementFast:
			summary.FastMoving.SKUCount++
			summary.FastMoving.TotalQtySold += it.QtySold
			summary.FastMoving.TotalOmset += it.Omset
			summary.FastMoving.TotalStockQty += nonNegStock
			summary.FastMoving.TotalStockValue += it.StockValue
			if it.NeedsUrgentRestock {
				summary.FastMoving.LowStockAlert++
				summary.FastRestockUrgent++
			}
		case domain.MovementNormal:
			summary.NormalMoving.SKUCount++
			summary.NormalMoving.TotalQtySold += it.QtySold
			summary.NormalMoving.TotalOmset += it.Omset
			summary.NormalMoving.TotalStockQty += nonNegStock
			summary.NormalMoving.TotalStockValue += it.StockValue
			if it.CurrentStock <= 2 {
				summary.NormalMoving.LowStockAlert++
			}
		default:
			summary.SlowMoving.SKUCount++
			summary.SlowMoving.TotalQtySold += it.QtySold
			summary.SlowMoving.TotalOmset += it.Omset
			summary.SlowMoving.TotalStockQty += nonNegStock
			summary.SlowMoving.TotalStockValue += it.StockValue
			if it.IsDeadStock {
				summary.DeadStockCount++
				summary.DeadStockValue += it.StockValue
			}
		}
	}

	if summary.TotalSKU > 0 {
		totalF := float64(summary.TotalSKU)
		summary.FastMoving.SharePct = roundFloat(float64(summary.FastMoving.SKUCount)/totalF*100, 1)
		summary.NormalMoving.SharePct = roundFloat(float64(summary.NormalMoving.SKUCount)/totalF*100, 1)
		summary.SlowMoving.SharePct = roundFloat(float64(summary.SlowMoving.SKUCount)/totalF*100, 1)
		summary.DeadStockSharePct = roundFloat(float64(summary.DeadStockCount)/totalF*100, 1)
	}
	if summary.TotalOmset > 0 {
		summary.FastMoving.OmsetSharePct = roundFloat(summary.FastMoving.TotalOmset/summary.TotalOmset*100, 1)
		summary.NormalMoving.OmsetSharePct = roundFloat(summary.NormalMoving.TotalOmset/summary.TotalOmset*100, 1)
		summary.SlowMoving.OmsetSharePct = roundFloat(summary.SlowMoving.TotalOmset/summary.TotalOmset*100, 1)
	}

	// 5. Terapkan filter movement & search
	movementFilter := strings.ToUpper(strings.TrimSpace(filter.Movement))
	searchLower := strings.ToLower(strings.TrimSpace(filter.Search))

	filtered := make([]domain.ProductMovementItem, 0, len(allItems))
	for _, it := range allItems {
		switch movementFilter {
		case domain.MovementFast, "FAST":
			if it.MovementClass != domain.MovementFast {
				continue
			}
		case domain.MovementNormal, "NORMAL":
			if it.MovementClass != domain.MovementNormal {
				continue
			}
		case domain.MovementSlow, "SLOW":
			if it.MovementClass != domain.MovementSlow {
				continue
			}
		case "DEAD_STOCK", "DEAD":
			if !it.IsDeadStock {
				continue
			}
		case "URGENT_RESTOCK":
			if !it.NeedsUrgentRestock {
				continue
			}
		}

		if searchLower != "" {
			if !strings.Contains(strings.ToLower(it.ProductName), searchLower) &&
				!strings.Contains(strings.ToLower(it.ProductCode), searchLower) &&
				!strings.Contains(strings.ToLower(it.CategoryName), searchLower) &&
				!strings.Contains(strings.ToLower(it.BrandName), searchLower) {
				continue
			}
		}

		filtered = append(filtered, it)
	}

	// 6. Sorting
	sortBy := strings.ToLower(strings.TrimSpace(filter.Sort))
	if sortBy == "" {
		if movementFilter == "DEAD_STOCK" || movementFilter == domain.MovementSlow {
			sortBy = "stock_value_desc"
		} else {
			sortBy = "qty_desc"
		}
	}

	sort.Slice(filtered, func(i, j int) bool {
		a, b := filtered[i], filtered[j]
		switch sortBy {
		case "omset_desc":
			if a.Omset != b.Omset {
				return a.Omset > b.Omset
			}
			return a.QtySold > b.QtySold
		case "stock_value_desc":
			if a.StockValue != b.StockValue {
				return a.StockValue > b.StockValue
			}
			return a.CurrentStock > b.CurrentStock
		case "idle_desc":
			// Belum pernah terjual dianggap paling lama mengendap
			aIdle := 999999
			if a.DaysSinceLastSold != nil {
				aIdle = *a.DaysSinceLastSold
			}
			bIdle := 999999
			if b.DaysSinceLastSold != nil {
				bIdle = *b.DaysSinceLastSold
			}
			if aIdle != bIdle {
				return aIdle > bIdle
			}
			return a.StockValue > b.StockValue
		case "doi_asc":
			aDOI := 999999.0
			if a.DaysOfInventory != nil {
				aDOI = *a.DaysOfInventory
			}
			bDOI := 999999.0
			if b.DaysOfInventory != nil {
				bDOI = *b.DaysOfInventory
			}
			if aDOI != bDOI {
				return aDOI < bDOI
			}
			return a.QtySold > b.QtySold
		case "sell_through_desc":
			if a.SellThroughPct != b.SellThroughPct {
				return a.SellThroughPct > b.SellThroughPct
			}
			return a.QtySold > b.QtySold
		case "name_asc":
			return strings.ToLower(a.ProductName) < strings.ToLower(b.ProductName)
		case "qty_desc":
			fallthrough
		default:
			if a.QtySold != b.QtySold {
				return a.QtySold > b.QtySold
			}
			if a.Omset != b.Omset {
				return a.Omset > b.Omset
			}
			return a.StockValue > b.StockValue
		}
	})

	// 7. Pagination
	limit := filter.Limit
	if limit <= 0 {
		limit = 20
	}
	if limit > 200 {
		limit = 200
	}
	page := filter.Page
	if page < 1 {
		page = 1
	}

	totalItems := len(filtered)
	totalPages := int(math.Ceil(float64(totalItems) / float64(limit)))
	if totalPages < 1 {
		totalPages = 1
	}
	if page > totalPages {
		page = totalPages
	}

	startIdx := (page - 1) * limit
	endIdx := startIdx + limit
	if startIdx > totalItems {
		startIdx = totalItems
	}
	if endIdx > totalItems {
		endIdx = totalItems
	}
	pageItems := filtered[startIdx:endIdx]

	// 8. Urutkan opsi kategori
	categories := make([]domain.ProductMovementCategoryOption, 0, len(categoryCounts))
	for _, opt := range categoryCounts {
		categories = append(categories, opt)
	}
	sort.Slice(categories, func(i, j int) bool {
		return strings.ToLower(categories[i].Name) < strings.ToLower(categories[j].Name)
	})

	return &domain.ProductMovementResponse{
		Period:      normPeriod,
		PeriodLabel: periodLabel,
		StartDate:   startDate,
		EndDate:     endDate,
		Location:    displayLocation,
		StockScope:  stockScope,
		Criteria:    BuildMovementCriteria(periodDays, effectiveDays),
		Summary:     summary,
		Categories:  categories,
		Items:       pageItems,
		Pagination: domain.ProductMovementPagination{
			Page:       page,
			Limit:      limit,
			TotalItems: totalItems,
			TotalPages: totalPages,
		},
	}, nil
}
