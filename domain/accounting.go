package domain

import (
	"time"

	"gorm.io/gorm"
)

// Account (Chart of Accounts / Bagan Akun Standar Hierarkis & Fiskal)
type Account struct {
	gorm.Model
	Code                 string  `gorm:"uniqueIndex;size:50" json:"code"`
	Name                 string  `gorm:"size:150" json:"name"`
	Type                 string  `gorm:"size:50;index" json:"type"`                                       // ASSET, LIABILITY, EQUITY, REVENUE, COGS, EXPENSE
	NormalPosition       string  `gorm:"size:20" json:"normal_position"`                                  // DEBET, KREDIT
	InitialBalance       float64 `gorm:"type:numeric(18,2);default:0" json:"initial_balance"`             // Saldo awal eksisting
	Description          string  `gorm:"size:255" json:"description"`                                     // Keterangan akun
	IsManual             bool    `gorm:"default:false;index" json:"is_manual"`                            // true = akun manual akuntan, false = standar sistem
	ParentID             *uint   `gorm:"index" json:"parent_id"`                                          // Relasi hierarki ke akun Header/Induk
	IsHeader             bool    `gorm:"default:false;index" json:"is_header"`                            // true = akun Header/Grup (tidak boleh dijurnal langsung)
	Level                int     `gorm:"default:2" json:"level"`                                          // 1 = Header/Grup, 2 = Detail, 3 = Sub-detail
	AccountGroup         string  `gorm:"size:50;index" json:"account_group"`                              // CURRENT_ASSET, FIXED_ASSET, INVESTMENT, CURRENT_LIABILITY, LONG_TERM_LIABILITY, EQUITY, REVENUE, COGS, OPERATING_EXPENSE, TAX_EXPENSE, OTHER
	FiscalClassification string  `gorm:"size:30;default:'DEDUCTIBLE';index" json:"fiscal_classification"` // DEDUCTIBLE, NON_DEDUCTIBLE, FINAL_TAX
	CashFlowCategory     string  `gorm:"size:30;default:'OPERATING'" json:"cash_flow_category"`           // CASH, OPERATING, INVESTING, FINANCING, NONE
	IsActive             bool    `gorm:"default:true;index" json:"is_active"`                             // true = aktif digunakan
}

type AccountRequest struct {
	Code                 string  `json:"code"`
	Name                 string  `json:"name"`
	Type                 string  `json:"type"`
	NormalPosition       string  `json:"normal_position"`
	InitialBalance       float64 `json:"initial_balance"`
	Description          string  `json:"description"`
	ParentID             *uint   `json:"parent_id"`
	IsHeader             bool    `json:"is_header"`
	Level                int     `json:"level"`
	AccountGroup         string  `json:"account_group"`
	FiscalClassification string  `json:"fiscal_classification"`
	CashFlowCategory     string  `json:"cash_flow_category"`
	IsActive             *bool   `json:"is_active"`
}

// AccountingActor menyimpan identitas pengguna dari JWT untuk Audit Trail & RBAC
type AccountingActor struct {
	UserID string `json:"user_id"`
	Name   string `json:"name"`
	Role   string `json:"role"`
}

// AccountingSetting menyimpan konfigurasi akun default sistem & pengaturan modul akuntansi/pajak
type AccountingSetting struct {
	gorm.Model
	Key         string  `gorm:"uniqueIndex;size:80" json:"key"`
	Label       string  `gorm:"size:150" json:"label"`
	Category    string  `gorm:"size:50;default:'DEFAULT_ACCOUNT'" json:"category"` // DEFAULT_ACCOUNT, TAX, GENERAL
	AccountID   *uint   `gorm:"index" json:"account_id"`
	Account     Account `gorm:"foreignKey:AccountID" json:"account"`
	Value       string  `gorm:"size:255" json:"value"`
	Description string  `gorm:"size:255" json:"description"`
	UpdatedBy   string  `gorm:"size:100" json:"updated_by"`
}

type AccountingSettingUpdateItem struct {
	Key       string `json:"key"`
	AccountID *uint  `json:"account_id"`
	Value     string `json:"value"`
}

type AccountingSettingsUpdateRequest struct {
	Settings []AccountingSettingUpdateItem `json:"settings"`
}

