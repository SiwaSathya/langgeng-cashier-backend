package service

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"backend-cashier/domain"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

type AccountingService struct {
	DB            *gorm.DB
	syncRunning   atomic.Bool
	shiftSyncOnce sync.Once
}

func NewAccountingService(db *gorm.DB) *AccountingService {
	return &AccountingService{DB: db}
}

// -------------------------------------------------------------
// BAGAN AKUN (CHART OF ACCOUNTS)
// -------------------------------------------------------------

func (s *AccountingService) GetAllAccounts(source ...string) ([]domain.Account, error) {
	var accounts []domain.Account
	query := s.DB.Model(&domain.Account{})
	if len(source) > 0 {
		src := strings.TrimSpace(source[0])
		if strings.EqualFold(src, "manual") {
			query = query.Where("is_manual = true")
		} else if strings.EqualFold(src, "auto") {
			query = query.Where("is_manual = false")
		} else if strings.EqualFold(src, "detail") {
			query = query.Where("is_header = false")
		} else if strings.EqualFold(src, "header") {
			query = query.Where("is_header = true")
		}
	}
	err := query.Order("code asc").Find(&accounts).Error
	return accounts, err
}

func (s *AccountingService) GetAccountByID(id uint) (*domain.Account, error) {
	var account domain.Account
	if err := s.DB.First(&account, id).Error; err != nil {
		return nil, errors.New("akun tidak ditemukan")
	}
	return &account, nil
}

func normalizeFiscalClassification(v string) string {
	switch strings.ToUpper(strings.TrimSpace(v)) {
	case "NON_DEDUCTIBLE", "NON-DEDUCTIBLE":
		return "NON_DEDUCTIBLE"
	case "FINAL_TAX", "FINAL-TAX", "FINAL":
		return "FINAL_TAX"
	default:
		return "DEDUCTIBLE"
	}
}

func normalizeCashFlowCategory(v, accType, accGroup string) string {
	switch strings.ToUpper(strings.TrimSpace(v)) {
	case "CASH", "OPERATING", "INVESTING", "FINANCING", "NONE":
		return strings.ToUpper(strings.TrimSpace(v))
	}
	switch strings.ToUpper(strings.TrimSpace(accGroup)) {
	case "FIXED_ASSET", "INVESTMENT":
		return "INVESTING"
	case "EQUITY", "LONG_TERM_LIABILITY":
		return "FINANCING"
	}
	if strings.EqualFold(accType, "EQUITY") {
		return "FINANCING"
	}
	return "OPERATING"
}

func (s *AccountingService) CreateAccount(req domain.AccountRequest, optionalActor ...domain.AccountingActor) (*domain.Account, error) {
	if strings.TrimSpace(req.Code) == "" || strings.TrimSpace(req.Name) == "" {
		return nil, errors.New("kode dan nama akun wajib diisi")
	}

	var existing domain.Account
	if err := s.DB.Where("code = ?", strings.TrimSpace(req.Code)).First(&existing).Error; err == nil {
		return nil, fmt.Errorf("kode akun '%s' sudah terdaftar", req.Code)
	}

	accountType := strings.ToUpper(strings.TrimSpace(req.Type))
	if accountType == "" {
		accountType = "EXPENSE"
	}
	normalPos := strings.ToUpper(strings.TrimSpace(req.NormalPosition))
	if normalPos == "" {
		if accountType == "ASSET" || accountType == "EXPENSE" || accountType == "COGS" {
			normalPos = "DEBET"
		} else {
			normalPos = "KREDIT"
		}
	}

	level := req.Level
	if level <= 0 {
		if req.IsHeader {
			level = 1
		} else {
			level = 2
		}
	}
	if req.ParentID != nil && *req.ParentID > 0 {
		var parent domain.Account
		if err := s.DB.First(&parent, *req.ParentID).Error; err != nil {
			return nil, errors.New("akun induk (parent) tidak ditemukan")
		}
		if !parent.IsHeader {
			return nil, errors.New("akun induk (parent) harus bertipe Header/Grup")
		}
		if req.Level <= 0 {
			level = parent.Level + 1
		}
	}

	isActive := true
	if req.IsActive != nil {
		isActive = *req.IsActive
	}

	tempAcc := domain.Account{Code: strings.TrimSpace(req.Code), Name: strings.TrimSpace(req.Name), Type: accountType, AccountGroup: strings.ToUpper(strings.TrimSpace(req.AccountGroup))}
	accGroup := classifyAccountGroup(tempAcc)
	fiscalClass := normalizeFiscalClassification(req.FiscalClassification)
	cfCat := normalizeCashFlowCategory(req.CashFlowCategory, accountType, accGroup)

	account := domain.Account{
		Code:                 strings.TrimSpace(req.Code),
		Name:                 strings.TrimSpace(req.Name),
		Type:                 accountType,
		NormalPosition:       normalPos,
		InitialBalance:       roundMoney(req.InitialBalance),
		Description:          strings.TrimSpace(req.Description),
		IsManual:             true,
		ParentID:             req.ParentID,
		IsHeader:             req.IsHeader,
		Level:                level,
		AccountGroup:         accGroup,
		FiscalClassification: fiscalClass,
		CashFlowCategory:     cfCat,
		IsActive:             isActive,
	}

	if err := s.DB.Create(&account).Error; err != nil {
		return nil, err
	}
	s.RecordAuditLog(s.DB, resolveActor(optionalActor...), "ACCOUNT", account.Code, "CREATE", fmt.Sprintf("Menambah akun COA manual %s - %s (%s / %s)", account.Code, account.Name, account.Type, account.FiscalClassification), nil)
	return &account, nil
}

func (s *AccountingService) UpdateAccount(id uint, req domain.AccountRequest, optionalActor ...domain.AccountingActor) (*domain.Account, error) {
	var account domain.Account
	if err := s.DB.First(&account, id).Error; err != nil {
		return nil, errors.New("akun tidak ditemukan")
	}

	if strings.TrimSpace(req.Code) != "" && strings.TrimSpace(req.Code) != account.Code {
		var existing domain.Account
		if err := s.DB.Where("code = ? AND id != ?", strings.TrimSpace(req.Code), id).First(&existing).Error; err == nil {
			return nil, fmt.Errorf("kode akun '%s' sudah digunakan oleh akun lain", req.Code)
		}
		account.Code = strings.TrimSpace(req.Code)
	}

	if strings.TrimSpace(req.Name) != "" {
		account.Name = strings.TrimSpace(req.Name)
	}
	if strings.TrimSpace(req.Type) != "" {
		account.Type = strings.ToUpper(strings.TrimSpace(req.Type))
	}
	if strings.TrimSpace(req.NormalPosition) != "" {
		account.NormalPosition = strings.ToUpper(strings.TrimSpace(req.NormalPosition))
	}
	if req.ParentID != nil {
		if *req.ParentID == 0 {
			account.ParentID = nil
		} else {
			if *req.ParentID == account.ID {
				return nil, errors.New("akun tidak dapat menjadi induk bagi dirinya sendiri")
			}
			var parent domain.Account
			if err := s.DB.First(&parent, *req.ParentID).Error; err != nil {
				return nil, errors.New("akun induk (parent) tidak ditemukan")
			}
			account.ParentID = req.ParentID
		}
	}
	if req.IsHeader && !account.IsHeader {
		var itemCnt int64
		s.DB.Model(&domain.JournalItem{}).Where("account_id = ?", id).Count(&itemCnt)
		if itemCnt > 0 {
			return nil, errors.New("akun yang sudah memiliki transaksi jurnal tidak boleh diubah menjadi Header/Grup")
		}
	}
	account.IsHeader = req.IsHeader
	if req.Level > 0 {
		account.Level = req.Level
	}
	if strings.TrimSpace(req.AccountGroup) != "" {
		account.AccountGroup = strings.ToUpper(strings.TrimSpace(req.AccountGroup))
	}
	if strings.TrimSpace(req.FiscalClassification) != "" {
		account.FiscalClassification = normalizeFiscalClassification(req.FiscalClassification)
	}
	if strings.TrimSpace(req.CashFlowCategory) != "" {
		account.CashFlowCategory = normalizeCashFlowCategory(req.CashFlowCategory, account.Type, account.AccountGroup)
	}
	if req.IsActive != nil {
		account.IsActive = *req.IsActive
	}
	account.InitialBalance = roundMoney(req.InitialBalance)
	account.Description = strings.TrimSpace(req.Description)

	if err := s.DB.Save(&account).Error; err != nil {
		return nil, err
	}
	s.RecordAuditLog(s.DB, resolveActor(optionalActor...), "ACCOUNT", account.Code, "UPDATE", fmt.Sprintf("Memperbarui akun COA %s - %s (Fiskal: %s)", account.Code, account.Name, account.FiscalClassification), nil)
	return &account, nil
}

func (s *AccountingService) DeleteAccount(id uint, optionalActor ...domain.AccountingActor) error {
	var account domain.Account
	if err := s.DB.First(&account, id).Error; err != nil {
		return errors.New("akun tidak ditemukan")
	}

	var childCount int64
	s.DB.Model(&domain.Account{}).Where("parent_id = ?", id).Count(&childCount)
	if childCount > 0 {
		return errors.New("akun Header tidak dapat dihapus karena masih memiliki akun anak (sub-akun)")
	}

	var count int64
	s.DB.Model(&domain.JournalItem{}).Where("account_id = ?", id).Count(&count)
	if count > 0 {
		return errors.New("akun tidak dapat dihapus karena sudah memiliki catatan transaksi jurnal")
	}

	if err := s.DB.Delete(&domain.Account{}, id).Error; err != nil {
		return err
	}
	s.RecordAuditLog(s.DB, resolveActor(optionalActor...), "ACCOUNT", account.Code, "DELETE", fmt.Sprintf("Menghapus akun COA %s - %s", account.Code, account.Name), nil)
	return nil
}

// -------------------------------------------------------------
// BUKU HARIAN (JOURNAL ENTRIES) — DRAFT/POSTED, IMMUTABILITY & ACID
// -------------------------------------------------------------

