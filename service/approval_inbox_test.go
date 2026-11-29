package service_test

import (
	"backend-cashier/db"
	"backend-cashier/domain"
	"backend-cashier/service"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/joho/godotenv"
	"gorm.io/gorm"
)

func setupApprovalTestEnv(t *testing.T) (*gorm.DB, *service.TransactionService, service.ReturService) {
	t.Helper()
	_ = godotenv.Load("../.env")
	db.New()
	if db.Postgres.DB == nil {
		t.Skip("Database tidak tersedia, melewatkan integration test")
	}
	db.RegisterTableToMigrate(db.Postgres.DB)
	accSvc := service.NewAccountingService(db.Postgres.DB)
	trxSvc := service.NewTransactionService(db.Postgres.DB, accSvc)
	retSvc := service.NewReturService(db.Postgres.DB)
	return db.Postgres.DB, trxSvc, retSvc
}

func createApprovalTestProduct(t *testing.T, database *gorm.DB, location string, initialQty float64) domain.Product {
	t.Helper()
	var supplier domain.Supplier
	database.FirstOrCreate(&supplier, domain.Supplier{ID: "SUPP-APP-TEST", Name: "Supplier Approval Test"})
	var category domain.Category
	database.FirstOrCreate(&category, domain.Category{Name: "Category Approval Test"})
	var brand domain.Brand
	database.FirstOrCreate(&brand, domain.Brand{Name: "Brand Approval Test"})

	code := fmt.Sprintf("APP-%d", time.Now().UnixNano())
	prod := domain.Product{
		Kode:       code,
		Nama:       "Produk Uji Approval " + code,
		Satuan:     "PCS",
		Saldo:      initialQty,
		HBeli:      100000,
		HJual:      150000,
		SupplierID: supplier.ID,
		CategoryID: category.ID,
		BrandID:    brand.ID,
	}
	if err := database.Create(&prod).Error; err != nil {
		t.Fatalf("gagal membuat produk uji: %v", err)
	}
	stock := domain.ProductStock{
		ProductID: prod.ID,
		Location:  location,
		Saldo:     initialQty,
	}
	if err := database.Create(&stock).Error; err != nil {
		t.Fatalf("gagal membuat product_stock uji: %v", err)
	}
	return prod
}

func cleanupApprovalTestProduct(database *gorm.DB, prodID uint) {
	var retIDs []uint
	database.Unscoped().Model(&domain.Retur{}).Where("product_id = ?", prodID).Pluck("id", &retIDs)
	for _, rid := range retIDs {
		var je domain.JournalEntry
		if err := database.Where("entry_number = ?", fmt.Sprintf("JV-RETUR-%d", rid)).First(&je).Error; err == nil {
			database.Unscoped().Where("journal_entry_id = ?", je.ID).Delete(&domain.JournalItem{})
			database.Unscoped().Delete(&je)
		}
	}
	database.Unscoped().Where("product_id = ?", prodID).Delete(&domain.Retur{})
	database.Unscoped().Where("product_id = ?", prodID).Delete(&domain.StockMovement{})
	database.Unscoped().Where("product_id = ?", prodID).Delete(&domain.ProductStock{})
	var saleIDs []uint
	database.Unscoped().Model(&domain.Sales{}).Where("product_id = ?", prodID).Pluck("id", &saleIDs)
	if len(saleIDs) > 0 {
		database.Unscoped().Where("sales_id IN ?", saleIDs).Delete(&domain.PaymentMethod{})
	}
	database.Unscoped().Where("product_id = ?", prodID).Delete(&domain.Sales{})
	database.Unscoped().Delete(&domain.Product{}, prodID)
}

