package domain

import (
	"time"

	"gorm.io/gorm"
)

// ============================================================================
// FASE 2 — MODUL OPERASIONAL (SUB-LEDGER):
//   1. Kas & Bank + Rekonsiliasi Bank
//   2. Utang Dagang (AP) + AR/AP Aging + Pembayaran Parsial
//   3. Aset Tetap (Dual Penyusutan Komersial vs Fiskal & Pelepasan Aset)
//   4. Valuasi Persediaan (Average HPP) & Auto-Journal Stock Opname
// ============================================================================

// CashBankTransaction mencatat Penerimaan Kas/Bank, Pengeluaran Kas/Bank, dan Transfer Antar Kas/Bank.
type CashBankTransaction struct {
	gorm.Model
	TxNumber         string        `gorm:"uniqueIndex;size:60" json:"tx_number"`
	Date             time.Time     `gorm:"index" json:"date"`
	TxType           string        `gorm:"size:20;index" json:"tx_type"` // RECEIPT, PAYMENT, TRANSFER
	CashAccountID    uint          `gorm:"index" json:"cash_account_id"`
	CashAccount      Account       `gorm:"foreignKey:CashAccountID" json:"cash_account"`
	CounterAccountID uint          `gorm:"index" json:"counter_account_id"` // Akun lawan (atau akun Bank tujuan jika TRANSFER)
	CounterAccount   Account       `gorm:"foreignKey:CounterAccountID" json:"counter_account"`
	Amount           float64       `gorm:"type:numeric(18,2);default:0" json:"amount"`
	Description      string        `gorm:"size:255" json:"description"`
	Reference        string        `gorm:"size:100;index" json:"reference"`
	Location         string        `gorm:"size:100;index" json:"location"`
	CostCenter       string        `gorm:"size:80;index" json:"cost_center"`
	Status           string        `gorm:"size:20;default:'POSTED';index" json:"status"` // POSTED, VOIDED
	JournalEntryID   *uint         `gorm:"index" json:"journal_entry_id"`
	JournalEntry     *JournalEntry `gorm:"foreignKey:JournalEntryID" json:"journal_entry,omitempty"`
	CreatedBy        string        `gorm:"size:100" json:"created_by"`
	VoidedBy         string        `gorm:"size:100" json:"voided_by"`
	VoidReason       string        `gorm:"size:255" json:"void_reason"`
}

type CreateCashBankRequest struct {
	Date             string  `json:"date"`    // YYYY-MM-DD
	TxType           string  `json:"tx_type"` // RECEIPT, PAYMENT, TRANSFER
	CashAccountID    uint    `json:"cash_account_id"`
	CounterAccountID uint    `json:"counter_account_id"`
	Amount           float64 `json:"amount"`
	Description      string  `json:"description"`
	Reference        string  `json:"reference"`
	Location         string  `json:"location"`
	CostCenter       string  `json:"cost_center"`
}

// BankReconciliation mencatat sesi pencocokan mutasi Buku Bank sistem vs Rekening Koran.
type BankReconciliation struct {
	gorm.Model
	AccountID              uint                `gorm:"index" json:"account_id"`
	Account                Account             `gorm:"foreignKey:AccountID" json:"account"`
	StatementDate          time.Time           `gorm:"index" json:"statement_date"`
	StatementEndingBalance float64             `gorm:"type:numeric(18,2);default:0" json:"statement_ending_balance"`
	BookEndingBalance      float64             `gorm:"type:numeric(18,2);default:0" json:"book_ending_balance"`
	MatchedTotal           float64             `gorm:"type:numeric(18,2);default:0" json:"matched_total"`
	UnmatchedBankTotal     float64             `gorm:"type:numeric(18,2);default:0" json:"unmatched_bank_total"`
	UnmatchedBookTotal     float64             `gorm:"type:numeric(18,2);default:0" json:"unmatched_book_total"`
	Difference             float64             `gorm:"type:numeric(18,2);default:0" json:"difference"`
	Status                 string              `gorm:"size:20;default:'DRAFT';index" json:"status"` // DRAFT, RECONCILED
	Notes                  string              `gorm:"size:255" json:"notes"`
	ReconciledBy           string              `gorm:"size:100" json:"reconciled_by"`
	ReconciledAt           *time.Time          `json:"reconciled_at"`
	Lines                  []BankStatementLine `gorm:"foreignKey:BankReconciliationID" json:"lines"`
}

