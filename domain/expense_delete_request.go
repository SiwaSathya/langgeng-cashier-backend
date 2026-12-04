package domain

import (
	"time"

	"gorm.io/gorm"
)

// ExpenseDeleteRequest menyimpan pengajuan penghapusan data pengeluaran oleh kasir / super-kasir
// beserta snapshot data pengeluaran & jejak persetujuan Admin / Super Admin
type ExpenseDeleteRequest struct {
	gorm.Model
	RequestNo string `gorm:"size:64;uniqueIndex;not null" json:"request_no"`
	ExpenseID uint   `gorm:"index;not null" json:"expense_id"`
	Nota      string `gorm:"size:120;index" json:"nota"`
	Location  string `gorm:"size:100;index" json:"location"`

	// Snapshot ringkasan pengeluaran agar tetap terbaca walau data sudah dihapus setelah di-approve
	Tanggal         *time.Time `json:"tanggal"`
	Deskripsi       string     `gorm:"type:text" json:"deskripsi"`
	Kategori        string     `gorm:"size:150" json:"kategori"`
	Total           float64    `json:"total"`
	Shift           *uint      `json:"shift"`
	ExpenseUserID   string     `gorm:"size:64" json:"expense_user_id"`
	ExpenseUserName string     `gorm:"size:120" json:"expense_user_name"`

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

// CreateExpenseDeleteRequestPayload adalah payload pengajuan hapus pengeluaran
type CreateExpenseDeleteRequestPayload struct {
	ExpenseID uint   `json:"expense_id"`
	Reason    string `json:"reason"`
}

// ExpenseDeleteRequestFilter adalah parameter filter listing pengajuan hapus pengeluaran
type ExpenseDeleteRequestFilter struct {
	Status        string
	Search        string
	RequestedByID string
	Location      string
	Page          int
	Limit         int
}

// ExpenseDeleteRequestSummary menyediakan ringkasan jumlah status untuk badge counter & KPI card
type ExpenseDeleteRequestSummary struct {
	PendingCount   int64 `json:"pending_count"`
	ApprovedCount  int64 `json:"approved_count"`
	RejectedCount  int64 `json:"rejected_count"`
	CancelledCount int64 `json:"cancelled_count"`
	TotalCount     int64 `json:"total_count"`
}
