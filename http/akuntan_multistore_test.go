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
	"net/url"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/joho/godotenv"
)

func TestAkuntanMultiStoreSalesAndExpenses(t *testing.T) {
	_ = godotenv.Load("../.env")
	db.New()
	if db.Postgres.DB == nil {
		t.Skip("Database not available")
	}
	db.RegisterTableToMigrate(db.Postgres.DB)

	authSvc := service.NewAuthService(db.Postgres.DB)
	accSvc := service.NewAccountingService(db.Postgres.DB)
	trxSvc := service.NewTransactionService(db.Postgres.DB, accSvc)
	expSvc := service.NewExpenseService(db.Postgres.DB, accSvc)

	trxHandler := localHttp.NewTransactionHandler(trxSvc, authSvc)
	expHandler := localHttp.NewExpenseHandler(expSvc, authSvc)

	app := fiber.New()
	app.Use("/api", localHttp.RequireAPIAuthMiddleware(authSvc))
	trxHandler.RegisterRoutes(app)
	expHandler.RegisterRoutes(app)

	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	tag := "AKT-MULTI-" + suffix

	// Pastikan ada user & product valid untuk FK
	var user domain.User
	if err := db.Postgres.DB.First(&user).Error; err != nil {
		user = domain.User{ID: "U-AKT-TEST-" + suffix, Name: "Test User", Username: "u_akt_" + suffix, Password: "x", Role: "superadmin", Location: "Toko Utama"}
		if err := db.Postgres.DB.Create(&user).Error; err != nil {
			t.Fatalf("gagal membuat user uji: %v", err)
		}
		t.Cleanup(func() { db.Postgres.DB.Unscoped().Delete(&user) })
	}

	var product domain.Product
	if err := db.Postgres.DB.First(&product).Error; err != nil {
		t.Skip("Tidak ada produk di database uji")
	}

	stores := []string{"Toko Utama", "Toko Sudirman", "Toko Paye"}
	var createdSales []domain.Sales
	var createdExpenses []domain.Expense

	for i, loc := range stores {
		inv := fmt.Sprintf("INV-%s-%d", tag, i+1)
		sale := domain.Sales{
			Invoice:    inv,
			ProductID:  product.ID,
			UserID:     user.ID,
			MemberName: tag,
			Qty:        1,
			HJual:      100000,
			TotalNetto: 100000,
			AmountPaid: 100000,
			Status:     "Lunas",
			Location:   loc,
		}
		if err := db.Postgres.DB.Create(&sale).Error; err != nil {
			t.Fatalf("gagal membuat sales uji (%s): %v", loc, err)
		}
		createdSales = append(createdSales, sale)

		exp := domain.Expense{
			Nota:      fmt.Sprintf("EXP-%s-%d", tag, i+1),
			Kategori:  "Operasional",
			Deskripsi: fmt.Sprintf("%s %s", tag, loc),
			Total:     50000,
			Tanggal:   time.Now(),
			UserID:    user.ID,
			Location:  loc,
		}
		if err := db.Postgres.DB.Create(&exp).Error; err != nil {
			t.Fatalf("gagal membuat expense uji (%s): %v", loc, err)
		}
		createdExpenses = append(createdExpenses, exp)
	}

	t.Cleanup(func() {
		for _, s := range createdSales {
			db.Postgres.DB.Unscoped().Delete(&s)
		}
		for _, e := range createdExpenses {
			db.Postgres.DB.Unscoped().Delete(&e)
		}
	})

	// Akuntan sengaja diberi location = "Toko Paye" di JWT untuk memastikan tidak terkunci ke 1 toko
	tokAkuntan := makeDetailedTestJWT("U-AKT-MULTI", "Rina Akuntan", "akuntan", "Toko Paye")
	// Kasir cabang di Toko Sudirman harus tetap terkunci ke Toko Sudirman
	tokKasirSudirman := makeDetailedTestJWT("U-KSR-SUD", "Budi Kasir", "kasir", "Toko Sudirman")

	getSalesCountByLocation := func(token, locParam, userLocParam string) (int, map[string]bool) {
		q := url.Values{}
		q.Set("search", tag)
		q.Set("page", "1")
		q.Set("limit", "50")
		if locParam != "" {
			q.Set("location", locParam)
		}
		if userLocParam != "" {
			q.Set("user_location", userLocParam)
		}
		req := httptest.NewRequest("GET", "/api/sales?"+q.Encode(), nil)
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatalf("GET /api/sales gagal: %v", err)
		}
		body, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != 200 {
			t.Fatalf("GET /api/sales expected 200, got %d: %s", resp.StatusCode, string(body))
		}
		var parsed struct {
			Data []domain.SalesTransactionGroup `json:"data"`
		}
		if err := json.Unmarshal(body, &parsed); err != nil {
			t.Fatalf("unmarshal /api/sales gagal: %v", err)
		}
		locs := map[string]bool{}
		for _, g := range parsed.Data {
			locs[g.Location] = true
		}
		return len(parsed.Data), locs
	}

	getExpenseCountByLocation := func(token, locParam string) (int, map[string]bool) {
		q := url.Values{}
		q.Set("search", tag)
		q.Set("page", "1")
		q.Set("limit", "50")
		if locParam != "" {
			q.Set("location", locParam)
		}
		req := httptest.NewRequest("GET", "/api/expenses?"+q.Encode(), nil)
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatalf("GET /api/expenses gagal: %v", err)
		}
		body, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != 200 {
			t.Fatalf("GET /api/expenses expected 200, got %d: %s", resp.StatusCode, string(body))
		}
		var parsed struct {
			Data []domain.Expense `json:"data"`
		}
		if err := json.Unmarshal(body, &parsed); err != nil {
			t.Fatalf("unmarshal /api/expenses gagal: %v", err)
		}
		locs := map[string]bool{}
		for _, e := range parsed.Data {
			locs[e.Location] = true
		}
		return len(parsed.Data), locs
	}

	// 1. Akuntan melihat SEMUA TOKO (ketiganya) pada Riwayat Transaksi (termasuk meski query mengirim user_location=Toko Paye)
	cnt, locs := getSalesCountByLocation(tokAkuntan, "Semua Toko", "Toko Paye")
	if cnt != 3 || !locs["Toko Utama"] || !locs["Toko Sudirman"] || !locs["Toko Paye"] {
		t.Fatalf("Akuntan harus melihat ketiga toko di /api/sales (Semua Toko), got count=%d locs=%v", cnt, locs)
	}

	// 2. Akuntan memfilter masing-masing toko satu per satu di Riwayat Transaksi
	for _, store := range stores {
		c, ls := getSalesCountByLocation(tokAkuntan, store, "")
		if c != 1 || !ls[store] {
			t.Fatalf("Akuntan filter %s di /api/sales expected 1 transaksi dari %s, got count=%d locs=%v", store, store, c, ls)
		}
	}

	// 3. Akuntan melihat SEMUA TOKO (ketiganya) pada Pengeluaran
	expCnt, expLocs := getExpenseCountByLocation(tokAkuntan, "Semua Toko")
	if expCnt != 3 || !expLocs["Toko Utama"] || !expLocs["Toko Sudirman"] || !expLocs["Toko Paye"] {
		t.Fatalf("Akuntan harus melihat ketiga toko di /api/expenses (Semua Toko), got count=%d locs=%v", expCnt, expLocs)
	}

	// 4. Akuntan memfilter masing-masing toko satu per satu di Pengeluaran
	for _, store := range stores {
		c, ls := getExpenseCountByLocation(tokAkuntan, store)
		if c != 1 || !ls[store] {
			t.Fatalf("Akuntan filter %s di /api/expenses expected 1 pengeluaran dari %s, got count=%d locs=%v", store, store, c, ls)
		}
	}

	// 5. Kasir cabang Toko Sudirman tetap terisolasi hanya ke Toko Sudirman (tidak bisa melihat cabang lain)
	kSalesCnt, kSalesLocs := getSalesCountByLocation(tokKasirSudirman, "Toko Paye", "")
	if kSalesCnt != 1 || !kSalesLocs["Toko Sudirman"] {
		t.Fatalf("Kasir Toko Sudirman harus tetap terisolasi ke Toko Sudirman di /api/sales, got count=%d locs=%v", kSalesCnt, kSalesLocs)
	}
	kExpCnt, kExpLocs := getExpenseCountByLocation(tokKasirSudirman, "Semua Toko")
	if kExpCnt != 1 || !kExpLocs["Toko Sudirman"] {
		t.Fatalf("Kasir Toko Sudirman harus tetap terisolasi ke Toko Sudirman di /api/expenses, got count=%d locs=%v", kExpCnt, kExpLocs)
	}
}


