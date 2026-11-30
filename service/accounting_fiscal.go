package service

import (
	"backend-cashier/domain"
	"bytes"
	"encoding/csv"
	"encoding/xml"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"gorm.io/gorm"
)

// ============================================================================
// FASE 3.1 — MASTER KONTAK PAJAK (NPWP/NIK/PKP) & MASTER TARIF PAJAK
// ============================================================================

func (s *AccountingService) GetTaxContacts(search, contactType string) ([]domain.TaxContact, error) {
	q := s.DB.Model(&domain.TaxContact{})
	if strings.TrimSpace(contactType) != "" {
		q = q.Where("UPPER(contact_type) = ?", strings.ToUpper(strings.TrimSpace(contactType)))
	}
	if strings.TrimSpace(search) != "" {
		like := "%" + strings.ToLower(strings.TrimSpace(search)) + "%"
		q = q.Where("LOWER(name) LIKE ? OR LOWER(npwp) LIKE ? OR LOWER(nik) LIKE ?", like, like, like)
	}
	var list []domain.TaxContact
	err := q.Order("name asc, id desc").Limit(200).Find(&list).Error
	return list, err
}

func (s *AccountingService) CreateTaxContact(req domain.TaxContactRequest, actor domain.AccountingActor) (*domain.TaxContact, error) {
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return nil, errors.New("nama kontak pajak wajib diisi")
	}
	cType := strings.ToUpper(strings.TrimSpace(req.ContactType))
	if cType != "CUSTOMER" && cType != "VENDOR" && cType != "BOTH" {
		cType = "CUSTOMER"
	}
	c := domain.TaxContact{
		ContactType: cType,
		Name:        name,
		NPWP:        strings.TrimSpace(req.NPWP),
		NIK:         strings.TrimSpace(req.NIK),
		IsPKP:       req.IsPKP,
		Address:     strings.TrimSpace(req.Address),
		Phone:       strings.TrimSpace(req.Phone),
		Email:       strings.TrimSpace(req.Email),
		Notes:       strings.TrimSpace(req.Notes),
	}
	if err := s.DB.Create(&c).Error; err != nil {
		return nil, err
	}
	s.RecordAuditLog(s.DB, resolveActor(actor), "TAX_CONTACT", fmt.Sprintf("TC-%d", c.ID), "CREATE",
		fmt.Sprintf("Tambah Kontak Pajak %s (%s | NPWP: %s | PKP: %v)", c.Name, c.ContactType, c.NPWP, c.IsPKP), nil)
	return &c, nil
}

func (s *AccountingService) UpdateTaxContact(id uint, req domain.TaxContactRequest, actor domain.AccountingActor) (*domain.TaxContact, error) {
	var c domain.TaxContact
	if err := s.DB.First(&c, id).Error; err != nil {
		return nil, errors.New("kontak pajak tidak ditemukan")
	}
	if strings.TrimSpace(req.Name) != "" {
		c.Name = strings.TrimSpace(req.Name)
	}
	if strings.TrimSpace(req.ContactType) != "" {
		cType := strings.ToUpper(strings.TrimSpace(req.ContactType))
		if cType == "CUSTOMER" || cType == "VENDOR" || cType == "BOTH" {
			c.ContactType = cType
		}
	}
	c.NPWP = strings.TrimSpace(req.NPWP)
	c.NIK = strings.TrimSpace(req.NIK)
	c.IsPKP = req.IsPKP
	c.Address = strings.TrimSpace(req.Address)
	c.Phone = strings.TrimSpace(req.Phone)
	c.Email = strings.TrimSpace(req.Email)
	c.Notes = strings.TrimSpace(req.Notes)

	if err := s.DB.Save(&c).Error; err != nil {
		return nil, err
	}
	s.RecordAuditLog(s.DB, resolveActor(actor), "TAX_CONTACT", fmt.Sprintf("TC-%d", c.ID), "UPDATE",
		fmt.Sprintf("Update Kontak Pajak %s (NPWP: %s | PKP: %v)", c.Name, c.NPWP, c.IsPKP), nil)
	return &c, nil
}

func (s *AccountingService) DeleteTaxContact(id uint, actor domain.AccountingActor) error {
	var c domain.TaxContact
	if err := s.DB.First(&c, id).Error; err != nil {
		return errors.New("kontak pajak tidak ditemukan")
	}
	if err := s.DB.Delete(&c).Error; err != nil {
		return err
	}
	s.RecordAuditLog(s.DB, resolveActor(actor), "TAX_CONTACT", fmt.Sprintf("TC-%d", c.ID), "DELETE",
		fmt.Sprintf("Hapus Kontak Pajak %s", c.Name), nil)
	return nil
}

// resolveTaxAccountByNameOrCodeTx menemukan akun pajak secara akurat di dalam transaksi/DB aktif,
// baik di DB baru (kode fix 1105/2104/6115-6119) maupun DB legacy yang kodenya bergeser.
func (s *AccountingService) resolveTaxAccountByNameOrCodeTx(tx *gorm.DB, settingKey, accName, fallbackCode string) *domain.Account {
	if tx == nil {
		tx = s.DB
	}
	if settingKey != "" {
		var st domain.AccountingSetting
		if err := tx.Preload("Account").Where("key = ?", settingKey).First(&st).Error; err == nil && st.Account.ID > 0 {
			accCopy := st.Account
			return &accCopy
		}
	}
	var acc domain.Account
	if accName != "" {
		if err := tx.Where("LOWER(name) = ? AND is_header = false", strings.ToLower(accName)).First(&acc).Error; err == nil && acc.ID > 0 {
			return &acc
		}
	}
	if fallbackCode != "" {
		if err := tx.Where("code = ? AND is_header = false", fallbackCode).First(&acc).Error; err == nil && acc.ID > 0 {
			return &acc
		}
	}
	return nil
}

func (s *AccountingService) resolveTaxAccountByNameOrCode(settingKey, accName, fallbackCode string) *domain.Account {
	return s.resolveTaxAccountByNameOrCodeTx(s.DB, settingKey, accName, fallbackCode)
}

// EnsureDefaultTaxRates mengisi Master Tarif Pajak standar Indonesia secara non-destruktif (hanya jika belum ada).
func (s *AccountingService) EnsureDefaultTaxRates() error {
	_, err := s.EnsureDefaultTaxRatesTx(s.DB)
	return err
}

// EnsureDefaultTaxRatesTx menjalankan seeding non-destruktif 8 tarif pajak standar di dalam transaksi tx.
func (s *AccountingService) EnsureDefaultTaxRatesTx(tx *gorm.DB) (int, error) {
	if tx == nil {
		tx = s.DB
	}
	type rateSeed struct {
		settingKey string
		accName    string
		rate       domain.TaxRate
	}
	defaults := []rateSeed{
		{"default_ppn_keluaran", "PPN KELUARAN", domain.TaxRate{Code: "PPN_11", Name: "PPN Umum 11%", TaxType: "PPN", RatePercent: 11.0, AccountCode: "2104", ObjectCode: "010", IsFinal: false, IsActive: true, Description: "PPN Keluaran standar penyerahan BKP/JKP"}},
		{"default_ppn_masukan", "PPN MASUKAN", domain.TaxRate{Code: "PPN_MASUKAN_11", Name: "PPN Masukan 11%", TaxType: "PPN", RatePercent: 11.0, AccountCode: "1105", ObjectCode: "010", IsFinal: false, IsActive: true, Description: "PPN Masukan atas pembelian BKP/JKP"}},
		{"", "PPH PASAL 21", domain.TaxRate{Code: "PPH21_PEG", Name: "PPh Pasal 21 Karyawan", TaxType: "PPH21", RatePercent: 5.0, AccountCode: "6115", ObjectCode: "21-100-01", IsFinal: false, IsActive: true, Description: "Pemotongan PPh 21 Pegawai Tetap / Tidak Tetap"}},
		{"", "PPH PASAL 22", domain.TaxRate{Code: "PPH22_NIAGA", Name: "PPh Pasal 22", TaxType: "PPH22", RatePercent: 1.5, AccountCode: "6116", ObjectCode: "22-100-01", IsFinal: false, IsActive: true, Description: "Pemungutan PPh Pasal 22"}},
		{"", "PPH PASAL 23", domain.TaxRate{Code: "PPH23_JASA", Name: "PPh Pasal 23 Jasa (2%)", TaxType: "PPH23", RatePercent: 2.0, AccountCode: "6117", ObjectCode: "24-104-01", IsFinal: false, IsActive: true, Description: "Pemotongan PPh 23 atas jasa teknik/manajemen/lainnya"}},
		{"", "PPH PASAL 23 FINAL", domain.TaxRate{Code: "PPH4_2_UMKM", Name: "PPh Final UMKM 0,5% (PP 55/2022)", TaxType: "PPH4_2", RatePercent: 0.5, AccountCode: "6118", ObjectCode: "28-423-01", IsFinal: true, IsActive: true, Description: "PPh Final 0,5% dari omzet bruto"}},
		{"", "PPH PASAL 23 FINAL", domain.TaxRate{Code: "PPH4_2_SEWA", Name: "PPh Pasal 4(2) Sewa Tanah/Bangunan (10%)", TaxType: "PPH4_2", RatePercent: 10.0, AccountCode: "6118", ObjectCode: "28-403-02", IsFinal: true, IsActive: true, Description: "PPh Final 10% atas sewa gedung/toko/gudang"}},
		{"", "PPH PASAL 25", domain.TaxRate{Code: "PPH25_ANGSUR", Name: "Angsuran PPh Pasal 25", TaxType: "PPH25", RatePercent: 0.0, AccountCode: "6119", ObjectCode: "25-100-01", IsFinal: false, IsActive: true, Description: "Angsuran bulanan PPh Badan Pasal 25"}},
	}

	ensured := 0
	for _, item := range defaults {
		d := item.rate
		resolvedAcc := s.resolveTaxAccountByNameOrCodeTx(tx, item.settingKey, item.accName, d.AccountCode)
		var existing domain.TaxRate
		if err := tx.Unscoped().Preload("Account").Where("code = ?", d.Code).First(&existing).Error; err == nil {
			ensured++
			if resolvedAcc != nil && existing.Account != nil {
				curUpper := strings.ToUpper(existing.Account.Name)
				if !strings.Contains(curUpper, "PPN") && !strings.Contains(curUpper, "PPH") && !strings.Contains(curUpper, "PAJAK") {
					aid := resolvedAcc.ID
					_ = tx.Model(&domain.TaxRate{}).Where("id = ?", existing.ID).Updates(map[string]interface{}{
						"account_id":   aid,
						"account_code": resolvedAcc.Code,
					}).Error
				}
			}
			continue
		}
		if resolvedAcc != nil {
			aid := resolvedAcc.ID
			d.AccountID = &aid
			d.AccountCode = resolvedAcc.Code
		}
		if err := tx.Create(&d).Error; err == nil {
			ensured++
		}
	}
	return ensured, nil
}

