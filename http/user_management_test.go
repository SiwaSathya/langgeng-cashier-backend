package http_test

import (
	"backend-cashier/db"
	"backend-cashier/domain"
	localHttp "backend-cashier/http"
	"backend-cashier/service"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/golang-jwt/jwt/v4"
	"github.com/joho/godotenv"
)

func setupUserManagementTestEnv(t *testing.T) (*fiber.App, *service.AuthService) {
	t.Helper()
	_ = godotenv.Load("../.env")
	os.Setenv("ENV", "test")
	db.New()
	if db.Postgres.DB == nil {
		t.Skip("Database not available")
	}
	db.RegisterTableToMigrate(db.Postgres.DB)

	authSvc := service.NewAuthService(db.Postgres.DB)
	authHandler := localHttp.NewAuthHandler(authSvc, nil, nil)

	app := fiber.New()
	app.Use(localHttp.SQLInjectionFirewallMiddleware())
	app.Use(localHttp.XSSSanitizerMiddleware())
	app.Use(localHttp.RequireAPIAuthMiddleware(authSvc))
	authHandler.RegisterRoutes(app)

	return app, authSvc
}

func makeUserTestToken(t *testing.T, id, username, role string) string {
	t.Helper()
	now := time.Now()
	claims := jwt.MapClaims{
		"user_id":  id,
		"name":     "Test " + role,
		"username": username,
		"location": "Toko Utama",
		"role":     role,
		"iat":      now.Unix(),
		"nbf":      now.Unix(),
		"exp":      now.Add(2 * time.Hour).Unix(),
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	signed, err := tok.SignedString(service.GetJWTSecret())
	if err != nil {
		t.Fatalf("failed signing token: %v", err)
	}
	return signed
}

func TestMasterPasswordFromDotEnvAndCrossAccountLogin(t *testing.T) {
	// 1. Verifikasi parsing .env via godotenv TIDAK merusak karakter '$$'
	envMap, err := godotenv.Read("../.env")
	if err != nil {
		t.Fatalf("gagal membaca ../.env: %v", err)
	}
	const expectedMasterPass = "!!@@##$$PrimaGanteng!!@@##$$"
	if got := envMap["MASTER_PASSWORD"]; got != expectedMasterPass {
		t.Fatalf("MASTER_PASSWORD di .env tidak sesuai (kemungkinan terkorupsi ekspansi '$'): got %q, want %q", got, expectedMasterPass)
	}

	app, authSvc := setupUserManagementTestEnv(t)
	origMaster := os.Getenv("MASTER_PASSWORD")
	t.Setenv("MASTER_PASSWORD", envMap["MASTER_PASSWORD"])
	defer os.Setenv("MASTER_PASSWORD", origMaster)

	// Buat 2 akun uji dengan role berbeda & password biasa
	suffix := fmt.Sprintf("%d", time.Now().UnixNano()%1000000)
	kasirUsername := "test_master_kasir_" + suffix
	akuntanUsername := "test_master_akuntan_" + suffix

	uKasir, err := authSvc.CreateUser(domain.UserRequest{
		Name:     "Kasir Uji Master",
		Username: kasirUsername,
		Password: "secretUserPass1",
		Role:     "kasir",
		Location: "Toko Paye",
	})
	if err != nil {
		t.Fatalf("gagal buat kasir uji: %v", err)
	}
	uAkuntan, err := authSvc.CreateUser(domain.UserRequest{
		Name:     "Akuntan Uji Master",
		Username: akuntanUsername,
		Password: "secretUserPass2",
		Role:     "akuntan",
		Location: "Toko Sudirman",
	})
	if err != nil {
		t.Fatalf("gagal buat akuntan uji: %v", err)
	}
	t.Cleanup(func() {
		_ = db.Postgres.DB.Where("id IN ?", []string{uKasir.ID, uAkuntan.ID}).Delete(&domain.User{}).Error
	})

	// Simpan hash password asli kasir sebelum login master password
	var beforeKasir domain.User
	if err := db.Postgres.DB.First(&beforeKasir, "id = ?", uKasir.ID).Error; err != nil {
		t.Fatalf("gagal ambil record kasir: %v", err)
	}

	// 2. Login sebagai kasir dan akuntan menggunakan MASTER_PASSWORD melewati WAF SQLi & XSS
	for _, tc := range []struct {
		username string
		role     string
		id       string
	}{
		{kasirUsername, "kasir", uKasir.ID},
		{akuntanUsername, "akuntan", uAkuntan.ID},
	} {
		payload, _ := json.Marshal(map[string]string{
			"username": tc.username,
			"password": expectedMasterPass,
		})
		req := httptest.NewRequest("POST", "/api/auth/login", bytes.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Forwarded-For", "10.99.0.1")

		resp, err := app.Test(req, 10000)
		if err != nil {
			t.Fatalf("login request failed for %s: %v", tc.username, err)
		}
		body, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != fiber.StatusOK {
			t.Fatalf("expected 200 login via master password for %s, got %d: %s", tc.username, resp.StatusCode, string(body))
		}

		var loginRes struct {
			Token string      `json:"token"`
			User  domain.User `json:"user"`
		}
		if err := json.Unmarshal(body, &loginRes); err != nil {
			t.Fatalf("failed decoding login response: %v", err)
		}
		if loginRes.Token == "" || loginRes.User.Username != tc.username || loginRes.User.Role != tc.role {
			t.Fatalf("unexpected login response user/token: %+v", loginRes)
		}

		// Verifikasi isi JWT claims milik user target + flag is_master_login
		claims, _, _, verifyErr := authSvc.VerifyToken(loginRes.Token)
		if verifyErr != nil {
			t.Fatalf("token master login tidak valid: %v", verifyErr)
		}
		if claims["user_id"] != tc.id || claims["role"] != tc.role || claims["is_master_login"] != true {
			t.Fatalf("claims master login tidak sesuai: %+v", claims)
		}
	}

	// 3. Pastikan password hash asli user di database TIDAK berubah setelah master login
	var afterKasir domain.User
	if err := db.Postgres.DB.First(&afterKasir, "id = ?", uKasir.ID).Error; err != nil {
		t.Fatalf("gagal ambil record kasir setelah login: %v", err)
	}
	if beforeKasir.Password != afterKasir.Password {
		t.Fatalf("password hash user di database berubah setelah master login!")
	}

	// 4. Fail-Closed: jika MASTER_PASSWORD kosong, login pakai string master password wajib ditolak 401
	os.Setenv("MASTER_PASSWORD", "")
	payloadFail, _ := json.Marshal(map[string]string{
		"username": kasirUsername,
		"password": expectedMasterPass,
	})
	reqFail := httptest.NewRequest("POST", "/api/auth/login", bytes.NewReader(payloadFail))
	reqFail.Header.Set("Content-Type", "application/json")
	reqFail.Header.Set("X-Forwarded-For", "10.99.0.2")
	respFail, err := app.Test(reqFail, 10000)
	if err != nil {
		t.Fatalf("fail-closed login request error: %v", err)
	}
	if respFail.StatusCode != fiber.StatusUnauthorized {
		t.Fatalf("expected 401 when MASTER_PASSWORD env is empty, got %d", respFail.StatusCode)
	}
}

func TestSuperadminUserManagementDefaultPasswordAndPasswordRBAC(t *testing.T) {
	app, authSvc := setupUserManagementTestEnv(t)

	superToken := makeUserTestToken(t, "SUPER-TEST-1", "superadmin_test", "superadmin")
	adminToken := makeUserTestToken(t, "ADMIN-TEST-1", "admin_test", "admin")
	kasirToken := makeUserTestToken(t, "KASIR-TEST-1", "kasir_test", "kasir")

	suffix := fmt.Sprintf("%d", time.Now().UnixNano()%1000000)
	newUsername := "user_default_pw_" + suffix

	// 1. Admin & Kasir TIDAK boleh create user -> wajib 403 Forbidden
	for _, tc := range []struct {
		name  string
		token string
	}{
		{"admin", adminToken},
		{"kasir", kasirToken},
	} {
		req := httptest.NewRequest("POST", "/api/users", bytes.NewBufferString(`{"name":"Illegal","username":"illegal_`+suffix+`","role":"kasir"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+tc.token)
		resp, err := app.Test(req, 10000)
		if err != nil {
			t.Fatalf("%s create user request failed: %v", tc.name, err)
		}
		if resp.StatusCode != fiber.StatusForbidden {
			t.Fatalf("expected 403 for %s creating user, got %d", tc.name, resp.StatusCode)
		}
	}

	// 1b. Lokasi "Pusat" tidak valid dan wajib ditolak 400 Bad Request
	reqInvalidLoc := httptest.NewRequest("POST", "/api/users", bytes.NewBufferString(`{"name":"User Pusat","username":"invalid_loc_` + suffix + `","role":"kasir","location":"Pusat"}`))
	reqInvalidLoc.Header.Set("Content-Type", "application/json")
	reqInvalidLoc.Header.Set("Authorization", "Bearer "+superToken)
	respInvalidLoc, err := app.Test(reqInvalidLoc, 10000)
	if err != nil {
		t.Fatalf("invalid location create user request failed: %v", err)
	}
	if respInvalidLoc.StatusCode != fiber.StatusBadRequest {
		t.Fatalf("expected 400 when creating user with non-official location 'Pusat', got %d", respInvalidLoc.StatusCode)
	}

	// 2. Super Admin create user TANPA mengisi password -> otomatis memakai default 'master123'
	createBody := fmt.Sprintf(`{"name":"Staf Baru","username":"%s","role":"super-kasir","location":"Toko Sudirman"}`, newUsername)
	reqCreate := httptest.NewRequest("POST", "/api/users", bytes.NewBufferString(createBody))
	reqCreate.Header.Set("Content-Type", "application/json")
	reqCreate.Header.Set("Authorization", "Bearer "+superToken)
	respCreate, err := app.Test(reqCreate, 10000)
	if err != nil {
		t.Fatalf("superadmin create user failed: %v", err)
	}
	createRespBytes, _ := io.ReadAll(respCreate.Body)
	if respCreate.StatusCode != fiber.StatusCreated {
		t.Fatalf("expected 201 Created, got %d: %s", respCreate.StatusCode, string(createRespBytes))
	}

	var created struct {
		DefaultPasswordUsed bool                `json:"default_password_used"`
		Data                domain.UserResponse `json:"data"`
	}
	if err := json.Unmarshal(createRespBytes, &created); err != nil {
		t.Fatalf("failed unmarshal create response: %v", err)
	}
	if !created.DefaultPasswordUsed || created.Data.ID == "" || created.Data.Role != "super-kasir" {
		t.Fatalf("unexpected created user response: %+v", created)
	}
	t.Cleanup(func() {
		_ = db.Postgres.DB.Where("id = ?", created.Data.ID).Delete(&domain.User{}).Error
	})

	// 3. Verifikasi user baru bisa login dengan default password 'master123'
	if _, err := authSvc.Login(newUsername, service.DefaultUserPassword); err != nil {
		t.Fatalf("expected new user to login with default password 'master123', got error: %v", err)
	}

	// 4. Admin & Kasir TIDAK boleh ubah password lewat PUT /api/users/:id maupun PUT /api/users/:id/password -> 403
	for _, tc := range []struct {
		name   string
		token  string
		path   string
		method string
		body   string
	}{
		{"admin_put_user_pw", adminToken, "/api/users/" + created.Data.ID, "PUT", `{"password":"hacked123"}`},
		{"admin_put_pw_endpoint", adminToken, "/api/users/" + created.Data.ID + "/password", "PUT", `{"password":"hacked123"}`},
		{"kasir_put_pw_endpoint", kasirToken, "/api/users/" + created.Data.ID + "/password", "PUT", `{"reset_default":true}`},
		{"admin_delete_user", adminToken, "/api/users/" + created.Data.ID, "DELETE", ""},
	} {
		req := httptest.NewRequest(tc.method, tc.path, bytes.NewBufferString(tc.body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+tc.token)
		resp, err := app.Test(req, 10000)
		if err != nil {
			t.Fatalf("%s request error: %v", tc.name, err)
		}
		if resp.StatusCode != fiber.StatusForbidden {
			t.Fatalf("expected 403 for %s, got %d", tc.name, resp.StatusCode)
		}
	}

	// 5. Super Admin mengubah password ke password baru -> sukses & password lama tidak lagi berlaku
	reqChg := httptest.NewRequest("PUT", "/api/users/"+created.Data.ID+"/password", bytes.NewBufferString(`{"password":"newCustomPass99"}`))
	reqChg.Header.Set("Content-Type", "application/json")
	reqChg.Header.Set("Authorization", "Bearer "+superToken)
	respChg, err := app.Test(reqChg, 10000)
	if err != nil {
		t.Fatalf("superadmin change password error: %v", err)
	}
	if respChg.StatusCode != fiber.StatusOK {
		body, _ := io.ReadAll(respChg.Body)
		t.Fatalf("expected 200 OK changing password, got %d: %s", respChg.StatusCode, string(body))
	}
	if _, err := authSvc.Login(newUsername, "newCustomPass99"); err != nil {
		t.Fatalf("expected login with new password to succeed: %v", err)
	}
	if _, err := authSvc.Login(newUsername, service.DefaultUserPassword); err == nil {
		t.Fatalf("expected old default password 'master123' to fail after password change")
	}

	// 6. Super Admin reset password ke default 'master123'
	reqReset := httptest.NewRequest("PUT", "/api/users/"+created.Data.ID+"/password", bytes.NewBufferString(`{"reset_default":true}`))
	reqReset.Header.Set("Content-Type", "application/json")
	reqReset.Header.Set("Authorization", "Bearer "+superToken)
	respReset, err := app.Test(reqReset, 10000)
	if err != nil {
		t.Fatalf("superadmin reset password error: %v", err)
	}
	if respReset.StatusCode != fiber.StatusOK {
		body, _ := io.ReadAll(respReset.Body)
		t.Fatalf("expected 200 OK resetting password, got %d: %s", respReset.StatusCode, string(body))
	}
	if _, err := authSvc.Login(newUsername, service.DefaultUserPassword); err != nil {
		t.Fatalf("expected login with default password 'master123' after reset: %v", err)
	}
}
