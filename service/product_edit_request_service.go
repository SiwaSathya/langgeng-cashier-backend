package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"backend-cashier/domain"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func normalizeEditRole(role string) string {
	r := strings.ToLower(strings.TrimSpace(role))
	return strings.ReplaceAll(strings.ReplaceAll(r, "-", ""), "_", "")
}

func IsAutoApproveEditRole(role string) bool {
	norm := normalizeEditRole(role)
	return norm == "superadmin" || norm == "admin"
}

// RequiresProductEditReason mengembalikan true untuk role kasir & super-kasir (serta super-subkasir)
// yang diwajibkan mengisi alasan / catatan perubahan saat mengajukan edit master produk.
func RequiresProductEditReason(role string) bool {
	norm := normalizeEditRole(role)
	return norm == "kasir" || norm == "superkasir" || norm == "supersubkasir"
}

// CanEditAllStockLocations mengembalikan true untuk Admin & Super Admin yang berhak mengubah stok di semua 5 toko & gudang.
// Role di bawah admin hanya boleh mengubah Stok Global dan stok di lokasi tokonya sendiri.
func CanEditAllStockLocations(role string) bool {
	return IsAutoApproveEditRole(role)
}

func isOfficialStockLocation(loc string) bool {
	for _, official := range OfficialStockLocations {
		if official == loc {
			return true
		}
	}
	return false
}

func formatRupiahID(v float64) string {
	neg := v < 0
	absVal := math.Round(math.Abs(v))
	intStr := strconv.FormatInt(int64(absVal), 10)
	var b strings.Builder
	n := len(intStr)
	for i, ch := range intStr {
		if i > 0 && (n-i)%3 == 0 {
			b.WriteByte('.')
		}
		b.WriteRune(ch)
	}
	if neg {
		return "-Rp " + b.String()
	}
	return "Rp " + b.String()
}

func formatQtyClean(v float64) string {
	if math.Abs(v-math.Round(v)) < 0.0001 {
		return strconv.FormatInt(int64(math.Round(v)), 10)
	}
	return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.2f", v), "0"), ".")
}

func formatDeltaTag(delta float64) string {
	if math.Abs(delta) < 0.0001 {
		return ""
	}
	if delta > 0 {
		return " (+" + formatQtyClean(delta) + ")"
	}
	return " (-" + formatQtyClean(math.Abs(delta)) + ")"
}

func (s *ProductService) generateEditRequestNo(tx *gorm.DB) string {
	today := time.Now().Format("20060102")
	prefix := fmt.Sprintf("REQ-PRD-%s-", today)

	var count int64
	tx.Unscoped().Model(&domain.ProductEditRequest{}).Where("request_no LIKE ?", prefix+"%").Count(&count)

	candidate := fmt.Sprintf("%s%03d", prefix, count+1)
	// Pastikan unik jika terjadi request hampir bersamaan
	var exists int64
	tx.Unscoped().Model(&domain.ProductEditRequest{}).Where("request_no = ?", candidate).Count(&exists)
	if exists > 0 {
		candidate = fmt.Sprintf("%s%03d-%d", prefix, count+1, time.Now().UnixNano()%10000)
	}
	return candidate
}

func (s *ProductService) resolveProductMasterNames(tx *gorm.DB, catID uint, brandID uint, supplierID string) (string, string, string, error) {
	var catName, brandName, supplierName string

	if catID > 0 {
		var cat domain.Category
		if err := tx.First(&cat, catID).Error; err != nil {
			return "", "", "", fmt.Errorf("kategori dengan ID %d tidak ditemukan di database", catID)
		}
		catName = strings.TrimSpace(cat.Name)
		if catName == "" {
			catName = fmt.Sprintf("Kategori #%d", catID)
		}
	}

	if brandID > 0 {
		var br domain.Brand
		if err := tx.First(&br, brandID).Error; err != nil {
			return "", "", "", fmt.Errorf("brand dengan ID %d tidak ditemukan di database", brandID)
		}
		brandName = strings.TrimSpace(br.Name)
		if brandName == "" {
			brandName = fmt.Sprintf("Brand #%d", brandID)
		}
	}

	if strings.TrimSpace(supplierID) != "" {
		var sup domain.Supplier
		if err := tx.First(&sup, "id = ?", supplierID).Error; err != nil {
			return "", "", "", fmt.Errorf("supplier dengan ID '%s' tidak ditemukan di database", supplierID)
		}
		supplierName = strings.TrimSpace(sup.Name)
		if supplierName == "" {
			supplierName = supplierID
		}
	}

	return catName, brandName, supplierName, nil
}

func buildLocationStockMap(stocks []domain.ProductStock) map[string]float64 {
	m := make(map[string]float64, len(OfficialStockLocations))
	for _, loc := range OfficialStockLocations {
		m[loc] = 0
	}
	for _, st := range stocks {
		norm := NormalizeStockLocation(st.Location)
		if isOfficialStockLocation(norm) {
			m[norm] = st.Saldo
		}
	}
	return m
}

