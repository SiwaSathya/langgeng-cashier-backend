package service_test

import (
	"backend-cashier/db"
	"backend-cashier/domain"
	"backend-cashier/service"
	"encoding/xml"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"
)

func setupFase3TestEnv(t *testing.T) (*service.AccountingService, domain.AccountingActor) {
	t.Helper()
	setupFeatureTestDB(t)
	database := db.Postgres.DB

	if err := database.AutoMigrate(
		&domain.FixedAsset{},
		&domain.AssetDepreciationLog{},
		&domain.TaxContact{},
		&domain.TaxRate{},
		&domain.ManualFiscalAdjustment{},
		&domain.TaxWithholdingRecord{},
	); err != nil {
		t.Fatalf("AutoMigrate Fase 3 gagal: %v", err)
	}

	accSvc := service.NewAccountingService(database)
	if _, err := accSvc.EnsureStandardAccounts(database); err != nil {
		t.Fatalf("EnsureStandardAccounts gagal: %v", err)
	}
	return accSvc, domain.AccountingActor{
		UserID: "test-akuntan-f3",
		Name:   "Akuntan Test F3",
		Role:   "akuntan",
	}
}

func TestFase3TaxContactsAndTaxRates(t *testing.T) {
	accSvc, actor := setupFase3TestEnv(t)
	database := db.Postgres.DB

	var contactID, rateID uint
	t.Cleanup(func() {
		if contactID > 0 {
			database.Unscoped().Delete(&domain.TaxContact{}, contactID)
		}
		if rateID > 0 {
			database.Unscoped().Delete(&domain.TaxRate{}, rateID)
		}
		database.Unscoped().Where("actor_id = ?", actor.UserID).Delete(&domain.AccountingAuditLog{})
	})

	// 1. Kontak Pajak NPWP/PKP CRUD
	contact, err := accSvc.CreateTaxContact(domain.TaxContactRequest{
		ContactType: "VENDOR",
		Name:        "PT Pemasok Elektronik PKP",
		NPWP:        "01.234.567.8-901.000",
		NIK:         "5171010101900001",
		IsPKP:       true,
		Address:     "Jl. Teuku Umar No. 88 Denpasar",
	}, actor)
	if err != nil {
		t.Fatalf("CreateTaxContact gagal: %v", err)
	}
	contactID = contact.ID
	if !contact.IsPKP || contact.ContactType != "VENDOR" {
		t.Fatalf("kontak pajak tidak sesuai: pkp=%v type=%s", contact.IsPKP, contact.ContactType)
	}

	// 2. Master Tarif Pajak default + custom
	rates, err := accSvc.GetTaxRates(false)
	if err != nil {
		t.Fatalf("GetTaxRates gagal: %v", err)
	}
	if len(rates) < 8 {
		t.Fatalf("diharapkan minimal 8 tarif pajak standar, got %d", len(rates))
	}

	customCode := fmt.Sprintf("PPH23_TEST_%d", time.Now().UnixNano()%100000)
	createdRate, err := accSvc.CreateTaxRate(domain.TaxRateRequest{
		Code:        customCode,
		Name:        "PPh 23 Sewa Harta Uji",
		TaxType:     "PPH23",
		RatePercent: 2.0,
		AccountCode: "6117",
		ObjectCode:  "24-100-01",
	}, actor)
	if err != nil {
		t.Fatalf("CreateTaxRate gagal: %v", err)
	}
	rateID = createdRate.ID
	if createdRate.AccountID == nil {
		t.Fatalf("AccountID tarif pajak seharusnya ter-resolve ke akun 6117")
	}
}

