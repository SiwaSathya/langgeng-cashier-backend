package service

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"backend-cashier/domain"

	"github.com/xuri/excelize/v2"
	"gorm.io/gorm"
)

type ProductService struct {
	DB *gorm.DB
}

func NewProductService(db *gorm.DB) *ProductService {
	return &ProductService{DB: db}
}

// ResolveOfficialFilterLocation memetakan input filter lokasi (termasuk alias singkat seperti "sudirman")
// ke salah satu dari 5 lokasi resmi. Mengembalikan "" untuk filter semua lokasi, dan error untuk lokasi tidak resmi (termasuk "Pusat").
func ResolveOfficialFilterLocation(raw string) (string, error) {
	rawLoc := strings.TrimSpace(raw)
	if rawLoc == "" {
		return "", nil
	}
	lower := strings.ToLower(rawLoc)
	switch lower {
	case "all", "semua", "semua toko", "semua lokasi":
		return "", nil
	case "utama", "toko utama":
		return "Toko Utama", nil
	case "sudirman", "toko sudirman":
		return "Toko Sudirman", nil
	case "paye", "toko paye":
		return "Toko Paye", nil
	case "karangsokong", "gudang karangsokong", "gdg karangsokong":
		return "Gudang Karangsokong", nil
	case "btn", "gudang btn", "gdg btn":
		return "Gudang BTN", nil
	default:
		for _, official := range OfficialStockLocations {
			if strings.EqualFold(rawLoc, official) {
				return official, nil
			}
		}
		return "", errors.New("lokasi tidak valid; gunakan salah satu dari 5 lokasi resmi: Toko Utama, Toko Sudirman, Toko Paye, Gudang Karangsokong, Gudang BTN")
	}
}

// GET ALL: Ambil semua data produk dengan pagination, search, dan filter opsional per lokasi resmi (hanya stok > 0)
func (s *ProductService) GetAll(search string, page int, limit int, location ...string) ([]domain.Product, int64, error) {
	var products []domain.Product
	var total int64

	var filterLocation string
	if len(location) > 0 {
		resolved, err := ResolveOfficialFilterLocation(location[0])
		if err != nil {
			return nil, 0, err
		}
		filterLocation = resolved
	}

	db := s.DB.Model(&domain.Product{}).
		Preload("Category").
		Preload("Brand").
		Preload("Supplier").
		Preload("Stocks", "location IN ?", OfficialStockLocations).
		Preload("Images").
		Order("products.id desc")

	if search != "" {
		db = db.Where("(products.nama ILIKE ? OR products.kode ILIKE ?)", "%"+search+"%", "%"+search+"%")
	}

	// Jika filter lokasi dipilih, hanya tampilkan produk yang memiliki quantity > 0 di lokasi tersebut (0, minus, atau tanpa record tidak muncul)
	if filterLocation != "" {
		db = db.Where(
			"EXISTS (SELECT 1 FROM product_stocks ps WHERE ps.product_id = products.id AND ps.deleted_at IS NULL AND LOWER(TRIM(ps.location)) = LOWER(?) AND ps.saldo > 0)",
			filterLocation,
		)
	}

	if err := db.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	offset := (page - 1) * limit
	err := db.Offset(offset).Limit(limit).Find(&products).Error

	return products, total, err
}

// CREATE: Tambah produk baru
func (s *ProductService) Create(p domain.Product) error {
	if strings.TrimSpace(p.Kode) == "" {
		return errors.New("kode produk wajib diisi")
	}
	if strings.TrimSpace(p.Nama) == "" {
		return errors.New("nama produk wajib diisi")
	}
	if p.CategoryID == 0 {
		return errors.New("kategori produk wajib dipilih (category_id tidak boleh kosong)")
	}

	var catCount int64
	if err := s.DB.Model(&domain.Category{}).Where("id = ?", p.CategoryID).Count(&catCount).Error; err != nil || catCount == 0 {
		return fmt.Errorf("kategori dengan ID %d tidak ditemukan di database", p.CategoryID)
	}

	if p.BrandID > 0 {
		var brandCount int64
		if err := s.DB.Model(&domain.Brand{}).Where("id = ?", p.BrandID).Count(&brandCount).Error; err != nil || brandCount == 0 {
			return fmt.Errorf("brand dengan ID %d tidak ditemukan di database", p.BrandID)
		}
	}

	if p.SupplierID != "" {
		var suppCount int64
		if err := s.DB.Model(&domain.Supplier{}).Where("id = ?", p.SupplierID).Count(&suppCount).Error; err != nil || suppCount == 0 {
			return fmt.Errorf("supplier dengan ID '%s' tidak ditemukan di database", p.SupplierID)
		}
	}

	var count int64
	s.DB.Model(&domain.Product{}).Where("kode = ?", p.Kode).Count(&count)
	if count > 0 {
		return errors.New("kode produk sudah digunakan")
	}

	return s.DB.Create(&p).Error
}

