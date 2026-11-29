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

func TestProductLocationStockFilterPositiveOnly(t *testing.T) {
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
	app.Use(localHttp.RequireAPIAuthMiddleware(authSvc))
	handler.RegisterRoutes(app)

	token := makeDetailedTestJWT("SUPER-LOCFILTER-1", "Super Admin Filter", "superadmin", "Toko Utama")

	// Siapkan master category/brand/supplier valid untuk FK
	var cat domain.Category
	if err := db.Postgres.DB.First(&cat).Error; err != nil {
		cat = domain.Category{Name: "Cat Filter Test"}
		if err := db.Postgres.DB.Create(&cat).Error; err != nil {
			t.Fatalf("gagal buat category uji: %v", err)
		}
	}
	var brand domain.Brand
	if err := db.Postgres.DB.First(&brand).Error; err != nil {
		brand = domain.Brand{Name: "Brand Filter Test"}
		if err := db.Postgres.DB.Create(&brand).Error; err != nil {
			t.Fatalf("gagal buat brand uji: %v", err)
		}
	}
	var sup domain.Supplier
	if err := db.Postgres.DB.First(&sup).Error; err != nil {
		sup = domain.Supplier{ID: "SUP-FLT-1", Name: "Supplier Filter Test"}
		if err := db.Postgres.DB.Create(&sup).Error; err != nil {
			t.Fatalf("gagal buat supplier uji: %v", err)
		}
	}

	prefix := fmt.Sprintf("LOCFLT%d", time.Now().UnixNano()%1000000)

	prodA := domain.Product{Kode: prefix + "-A", Nama: prefix + " Positive Paye", Satuan: "UNIT", Saldo: 5, HJual: 100000, CategoryID: cat.ID, BrandID: brand.ID, SupplierID: sup.ID}
	prodB := domain.Product{Kode: prefix + "-B", Nama: prefix + " Zero Paye Positive BTN", Satuan: "UNIT", Saldo: 8, HJual: 100000, CategoryID: cat.ID, BrandID: brand.ID, SupplierID: sup.ID}
	prodC := domain.Product{Kode: prefix + "-C", Nama: prefix + " Minus Paye Minus BTN", Satuan: "UNIT", Saldo: -4, HJual: 100000, CategoryID: cat.ID, BrandID: brand.ID, SupplierID: sup.ID}
	prodD := domain.Product{Kode: prefix + "-D", Nama: prefix + " No Location Row", Satuan: "UNIT", Saldo: 10, HJual: 100000, CategoryID: cat.ID, BrandID: brand.ID, SupplierID: sup.ID}

	for _, p := range []*domain.Product{&prodA, &prodB, &prodC, &prodD} {
		if err := db.Postgres.DB.Create(p).Error; err != nil {
			t.Fatalf("gagal buat produk uji %s: %v", p.Kode, err)
		}
	}
	t.Cleanup(func() {
		ids := []uint{prodA.ID, prodB.ID, prodC.ID, prodD.ID}
		_ = db.Postgres.DB.Unscoped().Where("product_id IN ?", ids).Delete(&domain.ProductStock{}).Error
		_ = db.Postgres.DB.Unscoped().Where("id IN ?", ids).Delete(&domain.Product{}).Error
	})

	stocks := []domain.ProductStock{
		{ProductID: prodA.ID, Location: "Toko Paye", Saldo: 5},
		{ProductID: prodA.ID, Location: "Gudang BTN", Saldo: 0},
		{ProductID: prodB.ID, Location: "Toko Paye", Saldo: 0},
		{ProductID: prodB.ID, Location: "Gudang BTN", Saldo: 8},
		{ProductID: prodC.ID, Location: "Toko Paye", Saldo: -3},
		{ProductID: prodC.ID, Location: "Gudang BTN", Saldo: -1},
	}
	for _, st := range stocks {
		if err := db.Postgres.DB.Create(&st).Error; err != nil {
			t.Fatalf("gagal buat stock lokasi uji: %v", err)
		}
	}

	fetch := func(loc string) (int, []domain.Product, int64) {
		q := url.Values{}
		q.Set("search", prefix)
		q.Set("limit", "20")
		if loc != "" {
			q.Set("location", loc)
		}
		req := httptest.NewRequest("GET", "/api/products?"+q.Encode(), nil)
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := app.Test(req, 10000)
		if err != nil {
			t.Fatalf("request error for location=%q: %v", loc, err)
		}
		body, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != fiber.StatusOK {
			return resp.StatusCode, nil, 0
		}
		var out struct {
			Data  []domain.Product `json:"data"`
			Total int64            `json:"total"`
		}
		if err := json.Unmarshal(body, &out); err != nil {
			t.Fatalf("failed decoding response: %v (body=%s)", err, string(body))
		}
		return resp.StatusCode, out.Data, out.Total
	}

	// 1. Semua lokasi (tanpa filter) -> semua 4 produk muncul
	codeAll, listAll, totalAll := fetch("")
	if codeAll != 200 || totalAll != 4 || len(listAll) != 4 {
		t.Fatalf("expected 4 products without location filter, got code=%d total=%d len=%d", codeAll, totalAll, len(listAll))
	}

	// 2. Filter Toko Paye -> hanya prodA (saldo 5); prodB (0), prodC (-3), prodD (no row) tidak muncul
	codePaye, listPaye, totalPaye := fetch("Toko Paye")
	if codePaye != 200 || totalPaye != 1 || len(listPaye) != 1 || listPaye[0].ID != prodA.ID {
		t.Fatalf("expected only prodA (ID=%d) for Toko Paye, got code=%d total=%d list=%+v", prodA.ID, codePaye, totalPaye, listPaye)
	}

	// 3. Filter Gudang BTN -> hanya prodB (saldo 8)
	codeBTN, listBTN, totalBTN := fetch("Gudang BTN")
	if codeBTN != 200 || totalBTN != 1 || len(listBTN) != 1 || listBTN[0].ID != prodB.ID {
		t.Fatalf("expected only prodB (ID=%d) for Gudang BTN, got code=%d total=%d list=%+v", prodB.ID, codeBTN, totalBTN, listBTN)
	}

	// 4. Filter Toko Sudirman (tidak ada stok > 0) -> 0 produk
	codeSud, listSud, totalSud := fetch("Toko Sudirman")
	if codeSud != 200 || totalSud != 0 || len(listSud) != 0 {
		t.Fatalf("expected 0 products for Toko Sudirman, got code=%d total=%d len=%d", codeSud, totalSud, len(listSud))
	}

	// 5. Lokasi tidak resmi ("Pusat") -> wajib ditolak 400 Bad Request
	codeInvalid, _, _ := fetch("Pusat")
	if codeInvalid != fiber.StatusBadRequest {
		t.Fatalf("expected 400 Bad Request for invalid location 'Pusat', got %d", codeInvalid)
	}
}