// AccountingPeriod mengelola Tahun Buku (Fiscal Year), periode bulanan, dan Period Locking
type AccountingPeriod struct {
	gorm.Model
	FiscalYear int        `gorm:"index" json:"fiscal_year"`
	Month      int        `gorm:"index" json:"month"`                     // 1..12
	PeriodCode string     `gorm:"uniqueIndex;size:20" json:"period_code"` // YYYY-MM
	StartDate  time.Time  `json:"start_date"`
	EndDate    time.Time  `json:"end_date"`
	Status     string     `gorm:"size:20;default:'OPEN';index" json:"status"` // OPEN, LOCKED, CLOSED
	LockedBy   string     `gorm:"size:100" json:"locked_by"`
	LockedAt   *time.Time `json:"locked_at"`
	UnlockedBy string     `gorm:"size:100" json:"unlocked_by"`
	UnlockedAt *time.Time `json:"unlocked_at"`
	Notes      string     `gorm:"size:255" json:"notes"`
	CreatedBy  string     `gorm:"size:100" json:"created_by"`
	UpdatedBy  string     `gorm:"size:100" json:"updated_by"`
}

type GeneratePeriodRequest struct {
	FiscalYear int `json:"fiscal_year"`
}

type PeriodLockActionRequest struct {
	Reason string `json:"reason"`
	Notes  string `json:"notes"`
}

// AccountingAuditLog mencatat jejak audit aktivitas sensitif akuntansi (Posting, Void, Lock/Unlock, Opening Balance, dll.)
type AccountingAuditLog struct {
	ID         uint      `gorm:"primaryKey" json:"id"`
	EntityType string    `gorm:"size:50;index" json:"entity_type"` // ACCOUNT, JOURNAL, PERIOD, OPENING_BALANCE, SETTING, SYNC
	EntityID   string    `gorm:"size:100;index" json:"entity_id"`
	Action     string    `gorm:"size:40;index" json:"action"` // CREATE, UPDATE, DELETE, POST, VOID, LOCK, UNLOCK, SYNC
	ActorID    string    `gorm:"size:100;index" json:"actor_id"`
	ActorName  string    `gorm:"size:150" json:"actor_name"`
	ActorRole  string    `gorm:"size:50" json:"actor_role"`
	Summary    string    `gorm:"size:255" json:"summary"`
	DetailJSON string    `gorm:"type:text" json:"detail_json"`
	CreatedAt  time.Time `gorm:"index" json:"created_at"`
}

// JournalEntry (Buku Harian Jurnal Umum)
type JournalEntry struct {
	gorm.Model
	EntryNumber      string        `gorm:"uniqueIndex;size:100" json:"entry_number"`
	Date             time.Time     `gorm:"index" json:"date"`
	Description      string        `gorm:"size:255" json:"description"`
	Reference        string        `gorm:"size:100;index" json:"reference"` // No Nota, No Invoice, No Voucher
	Location         string        `gorm:"size:100;index" json:"location"`  // Cabang / Toko
	CostCenter       string        `gorm:"size:100;index" json:"cost_center"`
	Shift            *uint         `gorm:"index;default:null" json:"shift"` // Shift Kasir (1, 2, dst; NULL = Belum Tutup / Non-Shift)
	SourceLabel      string        `gorm:"-" json:"source_label"`           // Label sumber transaksi (Penjualan POS, Pengeluaran Kas, dll.)
	SourceType       string        `gorm:"-" json:"source_type,omitempty"`  // Tipe sumber untuk navigasi Jump To (sales, expense, purchase, retur, opname, dll.)
	SourceID         string        `gorm:"-" json:"source_id,omitempty"`    // ID primary key data sumber di database
	SourceRef        string        `gorm:"-" json:"source_ref,omitempty"`   // Nomor referensi / invoice / nota sumber
	Status           string        `gorm:"size:20;default:'POSTED';index" json:"status"`      // DRAFT, POSTED, VOIDED
	EntryType        string        `gorm:"size:30;default:'GENERAL';index" json:"entry_type"` // GENERAL, ADJUSTMENT, OPENING_BALANCE, REVERSING, CLOSING, AUTO_SALES, AUTO_PURCHASE, AUTO_EXPENSE, AUTO_RETUR, AUTO_PELUNASAN
	IsChecked        bool          `gorm:"default:false;index" json:"is_checked"`
	IsManual         bool          `gorm:"default:false;index" json:"is_manual"` // true = input manual akuntan (tidak dihapus saat sync), false = otomatis sistem
	ReversedFromID   *uint         `gorm:"index" json:"reversed_from_id"`
	ReversingEntryID *uint         `gorm:"index" json:"reversing_entry_id"`
	VoidReason       string        `gorm:"size:255" json:"void_reason"`
	CreatedBy        string        `gorm:"size:100" json:"created_by"`
	UpdatedBy        string        `gorm:"size:100" json:"updated_by"`
	PostedBy         string        `gorm:"size:100" json:"posted_by"`
	PostedAt         *time.Time    `json:"posted_at"`
	VoidedBy         string        `gorm:"size:100" json:"voided_by"`
	VoidedAt         *time.Time    `json:"voided_at"`
	Items            []JournalItem `gorm:"foreignKey:JournalEntryID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE;" json:"items"`
}

