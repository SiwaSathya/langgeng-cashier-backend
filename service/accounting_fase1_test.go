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

func TestFase1COAHierarchyAndHeaderProtection(t *testing.T) {
	setupFeatureTestDB(t)
	database := db.Postgres.DB
	accSvc := service.NewAccountingService(database)

	if _, err := accSvc.EnsureStandardAccounts(database); err != nil {
		t.Fatalf("EnsureStandardAccounts gagal: %v", err)
	}

	accounts, err := accSvc.GetAllAccounts()
	if err != nil {
		t.Fatalf("GetAllAccounts gagal: %v", err)
	}

	headerCount := 0
	detailWithParent := 0
	var headerAsset *domain.Account
	var kasAcc *domain.Account
	for i := range accounts {
		a := &accounts[i]
		if a.IsHeader {
			headerCount++
			if a.Code == "1100" {
				headerAsset = a
			}
		} else {
			if a.ParentID != nil && *a.ParentID > 0 {
				detailWithParent++
			}
			if a.Code == "1101" {
				kasAcc = a
			}
		}
	}

	if headerCount < 11 {
		t.Fatalf("diharapkan minimal 11 akun Header/Grup (1000-6000), got %d", headerCount)
	}
	if detailWithParent < 60 {
		t.Fatalf("diharapkan akun detail standar terhubung ke ParentID, got %d", detailWithParent)
	}
	if headerAsset == nil || kasAcc == nil {
		t.Fatalf("akun Header 1100 dan Detail 1101 harus tersedia")
	}
	if kasAcc.FiscalClassification == "" || kasAcc.CashFlowCategory != "CASH" {
		t.Errorf("metadata akun 1101 tidak lengkap: fiscal=%q cashflow=%q", kasAcc.FiscalClassification, kasAcc.CashFlowCategory)
	}

	// 1. Jurnal langsung ke akun Header WAJIB ditolak
	_, err = accSvc.CreateJournalEntry(domain.CreateJournalRequest{
		Date:        "2029-02-10",
		Description: "Uji Jurnal Header Ditolak",
		Items: []domain.CreateJournalItemRequest{
			{AccountID: headerAsset.ID, Debet: 100000, Kredit: 0},
			{AccountID: kasAcc.ID, Debet: 0, Kredit: 100000},
		},
	})
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "header") {
		t.Fatalf("jurnal ke akun Header seharusnya ditolak, got err=%v", err)
	}

	// 2. Hapus akun Header yang masih punya sub-akun WAJIB ditolak
	if err := accSvc.DeleteAccount(headerAsset.ID); err == nil {
		t.Fatalf("hapus akun Header 1100 yang punya child seharusnya ditolak")
	}

	// 3. Buat akun detail manual dengan klasifikasi fiskal NON_DEDUCTIBLE, lalu hapus
	suffix := fmt.Sprintf("%05d", time.Now().UnixNano()%100000)
	created, err := accSvc.CreateAccount(domain.AccountRequest{
		Code:                 "69" + suffix[:2],
		Name:                 "BIAYA JAMUAN UJI " + suffix,
		Type:                 "EXPENSE",
		NormalPosition:       "DEBET",
		ParentID:             &headerAsset.ID,
		IsHeader:             false,
		FiscalClassification: "NON_DEDUCTIBLE",
		CashFlowCategory:     "OPERATING",
	})
	if err != nil {
		t.Fatalf("CreateAccount manual gagal: %v", err)
	}
	t.Cleanup(func() {
		database.Unscoped().Delete(&domain.Account{}, created.ID)
	})
	if !created.IsManual || created.FiscalClassification != "NON_DEDUCTIBLE" {
		t.Errorf("expected IsManual=true & NON_DEDUCTIBLE, got manual=%v fiscal=%q", created.IsManual, created.FiscalClassification)
	}
	if err := accSvc.DeleteAccount(created.ID); err != nil {
		t.Fatalf("DeleteAccount akun uji tanpa transaksi gagal: %v", err)
	}
}