func (s *AccountingService) CreateJournalEntry(req domain.CreateJournalRequest, optionalActor ...domain.AccountingActor) (*domain.JournalEntry, error) {
	if len(req.Items) < 2 {
		return nil, errors.New("jurnal harus memiliki minimal 2 baris (Debet dan Kredit)")
	}

	var entryDate time.Time
	var err error
	if req.Date != "" {
		entryDate, err = time.Parse("2006-01-02", req.Date)
		if err != nil {
			entryDate, _ = time.Parse(time.RFC3339, req.Date)
		}
	}
	if entryDate.IsZero() {
		entryDate = time.Now()
	}

	status := strings.ToUpper(strings.TrimSpace(req.Status))
	if status == "" {
		status = "POSTED" // Backward compatible default; UI menyediakan tombol eksplisit Simpan Draft & Simpan & Posting
	}
	if status != "DRAFT" && status != "POSTED" {
		return nil, errors.New("status jurnal hanya boleh bernilai 'DRAFT' atau 'POSTED'")
	}

	entryType := strings.ToUpper(strings.TrimSpace(req.EntryType))
	if entryType == "" {
		entryType = "GENERAL"
	}

	location := strings.TrimSpace(req.Location)
	if location == "" {
		location = "Toko Utama"
	}
	costCenter := strings.TrimSpace(req.CostCenter)
	actor := resolveActor(optionalActor...)

	var created domain.JournalEntry
	txErr := s.DB.Transaction(func(tx *gorm.DB) error {
		// 1. Validasi Period Locking
		if err := s.EnsureDateInOpenPeriod(tx, entryDate); err != nil {
			return err
		}

		uuidPart := strings.ReplaceAll(uuid.New().String(), "-", "")[:8]
		entryNumber := fmt.Sprintf("JV-%s-%s", entryDate.Format("20060102"), strings.ToUpper(uuidPart))

		var totalDebet, totalKredit float64
		var journalItems []domain.JournalItem

		for _, itemReq := range req.Items {
			var accountID = itemReq.AccountID
			var acc domain.Account
			if accountID == 0 && strings.TrimSpace(itemReq.AccountName) != "" {
				err := tx.Where("LOWER(name) = ?", strings.ToLower(strings.TrimSpace(itemReq.AccountName))).First(&acc).Error
				if err == nil {
					accountID = acc.ID
				} else {
					acc = domain.Account{
						Code:                 fmt.Sprintf("ACC-%d", time.Now().UnixNano()%10000),
						Name:                 strings.TrimSpace(itemReq.AccountName),
						Type:                 "EXPENSE",
						NormalPosition:       "DEBET",
						IsManual:             true,
						IsHeader:             false,
						Level:                2,
						AccountGroup:         "OPERATING_EXPENSE",
						FiscalClassification: "DEDUCTIBLE",
						CashFlowCategory:     "OPERATING",
						IsActive:             true,
					}
					if err := tx.Create(&acc).Error; err != nil {
						return err
					}
					accountID = acc.ID
				}
			} else if accountID > 0 {
				if err := tx.First(&acc, accountID).Error; err != nil {
					return fmt.Errorf("akun ID %d tidak ditemukan", accountID)
				}
			}

			if accountID == 0 {
				return errors.New("setiap baris jurnal harus memiliki akun yang valid")
			}
			if acc.IsHeader {
				return fmt.Errorf("akun '%s - %s' adalah Akun Header/Grup dan tidak boleh dipilih langsung pada jurnal", acc.Code, acc.Name)
			}

			d := roundMoney(itemReq.Debet)
			k := roundMoney(itemReq.Kredit)
			if d < 0 || k < 0 {
				return errors.New("nominal Debet/Kredit tidak boleh bernilai negatif")
			}
			totalDebet = roundMoney(totalDebet + d)
			totalKredit = roundMoney(totalKredit + k)

			itemBranch := strings.TrimSpace(itemReq.Branch)
			if itemBranch == "" {
				itemBranch = location
			}
			itemCC := strings.TrimSpace(itemReq.CostCenter)
			if itemCC == "" {
				itemCC = costCenter
			}

			journalItems = append(journalItems, domain.JournalItem{
				AccountID:   accountID,
				Description: itemReq.Description,
				Branch:      itemBranch,
				CostCenter:  itemCC,
				Debet:       d,
				Kredit:      k,
			})
		}

		diff := math.Abs(totalDebet - totalKredit)
		if diff >= 0.005 {
			return fmt.Errorf("jurnal tidak balance: total debet (%.2f) != total kredit (%.2f)", totalDebet, totalKredit)
		}

		now := time.Now()
		var entryShift *uint
		if req.Shift != nil && *req.Shift > 0 {
			v := *req.Shift
			entryShift = &v
		}
		entry := domain.JournalEntry{
			EntryNumber: entryNumber,
			Date:        entryDate,
			Description: req.Description,
			Reference:   req.Reference,
			Location:    location,
			CostCenter:  costCenter,
			Shift:       entryShift,
			Status:      status,
			EntryType:   entryType,
			IsManual:    true,
			CreatedBy:   actor.Name,
			UpdatedBy:   actor.Name,
			Items:       journalItems,
		}
		if status == "POSTED" {
			entry.PostedBy = actor.Name
			entry.PostedAt = &now
		}

		if err := tx.Create(&entry).Error; err != nil {
			return err
		}

		action := "CREATE"
		if status == "POSTED" {
			action = "POST"
		}
		s.RecordAuditLog(tx, actor, "JOURNAL", entry.EntryNumber, action, fmt.Sprintf("Membuat jurnal manual %s berstatus %s (Rp %.2f)", entry.EntryNumber, status, totalDebet), map[string]interface{}{
			"journal_id": entry.ID,
			"status":     status,
			"total":      totalDebet,
		})
		created = entry
		return nil
	})
	if txErr != nil {
		return nil, txErr
	}

	s.DB.Preload("Items.Account").First(&created, created.ID)
	created.SourceLabel = ResolveJournalSourceLabel(created.EntryType, created.EntryNumber, created.IsManual)
	return &created, nil
}

func (s *AccountingService) UpdateJournalEntry(id uint, req domain.CreateJournalRequest, optionalActor ...domain.AccountingActor) (*domain.JournalEntry, error) {
	var entry domain.JournalEntry
	if err := s.DB.First(&entry, id).Error; err != nil {
		return nil, errors.New("jurnal transaksi tidak ditemukan")
	}

	// Immutability Guard: Jurnal POSTED / VOIDED TIDAK BOLEH diedit!
	if !strings.EqualFold(entry.Status, "DRAFT") {
		return nil, fmt.Errorf("jurnal %s berstatus %s bersifat permanen dan tidak boleh diedit; gunakan fitur Void / Jurnal Pembalik", entry.EntryNumber, entry.Status)
	}

	if len(req.Items) < 2 {
		return nil, errors.New("jurnal harus memiliki minimal 2 baris (Debet dan Kredit)")
	}

	actor := resolveActor(optionalActor...)

	var entryDate time.Time
	if req.Date != "" {
		if t, err := time.Parse("2006-01-02", req.Date); err == nil {
			entryDate = t
		} else if t, err := time.Parse(time.RFC3339, req.Date); err == nil {
			entryDate = t
		}
	}
	if !entryDate.IsZero() {
		entry.Date = entryDate
	}

	if req.Description != "" {
		entry.Description = req.Description
	}
	if req.Reference != "" {
		entry.Reference = req.Reference
	}
	if req.Location != "" {
		entry.Location = req.Location
	}
	if req.CostCenter != "" {
		entry.CostCenter = strings.TrimSpace(req.CostCenter)
	}
	if req.EntryType != "" {
		entry.EntryType = strings.ToUpper(strings.TrimSpace(req.EntryType))
	}
	if req.Shift != nil && *req.Shift > 0 {
		v := *req.Shift
		entry.Shift = &v
	} else {
		entry.Shift = nil
	}
	entry.UpdatedBy = actor.Name

	err := s.DB.Transaction(func(tx *gorm.DB) error {
		if err := s.EnsureDateInOpenPeriod(tx, entry.Date); err != nil {
			return err
		}

		var totalDebet, totalKredit float64
		var journalItems []domain.JournalItem

		for _, itemReq := range req.Items {
			var accountID = itemReq.AccountID
			var acc domain.Account
			if accountID == 0 && strings.TrimSpace(itemReq.AccountName) != "" {
				err := tx.Where("LOWER(name) = ?", strings.ToLower(strings.TrimSpace(itemReq.AccountName))).First(&acc).Error
				if err == nil {
					accountID = acc.ID
				} else {
					acc = domain.Account{
						Code:                 fmt.Sprintf("ACC-%d", time.Now().UnixNano()%10000),
						Name:                 strings.TrimSpace(itemReq.AccountName),
						Type:                 "EXPENSE",
						NormalPosition:       "DEBET",
						IsManual:             true,
						IsHeader:             false,
						Level:                2,
						AccountGroup:         "OPERATING_EXPENSE",
						FiscalClassification: "DEDUCTIBLE",
						CashFlowCategory:     "OPERATING",
						IsActive:             true,
					}
					if err := tx.Create(&acc).Error; err != nil {
						return err
					}
					accountID = acc.ID
				}
			} else if accountID > 0 {
				if err := tx.First(&acc, accountID).Error; err != nil {
					return fmt.Errorf("akun ID %d tidak ditemukan", accountID)
				}
			}

			if accountID == 0 {
				return errors.New("setiap baris jurnal harus memiliki akun yang valid")
			}
			if acc.IsHeader {
				return fmt.Errorf("akun '%s - %s' adalah Akun Header/Grup dan tidak boleh dijurnal langsung", acc.Code, acc.Name)
			}

			d := roundMoney(itemReq.Debet)
			k := roundMoney(itemReq.Kredit)
			totalDebet = roundMoney(totalDebet + d)
			totalKredit = roundMoney(totalKredit + k)

			itemBranch := strings.TrimSpace(itemReq.Branch)
			if itemBranch == "" {
				itemBranch = entry.Location
			}
			itemCC := strings.TrimSpace(itemReq.CostCenter)
			if itemCC == "" {
				itemCC = entry.CostCenter
			}

			journalItems = append(journalItems, domain.JournalItem{
				JournalEntryID: entry.ID,
				AccountID:      accountID,
				Description:    itemReq.Description,
				Branch:         itemBranch,
				CostCenter:     itemCC,
				Debet:          d,
				Kredit:         k,
			})
		}

		if math.Abs(totalDebet-totalKredit) >= 0.005 {
			return fmt.Errorf("jurnal tidak balance: total debet (%.2f) != total kredit (%.2f)", totalDebet, totalKredit)
		}

		// Jika pengguna memilih langsung Posting saat menyimpan editan Draft
		if strings.EqualFold(strings.TrimSpace(req.Status), "POSTED") {
			now := time.Now()
			entry.Status = "POSTED"
			entry.PostedBy = actor.Name
			entry.PostedAt = &now
		}

		if err := tx.Save(&entry).Error; err != nil {
			return err
		}
		if err := tx.Where("journal_entry_id = ?", entry.ID).Delete(&domain.JournalItem{}).Error; err != nil {
			return err
		}
		for i := range journalItems {
			journalItems[i].JournalEntryID = entry.ID
			if err := tx.Create(&journalItems[i]).Error; err != nil {
				return err
			}
		}

		s.RecordAuditLog(tx, actor, "JOURNAL", entry.EntryNumber, "UPDATE", fmt.Sprintf("Memperbarui jurnal %s (Status: %s, Total: Rp %.2f)", entry.EntryNumber, entry.Status, totalDebet), nil)
		return nil
	})

	if err != nil {
		return nil, err
	}

	s.DB.Preload("Items.Account").First(&entry, entry.ID)
	entry.SourceLabel = ResolveJournalSourceLabel(entry.EntryType, entry.EntryNumber, entry.IsManual)
	return &entry, nil
}

