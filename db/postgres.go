package db

import (
	"backend-cashier/domain"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"github.com/pandeptwidyaop/golog"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

type PostgresDatabase struct {
	DB *gorm.DB
}

var Postgres PostgresDatabase

func New() {
	var e error
	dsn := fmt.Sprintf(
		"host=%s user=%s password=%s dbname=%s port=%s sslmode=disable TimeZone=Asia/Makassar",
		os.Getenv("DB_HOST"),
		os.Getenv("DB_USER"),
		os.Getenv("DB_PASSWORD"),
		os.Getenv("DB_DATABASE"),
		os.Getenv("DB_PORT"),
	)

	db, e := gorm.Open(postgres.Open(dsn), &gorm.Config{})

	if e != nil {
		golog.Slack.Error("Failed to connect to database", e)
		log.Printf("[Database] Gagal terhubung ke PostgreSQL %s:%s/%s", os.Getenv("DB_HOST"), os.Getenv("DB_PORT"), os.Getenv("DB_DATABASE"))
		log.Fatal(e)
	}

	// Konfigurasi Connection Pool untuk Efisiensi Memori DB & Penghematan Biaya
	sqlDB, errSql := db.DB()
	if errSql == nil {
		sqlDB.SetMaxOpenConns(25)                  // Batas maksimum 25 koneksi terbuka (mencegah DB RAM meledak)
		sqlDB.SetMaxIdleConns(5)                   // 5 koneksi standby siap pakai
		sqlDB.SetConnMaxLifetime(15 * time.Minute) // Daur ulang koneksi berkala setiap 15 menit
		sqlDB.SetConnMaxIdleTime(5 * time.Minute)  // Tutup koneksi idle jika tidak dipakai selama 5 menit
	}

	Postgres = PostgresDatabase{
		DB: db,
	}

	_ = db.Exec("ALTER TABLE payment_methods ADD COLUMN IF NOT EXISTS shift bigint DEFAULT NULL;")

	// =========================================================================
	// MIGRASI NON-DESTRUKTIF AKUNTANSI FASE 1 (AMAN DI PRODUCTION WALAU AUTO_MIGRATE=false)
	// =========================================================================
	// 1. Flag is_manual + hierarki COA + klasifikasi fiskal + arus kas
	_ = db.Exec("ALTER TABLE accounts ADD COLUMN IF NOT EXISTS is_manual boolean NOT NULL DEFAULT false;")
	_ = db.Exec("ALTER TABLE accounts ADD COLUMN IF NOT EXISTS parent_id bigint DEFAULT NULL;")
	_ = db.Exec("ALTER TABLE accounts ADD COLUMN IF NOT EXISTS is_header boolean NOT NULL DEFAULT false;")
	_ = db.Exec("ALTER TABLE accounts ADD COLUMN IF NOT EXISTS level integer NOT NULL DEFAULT 2;")
	_ = db.Exec("ALTER TABLE accounts ADD COLUMN IF NOT EXISTS account_group varchar(50) NOT NULL DEFAULT '';")
	_ = db.Exec("ALTER TABLE accounts ADD COLUMN IF NOT EXISTS fiscal_classification varchar(30) NOT NULL DEFAULT 'DEDUCTIBLE';")
	_ = db.Exec("ALTER TABLE accounts ADD COLUMN IF NOT EXISTS cash_flow_category varchar(30) NOT NULL DEFAULT 'OPERATING';")
	_ = db.Exec("ALTER TABLE accounts ADD COLUMN IF NOT EXISTS is_active boolean NOT NULL DEFAULT true;")

	// 2. Status Draft/Posted/Voided, EntryType, CostCenter, Reversing Links & Audit Fields pada journal_entries
	_ = db.Exec("ALTER TABLE journal_entries ADD COLUMN IF NOT EXISTS is_manual boolean NOT NULL DEFAULT false;")
	_ = db.Exec("ALTER TABLE journal_entries ADD COLUMN IF NOT EXISTS cost_center varchar(100) NOT NULL DEFAULT '';")
	_ = db.Exec("ALTER TABLE journal_entries ADD COLUMN IF NOT EXISTS status varchar(20) NOT NULL DEFAULT 'POSTED';")
	_ = db.Exec("ALTER TABLE journal_entries ADD COLUMN IF NOT EXISTS entry_type varchar(30) NOT NULL DEFAULT 'GENERAL';")
	_ = db.Exec("ALTER TABLE journal_entries ADD COLUMN IF NOT EXISTS reversed_from_id bigint DEFAULT NULL;")
	_ = db.Exec("ALTER TABLE journal_entries ADD COLUMN IF NOT EXISTS reversing_entry_id bigint DEFAULT NULL;")
	_ = db.Exec("ALTER TABLE journal_entries ADD COLUMN IF NOT EXISTS void_reason varchar(255) NOT NULL DEFAULT '';")
	_ = db.Exec("ALTER TABLE journal_entries ADD COLUMN IF NOT EXISTS created_by varchar(100) NOT NULL DEFAULT '';")
	_ = db.Exec("ALTER TABLE journal_entries ADD COLUMN IF NOT EXISTS updated_by varchar(100) NOT NULL DEFAULT '';")
	_ = db.Exec("ALTER TABLE journal_entries ADD COLUMN IF NOT EXISTS posted_by varchar(100) NOT NULL DEFAULT '';")
	_ = db.Exec("ALTER TABLE journal_entries ADD COLUMN IF NOT EXISTS posted_at timestamptz DEFAULT NULL;")
	_ = db.Exec("ALTER TABLE journal_entries ADD COLUMN IF NOT EXISTS voided_by varchar(100) NOT NULL DEFAULT '';")
	_ = db.Exec("ALTER TABLE journal_entries ADD COLUMN IF NOT EXISTS voided_at timestamptz DEFAULT NULL;")

	// 3. Branch & CostCenter per baris jurnal
	_ = db.Exec("ALTER TABLE journal_items ADD COLUMN IF NOT EXISTS branch varchar(100) NOT NULL DEFAULT '';")
	_ = db.Exec("ALTER TABLE journal_items ADD COLUMN IF NOT EXISTS cost_center varchar(100) NOT NULL DEFAULT '';")

	// 4. Flag is_manual, due_date & location pada piutang_dagangs
	_ = db.Exec("ALTER TABLE piutang_dagangs ADD COLUMN IF NOT EXISTS is_manual boolean NOT NULL DEFAULT false;")
	_ = db.Exec("ALTER TABLE piutang_dagangs ADD COLUMN IF NOT EXISTS due_date timestamptz DEFAULT NULL;")
	_ = db.Exec("ALTER TABLE piutang_dagangs ADD COLUMN IF NOT EXISTS location varchar(100) NOT NULL DEFAULT '';")

	// 5. Upgrade presisi nominal ke NUMERIC(18,2) secara aman (mencegah floating-point rounding error di DB)
	_ = db.Exec("ALTER TABLE accounts ALTER COLUMN initial_balance TYPE NUMERIC(18,2) USING COALESCE(initial_balance, 0)::NUMERIC(18,2);")
	_ = db.Exec("ALTER TABLE journal_items ALTER COLUMN debet TYPE NUMERIC(18,2) USING COALESCE(debet, 0)::NUMERIC(18,2);")
	_ = db.Exec("ALTER TABLE journal_items ALTER COLUMN kredit TYPE NUMERIC(18,2) USING COALESCE(kredit, 0)::NUMERIC(18,2);")
	_ = db.Exec("ALTER TABLE piutang_dagangs ALTER COLUMN saldo_awal TYPE NUMERIC(18,2) USING COALESCE(saldo_awal, 0)::NUMERIC(18,2);")
	_ = db.Exec("ALTER TABLE piutang_dagangs ALTER COLUMN debet TYPE NUMERIC(18,2) USING COALESCE(debet, 0)::NUMERIC(18,2);")
	_ = db.Exec("ALTER TABLE piutang_dagangs ALTER COLUMN kredit TYPE NUMERIC(18,2) USING COALESCE(kredit, 0)::NUMERIC(18,2);")
	_ = db.Exec("ALTER TABLE piutang_dagangs ALTER COLUMN saldo_akhir TYPE NUMERIC(18,2) USING COALESCE(saldo_akhir, 0)::NUMERIC(18,2);")

	// 6. Pastikan tabel Fase 1, Fase 2 & Approval selalu tersedia di production maupun dev (non-destruktif)
	_ = db.AutoMigrate(
		&domain.AccountingSetting{},
		&domain.AccountingPeriod{},
		&domain.AccountingAuditLog{},
		&domain.CashBankTransaction{},
		&domain.BankReconciliation{},
		&domain.BankStatementLine{},
		&domain.UtangDagang{},
		&domain.FixedAsset{},
		&domain.AssetDepreciationLog{},
		&domain.TaxContact{},
		&domain.TaxRate{},
		&domain.ManualFiscalAdjustment{},
		&domain.TaxWithholdingRecord{},
		&domain.ExpenseDeleteRequest{},
	)

	// 7. Backfill aman untuk data historis
	_ = db.Exec("UPDATE journal_entries SET status = 'POSTED' WHERE status IS NULL OR TRIM(status) = '';")
	_ = db.Exec(`
		UPDATE journal_entries
		SET is_manual = true
		WHERE is_manual = false
		  AND entry_number NOT LIKE 'JV-SALES-%'
		  AND entry_number NOT LIKE 'JV-PELUNASAN-%'
		  AND entry_number NOT LIKE 'JV-BUY-%'
		  AND entry_number NOT LIKE 'JV-EXP-%'
		  AND entry_number NOT LIKE 'JV-RETUR-%';
	`)
	_ = db.Exec(`
		UPDATE piutang_dagangs
		SET is_manual = true
		WHERE is_manual = false
		  AND (
			COALESCE(TRIM(sales_invoice), '') = ''
			OR sales_invoice NOT IN (SELECT DISTINCT invoice FROM sales WHERE deleted_at IS NULL AND COALESCE(invoice, '') <> '')
		  );
	`)

	envVal := strings.ToLower(strings.TrimSpace(os.Getenv("ENV")))
	autoMigrateVal := strings.ToLower(strings.TrimSpace(os.Getenv("AUTO_MIGRATE")))
	if envVal == "development" || envVal == "" || autoMigrateVal == "true" || autoMigrateVal == "1" {
		log.Println("[Database] Memulai GORM AutoMigrate tabel...")
		RegisterTableToMigrate(db)
		log.Println("[Database] GORM AutoMigrate selesai dengan sukses!")
	}
}

func RegisterTableToMigrate(db *gorm.DB) {
	e := db.AutoMigrate(
		&domain.User{},
		&domain.Brand{},
		&domain.Category{},
		&domain.Supplier{},
		&domain.Product{},
		&domain.Cashier{},
		&domain.PaymentType{},
		&domain.SalesRecap{},
		&domain.Purchase{},
		&domain.Expense{},
		&domain.Customer{},
		&domain.Sales{},
		&domain.Retur{},
		&domain.Attendance{},
		&domain.Account{},
		&domain.AccountingSetting{},
		&domain.AccountingPeriod{},
		&domain.AccountingAuditLog{},
		&domain.JournalEntry{},
		&domain.JournalItem{},
		&domain.PiutangDagang{},
		&domain.UtangDagang{},
		&domain.CashBankTransaction{},
		&domain.BankReconciliation{},
		&domain.BankStatementLine{},
		&domain.FixedAsset{},
		&domain.AssetDepreciationLog{},
		&domain.PaymentMethod{},
		&domain.ProductStock{},
		&domain.ProductImage{},
		&domain.StockMovement{},
		&domain.StockOpname{},
		&domain.StockOpnameItem{},
		&domain.UserActivityLog{},
		&domain.RevokedToken{},
		&domain.ProductEditRequest{},
		&domain.SalesDeleteRequest{},
		&domain.ExpenseDeleteRequest{},
	)

	if e != nil {
		golog.Slack.Error("Failed to run migration", e)
		log.Fatal(e)
	}

	// Backfill aman untuk data retur historis agar tetap berstatus Approved dan qty_retur valid
	_ = db.Exec("UPDATE returs SET approval_status = 'Approved' WHERE approval_status IS NULL OR approval_status = '';")
	_ = db.Exec("UPDATE returs SET qty_retur = 1 WHERE qty_retur IS NULL OR qty_retur <= 0;")

	// Backfill aman untuk Stock Opname yang sudah Completed & sesi Draft yang sedang berlangsung saat deploy:
	// Memastikan progres item yang sudah pernah dihitung tim SO sebelum deploy tetap terbaca sebagai is_counted = true
	_ = db.Exec(`
		UPDATE stock_opname_items soi
		SET is_counted = true, counted_at = COALESCE(soi.counted_at, soi.updated_at)
		FROM stock_opnames so
		WHERE soi.stock_opname_id = so.id
		  AND so.status = 'Completed'
		  AND soi.is_counted = false
		  AND soi.skipped = false;
	`)
	_ = db.Exec(`
		UPDATE stock_opname_items
		SET is_counted = true, counted_at = COALESCE(counted_at, updated_at)
		WHERE is_counted = false
		  AND (
			updated_at > created_at + INTERVAL '2 seconds'
			OR ABS(discrepancy_qty) > 0.0001
			OR COALESCE(photo_url, '') <> ''
			OR COALESCE(notes, '') <> ''
			OR (COALESCE(reason, '') <> '' AND reason <> 'Cocok')
		  );
	`)
	_ = db.Exec(`
		UPDATE stock_opnames so
		SET total_counted = COALESCE((
			SELECT COUNT(*) FROM stock_opname_items soi
			WHERE soi.stock_opname_id = so.id AND soi.deleted_at IS NULL AND soi.is_counted = true
		), 0);
	`)
}