func TestFase1DraftPostImmutabilityAndVoidReversing(t *testing.T) {
	setupFeatureTestDB(t)
	database := db.Postgres.DB
	accSvc := service.NewAccountingService(database)

	if _, err := accSvc.EnsureStandardAccounts(database); err != nil {
		t.Fatalf("EnsureStandardAccounts gagal: %v", err)
	}

	var kasAcc, revAcc domain.Account
	database.Where("code = ?", "1101").First(&kasAcc)
	database.Where("code = ?", "4101").First(&revAcc)

	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	branch := "Cabang DraftVoid " + suffix
	testDate := "2029-03-10"
	actor := domain.AccountingActor{UserID: "usr-akuntan", Name: "Akuntan Uji", Role: "akuntan"}

	var cleanupJournalIDs []uint
	t.Cleanup(func() {
		for _, jid := range cleanupJournalIDs {
			database.Unscoped().Where("journal_entry_id = ?", jid).Delete(&domain.JournalItem{})
			database.Unscoped().Delete(&domain.JournalEntry{}, jid)
		}
		database.Unscoped().Where("actor_id = ?", actor.UserID).Delete(&domain.AccountingAuditLog{})
	})

	// 1. Buat jurnal berstatus DRAFT
	draft, err := accSvc.CreateJournalEntry(domain.CreateJournalRequest{
		Date:        testDate,
		Description: "Penjualan Draft Uji " + suffix,
		Reference:   "REF-DRAFT-" + suffix,
		Location:    branch,
		Status:      "DRAFT",
		Items: []domain.CreateJournalItemRequest{
			{AccountID: kasAcc.ID, Debet: 500000, Kredit: 0},
			{AccountID: revAcc.ID, Debet: 0, Kredit: 500000},
		},
	}, actor)
	if err != nil {
		t.Fatalf("CreateJournalEntry DRAFT gagal: %v", err)
	}
	cleanupJournalIDs = append(cleanupJournalIDs, draft.ID)

	if draft.Status != "DRAFT" {
		t.Fatalf("status jurnal seharusnya DRAFT, got %q", draft.Status)
	}

	// 2. Pastikan DRAFT TIDAK muncul di Rekapitulasi, Buku Besar, dan Laba Rugi
	recapDraft, err := accSvc.GetRekapitulasi(testDate, testDate, branch)
	if err != nil {
		t.Fatalf("GetRekapitulasi gagal: %v", err)
	}
	if recapDraft.TotalDebet != 0 || recapDraft.TotalKredit != 0 {
		t.Fatalf("jurnal DRAFT tidak boleh masuk Rekapitulasi, got D=%.2f K=%.2f", recapDraft.TotalDebet, recapDraft.TotalKredit)
	}
	isDraft, err := accSvc.GetIncomeStatement(testDate, testDate, branch, "", "", "")
	if err != nil {
		t.Fatalf("GetIncomeStatement gagal: %v", err)
	}
	if isDraft.Revenue.Subtotal != 0 {
		t.Fatalf("jurnal DRAFT tidak boleh masuk Laba Rugi, got revenue=%.2f", isDraft.Revenue.Subtotal)
	}

	// 3. Jurnal DRAFT masih boleh diedit (ubah nominal 500rb -> 750rb)
	updatedDraft, err := accSvc.UpdateJournalEntry(draft.ID, domain.CreateJournalRequest{
		Date:        testDate,
		Description: "Penjualan Draft Revisi " + suffix,
		Reference:   "REF-DRAFT-" + suffix,
		Location:    branch,
		Status:      "DRAFT",
		Items: []domain.CreateJournalItemRequest{
			{AccountID: kasAcc.ID, Debet: 750000, Kredit: 0},
			{AccountID: revAcc.ID, Debet: 0, Kredit: 750000},
		},
	}, actor)
	if err != nil {
		t.Fatalf("UpdateJournalEntry pada DRAFT gagal: %v", err)
	}
	if updatedDraft.Status != "DRAFT" {
		t.Fatalf("status setelah update draft harus tetap DRAFT, got %q", updatedDraft.Status)
	}

	// 4. Posting DRAFT -> POSTED
	posted, err := accSvc.PostJournalEntry(draft.ID, actor)
	if err != nil {
		t.Fatalf("PostJournalEntry gagal: %v", err)
	}
	if posted.Status != "POSTED" || posted.PostedAt == nil {
		t.Fatalf("status seharusnya POSTED dengan PostedAt terisi, got status=%q postedAt=%v", posted.Status, posted.PostedAt)
	}

	// Setelah POSTED, langsung masuk ke Laba Rugi & Rekapitulasi sebesar 750.000
	isPosted, err := accSvc.GetIncomeStatement(testDate, testDate, branch, "", "", "")
	if err != nil {
		t.Fatalf("GetIncomeStatement setelah posting gagal: %v", err)
	}
	if math.Abs(isPosted.Revenue.Subtotal-750000) > 0.01 {
		t.Fatalf("revenue setelah posting harus 750000, got %.2f", isPosted.Revenue.Subtotal)
	}

	// 5. IMMUTABILITY: Edit & Hapus langsung pada jurnal POSTED WAJIB GAGAL
	_, err = accSvc.UpdateJournalEntry(draft.ID, domain.CreateJournalRequest{
		Date:        testDate,
		Description: "Coba Edit Posted",
		Location:    branch,
		Items: []domain.CreateJournalItemRequest{
			{AccountID: kasAcc.ID, Debet: 100000, Kredit: 0},
			{AccountID: revAcc.ID, Debet: 0, Kredit: 100000},
		},
	}, actor)
	if err == nil {
		t.Fatalf("UpdateJournalEntry pada jurnal POSTED seharusnya DITOLAK (immutability)")
	}
	if err := accSvc.DeleteJournalEntry(draft.ID, actor); err == nil {
		t.Fatalf("DeleteJournalEntry pada jurnal POSTED seharusnya DITOLAK (immutability)")
	}

	// 6. VOID / JURNAL PEMBALIK: alasan kosong ditolak, alasan valid sukses
	if _, _, err := accSvc.VoidJournalEntry(draft.ID, domain.VoidJournalRequest{Reason: "   "}, actor); err == nil {
		t.Fatalf("VoidJournalEntry dengan alasan kosong seharusnya ditolak")
	}

	origVoided, reversing, err := accSvc.VoidJournalEntry(draft.ID, domain.VoidJournalRequest{
		Reason: "Salah input nominal faktur",
	}, actor)
	if err != nil {
		t.Fatalf("VoidJournalEntry gagal: %v", err)
	}
	cleanupJournalIDs = append(cleanupJournalIDs, reversing.ID)

	if origVoided.Status != "VOIDED" {
		t.Errorf("status jurnal asli seharusnya VOIDED, got %q", origVoided.Status)
	}
	if origVoided.ReversingEntryID == nil || *origVoided.ReversingEntryID != reversing.ID {
		t.Errorf("ReversingEntryID tidak tertaut dengan benar")
	}
	if !strings.HasPrefix(reversing.EntryNumber, "REV-") || reversing.EntryType != "REVERSING" {
		t.Errorf("jurnal pembalik seharusnya berawalan REV- dan tipe REVERSING, got %q / %q", reversing.EntryNumber, reversing.EntryType)
	}

	// Setelah Void + Reversing, saldo bersih Revenue kembali 0
	isAfterVoid, err := accSvc.GetIncomeStatement(testDate, testDate, branch, "", "", "")
	if err != nil {
		t.Fatalf("GetIncomeStatement setelah void gagal: %v", err)
	}
	if math.Abs(isAfterVoid.Revenue.Subtotal) > 0.01 {
		t.Fatalf("revenue setelah void + jurnal pembalik seharusnya 0, got %.2f", isAfterVoid.Revenue.Subtotal)
	}

	// Double void wajib ditolak
	if _, _, err := accSvc.VoidJournalEntry(draft.ID, domain.VoidJournalRequest{Reason: "Coba void ulang"}, actor); err == nil {
		t.Fatalf("void ulang pada jurnal yang sudah VOIDED seharusnya ditolak")
	}

	// Verifikasi Audit Trail mencatat POST dan VOID
	logs, err := accSvc.GetAuditLogs("JOURNAL", "", 20)
	if err != nil {
		t.Fatalf("GetAuditLogs gagal: %v", err)
	}
	foundPost, foundVoid := false, false
	for _, l := range logs {
		if l.EntityID == origVoided.EntryNumber && l.Action == "POST" {
			foundPost = true
		}
		if l.EntityID == origVoided.EntryNumber && l.Action == "VOID" {
			foundVoid = true
		}
	}
	if !foundPost || !foundVoid {
		t.Errorf("audit log tidak lengkap untuk %s: foundPost=%v foundVoid=%v", origVoided.EntryNumber, foundPost, foundVoid)
	}
}

