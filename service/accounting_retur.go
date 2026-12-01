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
	acc, _, _ := s.findOrCreateStandardAccount(tx, code, name, accType, normalPos, desc)
	return acc
}

func (s *AccountingService) resolveRefundCreditAccount(tx *gorm.DB, refundMethod string) domain.Account {
	acc, _ := s.resolveCashOrBankAccount(tx, refundMethod)
	return acc
}

// AutoPostReturJournal membukukan jurnal kontra retur penjualan yang selalu seimbang (Debet == Kredit):
//
//	Debet  4105 RETUR PENJUALAN (DPP)
//	Debet  2104 PPN KELUARAN    (PPN 11%)
//	Kredit 1102 PIUTANG DAGANG  (sebesar debtReduction, jika > 0)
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

	returAcc := s.findOrRestoreAccount(tx, "4105", "RETUR PENJUALAN", "REVENUE", "DEBET", "Retur Penjualan Barang Pelanggan (Kontra Pendapatan)")
	ppnAcc := s.findOrRestoreAccount(tx, "2104", "PPN KELUARAN", "LIABILITY", "KREDIT", "Pajak Pertambahan Nilai Keluaran 11%")
	if returAcc.ID == 0 {
		return
	}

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
	ppnRetur := roundMoney(refundAmount - dppRetur)
	loc := NormalizeStockLocation(location)

	items := []domain.JournalItem{
		{
			AccountID:   returAcc.ID,
			Description: fmt.Sprintf("Retur Penjualan Nota %s", invoice),
			Branch:      loc,
			Debet:       dppRetur,
			Kredit:      0,
		},
	}

	if ppnAcc.ID > 0 && ppnRetur > 0 {
		items = append(items, domain.JournalItem{
			AccountID:   ppnAcc.ID,
			Description: "Pengurangan PPN Keluaran (Retur 11%)",
			Branch:      loc,
			Debet:       ppnRetur,
			Kredit:      0,
		})
	} else {
		items[0].Debet = roundMoney(refundAmount)
	}

	if debtReduction > 0 {
		piutangAcc := s.findOrRestoreAccount(tx, "1102", "PIUTANG DAGANG", "ASSET", "DEBET", "Piutang Usaha Pelanggan")
		if piutangAcc.ID > 0 {
			items = append(items, domain.JournalItem{
				AccountID:   piutangAcc.ID,
				Description: fmt.Sprintf("Pengurangan Piutang Nota %s (Retur)", invoice),
				Branch:      loc,
				Debet:       0,
				Kredit:      roundMoney(debtReduction),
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
			Branch:      loc,
			Debet:       0,
			Kredit:      roundMoney(cashRefund),
		})
	}

	var sumD, sumK float64
	for _, it := range items {
		sumD += it.Debet
		sumK += it.Kredit
	}
	if len(items) < 2 || math.Abs(sumD-sumK) > 0.01 {
		return
	}

	if date.IsZero() {
		date = time.Now()
	}

	retShift := lookupSalesShift(tx, invoice)
	now := time.Now()
	entry := domain.JournalEntry{
		EntryNumber: entryNumber,
		Date:        date,
		Description: fmt.Sprintf("RETUR PENJUALAN #%d NOTA %s (%s)", returID, invoice, strings.TrimSpace(refundMethod)),
		Reference:   invoice,
		Location:    loc,
		Shift:       retShift,
		Status:      "POSTED",
		EntryType:   "AUTO_RETUR",
		IsManual:    false,
		CreatedBy:   "SYSTEM",
		PostedBy:    "SYSTEM",
		PostedAt:    &now,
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

	p.Kredit = roundMoney(p.Kredit + debtReduction)
	p.SaldoAkhir = roundMoney(p.SaldoAwal + p.Debet - p.Kredit)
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

	p.Kredit = roundMoney(p.Kredit - debtReduction)
	if p.Kredit < 0 {
		p.Kredit = 0
	}
	p.SaldoAkhir = roundMoney(p.SaldoAwal + p.Debet - p.Kredit)
	if p.SaldoAkhir > 0.01 {
		p.Status = "Belum Lunas"
	} else {
		p.SaldoAkhir = 0
		p.Status = "Lunas"
	}
	_ = tx.Save(&p).Error
}