func (s *AccountingService) GetAllJournalEntries(f domain.JournalFilter) ([]domain.JournalEntry, int64, error) {
	s.EnsureJournalShiftsSynced()
	var entries []domain.JournalEntry
	var total int64

	if f.Month > 0 && f.Year > 0 && (f.StartDate == "" || f.EndDate == "") {
		firstDay := time.Date(f.Year, time.Month(f.Month), 1, 0, 0, 0, 0, time.Local)
		lastDay := firstDay.AddDate(0, 1, -1)
		f.StartDate = firstDay.Format("2006-01-02")
		f.EndDate = lastDay.Format("2006-01-02")
	} else if f.Year > 0 && (f.StartDate == "" || f.EndDate == "") {
		f.StartDate = fmt.Sprintf("%04d-01-01", f.Year)
		f.EndDate = fmt.Sprintf("%04d-12-31", f.Year)
	}

	query := s.DB.Model(&domain.JournalEntry{}).Preload("Items.Account")

	if f.StartDate != "" && f.EndDate != "" {
		query = query.Where("date BETWEEN ? AND ?", f.StartDate+" 00:00:00", f.EndDate+" 23:59:59")
	} else if f.StartDate != "" {
		query = query.Where("date >= ?", f.StartDate+" 00:00:00")
	} else if f.EndDate != "" {
		query = query.Where("date <= ?", f.EndDate+" 23:59:59")
	}

	if f.Search != "" {
		pattern := "%" + strings.ToLower(f.Search) + "%"
		query = query.Where("LOWER(description) LIKE ? OR LOWER(reference) LIKE ? OR LOWER(entry_number) LIKE ?", pattern, pattern, pattern)
	}
	if f.Location != "" && !strings.EqualFold(f.Location, "Semua Toko") {
		query = query.Where("location = ?", f.Location)
	}
	if strings.TrimSpace(f.CostCenter) != "" {
		query = query.Where("cost_center = ?", strings.TrimSpace(f.CostCenter))
	}
	if strings.EqualFold(f.Status, "checked") {
		query = query.Where("is_checked = true")
	} else if strings.EqualFold(f.Status, "unchecked") {
		query = query.Where("is_checked = false")
	}
	if strings.TrimSpace(f.JournalStatus) != "" {
		query = query.Where("UPPER(status) = ?", strings.ToUpper(strings.TrimSpace(f.JournalStatus)))
	}
	if strings.TrimSpace(f.EntryType) != "" {
		query = query.Where("UPPER(entry_type) = ?", strings.ToUpper(strings.TrimSpace(f.EntryType)))
	}
	if strings.EqualFold(f.Source, "manual") {
		query = query.Where("is_manual = true")
	} else if strings.EqualFold(f.Source, "auto") {
		query = query.Where("is_manual = false")
	}
	query = applyJournalShiftFilter(query, f.Shift)

	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	page := f.Page
	if page < 1 {
		page = 1
	}
	limit := f.Limit
	if limit < 1 {
		limit = 20
	}
	offset := (page - 1) * limit

	err := query.Order("date desc, id desc").Limit(limit).Offset(offset).Find(&entries).Error
	if err == nil {
		populateJournalSourceLinks(s.DB, entries)
	}
	return entries, total, err
}

func (s *AccountingService) GetJournalEntryByID(id uint) (*domain.JournalEntry, error) {
	s.EnsureJournalShiftsSynced()
	var entry domain.JournalEntry
	if err := s.DB.Preload("Items.Account").First(&entry, id).Error; err != nil {
		return nil, errors.New("jurnal transaksi tidak ditemukan")
	}
	single := []domain.JournalEntry{entry}
	populateJournalSourceLinks(s.DB, single)
	entry = single[0]
	return &entry, nil
}

func (s *AccountingService) DeleteJournalEntry(id uint, optionalActor ...domain.AccountingActor) error {
	var entry domain.JournalEntry
	if err := s.DB.First(&entry, id).Error; err != nil {
		return errors.New("jurnal transaksi tidak ditemukan")
	}

	// Immutability Guard: Hanya jurnal berstatus DRAFT yang boleh dihapus langsung!
	if !strings.EqualFold(entry.Status, "DRAFT") {
		return fmt.Errorf("jurnal %s berstatus %s tidak boleh dihapus permanen; gunakan fitur Void / Jurnal Pembalik agar jejak audit terjaga", entry.EntryNumber, entry.Status)
	}

	if err := s.EnsureDateInOpenPeriod(s.DB, entry.Date); err != nil {
		return err
	}

	if err := s.DB.Select("Items").Delete(&entry).Error; err != nil {
		return err
	}
	s.RecordAuditLog(s.DB, resolveActor(optionalActor...), "JOURNAL", entry.EntryNumber, "DELETE", fmt.Sprintf("Menghapus draft jurnal %s", entry.EntryNumber), nil)
	return nil
}

func (s *AccountingService) ToggleCheckJournal(id uint) (*domain.JournalEntry, error) {
	var entry domain.JournalEntry
	if err := s.DB.First(&entry, id).Error; err != nil {
		return nil, errors.New("jurnal transaksi tidak ditemukan")
	}
	entry.IsChecked = !entry.IsChecked
	if err := s.DB.Model(&entry).Update("is_checked", entry.IsChecked).Error; err != nil {
		return nil, err
	}
	s.DB.Preload("Items.Account").First(&entry, id)
	return &entry, nil
}

// -------------------------------------------------------------
// REKAPITULASI BUKU HARIAN (NERACA SALDO — HANYA POSTED/VOIDED)
// -------------------------------------------------------------

func (s *AccountingService) GetRekapitulasi(startDate, endDate, location string) (*domain.AccountingRecapResponse, error) {
	if startDate == "" || endDate == "" {
		now := time.Now()
		startDate = time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location()).Format("2006-01-02")
		endDate = now.Format("2006-01-02")
	}

	var accounts []domain.Account
	if err := s.DB.Where("is_header = false").Order("code asc").Find(&accounts).Error; err != nil {
		return nil, err
	}

	type aggRow struct {
		AccountID uint
		Debet     float64
		Kredit    float64
	}
	var aggs []aggRow
	q := s.DB.Table("journal_items").
		Select("journal_items.account_id, COALESCE(SUM(journal_items.debet), 0) AS debet, COALESCE(SUM(journal_items.kredit), 0) AS kredit").
		Joins("JOIN journal_entries ON journal_entries.id = journal_items.journal_entry_id").
		Where("journal_items.deleted_at IS NULL AND journal_entries.deleted_at IS NULL").
		Where("journal_entries.status IN ('POSTED', 'VOIDED')").
		Where("journal_entries.date BETWEEN ? AND ?", startDate+" 00:00:00", endDate+" 23:59:59")

	if location != "" && !strings.EqualFold(location, "Semua Toko") {
		q = q.Where("journal_entries.location = ?", location)
	}
	if err := q.Group("journal_items.account_id").Scan(&aggs).Error; err != nil {
		return nil, err
	}

	aggMap := make(map[uint]aggRow, len(aggs))
	for _, a := range aggs {
		aggMap[a.AccountID] = a
	}

	var recapItems []domain.AccountingRecapItem
	var grandDebet, grandKredit float64

	for _, acc := range accounts {
		a, ok := aggMap[acc.ID]
		if !ok || (a.Debet == 0 && a.Kredit == 0) {
			continue
		}
		d := roundMoney(a.Debet)
		k := roundMoney(a.Kredit)
		recapItems = append(recapItems, domain.AccountingRecapItem{
			AccountID:   acc.ID,
			AccountCode: acc.Code,
			AccountName: acc.Name,
			AccountType: acc.Type,
			TotalDebet:  d,
			TotalKredit: k,
		})
		grandDebet = roundMoney(grandDebet + d)
		grandKredit = roundMoney(grandKredit + k)
	}

	diff := roundMoney(grandDebet - grandKredit)
	isBalanced := diff >= -0.01 && diff <= 0.01

	return &domain.AccountingRecapResponse{
		StartDate:   startDate,
		EndDate:     endDate,
		Items:       recapItems,
		TotalDebet:  grandDebet,
		TotalKredit: grandKredit,
		Difference:  diff,
		IsBalanced:  isBalanced,
	}, nil
}

// -------------------------------------------------------------
// BUKU BESAR (GENERAL LEDGER — HANYA POSTED/VOIDED)
// -------------------------------------------------------------