// UPDATE: Edit data produk
func (s *ProductService) Update(id string, p domain.ProductRequestUpdate) error {
	var product domain.Product

	if err := s.DB.First(&product, id).Error; err != nil {
		return errors.New("produk tidak ditemukan")
	}

	if p.CategoryID > 0 {
		var catCount int64
		if err := s.DB.Model(&domain.Category{}).Where("id = ?", p.CategoryID).Count(&catCount).Error; err != nil || catCount == 0 {
			return fmt.Errorf("kategori dengan ID %d tidak ditemukan di database", p.CategoryID)
		}
	}

	if p.BrandID > 0 {
		var brandCount int64
		if err := s.DB.Model(&domain.Brand{}).Where("id = ?", p.BrandID).Count(&brandCount).Error; err != nil || brandCount == 0 {
			return fmt.Errorf("brand dengan ID %d tidak ditemukan di database", p.BrandID)
		}
	}

	if p.SupplierID != "" {
		var suppCount int64
		if err := s.DB.Model(&domain.Supplier{}).Where("id = ?", p.SupplierID).Count(&suppCount).Error; err != nil || suppCount == 0 {
			return fmt.Errorf("supplier dengan ID '%s' tidak ditemukan di database", p.SupplierID)
		}
	}

	if err := s.DB.Model(&product).Updates(p).Error; err != nil {
		return err
	}

	if globalSSE != nil {
		globalSSE.Broadcast("products:stock", "product_updated", map[string]interface{}{
			"product_id": product.ID,
			"nama":       product.Nama,
			"kode":       product.Kode,
			"saldo":      product.Saldo,
			"hjual":      product.HJual,
		})
	}

	return nil
}

// DELETE: Hapus produk berdasarkan ID
func (s *ProductService) Delete(id string) error {
	var product domain.Product

	if err := s.DB.First(&product, id).Error; err != nil {
		return errors.New("produk tidak ditemukan")
	}

	return s.DB.Delete(&product).Error
}

// GET BY ID: Ambil satu produk untuk diedit
func (s *ProductService) GetByID(id string) (domain.Product, error) {
	var product domain.Product
	err := s.DB.Preload("Category").Preload("Brand").Preload("Supplier").Preload("Stocks", "location IN ?", OfficialStockLocations).Preload("Images").First(&product, id).Error
	return product, err
}

// -------------------------------------------------------------
// HISTORICAL STOCK VALUATION REPORT (REQUEST KEMBAR & AKUNTANSI)
// -------------------------------------------------------------