// JournalItem (Detail Garis Debet / Kredit Jurnal dengan Presisi NUMERIC(18,2))
type JournalItem struct {
	gorm.Model
	JournalEntryID uint    `gorm:"index" json:"journal_entry_id"`
	AccountID      uint    `gorm:"index" json:"account_id"`
	Account        Account `gorm:"foreignKey:AccountID" json:"account"`
	Description    string  `gorm:"size:255" json:"description"`
	Branch         string  `gorm:"size:100;index" json:"branch"`
	CostCenter     string  `gorm:"size:100;index" json:"cost_center"`
	Debet          float64 `gorm:"type:numeric(18,2);default:0" json:"debet"`
	Kredit         float64 `gorm:"type:numeric(18,2);default:0" json:"kredit"`
}

type JournalItemRequest struct {
	AccountID   uint    `json:"account_id"`
	AccountName string  `json:"account_name,omitempty"`
	Description string  `json:"description"`
	Branch      string  `json:"branch"`
	CostCenter  string  `json:"cost_center"`
	Debet       float64 `json:"debet"`
	Kredit      float64 `json:"kredit"`
}

// Alias backward compatibility untuk CreateJournalItemRequest
type CreateJournalItemRequest = JournalItemRequest

type CreateJournalRequest struct {
	Date        string               `json:"date"` // Format: YYYY-MM-DD
	Description string               `json:"description"`
	Reference   string               `json:"reference"`
	Location    string               `json:"location"`
	CostCenter  string               `json:"cost_center"`
	Shift       *uint                `json:"shift"`      // Opsional: Shift 1 / Shift 2
	Status      string               `json:"status"`     // "DRAFT" atau "POSTED" (default "POSTED")
	EntryType   string               `json:"entry_type"` // "GENERAL", "ADJUSTMENT", dll.
	Items       []JournalItemRequest `json:"items"`
}

type VoidJournalRequest struct {
	Reason      string `json:"reason"`
	ReverseDate string `json:"reverse_date"` // Opsional: YYYY-MM-DD (default tanggal asli atau hari ini jika periode asli terkunci)
}

type OpeningBalanceItemRequest struct {
	AccountID   uint    `json:"account_id"`
	Description string  `json:"description"`
	Debet       float64 `json:"debet"`
	Kredit      float64 `json:"kredit"`
}

type OpeningBalanceRequest struct {
	Date        string                      `json:"date"` // YYYY-MM-DD
	Description string                      `json:"description"`
	Location    string                      `json:"location"`
	Items       []OpeningBalanceItemRequest `json:"items"`
}

type JournalFilter struct {
	StartDate     string `query:"start_date"`
	EndDate       string `query:"end_date"`
	Month         int    `query:"month"`
	Year          int    `query:"year"`
	Search        string `query:"search"`
	Location      string `query:"location"`
	CostCenter    string `query:"cost_center"`
	Shift         string `query:"shift"`          // "1", "2", "unclosed", atau kosong untuk semua
	Status        string `query:"status"`         // "checked", "unchecked", or empty for all (markpoint)
	JournalStatus string `query:"journal_status"` // "DRAFT", "POSTED", "VOIDED", or empty for all
	EntryType     string `query:"entry_type"`
	Source        string `query:"source"`     // "manual", "auto", atau kosong untuk semua
	AccountID     uint   `query:"account_id"` // Opsional: filter 1 akun tertentu untuk export Buku Besar
	Sheets        string `query:"sheets"`     // Opsional: daftar sheet dipisahkan koma (buku_harian,rekapitulasi,buku_besar,bagan_akun,piutang,laba_rugi,neraca)
	Page          int    `query:"page"`
	Limit         int    `query:"limit"`
}