func buildSnapshotFromProduct(p domain.Product) domain.ProductEditSnapshot {
	catName := strings.TrimSpace(p.Category.Name)
	if catName == "" && p.CategoryID > 0 {
		catName = fmt.Sprintf("Kategori #%d", p.CategoryID)
	}
	brandName := strings.TrimSpace(p.Brand.Name)
	if brandName == "" && p.BrandID > 0 {
		brandName = fmt.Sprintf("Brand #%d", p.BrandID)
	}
	suppName := strings.TrimSpace(p.Supplier.Name)
	if suppName == "" && p.SupplierID != "" {
		suppName = p.SupplierID
	}

	return domain.ProductEditSnapshot{
		Kode:           strings.TrimSpace(p.Kode),
		Nama:           strings.TrimSpace(p.Nama),
		Satuan:         strings.TrimSpace(p.Satuan),
		Saldo:          p.Saldo,
		HBeli:          p.HBeli,
		HPokok:         p.HPokok,
		HJual:          p.HJual,
		CategoryID:     p.CategoryID,
		CategoryName:   catName,
		BrandID:        p.BrandID,
		BrandName:      brandName,
		SupplierID:     strings.TrimSpace(p.SupplierID),
		SupplierName:   suppName,
		LocationStocks: buildLocationStockMap(p.Stocks),
	}
}

func computeTotalLocationDelta(oldSnap, newSnap domain.ProductEditSnapshot) float64 {
	if len(newSnap.LocationStocks) == 0 {
		return 0
	}
	total := 0.0
	for _, loc := range OfficialStockLocations {
		oldQty := 0.0
		if oldSnap.LocationStocks != nil {
			oldQty = oldSnap.LocationStocks[loc]
		}
		newQty, exists := newSnap.LocationStocks[loc]
		if !exists {
			continue
		}
		delta := newQty - oldQty
		if math.Abs(delta) > 0.0001 {
			total += delta
		}
	}
	return total
}

func computeProductDiffs(oldSnap, newSnap domain.ProductEditSnapshot) []domain.ProductFieldDiff {
	diffs := make([]domain.ProductFieldDiff, 0)

	if oldSnap.Kode != newSnap.Kode {
		diffs = append(diffs, domain.ProductFieldDiff{
			Field: "kode", Label: "Kode Produk",
			OldValue: oldSnap.Kode, NewValue: newSnap.Kode,
		})
	}
	if oldSnap.Nama != newSnap.Nama {
		diffs = append(diffs, domain.ProductFieldDiff{
			Field: "nama", Label: "Nama Produk",
			OldValue: oldSnap.Nama, NewValue: newSnap.Nama,
		})
	}
	if oldSnap.Satuan != newSnap.Satuan {
		diffs = append(diffs, domain.ProductFieldDiff{
			Field: "satuan", Label: "Satuan",
			OldValue: oldSnap.Satuan, NewValue: newSnap.Satuan,
		})
	}
	if oldSnap.CategoryID != newSnap.CategoryID {
		oldLbl := oldSnap.CategoryName
		if oldLbl == "" {
			oldLbl = "-"
		}
		newLbl := newSnap.CategoryName
		if newLbl == "" {
			newLbl = "-"
		}
		diffs = append(diffs, domain.ProductFieldDiff{
			Field: "category_id", Label: "Kategori",
			OldValue: oldLbl, NewValue: newLbl,
		})
	}
	if oldSnap.BrandID != newSnap.BrandID {
		oldLbl := oldSnap.BrandName
		if oldLbl == "" {
			oldLbl = "-"
		}
		newLbl := newSnap.BrandName
		if newLbl == "" {
			newLbl = "-"
		}
		diffs = append(diffs, domain.ProductFieldDiff{
			Field: "brand_id", Label: "Brand",
			OldValue: oldLbl, NewValue: newLbl,
		})
	}
	if oldSnap.SupplierID != newSnap.SupplierID {
		oldLbl := oldSnap.SupplierName
		if oldLbl == "" {
			oldLbl = "-"
		}
		newLbl := newSnap.SupplierName
		if newLbl == "" {
			newLbl = "-"
		}
		diffs = append(diffs, domain.ProductFieldDiff{
			Field: "supplier_id", Label: "Supplier",
			OldValue: oldLbl, NewValue: newLbl,
		})
	}
	if math.Abs(oldSnap.HBeli-newSnap.HBeli) > 0.0001 {
		diffs = append(diffs, domain.ProductFieldDiff{
			Field: "h_beli", Label: "Harga Beli",
			OldValue: formatRupiahID(oldSnap.HBeli), NewValue: formatRupiahID(newSnap.HBeli),
		})
	}
	if math.Abs(oldSnap.HPokok-newSnap.HPokok) > 0.0001 {
		diffs = append(diffs, domain.ProductFieldDiff{
			Field: "h_pokok", Label: "Harga Pokok",
			OldValue: formatRupiahID(oldSnap.HPokok), NewValue: formatRupiahID(newSnap.HPokok),
		})
	}
	if math.Abs(oldSnap.HJual-newSnap.HJual) > 0.0001 {
		diffs = append(diffs, domain.ProductFieldDiff{
			Field: "h_jual", Label: "Harga Jual",
			OldValue: formatRupiahID(oldSnap.HJual), NewValue: formatRupiahID(newSnap.HJual),
		})
	}

	// Diff stok per lokasi (urut sesuai 5 lokasi resmi)
	totalLocDelta := 0.0
	if len(newSnap.LocationStocks) > 0 {
		for _, loc := range OfficialStockLocations {
			oldQty := 0.0
			if oldSnap.LocationStocks != nil {
				oldQty = oldSnap.LocationStocks[loc]
			}
			newQty, exists := newSnap.LocationStocks[loc]
			if !exists {
				continue
			}
			delta := newQty - oldQty
			if math.Abs(delta) > 0.0001 {
				totalLocDelta += delta
				diffs = append(diffs, domain.ProductFieldDiff{
					Field:    "stock:" + loc,
					Label:    "Stok " + loc,
					OldValue: formatQtyClean(oldQty) + " Unit",
					NewValue: formatQtyClean(newQty) + " Unit" + formatDeltaTag(delta),
				})
			}
		}
	}

	if math.Abs(oldSnap.Saldo-newSnap.Saldo) > 0.0001 {
		globalDelta := newSnap.Saldo - oldSnap.Saldo
		lbl := "Stok Global"
		if !newSnap.GlobalStockManual && math.Abs(totalLocDelta) > 0.0001 {
			lbl = "Stok Global (Auto-Sync Lokasi)"
		}
		diffs = append(diffs, domain.ProductFieldDiff{
			Field:    "saldo",
			Label:    lbl,
			OldValue: formatQtyClean(oldSnap.Saldo) + " Unit",
			NewValue: formatQtyClean(newSnap.Saldo) + " Unit" + formatDeltaTag(globalDelta),
		})
	}

	return diffs
}