func (s *AccountingService) GetTaxRates(activeOnly bool) ([]domain.TaxRate, error) {
	_ = s.EnsureDefaultTaxRates()
	q := s.DB.Model(&domain.TaxRate{}).Preload("Account")
	if activeOnly {
		q = q.Where("is_active = true")
	}
	var list []domain.TaxRate
	err := q.Order("tax_type asc, code asc").Find(&list).Error
	return list, err
}

func (s *AccountingService) CreateTaxRate(req domain.TaxRateRequest, actor domain.AccountingActor) (*domain.TaxRate, error) {
	code := strings.ToUpper(strings.TrimSpace(req.Code))
	name := strings.TrimSpace(req.Name)
	if code == "" || name == "" {
		return nil, errors.New("kode dan nama tarif pajak wajib diisi")
	}
	if req.RatePercent < 0 || req.RatePercent > 100 {
		return nil, errors.New("persentase tarif pajak harus antara 0 sampai 100")
	}
	taxType := strings.ToUpper(strings.TrimSpace(req.TaxType))
	if taxType == "" {
		taxType = "PPN"
	}

	isActive := true
	if req.IsActive != nil {
		isActive = *req.IsActive
	}

	rate := domain.TaxRate{
		Code:        code,
		Name:        name,
		TaxType:     taxType,
		RatePercent: req.RatePercent,
		AccountID:   req.AccountID,
		AccountCode: strings.TrimSpace(req.AccountCode),
		ObjectCode:  strings.TrimSpace(req.ObjectCode),
		IsFinal:     req.IsFinal,
		IsActive:    isActive,
		Description: strings.TrimSpace(req.Description),
	}

	// Resolve AccountCode <-> AccountID
	if rate.AccountID != nil && *rate.AccountID > 0 {
		var acc domain.Account
		if err := s.DB.First(&acc, *rate.AccountID).Error; err == nil {
			rate.AccountCode = acc.Code
		}
	} else if rate.AccountCode != "" {
		var acc domain.Account
		if err := s.DB.Where("code = ? AND is_header = false", rate.AccountCode).First(&acc).Error; err == nil {
			aid := acc.ID
			rate.AccountID = &aid
		}
	}

	if err := s.DB.Create(&rate).Error; err != nil {
		return nil, fmt.Errorf("gagal menyimpan tarif pajak (pastikan kode unik): %w", err)
	}
	s.DB.Preload("Account").First(&rate, rate.ID)
	s.RecordAuditLog(s.DB, resolveActor(actor), "TAX_RATE", rate.Code, "CREATE",
		fmt.Sprintf("Tambah Tarif Pajak %s (%s %.2f%%)", rate.Code, rate.Name, rate.RatePercent), nil)
	return &rate, nil
}

func (s *AccountingService) UpdateTaxRate(id uint, req domain.TaxRateRequest, actor domain.AccountingActor) (*domain.TaxRate, error) {
	var rate domain.TaxRate
	if err := s.DB.First(&rate, id).Error; err != nil {
		return nil, errors.New("tarif pajak tidak ditemukan")
	}
	if strings.TrimSpace(req.Name) != "" {
		rate.Name = strings.TrimSpace(req.Name)
	}
	if strings.TrimSpace(req.TaxType) != "" {
		rate.TaxType = strings.ToUpper(strings.TrimSpace(req.TaxType))
	}
	if req.RatePercent >= 0 && req.RatePercent <= 100 {
		rate.RatePercent = req.RatePercent
	}
	if req.AccountID != nil && *req.AccountID > 0 {
		var acc domain.Account
		if err := s.DB.First(&acc, *req.AccountID).Error; err == nil {
			aid := acc.ID
			rate.AccountID = &aid
			rate.AccountCode = acc.Code
		}
	} else if strings.TrimSpace(req.AccountCode) != "" {
		rate.AccountCode = strings.TrimSpace(req.AccountCode)
		var acc domain.Account
		if err := s.DB.Where("code = ? AND is_header = false", rate.AccountCode).First(&acc).Error; err == nil {
			aid := acc.ID
			rate.AccountID = &aid
		}
	}
	rate.ObjectCode = strings.TrimSpace(req.ObjectCode)
	rate.IsFinal = req.IsFinal
	if req.IsActive != nil {
		rate.IsActive = *req.IsActive
	}
	rate.Description = strings.TrimSpace(req.Description)

	if err := s.DB.Save(&rate).Error; err != nil {
		return nil, err
	}
	s.DB.Preload("Account").First(&rate, rate.ID)
	s.RecordAuditLog(s.DB, resolveActor(actor), "TAX_RATE", rate.Code, "UPDATE",
		fmt.Sprintf("Update Tarif Pajak %s (%.2f%%)", rate.Code, rate.RatePercent), nil)
	return &rate, nil
}

func (s *AccountingService) DeleteTaxRate(id uint, actor domain.AccountingActor) error {
	var rate domain.TaxRate
	if err := s.DB.First(&rate, id).Error; err != nil {
		return errors.New("tarif pajak tidak ditemukan")
	}
	if err := s.DB.Delete(&rate).Error; err != nil {
		return err
	}
	s.RecordAuditLog(s.DB, resolveActor(actor), "TAX_RATE", rate.Code, "DELETE",
		fmt.Sprintf("Hapus Tarif Pajak %s", rate.Code), nil)
	return nil
}

// ============================================================================
// FASE 3.2 — KOREKSI FISKAL MANUAL & KERTAS KERJA REKONSILIASI FISKAL + PPH BADAN
// ============================================================================

func (s *AccountingService) GetManualFiscalAdjustments(fiscalYear int, location string) ([]domain.ManualFiscalAdjustment, error) {
	if fiscalYear <= 0 {
		fiscalYear = time.Now().Year()
	}
	q := s.DB.Model(&domain.ManualFiscalAdjustment{}).Preload("Account").Where("fiscal_year = ?", fiscalYear)
	if strings.TrimSpace(location) != "" && !strings.EqualFold(strings.TrimSpace(location), "Semua Toko") {
		q = q.Where("location = ?", strings.TrimSpace(location))
	}
	var list []domain.ManualFiscalAdjustment
	err := q.Order("id desc").Find(&list).Error
	return list, err
}