func TestFase1PeriodLockingAndAuditTrail(t *testing.T) {
	setupFeatureTestDB(t)
	database := db.Postgres.DB
	accSvc := service.NewAccountingService(database)

	if _, err := accSvc.EnsureStandardAccounts(database); err != nil {
		t.Fatalf("EnsureStandardAccounts gagal: %v", err)
	}

	var kasAcc, revAcc domain.Account
	database.Where("code = ?", "1101").First(&kasAcc)
	database.Where("code = ?", "4101").First(&revAcc)

	fiscalYear := 2031
	actor := domain.AccountingActor{UserID: "usr-super", Name: "Superadmin Uji", Role: "superadmin"}

	t.Cleanup(func() {
		database.Unscoped().Where("fiscal_year = ?", fiscalYear).Delete(&domain.AccountingPeriod{})
		database.Unscoped().Where("actor_id = ?", actor.UserID).Delete(&domain.AccountingAuditLog{})
	})

	periods, err := accSvc.EnsureFiscalYearPeriods(database, fiscalYear, actor)
	if err != nil {
		t.Fatalf("EnsureFiscalYearPeriods gagal: %v", err)
	}
	if len(periods) != 12 {
		t.Fatalf("diharapkan 12 periode bulanan, got %d", len(periods))
	}

	var april domain.AccountingPeriod
	for _, p := range periods {
		if p.Month == 4 {
			april = p
			break
		}
	}

	// 1. Buat DRAFT di April 2031 -> LockPeriod WAJIB ditolak
	draft, err := accSvc.CreateJournalEntry(domain.CreateJournalRequest{
		Date:        "2031-04-15",
		Description: "Draft Penghalang Lock",
		Status:      "DRAFT",
		Items: []domain.CreateJournalItemRequest{
			{AccountID: kasAcc.ID, Debet: 100000, Kredit: 0},
			{AccountID: revAcc.ID, Debet: 0, Kredit: 100000},
		},
	}, actor)
	if err != nil {
		t.Fatalf("gagal membuat draft uji lock: %v", err)
	}
	t.Cleanup(func() {
		database.Unscoped().Where("journal_entry_id = ?", draft.ID).Delete(&domain.JournalItem{})
		database.Unscoped().Delete(&domain.JournalEntry{}, draft.ID)
	})

	if _, err := accSvc.LockPeriod(april.ID, "Tutup bulan April", actor); err == nil {
		t.Fatalf("LockPeriod seharusnya gagal selama masih ada jurnal DRAFT di periode tersebut")
	}

	// 2. Hapus DRAFT -> LockPeriod WAJIB sukses
	if err := accSvc.DeleteJournalEntry(draft.ID, actor); err != nil {
		t.Fatalf("hapus draft sebelum lock gagal: %v", err)
	}
	locked, err := accSvc.LockPeriod(april.ID, "Tutup buku April 2031", actor)
	if err != nil {
		t.Fatalf("LockPeriod gagal: %v", err)
	}
	if locked.Status != "LOCKED" {
		t.Fatalf("status periode seharusnya LOCKED, got %q", locked.Status)
	}

	// 3. Input jurnal & saldo awal pada bulan LOCKED WAJIB ditolak
	_, err = accSvc.CreateJournalEntry(domain.CreateJournalRequest{
		Date:        "2031-04-20",
		Description: "Jurnal di Bulan Terkunci",
		Items: []domain.CreateJournalItemRequest{
			{AccountID: kasAcc.ID, Debet: 50000, Kredit: 0},
			{AccountID: revAcc.ID, Debet: 0, Kredit: 50000},
		},
	}, actor)
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "terkunci") {
		t.Fatalf("input jurnal di periode LOCKED seharusnya ditolak, got err=%v", err)
	}

	_, err = accSvc.CreateOpeningBalance(domain.OpeningBalanceRequest{
		Date: "2031-04-01",
		Items: []domain.OpeningBalanceItemRequest{
			{AccountID: kasAcc.ID, Debet: 1000000, Kredit: 0},
			{AccountID: revAcc.ID, Debet: 0, Kredit: 1000000},
		},
	}, actor)
	if err == nil {
		t.Fatalf("input Saldo Awal di periode LOCKED seharusnya ditolak")
	}

	// 4. Unlock tanpa alasan ditolak; Unlock dengan alasan sukses
	if _, err := accSvc.UnlockPeriod(april.ID, "", actor); err == nil {
		t.Fatalf("UnlockPeriod tanpa alasan seharusnya ditolak")
	}
	unlocked, err := accSvc.UnlockPeriod(april.ID, "Koreksi audit eksternal", actor)
	if err != nil {
		t.Fatalf("UnlockPeriod gagal: %v", err)
	}
	if unlocked.Status != "OPEN" {
		t.Fatalf("status periode setelah unlock seharusnya OPEN, got %q", unlocked.Status)
	}

	// Setelah unlock, input jurnal kembali diizinkan
	entryAfterUnlock, err := accSvc.CreateJournalEntry(domain.CreateJournalRequest{
		Date:        "2031-04-20",
		Description: "Jurnal Setelah Unlock",
		Items: []domain.CreateJournalItemRequest{
			{AccountID: kasAcc.ID, Debet: 50000, Kredit: 0},
			{AccountID: revAcc.ID, Debet: 0, Kredit: 50000},
		},
	}, actor)
	if err != nil {
		t.Fatalf("input jurnal setelah unlock seharusnya sukses, got err=%v", err)
	}
	t.Cleanup(func() {
		database.Unscoped().Where("journal_entry_id = ?", entryAfterUnlock.ID).Delete(&domain.JournalItem{})
		database.Unscoped().Delete(&domain.JournalEntry{}, entryAfterUnlock.ID)
	})
}