func (s *ProductService) GetHistoricalStockReport(cutoffDateStr, location, search string) (*domain.HistoricalStockReport, error) {
	var cutoffTime time.Time
	var err error

	if cutoffDateStr != "" {
		cutoffTime, err = time.Parse("2006-01-02", cutoffDateStr)
		if err != nil {
			cutoffTime, _ = time.Parse(time.RFC3339, cutoffDateStr)
		}
	}
	if cutoffTime.IsZero() {
		cutoffTime = time.Now()
	}

	// Batas akhir hari tanggal cutoff
	cutoffEndOfDay := time.Date(cutoffTime.Year(), cutoffTime.Month(), cutoffTime.Day(), 23, 59, 59, 999999999, cutoffTime.Location())
	formattedCutoff := cutoffTime.Format("2006-01-02")

	filterLocation, locErr := ResolveOfficialFilterLocation(location)
	if locErr != nil {
		return nil, locErr
	}
	if filterLocation != "" {
		location = filterLocation
	}

	// 1. Ambil seluruh master produk
	var products []domain.Product
	pQuery := s.DB.Model(&domain.Product{}).Preload("Category").Order("nama asc")
	if search != "" {
		pQuery = pQuery.Where("(nama ILIKE ? OR kode ILIKE ?)", "%"+search+"%", "%"+search+"%")
	}
	if err := pQuery.Find(&products).Error; err != nil {
		return nil, err
	}

	// 1b. Jika lokasi spesifik dipilih, baca stok terkini per produk dari tabel product_stocks di lokasi tersebut
	locStockMap := make(map[uint]float64)
	if filterLocation != "" {
		type locStockRow struct {
			ProductID uint
			Saldo     float64
		}
		var locRows []locStockRow
		s.DB.Table("product_stocks").
			Select("product_id, COALESCE(SUM(saldo), 0) AS saldo").
			Where("deleted_at IS NULL AND LOWER(TRIM(location)) = LOWER(?)", filterLocation).
			Group("product_id").
			Scan(&locRows)
		for _, row := range locRows {
			locStockMap[row.ProductID] = row.Saldo
		}
	}

	// 2. Query total penjualan (sales) setelah cutoff
	type productQty struct {
		ProductID uint
		TotalQty  float64
	}
	var futureSales []productQty
	sq := s.DB.Table("sales").
		Select("product_id, COALESCE(SUM(qty), 0) as total_qty").
		Where("deleted_at IS NULL AND created_at > ?", cutoffEndOfDay).
		Group("product_id")
	if filterLocation != "" {
		sq = sq.Where("LOWER(TRIM(location)) = LOWER(?)", filterLocation)
	}
	sq.Scan(&futureSales)

	futureSalesMap := make(map[uint]float64)
	for _, item := range futureSales {
		futureSalesMap[item.ProductID] = item.TotalQty
	}

	// 3. Query total pembelian (purchases) setelah cutoff
	var futurePurchases []productQty
	pq := s.DB.Table("purchases").
		Select("product_id, COALESCE(SUM(qty), 0) as total_qty").
		Where("deleted_at IS NULL AND (created_at > ? OR tanggal > ?)", cutoffEndOfDay, cutoffEndOfDay).
		Group("product_id")
	if filterLocation != "" {
		pq = pq.Where("LOWER(TRIM(location)) = LOWER(?)", filterLocation)
	}
	pq.Scan(&futurePurchases)

	futurePurchasesMap := make(map[uint]float64)
	for _, item := range futurePurchases {
		futurePurchasesMap[item.ProductID] = item.TotalQty
	}

	// 4. Query total retur distributor setelah cutoff
	var futureReturs []productQty
	rq := s.DB.Table("returs").
		Select("returs.product_id, COALESCE(SUM(1), 0) as total_qty").
		Where("returs.deleted_at IS NULL AND returs.created_at > ? AND returs.product_id IS NOT NULL", cutoffEndOfDay).
		Group("returs.product_id")
	if filterLocation != "" {
		rq = rq.Joins("JOIN sales ON sales.id = returs.sales_id AND sales.deleted_at IS NULL").
			Where("LOWER(TRIM(sales.location)) = LOWER(?)", filterLocation)
	}
	rq.Scan(&futureReturs)

	futureRetursMap := make(map[uint]float64)
	for _, item := range futureReturs {
		futureRetursMap[item.ProductID] = item.TotalQty
	}

	// 5. Susun hasil valuasi stok per produk
	var items []domain.HistoricalStockItem
	var grandTotalQty float64
	var grandTotalNominal float64

	for _, p := range products {
		currentSaldo := p.Saldo
		if filterLocation != "" {
			currentSaldo = locStockMap[p.ID]
		}
		salesAfterCutoff := futureSalesMap[p.ID]
		purchasesAfterCutoff := futurePurchasesMap[p.ID]
		retursAfterCutoff := futureRetursMap[p.ID]

		// Stok per tanggal cutoff = Stok Saat Ini + Penjualan Setelah Cutoff - Pembelian Setelah Cutoff + Retur Setelah Cutoff
		qtyAtCutoff := currentSaldo + salesAfterCutoff - purchasesAfterCutoff + retursAfterCutoff
		if filterLocation != "" && qtyAtCutoff <= 0 {
			// Saat filter lokasi aktif, hanya tampilkan produk dengan stok > 0 di lokasi tersebut
			continue
		}
		if qtyAtCutoff < 0 {
			qtyAtCutoff = 0
		}

		nominalAtCutoff := qtyAtCutoff * p.HBeli

		catName := "-"
		if p.Category.Name != "" {
			catName = p.Category.Name
		}

		items = append(items, domain.HistoricalStockItem{
			ProductID:    p.ID,
			Kode:         p.Kode,
			Nama:         p.Nama,
			Satuan:       p.Satuan,
			CategoryName: catName,
			HBeli:        p.HBeli,
			HJual:        p.HJual,
			QtyStok:      qtyAtCutoff,
			NominalStok:  nominalAtCutoff,
		})

		grandTotalQty += qtyAtCutoff
		grandTotalNominal += nominalAtCutoff
	}

	report := &domain.HistoricalStockReport{
		CutoffDate:   formattedCutoff,
		Location:     location,
		TotalItems:   len(items),
		TotalQty:     grandTotalQty,
		TotalNominal: grandTotalNominal,
		Items:        items,
	}

	return report, nil
}

