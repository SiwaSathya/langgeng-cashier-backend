package service

import (
	"backend-cashier/domain"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// ============================================================================
// FASE 2.3 — PENJUALAN & PIUTANG (AR PARTIAL PAYMENT & AR AGING)
// ============================================================================

func resolveCashAccountForPayment(tx *gorm.DB, cashAccountID uint) (*domain.Account, error) {
	var acc domain.Account
	if cashAccountID > 0 {
		if err := tx.First(&acc, cashAccountID).Error; err != nil {
			return nil, errors.New("akun kas/bank pembayaran tidak ditemukan")
		}
		if acc.IsHeader || !isCashOrBankAccount(acc) {
			return nil, fmt.Errorf("akun '%s - %s' bukan akun Kas/Bank detail", acc.Code, acc.Name)
		}
		return &acc, nil
	}
	if err := tx.Where("code = ? AND is_header = false", "1101").First(&acc).Error; err != nil {
		if err2 := tx.Where("LOWER(name) = ? AND is_header = false", "kas").First(&acc).Error; err2 != nil {
			return nil, errors.New("akun default 1101 KAS tidak ditemukan")
		}
	}
	return &acc, nil
}

// RecordARPayment mencatat penerimaan pembayaran piutang (bisa parsial/cicilan atau lunas)
// serta otomatis membukukan jurnal: Debet Kas/Bank vs Kredit 1102 PIUTANG DAGANG dalam satu transaksi ACID.
func (s *AccountingService) RecordARPayment(piutangID uint, req domain.RecordSubLedgerPaymentRequest, actor domain.AccountingActor) (*domain.PiutangDagang, *domain.JournalEntry, error) {
	amount := roundMoney(req.Amount)
	if amount <= 0 {
		return nil, nil, errors.New("nominal pembayaran piutang harus lebih dari 0")
	}

	payDate := time.Now()
	if strings.TrimSpace(req.Date) != "" {
		parsed, err := time.Parse("2006-01-02", strings.TrimSpace(req.Date))
		if err != nil {
			return nil, nil, errors.New("format tanggal pembayaran tidak valid (gunakan YYYY-MM-DD)")
		}
		payDate = parsed
	}

	a := resolveActor(actor)
	var piutang domain.PiutangDagang
	var journal domain.JournalEntry

	err := s.DB.Transaction(func(tx *gorm.DB) error {
		if err := s.EnsureDateInOpenPeriod(tx, payDate); err != nil {
			return err
		}
		if err := tx.First(&piutang, piutangID).Error; err != nil {
			return errors.New("data piutang dagang tidak ditemukan")
		}
		if piutang.SaldoAkhir <= 0.005 {
			return errors.New("piutang dagang ini sudah berstatus Lunas")
		}
		if amount > roundMoney(piutang.SaldoAkhir+0.01) {
			return fmt.Errorf("nominal pembayaran (Rp %.2f) melebihi sisa piutang (Rp %.2f)", amount, piutang.SaldoAkhir)
		}

		cashAcc, err := resolveCashAccountForPayment(tx, req.CashAccountID)
		if err != nil {
			return err
		}
		var arAcc domain.Account
		if err := tx.Where("code = ? AND is_header = false", "1102").First(&arAcc).Error; err != nil {
			return errors.New("akun 1102 PIUTANG DAGANG tidak ditemukan")
		}

		loc := strings.TrimSpace(req.Location)
		if loc == "" {
			loc = strings.TrimSpace(piutang.Location)
		}
		if loc == "" || strings.EqualFold(loc, "Semua Toko") {
			loc = "Toko Utama"
		}

		uid := strings.ToUpper(strings.ReplaceAll(uuid.New().String(), "-", "")[:6])
		ref := strings.TrimSpace(req.Reference)
		if ref == "" {
			ref = piutang.SalesInvoice
		}
		if ref == "" {
			ref = fmt.Sprintf("AR-%d", piutang.ID)
		}
		desc := fmt.Sprintf("Penerimaan Pembayaran Piutang — %s (%s)", piutang.CustomerName, ref)
		if strings.TrimSpace(req.Notes) != "" {
			desc += " | " + strings.TrimSpace(req.Notes)
		}

		now := time.Now()
		journal = domain.JournalEntry{
			EntryNumber: fmt.Sprintf("JV-ARPAY-%s-%s", payDate.Format("20060102"), uid),
			Date:        payDate,
			Description: desc,
			Reference:   ref,
			Location:    loc,
			Status:      "POSTED",
			EntryType:   "AR_PAYMENT",
			IsManual:    true,
			CreatedBy:   a.Name,
			UpdatedBy:   a.Name,
			PostedBy:    a.Name,
			PostedAt:    &now,
			Items: []domain.JournalItem{
				{AccountID: cashAcc.ID, Description: desc, Branch: loc, Debet: amount, Kredit: 0},
				{AccountID: arAcc.ID, Description: desc, Branch: loc, Debet: 0, Kredit: amount},
			},
		}
		if err := tx.Create(&journal).Error; err != nil {
			return err
		}

		piutang.Kredit = roundMoney(piutang.Kredit + amount)
		piutang.SaldoAkhir = roundMoney(piutang.SaldoAwal + piutang.Debet - piutang.Kredit)
		if piutang.SaldoAkhir <= 0.005 {
			piutang.SaldoAkhir = 0
			piutang.Status = "Lunas"
		} else {
			piutang.Status = "Belum Lunas"
		}
		if err := tx.Save(&piutang).Error; err != nil {
			return err
		}

		s.RecordAuditLog(tx, a, "PIUTANG", ref, "PAYMENT", fmt.Sprintf("Pembayaran piutang %s sebesar Rp %.2f via %s (Sisa: Rp %.2f)", piutang.CustomerName, amount, cashAcc.Name, piutang.SaldoAkhir), map[string]interface{}{
			"piutang_id": piutang.ID,
			"journal_id": journal.ID,
			"amount":     amount,
		})
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return &piutang, &journal, nil
}

func classifyAgingBucket(ageDays int) string {
	switch {
	case ageDays <= 30:
		return "0-30"
	case ageDays <= 60:
		return "31-60"
	case ageDays <= 90:
		return "61-90"
	default:
		return ">90"
	}
}

func addToAgingBucket(b0, b31, b61, b90 *float64, bucket string, amt float64) {
	switch bucket {
	case "0-30":
		*b0 = roundMoney(*b0 + amt)
	case "31-60":
		*b31 = roundMoney(*b31 + amt)
	case "61-90":
		*b61 = roundMoney(*b61 + amt)
	default:
		*b90 = roundMoney(*b90 + amt)
	}
}

// GetARAgingReport menghasilkan Laporan Umur Piutang (0-30, 31-60, 61-90, >90 hari).
func (s *AccountingService) GetARAgingReport(asOfDate, location string) (*domain.AgingReportResponse, error) {
	refDate := time.Now()
	if strings.TrimSpace(asOfDate) != "" {
		if parsed, err := time.Parse("2006-01-02", strings.TrimSpace(asOfDate)); err == nil {
			refDate = parsed
		}
	}
	asOfStr := refDate.Format("2006-01-02")
	locLabel := strings.TrimSpace(location)
	if locLabel == "" || strings.EqualFold(locLabel, "Semua Toko") {
		locLabel = "Semua Toko"
	}

	var rows []domain.PiutangDagang
	q := s.DB.Model(&domain.PiutangDagang{}).
		Where("saldo_akhir > 0.005 AND tanggal <= ?", asOfStr+" 23:59:59")
	if locLabel != "Semua Toko" {
		q = q.Where("location = ? OR sales_invoice IN (SELECT invoice FROM sales WHERE deleted_at IS NULL AND location = ?)", locLabel, locLabel)
	}
	if err := q.Order("tanggal asc, id asc").Find(&rows).Error; err != nil {
		return nil, err
	}

	resp := &domain.AgingReportResponse{
		ReportType: "AR_AGING",
		AsOfDate:   asOfStr,
		Location:   locLabel,
	}

	partyMap := make(map[string]*domain.AgingPartySummary)
	for _, r := range rows {
		outstanding := roundMoney(r.SaldoAkhir)
		if outstanding <= 0.005 {
			continue
		}
		due := r.Tanggal.AddDate(0, 0, 30)
		if r.DueDate != nil && !r.DueDate.IsZero() {
			due = *r.DueDate
		}
		ageDays := int(math.Floor(refDate.Sub(r.Tanggal).Hours() / 24.0))
		if ageDays < 0 {
			ageDays = 0
		}
		bucket := classifyAgingBucket(ageDays)

		addToAgingBucket(&resp.Bucket0To30, &resp.Bucket31To60, &resp.Bucket61To90, &resp.BucketOver90, bucket, outstanding)
		resp.TotalOutstanding = roundMoney(resp.TotalOutstanding + outstanding)
		resp.TotalInvoices++

		name := strings.TrimSpace(r.CustomerName)
		if name == "" {
			name = "Pelanggan Umum"
		}
		key := strings.ToUpper(name)
		ps, ok := partyMap[key]
		if !ok {
			ps = &domain.AgingPartySummary{PartyName: name, PartyPhone: r.CustomerPhone}
			partyMap[key] = ps
		}
		addToAgingBucket(&ps.Bucket0To30, &ps.Bucket31To60, &ps.Bucket61To90, &ps.BucketOver90, bucket, outstanding)
		ps.TotalOutstanding = roundMoney(ps.TotalOutstanding + outstanding)
		ps.InvoiceCount++

		resp.Details = append(resp.Details, domain.AgingDetailRow{
			ID:          r.ID,
			PartyName:   name,
			InvoiceNo:   r.SalesInvoice,
			InvoiceDate: r.Tanggal.Format("2006-01-02"),
			DueDate:     due.Format("2006-01-02"),
			AgeDays:     ageDays,
			Bucket:      bucket,
			Outstanding: outstanding,
			Location:    r.Location,
		})
	}

	for _, ps := range partyMap {
		resp.ByParty = append(resp.ByParty, *ps)
	}
	sort.Slice(resp.ByParty, func(i, j int) bool {
		return resp.ByParty[i].TotalOutstanding > resp.ByParty[j].TotalOutstanding
	})
	return resp, nil
}

// ============================================================================
// FASE 2.4 — PEMBELIAN & UTANG DAGANG (AP SUB-LEDGER, SYNC, BAYAR & AP AGING)
// ============================================================================

func (s *AccountingService) GetAllUtang(search, status, source, location string, limit int) ([]domain.UtangDagang, error) {
	if limit <= 0 || limit > 300 {
		limit = 100
	}
	q := s.DB.Model(&domain.UtangDagang{})
	if strings.TrimSpace(search) != "" {
		pat := "%" + strings.ToLower(strings.TrimSpace(search)) + "%"
		q = q.Where("LOWER(supplier_name) LIKE ? OR LOWER(purchase_nota) LIKE ? OR LOWER(keterangan) LIKE ?", pat, pat, pat)
	}
	if strings.TrimSpace(status) != "" {
		q = q.Where("LOWER(status) = ?", strings.ToLower(strings.TrimSpace(status)))
	}
	if strings.EqualFold(source, "manual") {
		q = q.Where("is_manual = true")
	} else if strings.EqualFold(source, "auto") {
		q = q.Where("is_manual = false")
	}
	if strings.TrimSpace(location) != "" && !strings.EqualFold(strings.TrimSpace(location), "Semua Toko") {
		q = q.Where("location = ?", strings.TrimSpace(location))
	}

	var list []domain.UtangDagang
	err := q.Order("tanggal desc, id desc").Limit(limit).Find(&list).Error
	return list, err
}

func (s *AccountingService) CreateUtang(req domain.UtangDagangRequest, actor domain.AccountingActor) (*domain.UtangDagang, error) {
	if strings.TrimSpace(req.SupplierName) == "" {
		return nil, errors.New("nama supplier/vendor wajib diisi")
	}
	tgl := time.Now()
	if strings.TrimSpace(req.Tanggal) != "" {
		parsed, err := time.Parse("2006-01-02", strings.TrimSpace(req.Tanggal))
		if err != nil {
			return nil, errors.New("format tanggal utang tidak valid (gunakan YYYY-MM-DD)")
		}
		tgl = parsed
	}
	due := tgl.AddDate(0, 0, 30)
	if strings.TrimSpace(req.DueDate) != "" {
		if parsedDue, err := time.Parse("2006-01-02", strings.TrimSpace(req.DueDate)); err == nil {
			due = parsedDue
		}
	}
	loc := strings.TrimSpace(req.Location)
	if loc == "" || strings.EqualFold(loc, "Semua Toko") {
		loc = "Toko Utama"
	}

	saldoAkhir := roundMoney(req.SaldoAwal + req.Kredit - req.Debet)
	if saldoAkhir < 0 {
		saldoAkhir = 0
	}
	status := strings.TrimSpace(req.Status)
	if status == "" {
		if saldoAkhir <= 0.005 {
			status = "Lunas"
		} else {
			status = "Belum Lunas"
		}
	}

	utang := domain.UtangDagang{
		SupplierID:   req.SupplierID,
		SupplierName: strings.TrimSpace(req.SupplierName),
		PurchaseNota: strings.TrimSpace(req.PurchaseNota),
		Tanggal:      tgl,
		DueDate:      &due,
		SaldoAwal:    roundMoney(req.SaldoAwal),
		Kredit:       roundMoney(req.Kredit),
		Debet:        roundMoney(req.Debet),
		SaldoAkhir:   saldoAkhir,
		Status:       status,
		Location:     loc,
		Keterangan:   strings.TrimSpace(req.Keterangan),
		IsManual:     true,
	}
	if err := s.DB.Create(&utang).Error; err != nil {
		return nil, err
	}
	s.RecordAuditLog(s.DB, resolveActor(actor), "UTANG", utang.PurchaseNota, "CREATE", fmt.Sprintf("Mencatat utang dagang %s sebesar Rp %.2f", utang.SupplierName, utang.SaldoAkhir), nil)
	return &utang, nil
}

func (s *AccountingService) UpdateUtang(id uint, req domain.UtangDagangRequest, actor domain.AccountingActor) (*domain.UtangDagang, error) {
	var utang domain.UtangDagang
	if err := s.DB.First(&utang, id).Error; err != nil {
		return nil, errors.New("data utang dagang tidak ditemukan")
	}
	if strings.TrimSpace(req.SupplierName) != "" {
		utang.SupplierName = strings.TrimSpace(req.SupplierName)
	}
	if strings.TrimSpace(req.PurchaseNota) != "" {
		utang.PurchaseNota = strings.TrimSpace(req.PurchaseNota)
	}
	if strings.TrimSpace(req.Tanggal) != "" {
		if parsed, err := time.Parse("2006-01-02", strings.TrimSpace(req.Tanggal)); err == nil {
			utang.Tanggal = parsed
		}
	}
	if strings.TrimSpace(req.DueDate) != "" {
		if parsed, err := time.Parse("2006-01-02", strings.TrimSpace(req.DueDate)); err == nil {
			utang.DueDate = &parsed
		}
	}
	if strings.TrimSpace(req.Location) != "" {
		utang.Location = strings.TrimSpace(req.Location)
	}
	utang.SaldoAwal = roundMoney(req.SaldoAwal)
	utang.Kredit = roundMoney(req.Kredit)
	utang.Debet = roundMoney(req.Debet)
	utang.SaldoAkhir = roundMoney(utang.SaldoAwal + utang.Kredit - utang.Debet)
	if utang.SaldoAkhir <= 0.005 {
		utang.SaldoAkhir = 0
		utang.Status = "Lunas"
	} else {
		utang.Status = "Belum Lunas"
	}
	utang.Keterangan = strings.TrimSpace(req.Keterangan)

	if err := s.DB.Save(&utang).Error; err != nil {
		return nil, err
	}
	s.RecordAuditLog(s.DB, resolveActor(actor), "UTANG", utang.PurchaseNota, "UPDATE", fmt.Sprintf("Memperbarui utang dagang %s (Saldo Akhir: Rp %.2f)", utang.SupplierName, utang.SaldoAkhir), nil)
	return &utang, nil
}

func (s *AccountingService) DeleteUtang(id uint, actor domain.AccountingActor) error {
	var utang domain.UtangDagang
	if err := s.DB.First(&utang, id).Error; err != nil {
		return errors.New("data utang dagang tidak ditemukan")
	}
	if err := s.DB.Delete(&utang).Error; err != nil {
		return err
	}
	s.RecordAuditLog(s.DB, resolveActor(actor), "UTANG", utang.PurchaseNota, "DELETE", fmt.Sprintf("Menghapus catatan utang dagang %s", utang.SupplierName), nil)
	return nil
}

// syncUtangFromPurchasesTx menyinkronkan nota pembelian yang belum ada di utang_dagangs di dalam transaksi tx
// (idempotent — melindungi seluruh data utang manual is_manual = true maupun utang yang sudah memiliki pembayaran).
func (s *AccountingService) syncUtangFromPurchasesTx(tx *gorm.DB) (int, error) {
	if tx == nil {
		tx = s.DB
	}
	type pAgg struct {
		Nota         string
		SupplierID   *string
		SupplierName string
		Tanggal      time.Time
		Location     string
		TotalAmount  float64
	}
	var rows []pAgg
	err := tx.Table("purchases p").
		Select("p.nota, MAX(p.supplier_id) AS supplier_id, COALESCE(MAX(sup.name), 'Supplier Umum') AS supplier_name, MIN(p.tanggal) AS tanggal, COALESCE(MAX(p.location), 'Toko Utama') AS location, COALESCE(SUM(p.total), 0) AS total_amount").
		Joins("LEFT JOIN suppliers sup ON sup.id = p.supplier_id").
		Where("p.deleted_at IS NULL AND COALESCE(TRIM(p.nota), '') <> ''").
		Group("p.nota").
		Scan(&rows).Error
	if err != nil {
		return 0, err
	}

	synced := 0
	for _, r := range rows {
		if r.TotalAmount <= 0 {
			continue
		}
		var existing domain.UtangDagang
		if err := tx.Where("purchase_nota = ?", r.Nota).First(&existing).Error; err == nil && existing.ID > 0 {
			continue // Jangan timpa data eksisting / manual / yang sudah dicicil
		}
		tgl := r.Tanggal
		if tgl.IsZero() {
			tgl = time.Now()
		}
		due := tgl.AddDate(0, 0, 30)
		loc := strings.TrimSpace(r.Location)
		if loc == "" {
			loc = "Toko Utama"
		}
		u := domain.UtangDagang{
			SupplierID:   r.SupplierID,
			SupplierName: r.SupplierName,
			PurchaseNota: r.Nota,
			Tanggal:      tgl,
			DueDate:      &due,
			SaldoAwal:    0,
			Kredit:       roundMoney(r.TotalAmount),
			Debet:        0,
			SaldoAkhir:   roundMoney(r.TotalAmount),
			Status:       "Belum Lunas",
			Location:     loc,
			Keterangan:   "Sinkronisasi otomatis dari Faktur Pembelian " + r.Nota,
			IsManual:     false,
		}
		if err := tx.Create(&u).Error; err == nil {
			synced++
		}
	}
	return synced, nil
}

// SyncUtangFromPurchases menyinkronkan nota pembelian yang belum ada di utang_dagangs (tetap melindungi is_manual = true).
func (s *AccountingService) SyncUtangFromPurchases(actor domain.AccountingActor) (int, error) {
	synced, err := s.syncUtangFromPurchasesTx(s.DB)
	if err != nil {
		return 0, err
	}
	if synced > 0 {
		s.RecordAuditLog(s.DB, resolveActor(actor), "UTANG", "SYNC", "SYNC", fmt.Sprintf("Sinkronisasi %d tagihan utang dagang dari data pembelian", synced), nil)
	}
	return synced, nil
}

// RecordAPPayment mencatat pembayaran utang ke supplier (parsial/lunas) dan otomatis membuat jurnal:
// Debet 2101 UTANG DAGANG vs Kredit Kas/Bank dalam satu transaksi ACID.
func (s *AccountingService) RecordAPPayment(utangID uint, req domain.RecordSubLedgerPaymentRequest, actor domain.AccountingActor) (*domain.UtangDagang, *domain.JournalEntry, error) {
	amount := roundMoney(req.Amount)
	if amount <= 0 {
		return nil, nil, errors.New("nominal pembayaran utang harus lebih dari 0")
	}

	payDate := time.Now()
	if strings.TrimSpace(req.Date) != "" {
		parsed, err := time.Parse("2006-01-02", strings.TrimSpace(req.Date))
		if err != nil {
			return nil, nil, errors.New("format tanggal pembayaran tidak valid (gunakan YYYY-MM-DD)")
		}
		payDate = parsed
	}

	a := resolveActor(actor)
	var utang domain.UtangDagang
	var journal domain.JournalEntry

	err := s.DB.Transaction(func(tx *gorm.DB) error {
		if err := s.EnsureDateInOpenPeriod(tx, payDate); err != nil {
			return err
		}
		if err := tx.First(&utang, utangID).Error; err != nil {
			return errors.New("data utang dagang tidak ditemukan")
		}
		if utang.SaldoAkhir <= 0.005 {
			return errors.New("utang dagang ini sudah berstatus Lunas")
		}
		if amount > roundMoney(utang.SaldoAkhir+0.01) {
			return fmt.Errorf("nominal pembayaran (Rp %.2f) melebihi sisa utang (Rp %.2f)", amount, utang.SaldoAkhir)
		}

		cashAcc, err := resolveCashAccountForPayment(tx, req.CashAccountID)
		if err != nil {
			return err
		}
		var apAcc domain.Account
		if err := tx.Where("code = ? AND is_header = false", "2101").First(&apAcc).Error; err != nil {
			return errors.New("akun 2101 UTANG DAGANG tidak ditemukan")
		}

		loc := strings.TrimSpace(req.Location)
		if loc == "" {
			loc = strings.TrimSpace(utang.Location)
		}
		if loc == "" || strings.EqualFold(loc, "Semua Toko") {
			loc = "Toko Utama"
		}

		uid := strings.ToUpper(strings.ReplaceAll(uuid.New().String(), "-", "")[:6])
		ref := strings.TrimSpace(req.Reference)
		if ref == "" {
			ref = utang.PurchaseNota
		}
		if ref == "" {
			ref = fmt.Sprintf("AP-%d", utang.ID)
		}
		desc := fmt.Sprintf("Pembayaran Utang Dagang — %s (%s)", utang.SupplierName, ref)
		if strings.TrimSpace(req.Notes) != "" {
			desc += " | " + strings.TrimSpace(req.Notes)
		}

		now := time.Now()
		journal = domain.JournalEntry{
			EntryNumber: fmt.Sprintf("JV-APPAY-%s-%s", payDate.Format("20060102"), uid),
			Date:        payDate,
			Description: desc,
			Reference:   ref,
			Location:    loc,
			Status:      "POSTED",
			EntryType:   "AP_PAYMENT",
			IsManual:    true,
			CreatedBy:   a.Name,
			UpdatedBy:   a.Name,
			PostedBy:    a.Name,
			PostedAt:    &now,
			Items: []domain.JournalItem{
				{AccountID: apAcc.ID, Description: desc, Branch: loc, Debet: amount, Kredit: 0},
				{AccountID: cashAcc.ID, Description: desc, Branch: loc, Debet: 0, Kredit: amount},
			},
		}
		if err := tx.Create(&journal).Error; err != nil {
			return err
		}

		utang.Debet = roundMoney(utang.Debet + amount)
		utang.SaldoAkhir = roundMoney(utang.SaldoAwal + utang.Kredit - utang.Debet)
		if utang.SaldoAkhir <= 0.005 {
			utang.SaldoAkhir = 0
			utang.Status = "Lunas"
		} else {
			utang.Status = "Belum Lunas"
		}
		if err := tx.Save(&utang).Error; err != nil {
			return err
		}

		s.RecordAuditLog(tx, a, "UTANG", ref, "PAYMENT", fmt.Sprintf("Pembayaran utang ke %s sebesar Rp %.2f via %s (Sisa: Rp %.2f)", utang.SupplierName, amount, cashAcc.Name, utang.SaldoAkhir), map[string]interface{}{
			"utang_id":   utang.ID,
			"journal_id": journal.ID,
			"amount":     amount,
		})
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return &utang, &journal, nil
}

// GetAPAgingReport menghasilkan Laporan Umur Utang (0-30, 31-60, 61-90, >90 hari).
func (s *AccountingService) GetAPAgingReport(asOfDate, location string) (*domain.AgingReportResponse, error) {
	refDate := time.Now()
	if strings.TrimSpace(asOfDate) != "" {
		if parsed, err := time.Parse("2006-01-02", strings.TrimSpace(asOfDate)); err == nil {
			refDate = parsed
		}
	}
	asOfStr := refDate.Format("2006-01-02")
	locLabel := strings.TrimSpace(location)
	if locLabel == "" || strings.EqualFold(locLabel, "Semua Toko") {
		locLabel = "Semua Toko"
	}

	var rows []domain.UtangDagang
	q := s.DB.Model(&domain.UtangDagang{}).
		Where("saldo_akhir > 0.005 AND tanggal <= ?", asOfStr+" 23:59:59")
	if locLabel != "Semua Toko" {
		q = q.Where("location = ?", locLabel)
	}
	if err := q.Order("tanggal asc, id asc").Find(&rows).Error; err != nil {
		return nil, err
	}

	resp := &domain.AgingReportResponse{
		ReportType: "AP_AGING",
		AsOfDate:   asOfStr,
		Location:   locLabel,
	}

	partyMap := make(map[string]*domain.AgingPartySummary)
	for _, r := range rows {
		outstanding := roundMoney(r.SaldoAkhir)
		if outstanding <= 0.005 {
			continue
		}
		due := r.Tanggal.AddDate(0, 0, 30)
		if r.DueDate != nil && !r.DueDate.IsZero() {
			due = *r.DueDate
		}
		ageDays := int(math.Floor(refDate.Sub(r.Tanggal).Hours() / 24.0))
		if ageDays < 0 {
			ageDays = 0
		}
		bucket := classifyAgingBucket(ageDays)

		addToAgingBucket(&resp.Bucket0To30, &resp.Bucket31To60, &resp.Bucket61To90, &resp.BucketOver90, bucket, outstanding)
		resp.TotalOutstanding = roundMoney(resp.TotalOutstanding + outstanding)
		resp.TotalInvoices++

		name := strings.TrimSpace(r.SupplierName)
		if name == "" {
			name = "Supplier Umum"
		}
		key := strings.ToUpper(name)
		ps, ok := partyMap[key]
		if !ok {
			ps = &domain.AgingPartySummary{PartyName: name}
			partyMap[key] = ps
		}
		addToAgingBucket(&ps.Bucket0To30, &ps.Bucket31To60, &ps.Bucket61To90, &ps.BucketOver90, bucket, outstanding)
		ps.TotalOutstanding = roundMoney(ps.TotalOutstanding + outstanding)
		ps.InvoiceCount++

		resp.Details = append(resp.Details, domain.AgingDetailRow{
			ID:          r.ID,
			PartyName:   name,
			InvoiceNo:   r.PurchaseNota,
			InvoiceDate: r.Tanggal.Format("2006-01-02"),
			DueDate:     due.Format("2006-01-02"),
			AgeDays:     ageDays,
			Bucket:      bucket,
			Outstanding: outstanding,
			Location:    r.Location,
		})
	}

	for _, ps := range partyMap {
		resp.ByParty = append(resp.ByParty, *ps)
	}
	sort.Slice(resp.ByParty, func(i, j int) bool {
		return resp.ByParty[i].TotalOutstanding > resp.ByParty[j].TotalOutstanding
	})
	return resp, nil
}