func (s *AccountingService) GetGeneralLedger(accountID uint, startDate, endDate, location string, optionalShift ...string) ([]domain.LedgerAccountCard, error) {
	s.EnsureJournalShiftsSynced()
	shiftFilter := ""
	if len(optionalShift) > 0 {
		shiftFilter = strings.TrimSpace(optionalShift[0])
	}
	if startDate == "" || endDate == "" {
		now := time.Now()
		startDate = time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location()).Format("2006-01-02")
		endDate = now.Format("2006-01-02")
	}

	var accounts []domain.Account
	if accountID > 0 {
		var a domain.Account
		if err := s.DB.First(&a, accountID).Error; err != nil {
			return nil, errors.New("akun tidak ditemukan")
		}
		accounts = append(accounts, a)
	} else {
		if err := s.DB.Where("is_header = false").Order("code asc").Find(&accounts).Error; err != nil {
			return nil, err
		}
	}

	if len(accounts) == 0 {
		return []domain.LedgerAccountCard{}, nil
	}

	accountIDs := make([]uint, 0, len(accounts))
	for _, acc := range accounts {
		accountIDs = append(accountIDs, acc.ID)
	}

	// 1. Batched query saldo sebelum periode (hanya jurnal POSTED/VOIDED)
	type priorAgg struct {
		AccountID uint
		Debet     float64
		Kredit    float64
	}
	var priorAggs []priorAgg
	priorQ := s.DB.Table("journal_items").
		Select("journal_items.account_id, COALESCE(SUM(journal_items.debet), 0) AS debet, COALESCE(SUM(journal_items.kredit), 0) AS kredit").
		Joins("JOIN journal_entries ON journal_entries.id = journal_items.journal_entry_id").
		Where("journal_items.deleted_at IS NULL AND journal_entries.deleted_at IS NULL").
		Where("journal_entries.status IN ('POSTED', 'VOIDED')").
		Where("journal_items.account_id IN ? AND journal_entries.date < ?", accountIDs, startDate+" 00:00:00")

	if location != "" && !strings.EqualFold(location, "Semua Toko") {
		priorQ = priorQ.Where("journal_entries.location = ?", location)
	}
	if err := priorQ.Group("journal_items.account_id").Scan(&priorAggs).Error; err != nil {
		return nil, err
	}

	priorMap := make(map[uint]priorAgg, len(priorAggs))
	for _, p := range priorAggs {
		priorMap[p.AccountID] = p
	}

	// 2. Batched query seluruh mutasi periode (hanya jurnal POSTED/VOIDED)
	type rowResult struct {
		ID          uint
		AccountID   uint
		Date        time.Time
		EntryNumber string
		Status      string
		Description string
		Reference   string
		Shift       *uint
		EntryType   string
		IsManual    bool
		Location    string
		Debet       float64
		Kredit      float64
	}
	var allRows []rowResult
	rowsQ := s.DB.Table("journal_items").
		Select("journal_items.id, journal_items.account_id, journal_entries.date, journal_entries.entry_number, journal_entries.status, COALESCE(NULLIF(journal_items.description, ''), journal_entries.description) as description, journal_entries.reference, journal_entries.shift, journal_entries.entry_type, journal_entries.is_manual, journal_entries.location, journal_items.debet, journal_items.kredit").
		Joins("JOIN journal_entries ON journal_entries.id = journal_items.journal_entry_id").
		Where("journal_items.deleted_at IS NULL AND journal_entries.deleted_at IS NULL").
		Where("journal_entries.status IN ('POSTED', 'VOIDED')").
		Where("journal_items.account_id IN ? AND journal_entries.date BETWEEN ? AND ?", accountIDs, startDate+" 00:00:00", endDate+" 23:59:59")

	if location != "" && !strings.EqualFold(location, "Semua Toko") {
		rowsQ = rowsQ.Where("journal_entries.location = ?", location)
	}
	rowsQ = applyJournalShiftFilter(rowsQ, shiftFilter)
	if err := rowsQ.Order("journal_entries.date asc, journal_items.id asc").Scan(&allRows).Error; err != nil {
		return nil, err
	}

	rowsByAcc := make(map[uint][]rowResult, len(accounts))
	for _, r := range allRows {
		rowsByAcc[r.AccountID] = append(rowsByAcc[r.AccountID], r)
	}

	cards := make([]domain.LedgerAccountCard, 0, len(accounts))
	for _, acc := range accounts {
		prior := priorMap[acc.ID]
		initialBal := roundMoney(acc.InitialBalance)
		if acc.NormalPosition == "DEBET" {
			initialBal = roundMoney(initialBal + (prior.Debet - prior.Kredit))
		} else {
			initialBal = roundMoney(initialBal + (prior.Kredit - prior.Debet))
		}

		accRows := rowsByAcc[acc.ID]
		txItems := make([]domain.LedgerTransactionItem, 0, len(accRows))
		currentBal := initialBal
		var totalDebet, totalKredit float64

		for _, r := range accRows {
			d := roundMoney(r.Debet)
			k := roundMoney(r.Kredit)
			if acc.NormalPosition == "DEBET" {
				currentBal = roundMoney(currentBal + (d - k))
			} else {
				currentBal = roundMoney(currentBal + (k - d))
			}

			totalDebet = roundMoney(totalDebet + d)
			totalKredit = roundMoney(totalKredit + k)

			txItems = append(txItems, domain.LedgerTransactionItem{
				ID:          r.ID,
				Date:        r.Date,
				EntryNumber: r.EntryNumber,
				Status:      r.Status,
				Description: r.Description,
				Reference:   r.Reference,
				Shift:       r.Shift,
				EntryType:   r.EntryType,
				IsManual:    r.IsManual,
				SourceLabel: ResolveJournalSourceLabel(r.EntryType, r.EntryNumber, r.IsManual),
				Location:    r.Location,
				Debet:       d,
				Kredit:      k,
				Balance:     currentBal,
			})
		}

		if accountID == 0 && len(txItems) == 0 && initialBal == 0 {
			continue
		}

		cards = append(cards, domain.LedgerAccountCard{
			AccountID:       acc.ID,
			AccountCode:     acc.Code,
			AccountName:     acc.Name,
			AccountType:     acc.Type,
			NormalPosition:  acc.NormalPosition,
			StartingBalance: initialBal,
			Transactions:    txItems,
			TotalDebet:      totalDebet,
			TotalKredit:     totalKredit,
			EndingBalance:   currentBal,
		})
	}

	return cards, nil
}

// -------------------------------------------------------------
// AUTOMATIC JOURNAL POSTING HELPERS (SEAMLESS DOUBLE ENTRY)
// -------------------------------------------------------------

func (s *AccountingService) AutoPostSalesJournal(tx *gorm.DB, invoice string, paymentMethod string, totalNetto, amountPaid float64, isDp bool, date time.Time, location ...string) {
	if tx == nil {
		tx = s.DB
	}

	entryNumber := fmt.Sprintf("JV-SALES-%s", invoice)

	var existing domain.JournalEntry
	if err := tx.Where("entry_number = ?", entryNumber).First(&existing).Error; err == nil {
		return
	}

	paid := roundMoney(totalNetto)
	if isDp && amountPaid > 0 {
		paid = roundMoney(amountPaid)
	}
	if paid <= 0 {
		return
	}

	var pms []domain.PaymentMethod
	_ = tx.Where("sales_id IN (SELECT id FROM sales WHERE invoice = ? AND deleted_at IS NULL)", invoice).
		Order("id asc").Find(&pms).Error

	debetItems := s.buildSalesDebetItems(tx, pms, paymentMethod, paid)
	if len(debetItems) == 0 {
		return
	}

	salesAcc, _, _ := s.findOrCreateStandardAccount(tx, "4101", "PENJUALAN", "REVENUE", "KREDIT", "Pendapatan Hasil Penjualan Barang")
	ppnAcc, _, _ := s.findOrCreateStandardAccount(tx, "2104", "PPN KELUARAN", "LIABILITY", "KREDIT", "Pajak Pertambahan Nilai Keluaran 11%")
	if salesAcc.ID == 0 {
		return
	}

	dppPenjualan := math.Round(paid / 1.11)
	ppnKeluaran := roundMoney(paid - dppPenjualan)

	loc := "Toko Utama"
	if len(location) > 0 && strings.TrimSpace(location[0]) != "" {
		loc = strings.TrimSpace(location[0])
	}

	for i := range debetItems {
		debetItems[i].Branch = loc
	}

	items := make([]domain.JournalItem, 0, len(debetItems)+2)
	items = append(items, debetItems...)

	if ppnAcc.ID > 0 && ppnKeluaran > 0 {
		items = append(items,
			domain.JournalItem{
				AccountID:   salesAcc.ID,
				Description: "Pendapatan Penjualan",
				Branch:      loc,
				Debet:       0,
				Kredit:      dppPenjualan,
			},
			domain.JournalItem{
				AccountID:   ppnAcc.ID,
				Description: "PPN Keluaran (11%)",
				Branch:      loc,
				Debet:       0,
				Kredit:      ppnKeluaran,
			},
		)
	} else {
		items = append(items, domain.JournalItem{
			AccountID:   salesAcc.ID,
			Description: "Pendapatan Penjualan",
			Branch:      loc,
			Debet:       0,
			Kredit:      paid,
		})
	}

	salesShift := lookupSalesShift(tx, invoice)
	now := time.Now()
	entry := domain.JournalEntry{
		EntryNumber: entryNumber,
		Date:        date,
		Description: fmt.Sprintf("PENJUALAN NOTA %s (%s)", invoice, paymentMethod),
		Reference:   invoice,
		Location:    loc,
		Shift:       salesShift,
		Status:      "POSTED",
		EntryType:   "AUTO_SALES",
		IsManual:    false,
		CreatedBy:   "SYSTEM",
		PostedBy:    "SYSTEM",
		PostedAt:    &now,
		Items:       items,
	}

	_ = tx.Create(&entry).Error
}