func (s *AccountingService) CreateManualFiscalAdjustment(req domain.ManualFiscalAdjustmentRequest, actor domain.AccountingActor) (*domain.ManualFiscalAdjustment, error) {
	if req.FiscalYear < 2000 || req.FiscalYear > 2099 {
		req.FiscalYear = time.Now().Year()
	}
	desc := strings.TrimSpace(req.Description)
	if desc == "" {
		return nil, errors.New("uraian koreksi fiskal wajib diisi")
	}
	adjType := strings.ToUpper(strings.TrimSpace(req.AdjustmentType))
	if adjType != "POSITIVE" && adjType != "NEGATIVE" {
		return nil, errors.New("tipe koreksi fiskal harus POSITIVE atau NEGATIVE")
	}
	amount := roundMoney(req.Amount)
	if amount <= 0 {
		return nil, errors.New("nominal koreksi fiskal harus lebih dari 0")
	}
	cat := strings.ToUpper(strings.TrimSpace(req.Category))
	if cat != "TEMPORARY" {
		cat = "PERMANENT"
	}
	loc := strings.TrimSpace(req.Location)
	if strings.EqualFold(loc, "Semua Toko") {
		loc = ""
	}

	a := resolveActor(actor)
	adj := domain.ManualFiscalAdjustment{
		FiscalYear:     req.FiscalYear,
		PeriodCode:     strings.TrimSpace(req.PeriodCode),
		AccountID:      req.AccountID,
		Description:    desc,
		AdjustmentType: adjType,
		Category:       cat,
		Amount:         amount,
		Location:       loc,
		Notes:          strings.TrimSpace(req.Notes),
		CreatedBy:      a.Name,
	}
	if err := s.DB.Create(&adj).Error; err != nil {
		return nil, err
	}
	s.DB.Preload("Account").First(&adj, adj.ID)
	s.RecordAuditLog(s.DB, a, "FISCAL_ADJUSTMENT", fmt.Sprintf("FAJ-%d", adj.ID), "CREATE",
		fmt.Sprintf("Koreksi Fiskal Manual %d (%s/%s): %s Rp %.0f", adj.FiscalYear, adj.AdjustmentType, adj.Category, adj.Description, adj.Amount), nil)
	return &adj, nil
}

func (s *AccountingService) DeleteManualFiscalAdjustment(id uint, actor domain.AccountingActor) error {
	var adj domain.ManualFiscalAdjustment
	if err := s.DB.First(&adj, id).Error; err != nil {
		return errors.New("koreksi fiskal manual tidak ditemukan")
	}
	if err := s.DB.Delete(&adj).Error; err != nil {
		return err
	}
	s.RecordAuditLog(s.DB, resolveActor(actor), "FISCAL_ADJUSTMENT", fmt.Sprintf("FAJ-%d", adj.ID), "DELETE",
		fmt.Sprintf("Hapus Koreksi Fiskal Manual %d: %s Rp %.0f", adj.FiscalYear, adj.Description, adj.Amount), nil)
	return nil
}

