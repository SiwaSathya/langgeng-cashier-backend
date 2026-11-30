package service_test

import (
	"backend-cashier/db"
	"backend-cashier/domain"
	"backend-cashier/service"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"
)

func setupFase2TestEnv(t *testing.T) (*service.AccountingService, domain.AccountingActor) {
	t.Helper()
	setupFeatureTestDB(t)
	database := db.Postgres.DB

	if err := database.AutoMigrate(
		&domain.CashBankTransaction{},
		&domain.BankReconciliation{},
		&domain.BankStatementLine{},
		&domain.UtangDagang{},
		&domain.FixedAsset{},
		&domain.AssetDepreciationLog{},
		&domain.StockOpname{},
		&domain.StockOpnameItem{},
	); err != nil {
		t.Fatalf("AutoMigrate Fase 2 gagal: %v", err)
	}
	database.Exec("ALTER TABLE piutang_dagangs ADD COLUMN IF NOT EXISTS due_date timestamptz")
	database.Exec("ALTER TABLE piutang_dagangs ADD COLUMN IF NOT EXISTS location varchar(100) DEFAULT ''")

	accSvc := service.NewAccountingService(database)
	if _, err := accSvc.EnsureStandardAccounts(database); err != nil {
		t.Fatalf("EnsureStandardAccounts gagal: %v", err)
	}
	return accSvc, domain.AccountingActor{
		UserID: "test-akuntan-f2",
		Name:   "Akuntan Test F2",
		Role:   "akuntan",
	}
}

func mustFindAccountByCode(t *testing.T, code string) domain.Account {
	t.Helper()
	var acc domain.Account
	if err := db.Postgres.DB.Where("code = ? AND is_header = false", code).First(&acc).Error; err != nil {
		t.Fatalf("akun %s tidak ditemukan: %v", code, err)
	}
	return acc
}