func hydrateProductEditRequest(r *domain.ProductEditRequest) {
	if r == nil {
		return
	}
	if r.OldDataJSON != "" {
		var oldSnap domain.ProductEditSnapshot
		if err := json.Unmarshal([]byte(r.OldDataJSON), &oldSnap); err == nil {
			r.OldData = &oldSnap
		}
	}
	if r.NewDataJSON != "" {
		var newSnap domain.ProductEditSnapshot
		if err := json.Unmarshal([]byte(r.NewDataJSON), &newSnap); err == nil {
			r.NewData = &newSnap
		}
	}
	if r.ChangedFieldsJSON != "" {
		var diffs []domain.ProductFieldDiff
		if err := json.Unmarshal([]byte(r.ChangedFieldsJSON), &diffs); err == nil {
			r.Changes = diffs
		}
	}
	if r.Changes == nil {
		r.Changes = []domain.ProductFieldDiff{}
	}
}

func applySnapshotToProductTx(
	tx *gorm.DB,
	product *domain.Product,
	oldSnap domain.ProductEditSnapshot,
	newSnap domain.ProductEditSnapshot,
	refNo string,
	actorUserID string,
	reason string,
) error {
	// Cek keunikan kode produk jika berubah
	if newSnap.Kode != "" && newSnap.Kode != strings.TrimSpace(product.Kode) {
		var dupCount int64
		if err := tx.Model(&domain.Product{}).Where("kode = ? AND id != ?", newSnap.Kode, product.ID).Count(&dupCount).Error; err != nil {
			return err
		}
		if dupCount > 0 {
			return fmt.Errorf("kode produk '%s' sudah digunakan oleh produk lain", newSnap.Kode)
		}
	}

	// Hitung total selisih perubahan stok per toko & gudang
	totalLocDelta := computeTotalLocationDelta(oldSnap, newSnap)

	// Aturan mekanisme sinkronisasi Stok Global <-> Stok Lokasi:
	// 1. Jika Stok Global diupdate manual tanpa ubah lokasi -> products.saldo mengikuti input, product_stocks tidak diubah.
	// 2. Jika Stok Toko/Gudang diupdate (delta d) tanpa ubah Global manual -> products.saldo otomatis berubah sebesar +d
	//    terhadap saldo terkini (aman dari transaksi cabang lain yang terjadi saat request menunggu approval).
	// 3. Jika keduanya diubah sekaligus -> products.saldo mengikuti nilai akhir newSnap.Saldo dan lokasi ikut diperbarui.
	finalGlobalSaldo := product.Saldo
	if newSnap.GlobalStockManual {
		finalGlobalSaldo = newSnap.Saldo
	} else if math.Abs(totalLocDelta) > 0.0001 {
		finalGlobalSaldo = product.Saldo + totalLocDelta
	} else if math.Abs(newSnap.Saldo-oldSnap.Saldo) > 0.0001 {
		finalGlobalSaldo = newSnap.Saldo
	}

	updates := map[string]interface{}{
		"kode":    newSnap.Kode,
		"nama":    newSnap.Nama,
		"satuan":  newSnap.Satuan,
		"saldo":   finalGlobalSaldo,
		"h_beli":  newSnap.HBeli,
		"h_pokok": newSnap.HPokok,
		"h_jual":  newSnap.HJual,
	}
	if newSnap.CategoryID > 0 {
		updates["category_id"] = newSnap.CategoryID
	}
	if newSnap.BrandID > 0 {
		updates["brand_id"] = newSnap.BrandID
	}
	if strings.TrimSpace(newSnap.SupplierID) != "" {
		updates["supplier_id"] = strings.TrimSpace(newSnap.SupplierID)
	}

	if err := tx.Model(product).Updates(updates).Error; err != nil {
		return err
	}

	product.Kode = newSnap.Kode
	product.Nama = newSnap.Nama
	product.Satuan = newSnap.Satuan
	product.Saldo = finalGlobalSaldo
	product.HBeli = newSnap.HBeli
	product.HPokok = newSnap.HPokok
	product.HJual = newSnap.HJual
	if newSnap.CategoryID > 0 {
		product.CategoryID = newSnap.CategoryID
	}
	if newSnap.BrandID > 0 {
		product.BrandID = newSnap.BrandID
	}
	if strings.TrimSpace(newSnap.SupplierID) != "" {
		product.SupplierID = strings.TrimSpace(newSnap.SupplierID)
	}

	// Terapkan perubahan stok per lokasi (hanya untuk lokasi yang benar-benar berubah)
	// Jika hanya Stok Global yang diubah, blok ini tidak memodifikasi product_stocks sama sekali.
	if len(newSnap.LocationStocks) > 0 {
		noteText := strings.TrimSpace(reason)
		if noteText == "" {
			noteText = fmt.Sprintf("Penyesuaian stok via Master Produk (%s)", refNo)
		} else {
			noteText = fmt.Sprintf("Edit Master Produk (%s): %s", refNo, noteText)
		}
		for _, loc := range OfficialStockLocations {
			oldQty := 0.0
			if oldSnap.LocationStocks != nil {
				oldQty = oldSnap.LocationStocks[loc]
			}
			newQty, exists := newSnap.LocationStocks[loc]
			if !exists {
				continue
			}
			deltaLoc := newQty - oldQty
			if math.Abs(deltaLoc) <= 0.0001 {
				continue
			}
			if err := AdjustProductStock(tx, product.ID, loc, deltaLoc, "MANUAL_EDIT", refNo, noteText, actorUserID); err != nil {
				return fmt.Errorf("gagal memperbarui stok lokasi %s: %w", loc, err)
			}
		}
	}

	return nil
}

