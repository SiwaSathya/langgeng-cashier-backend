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
// FASE 2.4 — ASET TETAP (DUAL PENYUSUTAN KOMERSIAL VS FISKAL & PELEPASAN)
// ============================================================================

// fiscalGroupDefaults mengembalikan parameter penyusutan fiskal sesuai UU PPh Pasal 11:
// - Kelompok 1: 4 tahun (48 bln), Garis Lurus 25%/thn, Saldo Menurun 50%/thn
// - Kelompok 2: 8 tahun (96 bln), Garis Lurus 12.5%/thn, Saldo Menurun 25%/thn
// - Kelompok 3: 16 tahun (192 bln), Garis Lurus 6.25%/thn, Saldo Menurun 12.5%/thn
// - Kelompok 4: 20 tahun (240 bln), Garis Lurus 5%/thn, Saldo Menurun 10%/thn
// - Bangunan Permanen: 20 tahun (240 bln), Garis Lurus 5%/thn (tidak boleh saldo menurun)
// - Bangunan Non-Permanen: 10 tahun (120 bln), Garis Lurus 10%/thn (tidak boleh saldo menurun)
func fiscalGroupDefaults(group string) (months int, slRate float64, dbRate float64, allowDeclining bool) {
	switch strings.ToUpper(strings.TrimSpace(group)) {
	case "KELOMPOK_2":
		return 96, 0.125, 0.25, true
	case "KELOMPOK_3":
		return 192, 0.0625, 0.125, true
	case "KELOMPOK_4":
		return 240, 0.05, 0.10, true
	case "BANGUNAN_PERMANEN":
		return 240, 0.05, 0.05, false
	case "BANGUNAN_NON_PERMANEN":
		return 120, 0.10, 0.10, false
	default: // KELOMPOK_1
		return 48, 0.25, 0.50, true
	}
}

func normalizeFiscalGroup(group string) string {
	switch strings.ToUpper(strings.TrimSpace(group)) {
	case "KELOMPOK_1", "KELOMPOK_2", "KELOMPOK_3", "KELOMPOK_4", "BANGUNAN_PERMANEN", "BANGUNAN_NON_PERMANEN":
		return strings.ToUpper(strings.TrimSpace(group))
	default:
		return "KELOMPOK_1"
	}
}

func normalizeDepreciationMethod(method string) string {
	m := strings.ToUpper(strings.TrimSpace(method))
	if m == "DECLINING_BALANCE" || m == "SALDO_MENURUN" {
		return "DECLINING_BALANCE"
	}
	return "STRAIGHT_LINE"
}

func resolveDetailAccountByIDOrCode(tx *gorm.DB, id uint, fallbackCode string) (*domain.Account, error) {
	var acc domain.Account
	if id > 0 {
		if err := tx.First(&acc, id).Error; err != nil {
			return nil, fmt.Errorf("akun COA #%d tidak ditemukan", id)
		}
		if acc.IsHeader {
			return nil, fmt.Errorf("akun '%s - %s' adalah akun Header, pilih akun Detail", acc.Code, acc.Name)
		}
		return &acc, nil
	}
	if err := tx.Where("code = ? AND is_header = false", fallbackCode).First(&acc).Error; err != nil {
		return nil, fmt.Errorf("akun default %s tidak ditemukan di COA", fallbackCode)
	}
	return &acc, nil
}

func (s *AccountingService) GetFixedAssets(status, location string) ([]domain.FixedAsset, error) {
	q := s.DB.Model(&domain.FixedAsset{}).
		Preload("AssetAccount").
		Preload("AccumDepAccount").
		Preload("DepExpenseAccount")

	if strings.TrimSpace(status) != "" {
		q = q.Where("UPPER(status) = ?", strings.ToUpper(strings.TrimSpace(status)))
	}
	if strings.TrimSpace(location) != "" && !strings.EqualFold(strings.TrimSpace(location), "Semua Toko") {
		q = q.Where("location = ?", strings.TrimSpace(location))
	}

	var list []domain.FixedAsset
	err := q.Order("status asc, acquisition_date desc, id desc").Find(&list).Error
	return list, err
}

