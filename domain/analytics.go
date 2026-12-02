package domain

import "time"

type AnalyticsKPISummary struct {
	TotalOmset       float64 `json:"total_omset"`
	TotalPengeluaran float64 `json:"total_pengeluaran"`
	Profit           float64 `json:"profit"`
	TotalTransaksi   int64   `json:"total_transaksi"`
	TotalQty         float64 `json:"total_qty"`
}

type DailyTrendItem struct {
	Date        string  `json:"date"`
	DayName     string  `json:"day_name"`
	Penjualan   float64 `json:"penjualan"`
	Pengeluaran float64 `json:"pengeluaran"`
}

type PaymentMethodShare struct {
	Method string  `json:"method"`
	Total  float64 `json:"total"`
	Count  int64   `json:"count"`
}

type TopProductItem struct {
	ProductID   uint    `json:"product_id"`
	ProductName string  `json:"product_name"`
	ProductCode string  `json:"product_code"`
	TotalQty    float64 `json:"total_qty"`
	TotalOmset  float64 `json:"total_omset"`
}

type CriticalStockItem struct {
	ProductID   uint    `json:"product_id"`
	ProductName string  `json:"product_name"`
	ProductCode string  `json:"product_code"`
	Category    string  `json:"category"`
	Saldo       float64 `json:"saldo"`
	HBeli       float64 `json:"h_beli"`
	HJual       float64 `json:"h_jual"`
	Status      string  `json:"status"` // KOSONG, CRITICAL, AMAN
}

type CategoryMarginItem struct {
	CategoryID   uint    `json:"category_id"`
	CategoryName string  `json:"category_name"`
	OmsetKotor   float64 `json:"omset_kotor"`
	HPP          float64 `json:"hpp"`
	Profit       float64 `json:"profit"`
	MarginPct    float64 `json:"margin_pct"`
}

type StaffPerformanceItem struct {
	UserID         string  `json:"user_id"`
	StaffName      string  `json:"staff_name"`
	Location       string  `json:"location"`
	TotalOmset     float64 `json:"total_omset"`
	TotalTransaksi int64   `json:"total_transaksi"`
	TargetPct      float64 `json:"target_pct"`
}

type PeakHourItem struct {
	Hour  string `json:"hour"`  // "09:00", "11:00", etc.
	Count int64  `json:"count"` // transaction count
}

type SWOTItem struct {
	Category    string `json:"category"`
	Type        string `json:"type"` // "Margin", "Volume", "Seasonal", etc.
	Strength    string `json:"strength"`
	Weakness    string `json:"weakness"`
	Opportunity string `json:"opportunity"`
	Threat      string `json:"threat"`
}

type AnalyticsReportResponse struct {
	Period           string                 `json:"period"`
	Location         string                 `json:"location,omitempty"`
	KPI              AnalyticsKPISummary    `json:"kpi"`
	Trends           []DailyTrendItem       `json:"trends"`
	PaymentMethods   []PaymentMethodShare   `json:"payment_methods"`
	TopProducts      []TopProductItem       `json:"top_products"`
	CriticalStocks   []CriticalStockItem    `json:"critical_stocks"`
	CategoryMargins  []CategoryMarginItem   `json:"category_margins"`
	StaffLeaderboard []StaffPerformanceItem `json:"staff_leaderboard"`
	PeakHours        []PeakHourItem         `json:"peak_hours"`
	SWOT             []SWOTItem             `json:"swot"`
}

// ============================================================================
// PRODUCT MOVEMENT (FSN: FAST / NORMAL / SLOW MOVING) ANALYTICS
// ============================================================================

const (
	MovementFast   = "FAST_MOVING"
	MovementNormal = "NORMAL_MOVING"
	MovementSlow   = "SLOW_MOVING"
)

type ProductMovementFilter struct {
	Period      string
	Location    string
	Movement    string // ALL, FAST_MOVING, NORMAL_MOVING, SLOW_MOVING, DEAD_STOCK
	CategoryID  uint
	Search      string
	Sort        string // qty_desc, omset_desc, stock_value_desc, idle_desc, doi_asc, name_asc
	Page        int
	Limit       int
	OnlyInStock bool
}

type MovementRuleExplanation struct {
	Class           string `json:"class"`
	Label           string `json:"label"`
	ShortRule       string `json:"short_rule"`
	DetailRule      string `json:"detail_rule"`
	BusinessMeaning string `json:"business_meaning"`
	ActionGuide     string `json:"action_guide"`
}

