package service

import (
	"backend-cashier/domain"
	"fmt"
	"math"
	"strings"
	"time"

	"gorm.io/gorm"
)

func (s *AccountingService) findOrRestoreAccount(tx *gorm.DB, code, name, accType, normalPos, desc string) domain.Account {
	var acc domain.Account
	if err := tx.Where("code = ? OR LOWER(name) = ?", code, strings.ToLower(name)).First(&acc).Error; err == nil && acc.ID > 0 {
		return acc
	}
	if err := tx.Unscoped().Where("code = ? OR LOWER(name) = ?", code, strings.ToLower(name)).First(&acc).Error; err == nil && acc.ID > 0 {
		if acc.DeletedAt.Valid {
			_ = tx.Unscoped().Model(&domain.Account{}).Where("id = ?", acc.ID).Update("deleted_at", nil).Error
		}
		return acc
	}
	acc = domain.Account{
		Code:           code,
		Name:           name,
		Type:           accType,
		NormalPosition: normalPos,
		Description:    desc,
	}
	_ = tx.Create(&acc).Error
	return acc
}

func (s *AccountingService) resolveRefundCreditAccount(tx *gorm.DB, refundMethod string) domain.Account {
	methodUpper := strings.ToUpper(strings.TrimSpace(refundMethod))
	switch {
	case strings.Contains(methodUpper, "BCA"):
		return s.findOrRestoreAccount(tx, "1102", "BCA", "ASSET", "DEBET", "Rekening Bank BCA")
	case strings.Contains(methodUpper, "BRI 4560"):
		return s.findOrRestoreAccount(tx, "1103", "BRI 4560", "ASSET", "DEBET", "Rekening Bank BRI 4560")
	case strings.Contains(methodUpper, "BRI"):
		return s.findOrRestoreAccount(tx, "1104", "BRI 5563", "ASSET", "DEBET", "Rekening Bank BRI 5563")
	case strings.Contains(methodUpper, "BNI"):
		return s.findOrRestoreAccount(tx, "1105", "BNI 3815", "ASSET", "DEBET", "Rekening Bank BNI 3815")
	case strings.Contains(methodUpper, "MANDIRI"):
		return s.findOrRestoreAccount(tx, "1106", "MANDIRI", "ASSET", "DEBET", "Rekening Bank Mandiri")
	default:
		return s.findOrRestoreAccount(tx, "1101", "KAS", "ASSET", "DEBET", "Kas Tunai Toko")
	}
}

// AutoPostReturJournal membukukan jurnal kontra retur penjualan yang selalu seimbang (Debet == Kredit):
//
//	Debet  4102 RETUR PENJUALAN (DPP)
//	Debet  2102 PPN KELUARAN    (PPN 11%)
//	Kredit 1107 PIUTANG DAGANG  (sebesar debtReduction, jika > 0)
//	Kredit 1101 KAS / Bank      (sebesar cashRefund, jika > 0)
func (s *AccountingService) AutoPostReturJournal(
	tx *gorm.DB,
	returID uint,
	invoice string,
	refundMethod string,
	refundAmount float64,
	cashRefund float64,
	debtReduction float64,
	date time.Time,
	location string,
) {
	if tx == nil {
		tx = s.DB
	}
	if tx == nil || returID == 0 || refundAmount <= 0 {
		return
	}

	entryNumber := fmt.Sprintf("JV-RETUR-%d", returID)
	var existing domain.JournalEntry
	if err := tx.Where("entry_number = ?", entryNumber).First(&existing).Error; err == nil && existing.ID > 0 {
		return
	}

	returAcc := s.findOrRestoreAccount(tx, "4102", "RETUR PENJUALAN", "REVENUE", "DEBET", "Retur Penjualan Barang Pelanggan (Kontra Pendapatan)")
	ppnAcc := s.findOrRestoreAccount(tx, "2102", "PPN KELUARAN", "LIABILITY", "KREDIT", "Pajak Pertambahan Nilai Keluaran 11%")
	if returAcc.ID == 0 {
		return
	}

	// Normalisasi agar total kredit pasti sama dengan refundAmount
	if debtReduction < 0 {
		debtReduction = 0
	}
	if cashRefund < 0 {
		cashRefund = 0
	}
	creditSum := debtReduction + cashRefund
	if math.Abs(creditSum-refundAmount) > 0.01 {
		cashRefund = math.Max(0, refundAmount-debtReduction)
	}

	dppRetur := math.Round(refundAmount / 1.11)
	ppnRetur := refundAmount - dppRetur

	items := []domain.JournalItem{
		{
			AccountID:   returAcc.ID,
			Description: fmt.Sprintf("Retur Penjualan Nota %s", invoice),
			Debet:       dppRetur,
			Kredit:      0,
		},
	}

	if ppnAcc.ID > 0 && ppnRetur > 0 {
		items = append(items, domain.JournalItem{
			AccountID:   ppnAcc.ID,
			Description: "Pengurangan PPN Keluaran (Retur 11%)",
			Debet:       ppnRetur,
			Kredit:      0,
		})
	} else {
		items[0].Debet = refundAmount
	}

	if debtReduction > 0 {
		piutangAcc := s.findOrRestoreAccount(tx, "1107", "PIUTANG DAGANG", "ASSET", "DEBET", "Piutang Usaha Pelanggan")
		if piutangAcc.ID > 0 {
			items = append(items, domain.JournalItem{
				AccountID:   piutangAcc.ID,
				Description: fmt.Sprintf("Pengurangan Piutang Nota %s (Retur)", invoice),
				Debet:       0,
				Kredit:      debtReduction,
			})
		} else {
			cashRefund += debtReduction
		}
	}

	if cashRefund > 0 {
		creditAcc := s.resolveRefundCreditAccount(tx, refundMethod)
		if creditAcc.ID == 0 {
			return
		}
		items = append(items, domain.JournalItem{
			AccountID:   creditAcc.ID,
			Description: fmt.Sprintf("Pengembalian Dana Retur (%s)", creditAcc.Name),
			Debet:       0,
			Kredit:      cashRefund,
		})
	}

	// Safety check balance
	var sumD, sumK float64
	for _, it := range items {
		sumD += it.Debet
		sumK += it.Kredit
	}
	if len(items) < 2 || math.Abs(sumD-sumK) > 0.01 {
		return
	}

	loc := NormalizeStockLocation(location)
	if date.IsZero() {
		date = time.Now()
	}

	entry := domain.JournalEntry{
		EntryNumber: entryNumber,
		Date:        date,
		Description: fmt.Sprintf("RETUR PENJUALAN #%d NOTA %s (%s)", returID, invoice, strings.TrimSpace(refundMethod)),
		Reference:   invoice,
		Location:    loc,
		Items:       items,
	}
	_ = tx.Create(&entry).Error
}