// GetFiscalReconciliation menyusun Kertas Kerja Rekonsiliasi Fiskal lengkap & Estimasi PPh Badan:
//   - Saldo Komersial Laba Rugi (mengecualikan jurnal CLOSING agar akurat meski sudah tutup buku)
//   - Koreksi Positif otomatis dari akun NON_DEDUCTIBLE
//   - Koreksi Negatif otomatis dari akun FINAL_TAX
//   - Selisih Penyusutan Komersial vs Fiskal dari modul Aset Tetap
//   - Koreksi Fiskal Manual (Beda Tetap / Beda Waktu)
//   - Estimasi PPh Badan (UMKM 0,5% PP 55/2022, Fasilitas Pasal 31E, atau Tarif Umum 22%) minus Kredit Pajak PPh 22/23/25.
func (s *AccountingService) GetFiscalReconciliation(fiscalYear int, startDate, endDate, location, schemeOverride string) (*domain.FiscalReconciliationResponse, error) {
	if fiscalYear <= 0 {
		fiscalYear = time.Now().Year()
	}
	if strings.TrimSpace(startDate) == "" {
		startDate = fmt.Sprintf("%d-01-01", fiscalYear)
	}
	if strings.TrimSpace(endDate) == "" {
		endDate = fmt.Sprintf("%d-12-31", fiscalYear)
	}
	loc := strings.TrimSpace(location)
	filterByLoc := loc != "" && !strings.EqualFold(loc, "Semua Toko")

	resp := &domain.FiscalReconciliationResponse{
		FiscalYear:        fiscalYear,
		StartDate:         startDate,
		EndDate:           endDate,
		Location:          loc,
		Rows:              []domain.FiscalReconciliationRow{},
		ManualAdjustments: []domain.ManualFiscalAdjustment{},
	}
	if !filterByLoc {
		resp.Location = "Semua Toko"
	}

	// 1. Ambil seluruh akun detail REVENUE & EXPENSE
	var accounts []domain.Account
	if err := s.DB.Where("is_header = false AND type IN ('REVENUE', 'EXPENSE')").
		Order("code asc").Find(&accounts).Error; err != nil {
		return nil, err
	}

	// 2. Agregasi mutasi Buku Besar dalam periode (kecuali jurnal CLOSING)
	type movRow struct {
		AccountID uint
		Debet     float64
		Kredit    float64
	}
	var movs []movRow
	q := s.DB.Table("journal_items").
		Select("journal_items.account_id, COALESCE(SUM(journal_items.debet),0) as debet, COALESCE(SUM(journal_items.kredit),0) as kredit").
		Joins("JOIN journal_entries ON journal_entries.id = journal_items.journal_entry_id").
		Where("journal_items.deleted_at IS NULL AND journal_entries.deleted_at IS NULL").
		Where("journal_entries.status IN ('POSTED', 'VOIDED')").
		Where("COALESCE(journal_entries.entry_type, 'GENERAL') != 'CLOSING'").
		Where("journal_entries.date BETWEEN ? AND ?", startDate+" 00:00:00", endDate+" 23:59:59")
	if filterByLoc {
		q = q.Where("journal_entries.location = ?", loc)
	}
	q.Group("journal_items.account_id").Scan(&movs)

	movMap := make(map[uint]movRow, len(movs))
	for _, m := range movs {
		movMap[m.AccountID] = m
	}

	var creditPPh22, creditPPh23, creditPPh25 float64

	for _, acc := range accounts {
		m, ok := movMap[acc.ID]
		if !ok {
			continue
		}
		var commBal float64
		if acc.Type == "REVENUE" {
			commBal = roundMoney(m.Kredit - m.Debet)
		} else {
			commBal = roundMoney(m.Debet - m.Kredit)
		}
		if math.Abs(commBal) < 0.01 {
			continue
		}

		// Klasifikasikan ke Pendapatan / HPP / Beban Komersial
		if acc.Type == "REVENUE" {
			resp.CommercialRevenue = roundMoney(resp.CommercialRevenue + commBal)
		} else if strings.HasPrefix(acc.Code, "5") {
			resp.CommercialCOGS = roundMoney(resp.CommercialCOGS + commBal)
		} else {
			resp.CommercialExpense = roundMoney(resp.CommercialExpense + commBal)
		}

		// Rekam kredit pajak PPh 22/23/25 jika ada saldo debet (cocokkan nama akun agar aman di DB legacy)
		upperName := strings.ToUpper(strings.TrimSpace(acc.Name))
		switch {
		case upperName == "PPH PASAL 22" || (acc.Code == "6116" && strings.Contains(upperName, "22")):
			if commBal > 0 {
				creditPPh22 = roundMoney(creditPPh22 + commBal)
			}
		case upperName == "PPH PASAL 23" || (acc.Code == "6117" && strings.Contains(upperName, "23") && !strings.Contains(upperName, "FINAL")):
			if commBal > 0 {
				creditPPh23 = roundMoney(creditPPh23 + commBal)
			}
		case upperName == "PPH PASAL 25" || (acc.Code == "6119" && strings.Contains(upperName, "25")):
			if commBal > 0 {
				creditPPh25 = roundMoney(creditPPh25 + commBal)
			}
		}

		fc := strings.ToUpper(strings.TrimSpace(acc.FiscalClassification))
		if fc == "" {
			fc = "DEDUCTIBLE"
		}

		var posCorr, negCorr, fiscBal float64
		var note string

		if acc.Type == "REVENUE" {
			if fc == "FINAL_TAX" && commBal > 0 {
				// Penghasilan PPh Final (misal Jasa Giro) dikeluarkan via Koreksi Negatif
				negCorr = commBal
				fiscBal = 0
				note = "Penghasilan dikenai PPh Final (Koreksi Negatif otomatis)"
			} else {
				fiscBal = commBal
			}
		} else {
			// EXPENSE
			if fc == "NON_DEDUCTIBLE" && commBal > 0 {
				// Biaya tidak dapat dikurangkan menurut pajak (Pasal 9 UU PPh) -> Koreksi Positif
				posCorr = commBal
				fiscBal = 0
				note = "Beban Non-Deductible Pasal 9 UU PPh (Koreksi Positif otomatis)"
			} else {
				fiscBal = commBal
			}
		}

		resp.TotalPositiveCorrection = roundMoney(resp.TotalPositiveCorrection + posCorr)
		resp.TotalNegativeCorrection = roundMoney(resp.TotalNegativeCorrection + negCorr)

		resp.Rows = append(resp.Rows, domain.FiscalReconciliationRow{
			AccountCode:          acc.Code,
			AccountName:          acc.Name,
			AccountType:          acc.Type,
			FiscalClassification: fc,
			Source:               "ACCOUNT",
			CommercialBalance:    commBal,
			PositiveCorrection:   posCorr,
			NegativeCorrection:   negCorr,
			FiscalBalance:        fiscBal,
			Notes:                note,
		})
	}

	resp.CommercialProfit = roundMoney(resp.CommercialRevenue - resp.CommercialCOGS - resp.CommercialExpense)

	// 3. Selisih Penyusutan Aset Tetap Komersial vs Fiskal (dari modul Aset Tetap Fase 2)
	type depAgg struct {
		Comm float64
		Fisc float64
		Diff float64
	}
	var dAgg depAgg
	depQ := s.DB.Table("asset_depreciation_logs").
		Select("COALESCE(SUM(asset_depreciation_logs.commercial_amount),0) as comm, COALESCE(SUM(asset_depreciation_logs.fiscal_amount),0) as fisc, COALESCE(SUM(asset_depreciation_logs.fiscal_difference),0) as diff").
		Joins("JOIN fixed_assets ON fixed_assets.id = asset_depreciation_logs.fixed_asset_id").
		Where("asset_depreciation_logs.deleted_at IS NULL AND asset_depreciation_logs.depreciation_date BETWEEN ? AND ?", startDate+" 00:00:00", endDate+" 23:59:59")
	if filterByLoc {
		depQ = depQ.Where("fixed_assets.location = ?", loc)
	}
	depQ.Scan(&dAgg)

	resp.DepreciationCommercial = roundMoney(dAgg.Comm)
	resp.DepreciationFiscal = roundMoney(dAgg.Fisc)
	resp.DepreciationDifference = roundMoney(dAgg.Diff)

	if math.Abs(resp.DepreciationDifference) >= 0.01 {
		var posD, negD float64
		if resp.DepreciationDifference > 0 {
			posD = resp.DepreciationDifference
		} else {
			negD = math.Abs(resp.DepreciationDifference)
		}
		resp.TotalPositiveCorrection = roundMoney(resp.TotalPositiveCorrection + posD)
		resp.TotalNegativeCorrection = roundMoney(resp.TotalNegativeCorrection + negD)
		resp.Rows = append(resp.Rows, domain.FiscalReconciliationRow{
			AccountCode:          "DEP-DIFF",
			AccountName:          "Selisih Penyusutan Aset Tetap (Komersial vs Fiskal UU PPh Ps. 11)",
			AccountType:          "ADJUSTMENT",
			FiscalClassification: "TEMPORARY_DIFF",
			Source:               "DEPRECIATION",
			CommercialBalance:    resp.DepreciationCommercial,
			PositiveCorrection:   posD,
			NegativeCorrection:   negD,
			FiscalBalance:        resp.DepreciationFiscal,
			Notes:                fmt.Sprintf("Susut Komersial Rp %.0f vs Susut Fiskal Rp %.0f (Beda Waktu)", resp.DepreciationCommercial, resp.DepreciationFiscal),
		})
	}

	// 4. Koreksi Fiskal Manual (disimpan di tabel terpisah tanpa mengubah jurnal komersial)
	manuals, err := s.GetManualFiscalAdjustments(fiscalYear, loc)
	if err == nil {
		resp.ManualAdjustments = manuals
		for _, m := range manuals {
			var posM, negM float64
			if m.AdjustmentType == "POSITIVE" {
				posM = roundMoney(m.Amount)
			} else {
				negM = roundMoney(m.Amount)
			}
			resp.TotalPositiveCorrection = roundMoney(resp.TotalPositiveCorrection + posM)
			resp.TotalNegativeCorrection = roundMoney(resp.TotalNegativeCorrection + negM)

			codeLbl := "ADJ-MAN"
			if m.Account != nil && m.Account.Code != "" {
				codeLbl = m.Account.Code + "*"
			}
			resp.Rows = append(resp.Rows, domain.FiscalReconciliationRow{
				AccountCode:          codeLbl,
				AccountName:          m.Description,
				AccountType:          "ADJUSTMENT",
				FiscalClassification: m.Category,
				Source:               "MANUAL",
				CommercialBalance:    0,
				PositiveCorrection:   posM,
				NegativeCorrection:   negM,
				FiscalBalance:        roundMoney(posM - negM),
				Notes:                m.Notes,
			})
		}
	}

	resp.FiscalProfit = roundMoney(resp.CommercialProfit + resp.TotalPositiveCorrection - resp.TotalNegativeCorrection)

	// 5. Estimasi PPh Badan (UMKM_05 vs PASAL_31E vs GENERAL_22)
	scheme := strings.ToUpper(strings.TrimSpace(schemeOverride))
	if scheme == "" {
		var setting domain.AccountingSetting
		if err := s.DB.Where("key = ?", "tax_scheme").First(&setting).Error; err == nil && strings.TrimSpace(setting.Value) != "" {
			scheme = strings.ToUpper(strings.TrimSpace(setting.Value))
		}
	}
	if scheme != "UMKM_05" && scheme != "PASAL_31E" && scheme != "GENERAL_22" {
		scheme = "PASAL_31E"
	}

	est := computeCorporateTaxEstimation(
		scheme,
		resp.CommercialRevenue,
		resp.CommercialProfit,
		resp.TotalPositiveCorrection,
		resp.TotalNegativeCorrection,
		resp.FiscalProfit,
		creditPPh22,
		creditPPh23,
		creditPPh25,
	)
	resp.TaxEstimation = est

	return resp, nil
}