func TestFase2CashBankAndBankReconciliation(t *testing.T) {
	accSvc, actor := setupFase2TestEnv(t)
	database := db.Postgres.DB

	kasAcc := mustFindAccountByCode(t, "1101")
	bcaAcc := mustFindAccountByCode(t, "1112")
	revOtherAcc := mustFindAccountByCode(t, "4103")
	expListrikAcc := mustFindAccountByCode(t, "6102")

	testLoc := fmt.Sprintf("TestLoc-CB-%d", time.Now().UnixNano())
	var createdCBIDs []uint
	var createdReconIDs []uint
	var createdJournalIDs []uint

	t.Cleanup(func() {
		for _, rid := range createdReconIDs {
			database.Unscoped().Where("bank_reconciliation_id = ?", rid).Delete(&domain.BankStatementLine{})
			database.Unscoped().Delete(&domain.BankReconciliation{}, rid)
		}
		for _, id := range createdCBIDs {
			database.Unscoped().Delete(&domain.CashBankTransaction{}, id)
		}
		var jes []domain.JournalEntry
		database.Unscoped().Where("location = ?", testLoc).Find(&jes)
		for _, je := range jes {
			createdJournalIDs = append(createdJournalIDs, je.ID)
		}
		for _, jid := range createdJournalIDs {
			database.Unscoped().Where("journal_entry_id = ?", jid).Delete(&domain.JournalItem{})
			database.Unscoped().Delete(&domain.JournalEntry{}, jid)
		}
		database.Unscoped().Where("actor_id = ?", actor.UserID).Delete(&domain.AccountingAuditLog{})
	})

	// 1. RECEIPT ke BCA: Rp 1.500.000
	rcpt, err := accSvc.CreateCashBankTransaction(domain.CreateCashBankRequest{
		Date:             "2030-03-05",
		TxType:           "RECEIPT",
		CashAccountID:    bcaAcc.ID,
		CounterAccountID: revOtherAcc.ID,
		Amount:           1500000,
		Description:      "Setoran Pendapatan Lain ke BCA",
		Reference:        "REF-CBR-01",
		Location:         testLoc,
	}, actor)
	if err != nil {
		t.Fatalf("CreateCashBankTransaction RECEIPT gagal: %v", err)
	}
	createdCBIDs = append(createdCBIDs, rcpt.ID)
	if rcpt.JournalEntryID == nil || rcpt.Status != "POSTED" {
		t.Fatalf("RECEIPT seharusnya POSTED dengan JournalEntryID, got status=%s jid=%v", rcpt.Status, rcpt.JournalEntryID)
	}

	// 2. PAYMENT dari BCA: Rp 400.000
	pay, err := accSvc.CreateCashBankTransaction(domain.CreateCashBankRequest{
		Date:             "2030-03-06",
		TxType:           "PAYMENT",
		CashAccountID:    bcaAcc.ID,
		CounterAccountID: expListrikAcc.ID,
		Amount:           400000,
		Description:      "Bayar Listrik via BCA",
		Reference:        "REF-CBP-01",
		Location:         testLoc,
	}, actor)
	if err != nil {
		t.Fatalf("CreateCashBankTransaction PAYMENT gagal: %v", err)
	}
	createdCBIDs = append(createdCBIDs, pay.ID)

	// 3. TRANSFER dari BCA ke KAS: Rp 300.000
	trf, err := accSvc.CreateCashBankTransaction(domain.CreateCashBankRequest{
		Date:             "2030-03-07",
		TxType:           "TRANSFER",
		CashAccountID:    bcaAcc.ID,
		CounterAccountID: kasAcc.ID,
		Amount:           300000,
		Description:      "Tarik Tunai BCA ke Kas Toko",
		Reference:        "REF-CBT-01",
		Location:         testLoc,
	}, actor)
	if err != nil {
		t.Fatalf("CreateCashBankTransaction TRANSFER gagal: %v", err)
	}
	createdCBIDs = append(createdCBIDs, trf.ID)

	// 4. Void TRANSFER -> harus ubah status VOIDED dan buat jurnal pembalik REV-...
	voided, err := accSvc.VoidCashBankTransaction(trf.ID, "Batal tarik tunai", actor)
	if err != nil {
		t.Fatalf("VoidCashBankTransaction gagal: %v", err)
	}
	if voided.Status != "VOIDED" {
		t.Fatalf("expected status VOIDED, got %s", voided.Status)
	}
	var revJE domain.JournalEntry
	if err := database.Where("reversed_from_id = ?", *trf.JournalEntryID).First(&revJE).Error; err != nil {
		t.Fatalf("jurnal pembalik untuk TRANSFER yang di-void tidak ditemukan: %v", err)
	}
	createdJournalIDs = append(createdJournalIDs, revJE.ID)

	// 5. Rekonsiliasi Bank untuk akun BCA per 2030-03-31
	// Hitung saldo buku BCA eksisting sampai 2030-03-31 agar balance persis saat finalisasi
	type glSum struct {
		Debet  float64
		Kredit float64
	}
	var bcaBook glSum
	database.Table("journal_items").
		Select("COALESCE(SUM(journal_items.debet),0) as debet, COALESCE(SUM(journal_items.kredit),0) as kredit").
		Joins("JOIN journal_entries ON journal_entries.id = journal_items.journal_entry_id").
		Where("journal_items.deleted_at IS NULL AND journal_items.account_id = ? AND journal_entries.deleted_at IS NULL AND journal_entries.status IN ('POSTED', 'VOIDED') AND journal_entries.date <= ?", bcaAcc.ID, "2030-03-31 23:59:59").
		Scan(&bcaBook)
	expectedEnding := math.Round((bcaAcc.InitialBalance+(bcaBook.Debet-bcaBook.Kredit))*100) / 100

	reconDetail, err := accSvc.CreateBankReconciliation(domain.CreateBankReconciliationRequest{
		AccountID:              bcaAcc.ID,
		StatementDate:          "2030-03-31",
		StatementEndingBalance: expectedEnding,
		Notes:                  "Uji Rekonsiliasi BCA Maret 2030",
	}, actor)
	if err != nil {
		t.Fatalf("CreateBankReconciliation gagal: %v", err)
	}
	createdReconIDs = append(createdReconIDs, reconDetail.Reconciliation.ID)

	// Tambahkan 2 mutasi rekening koran yang persis cocok dengan RECEIPT (+1.500.000) & PAYMENT (-400.000)
	if _, err := accSvc.AddBankStatementLine(reconDetail.Reconciliation.ID, domain.AddBankStatementLineRequest{
		TxDate:      "2030-03-05",
		Description: "CR SETORAN PENDAPATAN",
		Reference:   "REF-CBR-01",
		Amount:      1500000,
	}); err != nil {
		t.Fatalf("AddBankStatementLine 1 gagal: %v", err)
	}
	if _, err := accSvc.AddBankStatementLine(reconDetail.Reconciliation.ID, domain.AddBankStatementLineRequest{
		TxDate:      "2030-03-06",
		Description: "DB BAYAR LISTRIK",
		Reference:   "REF-CBP-01",
		Amount:      -400000,
	}); err != nil {
		t.Fatalf("AddBankStatementLine 2 gagal: %v", err)
	}

	autoDetail, matched, err := accSvc.AutoMatchBankReconciliation(reconDetail.Reconciliation.ID)
	if err != nil {
		t.Fatalf("AutoMatchBankReconciliation gagal: %v", err)
	}
	if matched < 2 {
		t.Fatalf("diharapkan minimal 2 baris auto-matched, got %d", matched)
	}
	if !autoDetail.IsBalanced {
		t.Fatalf("rekonsiliasi seharusnya IsBalanced=true, diff=%.2f", autoDetail.Reconciliation.Difference)
	}

	finalDetail, err := accSvc.FinalizeBankReconciliation(reconDetail.Reconciliation.ID, actor)
	if err != nil {
		t.Fatalf("FinalizeBankReconciliation gagal: %v", err)
	}
	if finalDetail.Reconciliation.Status != "RECONCILED" {
		t.Fatalf("expected status RECONCILED, got %s", finalDetail.Reconciliation.Status)
	}
}