func (s *AccountingService) CreateFixedAsset(req domain.CreateFixedAssetRequest, actor domain.AccountingActor) (*domain.FixedAsset, error) {
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return nil, errors.New("nama aset tetap wajib diisi")
	}
	cost := roundMoney(req.AcquisitionCost)
	if cost <= 0 {
		return nil, errors.New("harga perolehan aset harus lebih dari 0")
	}
	residual := roundMoney(req.ResidualValue)
	if residual < 0 || residual >= cost {
		return nil, errors.New("nilai residu harus >= 0 dan lebih kecil dari harga perolehan")
	}

	acqDate := time.Now()
	if strings.TrimSpace(req.AcquisitionDate) != "" {
		parsed, err := time.Parse("2006-01-02", strings.TrimSpace(req.AcquisitionDate))
		if err != nil {
			return nil, errors.New("format tanggal perolehan tidak valid (gunakan YYYY-MM-DD)")
		}
		acqDate = parsed
	}

	commMethod := normalizeDepreciationMethod(req.CommercialMethod)
	commLife := req.CommercialUsefulLifeMonths
	if commLife <= 0 {
		commLife = 48
	}

	fiscGroup := normalizeFiscalGroup(req.FiscalGroup)
	fiscLife, _, _, allowDB := fiscalGroupDefaults(fiscGroup)
	fiscMethod := normalizeDepreciationMethod(req.FiscalMethod)
	if !allowDB {
		fiscMethod = "STRAIGHT_LINE"
	}

	cat := strings.TrimSpace(req.Category)
	if cat == "" {
		cat = "Inventaris"
	}
	loc := strings.TrimSpace(req.Location)
	if loc == "" || strings.EqualFold(loc, "Semua Toko") {
		loc = "Toko Utama"
	}

	code := strings.ToUpper(strings.TrimSpace(req.AssetCode))
	if code == "" {
		uid := strings.ToUpper(strings.ReplaceAll(uuid.New().String(), "-", "")[:5])
		code = fmt.Sprintf("FA-%s-%s", acqDate.Format("200601"), uid)
	}

	defaultAssetCode := "1201"
	if strings.Contains(strings.ToLower(cat), "kendaraan") || strings.Contains(strings.ToLower(name), "mobil") || strings.Contains(strings.ToLower(name), "motor") {
		defaultAssetCode = "1202"
	}

	a := resolveActor(actor)
	var created domain.FixedAsset

	err := s.DB.Transaction(func(tx *gorm.DB) error {
		assetAcc, err := resolveDetailAccountByIDOrCode(tx, req.AssetAccountID, defaultAssetCode)
		if err != nil {
			return err
		}
		accumAcc, err := resolveDetailAccountByIDOrCode(tx, req.AccumDepAccountID, "1203")
		if err != nil {
			return err
		}
		expAcc, err := resolveDetailAccountByIDOrCode(tx, req.DepExpenseAccountID, "6132")
		if err != nil {
			return err
		}

		created = domain.FixedAsset{
			AssetCode:                  code,
			Name:                       name,
			Category:                   cat,
			Location:                   loc,
			AcquisitionDate:            acqDate,
			AcquisitionCost:            cost,
			ResidualValue:              residual,
			CommercialMethod:           commMethod,
			CommercialUsefulLifeMonths: commLife,
			FiscalGroup:                fiscGroup,
			FiscalMethod:               fiscMethod,
			FiscalUsefulLifeMonths:     fiscLife,
			AssetAccountID:             assetAcc.ID,
			AccumDepAccountID:          accumAcc.ID,
			DepExpenseAccountID:        expAcc.ID,
			AccumulatedCommercialDep:   0,
			AccumulatedFiscalDep:       0,
			BookValueCommercial:        cost,
			BookValueFiscal:            cost,
			Status:                     "ACTIVE",
			Notes:                      strings.TrimSpace(req.Notes),
			CreatedBy:                  a.Name,
		}
		if err := tx.Create(&created).Error; err != nil {
			return fmt.Errorf("gagal menyimpan aset tetap (pastikan kode aset unik): %w", err)
		}

		s.RecordAuditLog(tx, a, "FIXED_ASSET", created.AssetCode, "CREATE",
			fmt.Sprintf("Registrasi Aset Tetap %s (%s) — Rp %.0f | Komersial: %s %d bln | Fiskal: %s %s %d bln",
				created.AssetCode, created.Name, created.AcquisitionCost, created.CommercialMethod, created.CommercialUsefulLifeMonths,
				created.FiscalGroup, created.FiscalMethod, created.FiscalUsefulLifeMonths), nil)
		return nil
	})
	if err != nil {
		return nil, err
	}

	s.DB.Preload("AssetAccount").Preload("AccumDepAccount").Preload("DepExpenseAccount").First(&created, created.ID)
	return &created, nil
}