// CreateOrApplyEditRequest membuat pengajuan edit produk (termasuk stok global & stok per toko/gudang).
//   - Admin / Super Admin: dapat mengubah semua 5 lokasi (toko & gudang) + stok global dan langsung Auto-Approve.
//   - Role di bawah Admin (super-kasir, super-subkasir, kasir, akuntan): hanya dapat mengubah stok global dan stok
//     di lokasi cabangnya sendiri, serta statusnya Pending menunggu persetujuan Admin/Super Admin.
func (s *ProductService) CreateOrApplyEditRequest(productID uint, payload domain.CreateProductEditRequestPayload, actor domain.EditRequestActor) (*domain.ProductEditRequest, error) {
	if productID == 0 {
		return nil, errors.New("ID produk tidak valid")
	}

	var result domain.ProductEditRequest
	var updatedProduct domain.Product
	autoApprove := IsAutoApproveEditRole(actor.Role)
	canEditAllLocs := CanEditAllStockLocations(actor.Role)
	actorAllowedLoc := NormalizeStockLocation(actor.Location)

	err := s.DB.Transaction(func(tx *gorm.DB) error {
		var product domain.Product
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Preload("Category").
			Preload("Brand").
			Preload("Supplier").
			Preload("Stocks", "location IN ?", OfficialStockLocations).
			First(&product, productID).Error; err != nil {
			return errors.New("produk tidak ditemukan")
		}

		oldSnap := buildSnapshotFromProduct(product)

		newKode := strings.TrimSpace(payload.Kode)
		if newKode == "" {
			newKode = oldSnap.Kode
		}
		newNama := strings.TrimSpace(payload.Nama)
		if newNama == "" {
			newNama = oldSnap.Nama
		}
		newSatuan := strings.TrimSpace(payload.Satuan)
		if newSatuan == "" {
			newSatuan = oldSnap.Satuan
		}

		newCatID := payload.CategoryID
		if newCatID == 0 {
			newCatID = oldSnap.CategoryID
		}
		newBrandID := payload.BrandID
		if newBrandID == 0 {
			newBrandID = oldSnap.BrandID
		}
		newSupplierID := strings.TrimSpace(payload.SupplierID)
		if newSupplierID == "" {
			newSupplierID = oldSnap.SupplierID
		}

		if newKode == "" {
			return errors.New("kode produk wajib diisi")
		}
		if newNama == "" {
			return errors.New("nama produk wajib diisi")
		}
		if newCatID == 0 {
			return errors.New("kategori produk wajib dipilih")
		}

		// Validasi keunikan kode produk sejak awal pengajuan
		if newKode != oldSnap.Kode {
			var dupCount int64
			if err := tx.Model(&domain.Product{}).Where("kode = ? AND id != ?", newKode, product.ID).Count(&dupCount).Error; err != nil {
				return err
			}
			if dupCount > 0 {
				return fmt.Errorf("kode produk '%s' sudah digunakan oleh produk lain", newKode)
			}
		}

		catName, brandName, suppName, err := s.resolveProductMasterNames(tx, newCatID, newBrandID, newSupplierID)
		if err != nil {
			return err
		}

		// Validasi dan bangun map stok per lokasi (5 lokasi resmi)
		newLocStocks := make(map[string]float64, len(OfficialStockLocations))
		for _, loc := range OfficialStockLocations {
			newLocStocks[loc] = oldSnap.LocationStocks[loc]
		}
		totalLocDelta := 0.0

		for rawLoc, qty := range payload.LocationStocks {
			normLoc := NormalizeStockLocation(rawLoc)
			if !isOfficialStockLocation(normLoc) {
				return fmt.Errorf("lokasi stok '%s' tidak valid (bukan 5 lokasi resmi)", rawLoc)
			}
			if qty < 0 {
				return fmt.Errorf("stok untuk lokasi '%s' tidak boleh negatif", normLoc)
			}
			oldQty := oldSnap.LocationStocks[normLoc]
			delta := qty - oldQty
			if math.Abs(delta) > 0.0001 {
				if !canEditAllLocs && normLoc != actorAllowedLoc {
					return fmt.Errorf("akses ditolak: role '%s' hanya diperbolehkan mengubah stok di lokasi toko Anda (%s), bukan '%s'", actor.Role, actorAllowedLoc, normLoc)
				}
				newLocStocks[normLoc] = qty
				totalLocDelta += delta
			}
		}

		// Tentukan saldo global baru sesuai aturan sinkronisasi:
		// - Jika hanya Stok Global diubah -> lokasi tetap diam.
		// - Jika Stok Lokasi diubah -> Stok Global otomatis berubah mengikuti totalLocDelta.
		var newGlobalSaldo float64
		globalManual := false
		if !payload.HasSaldoField {
			newGlobalSaldo = oldSnap.Saldo + totalLocDelta
			globalManual = false
		} else if payload.GlobalStockManual != nil {
			globalManual = *payload.GlobalStockManual
			if globalManual {
				newGlobalSaldo = payload.Saldo
			} else {
				newGlobalSaldo = oldSnap.Saldo + totalLocDelta
			}
		} else {
			if math.Abs(totalLocDelta) > 0.0001 {
				if math.Abs(payload.Saldo-oldSnap.Saldo) < 0.0001 {
					// Caller mengirim saldo lama sambil mengubah stok lokasi -> sinkronkan otomatis
					newGlobalSaldo = oldSnap.Saldo + totalLocDelta
					globalManual = false
				} else if math.Abs((payload.Saldo-oldSnap.Saldo)-totalLocDelta) < 0.0001 {
					// Caller sudah menyinkronkan saldo = old + delta
					newGlobalSaldo = payload.Saldo
					globalManual = false
				} else {
					newGlobalSaldo = payload.Saldo
					globalManual = true
				}
			} else {
				newGlobalSaldo = payload.Saldo
				globalManual = math.Abs(payload.Saldo-oldSnap.Saldo) > 0.0001
			}
		}

		newSnap := domain.ProductEditSnapshot{
			Kode:              newKode,
			Nama:              newNama,
			Satuan:            newSatuan,
			Saldo:             newGlobalSaldo,
			HBeli:             payload.HBeli,
			HPokok:            payload.HPokok,
			HJual:             payload.HJual,
			CategoryID:        newCatID,
			CategoryName:      catName,
			BrandID:           newBrandID,
			BrandName:         brandName,
			SupplierID:        newSupplierID,
			SupplierName:      suppName,
			LocationStocks:    newLocStocks,
			GlobalStockManual: globalManual,
		}

		diffs := computeProductDiffs(oldSnap, newSnap)
		if len(diffs) == 0 {
			return errors.New("tidak ada perubahan data produk yang diajukan")
		}

		cleanReason := strings.TrimSpace(payload.Reason)
		if RequiresProductEditReason(actor.Role) && len(cleanReason) < 3 {
			return errors.New("alasan / catatan perubahan wajib diisi untuk Kasir dan Super-Kasir (minimal 3 karakter)")
		}

		oldJSON, _ := json.Marshal(oldSnap)
		newJSON, _ := json.Marshal(newSnap)
		diffJSON, _ := json.Marshal(diffs)

		reqName := strings.TrimSpace(actor.Name)
		if reqName == "" {
			reqName = "Pengguna"
		}
		reqRole := strings.TrimSpace(actor.Role)
		if reqRole == "" {
			reqRole = "staff"
		}
		reqLoc := NormalizeStockLocation(actor.Location)
		reqNo := s.generateEditRequestNo(tx)

		reqRecord := domain.ProductEditRequest{
			RequestNo:           reqNo,
			ProductID:           product.ID,
			ProductKode:         oldSnap.Kode,
			ProductNama:         oldSnap.Nama,
			Status:              "Pending",
			IsAutoApproved:      false,
			Reason:              cleanReason,
			OldDataJSON:         string(oldJSON),
			NewDataJSON:         string(newJSON),
			ChangedFieldsJSON:   string(diffJSON),
			RequestedByID:       strings.TrimSpace(actor.UserID),
			RequestedByName:     reqName,
			RequestedByRole:     reqRole,
			RequestedByLocation: reqLoc,
		}

		if autoApprove {
			if err := applySnapshotToProductTx(tx, &product, oldSnap, newSnap, reqNo, strings.TrimSpace(actor.UserID), payload.Reason); err != nil {
				return err
			}
			now := time.Now()
			reqRecord.Status = "Approved"
			reqRecord.IsAutoApproved = true
			reqRecord.ReviewedByID = reqRecord.RequestedByID
			reqRecord.ReviewedByName = reqRecord.RequestedByName
			reqRecord.ReviewedByRole = reqRecord.RequestedByRole
			reqRecord.ReviewedAt = &now
			if reqRecord.ReviewNote == "" {
				reqRecord.ReviewNote = "Disetujui otomatis (Admin / Super Admin)"
			}
			updatedProduct = product
		}

		if err := tx.Create(&reqRecord).Error; err != nil {
			return fmt.Errorf("gagal menyimpan request edit produk: %w", err)
		}

		result = reqRecord
		return nil
	})

	if err != nil {
		return nil, err
	}

	hydrateProductEditRequest(&result)

	if globalSSE != nil {
		if autoApprove {
			globalSSE.Broadcast("products:stock", "product_updated", map[string]interface{}{
				"product_id": updatedProduct.ID,
				"nama":       updatedProduct.Nama,
				"kode":       updatedProduct.Kode,
				"saldo":      updatedProduct.Saldo,
				"hjual":      updatedProduct.HJual,
			})
			globalSSE.Broadcast("products:stock", "edit_request_updated", map[string]interface{}{
				"id":         result.ID,
				"request_no": result.RequestNo,
				"product_id": result.ProductID,
				"status":     result.Status,
			})
		} else {
			globalSSE.Broadcast("products:stock", "edit_request_created", map[string]interface{}{
				"id":                result.ID,
				"request_no":        result.RequestNo,
				"product_id":        result.ProductID,
				"product_nama":      result.ProductNama,
				"requested_by_name": result.RequestedByName,
				"requested_by_role": result.RequestedByRole,
				"status":            result.Status,
			})
		}
	}

	return &result, nil
}

