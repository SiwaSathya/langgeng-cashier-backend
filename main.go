package main

import (
	"backend-cashier/db"
	_ "backend-cashier/docs"
	"backend-cashier/http"
	"backend-cashier/service"
	"log"
	"os"
	"strings"
	"time"

	swagger "github.com/arsmn/fiber-swagger/v2"
	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/compress"
	"github.com/gofiber/fiber/v2/middleware/cors"
	"github.com/gofiber/fiber/v2/middleware/limiter"
	"github.com/gofiber/fiber/v2/middleware/logger"
	"github.com/joho/godotenv"
)

// @title           Backend Cashier API
// @version         1.0
// @description     API Sistem Kasir dengan Manajemen Stok dan Biaya Operasional.
// @host            localhost:4000
// @BasePath        /
func main() {
	Init()
	if err := service.ValidateSecurityConfig(); err != nil {
		log.Fatal(err)
	}
	accountingService := service.NewAccountingService(db.Postgres.DB)
	if createdAcc, err := accountingService.EnsureStandardAccounts(db.Postgres.DB); err != nil {
		log.Printf("[Accounting] Peringatan saat memastikan akun standar COA: %v", err)
	} else if createdAcc > 0 {
		log.Printf("[Accounting] %d akun standar COA berhasil dibuat/dipulihkan.", createdAcc)
	}
	prodService := service.NewProductService(db.Postgres.DB)
	trxService := service.NewTransactionService(db.Postgres.DB, accountingService)
	purchaseService := service.NewPurchaseService(db.Postgres.DB, accountingService)
	masterService := service.NewMasterService(db.Postgres.DB)
	expenseService := service.NewExpenseService(db.Postgres.DB, accountingService)
	authService := service.NewAuthService(db.Postgres.DB)
	returService := service.NewReturService(db.Postgres.DB, accountingService)
	attendanceService := service.NewAttendanceService(db.Postgres.DB)
	analyticsService := service.NewAnalyticsService(db.Postgres.DB)
	supplierService := service.NewSupplierService(db.Postgres.DB)
	storageService := service.NewStorageService()
	sseService := service.NewSSEService()
	service.SetGlobalSSE(sseService)
	opnameService := service.NewOpnameService(db.Postgres.DB, storageService, sseService)
	presenceService := service.NewPresenceService(sseService)
	userLogService := service.NewUserLogService(db.Postgres.DB)

	trxHandler := http.NewTransactionHandler(trxService, authService)
	masterHandler := http.NewMasterHandler(masterService)
	prodHandler := http.NewProductHandler(prodService, storageService)
	purchaseHandler := http.NewPurchaseHandler(purchaseService)
	authHandler := http.NewAuthHandler(authService, userLogService, presenceService)
	expenseHandler := http.NewExpenseHandler(expenseService, authService)
	returHandler := http.NewReturHandler(returService)
	attendanceHandler := http.NewAttendanceHandler(attendanceService)
	accountingHandler := http.NewAccountingHandler(accountingService)
	analyticsHandler := http.NewAnalyticsHandler(analyticsService)
	supplierHandler := http.NewSupplierHandler(supplierService)
	opnameHandler := http.NewOpnameHandler(opnameService, storageService)
	presenceHandler := http.NewPresenceHandler(presenceService, sseService)

	app := fiber.New(fiber.Config{
		AppName:     "Backend Cashier API",
		BodyLimit:   2 * 1024 * 1024,           // Maksimal 2 MB BodyLimit untuk mencegah Memory Exhaustion (Payload Bombs / OOM Crash di Railway)
		ProxyHeader: fiber.HeaderXForwardedFor, // Membaca IP asli client di balik reverse proxy Railway untuk Rate Limiter & Brute-Force Guard
		ReadTimeout: 15 * time.Second,          // Anti-Slowloris DoS: tutup koneksi HTTP yang menggantung saat kirim request
		IdleTimeout: 60 * time.Second,          // Tutup koneksi keep-alive idle agar worker 1 vCPU tidak terkuras (tetap aman untuk SSE)
		ErrorHandler: func(c *fiber.Ctx, err error) error {
			code := fiber.StatusInternalServerError
			msg := err.Error()
			if e, ok := err.(*fiber.Error); ok {
				code = e.Code
				msg = e.Message
			}
			return c.Status(code).JSON(fiber.Map{"error": msg})
		},
	})

	// 1. Kompresi HTTP Response (Gzip/Brotli) untuk Menghemat Bandwidth Keluar (Egress) hingga 70-85%
	// Lewati kompresi pada rute SSE (/stream) agar chunk progress & live update terkirim real-time tanpa buffering
	app.Use(compress.New(compress.Config{
		Level: compress.LevelBestSpeed,
		Next: func(c *fiber.Ctx) bool {
			return strings.Contains(c.Path(), "/stream")
		},
	}))

	// 1. Logger Request HTTP
	app.Use(logger.New())

	// 2. CORS Middleware - Whitelist ketat (Fail-Closed: tolak origin asing secara default)
	app.Use(cors.New(cors.Config{
		AllowOriginsFunc: func(origin string) bool {
			isProd := service.IsProductionEnv()
			cleanOrigin := strings.TrimRight(strings.ToLower(strings.TrimSpace(origin)), "/")

			// 1. Akses non-browser / file:// hanya diizinkan di luar production
			if cleanOrigin == "" || cleanOrigin == "null" {
				return !isProd
			}

			// 2. Whitelist domain frontend production resmi
			if cleanOrigin == "https://langgeng-cashier.vercel.app" {
				return true
			}

			// 3. Whitelist tambahan melalui environment variable ALLOWED_ORIGINS (dipisahkan koma)
			if envOrigins := os.Getenv("ALLOWED_ORIGINS"); envOrigins != "" {
				for _, o := range strings.Split(envOrigins, ",") {
					allowed := strings.TrimRight(strings.ToLower(strings.TrimSpace(o)), "/")
					if allowed != "" && allowed == cleanOrigin {
						return true
					}
				}
			}

			// 4. Localhost & IP lokal hanya diizinkan pada mode non-production
			if !isProd {
				if strings.HasPrefix(cleanOrigin, "http://localhost:") ||
					strings.HasPrefix(cleanOrigin, "http://127.0.0.1:") ||
					strings.HasPrefix(cleanOrigin, "https://localhost:") ||
					strings.HasPrefix(cleanOrigin, "https://127.0.0.1:") ||
					cleanOrigin == "http://localhost" || cleanOrigin == "http://127.0.0.1" {
					return true
				}
			}

			// 5. Fail-Closed: tolak semua origin lain yang tidak terdaftar
			return false
		},
		AllowCredentials: true,
		AllowMethods:     "GET,POST,PUT,DELETE,PATCH,OPTIONS,HEAD",
		AllowHeaders:     "Origin, Content-Type, Accept, Authorization, X-Requested-With, Cache-Control, Pragma, If-Modified-Since, Range",
		ExposeHeaders:    "X-Renewed-Token, Content-Disposition, Content-Length, Content-Range, X-Upload-Queue-Waited, X-Upload-Queue-Wait-Ms",
		MaxAge:           86400,
	}))

	// 3. Enhanced Security Headers (X-Content-Type-Options, X-Frame-Options, dsb)
	app.Use(http.SecurityHeadersMiddleware())

	// 4. XSS Sanitizer Middleware (Mencegah Penyusupan Skrip Berbahaya / Input XSS)
	app.Use(http.XSSSanitizerMiddleware())

	// 5. SQL Injection Protection Firewall (Penyaring Otomatis Payload Injeksi Berbahaya)
	app.Use(http.SQLInjectionFirewallMiddleware())

	// 5. Rate Limiter Perlindungan API dari Serangan DoS / Brute-Force Massal
	app.Use("/api", limiter.New(limiter.Config{
		Max:        300, // 300 request per menit per IP
		Expiration: 1 * time.Minute,
		KeyGenerator: func(c *fiber.Ctx) string {
			return c.IP()
		},
		LimitReached: func(c *fiber.Ctx) error {
			return c.Status(fiber.StatusTooManyRequests).JSON(fiber.Map{
				"error": "Batas frekuensi permintaan terlampaui (Rate Limit). Silakan tunggu beberapa saat.",
				"code":  "RATE_LIMIT_EXCEEDED",
			})
		},
	}))

	// 5b. Rate Limiter Ketat Khusus Login (mencegah credential stuffing / username spraying per IP)
	app.Use("/api/auth/login", limiter.New(limiter.Config{
		Max:        15, // Maksimal 15 percobaan login per menit per IP
		Expiration: 1 * time.Minute,
		KeyGenerator: func(c *fiber.Ctx) string {
			return "login:" + c.IP()
		},
		LimitReached: func(c *fiber.Ctx) error {
			return c.Status(fiber.StatusTooManyRequests).JSON(fiber.Map{
				"error": "Terlalu banyak percobaan login dari IP Anda. Silakan coba lagi dalam 1 menit.",
				"code":  "LOGIN_RATE_LIMIT_EXCEEDED",
			})
		},
	}))

	// 6. Rolling Session Middleware (Otomatis Perpanjang Token 9 Jam saat User Berinteraksi setelah 5 Jam)
	app.Use(http.RollingSessionMiddleware(authService))

	// Swagger hanya aktif di lingkungan non-production agar peta API tidak terbuka ke publik
	if !service.IsProductionEnv() {
		app.Get("/swagger/*", swagger.HandlerDefault)
	}

	// Static route untuk file upload lokal (fallback jika MinIO belum diset)
	app.Static("/uploads", "./uploads")

	app.Get("/", func(c *fiber.Ctx) error {
		sqlDB, err := db.Postgres.DB.DB()
		if err != nil {
			return c.Status(500).JSON(fiber.Map{
				"status": "unhealthy",
				"reason": "database connection instance error",
			})
		}

		if err := sqlDB.Ping(); err != nil {
			return c.Status(500).JSON(fiber.Map{
				"status": "unhealthy",
				"reason": "database ping failed",
			})
		}

		return c.JSON(fiber.Map{
			"status":  "ok",
			"message": "system is running smoothly",
		})
	})

	// 7. Global JWT Authentication untuk seluruh rute /api/* (kecuali login, logout, presence/leave & OPTIONS)
	app.Use("/api", http.RequireAPIAuthMiddleware(authService))

	// 8. Server-Side RBAC Guards untuk modul sensitif (selaras dengan ROLE_PERMISSIONS frontend)
	// Stock Opname: Super Admin akses penuh; Akuntan hanya view-only (GET list/detail/live)
	app.Use("/api/stock-opnames", http.RequireRoles(authService, "superadmin", "akuntan"))
	app.Post("/api/stock-opnames", http.RequireRoles(authService, "superadmin"))
	app.Post("/api/stock-opnames/*", http.RequireRoles(authService, "superadmin"))
	app.Put("/api/stock-opnames/*", http.RequireRoles(authService, "superadmin"))
	app.Delete("/api/stock-opnames/*", http.RequireRoles(authService, "superadmin"))
	app.Get("/api/stock-opnames/sync-global-preview", http.RequireRoles(authService, "superadmin"))
	app.Use("/api/accounting", http.RequireRoles(authService, "superadmin", "admin", "akuntan"))
	app.Delete("/api/accounting/*", http.RequireRoles(authService, "superadmin", "admin"))
	app.Use("/api/analytics", http.RequireRoles(authService, "superadmin", "admin", "akuntan"))
	app.Get("/api/presence/online", http.RequireRoles(authService, "superadmin", "admin"))
	app.Get("/api/presence/summary", http.RequireRoles(authService, "superadmin", "admin"))
	app.Get("/api/presence/live", http.RequireRoles(authService, "superadmin", "admin"))
	app.Use("/api/purchases", http.RequireRoles(authService, "superadmin", "admin", "super-kasir", "akuntan"))
	app.Delete("/api/purchases/*", http.RequireRoles(authService, "superadmin", "admin"))
	app.Post("/api/products", http.RequireRoles(authService, "superadmin", "admin", "super-kasir"))
	// Edit langsung hanya untuk Admin & Super Admin; role bawah wajib lewat POST /api/products/:id/edit-requests
	app.Put("/api/products/:id", http.RequireRoles(authService, "superadmin", "admin"))
	app.Delete("/api/products/:id", http.RequireRoles(authService, "superadmin", "admin"))
	app.Post("/api/products/edit-requests/:reqId/approve", http.RequireRoles(authService, "superadmin", "admin"))
	app.Post("/api/products/edit-requests/:reqId/reject", http.RequireRoles(authService, "superadmin", "admin"))
	app.Post("/api/products/:id/images", http.RequireRoles(authService, "superadmin", "admin", "super-kasir"))
	app.Delete("/api/products/images/:imageId", http.RequireRoles(authService, "superadmin", "admin", "super-kasir"))
	app.Post("/api/suppliers", http.RequireRoles(authService, "superadmin", "admin", "super-kasir"))
	app.Put("/api/suppliers/:id", http.RequireRoles(authService, "superadmin", "admin", "super-kasir"))
	app.Delete("/api/suppliers/:id", http.RequireRoles(authService, "superadmin", "admin"))
	// Inbox Persetujuan Hapus Pengeluaran:
	// - Kasir / Super-Kasir / Super-Subkasir bisa mengajukan hapus pengeluaran (masuk Inbox Pending)
	// - Admin & Super Admin langsung auto-approve serta berwenang menyetujui / menolak pengajuan
	app.Get("/api/expenses/delete-requests", http.RequireRoles(authService, "superadmin", "admin", "super-kasir", "super-subkasir", "kasir", "akuntan"))
	app.Post("/api/expenses/delete-requests", http.RequireRoles(authService, "superadmin", "admin", "super-kasir", "super-subkasir", "kasir"))
	app.Post("/api/expenses/delete-requests/:reqId/approve", http.RequireRoles(authService, "superadmin", "admin"))
	app.Post("/api/expenses/delete-requests/:reqId/reject", http.RequireRoles(authService, "superadmin", "admin"))
	app.Post("/api/expenses/delete-requests/:reqId/cancel", http.RequireRoles(authService, "superadmin", "admin", "super-kasir", "super-subkasir", "kasir"))
	app.Delete("/api/expenses/:id", http.RequireRoles(authService, "superadmin", "admin", "super-kasir", "super-subkasir", "kasir"))
	// Inbox Persetujuan Hapus Penjualan & Retur:
	// - Kasir / Super-Kasir / Super-Subkasir bisa mengajukan hapus penjualan & retur (masuk Inbox Pending)
	// - Admin & Super Admin langsung auto-approve serta berwenang menyetujui / menolak pengajuan
	app.Get("/api/approvals/summary", http.RequireRoles(authService, "superadmin", "admin", "super-kasir", "super-subkasir", "kasir", "akuntan"))
	app.Get("/api/sales/delete-requests", http.RequireRoles(authService, "superadmin", "admin", "super-kasir", "super-subkasir", "kasir", "akuntan"))
	app.Post("/api/sales/delete-requests", http.RequireRoles(authService, "superadmin", "admin", "super-kasir", "super-subkasir", "kasir"))
	app.Post("/api/sales/delete-requests/:reqId/approve", http.RequireRoles(authService, "superadmin", "admin"))
	app.Post("/api/sales/delete-requests/:reqId/reject", http.RequireRoles(authService, "superadmin", "admin"))
	app.Post("/api/sales/delete-requests/:reqId/cancel", http.RequireRoles(authService, "superadmin", "admin", "super-kasir", "super-subkasir", "kasir"))
	app.Delete("/api/sales/*", http.RequireRoles(authService, "superadmin", "admin", "super-kasir", "super-subkasir", "kasir"))
	app.Post("/api/retur", http.RequireRoles(authService, "superadmin", "admin", "super-kasir", "super-subkasir", "kasir"))
	app.Post("/api/retur/direct", http.RequireRoles(authService, "superadmin", "admin", "super-kasir", "super-subkasir", "kasir"))
	app.Post("/api/retur/:id/approve", http.RequireRoles(authService, "superadmin", "admin"))
	app.Post("/api/retur/:id/reject", http.RequireRoles(authService, "superadmin", "admin"))
	app.Post("/api/retur/:id/cancel", http.RequireRoles(authService, "superadmin", "admin", "super-kasir", "super-subkasir", "kasir"))
	app.Put("/api/retur/:id/batal", http.RequireRoles(authService, "superadmin", "admin"))
	app.Put("/api/retur/:id/*", http.RequireRoles(authService, "superadmin", "admin", "super-kasir", "super-subkasir"))
	app.Post("/api/attendance", http.RequireRoles(authService, "superadmin", "admin"))
	app.Put("/api/attendance/:id", http.RequireRoles(authService, "superadmin", "admin"))
	app.Delete("/api/attendance/:id", http.RequireRoles(authService, "superadmin", "admin"))

	// Status antrean semaphore upload foto (ringan, tanpa query DB, untuk UX loading antrean di frontend)
	app.Get("/api/uploads/status", http.UploadQueueStatusHandler)

	// --- Registrasi Routes Bisnis ---
	trxHandler.RegisterRoutes(app)
	masterHandler.RegisterRoutes(app)
	prodHandler.RegisterRoutes(app)
	purchaseHandler.RegisterRoutes(app)
	expenseHandler.RegisterRoutes(app)
	authHandler.RegisterRoutes(app)
	returHandler.RegisterRoutes(app)
	attendanceHandler.RegisterRoutes(app)
	accountingHandler.RegisterRoutes(app)
	analyticsHandler.RegisterRoutes(app)
	supplierHandler.RegisterRoutes(app)
	opnameHandler.RegisterRoutes(app)
	presenceHandler.RegisterRoutes(app)

	// Layani frontend static files hanya pada pengembangan lokal (production di-host di Vercel)
	if !service.IsProductionEnv() {
		app.Static("/", "../langgeng-frontend-main")
	}

	port := os.Getenv("PORT")
	if port == "" {
		port = "4000"
	}

	log.Fatal(app.Listen(":" + port))
}

func Init() {
	initEnv()
	db.New()
}

func initEnv() {
	err := godotenv.Load()
	if err != nil {
		log.Println(".env file not found, using system environment variables")
	}
}
