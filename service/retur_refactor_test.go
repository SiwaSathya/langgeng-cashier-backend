package service_test

import (
	"backend-cashier/domain"
	"backend-cashier/service"
	"fmt"
	"math"
	"testing"

	"gorm.io/gorm"
)

func cleanupInvoiceArtifacts(database *gorm.DB, invoice string) {
	var je domain.JournalEntry
	if err := database.Where("entry_number = ?", fmt.Sprintf("JV-SALES-%s", invoice)).First(&je).Error; err == nil {
		database.Unscoped().Where("journal_entry_id = ?", je.ID).Delete(&domain.JournalItem{})
		database.Unscoped().Delete(&je)
	}
	database.Unscoped().Where("sales_invoice = ?", invoice).Delete(&domain.PiutangDagang{})
}

func TestReturPerItemMultiProductPreservesPaymentAndRemainingItems(t *testing.T) {
	database, trxSvc, retSvc := setupApprovalTestEnv(t)

	adminUser := domain.User{ID: "U-RF-ADM", Username: "u_rf_adm", Name: "Admin Refactor", Role: "admin", Location: "Toko Utama"}
	database.FirstOrCreate(&adminUser, domain.User{ID: adminUser.ID})

	prodA := createApprovalTestProduct(t, database, "Toko Utama", 10)
	prodB := createApprovalTestProduct(t, database, "Toko Utama", 10)
	defer cleanupApprovalTestProduct(database, prodA.ID)
	defer cleanupApprovalTestProduct(database, prodB.ID)

	// 1 nota dengan 2 produk: Prod A (2 x 100.000 = 200.000) + Prod B (1 x 50.000 = 50.000), bayar lunas 250.000 Tunai
	saleResp, err := trxSvc.CreateSales(domain.CreateTransactionRequest{
		MemberName:    "Pelanggan Multi Item",
		UserID:        adminUser.ID,
		Location:      "Toko Utama",
		PaymentMethod: "Tunai",
		AmountPaid:    250000,
		Items: []domain.SalesItemRequest{
			{ProductSearch: prodA.Kode, Qty: 2, Price: 100000},
			{ProductSearch: prodB.Kode, Qty: 1, Price: 50000},
		},
	})
	if err != nil {
		t.Fatalf("CreateSales multi-item gagal: %v", err)
	}
	defer cleanupInvoiceArtifacts(database, saleResp.Invoice)

	var saleA, saleB domain.Sales
	database.Where("invoice = ? AND product_id = ?", saleResp.Invoice, prodA.ID).First(&saleA)
	database.Where("invoice = ? AND product_id = ?", saleResp.Invoice, prodB.ID).First(&saleB)

	// Retur HANYA Produk A (penuh 2 pcs)
	adminID := adminUser.ID
	retA, err := retSvc.CreateRetur(service.ReturRequest{
		SalesID:      saleA.ID,
		QtyRetur:     2,
		ReturType:    "refund",
		RefundMethod: "Tunai",
		Reason:       "Produk A cacat, Produk B tetap diambil",
		Location:     "Toko Utama",
		UserID:       &adminID,
		UserName:     adminUser.Name,
		UserRole:     "admin",
	})
	if err != nil {
		t.Fatalf("CreateRetur Produk A gagal: %v", err)
	}
	if retA.RefundAmount != 200000 || retA.CashRefundAmount != 200000 || retA.DebtReductionAmount != 0 {
		t.Fatalf("expected refund=200000 cash=200000 debt=0, got refund=%.0f cash=%.0f debt=%.0f", retA.RefundAmount, retA.CashRefundAmount, retA.DebtReductionAmount)
	}

	// Cek nota di GetAllSales: Produk B HARUS tetap tampil dengan TotalNetto 50.000, AmountPaid 50.000, dan PaymentMethods TIDAK HILANG!
	groups, err := trxSvc.GetAllSales(domain.SalesFilter{Invoice: saleResp.Invoice})
	if err != nil || len(groups) != 1 {
		t.Fatalf("expected 1 invoice group tersisa untuk Produk B, got len=%d err=%v", len(groups), err)
	}
	g := groups[0]
	if len(g.Items) != 1 || g.Items[0].ProductID != prodB.ID {
		t.Fatalf("expected hanya Produk B tersisa di nota, got %d items", len(g.Items))
	}
	if g.TotalNetto != 50000 || g.AmountPaid != 50000 || g.Change != 0 {
		t.Fatalf("expected TotalNetto=50000 AmountPaid=50000 Change=0, got netto=%.0f paid=%.0f change=%.0f", g.TotalNetto, g.AmountPaid, g.Change)
	}
	if len(g.PaymentMethods) == 0 {
		t.Fatalf("expected PaymentMethods tetap menempel ke Produk B setelah Produk A diretur!")
	}

	// Cek jurnal kontra JV-RETUR-{id} terbentuk & seimbang
	var jv domain.JournalEntry
	if err := database.Preload("Items").Where("entry_number = ?", fmt.Sprintf("JV-RETUR-%d", retA.ID)).First(&jv).Error; err != nil {
		t.Fatalf("expected jurnal otomatis JV-RETUR-%d terbentuk: %v", retA.ID, err)
	}
	var sumD, sumK float64
	for _, it := range jv.Items {
		sumD += it.Debet
		sumK += it.Kredit
	}
	if math.Abs(sumD-200000) > 0.01 || math.Abs(sumK-200000) > 0.01 {
		t.Fatalf("expected jurnal retur balance 200000, got debet=%.2f kredit=%.2f", sumD, sumK)
	}
}