func (s *AccountingService) AutoPostExpenseJournal(tx *gorm.DB, nota, deskripsi, kategori, location string, total float64, date time.Time, expenseID ...uint) error {
	if tx == nil {
		tx = s.DB
	}

	total = roundMoney(total)
	if total <= 0 {
		return nil
	}

	var kasAcc domain.Account
	if err := tx.Where("is_header = false AND (code = ? OR LOWER(name) = ?)", "1101", "kas").First(&kasAcc).Error; err != nil || kasAcc.ID == 0 {
		if err := tx.Unscoped().Where("is_header = false AND (code = ? OR LOWER(name) = ?)", "1101", "kas").First(&kasAcc).Error; err == nil && kasAcc.ID > 0 {
			if kasAcc.DeletedAt.Valid {
				_ = tx.Unscoped().Model(&domain.Account{}).Where("id = ?", kasAcc.ID).Update("deleted_at", nil).Error
			}
		} else if err := tx.Where("is_header = false AND type = ?", "ASSET").First(&kasAcc).Error; err != nil || kasAcc.ID == 0 {
			return errors.New("akun kas/aset tidak ditemukan di sistem")
		}
	}

	candidateNames := []string{"BIAYA LAIN LAIN"}
	descUpper := strings.ToUpper(deskripsi + " " + kategori)

	switch {
	case strings.Contains(descUpper, "THR") || strings.Contains(descUpper, "TUNJANGAN HARI RAYA"):
		candidateNames = []string{"BIAYA TUNJANGAN HARI RAYA"}
	case strings.Contains(descUpper, "LISTRIK") || strings.Contains(descUpper, "PLN"):
		candidateNames = []string{"BIAYA LISTRIK"}
	case strings.Contains(descUpper, "GAJI") || strings.Contains(descUpper, "UPAH"):
		candidateNames = []string{"BIAYA GAJI PEGAWAI", "GAJI PEGAWAI"}
	case strings.Contains(descUpper, "BBM") || strings.Contains(descUpper, "BAHAN BAKAR") || strings.Contains(descUpper, "BENSIN") || strings.Contains(descUpper, "PERTALITE") || strings.Contains(descUpper, "PERTAMAX") || strings.Contains(descUpper, "SOLAR"):
		candidateNames = []string{"BIAYA BAHAN BAKAR"}
	case strings.Contains(descUpper, "KONSUMSI") || strings.Contains(descUpper, "MAKAN") || strings.Contains(descUpper, "MINUM") || strings.Contains(descUpper, "SATE") || strings.Contains(descUpper, "RUJAK") || strings.Contains(descUpper, "MIXUE"):
		candidateNames = []string{"BIAYA KONSUMSI"}
	case strings.Contains(descUpper, "SAMSAT") || strings.Contains(descUpper, "PAJAK KENDARAAN"):
		candidateNames = []string{"BIAYA SAMSAT KENDARAAN"}
	case strings.Contains(descUpper, "KENDARAAN") || strings.Contains(descUpper, "SERVIS") || strings.Contains(descUpper, "SERVICE") || strings.Contains(descUpper, "BENGKEL") || strings.Contains(descUpper, "OLI"):
		candidateNames = []string{"BIAYA OPERASIONAL KENDARAAN"}
	case strings.Contains(descUpper, "EKSPEDISI") || strings.Contains(descUpper, "ONGKIR") || strings.Contains(descUpper, "ANGKUT"):
		candidateNames = []string{"BIAYA EKSPEDISI"}
	case strings.Contains(descUpper, "INTERNET") || strings.Contains(descUpper, "WIFI") || strings.Contains(descUpper, "INDIHOME"):
		candidateNames = []string{"BIAYA INTERNET"}
	case strings.Contains(descUpper, "PULSA") || strings.Contains(descUpper, "KUOTA") || strings.Contains(descUpper, "PAKET DATA"):
		candidateNames = []string{"BIAYA PULSA", "BIAYA TELKOM"}
	case strings.Contains(descUpper, "TELKOM") || strings.Contains(descUpper, "TELEPON"):
		candidateNames = []string{"BIAYA TELKOM"}
	case strings.Contains(descUpper, "PDAM"):
		candidateNames = []string{"BIAYA PDAM"}
	case strings.Contains(descUpper, "SAMPAH") || strings.Contains(descUpper, "KEBERSIHAN"):
		candidateNames = []string{"BIAYA IURAN SAMPAH", "IURAN SAMPAH"}
	case strings.Contains(descUpper, "SERAGAM"):
		candidateNames = []string{"BIAYA BAJU SERAGAM KARYAWAN"}
	case strings.Contains(descUpper, "APLIKASI") || strings.Contains(descUpper, "SOFTWARE"):
		candidateNames = []string{"BIAYA APLIKASI"}
	case strings.Contains(descUpper, "IKLAN") || strings.Contains(descUpper, "PROMOSI"):
		candidateNames = []string{"BIAYA IKLAN"}
	case strings.Contains(descUpper, "CANANG") || strings.Contains(descUpper, "BANTEN") || strings.Contains(descUpper, "SEMBAHYANG"):
		candidateNames = []string{"BIAYA CANANG"}
	case strings.Contains(descUpper, "BPJS KETENAGAKERJAAN"):
		candidateNames = []string{"BPJS KETENAGAKERJAAN"}
	case strings.Contains(descUpper, "BPJS"):
		candidateNames = []string{"BPJS KESEHATAN"}
	case strings.Contains(descUpper, "SUMBANGAN") || strings.Contains(descUpper, "DONASI") || strings.Contains(descUpper, "PUNIA"):
		candidateNames = []string{"BIAYA SUMBANGAN"}
	case strings.Contains(descUpper, "BUNGA"):
		candidateNames = []string{"BIAYA BUNGA"}
	case strings.Contains(descUpper, "ADMIN"):
		candidateNames = []string{"BIAYA ADMINISTRASI BANK"}
	case strings.Contains(descUpper, "TOKO") || strings.Contains(descUpper, "PLASTIK") || strings.Contains(descUpper, "KERTAS") || strings.Contains(descUpper, "ATK"):
		candidateNames = []string{"BIAYA KEPERLUAN TOKO"}
	}

	var expAcc domain.Account
	for _, cand := range candidateNames {
		if err := tx.Where("is_header = false AND LOWER(name) = ?", strings.ToLower(cand)).First(&expAcc).Error; err == nil && expAcc.ID > 0 {
			break
		}
	}
	if expAcc.ID == 0 {
		expAcc, _, _ = s.findOrCreateStandardAccount(tx, "6132", "BIAYA LAIN LAIN", "EXPENSE", "DEBET", "Beban Operasional Lain-lain")
	}

	cleanNota := strings.TrimSpace(nota)
	if cleanNota == "" {
		cleanNota = "EXP"
	}
	if location == "" {
		location = "Toko Utama"
	}

	uuidPart := strings.ReplaceAll(uuid.New().String(), "-", "")[:8]
	var entryNumber string
	if len(expenseID) > 0 && expenseID[0] > 0 {
		entryNumber = fmt.Sprintf("JV-EXP-ID%d-%s-%s", expenseID[0], date.Format("20060102"), strings.ToUpper(uuidPart))
	} else {
		entryNumber = fmt.Sprintf("JV-EXP-%s-%s", date.Format("20060102"), strings.ToUpper(uuidPart))
	}

	desc := strings.TrimSpace(deskripsi)
	if desc == "" {
		desc = kategori
	}

	var expShift *uint
	if len(expenseID) > 0 && expenseID[0] > 0 {
		expShift = lookupExpenseShift(tx, expenseID[0])
	}
	now := time.Now()
	entry := domain.JournalEntry{
		EntryNumber: entryNumber,
		Date:        date,
		Description: fmt.Sprintf("BIAYA OPERASIONAL: %s", desc),
		Reference:   cleanNota,
		Location:    location,
		Shift:       expShift,
		Status:      "POSTED",
		EntryType:   "AUTO_EXPENSE",
		IsManual:    false,
		CreatedBy:   "SYSTEM",
		PostedBy:    "SYSTEM",
		PostedAt:    &now,
		Items: []domain.JournalItem{
			{
				AccountID:   expAcc.ID,
				Description: desc,
				Branch:      location,
				Debet:       total,
				Kredit:      0,
			},
			{
				AccountID:   kasAcc.ID,
				Description: "Pengeluaran Kas",
				Branch:      location,
				Debet:       0,
				Kredit:      total,
			},
		},
	}
	return tx.Create(&entry).Error
}

func (s *AccountingService) AutoPostPurchaseJournal(tx *gorm.DB, nota string, total float64, date time.Time, location ...string) {
	if tx == nil {
		tx = s.DB
	}

	total = roundMoney(total)
	buyAcc, _, _ := s.findOrCreateStandardAccount(tx, "5101", "PEMBELIAN", "EXPENSE", "DEBET", "Pembelian Stok Barang Dagangan")
	kasAcc, _, _ := s.findOrCreateStandardAccount(tx, "1101", "KAS", "ASSET", "DEBET", "Kas Tunai Toko")

	if buyAcc.ID == 0 || kasAcc.ID == 0 {
		return
	}

	cleanNota := strings.TrimSpace(nota)
	if cleanNota == "" {
		cleanNota = "BUY"
	}

	loc := "Toko Utama"
	if len(location) > 0 && strings.TrimSpace(location[0]) != "" {
		loc = strings.TrimSpace(location[0])
	}

	now := time.Now()
	uuidPart := strings.ReplaceAll(uuid.New().String(), "-", "")[:8]
	entryNumber := fmt.Sprintf("JV-BUY-%s-%s", cleanNota, strings.ToUpper(uuidPart))

	entry := domain.JournalEntry{
		EntryNumber: entryNumber,
		Date:        date,
		Description: fmt.Sprintf("PEMBELIAN STOK BARANG NOTA %s", nota),
		Reference:   nota,
		Location:    loc,
		Status:      "POSTED",
		EntryType:   "AUTO_PURCHASE",
		IsManual:    false,
		CreatedBy:   "SYSTEM",
		PostedBy:    "SYSTEM",
		PostedAt:    &now,
		Items: []domain.JournalItem{
			{
				AccountID:   buyAcc.ID,
				Description: "Pembelian Barang Dagang",
				Branch:      loc,
				Debet:       total,
				Kredit:      0,
			},
			{
				AccountID:   kasAcc.ID,
				Description: "Kas Pembelian",
				Branch:      loc,
				Debet:       0,
				Kredit:      total,
			},
		},
	}
	_ = tx.Create(&entry).Error
}

// SyncMissingExpenseJournals memeriksa tabel expenses dan membuat jurnal buku harian bagi yang belum tercatat.
func (s *AccountingService) SyncMissingExpenseJournals(optionalTx ...*gorm.DB) (int, error) {
	db := s.DB
	if len(optionalTx) > 0 && optionalTx[0] != nil {
		db = optionalTx[0]
	}

	var expenses []domain.Expense
	if err := db.Order("tanggal asc, id asc").Find(&expenses).Error; err != nil {
		return 0, err
	}

	syncedCount := 0
	for _, exp := range expenses {
		if exp.Total <= 0 {
			continue
		}

		cleanNota := strings.TrimSpace(exp.Nota)
		if cleanNota == "" {
			cleanNota = fmt.Sprintf("EXP-%d", exp.ID)
		}
		loc := strings.TrimSpace(exp.Location)
		if loc == "" {
			loc = "Toko Utama"
		}
		desc := strings.TrimSpace(exp.Deskripsi)
		if desc == "" {
			desc = strings.TrimSpace(exp.Kategori)
		}
		expectedJournalDesc := fmt.Sprintf("BIAYA OPERASIONAL: %s", desc)

		var count int64
		idPrefix := fmt.Sprintf("JV-EXP-ID%d-%%", exp.ID)
		db.Model(&domain.JournalEntry{}).Where("entry_number LIKE ?", idPrefix).Count(&count)

		if count == 0 {
			db.Model(&domain.JournalEntry{}).
				Where("entry_number LIKE 'JV-EXP-%' AND entry_number NOT LIKE 'JV-EXP-ID%' AND reference = ? AND description = ? AND location = ?", cleanNota, expectedJournalDesc, loc).
				Count(&count)
		}

		if count == 0 {
			tgl := exp.Tanggal
			if tgl.IsZero() {
				tgl = exp.CreatedAt
			}
			err := s.AutoPostExpenseJournal(db, cleanNota, exp.Deskripsi, exp.Kategori, loc, exp.Total, tgl, exp.ID)
			if err == nil {
				syncedCount++
			}
		}
	}
	return syncedCount, nil
}