func TestFase1OpeningBalanceAndCommercialSAKReports(t *testing.T) {
	setupFeatureTestDB(t)
	database := db.Postgres.DB
	accSvc := service.NewAccountingService(database)

	if _, err := accSvc.EnsureStandardAccounts(database); err != nil {
		t.Fatalf("EnsureStandardAccounts gagal: %v", err)
	}

	getAcc := func(code string) domain.Account {
		var a domain.Account
		if err := database.Where("code = ?", code).First(&a).Error; err != nil {
			t.Fatalf("akun %s tidak ditemukan: %v", code, err)
		}
		return a
	}

	kas := getAcc("1101")
	bca := getAcc("1112")
	inventaris := getAcc("1201")
	akumDep := getAcc("1203")
	utang := getAcc("2101")
	modal := getAcc("3101")
	prive := getAcc("3102")
	penjualan := getAcc("4101")
	returJual := getAcc("4105")
	hpp := getAcc("5104")
	gaji := getAcc("6101")
	pph25 := getAcc("6119")

	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	branch := "Cabang SAK " + suffix
	actor := domain.AccountingActor{UserID: "usr-sak", Name: "Akuntan SAK", Role: "akuntan"}

	var cleanupIDs []uint
	t.Cleanup(func() {
		for _, id := range cleanupIDs {
			database.Unscoped().Where("journal_entry_id = ?", id).Delete(&domain.JournalItem{})
			database.Unscoped().Delete(&domain.JournalEntry{}, id)
		}
		database.Unscoped().Where("actor_id = ?", actor.UserID).Delete(&domain.AccountingAuditLog{})
	})

	// 1. Saldo Awal tidak balance WAJIB ditolak
	_, err := accSvc.CreateOpeningBalance(domain.OpeningBalanceRequest{
		Date:     "2028-01-01",
		Location: branch,
		Items: []domain.OpeningBalanceItemRequest{
			{AccountID: kas.ID, Debet: 100000000},
			{AccountID: modal.ID, Kredit: 90000000},
		},
	}, actor)
	if err == nil {
		t.Fatalf("Saldo Awal tidak seimbang seharusnya ditolak")
	}

	// 2. Saldo Awal seimbang per 2028-01-01:
	//    Aset: Kas 100jt + Inventaris 50jt - Akum.Penyusutan 10jt = 140jt
	//    Liabilitas: Utang Dagang 40jt
	//    Ekuitas: Modal Pemilik 100jt (Total L+E = 140jt)
	ob, err := accSvc.CreateOpeningBalance(domain.OpeningBalanceRequest{
		Date:        "2028-01-01",
		Location:    branch,
		Description: "Saldo Awal Uji SAK",
		Items: []domain.OpeningBalanceItemRequest{
			{AccountID: kas.ID, Debet: 100000000},
			{AccountID: inventaris.ID, Debet: 50000000},
			{AccountID: akumDep.ID, Kredit: 10000000},
			{AccountID: utang.ID, Kredit: 40000000},
			{AccountID: modal.ID, Kredit: 100000000},
		},
	}, actor)
	if err != nil {
		t.Fatalf("CreateOpeningBalance gagal: %v", err)
	}
	cleanupIDs = append(cleanupIDs, ob.ID)

	post := func(date, desc string, items []domain.CreateJournalItemRequest) {
		e, err := accSvc.CreateJournalEntry(domain.CreateJournalRequest{
			Date:        date,
			Description: desc,
			Location:    branch,
			Status:      "POSTED",
			Items:       items,
		}, actor)
		if err != nil {
			t.Fatalf("gagal buat jurnal %q: %v", desc, err)
		}
		cleanupIDs = append(cleanupIDs, e.ID)
	}

	// 3. Transaksi pembanding (Desember 2027) -> Revenue 50jt, HPP 30jt -> Net Profit 20jt
	//    (Diletakkan di lokasi terpisah atau kita uji perbandingan di periode 2028-02 vs 2028-01 agar Neraca & Ekuitas Awal 2028-01 bersih 100jt)
	// Transaksi Januari 2028 (2028-01-05 .. 2028-01-25):
	// - Penjualan tunai 80jt
	post("2028-01-05", "Penjualan Tunai Jan", []domain.CreateJournalItemRequest{
		{AccountID: kas.ID, Debet: 80000000},
		{AccountID: penjualan.ID, Kredit: 80000000},
	})
	// - Retur Penjualan 5jt (Net Revenue = 75jt)
	post("2028-01-08", "Retur Penjualan Jan", []domain.CreateJournalItemRequest{
		{AccountID: returJual.ID, Debet: 5000000},
		{AccountID: kas.ID, Kredit: 5000000},
	})
	// - HPP 40jt (Gross Profit = 35jt)
	post("2028-01-10", "Beban HPP Jan", []domain.CreateJournalItemRequest{
		{AccountID: hpp.ID, Debet: 40000000},
		{AccountID: kas.ID, Kredit: 40000000},
	})
	// - Beban Gaji 10jt (Operating Profit = 25jt)
	post("2028-01-15", "Gaji Karyawan Jan", []domain.CreateJournalItemRequest{
		{AccountID: gaji.ID, Debet: 10000000},
		{AccountID: kas.ID, Kredit: 10000000},
	})
	// - Beban Pajak PPh 25 = 2jt (Net Profit = 23jt)
	post("2028-01-18", "Angsuran PPh 25 Jan", []domain.CreateJournalItemRequest{
		{AccountID: pph25.ID, Debet: 2000000},
		{AccountID: kas.ID, Kredit: 2000000},
	})
	// - Transfer internal Kas -> BCA 15jt (Harus net 0 di Arus Kas!)
	post("2028-01-20", "Setor Tunai ke BCA", []domain.CreateJournalItemRequest{
		{AccountID: bca.ID, Debet: 15000000},
		{AccountID: kas.ID, Kredit: 15000000},
	})
	// - Investasi: Beli Inventaris Toko 12jt via BCA (Investing = -12jt)
	post("2028-01-22", "Beli Rak Display Baru", []domain.CreateJournalItemRequest{
		{AccountID: inventaris.ID, Debet: 12000000},
		{AccountID: bca.ID, Kredit: 12000000},
	})
	// - Pendanaan: Prive Pemilik 3jt (Financing = -3jt)
	post("2028-01-25", "Penarikan Prive Pemilik", []domain.CreateJournalItemRequest{
		{AccountID: prive.ID, Debet: 3000000},
		{AccountID: kas.ID, Kredit: 3000000},
	})

	// Transaksi Februari 2028 untuk uji perbandingan antar periode (Revenue 100jt)
	post("2028-02-10", "Penjualan Tunai Feb", []domain.CreateJournalItemRequest{
		{AccountID: kas.ID, Debet: 100000000},
		{AccountID: penjualan.ID, Kredit: 100000000},
	})

	// A. Verifikasi LAPORAN LABA RUGI (Februari vs Januari)
	isResp, err := accSvc.GetIncomeStatement("2028-01-02", "2028-01-31", branch, "", "2028-02-01", "2028-02-28")
	if err != nil {
		t.Fatalf("GetIncomeStatement gagal: %v", err)
	}
	assertMoneyEq := func(label string, got, want float64) {
		t.Helper()
		if math.Abs(got-want) > 0.01 {
			t.Errorf("%s: got %.2f, want %.2f", label, got, want)
		}
	}
	assertMoneyEq("Revenue Bersih Jan", isResp.Revenue.Subtotal, 75000000)
	assertMoneyEq("HPP Jan", isResp.COGS.Subtotal, 40000000)
	assertMoneyEq("Laba Kotor Jan", isResp.GrossProfit, 35000000)
	assertMoneyEq("Beban Operasional Jan", isResp.OperatingExpenses.Subtotal, 10000000)
	assertMoneyEq("Laba Operasional Jan", isResp.OperatingProfit, 25000000)
	assertMoneyEq("Beban Pajak Jan", isResp.TaxExpenses.Subtotal, 2000000)
	assertMoneyEq("Laba Bersih Jan", isResp.NetProfit, 23000000)
	assertMoneyEq("Pembanding Revenue Feb", isResp.Revenue.CompareTotal, 100000000)
	assertMoneyEq("Selisih Revenue (Jan - Feb)", isResp.Revenue.Variance, -25000000)

	// B. Verifikasi NERACA per 2028-01-31:
	//    Kas+BCA: 100 + 80 - 5 - 40 - 10 - 2 - 12 - 3 = 108jt
	//    Aset Tetap: Inventaris (50+12=62jt) - Akum.Dep (10jt) = 52jt -> Total Aset = 160jt
	//    Liabilitas: Utang Dagang = 40jt
	//    Ekuitas: Modal 100jt - Prive 3jt + Laba Berjalan 23jt = 120jt -> Total L+E = 160jt
	bsResp, err := accSvc.GetBalanceSheet("2028-01-31", branch, "")
	if err != nil {
		t.Fatalf("GetBalanceSheet gagal: %v", err)
	}
	if !bsResp.IsBalanced {
		t.Fatalf("Neraca WAJIB balance! Assets=%.2f, L+E=%.2f, Diff=%.2f", bsResp.TotalAssets, bsResp.TotalLiabilitiesAndEquity, bsResp.Difference)
	}
	assertMoneyEq("Neraca Aset Lancar", bsResp.CurrentAssets.Subtotal, 108000000)
	assertMoneyEq("Neraca Aset Tetap", bsResp.FixedAssets.Subtotal, 52000000)
	assertMoneyEq("Neraca Total Aset", bsResp.TotalAssets, 160000000)
	assertMoneyEq("Neraca Total Liabilitas", bsResp.TotalLiabilities, 40000000)
	assertMoneyEq("Neraca Laba Tahun Berjalan", bsResp.CurrentYearEarnings, 23000000)
	assertMoneyEq("Neraca Total Ekuitas", bsResp.TotalEquity, 120000000)
	assertMoneyEq("Neraca Total L+E", bsResp.TotalLiabilitiesAndEquity, 160000000)

	// C. Verifikasi LAPORAN ARUS KAS (2028-01-02 .. 2028-01-31)
	cfResp, err := accSvc.GetCashFlowStatement("2028-01-02", "2028-01-31", branch)
	if err != nil {
		t.Fatalf("GetCashFlowStatement gagal: %v", err)
	}
	if !cfResp.Reconciled {
		t.Fatalf("Arus Kas tidak rekonsiliasi dengan Buku Besar Kas! Ending=%.2f Actual=%.2f", cfResp.EndingCash, cfResp.ActualLedgerCash)
	}
	assertMoneyEq("Arus Kas Awal", cfResp.BeginningCash, 100000000)
	assertMoneyEq("Arus Kas Operasi", cfResp.Operating.Subtotal, 23000000)
	assertMoneyEq("Arus Kas Investasi", cfResp.Investing.Subtotal, -12000000)
	assertMoneyEq("Arus Kas Pendanaan", cfResp.Financing.Subtotal, -3000000)
	assertMoneyEq("Kenaikan Kas Bersih", cfResp.NetCashChange, 8000000)
	assertMoneyEq("Kas Akhir", cfResp.EndingCash, 108000000)
	assertMoneyEq("Saldo Aktual Buku Besar Kas", cfResp.ActualLedgerCash, 108000000)

	// D. Verifikasi LAPORAN PERUBAHAN EKUITAS (2028-01-02 .. 2028-01-31)
	eqResp, err := accSvc.GetEquityChanges("2028-01-02", "2028-01-31", branch)
	if err != nil {
		t.Fatalf("GetEquityChanges gagal: %v", err)
	}
	assertMoneyEq("Ekuitas Awal", eqResp.BeginningEquity, 100000000)
	assertMoneyEq("Prive / Penarikan", eqResp.DrawingsPrive, 3000000)
	assertMoneyEq("Laba Bersih Periode", eqResp.NetProfitPeriod, 23000000)
	assertMoneyEq("Ekuitas Akhir", eqResp.EndingEquity, 120000000)
}

