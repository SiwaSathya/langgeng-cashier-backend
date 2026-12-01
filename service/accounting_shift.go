package service

import (
	"backend-cashier/domain"
	"fmt"
	"strconv"
	"strings"

	"gorm.io/gorm"
)

// ResolveJournalSourceLabel mengembalikan label sumber transaksi jurnal yang jelas dan mudah dibaca tim akuntansi.
func ResolveJournalSourceLabel(entryType, entryNumber string, isManual bool) string {
	et := strings.ToUpper(strings.TrimSpace(entryType))
	en := strings.ToUpper(strings.TrimSpace(entryNumber))

	switch et {
	case "AUTO_SALES":
		return "Penjualan POS"
	case "AUTO_PELUNASAN":
		return "Pelunasan Piutang"
	case "AUTO_EXPENSE":
		return "Pengeluaran Kas"
	case "AUTO_PURCHASE":
		return "Pembelian Stok"
	case "AUTO_RETUR":
		return "Retur Penjualan"
	case "CASH_RECEIPT":
		return "Kas & Bank (Masuk)"
	case "CASH_PAYMENT":
		return "Kas & Bank (Keluar)"
	case "CASH_TRANSFER":
		return "Transfer Kas & Bank"
	case "AR_PAYMENT":
		return "Pelunasan Piutang (AR)"
	case "AP_PAYMENT":
		return "Pembayaran Utang (AP)"
	case "OPNAME_ADJUST":
		return "Stock Opname"
	case "DEPRECIATION":
		return "Penyusutan Aset"
	case "ASSET_DISPOSAL":
		return "Pelepasan Aset"
	case "OPENING_BALANCE":
		return "Saldo Awal"
	case "ADJUSTMENT":
		return "Jurnal Penyesuaian"
	case "REVERSING":
		return "Jurnal Pembalik (Void)"
	case "CLOSING":
		return "Tutup Buku"
	}

	switch {
	case strings.HasPrefix(en, "JV-SALES-"):
		return "Penjualan POS"
	case strings.HasPrefix(en, "JV-PELUNASAN-"):
		return "Pelunasan Piutang"
	case strings.HasPrefix(en, "JV-EXP-"):
		return "Pengeluaran Kas"
	case strings.HasPrefix(en, "JV-BUY-"):
		return "Pembelian Stok"
	case strings.HasPrefix(en, "JV-RETUR-"):
		return "Retur Penjualan"
	case strings.HasPrefix(en, "JV-CBR-"):
		return "Kas & Bank (Masuk)"
	case strings.HasPrefix(en, "JV-CBP-"):
		return "Kas & Bank (Keluar)"
	case strings.HasPrefix(en, "JV-CBT-"):
		return "Transfer Kas & Bank"
	case strings.HasPrefix(en, "JV-OPNAME-"):
		return "Stock Opname"
	case strings.HasPrefix(en, "JV-CLOSE-"):
		return "Tutup Buku"
	}

	if isManual {
		return "Jurnal Manual"
	}
	return "Sistem Akuntansi"
}

// FormatJournalShiftLabel memformat nilai shift untuk tampilan teks / Excel.
func FormatJournalShiftLabel(shift *uint, entryType, entryNumber string, isManual bool) string {
	if shift != nil && *shift > 0 {
		return fmt.Sprintf("Shift %d", *shift)
	}
	et := strings.ToUpper(strings.TrimSpace(entryType))
	en := strings.ToUpper(strings.TrimSpace(entryNumber))
	if et == "AUTO_SALES" || et == "AUTO_PELUNASAN" || et == "AUTO_EXPENSE" || et == "AUTO_RETUR" ||
		strings.HasPrefix(en, "JV-SALES-") || strings.HasPrefix(en, "JV-PELUNASAN-") || strings.HasPrefix(en, "JV-EXP-") || strings.HasPrefix(en, "JV-RETUR-") {
		return "Belum Tutup Shift"
	}
	if isManual {
		return "Non-Shift (Manual)"
	}
	return "Non-Shift"
}

func populateJournalSourceLabels(entries []domain.JournalEntry) {
	for i := range entries {
		entries[i].SourceLabel = ResolveJournalSourceLabel(entries[i].EntryType, entries[i].EntryNumber, entries[i].IsManual)
	}
}

func applyJournalShiftFilter(query *gorm.DB, shiftParam string) *gorm.DB {
	sVal := strings.ToLower(strings.TrimSpace(shiftParam))
	if sVal == "" || sVal == "all" || sVal == "semua" {
		return query
	}
	switch sVal {
	case "unclosed", "open", "belum", "none", "null", "0":
		return query.Where("journal_entries.shift IS NULL OR journal_entries.shift = 0")
	case "closed", "sudah":
		return query.Where("journal_entries.shift IS NOT NULL AND journal_entries.shift > 0")
	default:
		if n, err := strconv.Atoi(sVal); err == nil && n > 0 {
			return query.Where("journal_entries.shift = ?", n)
		}
	}
	return query
}