// -------------------------------------------------------------
// PIUTANG DAGANG (ACCOUNTS RECEIVABLE)
// -------------------------------------------------------------

func (s *AccountingService) GetAllPiutang(f domain.PiutangFilter) ([]domain.PiutangDagang, int64, error) {
	var records []domain.PiutangDagang
	var total int64

	query := s.DB.Model(&domain.PiutangDagang{}).Preload("Customer")

	if f.StartDate != "" && f.EndDate != "" {
		query = query.Where("tanggal BETWEEN ? AND ?", f.StartDate+" 00:00:00", f.EndDate+" 23:59:59")
	}
	if f.Status != "" {
		query = query.Where("LOWER(status) = ?", strings.ToLower(f.Status))
	}
	if strings.EqualFold(f.Source, "manual") {
		query = query.Where("is_manual = true")
	} else if strings.EqualFold(f.Source, "auto") {
		query = query.Where("is_manual = false")
	}
	if f.Search != "" {
		pat := "%" + strings.ToLower(f.Search) + "%"
		query = query.Where("LOWER(customer_name) LIKE ? OR LOWER(sales_invoice) LIKE ? OR LOWER(keterangan) LIKE ? OR customer_phone LIKE ?", pat, pat, pat, pat)
	}

	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	page := f.Page
	if page < 1 {
		page = 1
	}
	limit := f.Limit
	if limit < 1 {
		limit = 20
	}
	offset := (page - 1) * limit

	orderClause := "tanggal desc, id desc"
	if strings.EqualFold(f.GroupBy, "phone") {
		orderClause = "customer_phone asc, tanggal asc, id asc"
	}

	err := query.Order(orderClause).Limit(limit).Offset(offset).Find(&records).Error
	return records, total, err
}

func (s *AccountingService) CreatePiutang(req domain.PiutangDagangRequest) (*domain.PiutangDagang, error) {
	if req.CustomerName == "" {
		return nil, errors.New("nama pelanggan wajib diisi")
	}

	var tgl time.Time
	var err error
	if req.Tanggal != "" {
		tgl, err = time.Parse("2006-01-02", req.Tanggal)
		if err != nil {
			tgl = time.Now()
		}
	} else {
		tgl = time.Now()
	}

	saldoAkhir := roundMoney(req.SaldoAwal + req.Debet - req.Kredit)
	status := req.Status
	if status == "" {
		if saldoAkhir <= 0 {
			status = "Lunas"
		} else {
			status = "Belum Lunas"
		}
	}

	var dueDate *time.Time
	if strings.TrimSpace(req.DueDate) != "" {
		if parsedDue, err := time.Parse("2006-01-02", strings.TrimSpace(req.DueDate)); err == nil {
			dueDate = &parsedDue
		}
	}
	if dueDate == nil {
		d := tgl.AddDate(0, 0, 30)
		dueDate = &d
	}
	loc := strings.TrimSpace(req.Location)
	if strings.EqualFold(loc, "Semua Toko") {
		loc = ""
	}

	piutang := domain.PiutangDagang{
		CustomerID:    req.CustomerID,
		CustomerName:  req.CustomerName,
		CustomerPhone: req.CustomerPhone,
		SalesInvoice:  req.SalesInvoice,
		Tanggal:       tgl,
		DueDate:       dueDate,
		Location:      loc,
		SaldoAwal:     roundMoney(req.SaldoAwal),
		Debet:         roundMoney(req.Debet),
		Kredit:        roundMoney(req.Kredit),
		SaldoAkhir:    saldoAkhir,
		Keterangan:    req.Keterangan,
		Status:        status,
		IsManual:      true,
	}

	if err := s.DB.Create(&piutang).Error; err != nil {
		return nil, err
	}
	return &piutang, nil
}

func (s *AccountingService) UpdatePiutang(id uint, req domain.PiutangDagangRequest) (*domain.PiutangDagang, error) {
	var piutang domain.PiutangDagang
	if err := s.DB.First(&piutang, id).Error; err != nil {
		return nil, errors.New("data piutang tidak ditemukan")
	}

	if req.CustomerName != "" {
		piutang.CustomerName = req.CustomerName
	}
	if req.CustomerPhone != "" {
		piutang.CustomerPhone = req.CustomerPhone
	}
	if req.SalesInvoice != "" {
		piutang.SalesInvoice = req.SalesInvoice
	}
	if req.Tanggal != "" {
		if t, err := time.Parse("2006-01-02", req.Tanggal); err == nil {
			piutang.Tanggal = t
		}
	}
	if strings.TrimSpace(req.DueDate) != "" {
		if parsedDue, err := time.Parse("2006-01-02", strings.TrimSpace(req.DueDate)); err == nil {
			piutang.DueDate = &parsedDue
		}
	}
	if strings.TrimSpace(req.Location) != "" && !strings.EqualFold(strings.TrimSpace(req.Location), "Semua Toko") {
		piutang.Location = strings.TrimSpace(req.Location)
	}
	if req.Keterangan != "" {
		piutang.Keterangan = req.Keterangan
	}

	piutang.SaldoAwal = roundMoney(req.SaldoAwal)
	piutang.Debet = roundMoney(req.Debet)
	piutang.Kredit = roundMoney(req.Kredit)
	piutang.SaldoAkhir = roundMoney(piutang.SaldoAwal + piutang.Debet - piutang.Kredit)

	if req.Status != "" {
		piutang.Status = req.Status
	} else {
		if piutang.SaldoAkhir <= 0 {
			piutang.Status = "Lunas"
		} else {
			piutang.Status = "Belum Lunas"
		}
	}

	if err := s.DB.Save(&piutang).Error; err != nil {
		return nil, err
	}
	return &piutang, nil
}

func (s *AccountingService) DeletePiutang(id uint) error {
	return s.DB.Delete(&domain.PiutangDagang{}, id).Error
}

func (s *AccountingService) AutoRecordSalesPiutang(tx *gorm.DB, customerID *uint, custName, custPhone, invoice string, totalNetto, amountPaid float64, date time.Time, location ...string) {
	if tx == nil {
		tx = s.DB
	}

	cleanInv := strings.TrimSpace(invoice)
	var existing domain.PiutangDagang
	if err := tx.Where("sales_invoice = ?", cleanInv).First(&existing).Error; err == nil {
		return
	}

	sisaPiutang := roundMoney(totalNetto - amountPaid)
	status := "Belum Lunas"
	if sisaPiutang <= 0 {
		status = "Lunas"
	}

	var saldoAwal float64
	if custPhone != "" {
		var last domain.PiutangDagang
		if err := tx.Where("customer_phone = ?", custPhone).Order("tanggal desc, id desc").First(&last).Error; err == nil {
			saldoAwal = last.SaldoAkhir
		}
	}

	if date.IsZero() {
		date = time.Now()
	}
	dueDate := date.AddDate(0, 0, 30)
	loc := "Toko Utama"
	if len(location) > 0 && strings.TrimSpace(location[0]) != "" && !strings.EqualFold(strings.TrimSpace(location[0]), "Semua Toko") {
		loc = strings.TrimSpace(location[0])
	}

	p := domain.PiutangDagang{
		CustomerID:    customerID,
		CustomerName:  custName,
		CustomerPhone: custPhone,
		SalesInvoice:  cleanInv,
		Tanggal:       date,
		DueDate:       &dueDate,
		Location:      loc,
		SaldoAwal:     roundMoney(saldoAwal),
		Debet:         sisaPiutang,
		Kredit:        0,
		SaldoAkhir:    roundMoney(saldoAwal + sisaPiutang),
		Keterangan:    fmt.Sprintf("Piutang Penjualan Nota %s", invoice),
		Status:        status,
		IsManual:      false,
	}

	_ = tx.Create(&p).Error
}

func (s *AccountingService) AutoSettleSalesPiutang(tx *gorm.DB, invoice string, paymentAmount float64) {
	if tx == nil {
		tx = s.DB
	}

	cleanInv := strings.TrimSpace(invoice)
	var p domain.PiutangDagang
	if err := tx.Where("sales_invoice = ?", cleanInv).First(&p).Error; err != nil {
		return
	}

	p.Kredit = roundMoney(p.Kredit + paymentAmount)
	p.SaldoAkhir = roundMoney(p.SaldoAwal + p.Debet - p.Kredit)
	if p.SaldoAkhir <= 0 {
		p.Status = "Lunas"
		p.SaldoAkhir = 0
	}

	_ = tx.Save(&p).Error
}

// EnsureStandardAccounts memastikan seluruh 69 akun standar COA resmi, akun Header hierarkis,
// klasifikasi fiskal, pengaturan default, dan periode tahun buku tersedia tanpa menghapus akun manual.
func (s *AccountingService) EnsureStandardAccounts(tx *gorm.DB) (int, error) {
	if tx == nil {
		tx = s.DB
	}

	standardAccounts := StandardCOAAccounts()

	createdCount := 0
	for _, acc := range standardAccounts {
		_, createdOrRestored, err := s.findOrCreateStandardAccount(tx, acc.Code, acc.Name, acc.Type, acc.NormalPosition, acc.Description)
		if err == nil && createdOrRestored {
			createdCount++
		}
	}

	s.EnsureCOAEnrichmentAndDefaults(tx)
	return createdCount, nil
}

// SyncAllAccounting melakukan sinkronisasi ulang secara menyeluruh dengan aman untuk kebutuhan Fase 1, 2, & 3.
func (s *AccountingService) SyncAllAccounting(tx *gorm.DB, optionalActor ...domain.AccountingActor) (*domain.SyncAccountingSummary, error) {
	return s.SyncAllAccountingWithProgress(tx, nil, optionalActor...)
}