func TestSalesDeleteApprovalWorkflow(t *testing.T) {
	database, trxSvc, _ := setupApprovalTestEnv(t)

	// Siapkan user uji untuk kasir, super-kasir, admin, superadmin, akuntan
	kasirUser := domain.User{ID: "U-APP-KSR-SDR", Username: "u_app_ksr_sdr", Name: "Kasir Sudirman", Role: "kasir", Location: "Toko Sudirman"}
	database.FirstOrCreate(&kasirUser, domain.User{ID: kasirUser.ID})

	prod := createApprovalTestProduct(t, database, "Toko Sudirman", 10)
	defer cleanupApprovalTestProduct(database, prod.ID)

	// 1. Buat penjualan qty 2 di Toko Sudirman -> stok turun 10 -> 8
	saleResp, err := trxSvc.CreateSales(domain.CreateTransactionRequest{
		MemberName:    "Pelanggan Uji Delete",
		UserID:        kasirUser.ID,
		Location:      "Toko Sudirman",
		PaymentMethod: "Tunai",
		AmountPaid:    300000,
		Items: []domain.SalesItemRequest{
			{ProductSearch: prod.Kode, Qty: 2, Price: 150000},
		},
	})
	if err != nil {
		t.Fatalf("CreateSales gagal: %v", err)
	}
	defer func() {
		database.Unscoped().Where("invoice = ?", saleResp.Invoice).Delete(&domain.SalesDeleteRequest{})
	}()

	var checkProd domain.Product
	database.First(&checkProd, prod.ID)
	if checkProd.Saldo != 8 {
		t.Fatalf("expected saldo global 8 setelah jual 2, got %.0f", checkProd.Saldo)
	}

	kasirSudirman := domain.EditRequestActor{UserID: kasirUser.ID, Name: "Kasir Sudirman", Role: "kasir", Location: "Toko Sudirman"}
	kasirPaye := domain.EditRequestActor{UserID: "U-APP-KSR-PAY", Name: "Kasir Paye", Role: "kasir", Location: "Toko Paye"}
	superKasirSudirman := domain.EditRequestActor{UserID: "U-APP-SK-SDR", Name: "Super Kasir Sudirman", Role: "super-kasir", Location: "Toko Sudirman"}
	akuntan := domain.EditRequestActor{UserID: "U-APP-AKT", Name: "Akuntan", Role: "akuntan", Location: "Toko Utama"}
	admin := domain.EditRequestActor{UserID: "U-APP-ADM", Name: "Admin Pusat", Role: "admin", Location: "Toko Utama"}
	superAdmin := domain.EditRequestActor{UserID: "U-APP-SA", Name: "Super Admin", Role: "superadmin", Location: "Toko Utama"}

	// 2. Akuntan ditolak
	if _, err := trxSvc.CreateSalesDeleteRequest(saleResp.Invoice, "coba hapus akuntan", akuntan); err == nil {
		t.Fatalf("expected error saat akuntan mengajukan hapus penjualan")
	}

	// 3. Kasir cabang lain (Toko Paye) ditolak (BOLA Prevention)
	if _, err := trxSvc.CreateSalesDeleteRequest(saleResp.Invoice, "coba hapus cabang lain", kasirPaye); err == nil {
		t.Fatalf("expected BOLA error saat kasir cabang lain mengajukan hapus penjualan")
	}

	// 4. Kasir Toko Sudirman mengajukan hapus -> Status Pending, nota BELUM terhapus, stok BELUM kembali
	req1, err := trxSvc.CreateSalesDeleteRequest(saleResp.Invoice, "Double input oleh kasir", kasirSudirman)
	if err != nil {
		t.Fatalf("kasir gagal mengajukan hapus penjualan: %v", err)
	}
	if req1.Status != "Pending" || req1.IsAutoApproved {
		t.Fatalf("expected Pending & IsAutoApproved=false, got status=%s auto=%v", req1.Status, req1.IsAutoApproved)
	}

	var salesCount int64
	database.Model(&domain.Sales{}).Where("invoice = ?", saleResp.Invoice).Count(&salesCount)
	if salesCount != 1 {
		t.Fatalf("expected nota tetap ada (count=1) selama status Pending, got %d", salesCount)
	}

	// 5. Anti-duplikasi: Super-Kasir tidak boleh buat Pending ganda untuk invoice yang sama
	if _, err := trxSvc.CreateSalesDeleteRequest(saleResp.Invoice, "Pengajuan duplikat", superKasirSudirman); err == nil {
		t.Fatalf("expected error anti-duplikasi untuk invoice yang sudah Pending")
	}

	// 6. Kasir / Super-Kasir tidak boleh approve sendiri
	if _, err := trxSvc.ApproveSalesDeleteRequest(req1.ID, "self approve", superKasirSudirman); err == nil {
		t.Fatalf("expected error saat super-kasir mencoba approve penghapusan")
	}

	// 7. Admin menolak pengajuan -> Status Rejected, nota & stok tetap utuh
	rejected, err := trxSvc.RejectSalesDeleteRequest(req1.ID, "Transaksi valid, jangan dihapus", admin)
	if err != nil {
		t.Fatalf("admin gagal reject: %v", err)
	}
	if rejected.Status != "Rejected" || rejected.ReviewedByName != admin.Name {
		t.Fatalf("expected Rejected oleh %s, got status=%s reviewer=%s", admin.Name, rejected.Status, rejected.ReviewedByName)
	}
	database.Model(&domain.Sales{}).Where("invoice = ?", saleResp.Invoice).Count(&salesCount)
	if salesCount != 1 {
		t.Fatalf("expected nota tetap utuh setelah Rejected, got %d", salesCount)
	}

	// 8. Super-Kasir mengajukan ulang -> berhasil Pending
	req2, err := trxSvc.CreateSalesDeleteRequest(saleResp.Invoice, "Customer resmi membatalkan pesanan", superKasirSudirman)
	if err != nil {
		t.Fatalf("super-kasir gagal mengajukan hapus ulang: %v", err)
	}
	if req2.Status != "Pending" {
		t.Fatalf("expected Pending, got %s", req2.Status)
	}

	// Cek summary inbox
	sum, err := trxSvc.GetPendingApprovalSummary(superAdmin)
	if err != nil || sum.SalesDeletePending < 1 {
		t.Fatalf("expected SalesDeletePending >= 1, got %+v err=%v", sum, err)
	}

	// 9. Super Admin menyetujui -> Status Approved, nota TERHAPUS, stok global & lokasi kembali 10
	approved, err := trxSvc.ApproveSalesDeleteRequest(req2.ID, "Disetujui setelah verifikasi CCTV", superAdmin)
	if err != nil {
		t.Fatalf("superadmin gagal approve: %v", err)
	}
	if approved.Status != "Approved" || approved.ReviewedByName != superAdmin.Name {
		t.Fatalf("expected Approved oleh %s, got status=%s", superAdmin.Name, approved.Status)
	}

	database.Model(&domain.Sales{}).Where("invoice = ?", saleResp.Invoice).Count(&salesCount)
	if salesCount != 0 {
		t.Fatalf("expected nota terhapus (count=0) setelah Approved, got %d", salesCount)
	}

	database.First(&checkProd, prod.ID)
	if checkProd.Saldo != 10 {
		t.Fatalf("expected saldo global kembali ke 10 setelah Approved, got %.0f", checkProd.Saldo)
	}
	var locStock domain.ProductStock
	database.Where("product_id = ? AND location = ?", prod.ID, "Toko Sudirman").First(&locStock)
	if locStock.Saldo != 10 {
		t.Fatalf("expected saldo Toko Sudirman kembali ke 10 setelah Approved, got %.0f", locStock.Saldo)
	}

	// 10. Admin hapus langsung -> Auto-Approve (langsung terhapus & rollback stok)
	saleResp2, err := trxSvc.CreateSales(domain.CreateTransactionRequest{
		MemberName:    "Pelanggan Uji AutoApprove",
		UserID:        kasirUser.ID,
		Location:      "Toko Sudirman",
		PaymentMethod: "Tunai",
		AmountPaid:    150000,
		Items: []domain.SalesItemRequest{
			{ProductSearch: prod.Kode, Qty: 1, Price: 150000},
		},
	})
	if err != nil {
		t.Fatalf("CreateSales #2 gagal: %v", err)
	}
	defer func() {
		database.Unscoped().Where("invoice = ?", saleResp2.Invoice).Delete(&domain.SalesDeleteRequest{})
	}()

	autoReq, err := trxSvc.CreateSalesDeleteRequest(saleResp2.Invoice, "Koreksi langsung admin", admin)
	if err != nil {
		t.Fatalf("admin auto-approve delete gagal: %v", err)
	}
	if autoReq.Status != "Approved" || !autoReq.IsAutoApproved {
		t.Fatalf("expected auto-approved untuk admin, got status=%s auto=%v", autoReq.Status, autoReq.IsAutoApproved)
	}
	database.First(&checkProd, prod.ID)
	if checkProd.Saldo != 10 {
		t.Fatalf("expected saldo global kembali 10 setelah admin auto-approve, got %.0f", checkProd.Saldo)
	}
}