// ReverseReturJournal menghapus jurnal retur terkait saat retur dibatalkan atau nota asal dihapus.
func (s *AccountingService) ReverseReturJournal(tx *gorm.DB, returID uint) {
	if tx == nil {
		tx = s.DB
	}
	if tx == nil || returID == 0 {
		return
	}
	entryNumber := fmt.Sprintf("JV-RETUR-%d", returID)
	var entry domain.JournalEntry
	if err := tx.Where("entry_number = ?", entryNumber).First(&entry).Error; err == nil && entry.ID > 0 {
		_ = tx.Where("journal_entry_id = ?", entry.ID).Delete(&domain.JournalItem{}).Error
		_ = tx.Delete(&entry).Error
	}
}

// AutoAdjustPiutangOnRetur memotong saldo piutang pelanggan pada nota Bon/DP sebesar debtReduction.
func (s *AccountingService) AutoAdjustPiutangOnRetur(tx *gorm.DB, invoice string, debtReduction float64, reason string) {
	if tx == nil {
		tx = s.DB
	}
	if tx == nil || debtReduction <= 0 {
		return
	}
	cleanInv := strings.TrimSpace(invoice)
	if cleanInv == "" {
		return
	}

	var p domain.PiutangDagang
	if err := tx.Where("sales_invoice = ?", cleanInv).First(&p).Error; err != nil {
		return
	}

	p.Kredit += debtReduction
	p.SaldoAkhir = p.SaldoAwal + p.Debet - p.Kredit
	if p.SaldoAkhir <= 0.01 {
		p.SaldoAkhir = 0
		p.Status = "Lunas"
	}
	if strings.TrimSpace(reason) != "" {
		note := fmt.Sprintf(" | Potong Retur: Rp %.0f", debtReduction)
		if !strings.Contains(p.Keterangan, note) {
			p.Keterangan += note
		}
	}
	_ = tx.Save(&p).Error
}

// ReversePiutangOnReturCancel mengembalikan saldo piutang pelanggan apabila retur dibatalkan.
func (s *AccountingService) ReversePiutangOnReturCancel(tx *gorm.DB, invoice string, debtReduction float64) {
	if tx == nil {
		tx = s.DB
	}
	if tx == nil || debtReduction <= 0 {
		return
	}
	cleanInv := strings.TrimSpace(invoice)
	if cleanInv == "" {
		return
	}

	var p domain.PiutangDagang
	if err := tx.Where("sales_invoice = ?", cleanInv).First(&p).Error; err != nil {
		return
	}

	p.Kredit -= debtReduction
	if p.Kredit < 0 {
		p.Kredit = 0
	}
	p.SaldoAkhir = p.SaldoAwal + p.Debet - p.Kredit
	if p.SaldoAkhir > 0.01 {
		p.Status = "Belum Lunas"
	} else {
		p.SaldoAkhir = 0
		p.Status = "Lunas"
	}
	_ = tx.Save(&p).Error
}