// ExportHistoricalStockExcel menghasilkan file Excel (.xlsx dalam bentuk bytes)
func (s *ProductService) ExportHistoricalStockExcel(cutoffDateStr, location, search string) ([]byte, error) {
	report, err := s.GetHistoricalStockReport(cutoffDateStr, location, search)
	if err != nil {
		return nil, err
	}

	f := excelize.NewFile()
	sheetName := "Valuasi Stok"
	f.SetSheetName("Sheet1", sheetName)

	// Judul Laporan
	f.SetCellValue(sheetName, "A1", "LAPORAN VALUASI & NOMINAL STOK AKHIR")
	f.SetCellValue(sheetName, "A2", fmt.Sprintf("Tanggal Cutoff: %s | Lokasi: %s | Total Nilai Persediaan: Rp %.0f", report.CutoffDate, report.Location, report.TotalNominal))

	// Header Tabel
	headers := []string{"No", "Kode Produk", "Nama Produk", "Kategori", "Satuan", "Harga Beli Satuan", "Harga Jual", "Qty Stok Akhir", "Nominal Stok (Rp)"}
	for i, h := range headers {
		cell, _ := excelize.CoordinatesToCellName(i+1, 4)
		f.SetCellValue(sheetName, cell, h)
	}

	// Baris Data
	for idx, item := range report.Items {
		row := idx + 5
		f.SetCellValue(sheetName, fmt.Sprintf("A%d", row), idx+1)
		f.SetCellValue(sheetName, fmt.Sprintf("B%d", row), item.Kode)
		f.SetCellValue(sheetName, fmt.Sprintf("C%d", row), item.Nama)
		f.SetCellValue(sheetName, fmt.Sprintf("D%d", row), item.CategoryName)
		f.SetCellValue(sheetName, fmt.Sprintf("E%d", row), item.Satuan)
		f.SetCellValue(sheetName, fmt.Sprintf("F%d", row), item.HBeli)
		f.SetCellValue(sheetName, fmt.Sprintf("G%d", row), item.HJual)
		f.SetCellValue(sheetName, fmt.Sprintf("H%d", row), item.QtyStok)
		f.SetCellValue(sheetName, fmt.Sprintf("I%d", row), item.NominalStok)
	}

	// Baris Total
	totalRow := len(report.Items) + 5
	f.SetCellValue(sheetName, fmt.Sprintf("A%d", totalRow), "TOTAL")
	f.SetCellValue(sheetName, fmt.Sprintf("H%d", totalRow), report.TotalQty)
	f.SetCellValue(sheetName, fmt.Sprintf("I%d", totalRow), report.TotalNominal)

	buf, err := f.WriteToBuffer()
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// AddProductImage menambahkan foto baru ke produk (bisa per lokasi)
func (s *ProductService) AddProductImage(productID uint, location string, imageURL string, caption string) (*domain.ProductImage, error) {
	if imageURL == "" {
		return nil, errors.New("URL gambar tidak boleh kosong")
	}
	var count int64
	s.DB.Model(&domain.Product{}).Where("id = ?", productID).Count(&count)
	if count == 0 {
		return nil, errors.New("produk tidak ditemukan")
	}

	normLoc := location
	if strings.TrimSpace(normLoc) != "" {
		normLoc = NormalizeStockLocation(normLoc)
	}

	img := domain.ProductImage{
		ProductID: productID,
		Location:  normLoc,
		ImageURL:  imageURL,
		Caption:   caption,
		Source:    "manual",
	}
	if err := s.DB.Create(&img).Error; err != nil {
		return nil, err
	}
	return &img, nil
}

// DeleteProductImage menghapus foto produk berdasarkan ID
func (s *ProductService) DeleteProductImage(imageID uint) error {
	return s.DB.Delete(&domain.ProductImage{}, imageID).Error
}

// GetProductImages mengambil seluruh foto produk (foto manual + foto bukti Stock Opname), bisa difilter lokasi
func (s *ProductService) GetProductImages(productID uint, location string) ([]domain.ProductImage, error) {
	filterLoc := ""
	if strings.TrimSpace(location) != "" && location != "Semua Lokasi" {
		filterLoc = NormalizeStockLocation(location)
	}

	var manualImages []domain.ProductImage
	query := s.DB.Where("product_id = ?", productID)
	if filterLoc != "" {
		query = query.Where("(location = ? OR location = '' OR location IS NULL)", filterLoc)
	}
	if err := query.Order("id desc").Find(&manualImages).Error; err != nil {
		return nil, err
	}

	results := make([]domain.ProductImage, 0, len(manualImages))
	seenURLs := make(map[string]bool, len(manualImages))
	for i := range manualImages {
		manualImages[i].Source = "manual"
		if strings.TrimSpace(manualImages[i].Location) != "" {
			manualImages[i].Location = NormalizeStockLocation(manualImages[i].Location)
		}
		results = append(results, manualImages[i])
		seenURLs[manualImages[i].ImageURL] = true
	}

	// Gabungkan foto bukti yang diunggah melalui fitur Stock Opname beserta ID SO & waktu dibuatnya
	type opnamePhotoRow struct {
		ItemID        uint
		StockOpnameID uint
		OpnameNo      string
		Location      string
		Status        string
		SOCreatedAt   time.Time
		PhotoURL      string
		Notes         string
		UpdatedAt     time.Time
	}
	var soRows []opnamePhotoRow
	_ = s.DB.Table("stock_opname_items AS soi").
		Select("soi.id AS item_id, soi.stock_opname_id, so.opname_no, so.location, so.status, so.created_at AS so_created_at, soi.photo_url, soi.notes, soi.updated_at").
		Joins("JOIN stock_opnames AS so ON so.id = soi.stock_opname_id").
		Where("soi.product_id = ? AND soi.photo_url IS NOT NULL AND soi.photo_url <> '' AND soi.deleted_at IS NULL AND so.deleted_at IS NULL AND so.status <> ?", productID, "Cancelled").
		Order("so.created_at DESC, soi.updated_at DESC").
		Scan(&soRows).Error

	for _, r := range soRows {
		normLoc := NormalizeStockLocation(r.Location)
		if filterLoc != "" && normLoc != filterLoc {
			continue
		}
		if seenURLs[r.PhotoURL] {
			continue
		}
		seenURLs[r.PhotoURL] = true

		soCreated := r.SOCreatedAt
		caption := fmt.Sprintf("Bukti SO %s (%s)", r.OpnameNo, r.Status)
		if strings.TrimSpace(r.Notes) != "" {
			caption += " — " + strings.TrimSpace(r.Notes)
		}

		img := domain.ProductImage{
			ProductID:       productID,
			Location:        normLoc,
			ImageURL:        r.PhotoURL,
			Caption:         caption,
			Source:          "opname",
			OpnameID:        r.StockOpnameID,
			OpnameNo:        r.OpnameNo,
			OpnameStatus:    r.Status,
			OpnameCreatedAt: &soCreated,
		}
		img.CreatedAt = r.UpdatedAt
		if img.CreatedAt.IsZero() {
			img.CreatedAt = r.SOCreatedAt
		}
		results = append(results, img)
	}

	sort.SliceStable(results, func(i, j int) bool {
		ti := results[i].CreatedAt
		if results[i].OpnameCreatedAt != nil && ti.IsZero() {
			ti = *results[i].OpnameCreatedAt
		}
		tj := results[j].CreatedAt
		if results[j].OpnameCreatedAt != nil && tj.IsZero() {
			tj = *results[j].OpnameCreatedAt
		}
		return ti.After(tj)
	})

	return results, nil
}