// ListEditRequests mengambil daftar pengajuan edit produk beserta ringkasan counter status
func (s *ProductService) ListEditRequests(filter domain.ProductEditRequestFilter) ([]domain.ProductEditRequest, int64, domain.ProductEditRequestSummary, error) {
	var summary domain.ProductEditRequestSummary

	// Hitung ringkasan status (selaras dengan filter RequestedByID jika mine_only aktif)
	summaryQuery := s.DB.Model(&domain.ProductEditRequest{})
	if filter.RequestedByID != "" {
		summaryQuery = summaryQuery.Where("requested_by_id = ?", filter.RequestedByID)
	}
	type statusCountRow struct {
		Status string
		Cnt    int64
	}
	var rows []statusCountRow
	_ = summaryQuery.Select("status, COUNT(*) AS cnt").Group("status").Scan(&rows).Error
	for _, r := range rows {
		switch strings.ToLower(strings.TrimSpace(r.Status)) {
		case "pending":
			summary.PendingCount = r.Cnt
		case "approved":
			summary.ApprovedCount = r.Cnt
		case "rejected":
			summary.RejectedCount = r.Cnt
		case "cancelled":
			summary.CancelledCount = r.Cnt
		}
		summary.TotalCount += r.Cnt
	}

	query := s.DB.Model(&domain.ProductEditRequest{})

	if filter.RequestedByID != "" {
		query = query.Where("requested_by_id = ?", filter.RequestedByID)
	}
	if filter.ProductID > 0 {
		query = query.Where("product_id = ?", filter.ProductID)
	}
	if st := strings.TrimSpace(filter.Status); st != "" && !strings.EqualFold(st, "all") && !strings.EqualFold(st, "semua") {
		query = query.Where("LOWER(status) = ?", strings.ToLower(st))
	}
	if q := strings.TrimSpace(filter.Search); q != "" {
		pat := "%" + q + "%"
		query = query.Where(
			"request_no ILIKE ? OR product_kode ILIKE ? OR product_nama ILIKE ? OR requested_by_name ILIKE ? OR reviewed_by_name ILIKE ? OR reason ILIKE ?",
			pat, pat, pat, pat, pat, pat,
		)
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, summary, err
	}

	page := filter.Page
	if page < 1 {
		page = 1
	}
	limit := filter.Limit
	if limit <= 0 {
		limit = 20
	}
	offset := (page - 1) * limit

	var list []domain.ProductEditRequest
	// Prioritaskan Pending di paling atas, kemudian urutkan terbaru
	err := query.
		Order("CASE WHEN status = 'Pending' THEN 0 ELSE 1 END ASC, created_at DESC, id DESC").
		Offset(offset).
		Limit(limit).
		Find(&list).Error
	if err != nil {
		return nil, 0, summary, err
	}

	for i := range list {
		hydrateProductEditRequest(&list[i])
	}

	return list, total, summary, nil
}

