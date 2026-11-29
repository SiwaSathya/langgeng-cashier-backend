package domain

import (
	"time"

	"gorm.io/gorm"
)

type Retur struct {
	gorm.Model
	SalesID             *uint      `gorm:"nullable;index" json:"sales_id"`
	ProductID           *uint      `gorm:"nullable;index" json:"product_id"`
	QtyRetur            int        `gorm:"default:1" json:"qty_retur"`
	Location            string     `gorm:"size:100;index" json:"location"`
	Reason              string     `gorm:"nullable" json:"reason"`
	Status              string     `gorm:"nullable;index" json:"status"`
	IsRetur             bool       `gorm:"nullable" json:"is_retur"`
	IsReturToCompany    bool       `gorm:"nullable" json:"is_retur_to_company"`
	ReturType           string     `gorm:"size:30;default:'refund'" json:"retur_type"`   // refund (uang kembali / potong piutang) | exchange (tukar unit / klaim garansi)
	RefundMethod        string     `gorm:"size:80;default:'Tunai'" json:"refund_method"` // Tunai, Transfer - BCA, Potong Piutang, dll.
	RefundAmount        float64    `gorm:"default:0" json:"refund_amount"`               // Total nilai barang yg diretur
	CashRefundAmount    float64    `gorm:"default:0" json:"cash_refund_amount"`          // Porsi refund kas/bank
	DebtReductionAmount float64    `gorm:"default:0" json:"debt_reduction_amount"`       // Porsi pengurang piutang dagang (Bon/DP)
	ReturnedDiscount    float64    `gorm:"default:0" json:"returned_discount"`           // Porsi diskon proporsional yg ikut diretur
	DistributorRef      string     `gorm:"size:120" json:"distributor_ref"`              // Nomor surat jalan / resi kirim ke distributor
	ExchangeStockGiven  bool       `gorm:"default:false" json:"exchange_stock_given"`    // True jika toko sudah menyerahkan unit pengganti dari stok rak ke customer
	PrevSaleStatus      string     `gorm:"size:40" json:"prev_sale_status"`              // Snapshot status nota sebelum retur (untuk rollback akurat)
	PrevSaleIsDp        bool       `gorm:"default:false" json:"prev_sale_is_dp"`
	PrevSaleIsBon       bool       `gorm:"default:false" json:"prev_sale_is_bon"`
	UserID              *string    `gorm:"type:varchar(100);nullable;index" json:"user_id"`
	UserName            string     `gorm:"type:varchar(100);nullable" json:"user_name"`
	UserRole            string     `gorm:"type:varchar(50);nullable" json:"user_role"`
	ApprovalStatus      string     `gorm:"size:30;index;default:'Approved'" json:"approval_status"` // Pending, Approved, Rejected, Cancelled
	IsAutoApproved      bool       `gorm:"default:false" json:"is_auto_approved"`
	ApprovedByID        string     `gorm:"size:64;index" json:"approved_by_id"`
	ApprovedByName      string     `gorm:"size:120" json:"approved_by_name"`
	ApprovedByRole      string     `gorm:"size:50" json:"approved_by_role"`
	ApprovedAt          *time.Time `json:"approved_at"`
	ReviewNote          string     `gorm:"type:text" json:"review_note"`
	Sales               Sales      `gorm:"foreignKey:SalesID"`
	Product             Product    `gorm:"foreignKey:ProductID"`
	User                *User      `gorm:"foreignKey:UserID;references:ID" json:"user,omitempty"`
	CreatedAt           time.Time
	UpdatedAt           time.Time
}

type ReturFilter struct {
	ApprovalStatus string `query:"approval_status"`
	Status         string `query:"status"`
	Location       string `query:"location"`
	Search         string `query:"search"`
	Limit          int    `query:"limit"`
	Offset         int    `query:"offset"`
}