func TestFase2ARPartialPaymentAndARAging(t *testing.T) {
	accSvc, actor := setupFase2TestEnv(t)
	database := db.Postgres.DB
	kasAcc := mustFindAccountByCode(t, "1101")

	testLoc := fmt.Sprintf("TestLoc-AR-%d", time.Now().UnixNano())
	var piutangIDs []uint
	var journalIDs []uint

	t.Cleanup(func() {
		for _, id := range piutangIDs {
			database.Unscoped().Delete(&domain.PiutangDagang{}, id)
		}
		for _, jid := range journalIDs {
			database.Unscoped().Where("journal_entry_id = ?", jid).Delete(&domain.JournalItem{})
			database.Unscoped().Delete(&domain.JournalEntry{}, jid)
		}
		database.Unscoped().Where("actor_id = ?", actor.UserID).Delete(&domain.AccountingAuditLog{})
	})

	// Buat 4 faktur piutang di 4 bucket umur berbeda (as of 2030-06-30):
	// 1. 15 hari (0-30): Rp 1.000.000
	// 2. 45 hari (31-60): Rp 2.000.000
	// 3. 75 hari (61-90): Rp 3.000.000
	// 4. 110 hari (>90): Rp 4.000.000
	cases := []struct {
		inv  string
		tgl  string
		amt  float64
		cust string
	}{
		{"INV-AR-01", "2030-06-15", 1000000, "Toko Maju"},
		{"INV-AR-02", "2030-05-16", 2000000, "Toko Maju"},
		{"INV-AR-03", "2030-04-16", 3000000, "CV Berkah"},
		{"INV-AR-04", "2030-03-12", 4000000, "CV Berkah"},
	}

	for _, c := range cases {
		p, err := accSvc.CreatePiutang(domain.PiutangDagangRequest{
			CustomerName: c.cust,
			SalesInvoice: c.inv,
			Tanggal:      c.tgl,
			Debet:        c.amt,
			Location:     testLoc,
		})
		if err != nil {
			t.Fatalf("CreatePiutang %s gagal: %v", c.inv, err)
		}
		piutangIDs = append(piutangIDs, p.ID)
	}

	// Cek AR Aging sebelum pembayaran parsial
	aging, err := accSvc.GetARAgingReport("2030-06-30", testLoc)
	if err != nil {
		t.Fatalf("GetARAgingReport gagal: %v", err)
	}
	if aging.Bucket0To30 != 1000000 || aging.Bucket31To60 != 2000000 || aging.Bucket61To90 != 3000000 || aging.BucketOver90 != 4000000 {
		t.Fatalf("bucket AR Aging tidak sesuai: 0-30=%.0f 31-60=%.0f 61-90=%.0f >90=%.0f",
			aging.Bucket0To30, aging.Bucket31To60, aging.Bucket61To90, aging.BucketOver90)
	}
	if aging.TotalOutstanding != 10000000 {
		t.Fatalf("TotalOutstanding diharapkan 10000000, got %.0f", aging.TotalOutstanding)
	}

	// Bayar parsial Rp 400.000 pada INV-AR-01 (sisa harus Rp 600.000, status tetap Belum Lunas)
	updatedAR, je, err := accSvc.RecordARPayment(piutangIDs[0], domain.RecordSubLedgerPaymentRequest{
		Date:          "2030-06-20",
		Amount:        400000,
		CashAccountID: kasAcc.ID,
		Notes:         "Cicilan 1",
		Location:      testLoc,
	}, actor)
	if err != nil {
		t.Fatalf("RecordARPayment parsial gagal: %v", err)
	}
	journalIDs = append(journalIDs, je.ID)
	if updatedAR.SaldoAkhir != 600000 || updatedAR.Status != "Belum Lunas" {
		t.Fatalf("sisa piutang setelah cicilan tidak sesuai: saldo=%.0f status=%s", updatedAR.SaldoAkhir, updatedAR.Status)
	}
	if !strings.HasPrefix(je.EntryNumber, "JV-ARPAY-") || len(je.Items) != 2 {
		t.Fatalf("jurnal pembayaran piutang tidak valid: %s items=%d", je.EntryNumber, len(je.Items))
	}

	// Lunasi sisa Rp 600.000 -> status harus Lunas & tidak muncul lagi di AR Aging
	paidAR, je2, err := accSvc.RecordARPayment(piutangIDs[0], domain.RecordSubLedgerPaymentRequest{
		Date:          "2030-06-25",
		Amount:        600000,
		CashAccountID: kasAcc.ID,
		Notes:         "Pelunasan",
		Location:      testLoc,
	}, actor)
	if err != nil {
		t.Fatalf("RecordARPayment pelunasan gagal: %v", err)
	}
	journalIDs = append(journalIDs, je2.ID)
	if paidAR.SaldoAkhir != 0 || paidAR.Status != "Lunas" {
		t.Fatalf("status pelunasan AR diharapkan Lunas saldo 0, got saldo=%.0f status=%s", paidAR.SaldoAkhir, paidAR.Status)
	}

	agingAfter, _ := accSvc.GetARAgingReport("2030-06-30", testLoc)
	if agingAfter.Bucket0To30 != 0 || agingAfter.TotalOutstanding != 9000000 {
		t.Fatalf("AR Aging setelah pelunasan diharapkan 9000000 (0-30=0), got total=%.0f 0-30=%.0f",
			agingAfter.TotalOutstanding, agingAfter.Bucket0To30)
	}
}