// ApproveEditRequest menyetujui request edit Pending dan menerapkan perubahannya ke tabel products & product_stocks secara atomik
func (s *ProductService) ApproveEditRequest(requestID uint, reviewNote string, reviewer domain.EditRequestActor) (*domain.ProductEditRequest, error) {
	if !IsAutoApproveEditRole(reviewer.Role) {
		return nil, errors.New("akses ditolak: hanya Admin atau Super Admin yang dapat menyetujui request edit produk")
	}

	var result domain.ProductEditRequest
	var updatedProduct domain.Product

	err := s.DB.Transaction(func(tx *gorm.DB) error {
		var reqRec domain.ProductEditRequest
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&reqRec, requestID).Error; err != nil {
			return errors.New("request edit produk tidak ditemukan")
		}
		if reqRec.Status != "Pending" {
			return fmt.Errorf("request ini sudah berstatus '%s' dan tidak dapat disetujui lagi", reqRec.Status)
		}

		var oldSnap domain.ProductEditSnapshot
		if reqRec.OldDataJSON != "" {
			_ = json.Unmarshal([]byte(reqRec.OldDataJSON), &oldSnap)
		}

		var newSnap domain.ProductEditSnapshot
		if err := json.Unmarshal([]byte(reqRec.NewDataJSON), &newSnap); err != nil {
			return errors.New("data perubahan pada request rusak atau tidak valid")
		}

		var product domain.Product
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&product, reqRec.ProductID).Error; err != nil {
			return errors.New("produk target tidak ditemukan atau telah dihapus")
		}

		// Validasi ulang FK master data sebelum diterapkan
		if _, _, _, err := s.resolveProductMasterNames(tx, newSnap.CategoryID, newSnap.BrandID, newSnap.SupplierID); err != nil {
			return err
		}

		approverUID := strings.TrimSpace(reviewer.UserID)
		if approverUID == "" {
			approverUID = strings.TrimSpace(reqRec.RequestedByID)
		}
		if err := applySnapshotToProductTx(tx, &product, oldSnap, newSnap, reqRec.RequestNo, approverUID, reqRec.Reason); err != nil {
			return err
		}

		now := time.Now()
		revName := strings.TrimSpace(reviewer.Name)
		if revName == "" {
			revName = "Admin"
		}
		reqRec.Status = "Approved"
		reqRec.ReviewedByID = strings.TrimSpace(reviewer.UserID)
		reqRec.ReviewedByName = revName
		reqRec.ReviewedByRole = strings.TrimSpace(reviewer.Role)
		reqRec.ReviewedAt = &now
		reqRec.ReviewNote = strings.TrimSpace(reviewNote)

		if err := tx.Save(&reqRec).Error; err != nil {
			return fmt.Errorf("gagal memperbarui status request: %w", err)
		}

		result = reqRec
		updatedProduct = product
		return nil
	})

	if err != nil {
		return nil, err
	}

	hydrateProductEditRequest(&result)

	if globalSSE != nil {
		globalSSE.Broadcast("products:stock", "product_updated", map[string]interface{}{
			"product_id": updatedProduct.ID,
			"nama":       updatedProduct.Nama,
			"kode":       updatedProduct.Kode,
			"saldo":      updatedProduct.Saldo,
			"hjual":      updatedProduct.HJual,
		})
		globalSSE.Broadcast("products:stock", "edit_request_updated", map[string]interface{}{
			"id":               result.ID,
			"request_no":       result.RequestNo,
			"product_id":       result.ProductID,
			"status":           result.Status,
			"reviewed_by_name": result.ReviewedByName,
			"reviewed_by_role": result.ReviewedByRole,
		})
	}

	return &result, nil
}