func TestFase3FiscalReconciliationAndCorporateTaxSchemes(t *testing.T) {
	accSvc, actor := setupFase3TestEnv(t)
	database := db.Postgres.DB

	findByNameOrCode := func(name, code string) domain.Account {
		t.Helper()
		var acc domain.Account
		if err := database.Where("LOWER(name) = ? AND is_header = false", strings.ToLower(name)).First(&acc).Error; err == nil && acc.ID > 0 {
			return acc
		}
		return mustFindAccountByCode(t, code)
	}
	kasAcc := findByNameOrCode("KAS", "1101")
	salesAcc := findByNameOrCode("PENJUALAN", "4101")
	giroAcc := findByNameOrCode("PENDAPATAN JASA GIRO", "4104") // FINAL_TAX
	gajiAcc := findByNameOrCode("BIAYA GAJI PEGAWAI", "6101")   // DEDUCTIBLE
	sumbanganAcc := findByNameOrCode("BIAYA SUMBANGAN", "6114") // NON_DEDUCTIBLE
	pph25Acc := findByNameOrCode("PPH PASAL 25", "6119")        // NON_DEDUCTIBLE + Kredit Pajak PPh 25

	testYear := 2032
	testLoc := fmt.Sprintf("TestLoc-FISC-%d", time.Now().UnixNano())
	assetCode := fmt.Sprintf("FA-F3-%d", time.Now().UnixNano()%1000000)

	var journalIDs []uint
	var assetID uint
	var manualAdjID uint

	t.Cleanup(func() {
		if manualAdjID > 0 {
			database.Unscoped().Delete(&domain.ManualFiscalAdjustment{}, manualAdjID)
		}
		if assetID > 0 {
			database.Unscoped().Where("fixed_asset_id = ?", assetID).Delete(&domain.AssetDepreciationLog{})
			database.Unscoped().Delete(&domain.FixedAsset{}, assetID)
		}
		var jes []domain.JournalEntry
		database.Unscoped().Where("location = ?", testLoc).Find(&jes)
		for _, je := range jes {
			journalIDs = append(journalIDs, je.ID)
		}
		for _, jid := range journalIDs {
			database.Unscoped().Where("journal_entry_id = ?", jid).Delete(&domain.JournalItem{})
			database.Unscoped().Delete(&domain.JournalEntry{}, jid)
		}
		database.Unscoped().Where("actor_id = ?", actor.UserID).Delete(&domain.AccountingAuditLog{})
	})

	// 1. Posting Jurnal Komersial Tahun 2032:
	//    - Pendapatan Penjualan (4101): Rp 100.000.000
	//    - Pendapatan Jasa Giro (4104 FINAL_TAX): Rp 2.000.000 -> Koreksi Negatif Rp 2.000.000
	//    - Biaya Gaji (6101 DEDUCTIBLE): Rp 30.000.000
	//    - Biaya Sumbangan (6114 NON_DEDUCTIBLE): Rp 5.000.000 -> Koreksi Positif Rp 5.000.000
	//    - Angsuran PPh 25 (6119 NON_DEDUCTIBLE): Rp 1.000.000 -> Koreksi Positif Rp 1.000.000 + Kredit PPh 25 Rp 1.000.000
	//    Total Pendapatan Komersial = 102.000.000, Total Beban = 36.000.000
	//    Laba Komersial (sebelum dep) = 66.000.000
	je1, err := accSvc.CreateJournalEntry(domain.CreateJournalRequest{
		Date:        "2032-05-10",
		Description: "Uji Pendapatan & Beban Fiskal 2032",
		Location:    testLoc,
		Status:      "POSTED",
		Items: []domain.CreateJournalItemRequest{
			{AccountID: kasAcc.ID, Debet: 102000000, Kredit: 0},
			{AccountID: salesAcc.ID, Debet: 0, Kredit: 100000000},
			{AccountID: giroAcc.ID, Debet: 0, Kredit: 2000000},
		},
	})
	if err != nil {
		t.Fatalf("CreateJournalEntry pendapatan gagal: %v", err)
	}
	journalIDs = append(journalIDs, je1.ID)

	je2, err := accSvc.CreateJournalEntry(domain.CreateJournalRequest{
		Date:        "2032-05-15",
		Description: "Uji Beban Operasional & Non-Deductible 2032",
		Location:    testLoc,
		Status:      "POSTED",
		Items: []domain.CreateJournalItemRequest{
			{AccountID: gajiAcc.ID, Debet: 30000000, Kredit: 0},
			{AccountID: sumbanganAcc.ID, Debet: 5000000, Kredit: 0},
			{AccountID: pph25Acc.ID, Debet: 1000000, Kredit: 0},
			{AccountID: kasAcc.ID, Debet: 0, Kredit: 36000000},
		},
	})
	if err != nil {
		t.Fatalf("CreateJournalEntry beban gagal: %v", err)
	}
	journalIDs = append(journalIDs, je2.ID)

	// 2. Aset Tetap Dual Penyusutan: Komersial 200rb vs Fiskal 250rb -> Selisih -50rb (Koreksi Negatif 50rb)
	asset, err := accSvc.CreateFixedAsset(domain.CreateFixedAssetRequest{
		AssetCode:                  assetCode,
		Name:                       "Server POS Fiskal",
		Category:                   "Inventaris",
		Location:                   testLoc,
		AcquisitionDate:            "2032-01-01",
		AcquisitionCost:            12000000,
		ResidualValue:              0,
		CommercialMethod:           "STRAIGHT_LINE",
		CommercialUsefulLifeMonths: 60,
		FiscalGroup:                "KELOMPOK_1",
		FiscalMethod:               "STRAIGHT_LINE",
	}, actor)
	if err != nil {
		t.Fatalf("CreateFixedAsset gagal: %v", err)
	}
	assetID = asset.ID

	depRes, err := accSvc.RunMonthlyDepreciation("2032-05", actor)
	if err != nil {
		t.Fatalf("RunMonthlyDepreciation gagal: %v", err)
	}
	if depRes.JournalEntryID != nil {
		journalIDs = append(journalIDs, *depRes.JournalEntryID)
	}

	// 3. Koreksi Fiskal Manual: POSITIF Rp 1.500.000 (Entertainment tanpa daftar nominatif)
	adj, err := accSvc.CreateManualFiscalAdjustment(domain.ManualFiscalAdjustmentRequest{
		FiscalYear:     testYear,
		Description:    "Biaya Entertainment tanpa Daftar Nominatif",
		AdjustmentType: "POSITIVE",
		Category:       "PERMANENT",
		Amount:         1500000,
		Location:       testLoc,
	}, actor)
	if err != nil {
		t.Fatalf("CreateManualFiscalAdjustment gagal: %v", err)
	}
	manualAdjID = adj.ID

	// 4. Evaluasi Kertas Kerja Rekonsiliasi Fiskal — Skema PASAL_31E
	// Catatan: jurnal penyusutan dibuat di location="Toko Utama" sehingga saat filter testLoc:
	//   Laba Komersial (testLoc) = 66.000.000
	//   Koreksi Positif = 5.000.000 (sumbangan) + 1.000.000 (pph25) + 1.500.000 (manual) = 7.500.000
	//   Koreksi Negatif = 2.000.000 (jasa giro final) + 50.000 (selisih susut fiskal) = 2.050.000
	//   Laba Fiskal (PKP) = 66.000.000 + 7.500.000 - 2.050.000 = 71.450.000
	//   Pasal 31E (omzet <= 4,8M): 11% * 71.450.000 = 7.859.500
	//   Kredit PPh 25 = 1.000.000 -> PPh 29 Kurang Bayar = 6.859.500
	rec31E, err := accSvc.GetFiscalReconciliation(testYear, "2032-01-01", "2032-12-31", testLoc, "PASAL_31E")
	if err != nil {
		t.Fatalf("GetFiscalReconciliation PASAL_31E gagal: %v", err)
	}
	if rec31E.CommercialProfit != 66000000 {
		t.Fatalf("CommercialProfit expected 66000000, got %.0f", rec31E.CommercialProfit)
	}
	if rec31E.TotalPositiveCorrection != 7500000 {
		t.Fatalf("TotalPositiveCorrection expected 7500000, got %.0f", rec31E.TotalPositiveCorrection)
	}
	if rec31E.TotalNegativeCorrection != 2050000 {
		t.Fatalf("TotalNegativeCorrection expected 2050000, got %.0f", rec31E.TotalNegativeCorrection)
	}
	if rec31E.FiscalProfit != 71450000 {
		t.Fatalf("FiscalProfit expected 71450000, got %.0f", rec31E.FiscalProfit)
	}
	if rec31E.TaxEstimation.EstimatedIncomeTax != 7859500 || rec31E.TaxEstimation.NetTaxPayableOrRefund != 6859500 {
		t.Fatalf("estimasi PPh Pasal 31E salah: est=%.0f net=%.0f (expected 7859500 / 6859500)",
			rec31E.TaxEstimation.EstimatedIncomeTax, rec31E.TaxEstimation.NetTaxPayableOrRefund)
	}

	// 5. Uji Skema GENERAL_22: 22% * 71.450.000 = 15.719.000 - 1.000.000 = 14.719.000
	rec22, err := accSvc.GetFiscalReconciliation(testYear, "2032-01-01", "2032-12-31", testLoc, "GENERAL_22")
	if err != nil {
		t.Fatalf("GetFiscalReconciliation GENERAL_22 gagal: %v", err)
	}
	if rec22.TaxEstimation.EstimatedIncomeTax != 15719000 || rec22.TaxEstimation.NetTaxPayableOrRefund != 14719000 {
		t.Fatalf("estimasi PPh GENERAL_22 salah: est=%.0f net=%.0f", rec22.TaxEstimation.EstimatedIncomeTax, rec22.TaxEstimation.NetTaxPayableOrRefund)
	}

	// 6. Uji Skema UMKM_05: 0,5% * 102.000.000 = 510.000
	recUMKM, err := accSvc.GetFiscalReconciliation(testYear, "2032-01-01", "2032-12-31", testLoc, "UMKM_05")
	if err != nil {
		t.Fatalf("GetFiscalReconciliation UMKM_05 gagal: %v", err)
	}
	if recUMKM.TaxEstimation.EstimatedIncomeTax != 510000 {
		t.Fatalf("estimasi PPh UMKM_05 expected 510000, got %.0f", recUMKM.TaxEstimation.EstimatedIncomeTax)
	}
}

