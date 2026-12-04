package http_test

import (
	"backend-cashier/db"
	"backend-cashier/domain"
	localHttp "backend-cashier/http"
	"backend-cashier/service"
	"encoding/json"
	"fmt"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/golang-jwt/jwt/v4"
	"github.com/joho/godotenv"
)

func makeDetailedTestJWT(userID, name, role, location string) string {
	claims := jwt.MapClaims{
		"user_id":  userID,
		"name":     name,
		"role":     role,
		"location": location,
		"exp":      time.Now().Add(time.Hour).Unix(),
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	signed, _ := token.SignedString(service.GetJWTSecret())
	return signed
}

func TestProductEditRequestWorkflowEndToEnd(t *testing.T) {
	_ = godotenv.Load("../.env")
	db.New()
	if db.Postgres.DB == nil {
		t.Skip("Database not available")
	}
	db.RegisterTableToMigrate(db.Postgres.DB)

	authSvc := service.NewAuthService(db.Postgres.DB)
	prodSvc := service.NewProductService(db.Postgres.DB)
	storageSvc := service.NewStorageService()
	handler := localHttp.NewProductHandler(prodSvc, storageSvc)

	app := fiber.New()
	app.Use("/api", localHttp.RequireAPIAuthMiddleware(authSvc))
	app.Put("/api/products/:id", localHttp.RequireRoles(authSvc, "superadmin", "admin"))
	app.Post("/api/products/edit-requests/:reqId/approve", localHttp.RequireRoles(authSvc, "superadmin", "admin"))
	app.Post("/api/products/edit-requests/:reqId/reject", localHttp.RequireRoles(authSvc, "superadmin", "admin"))
	handler.RegisterRoutes(app)

	// Ambil/buat Category, Brand, Supplier valid agar memenuhi FK constraint tabel products
	var cat domain.Category
	if err := db.Postgres.DB.First(&cat).Error; err != nil {
		cat = domain.Category{Name: "Test Cat"}
		if err := db.Postgres.DB.Create(&cat).Error; err != nil {
			t.Fatalf("gagal membuat kategori uji: %v", err)
		}
		t.Cleanup(func() { db.Postgres.DB.Unscoped().Delete(&cat) })
	}
	var brand domain.Brand
	if err := db.Postgres.DB.First(&brand).Error; err != nil {
		brand = domain.Brand{Name: "Test Brand"}
		if err := db.Postgres.DB.Create(&brand).Error; err != nil {
			t.Fatalf("gagal membuat brand uji: %v", err)
		}
		t.Cleanup(func() { db.Postgres.DB.Unscoped().Delete(&brand) })
	}
	var supplier domain.Supplier
	if err := db.Postgres.DB.First(&supplier).Error; err != nil {
		supplier = domain.Supplier{ID: "SUP-TEST-REQ", Name: "Test Supplier"}
		if err := db.Postgres.DB.Create(&supplier).Error; err != nil {
			t.Fatalf("gagal membuat supplier uji: %v", err)
		}
		t.Cleanup(func() { db.Postgres.DB.Unscoped().Delete(&supplier) })
	}

	// Siapkan produk uji terisolasi dan bersihkan setelah test selesai
	uniqueCode := fmt.Sprintf("TST-REQ-%d", time.Now().UnixNano()%1000000)
	prod := domain.Product{
		Kode:       uniqueCode,
		Nama:       `TV LED Uji Awal 32"`,
		Satuan:     "UNIT",
		Saldo:      10,
		HBeli:      1500000,
		HPokok:     1550000,
		HJual:      2000000,
		CategoryID: cat.ID,
		BrandID:    brand.ID,
		SupplierID: supplier.ID,
	}
	if err := db.Postgres.DB.Create(&prod).Error; err != nil {
		t.Fatalf("gagal membuat produk uji: %v", err)
	}
	t.Cleanup(func() {
		db.Postgres.DB.Unscoped().Where("product_id = ?", prod.ID).Delete(&domain.StockMovement{})
		db.Postgres.DB.Unscoped().Where("product_id = ?", prod.ID).Delete(&domain.ProductStock{})
		db.Postgres.DB.Unscoped().Where("product_id = ?", prod.ID).Delete(&domain.ProductEditRequest{})
		db.Postgres.DB.Unscoped().Delete(&domain.Product{}, prod.ID)
	})

	tokKasir := makeDetailedTestJWT("U-KASIR-1", "Siti Kasir", "kasir", "Toko Paye")
	tokSuperKasir := makeDetailedTestJWT("U-SK-1", "Andi SuperKasir", "super-kasir", "Toko Utama")
	tokAkuntan := makeDetailedTestJWT("U-AKT-1", "Rina Akuntan", "akuntan", "Toko Utama")
	tokAdmin := makeDetailedTestJWT("U-ADM-1", "Budi Admin", "admin", "Toko Utama")
	tokSuperAdmin := makeDetailedTestJWT("U-SA-1", "Bos SuperAdmin", "superadmin", "Toko Utama")

	doReq := func(method, path, token, body string) (int, map[string]interface{}) {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatalf("%s %s error: %v", method, path, err)
		}
		raw, _ := io.ReadAll(resp.Body)
		var parsed map[string]interface{}
		_ = json.Unmarshal(raw, &parsed)
		return resp.StatusCode, parsed
	}

	// 1. Role kasir / super-kasir / akuntan TIDAK boleh bypass lewat PUT /api/products/:id
	for _, tc := range []struct {
		name  string
		token string
	}{
		{"kasir", tokKasir},
		{"super-kasir", tokSuperKasir},
		{"akuntan", tokAkuntan},
	} {
		code, _ := doReq("PUT", fmt.Sprintf("/api/products/%d", prod.ID), tc.token, fmt.Sprintf(`{"kode":"%s","nama":"Bypass","h_jual":100}`, uniqueCode))
		if code != fiber.StatusForbidden {
			t.Fatalf("role %s seharusnya ditolak 403 saat PUT langsung, dapat %d", tc.name, code)
		}
	}

	// 1b. Kasir & Super-Kasir WAJIB mengisi alasan perubahan minimal 3 karakter (ditolak 400 jika kosong/terlalu pendek)
	for _, tc := range []struct {
		name   string
		token  string
		reason string
	}{
		{"kasir kosong", tokKasir, ""},
		{"kasir terlalu pendek", tokKasir, "ok"},
		{"super-kasir spasi", tokSuperKasir, "   "},
	} {
		badPayload := fmt.Sprintf(`{"kode":"%s","nama":"TV LED Uji Revisi 32\"","satuan":"UNIT","saldo":10,"h_beli":1500000,"h_pokok":1550000,"h_jual":2150000,"category_id":%d,"brand_id":%d,"supplier_id":"%s","reason":"%s"}`,
			uniqueCode, cat.ID, brand.ID, supplier.ID, tc.reason)
		code, resErr := doReq("POST", fmt.Sprintf("/api/products/%d/edit-requests", prod.ID), tc.token, badPayload)
		if code != fiber.StatusBadRequest {
			t.Fatalf("%s seharusnya ditolak 400 karena alasan wajib diisi, dapat %d: %v", tc.name, code, resErr)
		}
	}

	// 2. Kasir mengajukan edit -> 201 Pending, produk utama BELUM berubah
	payload1 := fmt.Sprintf(`{"kode":"%s","nama":"TV LED Uji Revisi 32\"","satuan":"UNIT","saldo":10,"h_beli":1500000,"h_pokok":1550000,"h_jual":2150000,"category_id":%d,"brand_id":%d,"supplier_id":"%s","reason":"Penyesuaian harga katalog baru"}`,
		uniqueCode, cat.ID, brand.ID, supplier.ID)
	code, res := doReq("POST", fmt.Sprintf("/api/products/%d/edit-requests", prod.ID), tokKasir, payload1)
	if code != fiber.StatusCreated {
		t.Fatalf("expected 201 for kasir edit request, got %d: %v", code, res)
	}
	if auto, _ := res["auto_approved"].(bool); auto {
		t.Fatalf("kasir tidak boleh auto_approved")
	}
	dataMap := res["data"].(map[string]interface{})
	req1ID := uint(dataMap["ID"].(float64))
	if dataMap["status"] != "Pending" {
		t.Fatalf("expected status Pending, got %v", dataMap["status"])
	}
	if dataMap["requested_by_name"] != "Siti Kasir" || dataMap["requested_by_role"] != "kasir" {
		t.Fatalf("identitas pengaju tidak sesuai: %v / %v", dataMap["requested_by_name"], dataMap["requested_by_role"])
	}
	changes := dataMap["changes"].([]interface{})
	if len(changes) != 2 {
		t.Fatalf("expected 2 field changes (Nama & Harga Jual), got %d: %v", len(changes), changes)
	}

	// Verifikasi produk asli masih belum berubah
	var prodCheck domain.Product
	db.Postgres.DB.First(&prodCheck, prod.ID)
	if prodCheck.HJual != 2000000 || prodCheck.Nama != `TV LED Uji Awal 32"` {
		t.Fatalf("produk tidak boleh berubah sebelum di-approve, malah jadi: %s / %.0f", prodCheck.Nama, prodCheck.HJual)
	}

	// 3. Kasir / Super-Kasir / Akuntan tidak boleh approve/reject request
	for _, tok := range []string{tokKasir, tokSuperKasir, tokAkuntan} {
		cApprove, _ := doReq("POST", fmt.Sprintf("/api/products/edit-requests/%d/approve", req1ID), tok, `{"review_note":"coba curang"}`)
		if cApprove != fiber.StatusForbidden {
			t.Fatalf("non-admin seharusnya ditolak 403 saat approve, dapat %d", cApprove)
		}
		cReject, _ := doReq("POST", fmt.Sprintf("/api/products/edit-requests/%d/reject", req1ID), tok, `{"review_note":"coba curang"}`)
		if cReject != fiber.StatusForbidden {
			t.Fatalf("non-admin seharusnya ditolak 403 saat reject, dapat %d", cReject)
		}
	}

	// 4. Admin menyetujui request kasir -> 200 Approved & produk ter-update!
	code, res = doReq("POST", fmt.Sprintf("/api/products/edit-requests/%d/approve", req1ID), tokAdmin, `{"review_note":"Harga sudah dicek sesuai nota supplier"}`)
	if code != fiber.StatusOK {
		t.Fatalf("expected 200 approve oleh admin, got %d: %v", code, res)
	}
	appData := res["data"].(map[string]interface{})
	if appData["status"] != "Approved" || appData["reviewed_by_name"] != "Budi Admin" || appData["reviewed_by_role"] != "admin" {
		t.Fatalf("data approval admin tidak lengkap: %v", appData)
	}
	db.Postgres.DB.First(&prodCheck, prod.ID)
	if prodCheck.HJual != 2150000 || prodCheck.Nama != `TV LED Uji Revisi 32"` {
		t.Fatalf("produk seharusnya sudah ter-update setelah approve, malah: %s / %.0f", prodCheck.Nama, prodCheck.HJual)
	}

	// Double-approve harus gagal 400
	code, _ = doReq("POST", fmt.Sprintf("/api/products/edit-requests/%d/approve", req1ID), tokSuperAdmin, `{}`)
	if code != fiber.StatusBadRequest {
		t.Fatalf("double approve seharusnya 400, dapat %d", code)
	}

	// 5. Super-Kasir ajukan edit -> Super Admin menolak -> produk tetap utuh
	payload2 := fmt.Sprintf(`{"kode":"%s","nama":"TV LED Uji Revisi 32\"","satuan":"UNIT","saldo":10,"h_beli":1500000,"h_pokok":1550000,"h_jual":1200000,"category_id":%d,"brand_id":%d,"supplier_id":"%s","reason":"Diskon dadakan"}`,
		uniqueCode, cat.ID, brand.ID, supplier.ID)
	code, res = doReq("POST", fmt.Sprintf("/api/products/%d/edit-requests", prod.ID), tokSuperKasir, payload2)
	if code != fiber.StatusCreated {
		t.Fatalf("expected 201 for super-kasir request, got %d: %v", code, res)
	}
	req2ID := uint(res["data"].(map[string]interface{})["ID"].(float64))

	code, res = doReq("POST", fmt.Sprintf("/api/products/edit-requests/%d/reject", req2ID), tokSuperAdmin, `{"review_note":"Harga di bawah modal, tidak disetujui"}`)
	if code != fiber.StatusOK {
		t.Fatalf("expected 200 reject oleh superadmin, got %d: %v", code, res)
	}
	rejData := res["data"].(map[string]interface{})
	if rejData["status"] != "Rejected" || rejData["reviewed_by_name"] != "Bos SuperAdmin" {
		t.Fatalf("data reject tidak sesuai: %v", rejData)
	}
	db.Postgres.DB.First(&prodCheck, prod.ID)
	if prodCheck.HJual != 2150000 {
		t.Fatalf("harga tidak boleh berubah saat ditolak, malah %.0f", prodCheck.HJual)
	}

	// 6. Super Admin mengajukan edit langsung -> Auto-Approve (200) & langsung diterapkan
	payload3 := fmt.Sprintf(`{"kode":"%s","nama":"TV LED Uji Revisi 32\"","satuan":"UNIT","saldo":15,"h_beli":1500000,"h_pokok":1550000,"h_jual":2250000,"category_id":%d,"brand_id":%d,"supplier_id":"%s","reason":"Update harga resmi pusat"}`,
		uniqueCode, cat.ID, brand.ID, supplier.ID)
	code, res = doReq("POST", fmt.Sprintf("/api/products/%d/edit-requests", prod.ID), tokSuperAdmin, payload3)
	if code != fiber.StatusOK {
		t.Fatalf("expected 200 auto-approve untuk superadmin, got %d: %v", code, res)
	}
	if auto, _ := res["auto_approved"].(bool); !auto {
		t.Fatalf("superadmin harus auto_approved=true")
	}
	saData := res["data"].(map[string]interface{})
	if saData["status"] != "Approved" || saData["is_auto_approved"] != true || saData["reviewed_by_name"] != "Bos SuperAdmin" {
		t.Fatalf("metadata auto-approve tidak sesuai: %v", saData)
	}
	db.Postgres.DB.First(&prodCheck, prod.ID)
	if prodCheck.HJual != 2250000 || prodCheck.Saldo != 15 {
		t.Fatalf("produk harus langsung berubah pada auto-approve, malah: saldo=%.0f hjual=%.0f", prodCheck.Saldo, prodCheck.HJual)
	}

	// 7. Akuntan buat request -> Kasir lain coba cancel (403) -> Akuntan sendiri cancel (200 Cancelled)
	payload4 := fmt.Sprintf(`{"kode":"%s","nama":"TV LED Uji Revisi 32\"","satuan":"PCS","saldo":15,"h_beli":1500000,"h_pokok":1550000,"h_jual":2250000,"category_id":%d,"brand_id":%d,"supplier_id":"%s","reason":"Salah klik satuan"}`,
		uniqueCode, cat.ID, brand.ID, supplier.ID)
	code, res = doReq("POST", fmt.Sprintf("/api/products/%d/edit-requests", prod.ID), tokAkuntan, payload4)
	if code != fiber.StatusCreated {
		t.Fatalf("expected 201 untuk akuntan, got %d: %v", code, res)
	}
	req4ID := uint(res["data"].(map[string]interface{})["ID"].(float64))

	code, _ = doReq("POST", fmt.Sprintf("/api/products/edit-requests/%d/cancel", req4ID), tokKasir, `{}`)
	if code != fiber.StatusForbidden {
		t.Fatalf("user lain non-admin tidak boleh membatalkan request milik akuntan, dapat %d", code)
	}
	code, res = doReq("POST", fmt.Sprintf("/api/products/edit-requests/%d/cancel", req4ID), tokAkuntan, `{}`)
	if code != fiber.StatusOK || res["data"].(map[string]interface{})["status"] != "Cancelled" {
		t.Fatalf("pemilik request seharusnya bisa membatalkan, dapat %d: %v", code, res)
	}

	// 8. Listing GET /api/products/edit-requests (memastikan tidak bentrok /:id & filter berfungsi)
	code, res = doReq("GET", fmt.Sprintf("/api/products/edit-requests?product_id=%d&limit=50", prod.ID), tokAdmin, "")
	if code != fiber.StatusOK {
		t.Fatalf("GET /api/products/edit-requests failed: %d %v", code, res)
	}
	list := res["data"].([]interface{})
	if len(list) != 4 {
		t.Fatalf("expected 4 request history untuk produk uji, dapat %d", len(list))
	}

	// Cek filter mine_only=true untuk kasir
	code, res = doReq("GET", fmt.Sprintf("/api/products/edit-requests?product_id=%d&mine_only=true", prod.ID), tokKasir, "")
	if code != fiber.StatusOK {
		t.Fatalf("GET mine_only failed: %d", code)
	}
	if len(res["data"].([]interface{})) != 1 {
		t.Fatalf("expected 1 request milik kasir, dapat %d", len(res["data"].([]interface{})))
	}
}