func TestFase1AccountingSettingsAndTaxScheme(t *testing.T) {
	setupFeatureTestDB(t)
	database := db.Postgres.DB
	accSvc := service.NewAccountingService(database)

	if _, err := accSvc.EnsureStandardAccounts(database); err != nil {
		t.Fatalf("EnsureStandardAccounts gagal: %v", err)
	}

	settings, err := accSvc.GetAccountingSettings()
	if err != nil {
		t.Fatalf("GetAccountingSettings gagal: %v", err)
	}
	if len(settings) < 12 {
		t.Fatalf("diharapkan minimal 12 konfigurasi default sistem, got %d", len(settings))
	}

	actor := domain.AccountingActor{UserID: "usr-set", Name: "Akuntan Setting", Role: "akuntan"}
	t.Cleanup(func() {
		_, _ = accSvc.UpdateAccountingSettings(domain.AccountingSettingsUpdateRequest{
			Settings: []domain.AccountingSettingUpdateItem{{Key: "tax_scheme", Value: "GENERAL_22"}},
		}, actor)
		database.Unscoped().Where("actor_id = ?", actor.UserID).Delete(&domain.AccountingAuditLog{})
	})

	// 1. Akun Header tidak boleh dipilih sebagai default_cash
	var headerAcc domain.Account
	database.Where("is_header = true").First(&headerAcc)
	if headerAcc.ID > 0 {
		hID := headerAcc.ID
		_, err := accSvc.UpdateAccountingSettings(domain.AccountingSettingsUpdateRequest{
			Settings: []domain.AccountingSettingUpdateItem{{Key: "default_cash", AccountID: &hID}},
		}, actor)
		if err == nil {
			t.Fatalf("memilih akun Header sebagai default_cash seharusnya ditolak")
		}
	}

	// 2. Skema pajak tidak valid ditolak
	if _, err := accSvc.UpdateAccountingSettings(domain.AccountingSettingsUpdateRequest{
		Settings: []domain.AccountingSettingUpdateItem{{Key: "tax_scheme", Value: "INVALID_TAX"}},
	}, actor); err == nil {
		t.Fatalf("tax_scheme tidak valid seharusnya ditolak")
	}

	// 3. Toggle tax_scheme ke UMKM_05 berhasil
	updated, err := accSvc.UpdateAccountingSettings(domain.AccountingSettingsUpdateRequest{
		Settings: []domain.AccountingSettingUpdateItem{{Key: "tax_scheme", Value: "UMKM_05"}},
	}, actor)
	if err != nil {
		t.Fatalf("UpdateAccountingSettings UMKM_05 gagal: %v", err)
	}
	found := false
	for _, s := range updated {
		if s.Key == "tax_scheme" && s.Value == "UMKM_05" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("tax_scheme tidak tersimpan sebagai UMKM_05")
	}
}