type BankStatementLine struct {
	gorm.Model
	BankReconciliationID uint      `gorm:"index;not null" json:"bank_reconciliation_id"`
	TxDate               time.Time `gorm:"index" json:"tx_date"`
	Description          string    `gorm:"size:255" json:"description"`
	Reference            string    `gorm:"size:100" json:"reference"`
	Amount               float64   `gorm:"type:numeric(18,2);default:0" json:"amount"` // + = Setoran/Kredit Bank (Debet Buku), - = Tarikan/Debet Bank (Kredit Buku)
	IsMatched            bool      `gorm:"default:false;index" json:"is_matched"`
	MatchedJournalItemID *uint     `gorm:"index" json:"matched_journal_item_id"`
}

type CreateBankReconciliationRequest struct {
	AccountID              uint    `json:"account_id"`
	StatementDate          string  `json:"statement_date"` // YYYY-MM-DD
	StatementEndingBalance float64 `json:"statement_ending_balance"`
	Notes                  string  `json:"notes"`
}

type AddBankStatementLineRequest struct {
	TxDate      string  `json:"tx_date"` // YYYY-MM-DD
	Description string  `json:"description"`
	Reference   string  `json:"reference"`
	Amount      float64 `json:"amount"`
}

type MatchBankLineRequest struct {
	StatementLineID uint  `json:"statement_line_id"`
	JournalItemID   *uint `json:"journal_item_id"` // nil atau 0 untuk unmatch
}

type BankBookLedgerCandidate struct {
	JournalItemID uint      `json:"journal_item_id"`
	EntryNumber   string    `json:"entry_number"`
	Date          time.Time `json:"date"`
	Description   string    `json:"description"`
	Reference     string    `json:"reference"`
	Debet         float64   `json:"debet"`
	Kredit        float64   `json:"kredit"`
	SignedAmount  float64   `json:"signed_amount"` // Debet - Kredit
	IsMatched     bool      `json:"is_matched"`
}

type BankReconciliationDetailResponse struct {
	Reconciliation BankReconciliation        `json:"reconciliation"`
	BookLines      []BankBookLedgerCandidate `json:"book_lines"`
	IsBalanced     bool                      `json:"is_balanced"`
}

// ============================================================================
// UTANG DAGANG (ACCOUNTS PAYABLE) & LAPORAN UMUR AR/AP (AGING)
// ============================================================================

type UtangDagang struct {
	gorm.Model
	SupplierID   *string    `gorm:"size:100;index" json:"supplier_id"`
	SupplierName string     `gorm:"size:150;index" json:"supplier_name"`
	PurchaseNota string     `gorm:"size:100;index" json:"purchase_nota"`
	Tanggal      time.Time  `gorm:"index" json:"tanggal"`
	DueDate      *time.Time `gorm:"index" json:"due_date"`
	SaldoAwal    float64    `gorm:"type:numeric(18,2);default:0" json:"saldo_awal"`
	Kredit       float64    `gorm:"type:numeric(18,2);default:0" json:"kredit"` // Penambahan Utang (Pembelian Tempo)
	Debet        float64    `gorm:"type:numeric(18,2);default:0" json:"debet"`  // Pembayaran Utang ke Supplier
	SaldoAkhir   float64    `gorm:"type:numeric(18,2);default:0" json:"saldo_akhir"`
	Status       string     `gorm:"size:50;default:'Belum Lunas';index" json:"status"` // Belum Lunas, Lunas
	Location     string     `gorm:"size:100;index" json:"location"`
	Keterangan   string     `gorm:"size:255" json:"keterangan"`
	IsManual     bool       `gorm:"default:false;index" json:"is_manual"`
}