// RejectEditRequest menolak request edit Pending dengan catatan penolakan
func (s *ProductService) RejectEditRequest(requestID uint, reviewNote string, reviewer domain.EditRequestActor) (*domain.ProductEditRequest, error) {
	if !IsAutoApproveEditRole(reviewer.Role) {
		return nil, errors.New("akses ditolak: hanya Admin atau Super Admin yang dapat menolak request edit produk")
	}

	var result domain.ProductEditRequest

	err := s.DB.Transaction(func(tx *gorm.DB) error {
		var reqRec domain.ProductEditRequest
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&reqRec, requestID).Error; err != nil {
			return errors.New("request edit produk tidak ditemukan")
		}
		if reqRec.Status != "Pending" {
			return fmt.Errorf("request ini sudah berstatus '%s' dan tidak dapat ditolak", reqRec.Status)
		}

		now := time.Now()
		revName := strings.TrimSpace(reviewer.Name)
		if revName == "" {
			revName = "Admin"
		}
		reqRec.Status = "Rejected"
		reqRec.ReviewedByID = strings.TrimSpace(reviewer.UserID)
		reqRec.ReviewedByName = revName
		reqRec.ReviewedByRole = strings.TrimSpace(reviewer.Role)
		reqRec.ReviewedAt = &now
		reqRec.ReviewNote = strings.TrimSpace(reviewNote)

		if err := tx.Save(&reqRec).Error; err != nil {
			return fmt.Errorf("gagal menolak request: %w", err)
		}

		result = reqRec
		return nil
	})

	if err != nil {
		return nil, err
	}

	hydrateProductEditRequest(&result)

	if globalSSE != nil {
		globalSSE.Broadcast("products:stock", "edit_request_updated", map[string]interface{}{
			"id":               result.ID,
			"request_no":       result.RequestNo,
			"product_id":       result.ProductID,
			"status":           result.Status,
			"reviewed_by_name": result.ReviewedByName,
			"reviewed_by_role": result.ReviewedByRole,
		})
	}

	return &result, nil
}

