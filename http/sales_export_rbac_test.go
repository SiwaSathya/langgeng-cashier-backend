package http_test

import (
	"backend-cashier/db"
	localHttp "backend-cashier/http"
	"backend-cashier/service"
	"bytes"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/golang-jwt/jwt/v4"
	"github.com/joho/godotenv"
	"github.com/xuri/excelize/v2"
)

func makeSalesExportTestJWT(t *testing.T, userID, name, role, location string) string {
	t.Helper()
	claims := jwt.MapClaims{
		"user_id":  userID,
		"name":     name,
		"username": userID,
		"role":     role,
		"location": location,
		"exp":      time.Now().Add(1 * time.Hour).Unix(),
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	signed, err := tok.SignedString(service.GetJWTSecret())
	if err != nil {
		t.Fatalf("gagal menandatangani token test: %v", err)
	}
	return signed
}

func TestSalesExportExcelRBAC(t *testing.T) {
	_ = godotenv.Load("../.env")
	db.New()
	if db.Postgres.DB == nil {
		t.Skip("Database not available, skipping RBAC export test")
	}

	accSvc := service.NewAccountingService(db.Postgres.DB)
	trxSvc := service.NewTransactionService(db.Postgres.DB, accSvc)
	authSvc := service.NewAuthService(db.Postgres.DB)
	handler := localHttp.NewTransactionHandler(trxSvc, authSvc)

	app := fiber.New()
	app.Use(localHttp.RequireAPIAuthMiddleware(authSvc))
	handler.RegisterRoutes(app)

	today := time.Now().Format("2006-01-02")
	exportURL := "/api/sales/export-excel?start_date=" + today + "&end_date=" + today

	// 1. Tanpa token -> 401 Unauthorized
	reqNoAuth := httptest.NewRequest("GET", exportURL, nil)
	resNoAuth, err := app.Test(reqNoAuth, 15000)
	if err != nil {
		t.Fatalf("request tanpa auth gagal: %v", err)
	}
	if resNoAuth.StatusCode != fiber.StatusUnauthorized {
		t.Fatalf("tanpa auth: expected 401, got %d", resNoAuth.StatusCode)
	}

	// 2. Role terlarang (kasir, super-kasir, admin) -> 403 Forbidden
	forbiddenRoles := []string{"kasir", "super-kasir", "admin"}
	for _, role := range forbiddenRoles {
		tok := makeSalesExportTestJWT(t, "u-"+role, "User "+role, role, "Toko Utama")
		req := httptest.NewRequest("GET", exportURL, nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		res, err := app.Test(req, 15000)
		if err != nil {
			t.Fatalf("request role %s gagal: %v", role, err)
		}
		if res.StatusCode != fiber.StatusForbidden {
			body, _ := io.ReadAll(res.Body)
			t.Fatalf("role %s harus ditolak 403, got %d (%s)", role, res.StatusCode, string(body))
		}
	}

	// 3. Role diizinkan (superadmin, akuntan) -> 200 OK + file Excel 6 sheet valid
	allowedRoles := []string{"superadmin", "akuntan"}
	for _, role := range allowedRoles {
		tok := makeSalesExportTestJWT(t, "u-"+role, "User "+role, role, "Toko Utama")
		req := httptest.NewRequest("GET", exportURL, nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		res, err := app.Test(req, 30000)
		if err != nil {
			t.Fatalf("request role %s gagal: %v", role, err)
		}
		body, _ := io.ReadAll(res.Body)
		if res.StatusCode != fiber.StatusOK {
			t.Fatalf("role %s harus 200 OK, got %d (%s)", role, res.StatusCode, string(body))
		}
		ct := res.Header.Get("Content-Type")
		if !strings.Contains(ct, "spreadsheetml.sheet") {
			t.Fatalf("role %s Content-Type bukan xlsx: %q", role, ct)
		}
		cd := res.Header.Get("Content-Disposition")
		if !strings.Contains(cd, "Laporan_Riwayat_Penjualan_") || !strings.Contains(cd, ".xlsx") {
			t.Fatalf("role %s Content-Disposition tidak sesuai: %q", role, cd)
		}
		f, err := excelize.OpenReader(bytes.NewReader(body))
		if err != nil {
			t.Fatalf("role %s body bukan file xlsx valid: %v", role, err)
		}
		if len(f.GetSheetList()) != 6 {
			t.Fatalf("role %s jumlah sheet expected 6, got %d", role, len(f.GetSheetList()))
		}
		_ = f.Close()
	}

	// 4. Rentang tanggal tidak valid oleh superadmin -> 400 Bad Request
	tokSA := makeSalesExportTestJWT(t, "u-sa", "Super Admin", "superadmin", "Toko Utama")
	reqBad := httptest.NewRequest("GET", "/api/sales/export-excel?start_date=2026-06-10&end_date=2026-06-01", nil)
	reqBad.Header.Set("Authorization", "Bearer "+tokSA)
	resBad, err := app.Test(reqBad, 15000)
	if err != nil {
		t.Fatalf("request bad range gagal: %v", err)
	}
	if resBad.StatusCode != fiber.StatusBadRequest {
		t.Fatalf("bad range: expected 400, got %d", resBad.StatusCode)
	}
}
