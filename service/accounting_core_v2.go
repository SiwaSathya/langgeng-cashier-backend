package service

import (
	"backend-cashier/domain"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// roundMoney membulatkan nominal rupiah/uang secara konsisten ke 2 angka di belakang koma (presisi NUMERIC(18,2)).
func roundMoney(v float64) float64 {
	return math.Round(v*100) / 100
}

func resolveActor(actors ...domain.AccountingActor) domain.AccountingActor {
	if len(actors) > 0 && (strings.TrimSpace(actors[0].Name) != "" || strings.TrimSpace(actors[0].UserID) != "") {
		a := actors[0]
		if strings.TrimSpace(a.Name) == "" {
			a.Name = a.UserID
		}
		if strings.TrimSpace(a.Role) == "" {
			a.Role = "system"
		}
		return a
	}
	return domain.AccountingActor{
		UserID: "SYSTEM",
		Name:   "System",
		Role:   "system",
	}
}

// ============================================================================
// 1. AUDIT TRAIL AKTIVITAS AKUNTANSI
// ============================================================================

func (s *AccountingService) RecordAuditLog(tx *gorm.DB, actor domain.AccountingActor, entityType, entityID, action, summary string, detail interface{}) {
	if tx == nil {
		tx = s.DB
	}
	if tx == nil {
		return
	}
	a := resolveActor(actor)
	detailJSON := ""
	if detail != nil {
		if b, err := json.Marshal(detail); err == nil {
			detailJSON = string(b)
		}
	}
	entry := domain.AccountingAuditLog{
		EntityType: strings.ToUpper(strings.TrimSpace(entityType)),
		EntityID:   strings.TrimSpace(entityID),
		Action:     strings.ToUpper(strings.TrimSpace(action)),
		ActorID:    a.UserID,
		ActorName:  a.Name,
		ActorRole:  a.Role,
		Summary:    strings.TrimSpace(summary),
		DetailJSON: detailJSON,
	}
	_ = tx.Create(&entry).Error
}

func (s *AccountingService) GetAuditLogs(entityType, action string, limit int) ([]domain.AccountingAuditLog, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	q := s.DB.Model(&domain.AccountingAuditLog{})
	if strings.TrimSpace(entityType) != "" {
		q = q.Where("UPPER(entity_type) = ?", strings.ToUpper(strings.TrimSpace(entityType)))
	}
	if strings.TrimSpace(action) != "" {
		q = q.Where("UPPER(action) = ?", strings.ToUpper(strings.TrimSpace(action)))
	}
	var logs []domain.AccountingAuditLog
	err := q.Order("created_at desc, id desc").Limit(limit).Find(&logs).Error
	return logs, err
}

// ============================================================================
// 2. PENGATURAN AKUN DEFAULT SISTEM & KONFIGURASI PAJAK
// ============================================================================

func (s *AccountingService) EnsureDefaultSettings(tx *gorm.DB) error {
	if tx == nil {
		tx = s.DB
	}
	findAccID := func(name string) *uint {
		var a domain.Account
		if err := tx.Where("LOWER(name) = ?", strings.ToLower(name)).First(&a).Error; err == nil && a.ID > 0 {
			id := a.ID
			return &id
		}
		return nil
	}

	defaults := []domain.AccountingSetting{
		{Key: "default_cash", Label: "Akun Kas Utama", Category: "DEFAULT_ACCOUNT", AccountID: findAccID("KAS"), Description: "Akun default penerimaan & pengeluaran kas tunai"},
		{Key: "default_ar", Label: "Akun Piutang Usaha", Category: "DEFAULT_ACCOUNT", AccountID: findAccID("PIUTANG DAGANG"), Description: "Akun default piutang dagang pelanggan"},
		{Key: "default_ppn_in", Label: "Akun PPN Masukan", Category: "DEFAULT_ACCOUNT", AccountID: findAccID("PPN MASUKAN"), Description: "Akun default PPN masukan pembelian PKP"},
		{Key: "default_inventory", Label: "Akun Persediaan Barang", Category: "DEFAULT_ACCOUNT", AccountID: findAccID("PERSEDIAAN BARANG DAGANGAN"), Description: "Akun default persediaan barang dagangan"},
		{Key: "default_ap", Label: "Akun Utang Usaha", Category: "DEFAULT_ACCOUNT", AccountID: findAccID("UTANG DAGANG"), Description: "Akun default utang pembelian supplier"},
		{Key: "default_ppn_out", Label: "Akun PPN Keluaran", Category: "DEFAULT_ACCOUNT", AccountID: findAccID("PPN KELUARAN"), Description: "Akun default PPN keluaran penjualan"},
		{Key: "default_retained_earnings", Label: "Akun Laba Ditahan", Category: "DEFAULT_ACCOUNT", AccountID: findAccID("LABA DITAHAN"), Description: "Akun tujuan tutup buku tahunan (Retained Earnings)"},
		{Key: "default_current_year_earnings", Label: "Akun Laba Tahun Berjalan", Category: "DEFAULT_ACCOUNT", AccountID: findAccID("LABA TAHUN BERJALAN"), Description: "Akun laba/rugi tahun berjalan pada Neraca"},
		{Key: "default_sales", Label: "Akun Penjualan", Category: "DEFAULT_ACCOUNT", AccountID: findAccID("PENJUALAN"), Description: "Akun default pendapatan penjualan barang"},
		{Key: "default_sales_return", Label: "Akun Retur Penjualan", Category: "DEFAULT_ACCOUNT", AccountID: findAccID("RETUR PENJUALAN"), Description: "Akun kontra pendapatan untuk retur penjualan"},
		{Key: "default_purchase", Label: "Akun Pembelian", Category: "DEFAULT_ACCOUNT", AccountID: findAccID("PEMBELIAN"), Description: "Akun default pembelian stok barang"},
		{Key: "default_cogs", Label: "Akun Harga Pokok Penjualan (HPP)", Category: "DEFAULT_ACCOUNT", AccountID: findAccID("HARGA POKOK PENJUALAN"), Description: "Akun default HPP / COGS"},
		{Key: "tax_scheme", Label: "Skema PPh Badan", Category: "TAX", Value: "GENERAL_22", Description: "Skema perhitungan PPh Badan: GENERAL_22 (Tarif 22% / Pasal 31E) atau UMKM_05 (PP Final 0,5% Omzet)"},
		{Key: "fiscal_year_start_month", Label: "Bulan Awal Tahun Buku", Category: "GENERAL", Value: "1", Description: "Bulan awal tahun buku akuntansi (1 = Januari)"},
	}

	for _, def := range defaults {
		var existing domain.AccountingSetting
		if err := tx.Where("key = ?", def.Key).First(&existing).Error; err != nil {
			_ = tx.Create(&def).Error
		} else if existing.Category == "DEFAULT_ACCOUNT" && existing.AccountID == nil && def.AccountID != nil {
			_ = tx.Model(&existing).Update("account_id", def.AccountID).Error
		}
	}
	return nil
}

func (s *AccountingService) GetAccountingSettings() ([]domain.AccountingSetting, error) {
	_ = s.EnsureDefaultSettings(s.DB)
	var settings []domain.AccountingSetting
	err := s.DB.Preload("Account").Order("category asc, id asc").Find(&settings).Error
	return settings, err
}

func (s *AccountingService) UpdateAccountingSettings(req domain.AccountingSettingsUpdateRequest, actor domain.AccountingActor) ([]domain.AccountingSetting, error) {
	if len(req.Settings) == 0 {
		return nil, errors.New("daftar pengaturan tidak boleh kosong")
	}
	a := resolveActor(actor)

	err := s.DB.Transaction(func(tx *gorm.DB) error {
		for _, item := range req.Settings {
			key := strings.TrimSpace(item.Key)
			if key == "" {
				continue
			}
			var setting domain.AccountingSetting
			if err := tx.Where("key = ?", key).First(&setting).Error; err != nil {
				return fmt.Errorf("pengaturan '%s' tidak ditemukan", key)
			}
			if setting.Category == "DEFAULT_ACCOUNT" && item.AccountID != nil && *item.AccountID > 0 {
				var acc domain.Account
				if err := tx.First(&acc, *item.AccountID).Error; err != nil {
					return fmt.Errorf("akun ID %d untuk '%s' tidak ditemukan", *item.AccountID, key)
				}
				if acc.IsHeader {
					return fmt.Errorf("akun '%s - %s' adalah Header/Grup dan tidak bisa dijadikan akun default transaksi", acc.Code, acc.Name)
				}
				setting.AccountID = item.AccountID
			}
			if setting.Category != "DEFAULT_ACCOUNT" {
				val := strings.TrimSpace(item.Value)
				if key == "tax_scheme" && val != "GENERAL_22" && val != "UMKM_05" {
					return errors.New("skema pajak harus bernilai 'GENERAL_22' atau 'UMKM_05'")
				}
				setting.Value = val
			}
			setting.UpdatedBy = a.Name
			if err := tx.Save(&setting).Error; err != nil {
				return err
			}
		}

		s.RecordAuditLog(tx, a, "SETTING", "GLOBAL", "UPDATE", fmt.Sprintf("Memperbarui %d konfigurasi default akuntansi/pajak", len(req.Settings)), req.Settings)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.GetAccountingSettings()
}

// ============================================================================
// 3. PERIODE AKUNTANSI & PERIOD LOCKING
// ============================================================================

func (s *AccountingService) EnsureFiscalYearPeriods(tx *gorm.DB, fiscalYear int, actor domain.AccountingActor) ([]domain.AccountingPeriod, error) {
	if tx == nil {
		tx = s.DB
	}
	if fiscalYear < 2000 || fiscalYear > 2100 {
		fiscalYear = time.Now().Year()
	}
	a := resolveActor(actor)

	created := 0
	for m := 1; m <= 12; m++ {
		code := fmt.Sprintf("%04d-%02d", fiscalYear, m)
		var existing domain.AccountingPeriod
		if err := tx.Where("period_code = ?", code).First(&existing).Error; err == nil && existing.ID > 0 {
			continue
		}
		startDate := time.Date(fiscalYear, time.Month(m), 1, 0, 0, 0, 0, time.Local)
		endDate := startDate.AddDate(0, 1, -1)
		endDate = time.Date(endDate.Year(), endDate.Month(), endDate.Day(), 23, 59, 59, 0, time.Local)
		p := domain.AccountingPeriod{
			FiscalYear: fiscalYear,
			Month:      m,
			PeriodCode: code,
			StartDate:  startDate,
			EndDate:    endDate,
			Status:     "OPEN",
			CreatedBy:  a.Name,
			UpdatedBy:  a.Name,
		}
		if err := tx.Create(&p).Error; err == nil {
			created++
		}
	}
	if created > 0 {
		s.RecordAuditLog(tx, a, "PERIOD", fmt.Sprintf("%d", fiscalYear), "CREATE", fmt.Sprintf("Membuat %d periode bulanan untuk Tahun Buku %d", created, fiscalYear), nil)
	}

	var periods []domain.AccountingPeriod
	err := tx.Where("fiscal_year = ?", fiscalYear).Order("month asc").Find(&periods).Error
	return periods, err
}

func (s *AccountingService) GetAccountingPeriods(fiscalYear int) ([]domain.AccountingPeriod, error) {
	if fiscalYear <= 0 {
		fiscalYear = time.Now().Year()
	}
	var count int64
	s.DB.Model(&domain.AccountingPeriod{}).Where("fiscal_year = ?", fiscalYear).Count(&count)
	if count == 0 {
		return s.EnsureFiscalYearPeriods(s.DB, fiscalYear, resolveActor())
	}
	var periods []domain.AccountingPeriod
	err := s.DB.Where("fiscal_year = ?", fiscalYear).Order("month asc").Find(&periods).Error
	return periods, err
}

// EnsureDateInOpenPeriod memvalidasi bahwa tanggal transaksi TIDAK berada pada periode LOCKED / CLOSED.
func (s *AccountingService) EnsureDateInOpenPeriod(tx *gorm.DB, date time.Time) error {
	if tx == nil {
		tx = s.DB
	}
	if tx == nil || date.IsZero() {
		return nil
	}
	periodCode := date.Format("2006-01")
	var p domain.AccountingPeriod
	if err := tx.Where("period_code = ?", periodCode).First(&p).Error; err != nil {
		// Periode belum di-generate berarti belum dikunci -> izinkan
		return nil
	}
	status := strings.ToUpper(strings.TrimSpace(p.Status))
	if status == "LOCKED" || status == "CLOSED" {
		return fmt.Errorf("periode akuntansi %s berstatus %s (terkunci); input/edit/posting transaksi pada periode ini ditolak", periodCode, status)
	}
	return nil
}

func (s *AccountingService) LockPeriod(id uint, notes string, actor domain.AccountingActor) (*domain.AccountingPeriod, error) {
	a := resolveActor(actor)
	var period domain.AccountingPeriod
	err := s.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.First(&period, id).Error; err != nil {
			return errors.New("periode akuntansi tidak ditemukan")
		}
		if strings.EqualFold(period.Status, "LOCKED") || strings.EqualFold(period.Status, "CLOSED") {
			return fmt.Errorf("periode %s sudah terkunci (%s)", period.PeriodCode, period.Status)
		}

		// Pastikan tidak ada jurnal DRAFT yang masih menggantung di periode yang akan dikunci
		var draftCount int64
		tx.Model(&domain.JournalEntry{}).
			Where("status = ? AND date BETWEEN ? AND ?", "DRAFT", period.StartDate, period.EndDate).
			Count(&draftCount)
		if draftCount > 0 {
			return fmt.Errorf("periode %s tidak dapat dikunci karena masih terdapat %d jurnal berstatus DRAFT; harap Posting atau hapus Draft terlebih dahulu", period.PeriodCode, draftCount)
		}

		now := time.Now()
		period.Status = "LOCKED"
		period.LockedBy = a.Name
		period.LockedAt = &now
		period.UpdatedBy = a.Name
		if strings.TrimSpace(notes) != "" {
			period.Notes = strings.TrimSpace(notes)
		}
		if err := tx.Save(&period).Error; err != nil {
			return err
		}
		s.RecordAuditLog(tx, a, "PERIOD", period.PeriodCode, "LOCK", fmt.Sprintf("Mengunci periode akuntansi %s", period.PeriodCode), map[string]interface{}{
			"period_id": period.ID,
			"notes":     period.Notes,
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &period, nil
}

func (s *AccountingService) UnlockPeriod(id uint, reason string, actor domain.AccountingActor) (*domain.AccountingPeriod, error) {
	cleanReason := strings.TrimSpace(reason)
	if cleanReason == "" {
		return nil, errors.New("alasan pembukaan kunci periode (unlock reason) wajib diisi untuk jejak audit")
	}
	a := resolveActor(actor)
	var period domain.AccountingPeriod
	err := s.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.First(&period, id).Error; err != nil {
			return errors.New("periode akuntansi tidak ditemukan")
		}
		if strings.EqualFold(period.Status, "OPEN") {
			return fmt.Errorf("periode %s sudah berstatus OPEN", period.PeriodCode)
		}

		now := time.Now()
		period.Status = "OPEN"
		period.UnlockedBy = a.Name
		period.UnlockedAt = &now
		period.UpdatedBy = a.Name
		period.Notes = fmt.Sprintf("Dibuka kembali: %s", cleanReason)
		if err := tx.Save(&period).Error; err != nil {
			return err
		}
		s.RecordAuditLog(tx, a, "PERIOD", period.PeriodCode, "UNLOCK", fmt.Sprintf("Membuka kunci periode %s: %s", period.PeriodCode, cleanReason), map[string]interface{}{
			"period_id": period.ID,
			"reason":    cleanReason,
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &period, nil
}

// ============================================================================
// 4. SALDO AWAL (OPENING BALANCE)
// ============================================================================

func (s *AccountingService) CreateOpeningBalance(req domain.OpeningBalanceRequest, actor domain.AccountingActor) (*domain.JournalEntry, error) {
	if len(req.Items) < 2 {
		return nil, errors.New("saldo awal harus memiliki minimal 2 akun (sisi Debet dan Kredit yang seimbang)")
	}
	a := resolveActor(actor)

	var obDate time.Time
	if strings.TrimSpace(req.Date) != "" {
		var err error
		obDate, err = time.Parse("2006-01-02", strings.TrimSpace(req.Date))
		if err != nil {
			return nil, errors.New("format tanggal saldo awal tidak valid (gunakan YYYY-MM-DD)")
		}
	} else {
		now := time.Now()
		obDate = time.Date(now.Year(), 1, 1, 0, 0, 0, 0, time.Local)
	}

	loc := strings.TrimSpace(req.Location)
	if loc == "" {
		loc = "Toko Utama"
	}
	desc := strings.TrimSpace(req.Description)
	if desc == "" {
		desc = fmt.Sprintf("SALDO AWAL NERACA PER %s", obDate.Format("2006-01-02"))
	}

	var createdEntry *domain.JournalEntry
	err := s.DB.Transaction(func(tx *gorm.DB) error {
		if err := s.EnsureDateInOpenPeriod(tx, obDate); err != nil {
			return err
		}

		var totalDebet, totalKredit float64
		var journalItems []domain.JournalItem
		for _, it := range req.Items {
			d := roundMoney(it.Debet)
			k := roundMoney(it.Kredit)
			if d < 0 || k < 0 {
				return errors.New("nominal saldo awal debet/kredit tidak boleh bernilai negatif")
			}
			if d == 0 && k == 0 {
				continue
			}
			if d > 0 && k > 0 {
				return errors.New("satu baris saldo awal tidak boleh mengisi Debet dan Kredit sekaligus")
			}

			var acc domain.Account
			if err := tx.First(&acc, it.AccountID).Error; err != nil {
				return fmt.Errorf("akun ID %d tidak ditemukan", it.AccountID)
			}
			if acc.IsHeader {
				return fmt.Errorf("akun '%s - %s' adalah Akun Header/Grup dan tidak boleh menerima Saldo Awal langsung", acc.Code, acc.Name)
			}

			totalDebet = roundMoney(totalDebet + d)
			totalKredit = roundMoney(totalKredit + k)
			lineDesc := strings.TrimSpace(it.Description)
			if lineDesc == "" {
				lineDesc = fmt.Sprintf("Saldo Awal %s", acc.Name)
			}
			journalItems = append(journalItems, domain.JournalItem{
				AccountID:   acc.ID,
				Description: lineDesc,
				Branch:      loc,
				Debet:       d,
				Kredit:      k,
			})
		}

		if len(journalItems) < 2 {
			return errors.New("saldo awal harus memiliki minimal 2 baris akun bernilai > 0")
		}
		if math.Abs(totalDebet-totalKredit) >= 0.005 {
			return fmt.Errorf("saldo awal tidak balance: Total Debet (Rp %.2f) != Total Kredit (Rp %.2f)", totalDebet, totalKredit)
		}

		uuidPart := strings.ToUpper(strings.ReplaceAll(uuid.New().String(), "-", "")[:6])
		now := time.Now()
		entry := domain.JournalEntry{
			EntryNumber: fmt.Sprintf("OB-%s-%s", obDate.Format("20060102"), uuidPart),
			Date:        obDate,
			Description: desc,
			Reference:   fmt.Sprintf("OPENING-%s", obDate.Format("20060102")),
			Location:    loc,
			Status:      "POSTED",
			EntryType:   "OPENING_BALANCE",
			IsManual:    true,
			CreatedBy:   a.Name,
			UpdatedBy:   a.Name,
			PostedBy:    a.Name,
			PostedAt:    &now,
			Items:       journalItems,
		}
		if err := tx.Create(&entry).Error; err != nil {
			return err
		}
		s.RecordAuditLog(tx, a, "OPENING_BALANCE", entry.EntryNumber, "CREATE", fmt.Sprintf("Input Saldo Awal %s sebesar Rp %.2f (%d akun)", entry.EntryNumber, totalDebet, len(journalItems)), map[string]interface{}{
			"journal_id": entry.ID,
			"date":       obDate.Format("2006-01-02"),
			"total":      totalDebet,
		})
		createdEntry = &entry
		return nil
	})
	if err != nil {
		return nil, err
	}

	s.DB.Preload("Items.Account").First(createdEntry, createdEntry.ID)
	return createdEntry, nil
}

func (s *AccountingService) GetOpeningBalances() ([]domain.JournalEntry, error) {
	var entries []domain.JournalEntry
	err := s.DB.Preload("Items.Account").
		Where("entry_type = ?", "OPENING_BALANCE").
		Order("date desc, id desc").
		Find(&entries).Error
	return entries, err
}

// ============================================================================
// 5. LIFECYCLE JURNAL: POSTING DRAFT & VOID (JURNAL PEMBALIK / IMMUTABILITY)
// ============================================================================

// PostJournalEntry mengubah jurnal berstatus DRAFT menjadi POSTED (permanen masuk Buku Besar).
func (s *AccountingService) PostJournalEntry(id uint, actor domain.AccountingActor) (*domain.JournalEntry, error) {
	a := resolveActor(actor)
	var entry domain.JournalEntry

	err := s.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Preload("Items.Account").First(&entry, id).Error; err != nil {
			return errors.New("jurnal transaksi tidak ditemukan")
		}
		if !strings.EqualFold(entry.Status, "DRAFT") {
			return fmt.Errorf("jurnal %s berstatus %s; hanya jurnal DRAFT yang dapat diposting", entry.EntryNumber, entry.Status)
		}
		if err := s.EnsureDateInOpenPeriod(tx, entry.Date); err != nil {
			return err
		}
		if len(entry.Items) < 2 {
			return errors.New("jurnal harus memiliki minimal 2 baris (Debet dan Kredit)")
		}

		var sumD, sumK float64
		for _, it := range entry.Items {
			if it.Account.IsHeader {
				return fmt.Errorf("akun '%s - %s' adalah Akun Header/Grup dan tidak boleh diposting", it.Account.Code, it.Account.Name)
			}
			sumD = roundMoney(sumD + it.Debet)
			sumK = roundMoney(sumK + it.Kredit)
		}
		if math.Abs(sumD-sumK) >= 0.005 || sumD <= 0 {
			return fmt.Errorf("jurnal tidak balance atau bernilai nol: Debet=%.2f, Kredit=%.2f", sumD, sumK)
		}

		now := time.Now()
		entry.Status = "POSTED"
		entry.PostedBy = a.Name
		entry.PostedAt = &now
		entry.UpdatedBy = a.Name
		if err := tx.Model(&entry).Updates(map[string]interface{}{
			"status":     "POSTED",
			"posted_by":  a.Name,
			"posted_at":  &now,
			"updated_by": a.Name,
		}).Error; err != nil {
			return err
		}

		s.RecordAuditLog(tx, a, "JOURNAL", entry.EntryNumber, "POST", fmt.Sprintf("Posting jurnal %s (Rp %.2f) ke Buku Besar", entry.EntryNumber, sumD), map[string]interface{}{
			"journal_id": entry.ID,
			"total":      sumD,
		})
		return nil
	})
	if err != nil {
		return nil, err
	}

	s.DB.Preload("Items.Account").First(&entry, entry.ID)
	return &entry, nil
}

// VoidJournalEntry membatalkan jurnal POSTED secara aman dengan membuat Jurnal Pembalik (Reversing Entry)
// sehingga integritas immutability & jejak audit akuntansi selalu terjaga.
func (s *AccountingService) VoidJournalEntry(id uint, req domain.VoidJournalRequest, actor domain.AccountingActor) (*domain.JournalEntry, *domain.JournalEntry, error) {
	reason := strings.TrimSpace(req.Reason)
	if reason == "" {
		return nil, nil, errors.New("alasan pembatalan (void reason) wajib diisi")
	}
	a := resolveActor(actor)

	var orig domain.JournalEntry
	var reversing domain.JournalEntry

	err := s.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Preload("Items.Account").First(&orig, id).Error; err != nil {
			return errors.New("jurnal transaksi tidak ditemukan")
		}
		if strings.EqualFold(orig.Status, "DRAFT") {
			return errors.New("jurnal DRAFT belum diposting; silakan edit atau hapus langsung tanpa perlu Jurnal Pembalik")
		}
		if strings.EqualFold(orig.Status, "VOIDED") || orig.ReversingEntryID != nil {
			return fmt.Errorf("jurnal %s sudah pernah dibatalkan (VOIDED)", orig.EntryNumber)
		}
		if strings.EqualFold(orig.EntryType, "REVERSING") {
			return errors.New("jurnal pembalik (REVERSING) tidak dapat dibatalkan ulang")
		}

		// Tentukan tanggal jurnal pembalik
		revDate := orig.Date
		if strings.TrimSpace(req.ReverseDate) != "" {
			t, err := time.Parse("2006-01-02", strings.TrimSpace(req.ReverseDate))
			if err != nil {
				return errors.New("format tanggal jurnal pembalik tidak valid (gunakan YYYY-MM-DD)")
			}
			revDate = t
		} else {
			// Jika periode tanggal asli sudah terkunci, gunakan tanggal hari ini sebagai tanggal pembalik
			if err := s.EnsureDateInOpenPeriod(tx, revDate); err != nil {
				revDate = time.Now()
			}
		}

		if err := s.EnsureDateInOpenPeriod(tx, revDate); err != nil {
			return fmt.Errorf("tanggal jurnal pembalik berada pada periode terkunci: %w", err)
		}

		revItems := make([]domain.JournalItem, 0, len(orig.Items))
		var totalAmt float64
		for _, it := range orig.Items {
			revItems = append(revItems, domain.JournalItem{
				AccountID:   it.AccountID,
				Description: fmt.Sprintf("Pembalik: %s", it.Description),
				Branch:      it.Branch,
				CostCenter:  it.CostCenter,
				Debet:       roundMoney(it.Kredit), // Swap Kredit -> Debet
				Kredit:      roundMoney(it.Debet),  // Swap Debet -> Kredit
			})
			totalAmt = roundMoney(totalAmt + it.Debet)
		}

		now := time.Now()
		origID := orig.ID
		uuidPart := strings.ToUpper(strings.ReplaceAll(uuid.New().String(), "-", "")[:6])
		reversing = domain.JournalEntry{
			EntryNumber:    fmt.Sprintf("REV-%s-%s", revDate.Format("20060102"), uuidPart),
			Date:           revDate,
			Description:    fmt.Sprintf("JURNAL PEMBALIK %s — %s", orig.EntryNumber, reason),
			Reference:      orig.EntryNumber,
			Location:       orig.Location,
			CostCenter:     orig.CostCenter,
			Status:         "POSTED",
			EntryType:      "REVERSING",
			IsManual:       orig.IsManual,
			ReversedFromID: &origID,
			CreatedBy:      a.Name,
			UpdatedBy:      a.Name,
			PostedBy:       a.Name,
			PostedAt:       &now,
			Items:          revItems,
		}
		if err := tx.Create(&reversing).Error; err != nil {
			return err
		}

		revID := reversing.ID
		orig.Status = "VOIDED"
		orig.ReversingEntryID = &revID
		orig.VoidReason = reason
		orig.VoidedBy = a.Name
		orig.VoidedAt = &now
		orig.UpdatedBy = a.Name
		if err := tx.Model(&orig).Updates(map[string]interface{}{
			"status":             "VOIDED",
			"reversing_entry_id": &revID,
			"void_reason":        reason,
			"voided_by":          a.Name,
			"voided_at":          &now,
			"updated_by":         a.Name,
		}).Error; err != nil {
			return err
		}

		s.RecordAuditLog(tx, a, "JOURNAL", orig.EntryNumber, "VOID", fmt.Sprintf("Membatalkan jurnal %s via jurnal pembalik %s (Alasan: %s)", orig.EntryNumber, reversing.EntryNumber, reason), map[string]interface{}{
			"original_journal_id":  orig.ID,
			"reversing_journal_id": reversing.ID,
			"reversing_number":     reversing.EntryNumber,
			"total":                totalAmt,
			"reason":               reason,
		})
		return nil
	})
	if err != nil {
		return nil, nil, err
	}

	s.DB.Preload("Items.Account").First(&orig, orig.ID)
	s.DB.Preload("Items.Account").First(&reversing, reversing.ID)
	return &orig, &reversing, nil
}