func computeCorporateTaxEstimation(
	scheme string,
	grossRev, commProfit, totPos, totNeg, fiscProfit float64,
	c22, c23, c25 float64,
) domain.CorporateTaxEstimation {
	pkpRounded := 0.0
	if fiscProfit > 0 {
		// Pasal 17 ayat (4) UU PPh: PKP dibulatkan ke bawah dalam ribuan rupiah penuh
		pkpRounded = math.Floor(fiscProfit/1000.0) * 1000.0
	}

	est := domain.CorporateTaxEstimation{
		TaxScheme:            scheme,
		GrossRevenue:         roundMoney(grossRev),
		CommercialProfit:     roundMoney(commProfit),
		TotalPositiveCorr:    roundMoney(totPos),
		TotalNegativeCorr:    roundMoney(totNeg),
		FiscalProfit:         roundMoney(fiscProfit),
		TaxableIncomeRounded: pkpRounded,
		TaxCreditsPPh22:      roundMoney(c22),
		TaxCreditsPPh23:      roundMoney(c23),
		TaxCreditsPPh25:      roundMoney(c25),
		TotalTaxCredits:      roundMoney(c22 + c23 + c25),
	}

	const limit48M = 4_800_000_000.0
	const limit50M = 50_000_000_000.0

	switch scheme {
	case "UMKM_05":
		est.SchemeLabel = "PPh Final UMKM 0,5% dari Peredaran Bruto (PP 55/2022)"
		if grossRev > 0 {
			est.EstimatedIncomeTax = roundMoney(grossRev * 0.005)
			est.EffectiveRatePercent = 0.5
		}
		// PPh Final UMKM tidak menggunakan kredit pajak PPh Badan umum
		est.TotalTaxCredits = 0
		est.NetTaxPayableOrRefund = est.EstimatedIncomeTax
		if grossRev > limit48M {
			est.Notes = "PERINGATAN: Peredaran bruto melebihi Rp 4,8 Miliar — tahun pajak berikutnya wajib beralih ke tarif PPh Badan (Pasal 31E / Umum 22%)."
		} else {
			est.Notes = "PPh Final UMKM 0,5% disetor bulanan atas omzet bruto."
		}

	case "GENERAL_22":
		est.SchemeLabel = "Tarif Umum PPh Badan 22% (UU HPP Pasal 17)"
		if pkpRounded > 0 {
			est.NonFacilityPortion = pkpRounded
			est.NonFacilityTax = roundMoney(pkpRounded * 0.22)
			est.EstimatedIncomeTax = est.NonFacilityTax
			est.EffectiveRatePercent = 22.0
		}
		est.NetTaxPayableOrRefund = roundMoney(est.EstimatedIncomeTax - est.TotalTaxCredits)
		est.Notes = "Tarif tunggal 22% × PKP (dibulatkan ke ribuan ke bawah) dikurangi kredit pajak PPh 22/23/25."

	default: // PASAL_31E
		est.TaxScheme = "PASAL_31E"
		est.SchemeLabel = "PPh Badan Fasilitas Pasal 31E (Diskon 50% Tarif = 11% s.d. Omzet Rp 4,8M)"
		if pkpRounded > 0 {
			if grossRev <= limit48M {
				est.Facility31EPortion = pkpRounded
				est.Facility31ETax = roundMoney(pkpRounded * 0.11)
				est.NonFacilityPortion = 0
				est.NonFacilityTax = 0
				est.Notes = "Peredaran bruto <= Rp 4,8 Miliar: 100% PKP memperoleh fasilitas tarif 11% (50% × 22%)."
			} else if grossRev <= limit50M {
				facPortion := roundMoney((limit48M / grossRev) * pkpRounded)
				nonFacPortion := roundMoney(pkpRounded - facPortion)
				est.Facility31EPortion = facPortion
				est.Facility31ETax = roundMoney(facPortion * 0.11)
				est.NonFacilityPortion = nonFacPortion
				est.NonFacilityTax = roundMoney(nonFacPortion * 0.22)
				est.Notes = "Peredaran bruto Rp 4,8M–50M: proporsi (4,8M / Omzet) × PKP dikenai 11%, sisanya 22%."
			} else {
				est.Facility31EPortion = 0
				est.Facility31ETax = 0
				est.NonFacilityPortion = pkpRounded
				est.NonFacilityTax = roundMoney(pkpRounded * 0.22)
				est.Notes = "Peredaran bruto > Rp 50 Miliar: tidak mendapat fasilitas Pasal 31E, seluruh PKP dikenai 22%."
			}
			est.EstimatedIncomeTax = roundMoney(est.Facility31ETax + est.NonFacilityTax)
			est.EffectiveRatePercent = math.Round((est.EstimatedIncomeTax/pkpRounded)*10000) / 100
		} else {
			est.Notes = "Laba Fiskal <= 0 (Rugi Fiskal): Estimasi PPh Badan terutang Rp 0."
		}
		est.NetTaxPayableOrRefund = roundMoney(est.EstimatedIncomeTax - est.TotalTaxCredits)
	}

	return est
}

// ============================================================================
// FASE 3.3 — REKAP PAJAK BULANAN (PPN & BUKTI POTONG PPH) + EXPORT CORETAX
// ============================================================================

func (s *AccountingService) GetTaxRecords(periodCode, taxType, location string) ([]domain.TaxWithholdingRecord, error) {
	q := s.DB.Model(&domain.TaxWithholdingRecord{})
	if strings.TrimSpace(periodCode) != "" {
		q = q.Where("period_code = ?", strings.TrimSpace(periodCode))
	}
	if strings.TrimSpace(taxType) != "" {
		q = q.Where("UPPER(tax_type) = ?", strings.ToUpper(strings.TrimSpace(taxType)))
	}
	if strings.TrimSpace(location) != "" && !strings.EqualFold(strings.TrimSpace(location), "Semua Toko") {
		q = q.Where("location = ?", strings.TrimSpace(location))
	}
	var list []domain.TaxWithholdingRecord
	err := q.Order("tx_date desc, id desc").Limit(500).Find(&list).Error
	return list, err
}

func (s *AccountingService) CreateTaxRecord(req domain.TaxWithholdingRecordRequest, actor domain.AccountingActor) (*domain.TaxWithholdingRecord, error) {
	taxType := strings.ToUpper(strings.TrimSpace(req.TaxType))
	validTypes := map[string]bool{
		"PPN_KELUARAN": true, "PPN_MASUKAN": true,
		"PPH21": true, "PPH22": true, "PPH23": true, "PPH4_2": true,
	}
	if !validTypes[taxType] {
		return nil, errors.New("jenis pajak harus PPN_KELUARAN, PPN_MASUKAN, PPH21, PPH22, PPH23, atau PPH4_2")
	}
	party := strings.TrimSpace(req.CounterpartyName)
	if party == "" {
		return nil, errors.New("nama lawan transaksi / penerima penghasilan wajib diisi")
	}
	dpp := roundMoney(req.DPP)
	if dpp < 0 {
		return nil, errors.New("DPP tidak boleh negatif")
	}
	txDate := time.Now()
	if strings.TrimSpace(req.TxDate) != "" {
		if parsed, err := time.Parse("2006-01-02", strings.TrimSpace(req.TxDate)); err == nil {
			txDate = parsed
		}
	}
	pCode := strings.TrimSpace(req.PeriodCode)
	if pCode == "" {
		pCode = txDate.Format("2006-01")
	}

	taxAmt := roundMoney(req.TaxAmount)
	if taxAmt <= 0 && dpp > 0 && req.TaxRatePercent > 0 {
		taxAmt = roundMoney(dpp * req.TaxRatePercent / 100.0)
	}
	status := strings.ToUpper(strings.TrimSpace(req.Status))
	if status != "DRAFT" && status != "REPORTED" {
		status = "POSTED"
	}
	loc := strings.TrimSpace(req.Location)
	if loc == "" || strings.EqualFold(loc, "Semua Toko") {
		loc = "Toko Utama"
	}

	a := resolveActor(actor)
	rec := domain.TaxWithholdingRecord{
		PeriodCode:       pCode,
		TxDate:           txDate,
		TaxType:          taxType,
		DocumentNumber:   strings.TrimSpace(req.DocumentNumber),
		TaxObjectCode:    strings.TrimSpace(req.TaxObjectCode),
		CounterpartyName: party,
		CounterpartyNPWP: strings.TrimSpace(req.CounterpartyNPWP),
		CounterpartyNIK:  strings.TrimSpace(req.CounterpartyNIK),
		DPP:              dpp,
		TaxRatePercent:   req.TaxRatePercent,
		TaxAmount:        taxAmt,
		Reference:        strings.TrimSpace(req.Reference),
		Location:         loc,
		Status:           status,
		Notes:            strings.TrimSpace(req.Notes),
		CreatedBy:        a.Name,
	}
	if err := s.DB.Create(&rec).Error; err != nil {
		return nil, err
	}
	s.RecordAuditLog(s.DB, a, "TAX_RECORD", fmt.Sprintf("TAX-%d", rec.ID), "CREATE",
		fmt.Sprintf("Catat %s (%s) — %s DPP Rp %.0f | Pajak Rp %.0f", rec.TaxType, rec.PeriodCode, rec.CounterpartyName, rec.DPP, rec.TaxAmount), nil)
	return &rec, nil
}

func (s *AccountingService) DeleteTaxRecord(id uint, actor domain.AccountingActor) error {
	var rec domain.TaxWithholdingRecord
	if err := s.DB.First(&rec, id).Error; err != nil {
		return errors.New("catatan pajak tidak ditemukan")
	}
	if err := s.DB.Delete(&rec).Error; err != nil {
		return err
	}
	s.RecordAuditLog(s.DB, resolveActor(actor), "TAX_RECORD", fmt.Sprintf("TAX-%d", rec.ID), "DELETE",
		fmt.Sprintf("Hapus %s (%s) — %s", rec.TaxType, rec.DocumentNumber, rec.CounterpartyName), nil)
	return nil
}