// DTO untuk Rekapitulasi Jurnal (Neraca Saldo)
type AccountingRecapItem struct {
	AccountID   uint    `json:"account_id"`
	AccountCode string  `json:"account_code"`
	AccountName string  `json:"account_name"`
	AccountType string  `json:"account_type"`
	TotalDebet  float64 `json:"total_debet"`
	TotalKredit float64 `json:"total_kredit"`
}

type AccountingRecapResponse struct {
	StartDate   string                `json:"start_date"`
	EndDate     string                `json:"end_date"`
	Items       []AccountingRecapItem `json:"items"`
	TotalDebet  float64               `json:"total_debet"`
	TotalKredit float64               `json:"total_kredit"`
	Difference  float64               `json:"difference"`
	IsBalanced  bool                  `json:"is_balanced"`
}

// DTO untuk Buku Besar (General Ledger)
type LedgerTransactionItem struct {
	ID          uint      `json:"id"`
	Date        time.Time `json:"date"`
	EntryNumber string    `json:"entry_number"`
	Status      string    `json:"status"`
	Description string    `json:"description"`
	Reference   string    `json:"reference"`
	Shift       *uint     `json:"shift"`
	EntryType   string    `json:"entry_type"`
	IsManual    bool      `json:"is_manual"`
	SourceLabel string    `json:"source_label"`
	Location    string    `json:"location"`
	Debet       float64   `json:"debet"`
	Kredit      float64   `json:"kredit"`
	Balance     float64   `json:"balance"`
}

type LedgerAccountCard struct {
	AccountID       uint                    `json:"account_id"`
	AccountCode     string                  `json:"account_code"`
	AccountName     string                  `json:"account_name"`
	AccountType     string                  `json:"account_type"`
	NormalPosition  string                  `json:"normal_position"`
	StartingBalance float64                 `json:"starting_balance"`
	Transactions    []LedgerTransactionItem `json:"transactions"`
	TotalDebet      float64                 `json:"total_debet"`
	TotalKredit     float64                 `json:"total_kredit"`
	EndingBalance   float64                 `json:"ending_balance"`
}

// -------------------------------------------------------------
// DTO LAPORAN KEUANGAN KOMERSIAL (STANDAR SAK)
// -------------------------------------------------------------

type FinancialReportLine struct {
	AccountID            uint    `json:"account_id"`
	AccountCode          string  `json:"account_code"`
	AccountName          string  `json:"account_name"`
	AccountType          string  `json:"account_type"`
	AccountGroup         string  `json:"account_group"`
	NormalPosition       string  `json:"normal_position"`
	FiscalClassification string  `json:"fiscal_classification"`
	Amount               float64 `json:"amount"`
	CompareAmount        float64 `json:"compare_amount,omitempty"`
	Variance             float64 `json:"variance,omitempty"`
	VariancePercent      float64 `json:"variance_percent,omitempty"`
}

type FinancialReportSection struct {
	Key          string                `json:"key"`
	Title        string                `json:"title"`
	Lines        []FinancialReportLine `json:"lines"`
	Subtotal     float64               `json:"subtotal"`
	CompareTotal float64               `json:"compare_total,omitempty"`
	Variance     float64               `json:"variance,omitempty"`
}