type UtangDagangRequest struct {
	SupplierID   *string `json:"supplier_id"`
	SupplierName string  `json:"supplier_name"`
	PurchaseNota string  `json:"purchase_nota"`
	Tanggal      string  `json:"tanggal"`  // YYYY-MM-DD
	DueDate      string  `json:"due_date"` // YYYY-MM-DD (opsional, default +30 hari)
	SaldoAwal    float64 `json:"saldo_awal"`
	Kredit       float64 `json:"kredit"`
	Debet        float64 `json:"debet"`
	Status       string  `json:"status"`
	Location     string  `json:"location"`
	Keterangan   string  `json:"keterangan"`
}

type RecordSubLedgerPaymentRequest struct {
	Date          string  `json:"date"` // YYYY-MM-DD
	Amount        float64 `json:"amount"`
	CashAccountID uint    `json:"cash_account_id"` // Akun Kas/Bank (default 1101 KAS jika 0)
	Reference     string  `json:"reference"`
	Notes         string  `json:"notes"`
	Location      string  `json:"location"`
}

type AgingPartySummary struct {
	PartyName        string  `json:"party_name"`
	PartyPhone       string  `json:"party_phone,omitempty"`
	Bucket0To30      float64 `json:"bucket_0_30"`
	Bucket31To60     float64 `json:"bucket_31_60"`
	Bucket61To90     float64 `json:"bucket_61_90"`
	BucketOver90     float64 `json:"bucket_over_90"`
	TotalOutstanding float64 `json:"total_outstanding"`
	InvoiceCount     int     `json:"invoice_count"`
}

type AgingDetailRow struct {
	ID          uint    `json:"id"`
	PartyName   string  `json:"party_name"`
	InvoiceNo   string  `json:"invoice_no"`
	InvoiceDate string  `json:"invoice_date"`
	DueDate     string  `json:"due_date"`
	AgeDays     int     `json:"age_days"`
	Bucket      string  `json:"bucket"` // 0-30, 31-60, 61-90, >90
	Outstanding float64 `json:"outstanding"`
	Location    string  `json:"location,omitempty"`
}

type AgingReportResponse struct {
	ReportType       string              `json:"report_type"` // AR_AGING, AP_AGING
	AsOfDate         string              `json:"as_of_date"`
	Location         string              `json:"location"`
	Bucket0To30      float64             `json:"bucket_0_30"`
	Bucket31To60     float64             `json:"bucket_31_60"`
	Bucket61To90     float64             `json:"bucket_61_90"`
	BucketOver90     float64             `json:"bucket_over_90"`
	TotalOutstanding float64             `json:"total_outstanding"`
	TotalInvoices    int                 `json:"total_invoices"`
	ByParty          []AgingPartySummary `json:"by_party"`
	Details          []AgingDetailRow    `json:"details"`
}

// ============================================================================
// ASET TETAP (FIXED ASSETS) — DUAL PENYUSUTAN KOMERSIAL VS FISKAL & PELEPASAN
// ============================================================================