type ProductMovementCriteria struct {
	PeriodDays              int                       `json:"period_days"`
	EffectiveDays           int                       `json:"effective_days"`
	NormalizedWindowDays    int                       `json:"normalized_window_days"`
	FastMinMonthlyQty       float64                   `json:"fast_min_monthly_qty"`
	FastMinMonthlyTx        float64                   `json:"fast_min_monthly_tx"`
	FastMinSellThroughPct   float64                   `json:"fast_min_sell_through_pct"`
	NormalMinMonthlyQty     float64                   `json:"normal_min_monthly_qty"`
	NormalMinMonthlyTx      float64                   `json:"normal_min_monthly_tx"`
	NormalMinSellThroughPct float64                   `json:"normal_min_sell_through_pct"`
	PeriodNote              string                    `json:"period_note,omitempty"`
	Rules                   []MovementRuleExplanation `json:"rules"`
}

type MovementClassSummary struct {
	SKUCount        int     `json:"sku_count"`
	SharePct        float64 `json:"share_pct"`
	TotalQtySold    float64 `json:"total_qty_sold"`
	TotalOmset      float64 `json:"total_omset"`
	OmsetSharePct   float64 `json:"omset_share_pct"`
	TotalStockQty   float64 `json:"total_stock_qty"`
	TotalStockValue float64 `json:"total_stock_value"`
	LowStockAlert   int     `json:"low_stock_alert"` // e.g. Fast moving with DOI < 14 days or stock <= 2
}

type ProductMovementSummary struct {
	TotalSKU          int                  `json:"total_sku"`
	TotalOmset        float64              `json:"total_omset"`
	TotalStockValue   float64              `json:"total_stock_value"`
	FastMoving        MovementClassSummary `json:"fast_moving"`
	NormalMoving      MovementClassSummary `json:"normal_moving"`
	SlowMoving        MovementClassSummary `json:"slow_moving"`
	DeadStockCount    int                  `json:"dead_stock_count"`
	DeadStockSharePct float64              `json:"dead_stock_share_pct"`
	DeadStockValue    float64              `json:"dead_stock_value"`
	FastRestockUrgent int                  `json:"fast_restock_urgent"`
}

type ProductMovementCategoryOption struct {
	ID    uint   `json:"id"`
	Name  string `json:"name"`
	Count int    `json:"count"`
}

type ProductMovementItem struct {
	ProductID            uint       `json:"product_id"`
	ProductCode          string     `json:"product_code"`
	ProductName          string     `json:"product_name"`
	Unit                 string     `json:"unit"`
	CategoryID           uint       `json:"category_id"`
	CategoryName         string     `json:"category_name"`
	BrandName            string     `json:"brand_name"`
	QtySold              float64    `json:"qty_sold"`
	TxCount              int64      `json:"tx_count"`
	Omset                float64    `json:"omset"`
	HBeli                float64    `json:"h_beli"`
	HJual                float64    `json:"h_jual"`
	CurrentStock         float64    `json:"current_stock"`
	StockValue           float64    `json:"stock_value"`
	AvgDailySold         float64    `json:"avg_daily_sold"`
	MonthlyVelocityQty   float64    `json:"monthly_velocity_qty"`
	MonthlyVelocityTx    float64    `json:"monthly_velocity_tx"`
	SellThroughPct       float64    `json:"sell_through_pct"`
	DaysOfInventory      *float64   `json:"days_of_inventory"`
	LastSoldAt           *time.Time `json:"last_sold_at"`
	DaysSinceLastSold    *int       `json:"days_since_last_sold"`
	MovementClass        string     `json:"movement_class"`
	MovementLabel        string     `json:"movement_label"`
	IsDeadStock          bool       `json:"is_dead_stock"`
	NeedsUrgentRestock   bool       `json:"needs_urgent_restock"`
	ClassificationReason string     `json:"classification_reason"`
	Recommendation       string     `json:"recommendation"`
}

type ProductMovementPagination struct {
	Page       int `json:"page"`
	Limit      int `json:"limit"`
	TotalItems int `json:"total_items"`
	TotalPages int `json:"total_pages"`
}

type ProductMovementResponse struct {
	Period      string                          `json:"period"`
	PeriodLabel string                          `json:"period_label"`
	StartDate   string                          `json:"start_date"`
	EndDate     string                          `json:"end_date"`
	Location    string                          `json:"location"`
	StockScope  string                          `json:"stock_scope"`
	Criteria    ProductMovementCriteria         `json:"criteria"`
	Summary     ProductMovementSummary          `json:"summary"`
	Categories  []ProductMovementCategoryOption `json:"categories"`
	Items       []ProductMovementItem           `json:"items"`
	Pagination  ProductMovementPagination       `json:"pagination"`
}
