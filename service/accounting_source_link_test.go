package service_test

import (
	"backend-cashier/db"
	"backend-cashier/domain"
	"backend-cashier/service"
	"fmt"
	"strconv"
	"testing"
	"time"
)

func TestPopulateJournalSourceLinksAndExactIDFilters(t *testing.T) {
	setupFeatureTestDB(t)
	database := db.Postgres.DB

	accSvc := service.NewAccountingService(database)
	txSvc := service.NewTransactionService(database, accSvc)
	expSvc := service.NewExpenseService(database, accSvc)
	purSvc := service.NewPurchaseService(database, accSvc)

	if _, err := accSvc.EnsureStandardAccounts(database); err != nil {
		t.Fatalf("gagal memastikan akun standar: %v", err)
	}

	var kasAcc, bebanAcc domain.Account
	if err := database.Where("code = ?", "1101").First(&kasAcc).Error; err != nil {
		t.Fatalf("akun 1101 tidak ditemukan: %v", err)
	}
	if err := database.Where("code = ?", "6104").First(&bebanAcc).Error; err != nil {
		t.Fatalf("akun 6104 tidak ditemukan: %v", err)
	}

	var product domain.Product
	var user domain.User
	if err := database.First(&product).Error; err != nil {
		t.Skip("skip karena tidak ada data product di DB test")
	}
	if err := database.First(&user).Error; err != nil {
		t.Skip("skip karena tidak ada data user di DB test")
	}

	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	testLoc := "Toko JumpTest " + suffix
	testDate := time.Date(2026, 12, 6, 10, 0, 0, 0, time.Local)
	startDate := "2026-12-01"
	endDate := "2026-12-10"

	invSales := "INV-JUMP-" + suffix
	expNotaModern := "EXP-JMP-MOD-" + suffix
	expNotaLegacy := "EXP-JMP-LEG-" + suffix
	purNota := "PBL-JMP-" + suffix
	opnameNo := "OPN-JMP-" + suffix

	sale := domain.Sales{
		Invoice:       invSales,
		ProductID:     product.ID,
		MemberName:    "Customer Jump",
		Qty:           1,
		UserID:        user.ID,
		Location:      testLoc,
		HBeli:         100000,
		HJual:         150000,
		TotalNetto:    150000,
		PaymentMethod: "Tunai",
		AmountPaid:    150000,
		Status:        "Lunas",
	}
	if err := database.Create(&sale).Error; err != nil {
		t.Fatalf("gagal create sales: %v", err)
	}
	expModern := domain.Expense{
		Nota:      expNotaModern,
		Tanggal:   testDate,
		Deskripsi: "Expense Modern Jump",
		Total:     25000,
		Kategori:  "Operasional",
		UserID:    user.ID,
		Location:  testLoc,
	}
	if err := database.Create(&expModern).Error; err != nil {
		t.Fatalf("gagal create expense modern: %v", err)
	}
	expLegacy := domain.Expense{
		Nota:      expNotaLegacy,
		Tanggal:   testDate,
		Deskripsi: "Expense Legacy Jump",
		Total:     35000,
		Kategori:  "Operasional",
		UserID:    user.ID,
		Location:  testLoc,
	}
	if err := database.Create(&expLegacy).Error; err != nil {
		t.Fatalf("gagal create expense legacy: %v", err)
	}
	pur := domain.Purchase{
		Nota:      purNota,
		Tanggal:   testDate,
		ProductID: product.ID,
		Qty:       2,
		HBeli:     50000,
		Total:     100000,
		Location:  testLoc,
		DocType:   "Nota Faktur",
		Status:    "Received",
	}
	if err := database.Create(&pur).Error; err != nil {
		t.Fatalf("gagal create purchase: %v", err)
	}
	opname := domain.StockOpname{
		OpnameNo: opnameNo,
		Location: testLoc,
		Status:   "Completed",
		UserID:   user.ID,
	}
	if err := database.Create(&opname).Error; err != nil {
		t.Fatalf("gagal create stock opname: %v", err)
	}

	makeItems := func(amount float64) []domain.JournalItem {
		return []domain.JournalItem{
			{AccountID: bebanAcc.ID, Debet: amount, Kredit: 0, Branch: testLoc},
			{AccountID: kasAcc.ID, Debet: 0, Kredit: amount, Branch: testLoc},
		}
	}

	jeSales := domain.JournalEntry{
		EntryNumber: "JV-SALES-" + invSales,
		Date:        testDate,
		Description: "Penjualan Jump",
		Reference:   invSales,
		Location:    testLoc,
		Status:      "POSTED",
		EntryType:   "AUTO_SALES",
		Items:       makeItems(150000),
	}
	jeExpModern := domain.JournalEntry{
		EntryNumber: fmt.Sprintf("JV-EXP-ID%d-%s", expModern.ID, suffix),
		Date:        testDate,
		Description: "Expense Modern Jump",
		Reference:   expNotaModern,
		Location:    testLoc,
		Status:      "POSTED",
		EntryType:   "AUTO_EXPENSE",
		Items:       makeItems(25000),
	}
	jeExpLegacy := domain.JournalEntry{
		EntryNumber: "JV-EXP-LEG-" + suffix,
		Date:        testDate,
		Description: "Expense Legacy Jump",
		Reference:   expNotaLegacy,
		Location:    testLoc,
		Status:      "POSTED",
		EntryType:   "AUTO_EXPENSE",
		Items:       makeItems(35000),
	}
	jePurchase := domain.JournalEntry{
		EntryNumber: "JV-BUY-" + purNota,
		Date:        testDate,
		Description: "Purchase Jump",
		Reference:   purNota,
		Location:    testLoc,
		Status:      "POSTED",
		EntryType:   "AUTO_PURCHASE",
		Items:       makeItems(100000),
	}
	jeRetur := domain.JournalEntry{
		EntryNumber: "JV-RETUR-98765",
		Date:        testDate,
		Description: "Retur Jump",
		Reference:   invSales,
		Location:    testLoc,
		Status:      "POSTED",
		EntryType:   "AUTO_RETUR",
		Items:       makeItems(50000),
	}
	jeOpname := domain.JournalEntry{
		EntryNumber: "JV-OPNAME-" + opnameNo,
		Date:        testDate,
		Description: "Opname Jump",
		Reference:   opnameNo,
		Location:    testLoc,
		Status:      "POSTED",
		EntryType:   "OPNAME_ADJUST",
		Items:       makeItems(10000),
	}
	jeManual := domain.JournalEntry{
		EntryNumber: "JV-MAN-JMP-" + suffix,
		Date:        testDate,
		Description: "Manual Jump",
		Reference:   "REF-MAN",
		Location:    testLoc,
		Status:      "POSTED",
		EntryType:   "GENERAL",
		IsManual:    true,
		Items:       makeItems(12000),
	}

	createdJournals := []*domain.JournalEntry{
		&jeSales, &jeExpModern, &jeExpLegacy, &jePurchase, &jeRetur, &jeOpname, &jeManual,
	}
	for _, je := range createdJournals {
		if err := database.Create(je).Error; err != nil {
			t.Fatalf("gagal create journal %s: %v", je.EntryNumber, err)
		}
	}

	// Reversing entry referencing jeManual
	revFromID := jeManual.ID
	jeReversing := domain.JournalEntry{
		EntryNumber:    "REV-JMP-" + suffix,
		Date:           testDate,
		Description:    "Jurnal Pembalik",
		Reference:      jeManual.EntryNumber,
		Location:       testLoc,
		Status:         "POSTED",
		EntryType:      "REVERSING",
		ReversedFromID: &revFromID,
		Items:          makeItems(12000),
	}
	if err := database.Create(&jeReversing).Error; err != nil {
		t.Fatalf("gagal create reversing journal: %v", err)
	}
	createdJournals = append(createdJournals, &jeReversing)

	defer func() {
		for _, je := range createdJournals {
			database.Unscoped().Where("journal_entry_id = ?", je.ID).Delete(&domain.JournalItem{})
			database.Unscoped().Delete(je)
		}
		database.Unscoped().Delete(&sale)
		database.Unscoped().Delete(&expModern)
		database.Unscoped().Delete(&expLegacy)
		database.Unscoped().Delete(&pur)
		database.Unscoped().Delete(&opname)
	}()

	entries, total, err := accSvc.GetAllJournalEntries(domain.JournalFilter{
		StartDate: startDate,
		EndDate:   endDate,
		Location:  testLoc,
		Limit:     50,
	})
	if err != nil {
		t.Fatalf("GetAllJournalEntries error: %v", err)
	}
	if total != int64(len(createdJournals)) {
		t.Fatalf("expected %d journals, got %d", len(createdJournals), total)
	}

	byNo := map[string]domain.JournalEntry{}
	for _, e := range entries {
		byNo[e.EntryNumber] = e
	}

	assertLink := func(entryNo, wantType, wantID, wantRef string) {
		t.Helper()
		e, ok := byNo[entryNo]
		if !ok {
			t.Fatalf("journal %s tidak ditemukan di hasil", entryNo)
		}
		if e.SourceType != wantType || e.SourceID != wantID || e.SourceRef != wantRef {
			t.Errorf("journal %s: got (type=%q, id=%q, ref=%q), want (type=%q, id=%q, ref=%q)",
				entryNo, e.SourceType, e.SourceID, e.SourceRef, wantType, wantID, wantRef)
		}
	}

	assertLink(jeSales.EntryNumber, "sales", strconv.FormatUint(uint64(sale.ID), 10), invSales)
	assertLink(jeExpModern.EntryNumber, "expense", strconv.FormatUint(uint64(expModern.ID), 10), expNotaModern)
	assertLink(jeExpLegacy.EntryNumber, "expense", strconv.FormatUint(uint64(expLegacy.ID), 10), expNotaLegacy)
	assertLink(jePurchase.EntryNumber, "purchase", strconv.FormatUint(uint64(pur.ID), 10), purNota)
	assertLink(jeRetur.EntryNumber, "retur", "98765", invSales)
	assertLink(jeOpname.EntryNumber, "opname", strconv.FormatUint(uint64(opname.ID), 10), opnameNo)
	assertLink(jeReversing.EntryNumber, "reversing", strconv.FormatUint(uint64(jeManual.ID), 10), jeManual.EntryNumber)
	assertLink(jeManual.EntryNumber, "", "", "")

	// Verify exact ID filters on source endpoints
	gotExps, expTotal, err := expSvc.GetAll(1, 10, "", "", "", "", "", "", expLegacy.ID)
	if err != nil || expTotal != 1 || len(gotExps) != 1 || gotExps[0].ID != expLegacy.ID {
		t.Fatalf("ExpenseService.GetAll(id=%d) gagal: total=%d len=%d err=%v", expLegacy.ID, expTotal, len(gotExps), err)
	}

	gotPurs, purTotal, err := purSvc.GetAll(1, 10, "nota", "", "", pur.ID)
	if err != nil || purTotal != 1 || len(gotPurs) != 1 || gotPurs[0].Nota != purNota {
		t.Fatalf("PurchaseService.GetAll(id=%d) gagal: total=%d len=%d err=%v", pur.ID, purTotal, len(gotPurs), err)
	}

	gotSales, salesTotal, err := txSvc.GetPaginatedSales(domain.SalesFilter{ID: sale.ID, Page: 1, Limit: 10})
	if err != nil || salesTotal != 1 || len(gotSales) != 1 || gotSales[0].Invoice != invSales {
		t.Fatalf("TransactionService.GetSales(id=%d) gagal: total=%d len=%d err=%v", sale.ID, salesTotal, len(gotSales), err)
	}
}
