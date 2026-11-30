package domain

import (
	"time"

	"gorm.io/gorm"
)

// ============================================================================
// FASE 3 — FISKAL, PERPAJAKAN, CORETAX DJP, & TUTUP BUKU (CLOSING)
// ============================================================================

// TaxContact menyimpan Master Kontak Pajak (Customer & Vendor) lengkap dengan NPWP/NIK & status PKP.
type TaxContact struct {
	gorm.Model
	ContactType string `gorm:"size:20;default:'CUSTOMER';index" json:"contact_type"` // CUSTOMER, VENDOR, BOTH
	Name        string `gorm:"size:180;not null;index" json:"name"`
	NPWP        string `gorm:"size:30;index" json:"npwp"` // 15 atau 16 digit (format baru Coretax)
	NIK         string `gorm:"size:30;index" json:"nik"`
	IsPKP       bool   `gorm:"default:false" json:"is_pkp"`
	Address     string `gorm:"size:255" json:"address"`
	Phone       string `gorm:"size:50" json:"phone"`
	Email       string `gorm:"size:120" json:"email"`
	Notes       string `gorm:"size:255" json:"notes"`
}

type TaxContactRequest struct {
	ContactType string `json:"contact_type"`
	Name        string `json:"name"`
	NPWP        string `json:"npwp"`
	NIK         string `json:"nik"`
	IsPKP       bool   `json:"is_pkp"`
	Address     string `json:"address"`
	Phone       string `json:"phone"`
	Email       string `json:"email"`
	Notes       string `json:"notes"`
}

// TaxRate menyimpan Master Tarif Pajak (PPN, PPh 21, PPh 22, PPh 23, PPh 4 ayat 2, PPh 25) beserta akun COA tujuannya.
type TaxRate struct {
	gorm.Model
	Code        string   `gorm:"uniqueIndex;size:40;not null" json:"code"` // PPN_11, PPH23_JASA, PPH4_2_UMKM, dll.
	Name        string   `gorm:"size:150;not null" json:"name"`
	TaxType     string   `gorm:"size:30;index;not null" json:"tax_type"` // PPN, PPH21, PPH22, PPH23, PPH4_2, PPH25
	RatePercent float64  `gorm:"type:numeric(8,4);default:0" json:"rate_percent"`
	AccountID   *uint    `gorm:"index" json:"account_id"`
	Account     *Account `gorm:"foreignKey:AccountID" json:"account,omitempty"`
	AccountCode string   `gorm:"size:20" json:"account_code"`
	ObjectCode  string   `gorm:"size:30" json:"object_code"` // Kode Objek Pajak DJP (misal 24-104-01)
	IsFinal     bool     `gorm:"default:false" json:"is_final"`
	IsActive    bool     `gorm:"default:true" json:"is_active"`
	Description string   `gorm:"size:255" json:"description"`
}

type TaxRateRequest struct {
	Code        string  `json:"code"`
	Name        string  `json:"name"`
	TaxType     string  `json:"tax_type"`
	RatePercent float64 `json:"rate_percent"`
	AccountID   *uint   `json:"account_id"`
	AccountCode string  `json:"account_code"`
	ObjectCode  string  `json:"object_code"`
	IsFinal     bool    `json:"is_final"`
	IsActive    *bool   `json:"is_active"`
	Description string  `json:"description"`
}

// ManualFiscalAdjustment menyimpan Koreksi Fiskal Manual terpisah dari jurnal komersial (tidak mengubah buku besar komersial).
type ManualFiscalAdjustment struct {
	gorm.Model
	FiscalYear     int      `gorm:"index;not null" json:"fiscal_year"`
	PeriodCode     string   `gorm:"size:20;index" json:"period_code"` // Opsional YYYY-MM
	AccountID      *uint    `gorm:"index" json:"account_id"`
	Account        *Account `gorm:"foreignKey:AccountID" json:"account,omitempty"`
	Description    string   `gorm:"size:255;not null" json:"description"`
	AdjustmentType string   `gorm:"size:20;not null;index" json:"adjustment_type"` // POSITIVE, NEGATIVE
	Category       string   `gorm:"size:20;default:'PERMANENT'" json:"category"`   // PERMANENT (Beda Tetap), TEMPORARY (Beda Waktu)
	Amount         float64  `gorm:"type:numeric(18,2);default:0" json:"amount"`
	Location       string   `gorm:"size:100;index" json:"location"`
	Notes          string   `gorm:"size:255" json:"notes"`
	CreatedBy      string   `gorm:"size:100" json:"created_by"`
}

type ManualFiscalAdjustmentRequest struct {
	FiscalYear     int     `json:"fiscal_year"`
	PeriodCode     string  `json:"period_code"`
	AccountID      *uint   `json:"account_id"`
	Description    string  `json:"description"`
	AdjustmentType string  `json:"adjustment_type"` // POSITIVE, NEGATIVE
	Category       string  `json:"category"`        // PERMANENT, TEMPORARY
	Amount         float64 `json:"amount"`
	Location       string  `json:"location"`
	Notes          string  `json:"notes"`
}