func TestReturAntiOverReturAndBatalkanReturExactRestore(t *testing.T) {
	database, trxSvc, retSvc := setupApprovalTestEnv(t)

	adminUser := domain.User{ID: "U-RF-ADM2", Username: "u_rf_adm2", Name: "Admin Cancel", Role: "admin", Location: "Toko Utama"}
	database.FirstOrCreate(&adminUser, domain.User{ID: adminUser.ID})
	adminActor := domain.EditRequestActor{UserID: adminUser.ID, Name: adminUser.Name, Role: "admin", Location: "Toko Utama"}
	adminID := adminUser.ID

	prod := createApprovalTestProduct(t, database, "Toko Utama", 10)
	defer cleanupApprovalTestProduct(database, prod.ID)

	// Penjualan Bon (Piutang) qty 2 @ 100.000 = 200.000
	saleResp, err := trxSvc.CreateSales(domain.CreateTransactionRequest{
		MemberName:    "Pelanggan Bon",
		UserID:        adminUser.ID,
		Location:      "Toko Utama",
		PaymentMethod: "Bon / Utang",
		AmountPaid:    0,
		IsBon:         true,
		Customer:      domain.CustomerRequest{Name: "Pak Budi Bon", PhoneNumber: "081234567890"},
		Items: []domain.SalesItemRequest{
			{ProductSearch: prod.Kode, Qty: 2, Price: 100000},
		},
	})
	if err != nil {
		t.Fatalf("CreateSales Bon gagal: %v", err)
	}
	defer cleanupInvoiceArtifacts(database, saleResp.Invoice)

	var saleRow domain.Sales
	database.Where("invoice = ?", saleResp.Invoice).First(&saleRow)

	// Retur 2 pcs -> potong piutang 200.000 -> Piutang Lunas, sale.Qty = 0, is_returs = true, stok 8 -> 10
	ret1, err := retSvc.CreateRetur(service.ReturRequest{
		SalesID:  saleRow.ID,
		QtyRetur: 2,
		Reason:   "Batal beli",
		Location: "Toko Utama",
		UserID:   &adminID,
		UserName: adminUser.Name,
		UserRole: "admin",
	})
	if err != nil {
		t.Fatalf("CreateRetur Bon gagal: %v", err)
	}
	if ret1.DebtReductionAmount != 200000 || ret1.CashRefundAmount != 0 {
		t.Fatalf("expected debtReduction=200000 cashRefund=0, got debt=%.0f cash=%.0f", ret1.DebtReductionAmount, ret1.CashRefundAmount)
	}

	// Anti Over-Retur: coba retur lagi 1 pc -> WAJIB GAGAL
	if _, err := retSvc.CreateRetur(service.ReturRequest{
		SalesID:  saleRow.ID,
		QtyRetur: 1,
		Reason:   "Coba over-retur",
		Location: "Toko Utama",
		UserID:   &adminID,
		UserName: adminUser.Name,
		UserRole: "admin",
	}); err == nil {
		t.Fatalf("expected error over-retur saat seluruh qty sudah diretur")
	}

	var piutang domain.PiutangDagang
	database.Where("sales_invoice = ?", saleResp.Invoice).First(&piutang)
	if piutang.SaldoAkhir != 0 || piutang.Status != "Lunas" {
		t.Fatalf("expected piutang terpotong menjadi Lunas/0, got status=%s saldo=%.0f", piutang.Status, piutang.SaldoAkhir)
	}

	// BatalkanRetur -> sale.Qty HARUS kembali 2 (BUKAN 4!), is_returs=false, Piutang kembali 200.000 Belum Lunas, JV-RETUR terhapus!
	if _, err := retSvc.BatalkanRetur(ret1.ID, adminActor); err != nil {
		t.Fatalf("BatalkanRetur gagal: %v", err)
	}

	database.First(&saleRow, saleRow.ID)
	if saleRow.Qty != 2 || saleRow.ReturnedQty != 0 || saleRow.IsReturs || saleRow.TotalNetto != 200000 {
		t.Fatalf("expected exact restore qty=2 returned=0 is_returs=false netto=200000, got qty=%.0f ret=%.0f is_ret=%v netto=%.0f",
			saleRow.Qty, saleRow.ReturnedQty, saleRow.IsReturs, saleRow.TotalNetto)
	}

	database.Where("sales_invoice = ?", saleResp.Invoice).First(&piutang)
	if piutang.SaldoAkhir != 200000 || piutang.Status != "Belum Lunas" {
		t.Fatalf("expected piutang pulih ke 200000 Belum Lunas setelah batal retur, got %.0f %s", piutang.SaldoAkhir, piutang.Status)
	}

	var jvCount int64
	database.Model(&domain.JournalEntry{}).Where("entry_number = ?", fmt.Sprintf("JV-RETUR-%d", ret1.ID)).Count(&jvCount)
	if jvCount != 0 {
		t.Fatalf("expected jurnal JV-RETUR-%d terhapus setelah batal retur, got count=%d", ret1.ID, jvCount)
	}
}