func TestFase3MonthlyTaxRecapAndCoretaxExportCSVXML(t *testing.T) {
	accSvc, actor := setupFase3TestEnv(t)
	database := db.Postgres.DB

	testLoc := fmt.Sprintf("TestLoc-TAX-%d", time.Now().UnixNano())
	pCode := "2032-07"
	var recIDs []uint

	t.Cleanup(func() {
		for _, id := range recIDs {
			database.Unscoped().Delete(&domain.TaxWithholdingRecord{}, id)
		}
		database.Unscoped().Where("actor_id = ?", actor.UserID).Delete(&domain.AccountingAuditLog{})
	})

	// 1. PPN Keluaran: DPP 10jt, 11% -> Rp 1.100.000
	r1, err := accSvc.CreateTaxRecord(domain.TaxWithholdingRecordRequest{
		PeriodCode:       pCode,
		TxDate:           "2032-07-05",
		TaxType:          "PPN_KELUARAN",
		DocumentNumber:   "010.000-32.00000001",
		TaxObjectCode:    "010",
		CounterpartyName: "PT Pembeli Utama",
		CounterpartyNPWP: "01.111.222.3-444.000",
		DPP:              10000000,
		TaxRatePercent:   11,
		Location:         testLoc,
	}, actor)
	if err != nil {
		t.Fatalf("CreateTaxRecord PPN_KELUARAN gagal: %v", err)
	}
	recIDs = append(recIDs, r1.ID)

	// 2. PPN Masukan: DPP 4jt, 11% -> Rp 440.000
	r2, err := accSvc.CreateTaxRecord(domain.TaxWithholdingRecordRequest{
		PeriodCode:       pCode,
		TxDate:           "2032-07-08",
		TaxType:          "PPN_MASUKAN",
		DocumentNumber:   "010.000-32.00000002",
		TaxObjectCode:    "010",
		CounterpartyName: "PT Supplier AC",
		CounterpartyNPWP: "02.222.333.4-555.000",
		DPP:              4000000,
		TaxRatePercent:   11,
		Location:         testLoc,
	}, actor)
	if err != nil {
		t.Fatalf("CreateTaxRecord PPN_MASUKAN gagal: %v", err)
	}
	recIDs = append(recIDs, r2.ID)

	// 3. Bukti Potong PPh 23: DPP 5jt, 2% -> Rp 100.000
	r3, err := accSvc.CreateTaxRecord(domain.TaxWithholdingRecordRequest{
		PeriodCode:       pCode,
		TxDate:           "2032-07-12",
		TaxType:          "PPH23",
		DocumentNumber:   "BUPOT-23-001",
		TaxObjectCode:    "24-104-01",
		CounterpartyName: "CV Jasa Servis",
		CounterpartyNPWP: "03.333.444.5-666.000",
		DPP:              5000000,
		TaxRatePercent:   2,
		Location:         testLoc,
	}, actor)
	if err != nil {
		t.Fatalf("CreateTaxRecord PPH23 gagal: %v", err)
	}
	recIDs = append(recIDs, r3.ID)

	// Verifikasi Rekap Pajak Bulanan
	recap, err := accSvc.GetMonthlyTaxRecap(pCode, testLoc)
	if err != nil {
		t.Fatalf("GetMonthlyTaxRecap gagal: %v", err)
	}
	if recap.PPNNetPayable != 660000 || recap.PPNStatus != "KURANG_BAYAR" {
		t.Fatalf("PPN Net diharapkan 660000 KURANG_BAYAR, got %.0f %s", recap.PPNNetPayable, recap.PPNStatus)
	}
	if recap.TotalPPhBulanan < 100000 {
		t.Fatalf("TotalPPhBulanan diharapkan >= 100000, got %.0f", recap.TotalPPhBulanan)
	}

	// Verifikasi Export Coretax CSV
	csvBytes, csvName, err := accSvc.ExportCoretaxCSV(pCode, "ALL", testLoc)
	if err != nil {
		t.Fatalf("ExportCoretaxCSV gagal: %v", err)
	}
	if !strings.HasSuffix(csvName, ".csv") || !strings.Contains(string(csvBytes), "010.000-32.00000001") || !strings.Contains(string(csvBytes), "BUPOT-23-001") {
		t.Fatalf("output CSV Coretax tidak lengkap: file=%s", csvName)
	}

	// Verifikasi Export Coretax XML valid & well-formed
	xmlBytes, xmlName, err := accSvc.ExportCoretaxXML(pCode, "BUPOT_PPH", testLoc)
	if err != nil {
		t.Fatalf("ExportCoretaxXML gagal: %v", err)
	}
	if !strings.HasSuffix(xmlName, ".xml") {
		t.Fatalf("nama file XML tidak valid: %s", xmlName)
	}
	var parsed struct {
		TotalRecords int `xml:"TotalRecords"`
	}
	if err := xml.Unmarshal(xmlBytes, &parsed); err != nil {
		t.Fatalf("XML Coretax tidak valid: %v", err)
	}
	if parsed.TotalRecords != 1 {
		t.Fatalf("diharapkan 1 dokumen BUPOT_PPH di XML, got %d", parsed.TotalRecords)
	}
}