// GetMonthlyTaxRecap menyajikan Rekap Pajak Bulanan: PPN Masukan vs Keluaran dan PPh 21/22/23/4(2)/25
// dari Buku Besar sekaligus daftar Bukti Potong / Faktur Pajak pada masa pajak YYYY-MM.
func (s *AccountingService) GetMonthlyTaxRecap(periodCode, location string) (*domain.MonthlyTaxRecapResponse, error) {
	pCode := strings.TrimSpace(periodCode)
	if pCode == "" {
		pCode = time.Now().Format("2006-01")
	}
	pStart, err := time.Parse("2006-01", pCode)
	if err != nil {
		return nil, errors.New("format period_code tidak valid (gunakan YYYY-MM)")
	}
	pEnd := pStart.AddDate(0, 1, -1)
	startStr := pStart.Format("2006-01-02")
	endStr := pEnd.Format("2006-01-02")

	loc := strings.TrimSpace(location)
	filterByLoc := loc != "" && !strings.EqualFold(loc, "Semua Toko")

	resp := &domain.MonthlyTaxRecapResponse{
		PeriodCode:   pCode,
		Location:     loc,
		SummaryLines: []domain.MonthlyTaxSummaryLine{},
		Records:      []domain.TaxWithholdingRecord{},
	}
	if !filterByLoc {
		resp.Location = "Semua Toko"
	}

	// 1. Resolusi akun-akun pajak standar (prioritas setting/nama agar akurat pada DB baru maupun legacy)
	defs := []struct {
		taxType    string
		label      string
		settingKey string
		accName    string
		code       string
		isPPh      bool
	}{
		{"PPN_KELUARAN", "PPN Keluaran (Penjualan)", "default_ppn_keluaran", "PPN KELUARAN", "2104", false},
		{"PPN_MASUKAN", "PPN Masukan (Pembelian)", "default_ppn_masukan", "PPN MASUKAN", "1105", false},
		{"PPH21", "PPh Pasal 21 (Gaji/Honor)", "", "PPH PASAL 21", "6115", true},
		{"PPH22", "PPh Pasal 22", "", "PPH PASAL 22", "6116", true},
		{"PPH23", "PPh Pasal 23 (Jasa/Sewa Alat)", "", "PPH PASAL 23", "6117", true},
		{"PPH4_2", "PPh Pasal 4(2) Final / UMKM", "", "PPH PASAL 23 FINAL", "6118", true},
		{"PPH25", "Angsuran PPh Pasal 25", "", "PPH PASAL 25", "6119", true},
	}

	accByID := make(map[uint]domain.Account)
	taxTypeByAccID := make(map[uint]string)
	resolvedCodeByType := make(map[string]string)
	var accIDs []uint
	for _, d := range defs {
		resolvedCodeByType[d.taxType] = d.code
		if acc := s.resolveTaxAccountByNameOrCode(d.settingKey, d.accName, d.code); acc != nil {
			accByID[acc.ID] = *acc
			taxTypeByAccID[acc.ID] = d.taxType
			resolvedCodeByType[d.taxType] = acc.Code
			accIDs = append(accIDs, acc.ID)
		}
	}

	glByTaxType := make(map[string]float64)
	if len(accIDs) > 0 {
		type glRow struct {
			AccountID uint
			Debet     float64
			Kredit    float64
		}
		var rows []glRow
		q := s.DB.Table("journal_items").
			Select("journal_items.account_id, COALESCE(SUM(journal_items.debet),0) as debet, COALESCE(SUM(journal_items.kredit),0) as kredit").
			Joins("JOIN journal_entries ON journal_entries.id = journal_items.journal_entry_id").
			Where("journal_items.deleted_at IS NULL AND journal_entries.deleted_at IS NULL").
			Where("journal_entries.status IN ('POSTED', 'VOIDED') AND COALESCE(journal_entries.entry_type, 'GENERAL') != 'CLOSING'").
			Where("journal_items.account_id IN ? AND journal_entries.date BETWEEN ? AND ?", accIDs, startStr+" 00:00:00", endStr+" 23:59:59")
		if filterByLoc {
			q = q.Where("journal_entries.location = ?", loc)
		}
		q.Group("journal_items.account_id").Scan(&rows)
		for _, r := range rows {
			acc := accByID[r.AccountID]
			tType := taxTypeByAccID[r.AccountID]
			if acc.NormalPosition == "KREDIT" {
				glByTaxType[tType] = roundMoney(r.Kredit - r.Debet)
			} else {
				glByTaxType[tType] = roundMoney(r.Debet - r.Kredit)
			}
		}
	}

	// 2. Tarik daftar TaxWithholdingRecord pada masa pajak ini
	records, err := s.GetTaxRecords(pCode, "", loc)
	if err == nil {
		resp.Records = records
	}

	type recAgg struct {
		count int
		dpp   float64
		amt   float64
	}
	recMap := make(map[string]*recAgg)
	for _, r := range resp.Records {
		a, ok := recMap[r.TaxType]
		if !ok {
			a = &recAgg{}
			recMap[r.TaxType] = a
		}
		a.count++
		a.dpp = roundMoney(a.dpp + r.DPP)
		a.amt = roundMoney(a.amt + r.TaxAmount)
	}

	for _, d := range defs {
		ra := recMap[d.taxType]
		if ra == nil {
			ra = &recAgg{}
		}
		glVal := glByTaxType[d.taxType]
		resp.SummaryLines = append(resp.SummaryLines, domain.MonthlyTaxSummaryLine{
			TaxType:      d.taxType,
			Label:        d.label,
			AccountCode:  resolvedCodeByType[d.taxType],
			GLAmount:     glVal,
			RecordCount:  ra.count,
			RecordDPP:    ra.dpp,
			RecordAmount: ra.amt,
		})
		if d.isPPh {
			// Gunakan nilai terbesar antara catatan bupot dan GL untuk total eksposur PPh bulanan
			resp.TotalPPhBulanan = roundMoney(resp.TotalPPhBulanan + math.Max(glVal, ra.amt))
		}
	}

	resp.PPNKeluaranGL = glByTaxType["PPN_KELUARAN"]
	resp.PPNMasukanGL = glByTaxType["PPN_MASUKAN"]
	if ra := recMap["PPN_KELUARAN"]; ra != nil {
		resp.PPNKeluaranRec = ra.amt
	}
	if ra := recMap["PPN_MASUKAN"]; ra != nil {
		resp.PPNMasukanRec = ra.amt
	}

	// Hitung PPN Net: gunakan catatan faktur pajak jika tersedia, jika tidak fallback ke GL
	ppnOut := resp.PPNKeluaranRec
	if ppnOut == 0 {
		ppnOut = resp.PPNKeluaranGL
	}
	ppnIn := resp.PPNMasukanRec
	if ppnIn == 0 {
		ppnIn = resp.PPNMasukanGL
	}
	resp.PPNNetPayable = roundMoney(ppnOut - ppnIn)
	if resp.PPNNetPayable > 0.01 {
		resp.PPNStatus = "KURANG_BAYAR"
	} else if resp.PPNNetPayable < -0.01 {
		resp.PPNStatus = "LEBIH_BAYAR"
	} else {
		resp.PPNStatus = "NIHIL"
	}

	return resp, nil
}

func (s *AccountingService) filterCoretaxRecords(periodCode, category, location string) ([]domain.TaxWithholdingRecord, string, error) {
	pCode := strings.TrimSpace(periodCode)
	if pCode == "" {
		pCode = time.Now().Format("2006-01")
	}
	cat := strings.ToUpper(strings.TrimSpace(category))
	if cat == "" {
		cat = "ALL"
	}
	allRecs, err := s.GetTaxRecords(pCode, "", location)
	if err != nil {
		return nil, cat, err
	}
	var filtered []domain.TaxWithholdingRecord
	for _, r := range allRecs {
		switch cat {
		case "PPN_KELUARAN", "PPN_MASUKAN":
			if r.TaxType == cat {
				filtered = append(filtered, r)
			}
		case "BUPOT_PPH":
			if strings.HasPrefix(r.TaxType, "PPH") {
				filtered = append(filtered, r)
			}
		default:
			filtered = append(filtered, r)
		}
	}
	return filtered, cat, nil
}

// ExportCoretaxCSV menghasilkan file CSV siap impor ke DJP Coretax (UTF-8 dengan BOM).
func (s *AccountingService) ExportCoretaxCSV(periodCode, category, location string) ([]byte, string, error) {
	records, cat, err := s.filterCoretaxRecords(periodCode, category, location)
	if err != nil {
		return nil, "", err
	}
	pCode := strings.TrimSpace(periodCode)
	if pCode == "" {
		pCode = time.Now().Format("2006-01")
	}

	var buf bytes.Buffer
	buf.Write([]byte{0xEF, 0xBB, 0xBF}) // UTF-8 BOM agar terbaca rapi di Excel & Coretax
	w := csv.NewWriter(&buf)

	_ = w.Write([]string{
		"MasaPajak", "TahunPajak", "JenisPajak", "TanggalDokumen", "NomorDokumen",
		"KodeObjekPajak", "NPWPLawan", "NIKLawan", "NamaLawanTransaksi",
		"DPP", "TarifPersen", "NominalPajak", "Referensi", "Status",
	})

	for _, r := range records {
		parts := strings.Split(r.PeriodCode, "-")
		yr, mo := r.TxDate.Format("2006"), r.TxDate.Format("01")
		if len(parts) == 2 {
			yr, mo = parts[0], parts[1]
		}
		_ = w.Write([]string{
			mo,
			yr,
			r.TaxType,
			r.TxDate.Format("2006-01-02"),
			r.DocumentNumber,
			r.TaxObjectCode,
			r.CounterpartyNPWP,
			r.CounterpartyNIK,
			r.CounterpartyName,
			fmt.Sprintf("%.2f", r.DPP),
			fmt.Sprintf("%.2f", r.TaxRatePercent),
			fmt.Sprintf("%.2f", r.TaxAmount),
			r.Reference,
			r.Status,
		})
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return nil, "", err
	}

	filename := fmt.Sprintf("Coretax_%s_%s.csv", cat, pCode)
	return buf.Bytes(), filename, nil
}