// TaxWithholdingRecord mencatat Faktur Pajak PPN (Masukan/Keluaran) dan Bukti Potong PPh (21/22/23/4 ayat 2)
// untuk Rekap Pajak Bulanan & ekspor Coretax DJP (CSV/XML).
type TaxWithholdingRecord struct {
	gorm.Model
	PeriodCode       string    `gorm:"size:20;index;not null" json:"period_code"` // YYYY-MM
	TxDate           time.Time `gorm:"index" json:"tx_date"`
	TaxType          string    `gorm:"size:30;index;not null" json:"tax_type"` // PPN_KELUARAN, PPN_MASUKAN, PPH21, PPH22, PPH23, PPH4_2
	DocumentNumber   string    `gorm:"size:100;index" json:"document_number"`  // No. Faktur Pajak / No. Bukti Potong
	TaxObjectCode    string    `gorm:"size:40" json:"tax_object_code"`         // Kode Objek Pajak / Kode Transaksi Faktur (010, 24-104-01, dll.)
	CounterpartyName string    `gorm:"size:180;not null" json:"counterparty_name"`
	CounterpartyNPWP string    `gorm:"size:30" json:"counterparty_npwp"`
	CounterpartyNIK  string    `gorm:"size:30" json:"counterparty_nik"`
	DPP              float64   `gorm:"type:numeric(18,2);default:0" json:"dpp"`
	TaxRatePercent   float64   `gorm:"type:numeric(8,4);default:0" json:"tax_rate_percent"`
	TaxAmount        float64   `gorm:"type:numeric(18,2);default:0" json:"tax_amount"`
	Reference        string    `gorm:"size:100" json:"reference"`
	Location         string    `gorm:"size:100;index" json:"location"`
	Status           string    `gorm:"size:20;default:'POSTED'" json:"status"` // DRAFT, POSTED, REPORTED
	Notes            string    `gorm:"size:255" json:"notes"`
	CreatedBy        string    `gorm:"size:100" json:"created_by"`
}

type TaxWithholdingRecordRequest struct {
	PeriodCode       string  `json:"period_code"`
	TxDate           string  `json:"tx_date"` // YYYY-MM-DD
	TaxType          string  `json:"tax_type"`
	DocumentNumber   string  `json:"document_number"`
	TaxObjectCode    string  `json:"tax_object_code"`
	CounterpartyName string  `json:"counterparty_name"`
	CounterpartyNPWP string  `json:"counterparty_npwp"`
	CounterpartyNIK  string  `json:"counterparty_nik"`
	DPP              float64 `json:"dpp"`
	TaxRatePercent   float64 `json:"tax_rate_percent"`
	TaxAmount        float64 `json:"tax_amount"` // Opsional: jika 0 dihitung otomatis DPP * Rate / 100
	Reference        string  `json:"reference"`
	Location         string  `json:"location"`
	Status           string  `json:"status"`
	Notes            string  `json:"notes"`
}

// ============================================================================
// DTO KERTAS KERJA REKONSILIASI FISKAL & ESTIMASI PPH BADAN
// ============================================================================

type FiscalReconciliationRow struct {
	AccountCode          string  `json:"account_code"`
	AccountName          string  `json:"account_name"`
	AccountType          string  `json:"account_type"` // REVENUE, EXPENSE, ADJUSTMENT
	FiscalClassification string  `json:"fiscal_classification"`
	Source               string  `json:"source"` // ACCOUNT, DEPRECIATION, MANUAL
	CommercialBalance    float64 `json:"commercial_balance"`
	PositiveCorrection   float64 `json:"positive_correction"`
	NegativeCorrection   float64 `json:"negative_correction"`
	FiscalBalance        float64 `json:"fiscal_balance"`
	Notes                string  `json:"notes,omitempty"`
}

type CorporateTaxEstimation struct {
	TaxScheme             string  `json:"tax_scheme"`   // UMKM_05, PASAL_31E, GENERAL_22
	SchemeLabel           string  `json:"scheme_label"` // Deskripsi singkat aturan tarif
	GrossRevenue          float64 `json:"gross_revenue"`
	CommercialProfit      float64 `json:"commercial_profit"`
	TotalPositiveCorr     float64 `json:"total_positive_correction"`
	TotalNegativeCorr     float64 `json:"total_negative_correction"`
	FiscalProfit          float64 `json:"fiscal_profit"`
	TaxableIncomeRounded  float64 `json:"taxable_income_rounded"` // Dibulatkan ke bawah ke ribuan penuh (Ps. 17(4) UU PPh)
	EffectiveRatePercent  float64 `json:"effective_rate_percent"`
	Facility31EPortion    float64 `json:"facility_31e_portion"`
	Facility31ETax        float64 `json:"facility_31e_tax"`
	NonFacilityPortion    float64 `json:"non_facility_portion"`
	NonFacilityTax        float64 `json:"non_facility_tax"`
	EstimatedIncomeTax    float64 `json:"estimated_income_tax"`
	TaxCreditsPPh22       float64 `json:"tax_credits_pph22"`
	TaxCreditsPPh23       float64 `json:"tax_credits_pph23"`
	TaxCreditsPPh25       float64 `json:"tax_credits_pph25"`
	TotalTaxCredits       float64 `json:"total_tax_credits"`
	NetTaxPayableOrRefund float64 `json:"net_tax_payable_or_refund"` // >0 PPh 29 Kurang Bayar, <0 PPh 28A Lebih Bayar
	Notes                 string  `json:"notes"`
}