func TestFase3MonthlyAndAnnualClosing(t *testing.T) {
	accSvc, actor := setupFase3TestEnv(t)
	database := db.Postgres.DB

	kasAcc := mustFindAccountByCode(t, "1101")
	salesAcc := mustFindAccountByCode(t, "4101")
	gajiAcc := mustFindAccountByCode(t, "6101")

	year := 2033
	var journalIDs []uint

	t.Cleanup(func() {
		database.Unscoped().Where("fiscal_year = ?", year).Delete(&domain.AccountingPeriod{})
		var closeJEs []domain.JournalEntry
		database.Unscoped().Where("entry_number = ?", fmt.Sprintf("JV-CLOSE-%d", year)).Find(&closeJEs)
		for _, je := range closeJEs {
			journalIDs = append(journalIDs, je.ID)
		}
		for _, jid := range journalIDs {
			database.Unscoped().Where("journal_entry_id = ?", jid).Delete(&domain.JournalItem{})
			database.Unscoped().Delete(&domain.JournalEntry{}, jid)
		}
		database.Unscoped().Where("actor_id = ?", actor.UserID).Delete(&domain.AccountingAuditLog{})
	})

	// Bersihkan sisa periode/jurnal tahun 2033 sebelum mulai
	database.Unscoped().Where("fiscal_year = ?", year).Delete(&domain.AccountingPeriod{})
	database.Unscoped().Where("entry_number = ?", fmt.Sprintf("JV-CLOSE-%d", year)).Delete(&domain.JournalEntry{})

	// 1. Tutup Buku Bulanan 2033-01 (tanpa penyusutan aset eksisting lain agar terisolasi)
	runDepFalse := false
	mRes, err := accSvc.RunMonthlyClosing(domain.MonthlyClosingRequest{
		PeriodCode:      "2033-01",
		RunDepreciation: &runDepFalse,
		Notes:           "Uji tutup buku bulanan Jan 2033",
	}, actor)
	if err != nil {
		t.Fatalf("RunMonthlyClosing gagal: %v", err)
	}
	if !mRes.Locked || mRes.Period.Status != "LOCKED" {
		t.Fatalf("periode 2033-01 seharusnya LOCKED, got %s", mRes.Period.Status)
	}

	// 2. Buat transaksi di 2033-02 (periode masih OPEN): Penjualan 50jt, Gaji 20jt -> Laba Bersih = 30jt
	jeRev, err := accSvc.CreateJournalEntry(domain.CreateJournalRequest{
		Date:        "2033-02-10",
		Description: "Penjualan Feb 2033",
		Status:      "POSTED",
		Items: []domain.CreateJournalItemRequest{
			{AccountID: kasAcc.ID, Debet: 50000000, Kredit: 0},
			{AccountID: salesAcc.ID, Debet: 0, Kredit: 50000000},
		},
	})
	if err != nil {
		t.Fatalf("CreateJournalEntry penjualan 2033 gagal: %v", err)
	}
	journalIDs = append(journalIDs, jeRev.ID)

	jeExp, err := accSvc.CreateJournalEntry(domain.CreateJournalRequest{
		Date:        "2033-02-20",
		Description: "Gaji Feb 2033",
		Status:      "POSTED",
		Items: []domain.CreateJournalItemRequest{
			{AccountID: gajiAcc.ID, Debet: 20000000, Kredit: 0},
			{AccountID: kasAcc.ID, Debet: 0, Kredit: 20000000},
		},
	})
	if err != nil {
		t.Fatalf("CreateJournalEntry gaji 2033 gagal: %v", err)
	}
	journalIDs = append(journalIDs, jeExp.ID)

	// 3. Jalankan Tutup Buku Tahunan 2033 -> Jurnal JV-CLOSE-2033 mentransfer Laba Bersih 30jt ke 3103
	aRes, err := accSvc.RunAnnualClosing(domain.AnnualClosingRequest{
		FiscalYear: year,
		Notes:      "Uji tutup buku tahunan 2033",
	}, actor)
	if err != nil {
		t.Fatalf("RunAnnualClosing gagal: %v", err)
	}
	journalIDs = append(journalIDs, aRes.ClosingJournalID)

	if aRes.ClosingJournalNumber != "JV-CLOSE-2033" || aRes.RetainedEarningsCode != "3103" {
		t.Fatalf("jurnal penutup tidak sesuai: num=%s re=%s", aRes.ClosingJournalNumber, aRes.RetainedEarningsCode)
	}
	if aRes.NetIncomeTransferred != 30000000 {
		t.Fatalf("NetIncomeTransferred expected 30000000, got %.0f", aRes.NetIncomeTransferred)
	}

	// Validasi Jurnal Penutup seimbang (Debet == Kredit)
	var totD, totK float64
	for _, it := range aRes.Journal.Items {
		totD += it.Debet
		totK += it.Kredit
	}
	if math.Abs(totD-totK) > 0.01 || totD != 50000000 {
		t.Fatalf("jurnal penutup harus seimbang 50jt (D:Penjualan 50jt = K:Gaji 20jt + K:Laba Ditahan 30jt), got D=%.0f K=%.0f", totD, totK)
	}

	// 4. Uji idempotensi: Tutup buku ulang tahun 2033 WAJIB ditolak
	if _, err := accSvc.RunAnnualClosing(domain.AnnualClosingRequest{FiscalYear: year}, actor); err == nil {
		t.Fatalf("RunAnnualClosing kedua kali pada tahun yang sama seharusnya ditolak")
	}

	// 5. Pastikan seluruh 12 periode 2033 berstatus LOCKED
	var lockedCount int64
	database.Model(&domain.AccountingPeriod{}).Where("fiscal_year = ? AND status = ?", year, "LOCKED").Count(&lockedCount)
	if lockedCount != 12 {
		t.Fatalf("seluruh 12 periode tahun 2033 seharusnya LOCKED, got %d", lockedCount)
	}
}