func (s *AccountingService) UpdateFixedAsset(id uint, req domain.CreateFixedAssetRequest, actor domain.AccountingActor) (*domain.FixedAsset, error) {
	var asset domain.FixedAsset
	if err := s.DB.First(&asset, id).Error; err != nil {
		return nil, errors.New("aset tetap tidak ditemukan")
	}
	if asset.Status == "DISPOSED" {
		return nil, errors.New("aset tetap yang sudah dilepas (DISPOSED) tidak dapat diubah")
	}

	var logCount int64
	s.DB.Model(&domain.AssetDepreciationLog{}).Where("fixed_asset_id = ?", asset.ID).Count(&logCount)

	a := resolveActor(actor)
	err := s.DB.Transaction(func(tx *gorm.DB) error {
		if strings.TrimSpace(req.Name) != "" {
			asset.Name = strings.TrimSpace(req.Name)
		}
		if strings.TrimSpace(req.Category) != "" {
			asset.Category = strings.TrimSpace(req.Category)
		}
		if strings.TrimSpace(req.Location) != "" && !strings.EqualFold(strings.TrimSpace(req.Location), "Semua Toko") {
			asset.Location = strings.TrimSpace(req.Location)
		}
		asset.Notes = strings.TrimSpace(req.Notes)

		// Parameter finansial hanya boleh diubah jika belum pernah disusutkan
		if logCount == 0 {
			if req.AcquisitionCost > 0 {
				asset.AcquisitionCost = roundMoney(req.AcquisitionCost)
				asset.BookValueCommercial = asset.AcquisitionCost
				asset.BookValueFiscal = asset.AcquisitionCost
			}
			if req.ResidualValue >= 0 && req.ResidualValue < asset.AcquisitionCost {
				asset.ResidualValue = roundMoney(req.ResidualValue)
			}
			if strings.TrimSpace(req.AcquisitionDate) != "" {
				if parsed, err := time.Parse("2006-01-02", strings.TrimSpace(req.AcquisitionDate)); err == nil {
					asset.AcquisitionDate = parsed
				}
			}
			if strings.TrimSpace(req.CommercialMethod) != "" {
				asset.CommercialMethod = normalizeDepreciationMethod(req.CommercialMethod)
			}
			if req.CommercialUsefulLifeMonths > 0 {
				asset.CommercialUsefulLifeMonths = req.CommercialUsefulLifeMonths
			}
			if strings.TrimSpace(req.FiscalGroup) != "" {
				fiscGroup := normalizeFiscalGroup(req.FiscalGroup)
				fiscLife, _, _, allowDB := fiscalGroupDefaults(fiscGroup)
				asset.FiscalGroup = fiscGroup
				asset.FiscalUsefulLifeMonths = fiscLife
				if strings.TrimSpace(req.FiscalMethod) != "" {
					asset.FiscalMethod = normalizeDepreciationMethod(req.FiscalMethod)
				}
				if !allowDB {
					asset.FiscalMethod = "STRAIGHT_LINE"
				}
			}
			if req.AssetAccountID > 0 {
				acc, err := resolveDetailAccountByIDOrCode(tx, req.AssetAccountID, "1201")
				if err != nil {
					return err
				}
				asset.AssetAccountID = acc.ID
			}
			if req.AccumDepAccountID > 0 {
				acc, err := resolveDetailAccountByIDOrCode(tx, req.AccumDepAccountID, "1203")
				if err != nil {
					return err
				}
				asset.AccumDepAccountID = acc.ID
			}
			if req.DepExpenseAccountID > 0 {
				acc, err := resolveDetailAccountByIDOrCode(tx, req.DepExpenseAccountID, "6132")
				if err != nil {
					return err
				}
				asset.DepExpenseAccountID = acc.ID
			}
		}

		if err := tx.Save(&asset).Error; err != nil {
			return err
		}
		s.RecordAuditLog(tx, a, "FIXED_ASSET", asset.AssetCode, "UPDATE",
			fmt.Sprintf("Update Aset Tetap %s (%s)", asset.AssetCode, asset.Name), nil)
		return nil
	})
	if err != nil {
		return nil, err
	}

	s.DB.Preload("AssetAccount").Preload("AccumDepAccount").Preload("DepExpenseAccount").First(&asset, asset.ID)
	return &asset, nil
}

func (s *AccountingService) DeleteFixedAsset(id uint, actor domain.AccountingActor) error {
	var asset domain.FixedAsset
	if err := s.DB.First(&asset, id).Error; err != nil {
		return errors.New("aset tetap tidak ditemukan")
	}
	var logCount int64
	s.DB.Model(&domain.AssetDepreciationLog{}).Where("fixed_asset_id = ?", asset.ID).Count(&logCount)
	if logCount > 0 || asset.Status == "DISPOSED" {
		return errors.New("aset tetap yang sudah memiliki riwayat penyusutan atau sudah dilepas tidak dapat dihapus; gunakan fitur Pelepasan Aset")
	}

	a := resolveActor(actor)
	return s.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Delete(&asset).Error; err != nil {
			return err
		}
		s.RecordAuditLog(tx, a, "FIXED_ASSET", asset.AssetCode, "DELETE",
			fmt.Sprintf("Hapus Aset Tetap %s (%s)", asset.AssetCode, asset.Name), nil)
		return nil
	})
}

func (s *AccountingService) GetAssetDepreciationLogs(periodCode string, assetID uint) ([]domain.AssetDepreciationLog, error) {
	q := s.DB.Model(&domain.AssetDepreciationLog{}).
		Preload("FixedAsset").
		Preload("JournalEntry")

	if strings.TrimSpace(periodCode) != "" {
		q = q.Where("period_code = ?", strings.TrimSpace(periodCode))
	}
	if assetID > 0 {
		q = q.Where("fixed_asset_id = ?", assetID)
	}

	var logs []domain.AssetDepreciationLog
	err := q.Order("period_code desc, id desc").Limit(200).Find(&logs).Error
	return logs, err
}