// IncomeStatementResponse (Laporan Laba Rugi Komersial SAK)
type IncomeStatementResponse struct {
	StartDate              string                 `json:"start_date"`
	EndDate                string                 `json:"end_date"`
	CompareStartDate       string                 `json:"compare_start_date,omitempty"`
	CompareEndDate         string                 `json:"compare_end_date,omitempty"`
	HasComparison          bool                   `json:"has_comparison"`
	Location               string                 `json:"location"`
	CostCenter             string                 `json:"cost_center,omitempty"`
	Revenue                FinancialReportSection `json:"revenue"`
	COGS                   FinancialReportSection `json:"cogs"`
	GrossProfit            float64                `json:"gross_profit"`
	CompareGrossProfit     float64                `json:"compare_gross_profit,omitempty"`
	OperatingExpenses      FinancialReportSection `json:"operating_expenses"`
	OperatingProfit        float64                `json:"operating_profit"`
	CompareOperatingProfit float64                `json:"compare_operating_profit,omitempty"`
	TaxExpenses            FinancialReportSection `json:"tax_expenses"`
	NetProfit              float64                `json:"net_profit"`
	CompareNetProfit       float64                `json:"compare_net_profit,omitempty"`
	GrossMarginPct         float64                `json:"gross_margin_pct"`
	NetMarginPct           float64                `json:"net_margin_pct"`
}

// BalanceSheetResponse (Neraca Komersial SAK: Aset = Liabilitas + Ekuitas)
type BalanceSheetResponse struct {
	AsOfDate                  string                 `json:"as_of_date"`
	Location                  string                 `json:"location"`
	CostCenter                string                 `json:"cost_center,omitempty"`
	CurrentAssets             FinancialReportSection `json:"current_assets"`
	FixedAssets               FinancialReportSection `json:"fixed_assets"`
	OtherAssets               FinancialReportSection `json:"other_assets"`
	TotalAssets               float64                `json:"total_assets"`
	CurrentLiabilities        FinancialReportSection `json:"current_liabilities"`
	LongTermLiabilities       FinancialReportSection `json:"long_term_liabilities"`
	TotalLiabilities          float64                `json:"total_liabilities"`
	Equity                    FinancialReportSection `json:"equity"`
	CurrentYearEarnings       float64                `json:"current_year_earnings"`
	TotalEquity               float64                `json:"total_equity"`
	TotalLiabilitiesAndEquity float64                `json:"total_liabilities_and_equity"`
	Difference                float64                `json:"difference"`
	IsBalanced                bool                   `json:"is_balanced"`
}

// CashFlowResponse (Laporan Arus Kas: Operasi, Investasi, Pendanaan)
type CashFlowItem struct {
	Label  string  `json:"label"`
	Amount float64 `json:"amount"`
}

type CashFlowSection struct {
	Title    string         `json:"title"`
	Items    []CashFlowItem `json:"items"`
	Subtotal float64        `json:"subtotal"`
}

type CashFlowResponse struct {
	StartDate        string          `json:"start_date"`
	EndDate          string          `json:"end_date"`
	Location         string          `json:"location"`
	BeginningCash    float64         `json:"beginning_cash"`
	Operating        CashFlowSection `json:"operating"`
	Investing        CashFlowSection `json:"investing"`
	Financing        CashFlowSection `json:"financing"`
	NetCashChange    float64         `json:"net_cash_change"`
	EndingCash       float64         `json:"ending_cash"`
	ActualLedgerCash float64         `json:"actual_ledger_cash"`
	Reconciled       bool            `json:"reconciled"`
}

// EquityChangesResponse (Laporan Perubahan Ekuitas)
type EquityComponentSummary struct {
	AccountCode      string  `json:"account_code"`
	AccountName      string  `json:"account_name"`
	BeginningBalance float64 `json:"beginning_balance"`
	Additions        float64 `json:"additions"`
	Deductions       float64 `json:"deductions"`
	EndingBalance    float64 `json:"ending_balance"`
}

type EquityChangesResponse struct {
	StartDate        string                   `json:"start_date"`
	EndDate          string                   `json:"end_date"`
	Location         string                   `json:"location"`
	BeginningEquity  float64                  `json:"beginning_equity"`
	CapitalAdditions float64                  `json:"capital_additions"`
	DrawingsPrive    float64                  `json:"drawings_prive"`
	NetProfitPeriod  float64                  `json:"net_profit_period"`
	EndingEquity     float64                  `json:"ending_equity"`
	Components       []EquityComponentSummary `json:"components"`
}