func lookupSalesShift(tx *gorm.DB, invoice string) *uint {
	if tx == nil || strings.TrimSpace(invoice) == "" {
		return nil
	}
	var res struct {
		Shift *uint `gorm:"column:shift"`
	}
	_ = tx.Table("sales").
		Select("MAX(shift) AS shift").
		Where("invoice = ? AND deleted_at IS NULL AND shift IS NOT NULL AND shift > 0", strings.TrimSpace(invoice)).
		Scan(&res).Error
	if res.Shift != nil && *res.Shift > 0 {
		v := *res.Shift
		return &v
	}
	return nil
}

func lookupPelunasanShift(tx *gorm.DB, invoice string) *uint {
	if tx == nil || strings.TrimSpace(invoice) == "" {
		return nil
	}
	var res struct {
		Shift *uint `gorm:"column:shift"`
	}
	_ = tx.Table("payment_methods").
		Select("MAX(payment_methods.shift) AS shift").
		Joins("JOIN sales ON sales.id = payment_methods.sales_id").
		Where("sales.invoice = ? AND sales.deleted_at IS NULL AND payment_methods.deleted_at IS NULL AND payment_methods.status = 'Pelunasan' AND payment_methods.shift IS NOT NULL AND payment_methods.shift > 0", strings.TrimSpace(invoice)).
		Scan(&res).Error
	if res.Shift != nil && *res.Shift > 0 {
		v := *res.Shift
		return &v
	}
	return lookupSalesShift(tx, invoice)
}

func lookupExpenseShift(tx *gorm.DB, expenseID uint) *uint {
	if tx == nil || expenseID == 0 {
		return nil
	}
	var res struct {
		Shift *uint `gorm:"column:shift"`
	}
	_ = tx.Table("expenses").
		Select("shift").
		Where("id = ? AND deleted_at IS NULL", expenseID).
		Scan(&res).Error
	if res.Shift != nil && *res.Shift > 0 {
		v := *res.Shift
		return &v
	}
	return nil
}

// SyncJournalShiftsFromSources menyelaraskan kolom journal_entries.shift dari sumber transaksi
// (sales, payment_methods, expenses) untuk seluruh jurnal otomatis sehingga data historis langsung akurat.
func (s *AccountingService) SyncJournalShiftsFromSources(optionalTx ...*gorm.DB) error {
	db := s.DB
	if len(optionalTx) > 0 && optionalTx[0] != nil {
		db = optionalTx[0]
	}
	if db == nil {
		return nil
	}

	// Pastikan kolom shift tersedia di journal_entries (aman jika migrasi tertunda)
	_ = db.Exec("ALTER TABLE journal_entries ADD COLUMN IF NOT EXISTS shift bigint DEFAULT NULL;").Error

	// 1. Jurnal Penjualan POS (JV-SALES-*) & Retur Penjualan (JV-RETUR-*) -> ambil shift dari tabel sales
	_ = db.Exec(`
		UPDATE journal_entries je
		SET shift = src.shift
		FROM (
			SELECT invoice, MAX(shift) AS shift
			FROM sales
			WHERE deleted_at IS NULL
			GROUP BY invoice
		) src
		WHERE je.deleted_at IS NULL
		  AND je.is_manual = false
		  AND (je.entry_number LIKE 'JV-SALES-%' OR je.entry_number LIKE 'JV-RETUR-%')
		  AND je.reference = src.invoice
		  AND je.shift IS DISTINCT FROM src.shift
	`).Error

	// 2. Jurnal Pelunasan Piutang (JV-PELUNASAN-*) -> prioritas shift dari payment_methods (status='Pelunasan'), fallback sales.shift
	_ = db.Exec(`
		UPDATE journal_entries je
		SET shift = src.shift
		FROM (
			SELECT s.invoice,
			       COALESCE(
			           MAX(CASE WHEN pm.status = 'Pelunasan' AND pm.deleted_at IS NULL THEN pm.shift END),
			           MAX(s.shift)
			       ) AS shift
			FROM sales s
			LEFT JOIN payment_methods pm ON pm.sales_id = s.id AND pm.deleted_at IS NULL
			WHERE s.deleted_at IS NULL
			GROUP BY s.invoice
		) src
		WHERE je.deleted_at IS NULL
		  AND je.is_manual = false
		  AND je.entry_number LIKE 'JV-PELUNASAN-%'
		  AND je.reference = src.invoice
		  AND je.shift IS DISTINCT FROM src.shift
	`).Error

	// 3. Jurnal Pengeluaran Operasional berbasis ID (JV-EXP-ID<id>-*) -> ambil shift langsung dari expenses.id
	_ = db.Exec(`
		UPDATE journal_entries je
		SET shift = e.shift
		FROM expenses e
		WHERE je.deleted_at IS NULL
		  AND je.is_manual = false
		  AND je.entry_number ~ '^JV-EXP-ID[0-9]+-'
		  AND e.deleted_at IS NULL
		  AND e.id = CAST(substring(je.entry_number from '^JV-EXP-ID([0-9]+)-') AS bigint)
		  AND je.shift IS DISTINCT FROM e.shift
	`).Error

	// 4. Jurnal Pengeluaran Operasional legacy (JV-EXP-* tanpa ID) -> cocokkan nota + lokasi + tanggal
	_ = db.Exec(`
		UPDATE journal_entries je
		SET shift = src.shift
		FROM (
			SELECT TRIM(COALESCE(NULLIF(nota, ''), 'EXP-' || id::text)) AS clean_nota,
			       COALESCE(NULLIF(TRIM(location), ''), 'Toko Utama') AS loc,
			       DATE(tanggal) AS tgl,
			       MAX(shift) AS shift
			FROM expenses
			WHERE deleted_at IS NULL
			GROUP BY 1, 2, 3
		) src
		WHERE je.deleted_at IS NULL
		  AND je.is_manual = false
		  AND je.entry_number LIKE 'JV-EXP-%'
		  AND je.entry_number NOT LIKE 'JV-EXP-ID%'
		  AND je.reference = src.clean_nota
		  AND COALESCE(NULLIF(TRIM(je.location), ''), 'Toko Utama') = src.loc
		  AND DATE(je.date) = src.tgl
		  AND je.shift IS DISTINCT FROM src.shift
	`).Error

	return nil
}

