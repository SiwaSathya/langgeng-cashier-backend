package service

import (
	"backend-cashier/domain"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// ============================================================================
// FASE 2.1 — KAS & BANK (PENERIMAAN, PENGELUARAN, TRANSFER ANTAR KAS/BANK)
// ============================================================================

func (s *AccountingService) GetCashBankTransactions(txType, startDate, endDate, location string, limit int) ([]domain.CashBankTransaction, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	q := s.DB.Model(&domain.CashBankTransaction{}).
		Preload("CashAccount").
		Preload("CounterAccount").
		Preload("JournalEntry")

	if strings.TrimSpace(txType) != "" {
		q = q.Where("UPPER(tx_type) = ?", strings.ToUpper(strings.TrimSpace(txType)))
	}
	if strings.TrimSpace(startDate) != "" && strings.TrimSpace(endDate) != "" {
		q = q.Where("date BETWEEN ? AND ?", startDate+" 00:00:00", endDate+" 23:59:59")
	}
	if strings.TrimSpace(location) != "" && !strings.EqualFold(strings.TrimSpace(location), "Semua Toko") {
		q = q.Where("location = ?", strings.TrimSpace(location))
	}

	var list []domain.CashBankTransaction
	err := q.Order("date desc, id desc").Limit(limit).Find(&list).Error
	return list, err
}

func (s *AccountingService) CreateCashBankTransaction(req domain.CreateCashBankRequest, actor domain.AccountingActor) (*domain.CashBankTransaction, error) {
	txType := strings.ToUpper(strings.TrimSpace(req.TxType))
	if txType != "RECEIPT" && txType != "PAYMENT" && txType != "TRANSFER" {
		return nil, errors.New("tipe transaksi kas/bank harus RECEIPT, PAYMENT, atau TRANSFER")
	}
	amount := roundMoney(req.Amount)
	if amount <= 0 {
		return nil, errors.New("nominal transaksi kas/bank harus lebih dari 0")
	}
	if req.CashAccountID == 0 || req.CounterAccountID == 0 {
		return nil, errors.New("akun kas/bank dan akun lawan wajib dipilih")
	}
	if req.CashAccountID == req.CounterAccountID {
		return nil, errors.New("akun sumber dan akun tujuan/lawan tidak boleh sama")
	}

	txDate := time.Now()
	if strings.TrimSpace(req.Date) != "" {
		parsed, err := time.Parse("2006-01-02", strings.TrimSpace(req.Date))
		if err != nil {
			return nil, errors.New("format tanggal tidak valid (gunakan YYYY-MM-DD)")
		}
		txDate = parsed
	}

	loc := strings.TrimSpace(req.Location)
	if loc == "" || strings.EqualFold(loc, "Semua Toko") {
		loc = "Toko Utama"
	}
	cc := strings.TrimSpace(req.CostCenter)
	desc := strings.TrimSpace(req.Description)
	if desc == "" {
		switch txType {
		case "RECEIPT":
			desc = "Penerimaan Kas / Bank"
		case "PAYMENT":
			desc = "Pengeluaran Kas / Bank"
		case "TRANSFER":
			desc = "Transfer Antar Kas / Bank"
		}
	}

	a := resolveActor(actor)
	var created domain.CashBankTransaction

	err := s.DB.Transaction(func(tx *gorm.DB) error {
		if err := s.EnsureDateInOpenPeriod(tx, txDate); err != nil {
			return err
		}

		var cashAcc, counterAcc domain.Account
		if err := tx.First(&cashAcc, req.CashAccountID).Error; err != nil {
			return errors.New("akun kas/bank utama tidak ditemukan")
		}
		if err := tx.First(&counterAcc, req.CounterAccountID).Error; err != nil {
			return errors.New("akun lawan/tujuan tidak ditemukan")
		}
		if cashAcc.IsHeader || counterAcc.IsHeader {
			return errors.New("akun Header/Grup tidak boleh digunakan pada transaksi kas/bank")
		}
		if !isCashOrBankAccount(cashAcc) {
			return fmt.Errorf("akun '%s - %s' bukan akun Kas/Bank", cashAcc.Code, cashAcc.Name)
		}
		if txType == "TRANSFER" && !isCashOrBankAccount(counterAcc) {
			return fmt.Errorf("pada Transfer Antar Kas/Bank, akun tujuan '%s - %s' juga harus berupa akun Kas/Bank", counterAcc.Code, counterAcc.Name)
		}

		uid := strings.ToUpper(strings.ReplaceAll(uuid.New().String(), "-", "")[:6])
		prefix := "CBR"
		entryType := "CASH_RECEIPT"
		if txType == "PAYMENT" {
			prefix = "CBP"
			entryType = "CASH_PAYMENT"
		} else if txType == "TRANSFER" {
			prefix = "CBT"
			entryType = "CASH_TRANSFER"
		}
		txNumber := fmt.Sprintf("%s-%s-%s", prefix, txDate.Format("20060102"), uid)
		ref := strings.TrimSpace(req.Reference)
		if ref == "" {
			ref = txNumber
		}

		// Susun baris jurnal otomatis seimbang
		var items []domain.JournalItem
		switch txType {
		case "RECEIPT":
			// Debet Kas/Bank, Kredit Akun Lawan (Pendapatan/Piutang/Modal)
			items = []domain.JournalItem{
				{AccountID: cashAcc.ID, Description: desc, Branch: loc, CostCenter: cc, Debet: amount, Kredit: 0},
				{AccountID: counterAcc.ID, Description: desc, Branch: loc, CostCenter: cc, Debet: 0, Kredit: amount},
			}
		case "PAYMENT":
			// Debet Akun Lawan (Biaya/Utang/Aset), Kredit Kas/Bank
			items = []domain.JournalItem{
				{AccountID: counterAcc.ID, Description: desc, Branch: loc, CostCenter: cc, Debet: amount, Kredit: 0},
				{AccountID: cashAcc.ID, Description: desc, Branch: loc, CostCenter: cc, Debet: 0, Kredit: amount},
			}
		case "TRANSFER":
			// Debet Akun Bank Tujuan (CounterAccount), Kredit Akun Kas/Bank Sumber (CashAccount)
			items = []domain.JournalItem{
				{AccountID: counterAcc.ID, Description: fmt.Sprintf("Transfer masuk dari %s — %s", cashAcc.Name, desc), Branch: loc, CostCenter: cc, Debet: amount, Kredit: 0},
				{AccountID: cashAcc.ID, Description: fmt.Sprintf("Transfer keluar ke %s — %s", counterAcc.Name, desc), Branch: loc, CostCenter: cc, Debet: 0, Kredit: amount},
			}
		}

		now := time.Now()
		journal := domain.JournalEntry{
			EntryNumber: "JV-" + txNumber,
			Date:        txDate,
			Description: desc,
			Reference:   ref,
			Location:    loc,
			CostCenter:  cc,
			Status:      "POSTED",
			EntryType:   entryType,
			IsManual:    true,
			CreatedBy:   a.Name,
			UpdatedBy:   a.Name,
			PostedBy:    a.Name,
			PostedAt:    &now,
			Items:       items,
		}
		if err := tx.Create(&journal).Error; err != nil {
			return err
		}

		jID := journal.ID
		created = domain.CashBankTransaction{
			TxNumber:         txNumber,
			Date:             txDate,
			TxType:           txType,
			CashAccountID:    cashAcc.ID,
			CounterAccountID: counterAcc.ID,
			Amount:           amount,
			Description:      desc,
			Reference:        ref,
			Location:         loc,
			CostCenter:       cc,
			Status:           "POSTED",
			JournalEntryID:   &jID,
			CreatedBy:        a.Name,
		}
		if err := tx.Create(&created).Error; err != nil {
			return err
		}

		s.RecordAuditLog(tx, a, "CASH_BANK", txNumber, "CREATE", fmt.Sprintf("%s %s sebesar Rp %.2f (%s <-> %s)", txType, txNumber, amount, cashAcc.Name, counterAcc.Name), map[string]interface{}{
			"cash_bank_id": created.ID,
			"journal_id":   journal.ID,
			"amount":       amount,
		})
		return nil
	})
	if err != nil {
		return nil, err
	}

	s.DB.Preload("CashAccount").Preload("CounterAccount").Preload("JournalEntry").First(&created, created.ID)
	return &created, nil
}

func (s *AccountingService) VoidCashBankTransaction(id uint, reason string, actor domain.AccountingActor) (*domain.CashBankTransaction, error) {
	cleanReason := strings.TrimSpace(reason)
	if cleanReason == "" {
		return nil, errors.New("alasan pembatalan transaksi kas/bank wajib diisi")
	}
	a := resolveActor(actor)

	var cb domain.CashBankTransaction
	if err := s.DB.First(&cb, id).Error; err != nil {
		return nil, errors.New("transaksi kas/bank tidak ditemukan")
	}
	if strings.EqualFold(cb.Status, "VOIDED") {
		return nil, errors.New("transaksi kas/bank ini sudah dibatalkan (VOIDED)")
	}

	if cb.JournalEntryID != nil && *cb.JournalEntryID > 0 {
		if _, _, err := s.VoidJournalEntry(*cb.JournalEntryID, domain.VoidJournalRequest{Reason: cleanReason}, a); err != nil {
			return nil, err
		}
	}

	cb.Status = "VOIDED"
	cb.VoidedBy = a.Name
	cb.VoidReason = cleanReason
	if err := s.DB.Save(&cb).Error; err != nil {
		return nil, err
	}
	s.RecordAuditLog(s.DB, a, "CASH_BANK", cb.TxNumber, "VOID", fmt.Sprintf("Membatalkan transaksi kas/bank %s: %s", cb.TxNumber, cleanReason), nil)

	s.DB.Preload("CashAccount").Preload("CounterAccount").Preload("JournalEntry").First(&cb, cb.ID)
	return &cb, nil
}

// ============================================================================
// FASE 2.2 — REKONSILIASI BANK (BANK RECONCILIATION)
// ============================================================================

func (s *AccountingService) GetBankReconciliations(accountID uint) ([]domain.BankReconciliation, error) {
	q := s.DB.Model(&domain.BankReconciliation{}).Preload("Account")
	if accountID > 0 {
		q = q.Where("account_id = ?", accountID)
	}
	var list []domain.BankReconciliation
	err := q.Order("statement_date desc, id desc").Limit(50).Find(&list).Error
	return list, err
}

func (s *AccountingService) CreateBankReconciliation(req domain.CreateBankReconciliationRequest, actor domain.AccountingActor) (*domain.BankReconciliationDetailResponse, error) {
	if req.AccountID == 0 {
		return nil, errors.New("akun bank wajib dipilih")
	}
	stmtDate := time.Now()
	if strings.TrimSpace(req.StatementDate) != "" {
		parsed, err := time.Parse("2006-01-02", strings.TrimSpace(req.StatementDate))
		if err != nil {
			return nil, errors.New("format tanggal rekening koran tidak valid (gunakan YYYY-MM-DD)")
		}
		stmtDate = parsed
	}

	var acc domain.Account
	if err := s.DB.First(&acc, req.AccountID).Error; err != nil {
		return nil, errors.New("akun bank tidak ditemukan")
	}
	if acc.IsHeader || !isCashOrBankAccount(acc) {
		return nil, fmt.Errorf("akun '%s - %s' bukan akun Kas/Bank detail", acc.Code, acc.Name)
	}

	rec := domain.BankReconciliation{
		AccountID:              acc.ID,
		StatementDate:          stmtDate,
		StatementEndingBalance: roundMoney(req.StatementEndingBalance),
		Status:                 "DRAFT",
		Notes:                  strings.TrimSpace(req.Notes),
	}
	if err := s.DB.Create(&rec).Error; err != nil {
		return nil, err
	}

	s.RecordAuditLog(s.DB, resolveActor(actor), "BANK_RECON", fmt.Sprintf("RECON-%d", rec.ID), "CREATE", fmt.Sprintf("Membuat sesi rekonsiliasi bank %s per %s (Saldo RK: Rp %.2f)", acc.Name, stmtDate.Format("2006-01-02"), rec.StatementEndingBalance), nil)
	return s.GetBankReconciliationDetail(rec.ID)
}

func (s *AccountingService) computeBankReconciliationDetail(tx *gorm.DB, id uint) (*domain.BankReconciliationDetailResponse, error) {
	var rec domain.BankReconciliation
	if err := tx.Preload("Account").Preload("Lines", func(db *gorm.DB) *gorm.DB {
		return db.Order("tx_date asc, id asc")
	}).First(&rec, id).Error; err != nil {
		return nil, errors.New("sesi rekonsiliasi bank tidak ditemukan")
	}

	stmtDateStr := rec.StatementDate.Format("2006-01-02")

	// 1. Hitung saldo Buku Besar akun Bank sampai dengan statement_date
	var agg struct {
		Debet  float64
		Kredit float64
	}
	tx.Table("journal_items").
		Select("COALESCE(SUM(journal_items.debet), 0) AS debet, COALESCE(SUM(journal_items.kredit), 0) AS kredit").
		Joins("JOIN journal_entries ON journal_entries.id = journal_items.journal_entry_id").
		Where("journal_items.deleted_at IS NULL AND journal_entries.deleted_at IS NULL").
		Where("journal_entries.status IN ('POSTED', 'VOIDED')").
		Where("journal_items.account_id = ? AND journal_entries.date <= ?", rec.AccountID, stmtDateStr+" 23:59:59").
		Scan(&agg)

	bookBalance := roundMoney(rec.Account.InitialBalance + (agg.Debet - agg.Kredit))

	// 2. Ambil daftar baris mutasi Buku Besar (kandidat pencocokan) sampai statement_date
	type bookRow struct {
		JournalItemID uint
		EntryNumber   string
		Date          time.Time
		Description   string
		Reference     string
		Debet         float64
		Kredit        float64
	}
	var bRows []bookRow
	tx.Table("journal_items").
		Select("journal_items.id AS journal_item_id, journal_entries.entry_number, journal_entries.date, COALESCE(NULLIF(journal_items.description, ''), journal_entries.description) AS description, journal_entries.reference, journal_items.debet, journal_items.kredit").
		Joins("JOIN journal_entries ON journal_entries.id = journal_items.journal_entry_id").
		Where("journal_items.deleted_at IS NULL AND journal_entries.deleted_at IS NULL").
		Where("journal_entries.status IN ('POSTED', 'VOIDED')").
		Where("journal_items.account_id = ? AND journal_entries.date <= ?", rec.AccountID, stmtDateStr+" 23:59:59").
		Order("journal_entries.date desc, journal_items.id desc").
		Limit(250).
		Scan(&bRows)

	matchedBookIDs := make(map[uint]bool)
	var matchedTotal, unmatchedBank float64
	for _, line := range rec.Lines {
		if line.IsMatched && line.MatchedJournalItemID != nil && *line.MatchedJournalItemID > 0 {
			matchedBookIDs[*line.MatchedJournalItemID] = true
			matchedTotal = roundMoney(matchedTotal + line.Amount)
		} else {
			unmatchedBank = roundMoney(unmatchedBank + line.Amount)
		}
	}

	bookCandidates := make([]domain.BankBookLedgerCandidate, 0, len(bRows))
	var unmatchedBook float64
	for _, r := range bRows {
		signed := roundMoney(r.Debet - r.Kredit)
		isMatched := matchedBookIDs[r.JournalItemID]
		if !isMatched {
			unmatchedBook = roundMoney(unmatchedBook + signed)
		}
		bookCandidates = append(bookCandidates, domain.BankBookLedgerCandidate{
			JournalItemID: r.JournalItemID,
			EntryNumber:   r.EntryNumber,
			Date:          r.Date,
			Description:   r.Description,
			Reference:     r.Reference,
			Debet:         roundMoney(r.Debet),
			Kredit:        roundMoney(r.Kredit),
			SignedAmount:  signed,
			IsMatched:     isMatched,
		})
	}

	// Selisih rekonsiliasi = (Saldo RK + Unmatched Book Timing) - (Saldo Buku + Unmatched Bank Items)
	// Jika seluruh item sudah tercatat & cocok, StatementEndingBalance - BookEndingBalance == 0
	diff := roundMoney((rec.StatementEndingBalance - unmatchedBank) - (bookBalance - unmatchedBook))
	if len(rec.Lines) == 0 {
		diff = roundMoney(rec.StatementEndingBalance - bookBalance)
	}

	rec.BookEndingBalance = bookBalance
	rec.MatchedTotal = matchedTotal
	rec.UnmatchedBankTotal = unmatchedBank
	rec.UnmatchedBookTotal = unmatchedBook
	rec.Difference = diff
	_ = tx.Model(&domain.BankReconciliation{}).Where("id = ?", rec.ID).Updates(map[string]interface{}{
		"book_ending_balance":  bookBalance,
		"matched_total":        matchedTotal,
		"unmatched_bank_total": unmatchedBank,
		"unmatched_book_total": unmatchedBook,
		"difference":           diff,
	}).Error

	return &domain.BankReconciliationDetailResponse{
		Reconciliation: rec,
		BookLines:      bookCandidates,
		IsBalanced:     math.Abs(diff) < 0.01,
	}, nil
}

func (s *AccountingService) GetBankReconciliationDetail(id uint) (*domain.BankReconciliationDetailResponse, error) {
	return s.computeBankReconciliationDetail(s.DB, id)
}

func (s *AccountingService) AddBankStatementLine(reconID uint, req domain.AddBankStatementLineRequest) (*domain.BankReconciliationDetailResponse, error) {
	var rec domain.BankReconciliation
	if err := s.DB.First(&rec, reconID).Error; err != nil {
		return nil, errors.New("sesi rekonsiliasi bank tidak ditemukan")
	}
	if strings.EqualFold(rec.Status, "RECONCILED") {
		return nil, errors.New("sesi rekonsiliasi sudah final (RECONCILED) dan tidak dapat diubah")
	}
	amt := roundMoney(req.Amount)
	if amt == 0 {
		return nil, errors.New("nominal mutasi rekening koran tidak boleh 0")
	}
	txDate := rec.StatementDate
	if strings.TrimSpace(req.TxDate) != "" {
		parsed, err := time.Parse("2006-01-02", strings.TrimSpace(req.TxDate))
		if err != nil {
			return nil, errors.New("format tanggal mutasi tidak valid")
		}
		txDate = parsed
	}
	line := domain.BankStatementLine{
		BankReconciliationID: reconID,
		TxDate:               txDate,
		Description:          strings.TrimSpace(req.Description),
		Reference:            strings.TrimSpace(req.Reference),
		Amount:               amt,
		IsMatched:            false,
	}
	if err := s.DB.Create(&line).Error; err != nil {
		return nil, err
	}
	return s.computeBankReconciliationDetail(s.DB, reconID)
}

func (s *AccountingService) DeleteBankStatementLine(reconID, lineID uint) (*domain.BankReconciliationDetailResponse, error) {
	var rec domain.BankReconciliation
	if err := s.DB.First(&rec, reconID).Error; err != nil {
		return nil, errors.New("sesi rekonsiliasi bank tidak ditemukan")
	}
	if strings.EqualFold(rec.Status, "RECONCILED") {
		return nil, errors.New("sesi rekonsiliasi sudah final (RECONCILED)")
	}
	if err := s.DB.Where("id = ? AND bank_reconciliation_id = ?", lineID, reconID).Delete(&domain.BankStatementLine{}).Error; err != nil {
		return nil, err
	}
	return s.computeBankReconciliationDetail(s.DB, reconID)
}

func (s *AccountingService) MatchBankStatementLine(reconID uint, req domain.MatchBankLineRequest) (*domain.BankReconciliationDetailResponse, error) {
	var rec domain.BankReconciliation
	if err := s.DB.First(&rec, reconID).Error; err != nil {
		return nil, errors.New("sesi rekonsiliasi bank tidak ditemukan")
	}
	if strings.EqualFold(rec.Status, "RECONCILED") {
		return nil, errors.New("sesi rekonsiliasi sudah final (RECONCILED)")
	}

	var line domain.BankStatementLine
	if err := s.DB.Where("id = ? AND bank_reconciliation_id = ?", req.StatementLineID, reconID).First(&line).Error; err != nil {
		return nil, errors.New("baris mutasi rekening koran tidak ditemukan")
	}

	if req.JournalItemID == nil || *req.JournalItemID == 0 {
		line.IsMatched = false
		line.MatchedJournalItemID = nil
	} else {
		var ji domain.JournalItem
		if err := s.DB.First(&ji, *req.JournalItemID).Error; err != nil {
			return nil, errors.New("baris jurnal buku besar tidak ditemukan")
		}
		if ji.AccountID != rec.AccountID {
			return nil, errors.New("baris jurnal bukan milik akun bank yang sedang direkonsiliasi")
		}
		idVal := *req.JournalItemID
		line.IsMatched = true
		line.MatchedJournalItemID = &idVal
	}

	if err := s.DB.Save(&line).Error; err != nil {
		return nil, err
	}
	return s.computeBankReconciliationDetail(s.DB, reconID)
}

// AutoMatchBankReconciliation mencocokkan otomatis baris rekening koran dengan baris Buku Besar berdasarkan nominal & selisih tanggal <= 3 hari.
func (s *AccountingService) AutoMatchBankReconciliation(reconID uint) (*domain.BankReconciliationDetailResponse, int, error) {
	detail, err := s.computeBankReconciliationDetail(s.DB, reconID)
	if err != nil {
		return nil, 0, err
	}
	if strings.EqualFold(detail.Reconciliation.Status, "RECONCILED") {
		return nil, 0, errors.New("sesi rekonsiliasi sudah final (RECONCILED)")
	}

	usedBookIDs := make(map[uint]bool)
	for _, b := range detail.BookLines {
		if b.IsMatched {
			usedBookIDs[b.JournalItemID] = true
		}
	}

	matchedCount := 0
	for _, line := range detail.Reconciliation.Lines {
		if line.IsMatched {
			continue
		}
		for _, cand := range detail.BookLines {
			if usedBookIDs[cand.JournalItemID] {
				continue
			}
			if math.Abs(cand.SignedAmount-line.Amount) < 0.01 {
				daysDiff := math.Abs(cand.Date.Sub(line.TxDate).Hours()) / 24.0
				if daysDiff <= 5 {
					idVal := cand.JournalItemID
					if err := s.DB.Model(&domain.BankStatementLine{}).Where("id = ?", line.ID).Updates(map[string]interface{}{
						"is_matched":              true,
						"matched_journal_item_id": &idVal,
					}).Error; err == nil {
						usedBookIDs[cand.JournalItemID] = true
						matchedCount++
					}
					break
				}
			}
		}
	}

	updated, err := s.computeBankReconciliationDetail(s.DB, reconID)
	return updated, matchedCount, err
}

func (s *AccountingService) FinalizeBankReconciliation(reconID uint, actor domain.AccountingActor) (*domain.BankReconciliationDetailResponse, error) {
	a := resolveActor(actor)
	detail, err := s.computeBankReconciliationDetail(s.DB, reconID)
	if err != nil {
		return nil, err
	}
	if strings.EqualFold(detail.Reconciliation.Status, "RECONCILED") {
		return nil, errors.New("sesi rekonsiliasi ini sudah berstatus RECONCILED")
	}
	if !detail.IsBalanced {
		return nil, fmt.Errorf("rekonsiliasi belum seimbang (selisih Rp %.2f); harap cocokkan mutasi atau catat jurnal penyesuaian bank terlebih dahulu", detail.Reconciliation.Difference)
	}

	now := time.Now()
	if err := s.DB.Model(&domain.BankReconciliation{}).Where("id = ?", reconID).Updates(map[string]interface{}{
		"status":        "RECONCILED",
		"reconciled_by": a.Name,
		"reconciled_at": &now,
	}).Error; err != nil {
		return nil, err
	}
	s.RecordAuditLog(s.DB, a, "BANK_RECON", fmt.Sprintf("RECON-%d", reconID), "POST", fmt.Sprintf("Finalisasi rekonsiliasi bank %s per %s (Saldo: Rp %.2f)", detail.Reconciliation.Account.Name, detail.Reconciliation.StatementDate.Format("2006-01-02"), detail.Reconciliation.StatementEndingBalance), nil)
	return s.computeBankReconciliationDetail(s.DB, reconID)
}