func TestFase2APUtangPartialPaymentAndAPAging(t *testing.T) {
	accSvc, actor := setupFase2TestEnv(t)
	database := db.Postgres.DB
	bcaAcc := mustFindAccountByCode(t, "1112")

	testLoc := fmt.Sprintf("TestLoc-AP-%d", time.Now().UnixNano())
	var utangIDs []uint
	var journalIDs []uint

	t.Cleanup(func() {
		for _, id := range utangIDs {
			database.Unscoped().Delete(&domain.UtangDagang{}, id)
		}
		for _, jid := range journalIDs {
			database.Unscoped().Where("journal_entry_id = ?", jid).Delete(&domain.JournalItem{})
			database.Unscoped().Delete(&domain.JournalEntry{}, jid)
		}
		database.Unscoped().Where("actor_id = ?", actor.UserID).Delete(&domain.AccountingAuditLog{})
	})

	u1, err := accSvc.CreateUtang(domain.UtangDagangRequest{
		SupplierName: "PT Elektronik Nusantara",
		PurchaseNota: "PO-TEST-01",
		Tanggal:      "2030-06-20",
		Kredit:       5000000,
		Location:     testLoc,
	}, actor)
	if err != nil {
		t.Fatalf("CreateUtang 1 gagal: %v", err)
	}
	utangIDs = append(utangIDs, u1.ID)
	if !u1.IsManual {
		t.Fatalf("Utang yang dibuat manual seharusnya IsManual=true")
	}

	u2, err := accSvc.CreateUtang(domain.UtangDagangRequest{
		SupplierName: "PT Distribusi Jaya",
		PurchaseNota: "PO-TEST-02",
		Tanggal:      "2030-04-01",
		Kredit:       3000000,
		Location:     testLoc,
	}, actor)
	if err != nil {
		t.Fatalf("CreateUtang 2 gagal: %v", err)
	}
	utangIDs = append(utangIDs, u2.ID)

	// Bayar parsial Rp 2.000.000 via BCA -> Jurnal: Debet 2101 UTANG DAGANG vs Kredit 1112 BCA
	updatedAP, je, err := accSvc.RecordAPPayment(u1.ID, domain.RecordSubLedgerPaymentRequest{
		Date:          "2030-06-25",
		Amount:        2000000,
		CashAccountID: bcaAcc.ID,
		Notes:         "Transfer termin 1",
		Location:      testLoc,
	}, actor)
	if err != nil {
		t.Fatalf("RecordAPPayment gagal: %v", err)
	}
	journalIDs = append(journalIDs, je.ID)
	if updatedAP.SaldoAkhir != 3000000 || updatedAP.Status != "Belum Lunas" {
		t.Fatalf("sisa utang diharapkan 3000000 Belum Lunas, got saldo=%.0f status=%s", updatedAP.SaldoAkhir, updatedAP.Status)
	}
	if !strings.HasPrefix(je.EntryNumber, "JV-APPAY-") {
		t.Fatalf("expected JV-APPAY- prefix, got %s", je.EntryNumber)
	}

	apAging, err := accSvc.GetAPAgingReport("2030-06-30", testLoc)
	if err != nil {
		t.Fatalf("GetAPAgingReport gagal: %v", err)
	}
	if apAging.Bucket0To30 != 3000000 || apAging.Bucket61To90 != 3000000 || apAging.TotalOutstanding != 6000000 {
		t.Fatalf("AP Aging tidak sesuai: 0-30=%.0f 61-90=%.0f total=%.0f",
			apAging.Bucket0To30, apAging.Bucket61To90, apAging.TotalOutstanding)
	}
}