// RunMonthlyDepreciation menghitung penyusutan bulanan Komersial vs Fiskal untuk seluruh aset ACTIVE
// pada periode YYYY-MM, bersifat idempotent per (fixed_asset_id, period_code), serta otomatis
// membukukan 1 jurnal penyusutan komersial yang seimbang (Debet Beban Penyusutan vs Kredit Akumulasi Penyusutan).
func (s *AccountingService) RunMonthlyDepreciation(periodCode string, actor domain.AccountingActor) (*domain.MonthlyDepreciationResult, error) {
	pCode := strings.TrimSpace(periodCode)
	if pCode == "" {
		pCode = time.Now().Format("2006-01")
	}
	periodStart, err := time.Parse("2006-01", pCode)
	if err != nil {
		return nil, errors.New("format period_code tidak valid (gunakan YYYY-MM, misal: 2026-04)")
	}
	periodEnd := periodStart.AddDate(0, 1, -1) // Akhir bulan periode berjalan

	a := resolveActor(actor)
	res := &domain.MonthlyDepreciationResult{
		PeriodCode: pCode,
		Logs:       []domain.AssetDepreciationLog{},
	}

	err = s.DB.Transaction(func(tx *gorm.DB) error {
		if err := s.EnsureDateInOpenPeriod(tx, periodEnd); err != nil {
			return err
		}

		var assets []domain.FixedAsset
		if err := tx.Where("status = ? AND acquisition_date <= ?", "ACTIVE", periodEnd).
			Order("id asc").Find(&assets).Error; err != nil {
			return err
		}
		if len(assets) == 0 {
			return nil
		}

		// Cek aset yang sudah pernah disusutkan di periode ini (idempotent)
		var existingLogs []domain.AssetDepreciationLog
		tx.Where("period_code = ?", pCode).Find(&existingLogs)
		alreadyRun := make(map[uint]bool, len(existingLogs))
		for _, l := range existingLogs {
			alreadyRun[l.FixedAssetID] = true
		}

		type depLineCalc struct {
			asset *domain.FixedAsset
			comm  float64
			fisc  float64
			diff  float64
		}
		var calcs []depLineCalc

		for i := range assets {
			asset := &assets[i]
			if alreadyRun[asset.ID] {
				res.SkippedAssets++
				continue
			}

			// 1. Hitung penyusutan Komersial bulanan
			commRemaining := roundMoney(asset.BookValueCommercial - asset.ResidualValue)
			var commDep float64
			if commRemaining > 0.005 && asset.CommercialUsefulLifeMonths > 0 {
				if asset.CommercialMethod == "DECLINING_BALANCE" {
					years := float64(asset.CommercialUsefulLifeMonths) / 12.0
					if years < 1 {
						years = 1
					}
					annualRate := 2.0 / years
					if annualRate > 1.0 {
						annualRate = 1.0
					}
					commDep = roundMoney((asset.BookValueCommercial * annualRate) / 12.0)
				} else {
					commDep = roundMoney((asset.AcquisitionCost - asset.ResidualValue) / float64(asset.CommercialUsefulLifeMonths))
				}
				if commDep > commRemaining {
					commDep = commRemaining
				}
				if commDep < 0 {
					commDep = 0
				}
			}

			// 2. Hitung penyusutan Fiskal bulanan (UU PPh Pasal 11: nilai residu fiskal selalu 0)
			fiscRemaining := roundMoney(asset.BookValueFiscal)
			var fiscDep float64
			if fiscRemaining > 0.005 {
				fiscMonths, slRate, dbRate, allowDB := fiscalGroupDefaults(asset.FiscalGroup)
				if asset.FiscalMethod == "DECLINING_BALANCE" && allowDB {
					fiscDep = roundMoney((asset.BookValueFiscal * dbRate) / 12.0)
				} else {
					if fiscMonths > 0 {
						fiscDep = roundMoney((asset.AcquisitionCost * slRate) / 12.0)
					}
				}
				if fiscDep > fiscRemaining {
					fiscDep = fiscRemaining
				}
				if fiscDep < 0 {
					fiscDep = 0
				}
			}

			if commDep <= 0.005 && fiscDep <= 0.005 {
				res.SkippedAssets++
				continue
			}

			diff := roundMoney(commDep - fiscDep)
			calcs = append(calcs, depLineCalc{
				asset: asset,
				comm:  commDep,
				fisc:  fiscDep,
				diff:  diff,
			})
		}

		if len(calcs) == 0 {
			return nil
		}

		// Bangun 1 Jurnal Konsolidasi Penyusutan Komersial jika ada nominal komersial > 0
		var journalID *uint
		var journalItems []domain.JournalItem
		for _, c := range calcs {
			if c.comm <= 0.005 {
				continue
			}
			lineDesc := fmt.Sprintf("Penyusutan %s — %s (%s)", pCode, c.asset.Name, c.asset.AssetCode)
			journalItems = append(journalItems,
				domain.JournalItem{
					AccountID:   c.asset.DepExpenseAccountID,
					Description: lineDesc,
					Branch:      c.asset.Location,
					Debet:       c.comm,
					Kredit:      0,
				},
				domain.JournalItem{
					AccountID:   c.asset.AccumDepAccountID,
					Description: lineDesc,
					Branch:      c.asset.Location,
					Debet:       0,
					Kredit:      c.comm,
				},
			)
		}

		if len(journalItems) > 0 {
			uid := strings.ToUpper(strings.ReplaceAll(uuid.New().String(), "-", "")[:6])
			now := time.Now()
			je := domain.JournalEntry{
				EntryNumber: fmt.Sprintf("JV-DEP-%s-%s", strings.ReplaceAll(pCode, "-", ""), uid),
				Date:        periodEnd,
				Description: fmt.Sprintf("Penyusutan Bulanan Aset Tetap Periode %s (%d aset)", pCode, len(calcs)),
				Reference:   "DEP-" + pCode,
				Location:    "Toko Utama",
				Status:      "POSTED",
				EntryType:   "DEPRECIATION",
				IsManual:    false,
				CreatedBy:   a.Name,
				UpdatedBy:   a.Name,
				PostedBy:    a.Name,
				PostedAt:    &now,
				Items:       journalItems,
			}
			if err := tx.Create(&je).Error; err != nil {
				return fmt.Errorf("gagal membuat jurnal penyusutan bulanan: %w", err)
			}
			journalID = &je.ID
			res.JournalEntryID = journalID
			res.JournalEntryNumber = je.EntryNumber
		}

		// Simpan log & update akumulasi + nilai buku masing-masing aset
		for _, c := range calcs {
			c.asset.AccumulatedCommercialDep = roundMoney(c.asset.AccumulatedCommercialDep + c.comm)
			c.asset.BookValueCommercial = roundMoney(math.Max(c.asset.ResidualValue, c.asset.AcquisitionCost-c.asset.AccumulatedCommercialDep))
			c.asset.AccumulatedFiscalDep = roundMoney(c.asset.AccumulatedFiscalDep + c.fisc)
			c.asset.BookValueFiscal = roundMoney(math.Max(0, c.asset.AcquisitionCost-c.asset.AccumulatedFiscalDep))

			if err := tx.Save(c.asset).Error; err != nil {
				return err
			}

			logRow := domain.AssetDepreciationLog{
				FixedAssetID:     c.asset.ID,
				PeriodCode:       pCode,
				DepreciationDate: periodEnd,
				CommercialAmount: c.comm,
				FiscalAmount:     c.fisc,
				FiscalDifference: c.diff,
				JournalEntryID:   journalID,
				CreatedBy:        a.Name,
			}
			if err := tx.Create(&logRow).Error; err != nil {
				return err
			}
			logRow.FixedAsset = *c.asset
			res.Logs = append(res.Logs, logRow)
			res.ProcessedAssets++
			res.TotalCommercialDep = roundMoney(res.TotalCommercialDep + c.comm)
			res.TotalFiscalDep = roundMoney(res.TotalFiscalDep + c.fisc)
			res.TotalFiscalDifference = roundMoney(res.TotalFiscalDifference + c.diff)
		}

		s.RecordAuditLog(tx, a, "FIXED_ASSET", pCode, "DEPRECIATE",
			fmt.Sprintf("Penyusutan Bulanan %s: %d aset | Komersial Rp %.0f | Fiskal Rp %.0f | Selisih Rp %.0f (%s)",
				pCode, res.ProcessedAssets, res.TotalCommercialDep, res.TotalFiscalDep, res.TotalFiscalDifference, res.JournalEntryNumber), nil)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

// DisposeFixedAsset mencatat pelepasan/penjualan aset tetap, menghitung Laba/Rugi pelepasan
// terhadap Nilai Buku Komersial, dan membukukan jurnal pelepasan otomatis secara ACID.
func (s *AccountingService) DisposeFixedAsset(id uint, req domain.DisposeFixedAssetRequest, actor domain.AccountingActor) (*domain.FixedAsset, *domain.JournalEntry, error) {
	proceeds := roundMoney(req.DisposalProceeds)
	if proceeds < 0 {
		return nil, nil, errors.New("nilai hasil penjualan/pelepasan aset tidak boleh negatif")
	}

	dispDate := time.Now()
	if strings.TrimSpace(req.DisposalDate) != "" {
		parsed, err := time.Parse("2006-01-02", strings.TrimSpace(req.DisposalDate))
		if err != nil {
			return nil, nil, errors.New("format tanggal pelepasan tidak valid (gunakan YYYY-MM-DD)")
		}
		dispDate = parsed
	}

	a := resolveActor(actor)
	var asset domain.FixedAsset
	var journal domain.JournalEntry

	err := s.DB.Transaction(func(tx *gorm.DB) error {
		if err := s.EnsureDateInOpenPeriod(tx, dispDate); err != nil {
			return err
		}
		if err := tx.First(&asset, id).Error; err != nil {
			return errors.New("aset tetap tidak ditemukan")
		}
		if asset.Status == "DISPOSED" {
			return errors.New("aset tetap ini sudah berstatus DISPOSED")
		}

		nbv := roundMoney(asset.AcquisitionCost - asset.AccumulatedCommercialDep)
		gainLoss := roundMoney(proceeds - nbv) // > 0 Laba, < 0 Rugi

		var items []domain.JournalItem
		desc := fmt.Sprintf("Pelepasan/Penjualan Aset Tetap %s — %s", asset.AssetCode, asset.Name)
		if strings.TrimSpace(req.Notes) != "" {
			desc += " | " + strings.TrimSpace(req.Notes)
		}

		// 1. Debet Kas/Bank (jika ada hasil penjualan)
		if proceeds > 0.005 {
			cashAcc, err := resolveCashAccountForPayment(tx, req.CashAccountID)
			if err != nil {
				return err
			}
			items = append(items, domain.JournalItem{
				AccountID:   cashAcc.ID,
				Description: desc + " (Penerimaan Kas/Bank)",
				Branch:      asset.Location,
				Debet:       proceeds,
				Kredit:      0,
			})
		}

		// 2. Debet Akumulasi Penyusutan (menghapus akumulasi penyusutan)
		if asset.AccumulatedCommercialDep > 0.005 {
			items = append(items, domain.JournalItem{
				AccountID:   asset.AccumDepAccountID,
				Description: desc + " (Hapus Akumulasi Penyusutan)",
				Branch:      asset.Location,
				Debet:       roundMoney(asset.AccumulatedCommercialDep),
				Kredit:      0,
			})
		}

		// 3. Jika Rugi Pelepasan -> Debet 6132 BIAYA LAIN LAIN
		if gainLoss < -0.005 {
			lossAcc, err := resolveDetailAccountByIDOrCode(tx, 0, "6132")
			if err != nil {
				return err
			}
			items = append(items, domain.JournalItem{
				AccountID:   lossAcc.ID,
				Description: desc + " (Rugi Pelepasan Aset)",
				Branch:      asset.Location,
				Debet:       roundMoney(math.Abs(gainLoss)),
				Kredit:      0,
			})
		}

		// 4. Kredit Akun Aset Tetap sebesar Harga Perolehan
		items = append(items, domain.JournalItem{
			AccountID:   asset.AssetAccountID,
			Description: desc + " (Hapus Harga Perolehan)",
			Branch:      asset.Location,
			Debet:       0,
			Kredit:      roundMoney(asset.AcquisitionCost),
		})

		// 5. Jika Laba Pelepasan -> Kredit 4103 PENDAPATAN LAIN LAIN
		if gainLoss > 0.005 {
			gainAcc, err := resolveDetailAccountByIDOrCode(tx, 0, "4103")
			if err != nil {
				return err
			}
			items = append(items, domain.JournalItem{
				AccountID:   gainAcc.ID,
				Description: desc + " (Laba Pelepasan Aset)",
				Branch:      asset.Location,
				Debet:       0,
				Kredit:      gainLoss,
			})
		}

		// Validasi keseimbangan jurnal sebelum simpan
		var totD, totK float64
		for _, it := range items {
			totD += it.Debet
			totK += it.Kredit
		}
		if math.Abs(totD-totK) > 0.02 {
			return fmt.Errorf("jurnal pelepasan aset tidak seimbang (Debet %.2f vs Kredit %.2f)", totD, totK)
		}

		uid := strings.ToUpper(strings.ReplaceAll(uuid.New().String(), "-", "")[:6])
		now := time.Now()
		journal = domain.JournalEntry{
			EntryNumber: fmt.Sprintf("JV-DISP-%s-%s", dispDate.Format("20060102"), uid),
			Date:        dispDate,
			Description: desc,
			Reference:   asset.AssetCode,
			Location:    asset.Location,
			Status:      "POSTED",
			EntryType:   "ASSET_DISPOSAL",
			IsManual:    true,
			CreatedBy:   a.Name,
			UpdatedBy:   a.Name,
			PostedBy:    a.Name,
			PostedAt:    &now,
			Items:       items,
		}
		if err := tx.Create(&journal).Error; err != nil {
			return fmt.Errorf("gagal membuat jurnal pelepasan aset: %w", err)
		}

		asset.Status = "DISPOSED"
		asset.DisposalDate = &dispDate
		asset.DisposalProceeds = proceeds
		asset.DisposalGainLoss = gainLoss
		asset.DisposalJournalID = &journal.ID
		asset.BookValueCommercial = 0
		asset.BookValueFiscal = 0
		if strings.TrimSpace(req.Notes) != "" {
			asset.Notes = strings.TrimSpace(req.Notes)
		}
		if err := tx.Save(&asset).Error; err != nil {
			return err
		}

		s.RecordAuditLog(tx, a, "FIXED_ASSET", asset.AssetCode, "DISPOSE",
			fmt.Sprintf("Pelepasan Aset %s (%s): Hasil Rp %.0f | NBV Rp %.0f | Laba/Rugi Rp %.0f (%s)",
				asset.AssetCode, asset.Name, proceeds, nbv, gainLoss, journal.EntryNumber), nil)
		return nil
	})
	if err != nil {
		return nil, nil, err
	}

	s.DB.Preload("AssetAccount").Preload("AccumDepAccount").Preload("DepExpenseAccount").First(&asset, asset.ID)
	s.DB.Preload("Items.Account").First(&journal, journal.ID)
	return &asset, &journal, nil
}

// ============================================================================
// FASE 2.5 — PERSEDIAAN (AVERAGE HPP VALUATION & AUTO-JOURNAL STOCK OPNAME)
// ============================================================================

// GetInventoryValuation menghitung valuasi stok persediaan (metode Average HPP dari h_beli / h_pokok),
// membandingkannya dengan saldo Buku Besar akun 1115 PERSEDIAAN BARANG DAGANGAN, serta menampilkan
// daftar sesi Stock Opname Completed beserta status penjurnalan selisih persediaannya.
func (s *AccountingService) GetInventoryValuation(location string) (*domain.InventoryValuationResponse, error) {
	loc := strings.TrimSpace(location)
	filterByLoc := loc != "" && !strings.EqualFold(loc, "Semua Toko")

	resp := &domain.InventoryValuationResponse{
		Location:         loc,
		Method:           "AVERAGE",
		TopItems:         []domain.InventoryValuationItem{},
		CompletedOpnames: []domain.OpnameJournalSummary{},
	}
	if !filterByLoc {
		resp.Location = "Semua Toko"
	}

	var items []domain.InventoryValuationItem

	if filterByLoc {
		var stocks []domain.ProductStock
		if err := s.DB.Preload("Product").Where("location = ? AND saldo > 0", loc).Find(&stocks).Error; err != nil {
			return nil, err
		}
		for _, st := range stocks {
			avgHPP := st.Product.HBeli
			if avgHPP <= 0 {
				avgHPP = st.Product.HPokok
			}
			val := roundMoney(st.Saldo * avgHPP)
			items = append(items, domain.InventoryValuationItem{
				ProductID:   st.ProductID,
				ProductCode: st.Product.Kode,
				ProductName: st.Product.Nama,
				Location:    st.Location,
				Qty:         st.Saldo,
				AverageHPP:  roundMoney(avgHPP),
				TotalValue:  val,
			})
			resp.TotalSKUs++
			resp.TotalQty = roundMoney(resp.TotalQty + st.Saldo)
			resp.TotalStockValue = roundMoney(resp.TotalStockValue + val)
		}
	} else {
		var products []domain.Product
		if err := s.DB.Where("saldo > 0").Find(&products).Error; err != nil {
			return nil, err
		}
		for _, p := range products {
			avgHPP := p.HBeli
			if avgHPP <= 0 {
				avgHPP = p.HPokok
			}
			val := roundMoney(p.Saldo * avgHPP)
			items = append(items, domain.InventoryValuationItem{
				ProductID:   p.ID,
				ProductCode: p.Kode,
				ProductName: p.Nama,
				Location:    "Global",
				Qty:         p.Saldo,
				AverageHPP:  roundMoney(avgHPP),
				TotalValue:  val,
			})
			resp.TotalSKUs++
			resp.TotalQty = roundMoney(resp.TotalQty + p.Saldo)
			resp.TotalStockValue = roundMoney(resp.TotalStockValue + val)
		}
	}

	// Urutkan Top 50 berdasarkan nilai persediaan terbesar
	sort.Slice(items, func(i, j int) bool {
		return items[i].TotalValue > items[j].TotalValue
	})
	if len(items) > 50 {
		resp.TopItems = items[:50]
	} else {
		resp.TopItems = items
	}

	// Ambil saldo Buku Besar akun 1115 PERSEDIAAN BARANG DAGANGAN (hanya jurnal POSTED)
	var invAcc domain.Account
	if err := s.DB.Where("code = ? AND is_header = false", "1115").First(&invAcc).Error; err == nil {
		type sumRow struct {
			Debet  float64
			Kredit float64
		}
		var gl sumRow
		q := s.DB.Table("journal_items").
			Select("COALESCE(SUM(journal_items.debet),0) as debet, COALESCE(SUM(journal_items.kredit),0) as kredit").
			Joins("JOIN journal_entries ON journal_entries.id = journal_items.journal_entry_id").
			Where("journal_items.deleted_at IS NULL AND journal_items.account_id = ? AND journal_entries.deleted_at IS NULL AND journal_entries.status IN ('POSTED', 'VOIDED')", invAcc.ID)
		if filterByLoc {
			q = q.Where("journal_entries.location = ?", loc)
		}
		q.Scan(&gl)
		baseInit := invAcc.InitialBalance
		if filterByLoc {
			baseInit = 0
		}
		resp.GLInventoryBalance = roundMoney(baseInit + (gl.Debet - gl.Kredit))
	}
	resp.VarianceVsGL = roundMoney(resp.TotalStockValue - resp.GLInventoryBalance)

	// Daftar sesi Stock Opname Completed beserta status penjurnalan JV-OPNAME-<OpnameNo>
	opQ := s.DB.Model(&domain.StockOpname{}).Where("status = ?", "Completed")
	if filterByLoc {
		opQ = opQ.Where("location = ?", loc)
	}
	var opnames []domain.StockOpname
	opQ.Order("completed_at desc, id desc").Limit(30).Find(&opnames)

	for _, op := range opnames {
		entryNo := "JV-OPNAME-" + op.OpnameNo
		var je domain.JournalEntry
		posted := s.DB.Where("entry_number = ? AND status = ?", entryNo, "POSTED").First(&je).Error == nil
		summary := domain.OpnameJournalSummary{
			OpnameID:       op.ID,
			OpnameNo:       op.OpnameNo,
			Location:       op.Location,
			CompletedAt:    op.CompletedAt,
			TotalDiffQty:   op.TotalDiffQty,
			TotalDiffValue: roundMoney(op.TotalDiffValue),
			JournalPosted:  posted,
		}
		if posted {
			summary.JournalNumber = je.EntryNumber
		}
		resp.CompletedOpnames = append(resp.CompletedOpnames, summary)
	}

	return resp, nil
}

// AutoPostStockOpnameJournal otomatis membukukan jurnal penyesuaian selisih Stock Opname secara idempotent
// di dalam transaksi database yang sama (dipanggil dari OpnameService.ApproveSession maupun trigger manual).
//   - Surplus (totalDiffValue > 0): Debet 1115 PERSEDIAAN vs Kredit 4103 PENDAPATAN LAIN LAIN
//   - Defisit (totalDiffValue < 0): Debet 5104 HARGA POKOK PENJUALAN vs Kredit 1115 PERSEDIAAN
func (s *AccountingService) AutoPostStockOpnameJournal(tx *gorm.DB, opname *domain.StockOpname, items []domain.StockOpnameItem, actor domain.AccountingActor) (*domain.JournalEntry, error) {
	if opname == nil || strings.TrimSpace(opname.OpnameNo) == "" {
		return nil, nil
	}

	entryNo := "JV-OPNAME-" + opname.OpnameNo
	var existing domain.JournalEntry
	if err := tx.Where("entry_number = ? AND status != ?", entryNo, "VOIDED").First(&existing).Error; err == nil {
		// Sudah pernah dijurnal — idempotent
		return &existing, nil
	}

	// Hitung total nilai selisih dari item yang diterapkan (bukan Skipped)
	var totalDiffVal float64
	if len(items) > 0 {
		for _, it := range items {
			if it.Skipped {
				continue
			}
			val := it.DiscrepancyValue
			if math.Abs(val) < 0.001 && math.Abs(it.DiscrepancyQty) > 0.0001 && it.HBeli > 0 {
				val = it.DiscrepancyQty * it.HBeli
			}
			totalDiffVal += val
		}
	} else {
		var dbItems []domain.StockOpnameItem
		tx.Where("stock_opname_id = ? AND skipped = false", opname.ID).Find(&dbItems)
		if len(dbItems) > 0 {
			for _, it := range dbItems {
				val := it.DiscrepancyValue
				if math.Abs(val) < 0.001 && math.Abs(it.DiscrepancyQty) > 0.0001 && it.HBeli > 0 {
					val = it.DiscrepancyQty * it.HBeli
				}
				totalDiffVal += val
			}
		} else {
			totalDiffVal = opname.TotalDiffValue
		}
	}
	totalDiffVal = roundMoney(totalDiffVal)
	if math.Abs(totalDiffVal) < 0.01 {
		return nil, nil
	}

	// Pastikan akun COA tersedia (aman untuk unit test opname terisolasi yang belum seed COA)
	var invAcc, cogsAcc, gainAcc domain.Account
	if err := tx.Where("code = ? AND is_header = false", "1115").First(&invAcc).Error; err != nil {
		return nil, fmt.Errorf("akun 1115 PERSEDIAAN BARANG DAGANGAN belum tersedia di COA: %w", err)
	}

	postDate := time.Now()
	if opname.CompletedAt != nil {
		postDate = *opname.CompletedAt
	}
	if err := s.EnsureDateInOpenPeriod(tx, postDate); err != nil {
		return nil, err
	}

	loc := strings.TrimSpace(opname.Location)
	if loc == "" {
		loc = "Toko Utama"
	}

	absVal := roundMoney(math.Abs(totalDiffVal))
	var jItems []domain.JournalItem
	var desc string

	if totalDiffVal > 0 {
		// Surplus fisik: stok bertambah
		if err := tx.Where("code = ? AND is_header = false", "4103").First(&gainAcc).Error; err != nil {
			return nil, fmt.Errorf("akun 4103 PENDAPATAN LAIN LAIN belum tersedia di COA: %w", err)
		}
		desc = fmt.Sprintf("Penyesuaian Stock Opname (Surplus) %s — %s", opname.OpnameNo, loc)
		jItems = []domain.JournalItem{
			{AccountID: invAcc.ID, Description: desc, Branch: loc, Debet: absVal, Kredit: 0},
			{AccountID: gainAcc.ID, Description: desc, Branch: loc, Debet: 0, Kredit: absVal},
		}
	} else {
		// Defisit fisik: stok berkurang / hilang / rusak
		if err := tx.Where("code = ? AND is_header = false", "5104").First(&cogsAcc).Error; err != nil {
			return nil, fmt.Errorf("akun 5104 HARGA POKOK PENJUALAN belum tersedia di COA: %w", err)
		}
		desc = fmt.Sprintf("Penyesuaian Stock Opname (Defisit) %s — %s", opname.OpnameNo, loc)
		jItems = []domain.JournalItem{
			{AccountID: cogsAcc.ID, Description: desc, Branch: loc, Debet: absVal, Kredit: 0},
			{AccountID: invAcc.ID, Description: desc, Branch: loc, Debet: 0, Kredit: absVal},
		}
	}

	a := resolveActor(actor)
	now := time.Now()
	je := domain.JournalEntry{
		EntryNumber: entryNo,
		Date:        postDate,
		Description: desc,
		Reference:   opname.OpnameNo,
		Location:    loc,
		Status:      "POSTED",
		EntryType:   "OPNAME_ADJUST",
		IsManual:    false,
		CreatedBy:   a.Name,
		UpdatedBy:   a.Name,
		PostedBy:    a.Name,
		PostedAt:    &now,
		Items:       jItems,
	}
	if err := tx.Create(&je).Error; err != nil {
		return nil, fmt.Errorf("gagal membukukan jurnal penyesuaian opname: %w", err)
	}

	s.RecordAuditLog(tx, a, "STOCK_OPNAME", opname.OpnameNo, "POST",
		fmt.Sprintf("Auto-Journal Selisih Stock Opname %s (%s): Rp %.0f -> %s", opname.OpnameNo, loc, totalDiffVal, je.EntryNumber), nil)

	return &je, nil
}

// PostOpnameAdjustmentJournal memicu pembukuan jurnal selisih Stock Opname untuk sesi Completed
// secara manual dari tab Persediaan di modul Akuntansi (idempotent).
func (s *AccountingService) PostOpnameAdjustmentJournal(opnameID uint, actor domain.AccountingActor) (*domain.JournalEntry, error) {
	var opname domain.StockOpname
	if err := s.DB.First(&opname, opnameID).Error; err != nil {
		return nil, errors.New("dokumen stock opname tidak ditemukan")
	}
	if opname.Status != "Completed" {
		return nil, errors.New("hanya dokumen stock opname berstatus Completed yang dapat dijurnal")
	}

	var result *domain.JournalEntry
	err := s.DB.Transaction(func(tx *gorm.DB) error {
		je, err := s.AutoPostStockOpnameJournal(tx, &opname, nil, actor)
		if err != nil {
			return err
		}
		if je == nil {
			return errors.New("selisih nominal stock opname Rp 0, tidak ada jurnal penyesuaian yang perlu dibuat")
		}
		result = je
		return nil
	})
	if err != nil {
		return nil, err
	}

	s.DB.Preload("Items.Account").First(result, result.ID)
	return result, nil
}