type FiscalReconciliationResponse struct {
	FiscalYear              int                       `json:"fiscal_year"`
	StartDate               string                    `json:"start_date"`
	EndDate                 string                    `json:"end_date"`
	Location                string                    `json:"location"`
	CommercialRevenue       float64                   `json:"commercial_revenue"`
	CommercialCOGS          float64                   `json:"commercial_cogs"`
	CommercialExpense       float64                   `json:"commercial_expense"`
	CommercialProfit        float64                   `json:"commercial_profit"`
	DepreciationCommercial  float64                   `json:"depreciation_commercial"`
	DepreciationFiscal      float64                   `json:"depreciation_fiscal"`
	DepreciationDifference  float64                   `json:"depreciation_difference"`
	TotalPositiveCorrection float64                   `json:"total_positive_correction"`
	TotalNegativeCorrection float64                   `json:"total_negative_correction"`
	FiscalProfit            float64                   `json:"fiscal_profit"`
	Rows                    []FiscalReconciliationRow `json:"rows"`
	ManualAdjustments       []ManualFiscalAdjustment  `json:"manual_adjustments"`
	TaxEstimation           CorporateTaxEstimation    `json:"tax_estimation"`
}

// ============================================================================
// DTO REKAP PAJAK BULANAN (PPN & PPH)
// ============================================================================

type MonthlyTaxSummaryLine struct {
	TaxType      string  `json:"tax_type"`
	Label        string  `json:"label"`
	AccountCode  string  `json:"account_code"`
	GLAmount     float64 `json:"gl_amount"`
	RecordCount  int     `json:"record_count"`
	RecordDPP    float64 `json:"record_dpp"`
	RecordAmount float64 `json:"record_amount"`
}

type MonthlyTaxRecapResponse struct {
	PeriodCode      string                  `json:"period_code"`
	Location        string                  `json:"location"`
	PPNKeluaranGL   float64                 `json:"ppn_keluaran_gl"`
	PPNMasukanGL    float64                 `json:"ppn_masukan_gl"`
	PPNKeluaranRec  float64                 `json:"ppn_keluaran_records"`
	PPNMasukanRec   float64                 `json:"ppn_masukan_records"`
	PPNNetPayable   float64                 `json:"ppn_net_payable"` // >0 Kurang Bayar, <0 Lebih Bayar (Kompensasi)
	PPNStatus       string                  `json:"ppn_status"`      // KURANG_BAYAR, LEBIH_BAYAR, NIHIL
	TotalPPhBulanan float64                 `json:"total_pph_bulanan"`
	SummaryLines    []MonthlyTaxSummaryLine `json:"summary_lines"`
	Records         []TaxWithholdingRecord  `json:"records"`
}

// ============================================================================
// DTO TUTUP BUKU (CLOSING BULANAN & TAHUNAN)
// ============================================================================

type MonthlyClosingRequest struct {
	PeriodCode      string `json:"period_code"` // YYYY-MM
	RunDepreciation *bool  `json:"run_depreciation"`
	Notes           string `json:"notes"`
}

type MonthlyClosingResult struct {
	PeriodCode   string                     `json:"period_code"`
	Period       AccountingPeriod           `json:"period"`
	Depreciation *MonthlyDepreciationResult `json:"depreciation,omitempty"`
	Locked       bool                       `json:"locked"`
	Message      string                     `json:"message"`
}

type AnnualClosingRequest struct {
	FiscalYear     int    `json:"fiscal_year"`
	LockAllPeriods *bool  `json:"lock_all_periods"`
	Notes          string `json:"notes"`
}

type AnnualClosingResult struct {
	FiscalYear           int          `json:"fiscal_year"`
	TotalRevenueClosed   float64      `json:"total_revenue_closed"`
	TotalExpenseClosed   float64      `json:"total_expense_closed"`
	NetIncomeTransferred float64      `json:"net_income_transferred"`
	RetainedEarningsCode string       `json:"retained_earnings_code"`
	ClosingJournalID     uint         `json:"closing_journal_id"`
	ClosingJournalNumber string       `json:"closing_journal_number"`
	LockedPeriodsCount   int          `json:"locked_periods_count"`
	Journal              JournalEntry `json:"journal"`
	Message              string       `json:"message"`
}