// SyncAllAccountingWithProgress menjalankan sinkronisasi menyeluruh Fase 1–3 dengan laporan progres real-time (8 tahap):
//  1. Melindungi 100% data manual (is_manual = true pada COA, Jurnal, Piutang, Utang) SERTA seluruh jurnal
//     modul Akuntansi Fase 2 & 3 (DEPRECIATION, CLOSING, OPNAME_ADJUST, REVERSING, OPENING_BALANCE,
//     AR_PAYMENT, AP_PAYMENT, CASH_RECEIPT/PAYMENT/TRANSFER, ASSET_DISPOSAL).
//     Hanya jurnal otomatis sumber POS aktif yang dibersihkan dan dibangun ulang.
//  2. Memastikan 69 COA standar + 11 Header hierarkis + klasifikasi fiskal + default settings + 8 Master Tarif Pajak.
//  3. Sinkronisasi Penjualan (BRI/BNI/Mandiri + PPN Keluaran) & Piutang Dagang (lengkap Location & DueDate untuk AR Aging).
//  4. Sinkronisasi Retur Penjualan disetujui & penyesuaian Piutang.
//  5. Sinkronisasi Pembelian & Utang Dagang (AP / AP Aging) secara idempotent.
//  6. Sinkronisasi Pengeluaran Operasional.
//  7. Sinkronisasi Stock Opname berstatus Completed yang belum terjurnal (OPNAME_ADJUST, idempotent).
//  8. Memastikan Periode Tahun Buku (12 bulan) untuk seluruh tahun transaksi historis + Audit Trail.
func (s *AccountingService) SyncAllAccountingWithProgress(
	tx *gorm.DB,
	onProgress func(domain.SyncProgressEvent),
	optionalActor ...domain.AccountingActor,
) (*domain.SyncAccountingSummary, error) {
	if tx == nil {
		tx = s.DB
	}

	if !s.syncRunning.CompareAndSwap(false, true) {
		return nil, errors.New("proses Sync-All Akuntansi sedang berjalan, mohon tunggu hingga selesai")
	}
	defer s.syncRunning.Store(false)

	const totalSteps = 8
	emit := func(step, percent int, stage, msg string, done bool, errStr string, sum *domain.SyncAccountingSummary) {
		if onProgress == nil {
			return
		}
		if percent < 0 {
			percent = 0
		}
		if percent > 100 {
			percent = 100
		}
		onProgress(domain.SyncProgressEvent{
			Step:       step,
			TotalSteps: totalSteps,
			Percent:    percent,
			Stage:      stage,
			Message:    msg,
			Done:       done,
			Error:      errStr,
			Summary:    sum,
		})
	}

	actor := resolveActor(optionalActor...)
	summary := &domain.SyncAccountingSummary{}

	emit(1, 3, "prepare", "Memulai sinkronisasi akuntansi & memverifikasi perlindungan data manual/sistem...", false, "", nil)

	err := tx.Transaction(func(trx *gorm.DB) error {
		// Tahap 1: Hitung data yang dilindungi & bersihkan HANYA jurnal sumber POS otomatis aktif
		posAutoEntryTypes := []string{
			"GENERAL", "AUTO_SALES", "AUTO_PURCHASE", "AUTO_EXPENSE", "AUTO_RETUR", "AUTO_PELUNASAN",
		}

		var preservedAccounts, preservedJournals, preservedPiutang, preservedUtang, preservedSystemJournals int64
		trx.Model(&domain.Account{}).Where("is_manual = ?", true).Count(&preservedAccounts)
		summary.PreservedManualAccounts = int(preservedAccounts)

		trx.Model(&domain.JournalEntry{}).Where("is_manual = ?", true).Count(&preservedJournals)
		summary.PreservedManualJournals = int(preservedJournals)

		trx.Model(&domain.PiutangDagang{}).Where("is_manual = ?", true).Count(&preservedPiutang)
		summary.PreservedManualPiutang = int(preservedPiutang)

		trx.Model(&domain.UtangDagang{}).Where("is_manual = ?", true).Count(&preservedUtang)
		summary.PreservedManualUtang = int(preservedUtang)

		// Jurnal sistem Fase 2 & 3 (Penyusutan, Tutup Buku, Opname, Reversing, Void) dilindungi penuh
		trx.Model(&domain.JournalEntry{}).
			Where("is_manual = ? AND (COALESCE(NULLIF(UPPER(TRIM(entry_type)), ''), 'GENERAL') NOT IN ? OR UPPER(COALESCE(status, '')) = 'VOIDED')", false, posAutoEntryTypes).
			Count(&preservedSystemJournals)
		summary.PreservedSystemJournals = int(preservedSystemJournals)

		emit(1, 8, "cleanup", fmt.Sprintf("Melindungi %d akun manual, %d jurnal manual, %d jurnal sistem (Penyusutan/Closing/Opname), & membersihkan jurnal POS lama...",
			summary.PreservedManualAccounts, summary.PreservedManualJournals, summary.PreservedSystemJournals), false, "", nil)

		var autoEntryIDs []uint
		if err := trx.Unscoped().Model(&domain.JournalEntry{}).
			Where("is_manual = ? AND COALESCE(NULLIF(UPPER(TRIM(entry_type)), ''), 'GENERAL') IN ? AND UPPER(COALESCE(status, 'POSTED')) != 'VOIDED'", false, posAutoEntryTypes).
			Pluck("id", &autoEntryIDs).Error; err != nil {
			return fmt.Errorf("gagal mengambil daftar jurnal otomatis lama: %w", err)
		}
		if len(autoEntryIDs) > 0 {
			var countItems int64
			trx.Unscoped().Model(&domain.JournalItem{}).Where("journal_entry_id IN ?", autoEntryIDs).Count(&countItems)
			if err := trx.Unscoped().Where("journal_entry_id IN ?", autoEntryIDs).Delete(&domain.JournalItem{}).Error; err != nil {
				return fmt.Errorf("gagal membersihkan rincian jurnal otomatis lama: %w", err)
			}
			summary.DeletedItems = int(countItems)

			if err := trx.Unscoped().Where("id IN ?", autoEntryIDs).Delete(&domain.JournalEntry{}).Error; err != nil {
				return fmt.Errorf("gagal membersihkan buku harian jurnal otomatis lama: %w", err)
			}
			summary.DeletedJournals = len(autoEntryIDs)
		}

		var countPiutang int64
		trx.Unscoped().Model(&domain.PiutangDagang{}).Where("is_manual = ?", false).Count(&countPiutang)
		if countPiutang > 0 {
			if err := trx.Unscoped().Where("is_manual = ?", false).Delete(&domain.PiutangDagang{}).Error; err != nil {
				return fmt.Errorf("gagal membersihkan piutang dagang otomatis lama: %w", err)
			}
			summary.DeletedPiutang = int(countPiutang)
		}

		// Tahap 2: Pastikan 69 COA standar, 11 Header, Pengaturan Default, & 8 Master Tarif Pajak
		emit(2, 16, "master_coa", "Memverifikasi 69 COA standar, hierarki Header, klasifikasi fiskal, & Master Tarif Pajak...", false, "", nil)
		accCreated, err := s.EnsureStandardAccounts(trx)
		if err != nil {
			return fmt.Errorf("gagal memastikan akun standar: %w", err)
		}
		summary.AccountsCreated = accCreated

		taxRatesEnsured, err := s.EnsureDefaultTaxRatesTx(trx)
		if err == nil {
			summary.TaxRatesEnsured = taxRatesEnsured
		}

		yearsSeen := map[int]bool{time.Now().Year(): true}

		// Tahap 3: Sinkronisasi Penjualan (Sales) & Piutang Dagang (dengan Location & DueDate untuk AR Aging)
		emit(3, 22, "sales", "Mengambil data penjualan POS untuk sinkronisasi Buku Harian & Piutang Dagang...", false, "", nil)
		var allSales []domain.Sales
		if err := trx.Preload("Customer").Order("created_at asc, id asc").Find(&allSales).Error; err != nil {
			return fmt.Errorf("gagal mengambil data penjualan: %w", err)
		}

		type invData struct {
			Invoice       string
			PaymentMethod string
			Location      string
			TotalNetto    float64
			AmountPaid    float64
			IsDp          bool
			IsBon         bool
			CustomerID    *uint
			CustomerName  string
			CustomerPhone string
			CreatedAt     time.Time
		}

		invMap := make(map[string]*invData)
		var invOrder []string

		for _, item := range allSales {
			inv := strings.TrimSpace(item.Invoice)
			if inv == "" {
				continue
			}
			if y := item.CreatedAt.Year(); y >= 2000 && y <= 2099 {
				yearsSeen[y] = true
			}

			if _, exists := invMap[inv]; !exists {
				custName := item.MemberName
				custPhone := ""
				if item.Customer.ID > 0 {
					custName = item.Customer.Name
					custPhone = item.Customer.PhoneNumber
				}

				loc := item.Location
				if loc == "" {
					loc = "Toko Utama"
				}

				invMap[inv] = &invData{
					Invoice:       inv,
					PaymentMethod: item.PaymentMethod,
					Location:      loc,
					TotalNetto:    0,
					AmountPaid:    item.AmountPaid,
					IsDp:          item.IsDp,
					IsBon:         item.IsBon,
					CustomerID:    item.CustomerID,
					CustomerName:  custName,
					CustomerPhone: custPhone,
					CreatedAt:     item.CreatedAt,
				}
				invOrder = append(invOrder, inv)
			}

			invMap[inv].TotalNetto += item.TotalNetto
			if item.AmountPaid > invMap[inv].AmountPaid {
				invMap[inv].AmountPaid = item.AmountPaid
			}
			if item.IsDp {
				invMap[inv].IsDp = true
			}
			if item.IsBon {
				invMap[inv].IsBon = true
			}
		}

		var activeRefundReturs []domain.Retur
		if err := trx.Preload("Sales").
			Where("sales_id IS NOT NULL AND approval_status = ? AND status NOT IN ? AND refund_amount > 0", "Approved", []string{"Retur Dibatalkan", "Retur Ditolak", "Dibatalkan (Nota Dihapus)"}).
			Find(&activeRefundReturs).Error; err == nil {
			for _, ret := range activeRefundReturs {
				if strings.EqualFold(strings.TrimSpace(ret.ReturType), "exchange") {
					continue
				}
				inv := strings.TrimSpace(ret.Sales.Invoice)
				if d, ok := invMap[inv]; ok {
					d.TotalNetto += ret.RefundAmount
					d.AmountPaid += ret.CashRefundAmount
					if ret.DebtReductionAmount > 0 && !d.IsBon && !d.IsDp {
						d.IsDp = true
					}
				}
			}
		}

		totalInvs := len(invOrder)
		invStep := totalInvs / 8
		if invStep < 25 {
			invStep = 25
		}
		for idxInv, inv := range invOrder {
			d := invMap[inv]
			entryNumber := fmt.Sprintf("JV-SALES-%s", d.Invoice)

			var count int64
			trx.Model(&domain.JournalEntry{}).Where("entry_number = ?", entryNumber).Count(&count)
			if count == 0 && d.TotalNetto > 0 {
				isCredit := d.IsDp || d.IsBon
				s.AutoPostSalesJournal(trx, d.Invoice, d.PaymentMethod, d.TotalNetto, d.AmountPaid, isCredit, d.CreatedAt, d.Location)
				summary.SalesSynced++
				summary.TotalNewJournals++
			}

			isPiutang := d.IsDp || d.IsBon || (d.AmountPaid < d.TotalNetto)
			if isPiutang {
				var pCount int64
				trx.Model(&domain.PiutangDagang{}).Where("is_manual = false AND sales_invoice = ?", d.Invoice).Count(&pCount)
				if pCount == 0 {
					s.AutoRecordSalesPiutang(trx, d.CustomerID, d.CustomerName, d.CustomerPhone, d.Invoice, d.TotalNetto, d.AmountPaid, d.CreatedAt, d.Location)
					summary.PiutangSynced++
				}
			}

			if totalInvs > 0 && ((idxInv+1)%invStep == 0 || idxInv+1 == totalInvs) {
				pct := 24 + ((idxInv+1)*24)/totalInvs
				emit(3, pct, "sales", fmt.Sprintf("Menyinkronkan penjualan & piutang: %d / %d nota...", idxInv+1, totalInvs), false, "", nil)
			}
		}

		// Tahap 4: Sinkronisasi Retur Penjualan yang Disetujui
		emit(4, 52, "retur", "Menyinkronkan jurnal Retur Penjualan & penyesuaian piutang...", false, "", nil)
		var approvedReturs []domain.Retur
		if err := trx.Preload("Sales").
			Where("sales_id IS NOT NULL AND approval_status = ? AND status NOT IN ? AND refund_amount > 0", "Approved", []string{"Retur Dibatalkan", "Retur Ditolak", "Dibatalkan (Nota Dihapus)"}).
			Order("created_at asc, id asc").
			Find(&approvedReturs).Error; err == nil {
			for _, ret := range approvedReturs {
				if strings.EqualFold(strings.TrimSpace(ret.ReturType), "exchange") {
					continue
				}
				inv := strings.TrimSpace(ret.Sales.Invoice)
				if inv == "" {
					continue
				}
				loc := ret.Location
				if loc == "" {
					loc = ret.Sales.Location
				}
				s.AutoPostReturJournal(trx, ret.ID, inv, ret.RefundMethod, ret.RefundAmount, ret.CashRefundAmount, ret.DebtReductionAmount, ret.CreatedAt, loc)
				if ret.DebtReductionAmount > 0 {
					s.AutoAdjustPiutangOnRetur(trx, inv, ret.DebtReductionAmount, ret.Reason)
				}
				summary.ReturSynced++
				summary.TotalNewJournals++
			}
		}

		// Tahap 5: Sinkronisasi Pembelian (Purchases) & Utang Dagang (AP / AP Aging)
		emit(5, 60, "purchases", "Menyinkronkan Pembelian & Utang Dagang (AP Aging)...", false, "", nil)
		var allPurchases []domain.Purchase
		if err := trx.Order("tanggal asc, id asc").Find(&allPurchases).Error; err != nil {
			return fmt.Errorf("gagal mengambil data pembelian: %w", err)
		}

		type purData struct {
			Nota     string
			Location string
			Total    float64
			Tanggal  time.Time
		}

		purMap := make(map[string]*purData)
		var purOrder []string

		for _, item := range allPurchases {
			nota := strings.TrimSpace(item.Nota)
			if nota == "" {
				continue
			}

			if _, exists := purMap[nota]; !exists {
				loc := item.Location
				if loc == "" {
					loc = "Toko Utama"
				}
				tgl := item.Tanggal
				if tgl.IsZero() {
					tgl = item.CreatedAt
				}
				if y := tgl.Year(); y >= 2000 && y <= 2099 {
					yearsSeen[y] = true
				}

				purMap[nota] = &purData{
					Nota:     nota,
					Location: loc,
					Total:    0,
					Tanggal:  tgl,
				}
				purOrder = append(purOrder, nota)
			}
			purMap[nota].Total += item.Total
		}

		totalPurs := len(purOrder)
		purStep := totalPurs / 5
		if purStep < 20 {
			purStep = 20
		}
		for idxPur, nota := range purOrder {
			d := purMap[nota]
			var count int64
			trx.Model(&domain.JournalEntry{}).Where("entry_number LIKE 'JV-BUY-%' AND reference = ?", d.Nota).Count(&count)
			if count == 0 && d.Total > 0 {
				s.AutoPostPurchaseJournal(trx, d.Nota, d.Total, d.Tanggal, d.Location)
				summary.PurchasesSynced++
				summary.TotalNewJournals++
			}
			if totalPurs > 0 && ((idxPur+1)%purStep == 0 || idxPur+1 == totalPurs) {
				pct := 62 + ((idxPur+1)*10)/totalPurs
				emit(5, pct, "purchases", fmt.Sprintf("Menyinkronkan jurnal pembelian: %d / %d nota...", idxPur+1, totalPurs), false, "", nil)
			}
		}

		utangSynced, err := s.syncUtangFromPurchasesTx(trx)
		if err != nil {
			return fmt.Errorf("gagal menyinkronkan utang dagang dari pembelian: %w", err)
		}
		summary.UtangSynced = utangSynced
		emit(5, 74, "purchases", fmt.Sprintf("Pembelian (%d nota) & Utang Dagang baru (%d faktur) selesai disinkronkan.", summary.PurchasesSynced, summary.UtangSynced), false, "", nil)

		// Tahap 6: Sinkronisasi Pengeluaran Operasional (Expenses)
		emit(6, 77, "expenses", "Menyinkronkan Pengeluaran Operasional ke Buku Harian...", false, "", nil)
		var allExpenses []domain.Expense
		if err := trx.Order("tanggal asc, id asc").Find(&allExpenses).Error; err != nil {
			return fmt.Errorf("gagal mengambil data pengeluaran: %w", err)
		}
		expSynced := 0
		totalExps := len(allExpenses)
		expStep := totalExps / 5
		if expStep < 25 {
			expStep = 25
		}
		for idxExp, exp := range allExpenses {
			if exp.Total <= 0 {
				continue
			}
			cleanNota := strings.TrimSpace(exp.Nota)
			if cleanNota == "" {
				cleanNota = fmt.Sprintf("EXP-%d", exp.ID)
			}
			tgl := exp.Tanggal
			if tgl.IsZero() {
				tgl = exp.CreatedAt
			}
			if y := tgl.Year(); y >= 2000 && y <= 2099 {
				yearsSeen[y] = true
			}
			loc := strings.TrimSpace(exp.Location)
			if loc == "" {
				loc = "Toko Utama"
			}
			if err := s.AutoPostExpenseJournal(trx, cleanNota, exp.Deskripsi, exp.Kategori, loc, exp.Total, tgl, exp.ID); err != nil {
				return fmt.Errorf("gagal membuat jurnal pengeluaran ID %d (%s): %w", exp.ID, cleanNota, err)
			}
			expSynced++
			if totalExps > 0 && ((idxExp+1)%expStep == 0 || idxExp+1 == totalExps) {
				pct := 78 + ((idxExp+1)*10)/totalExps
				emit(6, pct, "expenses", fmt.Sprintf("Menyinkronkan pengeluaran operasional: %d / %d catatan...", idxExp+1, totalExps), false, "", nil)
			}
		}
		summary.ExpensesSynced = expSynced
		summary.TotalNewJournals += expSynced

		// Tahap 7: Sinkronisasi Stock Opname Completed yang belum terjurnal (OPNAME_ADJUST, idempotent + savepoint aman)
		emit(7, 90, "opname", "Memeriksa sesi Stock Opname Completed untuk sinkronisasi jurnal selisih persediaan...", false, "", nil)
		var completedOpnames []domain.StockOpname
		if err := trx.Where("status = ?", "Completed").Order("completed_at asc, id asc").Find(&completedOpnames).Error; err == nil {
			for i := range completedOpnames {
				op := completedOpnames[i]
				if strings.TrimSpace(op.OpnameNo) == "" {
					continue
				}
				entryNo := fmt.Sprintf("JV-OPNAME-%s", op.OpnameNo)
				var cnt int64
				trx.Model(&domain.JournalEntry{}).Where("entry_number = ?", entryNo).Count(&cnt)
				if cnt > 0 {
					continue
				}
				// Gunakan nested transaction (SAVEPOINT) agar jika satu sesi ada di periode LOCKED tidak membatalkan keseluruhan sync
				_ = trx.Transaction(func(sp *gorm.DB) error {
					je, opErr := s.AutoPostStockOpnameJournal(sp, &op, nil, actor)
					if opErr != nil {
						return opErr
					}
					if je != nil {
						summary.OpnameSynced++
						summary.TotalNewJournals++
					}
					return nil
				})
			}
		}

		// Pastikan seluruh kolom shift pada jurnal otomatis tersinkronkan penuh dari sales/expenses/pelunasan
		_ = s.SyncJournalShiftsFromSources(trx)

		// Tahap 8: Pastikan Periode Tahun Buku untuk seluruh tahun transaksi historis & catat Audit Trail
		emit(8, 95, "periods_audit", "Memastikan periode tahun buku historis & mencatat Audit Trail...", false, "", nil)
		var sortedYears []int
		for y := range yearsSeen {
			sortedYears = append(sortedYears, y)
		}
		sort.Ints(sortedYears)
		for _, yr := range sortedYears {
			if periods, pErr := s.EnsureFiscalYearPeriods(trx, yr, actor); pErr == nil {
				summary.PeriodsEnsured += len(periods)
			}
		}

		s.RecordAuditLog(trx, actor, "SYNC", "ALL", "SYNC",
			fmt.Sprintf("Sync-All selesai: %d jurnal baru (Sales %d, Retur %d, Purchase %d, Expense %d, Opname %d), %d piutang, %d utang; dilindungi: %d akun manual, %d jurnal manual, %d jurnal sistem (Penyusutan/Closing/Opname), %d piutang manual, %d utang manual",
				summary.TotalNewJournals, summary.SalesSynced, summary.ReturSynced, summary.PurchasesSynced, summary.ExpensesSynced, summary.OpnameSynced,
				summary.PiutangSynced, summary.UtangSynced,
				summary.PreservedManualAccounts, summary.PreservedManualJournals, summary.PreservedSystemJournals, summary.PreservedManualPiutang, summary.PreservedManualUtang),
			summary)
		return nil
	})

	if err != nil {
		emit(totalSteps, 100, "error", "Sinkronisasi gagal: "+err.Error(), true, err.Error(), nil)
		return nil, err
	}

	emit(totalSteps, 100, "completed", "Sinkronisasi seluruh data akuntansi selesai dengan sukses!", true, "", summary)
	return summary, nil
}