func TestFase2FixedAssetsDualDepreciationAndDisposal(t *testing.T) {
	accSvc, actor := setupFase2TestEnv(t)
	database := db.Postgres.DB
	kasAcc := mustFindAccountByCode(t, "1101")

	testLoc := fmt.Sprintf("TestLoc-FA-%d", time.Now().UnixNano())
	assetCode := fmt.Sprintf("FA-TEST-%d", time.Now().UnixNano()%1000000)
	var assetID uint
	var journalIDs []uint

	t.Cleanup(func() {
		if assetID > 0 {
			database.Unscoped().Where("fixed_asset_id = ?", assetID).Delete(&domain.AssetDepreciationLog{})
			database.Unscoped().Delete(&domain.FixedAsset{}, assetID)
		}
		for _, jid := range journalIDs {
			database.Unscoped().Where("journal_entry_id = ?", jid).Delete(&domain.JournalItem{})
			database.Unscoped().Delete(&domain.JournalEntry{}, jid)
		}
		database.Unscoped().Where("actor_id = ?", actor.UserID).Delete(&domain.AccountingAuditLog{})
	})

	// Buat aset Rp 12.000.000:
	// - Komersial: Garis Lurus 60 bulan (5 tahun), residu 0 => Rp 200.000 / bulan
	// - Fiskal: Kelompok 1 (48 bulan / 4 tahun), Garis Lurus => Rp 250.000 / bulan
	// - Selisih Koreksi Fiskal per bulan = Komersial - Fiskal = -50.000 (koreksi negatif)
	asset, err := accSvc.CreateFixedAsset(domain.CreateFixedAssetRequest{
		AssetCode:                  assetCode,
		Name:                       "Laptop Kasir Pro",
		Category:                   "Inventaris",
		Location:                   testLoc,
		AcquisitionDate:            "2031-01-01",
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

	// 1. Jalankan Penyusutan Bulanan 2031-01
	res, err := accSvc.RunMonthlyDepreciation("2031-01", actor)
	if err != nil {
		t.Fatalf("RunMonthlyDepreciation gagal: %v", err)
	}
	if res.JournalEntryID != nil {
		journalIDs = append(journalIDs, *res.JournalEntryID)
	}

	var foundLog *domain.AssetDepreciationLog
	for i := range res.Logs {
		if res.Logs[i].FixedAssetID == asset.ID {
			foundLog = &res.Logs[i]
			break
		}
	}
	if foundLog == nil {
		t.Fatalf("log penyusutan untuk aset %s tidak ditemukan", assetCode)
	}
	if foundLog.CommercialAmount != 200000 || foundLog.FiscalAmount != 250000 || foundLog.FiscalDifference != -50000 {
		t.Fatalf("perhitungan dual penyusutan salah: comm=%.0f fisc=%.0f diff=%.0f",
			foundLog.CommercialAmount, foundLog.FiscalAmount, foundLog.FiscalDifference)
	}

	// 2. Uji idempotensi: jalankan ulang periode 2031-01 -> aset ini WAJIB di-skip
	res2, err := accSvc.RunMonthlyDepreciation("2031-01", actor)
	if err != nil {
		t.Fatalf("RunMonthlyDepreciation ke-2 gagal: %v", err)
	}
	for _, l := range res2.Logs {
		if l.FixedAssetID == asset.ID {
			t.Fatalf("aset %s seharusnya sudah di-skip pada eksekusi penyusutan ke-2 (idempotent)", assetCode)
		}
	}

	// 3. Pelepasan / Penjualan Aset pada 2031-02-01 seharga Rp 12.500.000
	// NBV Komersial = 12.000.000 - 200.000 = 11.800.000
	// Laba Pelepasan = 12.500.000 - 11.800.000 = +700.000
	disposed, dispJE, err := accSvc.DisposeFixedAsset(asset.ID, domain.DisposeFixedAssetRequest{
		DisposalDate:     "2031-02-01",
		DisposalProceeds: 12500000,
		CashAccountID:    kasAcc.ID,
		Notes:            "Dijual upgrade unit baru",
	}, actor)
	if err != nil {
		t.Fatalf("DisposeFixedAsset gagal: %v", err)
	}
	journalIDs = append(journalIDs, dispJE.ID)
	if disposed.Status != "DISPOSED" || disposed.DisposalGainLoss != 700000 {
		t.Fatalf("pelepasan aset tidak sesuai: status=%s gainLoss=%.0f (expected 700000)", disposed.Status, disposed.DisposalGainLoss)
	}

	var totD, totK float64
	for _, it := range dispJE.Items {
		totD += it.Debet
		totK += it.Kredit
	}
	if math.Abs(totD-totK) > 0.01 || totD != 12700000 {
		t.Fatalf("jurnal pelepasan aset harus seimbang 12.700.000 (Kas 12.5jt + AkumDep 200rb = Aset 12jt + Laba 700rb), got D=%.0f K=%.0f", totD, totK)
	}
}

func TestFase2InventoryValuationAndOpnameAutoJournal(t *testing.T) {
	accSvc, actor := setupFase2TestEnv(t)
	database := db.Postgres.DB

	testLoc := fmt.Sprintf("TestLoc-INV-%d", time.Now().UnixNano())
	opNo := fmt.Sprintf("OPN-TEST-F2-%d", time.Now().UnixNano()%1000000)
	now := time.Date(2031, 3, 15, 10, 0, 0, 0, time.Local)

	opname := domain.StockOpname{
		OpnameNo:       opNo,
		Location:       testLoc,
		Status:         "Completed",
		UserID:         "tester",
		TotalItems:     1,
		TotalCounted:   1,
		TotalDeficit:   1,
		TotalDiffQty:   -2,
		TotalDiffValue: -500000, // Defisit Rp 500.000
		CompletedAt:    &now,
	}
	if err := database.Create(&opname).Error; err != nil {
		t.Fatalf("create dummy opname gagal: %v", err)
	}

	var journalID uint
	t.Cleanup(func() {
		if journalID > 0 {
			database.Unscoped().Where("journal_entry_id = ?", journalID).Delete(&domain.JournalItem{})
			database.Unscoped().Delete(&domain.JournalEntry{}, journalID)
		}
		database.Unscoped().Delete(&domain.StockOpname{}, opname.ID)
		database.Unscoped().Where("actor_id = ?", actor.UserID).Delete(&domain.AccountingAuditLog{})
	})

	// 1. Trigger PostOpnameAdjustmentJournal -> Defisit Rp 500.000 => Debet 5104 HPP vs Kredit 1115 Persediaan
	je, err := accSvc.PostOpnameAdjustmentJournal(opname.ID, actor)
	if err != nil {
		t.Fatalf("PostOpnameAdjustmentJournal gagal: %v", err)
	}
	journalID = je.ID
	if je.EntryNumber != "JV-OPNAME-"+opNo || len(je.Items) != 2 {
		t.Fatalf("jurnal opname tidak sesuai: %s items=%d", je.EntryNumber, len(je.Items))
	}

	// Cek akun Debet 5104 dan Kredit 1115
	hasDebet5104 := false
	hasKredit1115 := false
	for _, it := range je.Items {
		if it.Account.Code == "5104" && it.Debet == 500000 {
			hasDebet5104 = true
		}
		if it.Account.Code == "1115" && it.Kredit == 500000 {
			hasKredit1115 = true
		}
	}
	if !hasDebet5104 || !hasKredit1115 {
		t.Fatalf("komposisi akun jurnal defisit opname salah (diharapkan D:5104 500rb, K:1115 500rb)")
	}

	// 2. Uji idempotensi: panggil ulang harus mengembalikan jurnal yang sama tanpa duplikat
	je2, err := accSvc.PostOpnameAdjustmentJournal(opname.ID, actor)
	if err != nil {
		t.Fatalf("PostOpnameAdjustmentJournal ke-2 gagal: %v", err)
	}
	if je2.ID != je.ID {
		t.Fatalf("jurnal opname harus idempotent (ID %d != %d)", je2.ID, je.ID)
	}

	// 3. Cek GetInventoryValuation menyertakan opname ini dengan JournalPosted = true
	valResp, err := accSvc.GetInventoryValuation(testLoc)
	if err != nil {
		t.Fatalf("GetInventoryValuation gagal: %v", err)
	}
	foundOp := false
	for _, o := range valResp.CompletedOpnames {
		if o.OpnameID == opname.ID {
			foundOp = true
			if !o.JournalPosted || o.JournalNumber != "JV-OPNAME-"+opNo {
				t.Fatalf("status jurnal opname di GetInventoryValuation harus posted=true (%s), got posted=%v num=%s",
					"JV-OPNAME-"+opNo, o.JournalPosted, o.JournalNumber)
			}
		}
	}
	if !foundOp {
		t.Fatalf("opname %s tidak muncul di GetInventoryValuation", opNo)
	}
}