// CancelEditRequest membatalkan request edit Pending oleh pembuatnya sendiri atau Admin/Super Admin
func (s *ProductService) CancelEditRequest(requestID uint, actor domain.EditRequestActor) (*domain.ProductEditRequest, error) {
	var result domain.ProductEditRequest

	err := s.DB.Transaction(func(tx *gorm.DB) error {
		var reqRec domain.ProductEditRequest
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&reqRec, requestID).Error; err != nil {
			return errors.New("request edit produk tidak ditemukan")
		}
		if reqRec.Status != "Pending" {
			return fmt.Errorf("hanya request berstatus Pending yang dapat dibatalkan (status saat ini: %s)", reqRec.Status)
		}

		isAdmin := IsAutoApproveEditRole(actor.Role)
		isOwner := strings.TrimSpace(actor.UserID) != "" && strings.TrimSpace(actor.UserID) == strings.TrimSpace(reqRec.RequestedByID)
		if !isAdmin && !isOwner {
			return errors.New("akses ditolak: Anda hanya dapat membatalkan request yang Anda buat sendiri")
		}

		now := time.Now()
		actorName := strings.TrimSpace(actor.Name)
		if actorName == "" {
			actorName = "Pengguna"
		}
		reqRec.Status = "Cancelled"
		reqRec.ReviewedByID = strings.TrimSpace(actor.UserID)
		reqRec.ReviewedByName = actorName
		reqRec.ReviewedByRole = strings.TrimSpace(actor.Role)
		reqRec.ReviewedAt = &now
		if isOwner && !isAdmin {
			reqRec.ReviewNote = "Dibatalkan oleh pengaju"
		} else {
			reqRec.ReviewNote = "Dibatalkan oleh Admin / Super Admin"
		}

		if err := tx.Save(&reqRec).Error; err != nil {
			return fmt.Errorf("gagal membatalkan request: %w", err)
		}

		result = reqRec
		return nil
	})

	if err != nil {
		return nil, err
	}

	hydrateProductEditRequest(&result)

	if globalSSE != nil {
		globalSSE.Broadcast("products:stock", "edit_request_updated", map[string]interface{}{
			"id":         result.ID,
			"request_no": result.RequestNo,
			"product_id": result.ProductID,
			"status":     result.Status,
		})
	}

	return &result, nil
}