func TestDeleteSalesAfterPartialReturNoDoubleRestockAndAutoCancelsPending(t *testing.T) {
	database, trxSvc, retSvc := setupApprovalTestEnv(t)

	adminUser := domain.User{ID: "U-RF-ADM3", Username: "u_rf_adm3", Name: "Admin Del", Role: "admin", Location: "Toko Utama"}
	ksrUser := domain.User{ID: "U-RF-KSR3", Username: "u_rf_ksr3", Name: "Kasir Del", Role: "kasir", Location: "Toko Utama"}
	database.FirstOrCreate(&adminUser, domain.User{ID: adminUser.ID})
	database.FirstOrCreate(&ksrUser, domain.User{ID: ksrUser.ID})
	adminID := adminUser.ID
	ksrID := ksrUser.ID

	prod := createApprovalTestProduct(t, database, "Toko Utama", 10)
	defer cleanupApprovalTestProduct(database, prod.ID)

	// Jual 3 -> stok 7
	saleResp, err := trxSvc.CreateSales(domain.CreateTransactionRequest{
		MemberName:    "Pelanggan Partial Del",
		UserID:        ksrUser.ID,
		Location:      "Toko Utama",
		PaymentMethod: "Tunai",
		AmountPaid:    450000,
		Items:         []domain.SalesItemRequest{{ProductSearch: prod.Kode, Qty: 3, Price: 150000}},
	})
	if err != nil {
		t.Fatalf("CreateSales gagal: %v", err)
	}
	defer cleanupInvoiceArtifacts(database, saleResp.Invoice)

	var saleRow domain.Sales
	database.Where("invoice = ?", saleResp.Invoice).First(&saleRow)

	// Retur 1 pc (Approved) -> stok 8, sisa sale.Qty = 2
	if _, err := retSvc.CreateRetur(service.ReturRequest{
		SalesID: saleRow.ID, QtyRetur: 1, Reason: "Retur 1 pc", Location: "Toko Utama",
		UserID: &adminID, UserName: adminUser.Name, UserRole: "admin",
	}); err != nil {
		t.Fatalf("retur 1 pc gagal: %v", err)
	}

	// Ajukan retur 1 pc lagi (Pending oleh kasir)
	pendingRet, err := retSvc.CreateRetur(service.ReturRequest{
		SalesID: saleRow.ID, QtyRetur: 1, Reason: "Pending retur 1 pc", Location: "Toko Utama",
		UserID: &ksrID, UserName: ksrUser.Name, UserRole: "kasir",
	})
	if err != nil {
		t.Fatalf("pending retur gagal: %v", err)
	}

	// Hapus nota penjualan -> stok HARUS kembali ke 10 (BUKAN 11 / double restock!) dan pendingRet otomatis Cancelled!
	if err := trxSvc.DeleteSales(saleResp.Invoice); err != nil {
		t.Fatalf("DeleteSales gagal: %v", err)
	}

	var checkProd domain.Product
	database.First(&checkProd, prod.ID)
	if checkProd.Saldo != 10 {
		t.Fatalf("DOUBLE RESTOCK BUG! expected saldo 10, got %.0f", checkProd.Saldo)
	}

	var checkRet domain.Retur
	database.First(&checkRet, pendingRet.ID)
	if checkRet.ApprovalStatus != "Cancelled" || checkRet.Status != "Dibatalkan (Nota Dihapus)" {
		t.Fatalf("expected pending retur auto-cancelled saat nota dihapus, got approval=%s status=%s", checkRet.ApprovalStatus, checkRet.Status)
	}
}