type coretaxXMLBulk struct {
	XMLName    xml.Name         `xml:"CoretaxTaxBulk"`
	PeriodCode string           `xml:"TaxPeriod"`
	Category   string           `xml:"Category"`
	Generated  string           `xml:"GeneratedAt"`
	TotalCount int              `xml:"TotalRecords"`
	Records    []coretaxXMLItem `xml:"ListOfDocuments>TaxDocument"`
}

type coretaxXMLItem struct {
	TaxType          string  `xml:"TaxType"`
	TaxDate          string  `xml:"DocumentDate"`
	DocumentNumber   string  `xml:"DocumentNumber"`
	TaxObjectCode    string  `xml:"TaxObjectCode"`
	CounterpartyNPWP string  `xml:"CounterpartyTIN"`
	CounterpartyNIK  string  `xml:"CounterpartyNIK,omitempty"`
	CounterpartyName string  `xml:"CounterpartyName"`
	DPP              float64 `xml:"TaxBase"`
	TaxRatePercent   float64 `xml:"TaxRatePercent"`
	TaxAmount        float64 `xml:"TaxAmount"`
	Reference        string  `xml:"Reference,omitempty"`
	Status           string  `xml:"Status"`
}

// ExportCoretaxXML menghasilkan file XML terstruktur siap impor ke DJP Coretax.
func (s *AccountingService) ExportCoretaxXML(periodCode, category, location string) ([]byte, string, error) {
	records, cat, err := s.filterCoretaxRecords(periodCode, category, location)
	if err != nil {
		return nil, "", err
	}
	pCode := strings.TrimSpace(periodCode)
	if pCode == "" {
		pCode = time.Now().Format("2006-01")
	}

	bulk := coretaxXMLBulk{
		PeriodCode: pCode,
		Category:   cat,
		Generated:  time.Now().Format(time.RFC3339),
		TotalCount: len(records),
		Records:    make([]coretaxXMLItem, 0, len(records)),
	}
	for _, r := range records {
		bulk.Records = append(bulk.Records, coretaxXMLItem{
			TaxType:          r.TaxType,
			TaxDate:          r.TxDate.Format("2006-01-02"),
			DocumentNumber:   r.DocumentNumber,
			TaxObjectCode:    r.TaxObjectCode,
			CounterpartyNPWP: r.CounterpartyNPWP,
			CounterpartyNIK:  r.CounterpartyNIK,
			CounterpartyName: r.CounterpartyName,
			DPP:              r.DPP,
			TaxRatePercent:   r.TaxRatePercent,
			TaxAmount:        r.TaxAmount,
			Reference:        r.Reference,
			Status:           r.Status,
		})
	}

	raw, err := xml.MarshalIndent(bulk, "", "  ")
	if err != nil {
		return nil, "", err
	}
	out := append([]byte(xml.Header), raw...)
	filename := fmt.Sprintf("Coretax_%s_%s.xml", cat, pCode)
	return out, filename, nil
}

// ============================================================================
// FASE 3.4 — TUTUP BUKU BULANAN (MONTHLY CLOSING) & TAHUNAN (ANNUAL CLOSING)
// ============================================================================

// RunMonthlyClosing menjalankan Tutup Buku Bulanan:
//  1. (Opsional, default true) Menjalankan Penyusutan Bulanan Aset Tetap periode YYYY-MM
//  2. Memastikan periode YYYY-MM terdaftar dan menguncinya (Status = LOCKED)
//  3. Mencatat Audit Trail Tutup Buku Bulanan.
func (s *AccountingService) RunMonthlyClosing(req domain.MonthlyClosingRequest, actor domain.AccountingActor) (*domain.MonthlyClosingResult, error) {
	pCode := strings.TrimSpace(req.PeriodCode)
	if pCode == "" {
		pCode = time.Now().Format("2006-01")
	}
	pStart, err := time.Parse("2006-01", pCode)
	if err != nil {
		return nil, errors.New("format period_code tidak valid (gunakan YYYY-MM)")
	}

	// Pastikan 12 periode untuk tahun tersebut tersedia
	_, _ = s.EnsureFiscalYearPeriods(s.DB, pStart.Year(), actor)

	var period domain.AccountingPeriod
	if err := s.DB.Where("period_code = ?", pCode).First(&period).Error; err != nil {
		return nil, fmt.Errorf("periode akuntansi %s tidak ditemukan: %w", pCode, err)
	}
	if strings.EqualFold(period.Status, "LOCKED") {
		return nil, fmt.Errorf("periode %s sudah berstatus LOCKED (sudah tutup buku)", pCode)
	}

	runDep := true
	if req.RunDepreciation != nil {
		runDep = *req.RunDepreciation
	}

	var depRes *domain.MonthlyDepreciationResult
	if runDep {
		depRes, err = s.RunMonthlyDepreciation(pCode, actor)
		if err != nil {
			return nil, fmt.Errorf("gagal menjalankan penyusutan bulanan sebelum tutup buku: %w", err)
		}
	}

	notes := strings.TrimSpace(req.Notes)
	if notes == "" {
		notes = fmt.Sprintf("Tutup Buku Bulanan periode %s", pCode)
	}
	lockedPeriod, err := s.LockPeriod(period.ID, notes, actor)
	if err != nil {
		return nil, err
	}

	a := resolveActor(actor)
	s.RecordAuditLog(s.DB, a, "CLOSING", pCode, "LOCK",
		fmt.Sprintf("Tutup Buku Bulanan %s selesai & periode dikunci", pCode), nil)

	return &domain.MonthlyClosingResult{
		PeriodCode:   pCode,
		Period:       *lockedPeriod,
		Depreciation: depRes,
		Locked:       true,
		Message:      fmt.Sprintf("Tutup Buku Bulanan %s berhasil — penyusutan aset tetap diproses dan periode dikunci.", pCode),
	}, nil
}