// EnsureJournalShiftsSynced menjalankan sinkronisasi backfill shift jurnal satu kali saat startup/pembacaan pertama.
func (s *AccountingService) EnsureJournalShiftsSynced() {
	if s == nil || s.DB == nil {
		return
	}
	s.shiftSyncOnce.Do(func() {
		_ = s.SyncJournalShiftsFromSources(s.DB)
	})
}

// SyncJournalShiftForInvoicesTx memperbarui shift pada jurnal Penjualan, Pelunasan, dan Retur untuk daftar invoice tertentu.
func SyncJournalShiftForInvoicesTx(tx *gorm.DB, invoices []string, shift *uint) error {
	if tx == nil || len(invoices) == 0 {
		return nil
	}
	if shift != nil && *shift > 0 {
		return tx.Exec(`
			UPDATE journal_entries
			SET shift = ?
			WHERE deleted_at IS NULL
			  AND is_manual = false
			  AND reference IN ?
			  AND (entry_number LIKE 'JV-SALES-%' OR entry_number LIKE 'JV-PELUNASAN-%' OR entry_number LIKE 'JV-RETUR-%')
		`, *shift, invoices).Error
	}
	return tx.Exec(`
		UPDATE journal_entries
		SET shift = NULL
		WHERE deleted_at IS NULL
		  AND is_manual = false
		  AND reference IN ?
		  AND (entry_number LIKE 'JV-SALES-%' OR entry_number LIKE 'JV-PELUNASAN-%' OR entry_number LIKE 'JV-RETUR-%')
	`, invoices).Error
}

// SyncJournalShiftForExpenseIDsTx memperbarui shift pada jurnal Pengeluaran Operasional berdasarkan daftar ID expense.
func SyncJournalShiftForExpenseIDsTx(tx *gorm.DB, expenseIDs []uint, shift *uint) error {
	if tx == nil || len(expenseIDs) == 0 {
		return nil
	}
	if shift != nil && *shift > 0 {
		return tx.Exec(`
			UPDATE journal_entries
			SET shift = ?
			WHERE deleted_at IS NULL
			  AND is_manual = false
			  AND entry_number ~ '^JV-EXP-ID[0-9]+-'
			  AND CAST(substring(entry_number from '^JV-EXP-ID([0-9]+)-') AS bigint) IN ?
		`, *shift, expenseIDs).Error
	}
	return tx.Exec(`
		UPDATE journal_entries
		SET shift = NULL
		WHERE deleted_at IS NULL
		  AND is_manual = false
		  AND entry_number ~ '^JV-EXP-ID[0-9]+-'
		  AND CAST(substring(entry_number from '^JV-EXP-ID([0-9]+)-') AS bigint) IN ?
	`, expenseIDs).Error
}
