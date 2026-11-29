package domain

import (
	"time"

	"gorm.io/gorm"
)

// SalesDeleteItemSnapshot menyimpan ringkasan item barang dalam nota yang diajukan untuk dihapus
type SalesDeleteItemSnapshot struct {
	ProductID   uint    `json:"product_id"`
	ProductCode string  `json:"product_code"`
	ProductName string  `json:"product_name"`
	Qty         float64 `json:"qty"`
	Price       float64 `json:"price"`
	Subtotal    float64 `json:"subtotal"`
}

// SalesDeleteRequest menyimpan pengajuan penghapusan penjualan oleh kasir / super-kasir beserta jejak persetujuan Admin / Super Admin
type SalesDeleteRequest struct {
	gorm.Model
	RequestNo string `gorm:"size:64;uniqueIndex;not null" json:"request_no"`
	Invoice   string `gorm:"size:120;index;not null" json:"invoice"`
	Location  string `gorm:"size:100;index" json:"location"`

	// Snapshot ringkasan nota penjualan agar tetap terbaca walau transaksi sudah dihapus setelah di-approve
	CustomerName  string                    `gorm:"size:150" json:"customer_name"`
	MemberName    string                    `gorm:"size:150" json:"member_name"`
	PaymentMethod string                    `gorm:"size:150" json:"payment_method"`
	SaleStatus    string                    `gorm:"size:50" json:"sale_status"`
	SaleDate      *time.Time                `json:"sale_date"`
	TotalAmount   float64                   `json:"total_amount"`
	TotalItems    int                       `json:"total_items"`
	ItemsJSON     string                    `gorm:"type:text" json:"-"`
	Items         []SalesDeleteItemSnapshot `gorm:"-" json:"items"`

	// Status: "Pending", "Approved", "Rejected", "Cancelled"
	Status         string `gorm:"size:30;index;not null;default:'Pending'" json:"status"`
	IsAutoApproved bool   `gorm:"default:false" json:"is_auto_approved"`

	Reason     string `gorm:"type:text" json:"reason"`
	ReviewNote string `gorm:"type:text" json:"review_note"`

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
}

// CreateSalesDeleteRequestPayload adalah payload pengajuan hapus penjualan
type CreateSalesDeleteRequestPayload struct {
	Invoice string `json:"invoice"`
	Reason  string `json:"reason"`
}

// ReviewApprovalPayload adalah payload approve/reject dari Admin / Super Admin
type ReviewApprovalPayload struct {
	ReviewNote string `json:"review_note"`
}

// SalesDeleteRequestFilter adalah parameter filter listing pengajuan hapus penjualan
type SalesDeleteRequestFilter struct {
	Status        string
	Search        string
	RequestedByID string
	Location      string
	Page          int
	Limit         int
}

// SalesDeleteRequestSummary menyediakan ringkasan jumlah status untuk badge counter & KPI card
type SalesDeleteRequestSummary struct {
	PendingCount   int64 `json:"pending_count"`
	ApprovedCount  int64 `json:"approved_count"`
	RejectedCount  int64 `json:"rejected_count"`
	CancelledCount int64 `json:"cancelled_count"`
	TotalCount     int64 `json:"total_count"`
}

// CombinedApprovalSummary menyediakan total pending gabungan Hapus Penjualan & Retur untuk badge inbox
type CombinedApprovalSummary struct {
	SalesDeletePending int64 `json:"sales_delete_pending"`
	ReturPending       int64 `json:"retur_pending"`
	TotalPending       int64 `json:"total_pending"`
}