func TestExpenseDateRangeFilterByRole(t *testing.T) {
	_ = godotenv.Load("../.env")
	db.New()
	if db.Postgres.DB == nil {
		t.Skip("Database not available")
	}
	db.RegisterTableToMigrate(db.Postgres.DB)

	authSvc := service.NewAuthService(db.Postgres.DB)
	accSvc := service.NewAccountingService(db.Postgres.DB)
	expSvc := service.NewExpenseService(db.Postgres.DB, accSvc)
	expHandler := localHttp.NewExpenseHandler(expSvc, authSvc)

	app := fiber.New()
	app.Use("/api", localHttp.RequireAPIAuthMiddleware(authSvc))
	expHandler.RegisterRoutes(app)

	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	tag := "EXP-DATE-" + suffix

	var user domain.User
	if err := db.Postgres.DB.First(&user).Error; err != nil {
		t.Skip("User uji tidak tersedia")
	}

	witaLoc, err := time.LoadLocation("Asia/Makassar")
	if err != nil {
		witaLoc = time.FixedZone("WITA", 8*3600)
	}

	dates := []time.Time{
		time.Date(2026, 10, 10, 10, 0, 0, 0, witaLoc),
		time.Date(2026, 10, 15, 14, 30, 0, 0, witaLoc),
		time.Date(2026, 10, 20, 22, 15, 0, 0, witaLoc),
	}

	var created []domain.Expense
	for i, dt := range dates {
		exp := domain.Expense{
			Nota:      fmt.Sprintf("DT-%s-%d", suffix, i+1),
			Kategori:  "Operasional",
			Deskripsi: fmt.Sprintf("%s day-%d", tag, dt.Day()),
			Total:     25000,
			Tanggal:   dt,
			UserID:    user.ID,
			Location:  "Toko Utama",
		}
		if err := db.Postgres.DB.Create(&exp).Error; err != nil {
			t.Fatalf("gagal membuat expense uji tanggal: %v", err)
		}
		created = append(created, exp)
	}
	t.Cleanup(func() {
		for _, e := range created {
			db.Postgres.DB.Unscoped().Delete(&e)
		}
	})

	fetchCount := func(token, startDate, endDate string) int {
		q := url.Values{}
		q.Set("search", tag)
		q.Set("page", "1")
		q.Set("limit", "50")
		if startDate != "" {
			q.Set("start_date", startDate)
		}
		if endDate != "" {
			q.Set("end_date", endDate)
		}
		req := httptest.NewRequest("GET", "/api/expenses?"+q.Encode(), nil)
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatalf("GET /api/expenses gagal: %v", err)
		}
		body, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != 200 {
			t.Fatalf("GET /api/expenses expected 200, got %d: %s", resp.StatusCode, string(body))
		}
		var parsed struct {
			Data []domain.Expense `json:"data"`
		}
		if err := json.Unmarshal(body, &parsed); err != nil {
			t.Fatalf("unmarshal gagal: %v", err)
		}
		return len(parsed.Data)
	}

	// Semua role selain kasir boleh memakai filter rentang tanggal (12..18 Okt -> hanya 15 Okt = 1 data)
	allowedRoles := []string{"superadmin", "admin", "akuntan", "super-kasir", "super-subkasir"}
	for _, r := range allowedRoles {
		tok := makeDetailedTestJWT("U-DT-"+r, "User "+r, r, "Toko Utama")
		got := fetchCount(tok, "2026-10-12", "2026-10-18")
		if got != 1 {
			t.Fatalf("role %s harus bisa filter tanggal (expected 1, got %d)", r, got)
		}
		// Rentang inklusif 10..20 Okt -> ketiga data tampil
		gotAll := fetchCount(tok, "2026-10-10", "2026-10-20")
		if gotAll != 3 {
			t.Fatalf("role %s rentang inklusif 10..20 Okt expected 3, got %d", r, gotAll)
		}
	}

	// Role kasir TIDAK menggunakan filter rentang tanggal (server mengabaikan start_date/end_date -> tetap 3 data)
	tokKasir := makeDetailedTestJWT("U-DT-KASIR", "Kasir Utama", "kasir", "Toko Utama")
	gotKasir := fetchCount(tokKasir, "2026-10-12", "2026-10-18")
	if gotKasir != 3 {
		t.Fatalf("role kasir harus mengabaikan filter rentang tanggal (expected 3, got %d)", gotKasir)
	}
}