// RunAnnualClosing menjalankan Tutup Buku Tahunan (Tahun Buku YYYY):
//   - Idempotent: mencegah penutupan ganda jika JV-CLOSE-<YYYY> berstatus POSTED sudah ada
//   - Men-nol-kan seluruh akun Pendapatan (REVENUE) & Beban/HPP (EXPENSE) tahun YYYY
//   - Memindahkan Laba/Rugi Bersih ke akun Laba Ditahan (default 3103 LABA DITAHAN) dalam 1 transaksi ACID
//   - Mengunci seluruh 12 periode bulanan tahun YYYY (jika lock_all_periods != false).
func (s *AccountingService) RunAnnualClosing(req domain.AnnualClosingRequest, actor domain.AccountingActor) (*domain.AnnualClosingResult, error) {
	year := req.FiscalYear
	if year < 2000 || year > 2099 {
		return nil, errors.New("tahun buku (fiscal_year) tidak valid")
	}

	closeEntryNo := fmt.Sprintf("JV-CLOSE-%d", year)
	var existing domain.JournalEntry
	if err := s.DB.Where("entry_number = ? AND status != ?", closeEntryNo, "VOIDED").First(&existing).Error; err == nil {
		return nil, fmt.Errorf("tutup buku tahun %d sudah pernah dilakukan (%s); batalkan (Void) jurnal penutup lama terlebih dahulu jika ingin mengulang", year, existing.EntryNumber)
	}

	startStr := fmt.Sprintf("%d-01-01", year)
	endStr := fmt.Sprintf("%d-12-31", year)
	closeDate := time.Date(year, 12, 31, 23, 59, 0, 0, time.Local)

	// Resolusi kode akun Laba Ditahan dari accounting_settings (default 3103)
	reCode := "3103"
	var setting domain.AccountingSetting
	if err := s.DB.Preload("Account").Where("key = ?", "default_retained_earnings").First(&setting).Error; err == nil {
		if setting.AccountID != nil && setting.Account.Code != "" {
			reCode = setting.Account.Code
		} else if strings.TrimSpace(setting.Value) != "" {
			reCode = strings.TrimSpace(setting.Value)
		}
	}

	a := resolveActor(actor)
	var res domain.AnnualClosingResult

	err := s.DB.Transaction(func(tx *gorm.DB) error {
		var reAcc domain.Account
		if err := tx.Where("code = ? AND is_header = false", reCode).First(&reAcc).Error; err != nil {
			return fmt.Errorf("akun Laba Ditahan (%s) tidak ditemukan di COA", reCode)
		}

		// Agregasi seluruh akun REVENUE & EXPENSE selama tahun buku YYYY (kecuali CLOSING)
		type accMov struct {
			AccountID uint
			Debet     float64
			Kredit    float64
		}
		var movs []accMov
		if err := tx.Table("journal_items").
			Select("journal_items.account_id, COALESCE(SUM(journal_items.debet),0) as debet, COALESCE(SUM(journal_items.kredit),0) as kredit").
			Joins("JOIN journal_entries ON journal_entries.id = journal_items.journal_entry_id").
			Joins("JOIN accounts ON accounts.id = journal_items.account_id").
			Where("journal_items.deleted_at IS NULL AND journal_entries.deleted_at IS NULL AND accounts.deleted_at IS NULL").
			Where("accounts.is_header = false AND accounts.type IN ('REVENUE', 'EXPENSE')").
			Where("journal_entries.status IN ('POSTED', 'VOIDED')").
			Where("COALESCE(journal_entries.entry_type, 'GENERAL') != 'CLOSING'").
			Where("journal_entries.date BETWEEN ? AND ?", startStr+" 00:00:00", endStr+" 23:59:59").
			Group("journal_items.account_id").
			Scan(&movs).Error; err != nil {
			return err
		}

		if len(movs) == 0 {
			return fmt.Errorf("tidak ada transaksi Pendapatan/Beban pada tahun buku %d untuk ditutup", year)
		}

		// Ambil detail akun untuk sorting kode yang rapi
		var accList []domain.Account
		tx.Where("is_header = false AND type IN ('REVENUE', 'EXPENSE')").Find(&accList)
		accMap := make(map[uint]domain.Account, len(accList))
		for _, ac := range accList {
			accMap[ac.ID] = ac
		}

		sort.Slice(movs, func(i, j int) bool {
			return accMap[movs[i].AccountID].Code < accMap[movs[j].AccountID].Code
		})

		var items []domain.JournalItem
		var totRev, totExp float64

		for _, m := range movs {
			ac := accMap[m.AccountID]
			if ac.Type == "REVENUE" {
				net := roundMoney(m.Kredit - m.Debet)
				if math.Abs(net) < 0.01 {
					continue
				}
				totRev = roundMoney(totRev + net)
				if net > 0 {
					// Tutup saldo Kredit Pendapatan -> Debet
					items = append(items, domain.JournalItem{
						AccountID:   ac.ID,
						Description: fmt.Sprintf("Penutupan Akun Pendapatan %s (%d)", ac.Name, year),
						Branch:      "Toko Utama",
						Debet:       net,
						Kredit:      0,
					})
				} else {
					// Akun kontra pendapatan (misal Retur Penjualan bersaldo Debet) -> Kredit
					items = append(items, domain.JournalItem{
						AccountID:   ac.ID,
						Description: fmt.Sprintf("Penutupan Akun Kontra Pendapatan %s (%d)", ac.Name, year),
						Branch:      "Toko Utama",
						Debet:       0,
						Kredit:      math.Abs(net),
					})
				}
			} else if ac.Type == "EXPENSE" {
				net := roundMoney(m.Debet - m.Kredit)
				if math.Abs(net) < 0.01 {
					continue
				}
				totExp = roundMoney(totExp + net)
				if net > 0 {
					// Tutup saldo Debet Beban/HPP -> Kredit
					items = append(items, domain.JournalItem{
						AccountID:   ac.ID,
						Description: fmt.Sprintf("Penutupan Akun Beban/HPP %s (%d)", ac.Name, year),
						Branch:      "Toko Utama",
						Debet:       0,
						Kredit:      net,
					})
				} else {
					// Akun kontra beban (misal Potongan Pembelian bersaldo Kredit) -> Debet
					items = append(items, domain.JournalItem{
						AccountID:   ac.ID,
						Description: fmt.Sprintf("Penutupan Akun Kontra Beban %s (%d)", ac.Name, year),
						Branch:      "Toko Utama",
						Debet:       math.Abs(net),
						Kredit:      0,
					})
				}
			}
		}

		if len(items) == 0 {
			return fmt.Errorf("seluruh saldo akun Laba Rugi tahun %d sudah nol", year)
		}

		netIncome := roundMoney(totRev - totExp)
		if netIncome > 0.005 {
			// Laba Bersih menambah Laba Ditahan (Kredit)
			items = append(items, domain.JournalItem{
				AccountID:   reAcc.ID,
				Description: fmt.Sprintf("Pemindahan Laba Bersih Tahun Buku %d ke %s", year, reAcc.Name),
				Branch:      "Toko Utama",
				Debet:       0,
				Kredit:      netIncome,
			})
		} else if netIncome < -0.005 {
			// Rugi Bersih mengurangi Laba Ditahan (Debet)
			items = append(items, domain.JournalItem{
				AccountID:   reAcc.ID,
				Description: fmt.Sprintf("Pemindahan Rugi Bersih Tahun Buku %d ke %s", year, reAcc.Name),
				Branch:      "Toko Utama",
				Debet:       math.Abs(netIncome),
				Kredit:      0,
			})
		}

		// Validasi ketat Debet == Kredit
		var totD, totK float64
		for _, it := range items {
			totD = roundMoney(totD + it.Debet)
			totK = roundMoney(totK + it.Kredit)
		}
		if math.Abs(totD-totK) > 0.02 {
			return fmt.Errorf("jurnal penutup tahunan tidak seimbang (Debet %.2f vs Kredit %.2f)", totD, totK)
		}

		desc := fmt.Sprintf("Jurnal Penutup Tahun Buku %d — Transfer Laba/Rugi Bersih ke %s %s", year, reAcc.Code, reAcc.Name)
		if strings.TrimSpace(req.Notes) != "" {
			desc += " | " + strings.TrimSpace(req.Notes)
		}

		now := time.Now()
		je := domain.JournalEntry{
			EntryNumber: closeEntryNo,
			Date:        closeDate,
			Description: desc,
			Reference:   fmt.Sprintf("CLOSE-%d", year),
			Location:    "Toko Utama",
			Status:      "POSTED",
			EntryType:   "CLOSING",
			IsManual:    false,
			CreatedBy:   a.Name,
			UpdatedBy:   a.Name,
			PostedBy:    a.Name,
			PostedAt:    &now,
			Items:       items,
		}
		if err := tx.Create(&je).Error; err != nil {
			return fmt.Errorf("gagal menyimpan jurnal penutup tahunan: %w", err)
		}

		res = domain.AnnualClosingResult{
			FiscalYear:           year,
			TotalRevenueClosed:   totRev,
			TotalExpenseClosed:   totExp,
			NetIncomeTransferred: netIncome,
			RetainedEarningsCode: reAcc.Code,
			ClosingJournalID:     je.ID,
			ClosingJournalNumber: je.EntryNumber,
			Journal:              je,
		}

		s.RecordAuditLog(tx, a, "CLOSING", closeEntryNo, "POST",
			fmt.Sprintf("Tutup Buku Tahunan %d (%s): Pendapatan Rp %.0f | Beban Rp %.0f | Laba/Rugi Bersih Rp %.0f -> %s",
				year, closeEntryNo, totRev, totExp, netIncome, reAcc.Code), nil)
		return nil
	})
	if err != nil {
		return nil, err
	}

	// Kunci seluruh 12 periode bulanan untuk tahun buku tersebut (default true)
	lockAll := true
	if req.LockAllPeriods != nil {
		lockAll = *req.LockAllPeriods
	}
	if lockAll {
		_, _ = s.EnsureFiscalYearPeriods(s.DB, year, actor)
		now := time.Now()
		lockRes := s.DB.Model(&domain.AccountingPeriod{}).
			Where("fiscal_year = ? AND status != ?", year, "LOCKED").
			Updates(map[string]interface{}{
				"status":    "LOCKED",
				"locked_by": a.Name,
				"locked_at": &now,
				"notes":     fmt.Sprintf("Dikunci otomatis melalui Tutup Buku Tahunan %d (%s)", year, closeEntryNo),
			})
		res.LockedPeriodsCount = int(lockRes.RowsAffected)
	}

	s.DB.Preload("Items.Account").First(&res.Journal, res.ClosingJournalID)
	res.Message = fmt.Sprintf("Tutup Buku Tahunan %d selesai! Jurnal %s diposting dan Laba/Rugi Rp %.0f dipindahkan ke %s.",
		year, res.ClosingJournalNumber, res.NetIncomeTransferred, res.RetainedEarningsCode)
	return &res, nil
}