func TestReturExchangeAndDirectLocationStockAndBOLA(t *testing.T) {
	database, trxSvc, retSvc := setupApprovalTestEnv(t)

	adminUser := domain.User{ID: "U-RF-ADM4", Username: "u_rf_adm4", Name: "Admin Exch", Role: "admin", Location: "Toko Utama"}
	database.FirstOrCreate(&adminUser, domain.User{ID: adminUser.ID})
	adminID := adminUser.ID
	adminActor := domain.EditRequestActor{UserID: adminID, Name: adminUser.Name, Role: "admin", Location: "Toko Utama"}
	skSudirman := domain.EditRequestActor{UserID: "U-RF-SK-SDR", Name: "SK Sudirman", Role: "super-kasir", Location: "Toko Sudirman"}
	skUtama := domain.EditRequestActor{UserID: "U-RF-SK-UTM", Name: "SK Utama", Role: "super-kasir", Location: "Toko Utama"}

	// Produk hanya punya stok 5 di Toko Utama (0 di Toko Paye)
	prod := createApprovalTestProduct(t, database, "Toko Utama", 5)
	defer cleanupApprovalTestProduct(database, prod.ID)

	// 1. Direct Retur dari Toko Paye (stok 0) WAJIB DITOLAK walau stok global = 5!
	if _, err := retSvc.CreateDirectRetur(service.DirectReturRequest{
		ProductID: prod.ID, QtyRetur: 1, Reason: "Coba potong cabang kosong", Location: "Toko Paye",
		UserID: &adminID, UserName: adminUser.Name, UserRole: "admin",
	}); err == nil {
		t.Fatalf("expected error saat direct retur dari Toko Paye yang stok lokasinya 0")
	}

	// 2. Penjualan 1 pc di Toko Utama -> stok 4
	saleResp, err := trxSvc.CreateSales(domain.CreateTransactionRequest{
		MemberName:    "Customer Garansi",
		UserID:        adminUser.ID,
		Location:      "Toko Utama",
		PaymentMethod: "Tunai",
		AmountPaid:    150000,
		Items:         []domain.SalesItemRequest{{ProductSearch: prod.Kode, Qty: 1, Price: 150000}},
	})
	if err != nil {
		t.Fatalf("CreateSales gagal: %v", err)
	}
	defer cleanupInvoiceArtifacts(database, saleResp.Invoice)

	var saleRow domain.Sales
	database.Where("invoice = ?", saleResp.Invoice).First(&saleRow)

	// 3. Exchange Titip Garansi (exchange + IsReturToCompany=true) -> stok tetap 4, selesai distributor stok tetap 4 (diserahkan ke customer)
	retGaransi, err := retSvc.CreateRetur(service.ReturRequest{
		SalesID: saleRow.ID, QtyRetur: 1, ReturType: "exchange", IsReturToCompany: true,
		Reason: "Klaim garansi pabrik", Location: "Toko Utama",
		UserID: &adminID, UserName: adminUser.Name, UserRole: "admin",
	})
	if err != nil {
		t.Fatalf("exchange garansi gagal: %v", err)
	}
	// BOLA check: SK Sudirman TIDAK BOLEH menyelesaikan retur milik Toko Utama!
	if _, err := retSvc.SelesaikanRetur(retGaransi.ID, skSudirman); err == nil {
		t.Fatalf("expected BOLA error saat super-kasir Toko Sudirman mencoba selesaikan retur Toko Utama")
	}
	// SK Toko Utama boleh menyelesaikan
	if _, err := retSvc.SelesaikanRetur(retGaransi.ID, skUtama); err != nil {
		t.Fatalf("SK Toko Utama gagal selesaikan retur garansi: %v", err)
	}
	var checkProd domain.Product
	database.First(&checkProd, prod.ID)
	if checkProd.Saldo != 4 {
		t.Fatalf("expected stok tetap 4 untuk klaim garansi customer (tidak menambah stok toko), got %.0f", checkProd.Saldo)
	}

	// 4. Exchange Tukar Unit Langsung dari Rak Toko (exchange + IsReturToCompany=false):
	// Approve -> stok turun 4 -> 3; KirimKeDistributor (resi SJ-001) -> stok tetap 3; SelesaikanRetur -> stok balik 4!
	retSwap, err := retSvc.CreateRetur(service.ReturRequest{
		SalesID: saleRow.ID, QtyRetur: 1, ReturType: "exchange", IsReturToCompany: false,
		Reason: "Tukar unit baru langsung di toko", Location: "Toko Utama",
		UserID: &adminID, UserName: adminUser.Name, UserRole: "admin",
	})
	if err != nil {
		t.Fatalf("exchange swap gagal: %v", err)
	}
	database.First(&checkProd, prod.ID)
	if checkProd.Saldo != 3 {
		t.Fatalf("expected stok turun ke 3 setelah tukar guling unit rak, got %.0f", checkProd.Saldo)
	}
	// BOLA check KirimKeDistributor
	if _, err := retSvc.KirimKeDistributor(retSwap.ID, "SJ-ILEGAL", skSudirman); err == nil {
		t.Fatalf("expected BOLA error saat SK Sudirman kirim retur Toko Utama ke distributor")
	}
	shipped, err := retSvc.KirimKeDistributor(retSwap.ID, "SJ-DIST-001", adminActor)
	if err != nil || shipped.DistributorRef != "SJ-DIST-001" {
		t.Fatalf("KirimKeDistributor gagal: err=%v ref=%s", err, shipped.DistributorRef)
	}
	database.First(&checkProd, prod.ID)
	if checkProd.Saldo != 3 {
		t.Fatalf("expected stok tetap 3 saat unit rusak dikirim ke distributor, got %.0f", checkProd.Saldo)
	}
	if _, err := retSvc.SelesaikanRetur(retSwap.ID, adminActor); err != nil {
		t.Fatalf("SelesaikanRetur swap gagal: %v", err)
	}
	database.First(&checkProd, prod.ID)
	if checkProd.Saldo != 4 {
		t.Fatalf("expected stok kembali ke 4 setelah unit pengganti distributor tiba mengisi rak, got %.0f", checkProd.Saldo)
	}
}