type FixedAsset struct {
	gorm.Model
	AssetCode                  string     `gorm:"uniqueIndex;size:60" json:"asset_code"`
	Name                       string     `gorm:"size:180" json:"name"`
	Category                   string     `gorm:"size:80" json:"category"` // Kendaraan, Inventaris, Peralatan, Bangunan
	Location                   string     `gorm:"size:100;index" json:"location"`
	AcquisitionDate            time.Time  `gorm:"index" json:"acquisition_date"`
	AcquisitionCost            float64    `gorm:"type:numeric(18,2);default:0" json:"acquisition_cost"`
	ResidualValue              float64    `gorm:"type:numeric(18,2);default:0" json:"residual_value"`
	CommercialMethod           string     `gorm:"size:30;default:'STRAIGHT_LINE'" json:"commercial_method"` // STRAIGHT_LINE, DECLINING_BALANCE
	CommercialUsefulLifeMonths int        `gorm:"default:48" json:"commercial_useful_life_months"`
	FiscalGroup                string     `gorm:"size:40;default:'KELOMPOK_1'" json:"fiscal_group"`     // KELOMPOK_1, KELOMPOK_2, KELOMPOK_3, KELOMPOK_4, BANGUNAN_PERMANEN, BANGUNAN_NON_PERMANEN
	FiscalMethod               string     `gorm:"size:30;default:'STRAIGHT_LINE'" json:"fiscal_method"` // STRAIGHT_LINE, DECLINING_BALANCE
	FiscalUsefulLifeMonths     int        `gorm:"default:48" json:"fiscal_useful_life_months"`
	AssetAccountID             uint       `gorm:"index" json:"asset_account_id"`
	AssetAccount               Account    `gorm:"foreignKey:AssetAccountID" json:"asset_account"`
	AccumDepAccountID          uint       `gorm:"index" json:"accum_dep_account_id"`
	AccumDepAccount            Account    `gorm:"foreignKey:AccumDepAccountID" json:"accum_dep_account"`
	DepExpenseAccountID        uint       `gorm:"index" json:"dep_expense_account_id"`
	DepExpenseAccount          Account    `gorm:"foreignKey:DepExpenseAccountID" json:"dep_expense_account"`
	AccumulatedCommercialDep   float64    `gorm:"type:numeric(18,2);default:0" json:"accumulated_commercial_dep"`
	AccumulatedFiscalDep       float64    `gorm:"type:numeric(18,2);default:0" json:"accumulated_fiscal_dep"`
	BookValueCommercial        float64    `gorm:"type:numeric(18,2);default:0" json:"book_value_commercial"`
	BookValueFiscal            float64    `gorm:"type:numeric(18,2);default:0" json:"book_value_fiscal"`
	Status                     string     `gorm:"size:20;default:'ACTIVE';index" json:"status"` // ACTIVE, DISPOSED
	DisposalDate               *time.Time `json:"disposal_date"`
	DisposalProceeds           float64    `gorm:"type:numeric(18,2);default:0" json:"disposal_proceeds"`
	DisposalGainLoss           float64    `gorm:"type:numeric(18,2);default:0" json:"disposal_gain_loss"`
	DisposalJournalID          *uint      `gorm:"index" json:"disposal_journal_id"`
	Notes                      string     `gorm:"size:255" json:"notes"`
	CreatedBy                  string     `gorm:"size:100" json:"created_by"`
}

type AssetDepreciationLog struct {
	gorm.Model
	FixedAssetID     uint          `gorm:"uniqueIndex:idx_asset_period;not null" json:"fixed_asset_id"`
	FixedAsset       FixedAsset    `gorm:"foreignKey:FixedAssetID" json:"fixed_asset"`
	PeriodCode       string        `gorm:"uniqueIndex:idx_asset_period;size:20;not null" json:"period_code"` // YYYY-MM
	DepreciationDate time.Time     `gorm:"index" json:"depreciation_date"`
	CommercialAmount float64       `gorm:"type:numeric(18,2);default:0" json:"commercial_amount"`
	FiscalAmount     float64       `gorm:"type:numeric(18,2);default:0" json:"fiscal_amount"`
	FiscalDifference float64       `gorm:"type:numeric(18,2);default:0" json:"fiscal_difference"` // Commercial - Fiscal (+ = koreksi positif, - = koreksi negatif)
	JournalEntryID   *uint         `gorm:"index" json:"journal_entry_id"`
	JournalEntry     *JournalEntry `gorm:"foreignKey:JournalEntryID" json:"journal_entry,omitempty"`
	CreatedBy        string        `gorm:"size:100" json:"created_by"`
}