// PiutangDagang (Buku Pembantu Piutang / Accounts Receivable)
type PiutangDagang struct {
	gorm.Model
	CustomerID    *uint     `json:"customer_id"`
	Customer      Customer  `gorm:"foreignKey:CustomerID" json:"customer"`
	CustomerName  string    `gorm:"size:150" json:"customer_name"`
	CustomerPhone string    `gorm:"size:50" json:"customer_phone"`
	SalesInvoice  string    `gorm:"size:100;index" json:"sales_invoice"`
	Tanggal       time.Time  `gorm:"index" json:"tanggal"`
	DueDate       *time.Time `gorm:"index" json:"due_date"`
	Location      string     `gorm:"size:100;index" json:"location"`
	SaldoAwal     float64    `gorm:"type:numeric(18,2);default:0" json:"saldo_awal"`
	Debet         float64   `gorm:"type:numeric(18,2);default:0" json:"debet"`  // Penambahan piutang (Total Penjualan)
	Kredit        float64   `gorm:"type:numeric(18,2);default:0" json:"kredit"` // Pembayaran / Pelunasan
	SaldoAkhir    float64   `gorm:"type:numeric(18,2);default:0" json:"saldo_akhir"`
	Keterangan    string    `gorm:"size:255" json:"keterangan"`
	Status        string    `gorm:"size:50" json:"status"`                // Belum Lunas, Lunas
	IsManual      bool      `gorm:"default:false;index" json:"is_manual"` // true = input manual akuntan (tidak dihapus saat sync), false = otomatis sistem
}

type PiutangDagangRequest struct {
	CustomerID    *uint   `json:"customer_id"`
	CustomerName  string  `json:"customer_name"`
	CustomerPhone string  `json:"customer_phone"`
	SalesInvoice  string  `json:"sales_invoice"`
	Tanggal       string  `json:"tanggal"`  // YYYY-MM-DD
	DueDate       string  `json:"due_date"` // YYYY-MM-DD (opsional)
	Location      string  `json:"location"`
	SaldoAwal     float64 `json:"saldo_awal"`
	Debet         float64 `json:"debet"`
	Kredit        float64 `json:"kredit"`
	Keterangan    string  `json:"keterangan"`
	Status        string  `json:"status"`
}

type PiutangFilter struct {
	StartDate string `query:"start_date"`
	EndDate   string `query:"end_date"`
	Search    string `query:"search"`
	Status    string `query:"status"`
	Source    string `query:"source"`   // "manual", "auto", atau kosong untuk semua
	GroupBy   string `query:"group_by"` // "phone" atau empty
	Page      int    `query:"page"`
	Limit     int    `query:"limit"`
}

// DTO untuk Ringkasan Sinkronisasi Akuntansi (Fase 1, 2, & 3)
type SyncAccountingSummary struct {
	DeletedJournals         int `json:"deleted_journals"`
	DeletedItems            int `json:"deleted_items"`
	DeletedPiutang          int `json:"deleted_piutang"`
	PreservedManualAccounts int `json:"preserved_manual_accounts"`
	PreservedManualJournals int `json:"preserved_manual_journals"`
	PreservedManualPiutang  int `json:"preserved_manual_piutang"`
	PreservedManualUtang    int `json:"preserved_manual_utang"`
	PreservedSystemJournals int `json:"preserved_system_journals"`
	AccountsCreated         int `json:"accounts_created"`
	TaxRatesEnsured         int `json:"tax_rates_ensured"`
	PeriodsEnsured          int `json:"periods_ensured"`
	SalesSynced             int `json:"sales_synced"`
	ReturSynced             int `json:"retur_synced"`
	PurchasesSynced         int `json:"purchases_synced"`
	ExpensesSynced          int `json:"expenses_synced"`
	PiutangSynced           int `json:"piutang_synced"`
	UtangSynced             int `json:"utang_synced"`
	OpnameSynced            int `json:"opname_synced"`
	TotalNewJournals        int `json:"total_new_journals"`
}

// SyncProgressEvent merepresentasikan progres real-time proses Sync-All Akuntansi (SSE stream).
type SyncProgressEvent struct {
	Step       int                    `json:"step"`
	TotalSteps int                    `json:"total_steps"`
	Percent    int                    `json:"percent"`
	Stage      string                 `json:"stage"`
	Message    string                 `json:"message"`
	Done       bool                   `json:"done"`
	Error      string                 `json:"error,omitempty"`
	Summary    *SyncAccountingSummary `json:"summary,omitempty"`
}