func TestProductLocationAndGlobalStockRules(t *testing.T) {
	_ = godotenv.Load("../.env")
	db.New()
	if db.Postgres.DB == nil {
		t.Skip("Database not available")
	}
	db.RegisterTableToMigrate(db.Postgres.DB)

	authSvc := service.NewAuthService(db.Postgres.DB)
	prodSvc := service.NewProductService(db.Postgres.DB)
	storageSvc := service.NewStorageService()
	handler := localHttp.NewProductHandler(prodSvc, storageSvc)

	app := fiber.New()
	app.Use("/api", localHttp.RequireAPIAuthMiddleware(authSvc))
	app.Post("/api/products/edit-requests/:reqId/approve", localHttp.RequireRoles(authSvc, "superadmin", "admin"))
	app.Post("/api/products/edit-requests/:reqId/reject", localHttp.RequireRoles(authSvc, "superadmin", "admin"))
	handler.RegisterRoutes(app)

	var cat domain.Category
	db.Postgres.DB.First(&cat)
	var brand domain.Brand
	db.Postgres.DB.First(&brand)
	var supplier domain.Supplier
	db.Postgres.DB.First(&supplier)

	uniqueCode := fmt.Sprintf("TST-LOC-%d", time.Now().UnixNano()%1000000)
	prod := domain.Product{
		Kode:       uniqueCode,
		Nama:       "Kulkas Uji Multi Lokasi",
		Satuan:     "UNIT",
		Saldo:      20, // Global awal = 20
		HBeli:      2000000,
		HPokok:     2100000,
		HJual:      2800000,
		CategoryID: cat.ID,
		BrandID:    brand.ID,
		SupplierID: supplier.ID,
	}
	if err := db.Postgres.DB.Create(&prod).Error; err != nil {
		t.Fatalf("gagal buat produk uji lokasi: %v", err)
	}
	// Seed stok awal beberapa toko & gudang
	initialLocs := map[string]float64{
		"Toko Utama":          5,
		"Toko Paye":           3,
		"Gudang BTN":          8,
		"Gudang Karangsokong": 4,
	}
	for loc, qty := range initialLocs {
		_ = db.Postgres.DB.Create(&domain.ProductStock{
			ProductID: prod.ID,
			Location:  loc,
			Saldo:     qty,
		}).Error
	}
	t.Cleanup(func() {
		db.Postgres.DB.Unscoped().Where("product_id = ?", prod.ID).Delete(&domain.StockMovement{})
		db.Postgres.DB.Unscoped().Where("product_id = ?", prod.ID).Delete(&domain.ProductStock{})
		db.Postgres.DB.Unscoped().Where("product_id = ?", prod.ID).Delete(&domain.ProductEditRequest{})
		db.Postgres.DB.Unscoped().Delete(&domain.Product{}, prod.ID)
	})

	tokSuperAdmin := makeDetailedTestJWT("U-SA-LOC", "Bos SuperAdmin", "superadmin", "Toko Utama")
	tokAdmin := makeDetailedTestJWT("U-ADM-LOC", "Budi Admin", "admin", "Toko Utama")
	tokKasirPaye := makeDetailedTestJWT("U-KSR-PAYE", "Siti Kasir Paye", "kasir", "Toko Paye")

	doReq := func(method, path, token, body string) (int, map[string]interface{}) {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatalf("%s %s error: %v", method, path, err)
		}
		raw, _ := io.ReadAll(resp.Body)
		var parsed map[string]interface{}
		_ = json.Unmarshal(raw, &parsed)
		return resp.StatusCode, parsed
	}

	getLocQty := func(loc string) float64 {
		var ps domain.ProductStock
		if err := db.Postgres.DB.Where("product_id = ? AND location = ?", prod.ID, loc).First(&ps).Error; err != nil {
			return 0
		}
		return ps.Saldo
	}

	getGlobalQty := func() float64 {
		var p domain.Product
		db.Postgres.DB.First(&p, prod.ID)
		return p.Saldo
	}

	// 1. ATURAN A: Update Stok Global saja (20 -> 35) -> stok per toko & gudang TIDAK boleh ikut berubah!
	bodyGlobalOnly := fmt.Sprintf(`{"kode":"%s","nama":"Kulkas Uji Multi Lokasi","satuan":"UNIT","saldo":35,"global_stock_manual":true,"h_beli":2000000,"h_pokok":2100000,"h_jual":2800000,"category_id":%d,"brand_id":%d,"supplier_id":"%s","reason":"Penyesuaian stok global"}`,
		uniqueCode, cat.ID, brand.ID, supplier.ID)
	code, res := doReq("POST", fmt.Sprintf("/api/products/%d/edit-requests", prod.ID), tokSuperAdmin, bodyGlobalOnly)
	if code != fiber.StatusOK {
		t.Fatalf("expected 200 auto-approve global update, got %d: %v", code, res)
	}
	if getGlobalQty() != 35 {
		t.Fatalf("expected global=35, got %.0f", getGlobalQty())
	}
	if getLocQty("Toko Utama") != 5 || getLocQty("Toko Paye") != 3 || getLocQty("Gudang BTN") != 8 {
		t.Fatalf("stok toko/gudang tidak boleh berubah saat global diupdate! Utama=%.0f Paye=%.0f BTN=%.0f",
			getLocQty("Toko Utama"), getLocQty("Toko Paye"), getLocQty("Gudang BTN"))
	}

	// 2. ATURAN B: Superadmin ubah stok di toko & gudang (Toko Utama 5->10 [+5], Gudang BTN 8->6 [-2], net +3)
	//    -> Global harus otomatis bertambah +3 (35 -> 38)!
	bodyMultiLoc := fmt.Sprintf(`{"kode":"%s","nama":"Kulkas Uji Multi Lokasi","satuan":"UNIT","saldo":38,"global_stock_manual":false,"location_stocks":{"Toko Utama":10,"Gudang BTN":6},"h_beli":2000000,"h_pokok":2100000,"h_jual":2800000,"category_id":%d,"brand_id":%d,"supplier_id":"%s","reason":"Transfer & koreksi stok cabang + gudang"}`,
		uniqueCode, cat.ID, brand.ID, supplier.ID)
	code, res = doReq("POST", fmt.Sprintf("/api/products/%d/edit-requests", prod.ID), tokSuperAdmin, bodyMultiLoc)
	if code != fiber.StatusOK {
		t.Fatalf("expected 200 superadmin multi-loc update, got %d: %v", code, res)
	}
	if getLocQty("Toko Utama") != 10 || getLocQty("Gudang BTN") != 6 {
		t.Fatalf("expected Utama=10 BTN=6, got Utama=%.0f BTN=%.0f", getLocQty("Toko Utama"), getLocQty("Gudang BTN"))
	}
	if getGlobalQty() != 38 {
		t.Fatalf("expected global auto-sync=38 (35 + 5 - 2), got %.0f", getGlobalQty())
	}

	// 3. ATURAN C (RBAC Lokasi): Kasir Toko Paye TIDAK boleh ubah Toko Sudirman atau Gudang Karangsokong (403)
	for _, forbiddenLoc := range []string{"Toko Sudirman", "Toko Utama", "Gudang Karangsokong", "Gudang BTN"} {
		bodyForbidden := fmt.Sprintf(`{"kode":"%s","nama":"Kulkas Uji Multi Lokasi","satuan":"UNIT","saldo":38,"global_stock_manual":false,"location_stocks":{"%s":99},"h_beli":2000000,"h_pokok":2100000,"h_jual":2800000,"category_id":%d,"brand_id":%d,"supplier_id":"%s"}`,
			uniqueCode, forbiddenLoc, cat.ID, brand.ID, supplier.ID)
		code, _ = doReq("POST", fmt.Sprintf("/api/products/%d/edit-requests", prod.ID), tokKasirPaye, bodyForbidden)
		if code != fiber.StatusForbidden {
			t.Fatalf("kasir Paye seharusnya ditolak 403 saat ubah '%s', malah dapat %d", forbiddenLoc, code)
		}
	}

	// 4. ATURAN D: Kasir Toko Paye mengajukan ubah Toko Paye (3 -> 9, +6) -> Pending (belum berubah), lalu Admin Approve -> Paye=9 & Global=38+6=44!
	bodyKasirPaye := fmt.Sprintf(`{"kode":"%s","nama":"Kulkas Uji Multi Lokasi","satuan":"UNIT","saldo":38,"global_stock_manual":false,"location_stocks":{"Toko Paye":9},"h_beli":2000000,"h_pokok":2100000,"h_jual":2800000,"category_id":%d,"brand_id":%d,"supplier_id":"%s","reason":"Barang tambahan masuk di Toko Paye"}`,
		uniqueCode, cat.ID, brand.ID, supplier.ID)
	code, res = doReq("POST", fmt.Sprintf("/api/products/%d/edit-requests", prod.ID), tokKasirPaye, bodyKasirPaye)
	if code != fiber.StatusCreated {
		t.Fatalf("expected 201 pending untuk kasir Paye, got %d: %v", code, res)
	}
	reqPayeID := uint(res["data"].(map[string]interface{})["ID"].(float64))

	// Sebelum di-approve: Toko Paye tetap 3, Global tetap 38
	if getLocQty("Toko Paye") != 3 || getGlobalQty() != 38 {
		t.Fatalf("stok tidak boleh berubah sebelum approval! Paye=%.0f Global=%.0f", getLocQty("Toko Paye"), getGlobalQty())
	}

	// Admin Approve -> Toko Paye jadi 9, Global otomatis jadi 38 + 6 = 44!
	code, res = doReq("POST", fmt.Sprintf("/api/products/edit-requests/%d/approve", reqPayeID), tokAdmin, `{"review_note":"Dicek fisik sesuai"}`)
	if code != fiber.StatusOK {
		t.Fatalf("expected 200 approve request kasir Paye, got %d: %v", code, res)
	}
	if getLocQty("Toko Paye") != 9 || getGlobalQty() != 44 {
		t.Fatalf("setelah approve seharusnya Paye=9 & Global=44, malah Paye=%.0f Global=%.0f", getLocQty("Toko Paye"), getGlobalQty())
	}

	// 5. ATURAN E: Kasir Toko Paye mengajukan ubah Stok Global saja (44 -> 50) -> disetujui Admin -> Global=50, Toko Paye TETAP 9!
	bodyKasirGlobal := fmt.Sprintf(`{"kode":"%s","nama":"Kulkas Uji Multi Lokasi","satuan":"UNIT","saldo":50,"global_stock_manual":true,"h_beli":2000000,"h_pokok":2100000,"h_jual":2800000,"category_id":%d,"brand_id":%d,"supplier_id":"%s","reason":"Koreksi stok global"}`,
		uniqueCode, cat.ID, brand.ID, supplier.ID)
	code, res = doReq("POST", fmt.Sprintf("/api/products/%d/edit-requests", prod.ID), tokKasirPaye, bodyKasirGlobal)
	if code != fiber.StatusCreated {
		t.Fatalf("expected 201 kasir ubah global, got %d: %v", code, res)
	}
	reqGlobalID := uint(res["data"].(map[string]interface{})["ID"].(float64))
	code, _ = doReq("POST", fmt.Sprintf("/api/products/edit-requests/%d/approve", reqGlobalID), tokAdmin, `{}`)
	if code != fiber.StatusOK {
		t.Fatalf("expected 200 approve kasir global, got %d", code)
	}
	if getGlobalQty() != 50 || getLocQty("Toko Paye") != 9 {
		t.Fatalf("ubah global tidak boleh mengubah toko! Global=%.0f Paye=%.0f", getGlobalQty(), getLocQty("Toko Paye"))
	}

	// Verifikasi riwayat StockMovement tercatat untuk perubahan lokasi (Toko Utama, Gudang BTN, Toko Paye)
	var movCount int64
	db.Postgres.DB.Model(&domain.StockMovement{}).Where("product_id = ? AND movement_type = ?", prod.ID, "MANUAL_EDIT").Count(&movCount)
	if movCount != 3 {
		t.Fatalf("expected 3 stock_movements MANUAL_EDIT, got %d", movCount)
	}
}