func TestReturApprovalWorkflow(t *testing.T) {
	database, trxSvc, retSvc := setupApprovalTestEnv(t)

	kasirPayeUser := domain.User{ID: "U-RET-KSR-PAY", Username: "u_ret_ksr_pay", Name: "Kasir Paye", Role: "kasir", Location: "Toko Paye"}
	database.FirstOrCreate(&kasirPayeUser, domain.User{ID: kasirPayeUser.ID})
	skPayeUser := domain.User{ID: "U-RET-SK-PAY", Username: "u_ret_sk_pay", Name: "Super Kasir Paye", Role: "super-kasir", Location: "Toko Paye"}
	database.FirstOrCreate(&skPayeUser, domain.User{ID: skPayeUser.ID})
	adminUser := domain.User{ID: "U-RET-ADM", Username: "u_ret_adm", Name: "Admin Toko", Role: "admin", Location: "Toko Utama"}
	database.FirstOrCreate(&adminUser, domain.User{ID: adminUser.ID})

	prod := createApprovalTestProduct(t, database, "Toko Paye", 10)
	defer cleanupApprovalTestProduct(database, prod.ID)

	// 1. Buat penjualan qty 3 di Toko Paye -> stok turun 10 -> 7
	saleResp, err := trxSvc.CreateSales(domain.CreateTransactionRequest{
		MemberName:    "Pelanggan Uji Retur",
		UserID:        kasirPayeUser.ID,
		Location:      "Toko Paye",
		PaymentMethod: "Tunai",
		AmountPaid:    450000,
		Items: []domain.SalesItemRequest{
			{ProductSearch: prod.Kode, Qty: 3, Price: 150000},
		},
	})
	if err != nil {
		t.Fatalf("CreateSales retur test gagal: %v", err)
	}

	var saleRow domain.Sales
	if err := database.Where("invoice = ?", saleResp.Invoice).First(&saleRow).Error; err != nil {
		t.Fatalf("gagal mengambil row sales: %v", err)
	}

	kasirID := kasirPayeUser.ID
	skID := "U-RET-SK-PAY"
	adminID := "U-RET-ADM"
	adminActor := domain.EditRequestActor{UserID: adminID, Name: "Admin Toko", Role: "admin", Location: "Toko Utama"}
	superAdminActor := domain.EditRequestActor{UserID: "U-RET-SA", Name: "Super Admin", Role: "superadmin", Location: "Toko Utama"}
	kasirActor := domain.EditRequestActor{UserID: kasirID, Name: "Kasir Paye", Role: "kasir", Location: "Toko Paye"}

	// 2. Akuntan ditolak mengajukan retur
	if _, err := retSvc.CreateRetur(service.ReturRequest{
		SalesID:  saleRow.ID,
		QtyRetur: 1,
		Reason:   "Akuntan coba retur",
		UserRole: "akuntan",
	}); err == nil {
		t.Fatalf("expected error saat akuntan mengajukan retur")
	}

	// 3. Kasir cabang lain (Toko Sudirman) ditolak (BOLA)
	if _, err := retSvc.CreateRetur(service.ReturRequest{
		SalesID:  saleRow.ID,
		QtyRetur: 1,
		Reason:   "Cabang lain coba retur",
		Location: "Toko Sudirman",
		UserID:   &kasirID,
		UserName: "Kasir Sudirman",
		UserRole: "kasir",
	}); err == nil {
		t.Fatalf("expected BOLA error saat kasir cabang lain mengajukan retur")
	}

	// 4. Kasir Toko Paye mengajukan retur qty 2 -> Pending, stok & sale.is_returs BELUM berubah!
	ret1, err := retSvc.CreateRetur(service.ReturRequest{
		SalesID:          saleRow.ID,
		QtyRetur:         2,
		Reason:           "Barang penyok saat diterima",
		Location:         "Toko Paye",
		IsReturToCompany: false,
		UserID:           &kasirID,
		UserName:         "Kasir Paye",
		UserRole:         "kasir",
	})
	if err != nil {
		t.Fatalf("kasir gagal mengajukan retur: %v", err)
	}
	if ret1.ApprovalStatus != "Pending" || ret1.Status != "Menunggu Approval" || ret1.IsRetur {
		t.Fatalf("expected Pending/Menunggu Approval/IsRetur=false, got approval=%s status=%s is_retur=%v", ret1.ApprovalStatus, ret1.Status, ret1.IsRetur)
	}

	var prodCheck domain.Product
	database.First(&prodCheck, prod.ID)
	if prodCheck.Saldo != 7 {
		t.Fatalf("expected saldo masih 7 selama retur Pending, got %.0f", prodCheck.Saldo)
	}
	database.First(&saleRow, saleRow.ID)
	if saleRow.IsReturs {
		t.Fatalf("expected sale.is_returs masih false selama retur Pending")
	}

	// 5. Kasir mencoba approve sendiri -> DITOLAK
	if _, err := retSvc.ApproveRetur(ret1.ID, "self approve", kasirActor); err == nil {
		t.Fatalf("expected error saat kasir mencoba approve retur")
	}

	// 6. Admin menolak retur -> Rejected, stok tetap 7 & sale.is_returs tetap false
	rejRet, err := retSvc.RejectRetur(ret1.ID, "Segel garansi sudah rusak", adminActor)
	if err != nil {
		t.Fatalf("admin gagal reject retur: %v", err)
	}
	if rejRet.ApprovalStatus != "Rejected" || rejRet.Status != "Retur Ditolak" {
		t.Fatalf("expected Rejected/Retur Ditolak, got %s/%s", rejRet.ApprovalStatus, rejRet.Status)
	}
	database.First(&prodCheck, prod.ID)
	if prodCheck.Saldo != 7 {
		t.Fatalf("expected saldo tetap 7 setelah retur ditolak, got %.0f", prodCheck.Saldo)
	}

	// 7. Super-Kasir mengajukan retur qty 2 -> Pending -> Super Admin Approve -> stok 7 + 2 = 9 & sale.is_returs = true
	ret2, err := retSvc.CreateRetur(service.ReturRequest{
		SalesID:          saleRow.ID,
		QtyRetur:         2,
		Reason:           "Retur terverifikasi dengan nota fisik",
		Location:         "Toko Paye",
		IsReturToCompany: false,
		UserID:           &skID,
		UserName:         "Super Kasir Paye",
		UserRole:         "super-kasir",
	})
	if err != nil {
		t.Fatalf("super-kasir gagal mengajukan retur: %v", err)
	}
	if ret2.ApprovalStatus != "Pending" {
		t.Fatalf("expected Pending untuk super-kasir, got %s", ret2.ApprovalStatus)
	}

	appRet, err := retSvc.ApproveRetur(ret2.ID, "Disetujui, barang masuk kembali ke toko", superAdminActor)
	if err != nil {
		t.Fatalf("superadmin gagal approve retur: %v", err)
	}
	if appRet.ApprovalStatus != "Approved" || appRet.Status != "Retur Sukses" || !appRet.IsRetur {
		t.Fatalf("expected Approved/Retur Sukses/IsRetur=true, got %s/%s/%v", appRet.ApprovalStatus, appRet.Status, appRet.IsRetur)
	}

	database.First(&prodCheck, prod.ID)
	if prodCheck.Saldo != 9 {
		t.Fatalf("expected saldo naik ke 9 setelah retur disetujui, got %.0f", prodCheck.Saldo)
	}
	database.First(&saleRow, saleRow.ID)
	if saleRow.IsReturs || saleRow.Qty != 1 || saleRow.ReturnedQty != 2 {
		t.Fatalf("expected partial retur: is_returs=false, qty=1, returned_qty=2; got is_returs=%v qty=%.0f returned_qty=%.0f", saleRow.IsReturs, saleRow.Qty, saleRow.ReturnedQty)
	}

	// 8. Direct Retur oleh Super-Kasir -> Pending (stok masih 9) -> Admin Approve (stok 9 - 1 = 8)
	dirRet, err := retSvc.CreateDirectRetur(service.DirectReturRequest{
		ProductID: prod.ID,
		QtyRetur:  1,
		Reason:    "Cacat pabrik dari gudang toko",
		Location:  "Toko Paye",
		UserID:    &skID,
		UserName:  "Super Kasir Paye",
		UserRole:  "super-kasir",
	})
	if err != nil {
		t.Fatalf("super-kasir gagal mengajukan direct retur: %v", err)
	}
	if dirRet.ApprovalStatus != "Pending" || dirRet.Status != "Menunggu Approval" {
		t.Fatalf("expected Pending untuk direct retur super-kasir, got %s/%s", dirRet.ApprovalStatus, dirRet.Status)
	}
	database.First(&prodCheck, prod.ID)
	if prodCheck.Saldo != 9 {
		t.Fatalf("expected saldo masih 9 selama direct retur Pending, got %.0f", prodCheck.Saldo)
	}

	appDirRet, err := retSvc.ApproveRetur(dirRet.ID, "Kirim ke distributor resmi", adminActor)
	if err != nil {
		t.Fatalf("admin gagal approve direct retur: %v", err)
	}
	if appDirRet.ApprovalStatus != "Approved" || appDirRet.Status != "Retur ke Distributor" {
		t.Fatalf("expected Approved/Retur ke Distributor, got %s/%s", appDirRet.ApprovalStatus, appDirRet.Status)
	}
	database.First(&prodCheck, prod.ID)
	if prodCheck.Saldo != 8 {
		t.Fatalf("expected saldo turun ke 8 setelah direct retur disetujui, got %.0f", prodCheck.Saldo)
	}

	// 9. Direct Retur oleh Admin -> Auto-Approved langsung potong stok 8 -> 7
	autoDirRet, err := retSvc.CreateDirectRetur(service.DirectReturRequest{
		ProductID: prod.ID,
		QtyRetur:  1,
		Reason:    "Klaim garansi langsung oleh Admin",
		Location:  "Toko Paye",
		UserID:    &adminID,
		UserName:  "Admin Toko",
		UserRole:  "admin",
	})
	if err != nil {
		t.Fatalf("admin gagal direct retur auto-approve: %v", err)
	}
	if autoDirRet.ApprovalStatus != "Approved" || !autoDirRet.IsAutoApproved || !strings.EqualFold(autoDirRet.Status, "Retur ke Distributor") {
		t.Fatalf("expected auto-approved Retur ke Distributor, got %s auto=%v status=%s", autoDirRet.ApprovalStatus, autoDirRet.IsAutoApproved, autoDirRet.Status)
	}
	database.First(&prodCheck, prod.ID)
	if prodCheck.Saldo != 7 {
		t.Fatalf("expected saldo turun ke 7 setelah admin auto-approve direct retur, got %.0f", prodCheck.Saldo)
	}
}
