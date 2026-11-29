package domain

import (
	"encoding/json"
	"strings"
	"time"

	"gorm.io/gorm"
)

// ProductFieldDiff merepresentasikan 1 perubahan field (Before -> After) untuk tampilan diff interaktif
type ProductFieldDiff struct {
	Field    string `json:"field"`
	Label    string `json:"label"`
	OldValue string `json:"old_value"`
	NewValue string `json:"new_value"`
}

// ProductEditSnapshot menyimpan snapshot terstruktur data produk (sebelum/sesudah edit)
type ProductEditSnapshot struct {
	Kode              string             `json:"kode"`
	Nama              string             `json:"nama"`
	Satuan            string             `json:"satuan"`
	Saldo             float64            `json:"saldo"`
	HBeli             float64            `json:"h_beli"`
	HPokok            float64            `json:"h_pokok"`
	HJual             float64            `json:"h_jual"`
	CategoryID        uint               `json:"category_id"`
	CategoryName      string             `json:"category_name,omitempty"`
	BrandID           uint               `json:"brand_id"`
	BrandName         string             `json:"brand_name,omitempty"`
	SupplierID        string             `json:"supplier_id"`
	SupplierName      string             `json:"supplier_name,omitempty"`
	LocationStocks    map[string]float64 `json:"location_stocks,omitempty"`
	GlobalStockManual bool               `json:"global_stock_manual,omitempty"`
}

// ProductEditRequest menyimpan pengajuan perubahan data master produk beserta jejak audit pengaju & penyetuju
type ProductEditRequest struct {
	gorm.Model
	RequestNo string  `gorm:"size:64;uniqueIndex;not null" json:"request_no"`
	ProductID uint    `gorm:"index;not null" json:"product_id"`
	Product   Product `gorm:"foreignKey:ProductID" json:"product,omitempty"`

	// Snapshot identitas produk agar tetap terbaca walau nama/kode produk berubah kemudian
	ProductKode string `gorm:"size:120" json:"product_kode"`
	ProductNama string `gorm:"size:255" json:"product_nama"`

	// Status: "Pending", "Approved", "Rejected", "Cancelled"
	Status         string `gorm:"size:30;index;not null;default:'Pending'" json:"status"`
	IsAutoApproved bool   `gorm:"default:false" json:"is_auto_approved"`

	Reason     string `gorm:"type:text" json:"reason"`
	ReviewNote string `gorm:"type:text" json:"review_note"`

	OldDataJSON       string `gorm:"type:text" json:"-"`
	NewDataJSON       string `gorm:"type:text" json:"-"`
	ChangedFieldsJSON string `gorm:"type:text" json:"-"`

	// Identitas Pengaju (dari JWT terverifikasi)
	RequestedByID       string `gorm:"size:64;index" json:"requested_by_id"`
	RequestedByName     string `gorm:"size:120" json:"requested_by_name"`
	RequestedByRole     string `gorm:"size:50" json:"requested_by_role"`
	RequestedByLocation string `gorm:"size:100" json:"requested_by_location"`

	// Identitas Penyetuju / Penolak (Admin / Super Admin)
	ReviewedByID   string     `gorm:"size:64;index" json:"reviewed_by_id"`
	ReviewedByName string     `gorm:"size:120" json:"reviewed_by_name"`
	ReviewedByRole string     `gorm:"size:50" json:"reviewed_by_role"`
	ReviewedAt     *time.Time `json:"reviewed_at"`

	// Parsed fields untuk kemudahan konsumsi frontend (tidak disimpan langsung sebagai kolom terpisah)
	OldData *ProductEditSnapshot `gorm:"-" json:"old_data,omitempty"`
	NewData *ProductEditSnapshot `gorm:"-" json:"new_data,omitempty"`
	Changes []ProductFieldDiff   `gorm:"-" json:"changes"`
}

// CreateProductEditRequestPayload adalah payload untuk mengajukan edit produk (termasuk stok global & per toko/gudang)
type CreateProductEditRequestPayload struct {
	ProductRequestUpdate
	Reason            string             `json:"reason"`
	LocationStocks    map[string]float64 `json:"location_stocks,omitempty"`
	GlobalStockManual *bool              `json:"global_stock_manual,omitempty"`
	HasSaldoField     bool               `json:"-"`
}

// ReviewProductEditRequestPayload adalah payload approve/reject dari admin/superadmin
type ReviewProductEditRequestPayload struct {
	ReviewNote string `json:"review_note"`
}

// EditRequestActor membawa identitas terverifikasi dari JWT token
type EditRequestActor struct {
	UserID   string
	Name     string
	Role     string
	Location string
}

// ProductEditRequestFilter adalah parameter filter listing sub-halaman Request Edit Produk
type ProductEditRequestFilter struct {
	Status        string
	Search        string
	RequestedByID string
	ProductID     uint
	Page          int
	Limit         int
}

// ProductEditRequestSummary menyediakan ringkasan jumlah status untuk badge counter & KPI card
type ProductEditRequestSummary struct {
	PendingCount   int64 `json:"pending_count"`
	ApprovedCount  int64 `json:"approved_count"`
	RejectedCount  int64 `json:"rejected_count"`
	CancelledCount int64 `json:"cancelled_count"`
	TotalCount     int64 `json:"total_count"`
}

// UnmarshalJSON mencegah method UnmarshalJSON milik ProductRequestUpdate menimpa field Reason, LocationStocks, & GlobalStockManual
func (c *CreateProductEditRequestPayload) UnmarshalJSON(data []byte) error {
	if err := json.Unmarshal(data, &c.ProductRequestUpdate); err != nil {
		return err
	}
	var raw map[string]interface{}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	for _, key := range []string{"reason", "Reason", "notes", "Notes", "catatan", "Catatan"} {
		if v, ok := raw[key]; ok && v != nil {
			c.Reason = strings.TrimSpace(parseStringFlex(v))
			if c.Reason != "" {
				break
			}
		}
	}

	// Deteksi apakah payload secara eksplisit menyertakan field saldo / Saldo
	for _, key := range []string{"saldo", "Saldo"} {
		if _, ok := raw[key]; ok {
			c.HasSaldoField = true
			break
		}
	}

	// Parse flag global_stock_manual jika dikirim frontend
	for _, key := range []string{"global_stock_manual", "GlobalStockManual"} {
		if v, ok := raw[key]; ok && v != nil {
			if b, okBool := v.(bool); okBool {
				val := b
				c.GlobalStockManual = &val
				break
			}
		}
	}

	// Parse location_stocks (map[string]float64) secara fleksibel (mendukung angka maupun string angka)
	for _, key := range []string{"location_stocks", "LocationStocks", "stocks"} {
		if v, ok := raw[key]; ok && v != nil {
			if m, okMap := v.(map[string]interface{}); okMap {
				parsed := make(map[string]float64, len(m))
				for locKey, qtyRaw := range m {
					cleanLoc := strings.TrimSpace(locKey)
					if cleanLoc == "" || qtyRaw == nil {
						continue
					}
					parsed[cleanLoc] = parseFloatFlex(qtyRaw)
				}
				c.LocationStocks = parsed
				break
			}
		}
	}
	return nil
}