type CreateFixedAssetRequest struct {
	AssetCode                  string  `json:"asset_code"`
	Name                       string  `json:"name"`
	Category                   string  `json:"category"`
	Location                   string  `json:"location"`
	AcquisitionDate            string  `json:"acquisition_date"` // YYYY-MM-DD
	AcquisitionCost            float64 `json:"acquisition_cost"`
	ResidualValue              float64 `json:"residual_value"`
	CommercialMethod           string  `json:"commercial_method"`
	CommercialUsefulLifeMonths int     `json:"commercial_useful_life_months"`
	FiscalGroup                string  `json:"fiscal_group"`
	FiscalMethod               string  `json:"fiscal_method"`
	AssetAccountID             uint    `json:"asset_account_id"`
	AccumDepAccountID          uint    `json:"accum_dep_account_id"`
	DepExpenseAccountID        uint    `json:"dep_expense_account_id"`
	Notes                      string  `json:"notes"`
}

type RunDepreciationRequest struct {
	PeriodCode string `json:"period_code"` // YYYY-MM
}

type MonthlyDepreciationResult struct {
	PeriodCode            string                 `json:"period_code"`
	ProcessedAssets       int                    `json:"processed_assets"`
	SkippedAssets         int                    `json:"skipped_assets"`
	TotalCommercialDep    float64                `json:"total_commercial_dep"`
	TotalFiscalDep        float64                `json:"total_fiscal_dep"`
	TotalFiscalDifference float64                `json:"total_fiscal_difference"`
	JournalEntryID        *uint                  `json:"journal_entry_id,omitempty"`
	JournalEntryNumber    string                 `json:"journal_entry_number,omitempty"`
	Logs                  []AssetDepreciationLog `json:"logs"`
}

type DisposeFixedAssetRequest struct {
	DisposalDate     string  `json:"disposal_date"` // YYYY-MM-DD
	DisposalProceeds float64 `json:"disposal_proceeds"`
	CashAccountID    uint    `json:"cash_account_id"` // Akun Kas/Bank penerima hasil jual (jika proceeds > 0)
	Notes            string  `json:"notes"`
}

// ============================================================================
// PERSEDIAAN (INVENTORY VALUATION AVERAGE HPP & OPNAME AUTO-JOURNAL)
// ============================================================================

type InventoryValuationItem struct {
	ProductID   uint    `json:"product_id"`
	ProductCode string  `json:"product_code"`
	ProductName string  `json:"product_name"`
	Location    string  `json:"location"`
	Qty         float64 `json:"qty"`
	AverageHPP  float64 `json:"average_hpp"`
	TotalValue  float64 `json:"total_value"`
}

type OpnameJournalSummary struct {
	OpnameID       uint       `json:"opname_id"`
	OpnameNo       string     `json:"opname_no"`
	Location       string     `json:"location"`
	CompletedAt    *time.Time `json:"completed_at"`
	TotalDiffQty   float64    `json:"total_diff_qty"`
	TotalDiffValue float64    `json:"total_diff_value"`
	JournalPosted  bool       `json:"journal_posted"`
	JournalNumber  string     `json:"journal_number,omitempty"`
}

type InventoryValuationResponse struct {
	Location           string                   `json:"location"`
	Method             string                   `json:"method"` // AVERAGE
	TotalSKUs          int                      `json:"total_skus"`
	TotalQty           float64                  `json:"total_qty"`
	TotalStockValue    float64                  `json:"total_stock_value"`
	GLInventoryBalance float64                  `json:"gl_inventory_balance"`
	VarianceVsGL       float64                  `json:"variance_vs_gl"`
	TopItems           []InventoryValuationItem `json:"top_items"`
	CompletedOpnames   []OpnameJournalSummary   `json:"completed_opnames"`
}
