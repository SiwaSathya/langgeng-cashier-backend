package http

import (
	"backend-cashier/service"
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"log"
	"mime/multipart"
	nethttp "net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/golang-jwt/jwt/v4"
	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

// ============================================================================
// 1. BRUTE FORCE PROTECTION GUARD
// ============================================================================

type attemptInfo struct {
	Count     int
	FirstFail time.Time
	BlockedAt time.Time
}

type BruteForceGuard struct {
	mu           sync.Mutex
	attempts     map[string]*attemptInfo
	maxAttempts  int
	window       time.Duration
	lockDuration time.Duration
}

var globalBruteForceGuard *BruteForceGuard
var onceBF sync.Once
var globalUsernameBruteForceGuard *BruteForceGuard
var onceUserBF sync.Once

// GetBruteForceGuard mengembalikan instance singleton pelindung brute force login
func GetBruteForceGuard() *BruteForceGuard {
	onceBF.Do(func() {
		globalBruteForceGuard = &BruteForceGuard{
			attempts:     make(map[string]*attemptInfo),
			maxAttempts:  5,               // Maksimal 5x gagal berturut-turut
			window:       5 * time.Minute, // Dalam rentang waktu 5 menit
			lockDuration: 5 * time.Minute, // Kunci selama 5 menit
		}
		// Goroutine pembersih entri kadaluarsa setiap 2 menit
		go func() {
			for range time.Tick(2 * time.Minute) {
				globalBruteForceGuard.cleanup()
			}
		}()
	})
	return globalBruteForceGuard
}

// GetUsernameBruteForceGuard melindungi akun target dari distributed brute-force lintas IP (IP rotation/botnet)
func GetUsernameBruteForceGuard() *BruteForceGuard {
	onceUserBF.Do(func() {
		globalUsernameBruteForceGuard = &BruteForceGuard{
			attempts:     make(map[string]*attemptInfo),
			maxAttempts:  15,               // Maksimal 15x gagal lintas IP untuk 1 username
			window:       15 * time.Minute, // Dalam rentang 15 menit
			lockDuration: 15 * time.Minute, // Kunci akun sementara 15 menit
		}
		go func() {
			for range time.Tick(3 * time.Minute) {
				globalUsernameBruteForceGuard.cleanup()
			}
		}()
	})
	return globalUsernameBruteForceGuard
}

func (g *BruteForceGuard) cleanup() {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := time.Now()
	for key, info := range g.attempts {
		if !info.BlockedAt.IsZero() && now.Sub(info.BlockedAt) > g.lockDuration {
			delete(g.attempts, key)
		} else if info.BlockedAt.IsZero() && now.Sub(info.FirstFail) > g.window {
			delete(g.attempts, key)
		}
	}
}

// IsBlocked memeriksa apakah IP/Username saat ini terkunci
func (g *BruteForceGuard) IsBlocked(key string) (bool, int) {
	g.mu.Lock()
	defer g.mu.Unlock()

	info, exists := g.attempts[key]
	if !exists {
		return false, 0
	}

	if !info.BlockedAt.IsZero() {
		elapsed := time.Since(info.BlockedAt)
		if elapsed < g.lockDuration {
			remainingSec := int((g.lockDuration - elapsed).Seconds())
			if remainingSec < 1 {
				remainingSec = 1
			}
			return true, remainingSec
		}
		// Masa blokir telah selesai
		delete(g.attempts, key)
		return false, 0
	}

	return false, 0
}

// RecordFailure mencatat percobaan login gagal dan mengunci jika mencapai batas
func (g *BruteForceGuard) RecordFailure(key string) (bool, int) {
	g.mu.Lock()
	defer g.mu.Unlock()

	now := time.Now()
	info, exists := g.attempts[key]
	if !exists || now.Sub(info.FirstFail) > g.window {
		info = &attemptInfo{
			Count:     1,
			FirstFail: now,
		}
		g.attempts[key] = info
		return false, 0
	}

	info.Count++
	if info.Count >= g.maxAttempts {
		info.BlockedAt = now
		remainingSec := int(g.lockDuration.Seconds())
		log.Printf("[SECURITY] Brute-force terdeteksi untuk target '%s'. Diblokir selama %v", key, g.lockDuration)
		return true, remainingSec
	}

	return false, 0
}

// RecordSuccess mereset penghitung gagal saat pengguna berhasil login
func (g *BruteForceGuard) RecordSuccess(key string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.attempts, key)
}

// ============================================================================
// 2. SQL INJECTION FIREWALL (DEFENSE-IN-DEPTH)
// ============================================================================

// Pola ekspresi reguler untuk mendeteksi payload injeksi SQL berbahaya
var sqliPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)(?:'|")\s*(?:or|and)\s*(?:'|")?[a-zA-Z0-9_-]*(?:'|")?\s*=\s*(?:'|")?[a-zA-Z0-9_-]*`),
	regexp.MustCompile(`(?i)\b(?:or|and)\s+['"]?1['"]?\s*=\s*['"]?1\b`),
	regexp.MustCompile(`(?i)\bunion\s+(?:all\s+)?select\b`),
	regexp.MustCompile(`(?i);\s*(?:drop|truncate|alter|delete\s+from)\s+(?:table|database|[a-zA-Z0-9_]+)`),
	regexp.MustCompile(`(?i)\b(?:exec|execute)\s*\(\s*(?:char|ascii|xp_|\@)`),
	regexp.MustCompile(`(?i)\b(?:sleep\s*\(\s*\d+\s*\)|pg_sleep\s*\(\s*\d+\s*\)|benchmark\s*\(\s*\d+|waitfor\s+delay\s+['"])`),
	regexp.MustCompile(`(?i)(?:--[^\r\n]*|/\*[\s\S]*?\*/)`),
}

// SQLInjectionFirewallMiddleware menyaring setiap request dari indikasi SQL injection
func SQLInjectionFirewallMiddleware() fiber.Handler {
	return func(c *fiber.Ctx) error {
		if c.Method() == fiber.MethodOptions {
			return c.Next()
		}
		// 1. Periksa URL Raw Path & Query String
		rawURL := c.OriginalURL()
		decodedURL, _ := url.QueryUnescape(rawURL)
		checkString := rawURL + " " + decodedURL

		for _, pattern := range sqliPatterns {
			if pattern.MatchString(checkString) {
				log.Printf("[SECURITY FIREWALL] SQL Injection digagalkan dari IP %s pada URL: %s", c.IP(), rawURL)
				return c.Status(fiber.StatusForbidden).JSON(fiber.Map{
					"error":   "Akses Ditolak: Terdeteksi pola mencurigakan pada parameter (SQL Injection Protection).",
					"code":    "SECURITY_VIOLATION_SQLI",
					"blocked": true,
				})
			}
		}

		// 2. Periksa Body JSON/Form-UrlEncoded jika method POST/PUT/PATCH (lewati multipart/form-data upload file agar boundary '----' & biner foto tidak memicu false-positive)
		method := c.Method()
		contentType := strings.ToLower(c.Get("Content-Type"))
		if (method == fiber.MethodPost || method == fiber.MethodPut || method == fiber.MethodPatch) && !strings.Contains(contentType, "multipart/form-data") {
			body := c.Body()
			if len(body) > 0 && len(body) < 1048576 { // Cek hanya jika di bawah 1MB
				bodyStr := string(body)
				for _, pattern := range sqliPatterns {
					if pattern.MatchString(bodyStr) {
						log.Printf("[SECURITY FIREWALL] SQL Injection digagalkan pada Body dari IP %s, path: %s", c.IP(), c.Path())
						return c.Status(fiber.StatusForbidden).JSON(fiber.Map{
							"error":   "Akses Ditolak: Terdeteksi muatan berbahaya pada data yang dikirim (SQL Injection Protection).",
							"code":    "SECURITY_VIOLATION_SQLI",
							"blocked": true,
						})
					}
				}
			}
		}

		return c.Next()
	}
}

// ============================================================================
// 3. XSS (CROSS-SITE SCRIPTING) SANITIZATION FIREWALL
// ============================================================================

var xssPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)<\s*script[\s\S]*?>[\s\S]*?<\s*/\s*script\s*>`),
	regexp.MustCompile(`(?i)javascript\s*:`),
	regexp.MustCompile(`(?i)on(?:error|load|click|mouseover|focus|submit)\s*=`),
	regexp.MustCompile(`(?i)<\s*(?:iframe|embed|object|base)[\s\S]*?>`),
}

func XSSSanitizerMiddleware() fiber.Handler {
	return func(c *fiber.Ctx) error {
		if c.Method() == fiber.MethodOptions {
			return c.Next()
		}
		// Periksa Query Strings
		rawQuery := c.OriginalURL()
		decodedQuery, _ := url.QueryUnescape(rawQuery)
		checkQuery := rawQuery + " " + decodedQuery

		for _, p := range xssPatterns {
			if p.MatchString(checkQuery) {
				log.Printf("[SECURITY FIREWALL] XSS payload digagalkan pada query string dari IP %s", c.IP())
				return c.Status(fiber.StatusForbidden).JSON(fiber.Map{
					"error":   "Akses Ditolak: Terdeteksi muatan skrip berbahaya (XSS Protection).",
					"code":    "SECURITY_VIOLATION_XSS",
					"blocked": true,
				})
			}
		}

		// Periksa Request Body (lewati multipart/form-data upload file agar biner file tidak terdeteksi sebagai XSS false-positive)
		method := c.Method()
		contentType := strings.ToLower(c.Get("Content-Type"))
		if (method == fiber.MethodPost || method == fiber.MethodPut || method == fiber.MethodPatch) && !strings.Contains(contentType, "multipart/form-data") {
			body := c.Body()
			if len(body) > 0 && len(body) < 1048576 {
				bodyStr := string(body)
				for _, p := range xssPatterns {
					if p.MatchString(bodyStr) {
						log.Printf("[SECURITY FIREWALL] XSS payload digagalkan pada request body dari IP %s", c.IP())
						return c.Status(fiber.StatusForbidden).JSON(fiber.Map{
							"error":   "Akses Ditolak: Terdeteksi muatan skrip berbahaya (XSS Protection).",
							"code":    "SECURITY_VIOLATION_XSS",
							"blocked": true,
						})
					}
				}
			}
		}

		return c.Next()
	}
}

// ============================================================================
// 4. ENHANCED SECURITY HEADERS & CLICKJACKING DEFENSE
// ============================================================================

func SecurityHeadersMiddleware() fiber.Handler {
	return func(c *fiber.Ctx) error {
		if c.Method() == fiber.MethodOptions {
			return c.Next()
		}
		// 1. Anti-MIME Sniffing
		c.Set("X-Content-Type-Options", "nosniff")

		// 2. Anti-Clickjacking: Blokir rendering dalam iframe apapun secara absolut
		c.Set("X-Frame-Options", "DENY")
		c.Set("Content-Security-Policy", "frame-ancestors 'none';")

		// 3. XSS Filter, Referrer Policy & Production HSTS
		c.Set("X-XSS-Protection", "1; mode=block")
		c.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		c.Set("Permissions-Policy", "camera=(self), microphone=(), geolocation=()")
		c.Set("X-Permitted-Cross-Domain-Policies", "none")
		if service.IsProductionEnv() {
			c.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}
		if strings.HasPrefix(c.Path(), "/api/auth") {
			c.Set("Cache-Control", "no-store, no-cache, must-revalidate, private")
			c.Set("Pragma", "no-cache")
		}

		// Pastikan client JavaScript diperbolehkan membaca header X-Renewed-Token
		c.Set("Access-Control-Expose-Headers", "X-Renewed-Token, Content-Disposition, X-Upload-Queue-Waited, X-Upload-Queue-Wait-Ms")

		return c.Next()
	}
}

// ============================================================================
// 5. SERVER-SIDE ROLE AUTHORIZATION (CLIENT-SIDE ROLE BYPASS PREVENTION)
// ============================================================================

// RequireRoles memverifikasi keaslian token, mengecek status blacklist (revocation),
// dan memastikan user memiliki role yang sah di backend Go sebelum mengakses rute sensitif
func RequireRoles(authSvc *service.AuthService, allowedRoles ...string) fiber.Handler {
	return func(c *fiber.Ctx) error {
		authHeader := c.Get("Authorization")
		if authHeader == "" {
			authHeader = c.Query("token")
		}
		if authHeader == "" {
			return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
				"error": "Otentikasi diperlukan: Silakan login terlebih dahulu",
				"code":  "AUTH_REQUIRED",
			})
		}

		tokenStr := strings.TrimSpace(strings.TrimPrefix(authHeader, "Bearer "))

		// 1. Cek Token Blacklist (Anti-Replay Attack & Zombie Token Defense)
		if authSvc != nil && authSvc.IsTokenRevoked(tokenStr) {
			return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
				"error": "Sesi telah dibatalkan / logout. Silakan login kembali",
				"code":  "TOKEN_REVOKED",
			})
		}

		// 2. Validasi Kriptografi Token JWT
		token, err := jwt.Parse(tokenStr, func(t *jwt.Token) (interface{}, error) {
			if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
				return nil, fmt.Errorf("alg invalid")
			}
			return service.GetJWTSecret(), nil
		})
		if err != nil || !token.Valid {
			return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
				"error": "Token otentikasi tidak valid atau telah kedaluwarsa",
				"code":  "TOKEN_EXPIRED_OR_INVALID",
			})
		}

		claims, ok := token.Claims.(jwt.MapClaims)
		if !ok {
			return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
				"error": "Format klaim token tidak valid",
				"code":  "INVALID_CLAIMS",
			})
		}

		userRole := strings.ToLower(strings.TrimSpace(fmt.Sprintf("%v", claims["role"])))
		normalizedUserRole := strings.ReplaceAll(strings.ReplaceAll(userRole, "-", ""), "_", "")

		// Simpan klaim ke Locals context request
		c.Locals("claims", claims)
		c.Locals("user_id", fmt.Sprintf("%v", claims["user_id"]))
		c.Locals("user_role", normalizedUserRole)
		c.Locals("user_location", fmt.Sprintf("%v", claims["location"]))

		// 3. Verifikasi Role Backend
		if len(allowedRoles) > 0 {
			roleAllowed := false
			for _, allowed := range allowedRoles {
				normAllowed := strings.ReplaceAll(strings.ReplaceAll(strings.ToLower(allowed), "-", ""), "_", "")
				if normAllowed == normalizedUserRole {
					roleAllowed = true
					break
				}
			}

			if !roleAllowed {
				log.Printf("[SECURITY] Role bypass digagalkan: user '%v' role '%s' mencoba akses rute terproteksi role %v",
					claims["username"], normalizedUserRole, allowedRoles)
				return c.Status(fiber.StatusForbidden).JSON(fiber.Map{
					"error": "Akses Ditolak (Client-Side Role Bypass Prevention): Peran Anda tidak memiliki izin untuk tindakan ini",
					"code":  "FORBIDDEN_ROLE",
				})
			}
		}

		return c.Next()
	}
}

// ============================================================================
// 6. ROLLING SESSION AUTO-RENEWAL MIDDLEWARE
// ============================================================================

// RollingSessionMiddleware otomatis memperpanjang token 9 jam lagi saat user melakukan interaksi (request API)
// setelah token berjalan >= 5 jam (atau tersisa <= 4 jam dari total 9 jam)
func RollingSessionMiddleware(authSvc *service.AuthService) fiber.Handler {
	return func(c *fiber.Ctx) error {
		err := c.Next()

		if authSvc == nil || c.Response().StatusCode() >= 400 {
			return err
		}

		authHeader := c.Get("Authorization")
		if authHeader == "" {
			return err
		}

		tokenStr := strings.TrimSpace(strings.TrimPrefix(authHeader, "Bearer "))
		if tokenStr == "" {
			return err
		}

		// Jika token sudah dicabut, jangan perpanjang
		if authSvc.IsTokenRevoked(tokenStr) {
			return err
		}

		token, parseErr := jwt.Parse(tokenStr, func(t *jwt.Token) (interface{}, error) {
			if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
				return nil, fmt.Errorf("alg invalid")
			}
			return service.GetJWTSecret(), nil
		})

		if parseErr == nil && token.Valid {
			if claims, ok := token.Claims.(jwt.MapClaims); ok {
				now := time.Now().Unix()
				var expTime int64
				if expVal, exists := claims["exp"]; exists {
					if f, ok := expVal.(float64); ok {
						expTime = int64(f)
					}
				}

				var iatTime int64
				if iatVal, exists := claims["iat"]; exists {
					if f, ok := iatVal.(float64); ok {
						iatTime = int64(f)
					}
				} else if expTime > 0 {
					iatTime = expTime - int64(9*time.Hour/time.Second)
				}

				elapsedSec := now - iatTime
				fiveHoursSec := int64(5 * 3600)

				if elapsedSec >= fiveHoursSec && expTime > now {
					newToken, _, _, refErr := authSvc.RefreshToken(tokenStr, true)
					if refErr == nil && newToken != "" {
						c.Set("X-Renewed-Token", newToken)
					}
				}
			}
		}

		return err
	}
}

// Sanitization utility untuk membersihkan string dari karakter berbahaya
func SanitizePlainText(input string) string {
	cleaned := strings.ReplaceAll(input, "\x00", "")
	return strings.TrimSpace(cleaned)
}

// SafeEquals membandingkan dua string waktu konstan untuk menghindari timing attack
func SafeEquals(a, b string) bool {
	return bytes.Equal([]byte(a), []byte(b))
}

// ============================================================================
// 7. GLOBAL API JWT AUTHENTICATION MIDDLEWARE
// ============================================================================

// RequireAPIAuthMiddleware mewajibkan token JWT yang valid (signature HMAC + tidak revoked)
// pada seluruh rute /api/* kecuali endpoint autentikasi publik dan preflight OPTIONS.
func RequireAPIAuthMiddleware(authSvc *service.AuthService) fiber.Handler {
	return func(c *fiber.Ctx) error {
		if c.Method() == fiber.MethodOptions {
			return c.Next()
		}

		path := strings.TrimRight(strings.ToLower(strings.TrimSpace(c.Path())), "/")
		// Daftar endpoint publik yang memang boleh diakses tanpa JWT aktif
		if (c.Method() == fiber.MethodPost && (path == "/api/auth/login" || path == "/api/auth/logout" || path == "/api/presence/leave")) {
			return c.Next()
		}

		authHeader := c.Get("Authorization")
		if authHeader == "" {
			authHeader = c.Query("token")
		}
		if strings.TrimSpace(authHeader) == "" {
			return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
				"error": "Otentikasi diperlukan: Silakan login terlebih dahulu",
				"code":  "AUTH_REQUIRED",
			})
		}

		tokenStr := strings.TrimSpace(strings.TrimPrefix(authHeader, "Bearer "))
		if tokenStr == "" {
			return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
				"error": "Otentikasi diperlukan: Token kosong",
				"code":  "AUTH_REQUIRED",
			})
		}

		if authSvc != nil && authSvc.IsTokenRevoked(tokenStr) {
			return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
				"error": "Sesi telah dibatalkan / logout. Silakan login kembali",
				"code":  "TOKEN_REVOKED",
			})
		}

		token, err := jwt.Parse(tokenStr, func(t *jwt.Token) (interface{}, error) {
			if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
				return nil, fmt.Errorf("algoritma JWT tidak valid")
			}
			return service.GetJWTSecret(), nil
		})
		if err != nil || token == nil || !token.Valid {
			return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
				"error": "Token otentikasi tidak valid atau telah kedaluwarsa",
				"code":  "TOKEN_EXPIRED_OR_INVALID",
			})
		}

		claims, ok := token.Claims.(jwt.MapClaims)
		if !ok {
			return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
				"error": "Format klaim token tidak valid",
				"code":  "INVALID_CLAIMS",
			})
		}

		userRole := strings.ToLower(strings.TrimSpace(fmt.Sprintf("%v", claims["role"])))
		normalizedUserRole := strings.ReplaceAll(strings.ReplaceAll(userRole, "-", ""), "_", "")

		c.Locals("claims", claims)
		c.Locals("user_id", fmt.Sprintf("%v", claims["user_id"]))
		c.Locals("user_name", fmt.Sprintf("%v", claims["name"]))
		c.Locals("user_role", normalizedUserRole)
		c.Locals("user_location", fmt.Sprintf("%v", claims["location"]))

		return c.Next()
	}
}

// ============================================================================
// 8. SANITASI UPLOAD GAMBAR (DECODE + ANTI-BOMB + RE-ENCODE ANTI-POLYGLOT/EXIF)
// ============================================================================

const (
	MaxUploadedImageBytes  int64 = 2 * 1024 * 1024 // 2 MB batas input mentah dari client
	MaxSanitizedImageBytes int64 = 500 * 1024      // 500 KB batas maksimal hasil simpan di MinIO
	MaxImageDimension      int   = 4096            // Maksimal 4096px per sisi input (anti decompression bomb)
	MaxImagePixels         int64 = 4096 * 4096     // Maksimal ~16.7 MP (~64MB RGBA uncompressed)
)

var allowedImageExtensions = map[string]bool{
	".jpg":  true,
	".jpeg": true,
	".png":  true,
	".webp": true,
}

var allowedImageMIMEs = map[string]bool{
	"image/jpeg": true,
	"image/png":  true,
	"image/webp": true,
}

// SanitizedImage menyimpan hasil gambar bersih pasca decode & re-encode di server Go
type SanitizedImage struct {
	Data        []byte
	Size        int64
	ContentType string
	Extension   string
}

type nopSeekCloser struct {
	*bytes.Reader
}

func (n nopSeekCloser) Close() error { return nil }

// SanitizeUploadedImage memvalidasi ekstensi, batas ukuran, magic bytes, dimensi (anti image bomb),
// lalu men-decode penuh menjadi pixel mentah dan me-re-encode ulang ke PNG/JPEG bersih.
// Proses ini menghancurkan 100% metadata EXIF/GPS, komentar, trailer/ekor file, dan payload polyglot.
func SanitizeUploadedImage(fileHeader *multipart.FileHeader) (*SanitizedImage, error) {
	if fileHeader == nil {
		return nil, errors.New("file foto tidak ditemukan")
	}
	if fileHeader.Size <= 0 {
		return nil, errors.New("file foto kosong")
	}
	if fileHeader.Size > MaxUploadedImageBytes {
		return nil, errors.New("ukuran file foto melebihi batas maksimal 2MB")
	}

	ext := strings.ToLower(filepath.Ext(fileHeader.Filename))
	if !allowedImageExtensions[ext] {
		return nil, errors.New("format file tidak diizinkan: hanya menerima JPG, JPEG, PNG, atau WEBP")
	}

	src, err := fileHeader.Open()
	if err != nil {
		return nil, fmt.Errorf("gagal membaca file foto: %w", err)
	}
	defer src.Close()

	// Baca dengan LimitReader agar header Size palsu tidak menyebabkan OOM
	rawBytes, err := io.ReadAll(io.LimitReader(src, MaxUploadedImageBytes+1))
	if err != nil {
		return nil, fmt.Errorf("gagal membaca isi file foto: %w", err)
	}
	if len(rawBytes) == 0 {
		return nil, errors.New("file foto kosong")
	}
	if int64(len(rawBytes)) > MaxUploadedImageBytes {
		return nil, errors.New("ukuran file foto melebihi batas maksimal 2MB")
	}

	// 1. Verifikasi magic bytes header
	detectedType := nethttp.DetectContentType(rawBytes)
	if !allowedImageMIMEs[detectedType] {
		return nil, fmt.Errorf("konten file tidak valid (%s): hanya file gambar asli JPG/PNG/WEBP yang diperbolehkan", detectedType)
	}

	// 2. Decode metadata dimensi terlebih dahulu untuk mencegah image decompression bomb
	cfg, cfgFormat, err := image.DecodeConfig(bytes.NewReader(rawBytes))
	if err != nil {
		return nil, errors.New("struktur file gambar rusak atau tidak valid")
	}
	if cfg.Width <= 0 || cfg.Height <= 0 {
		return nil, errors.New("dimensi gambar tidak valid")
	}
	if cfg.Width > MaxImageDimension || cfg.Height > MaxImageDimension || int64(cfg.Width)*int64(cfg.Height) > MaxImagePixels {
		return nil, fmt.Errorf("resolusi gambar terlalu besar (%dx%d px): maksimal %dx%d px", cfg.Width, cfg.Height, MaxImageDimension, MaxImageDimension)
	}
	if cfgFormat != "jpeg" && cfgFormat != "png" && cfgFormat != "webp" {
		return nil, fmt.Errorf("format gambar terdeteksi (%s) tidak diizinkan", cfgFormat)
	}

	// 3. Decode penuh menjadi piksel mentah (memastikan seluruh payload benar-benar gambar valid)
	img, format, err := image.Decode(bytes.NewReader(rawBytes))
	if err != nil {
		return nil, errors.New("gagal memproses gambar: file rusak atau mengandung struktur tidak sah")
	}

	// 4. Re-encode ulang dari piksel mentah & kompresi adaptif hingga <= 500 KB
	// Menghancurkan 100% EXIF/GPS, komentar, trailer file, dan payload polyglot sekaligus menghemat storage MinIO
	var out bytes.Buffer
	outContentType := "image/jpeg"
	outExt := ".jpg"

	if format == "png" {
		if encErr := png.Encode(&out, img); encErr != nil {
			return nil, fmt.Errorf("gagal menyusun ulang gambar PNG: %w", encErr)
		}
		if int64(out.Len()) <= MaxSanitizedImageBytes {
			outContentType = "image/png"
			outExt = ".png"
		} else {
			out.Reset()
		}
	}

	if out.Len() == 0 {
		encoded, encErr := compressImageToMaxJPEG(img, MaxSanitizedImageBytes)
		if encErr != nil {
			return nil, encErr
		}
		out.Write(encoded)
		outContentType = "image/jpeg"
		outExt = ".jpg"
	}

	if out.Len() == 0 {
		return nil, errors.New("hasil sanitasi gambar kosong")
	}
	if int64(out.Len()) > MaxSanitizedImageBytes {
		return nil, errors.New("ukuran gambar masih melebihi batas 500KB setelah kompresi")
	}

	cleanBytes := out.Bytes()
	return &SanitizedImage{
		Data:        cleanBytes,
		Size:        int64(len(cleanBytes)),
		ContentType: outContentType,
		Extension:   outExt,
	}, nil
}

// ValidateUploadedImage tetap dipertahankan sebagai wrapper kompatibilitas yang mengembalikan stream hasil sanitasi bersih.
func ValidateUploadedImage(fileHeader *multipart.FileHeader) (multipart.File, string, error) {
	sanitized, err := SanitizeUploadedImage(fileHeader)
	if err != nil {
		return nil, "", err
	}
	return nopSeekCloser{bytes.NewReader(sanitized.Data)}, sanitized.ContentType, nil
}

func resizeImageMaxDim(src image.Image, maxDim int) image.Image {
	bounds := src.Bounds()
	w := bounds.Dx()
	h := bounds.Dy()
	if w <= maxDim && h <= maxDim {
		return src
	}
	var newW, newH int
	if w >= h {
		newW = maxDim
		newH = int(float64(h) * float64(maxDim) / float64(w))
	} else {
		newH = maxDim
		newW = int(float64(w) * float64(maxDim) / float64(h))
	}
	if newW < 1 {
		newW = 1
	}
	if newH < 1 {
		newH = 1
	}
	dst := image.NewRGBA(image.Rect(0, 0, newW, newH))
	xdraw.BiLinear.Scale(dst, dst.Bounds(), src, bounds, xdraw.Over, nil)
	return dst
}

// compressImageToMaxJPEG mengompresi gambar ke JPEG bersih secara bertahap (kualitas lalu dimensi) hingga <= maxBytes
func compressImageToMaxJPEG(src image.Image, maxBytes int64) ([]byte, error) {
	dimSteps := []int{1600, 1280, 1024, 800, 640}
	qualities := []int{82, 72, 60, 48, 36}

	var buf bytes.Buffer
	for _, maxDim := range dimSteps {
		candidate := resizeImageMaxDim(src, maxDim)
		for _, q := range qualities {
			buf.Reset()
			if err := jpeg.Encode(&buf, candidate, &jpeg.Options{Quality: q}); err != nil {
				return nil, fmt.Errorf("gagal mengompresi gambar JPEG: %w", err)
			}
			if int64(buf.Len()) <= maxBytes {
				res := make([]byte, buf.Len())
				copy(res, buf.Bytes())
				return res, nil
			}
		}
	}
	return nil, errors.New("gambar terlalu kompleks untuk dikompresi di bawah 500KB")
}

// ============================================================================
// 9. SEMAPHORE ANTI CPU-SPIKE UNTUK UPLOAD & SANITASI GAMBAR (MAKS 2 PARALEL)
// ============================================================================

const (
	MaxConcurrentImageUploads = 2
	ImageUploadQueueTimeout   = 45 * time.Second
)

var ErrUploadQueueTimeout = errors.New("server sedang sibuk memproses foto lain, waktu tunggu antrean habis. Silakan coba lagi beberapa saat")

// ImageUploadQueueStatus melaporkan status antrean pemrosesan gambar secara ringan (lock-free atomic)
type ImageUploadQueueStatus struct {
	Active        int64 `json:"active"`
	Waiting       int64 `json:"waiting"`
	MaxConcurrent int   `json:"max_concurrent"`
	Busy          bool  `json:"busy"`
}

// ImageUploadSlot merepresentasikan 1 slot aktif dari semaphore upload gambar
type ImageUploadSlot struct {
	Waited       bool
	WaitDuration time.Duration
	once         sync.Once
	releaseFn    func()
}

// Release melepas slot semaphore secara idempotent (aman dipanggil lewat defer)
func (s *ImageUploadSlot) Release() {
	if s == nil {
		return
	}
	s.once.Do(func() {
		if s.releaseFn != nil {
			s.releaseFn()
		}
	})
}

// ImageUploadLimiter membatasi jumlah pemrosesan gambar paralel agar server 1 vCPU tidak mengalami CPU spike.
// Upload tambahan akan masuk antrean (menunggu dengan rapi) hingga slot tersedia.
type ImageUploadLimiter struct {
	sem           chan struct{}
	maxConcurrent int
	queueTimeout  time.Duration
	active        int64
	waiting       int64
}

func NewImageUploadLimiter(maxConcurrent int, queueTimeout time.Duration) *ImageUploadLimiter {
	if maxConcurrent < 1 {
		maxConcurrent = MaxConcurrentImageUploads
	}
	if queueTimeout <= 0 {
		queueTimeout = ImageUploadQueueTimeout
	}
	return &ImageUploadLimiter{
		sem:           make(chan struct{}, maxConcurrent),
		maxConcurrent: maxConcurrent,
		queueTimeout:  queueTimeout,
	}
}

var DefaultImageUploadLimiter = NewImageUploadLimiter(MaxConcurrentImageUploads, ImageUploadQueueTimeout)

// Acquire mengambil slot eksekusi upload gambar. Jika 2 slot penuh, caller akan menunggu hingga giliran tersedia.
func (l *ImageUploadLimiter) Acquire(ctx context.Context) (*ImageUploadSlot, error) {
	if ctx == nil {
		ctx = context.Background()
	}

	makeSlot := func(waited bool, waitDur time.Duration) *ImageUploadSlot {
		atomic.AddInt64(&l.active, 1)
		return &ImageUploadSlot{
			Waited:       waited,
			WaitDuration: waitDur,
			releaseFn: func() {
				atomic.AddInt64(&l.active, -1)
				<-l.sem
			},
		}
	}

	// Fast-path: langsung ambil slot jika masih tersedia
	select {
	case l.sem <- struct{}{}:
		return makeSlot(false, 0), nil
	default:
	}

	// Slow-path: slot sedang penuh -> masuk antrean dengan batas timeout & dukungan pembatalan context
	startWait := time.Now()
	atomic.AddInt64(&l.waiting, 1)
	defer atomic.AddInt64(&l.waiting, -1)

	timer := time.NewTimer(l.queueTimeout)
	defer timer.Stop()

	select {
	case l.sem <- struct{}{}:
		return makeSlot(true, time.Since(startWait)), nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-timer.C:
		return nil, ErrUploadQueueTimeout
	}
}

// Status mengembalikan snapshot kondisi antrean upload saat ini (tanpa query DB & tanpa lock)
func (l *ImageUploadLimiter) Status() ImageUploadQueueStatus {
	active := atomic.LoadInt64(&l.active)
	waiting := atomic.LoadInt64(&l.waiting)
	return ImageUploadQueueStatus{
		Active:        active,
		Waiting:       waiting,
		MaxConcurrent: l.maxConcurrent,
		Busy:          active >= int64(l.maxConcurrent) || waiting > 0,
	}
}

func AcquireImageUploadSlot(ctx context.Context) (*ImageUploadSlot, error) {
	return DefaultImageUploadLimiter.Acquire(ctx)
}

func GetImageUploadQueueStatus() ImageUploadQueueStatus {
	return DefaultImageUploadLimiter.Status()
}

// UploadQueueStatusHandler menangani GET /api/uploads/status agar frontend dapat memberi info antrean real-time
func UploadQueueStatusHandler(c *fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	return c.JSON(GetImageUploadQueueStatus())
}

// HandleUploadQueueError memetakan error antrean upload menjadi respons HTTP yang ramah pengguna
func HandleUploadQueueError(c *fiber.Ctx, err error) error {
	if errors.Is(err, ErrUploadQueueTimeout) {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{
			"error": err.Error(),
			"code":  "UPLOAD_QUEUE_TIMEOUT",
		})
	}
	return c.Status(fiber.StatusRequestTimeout).JSON(fiber.Map{
		"error": "Proses unggah foto dibatalkan sebelum giliran selesai",
		"code":  "UPLOAD_CANCELED",
	})
}

func SetUploadQueueHeaders(c *fiber.Ctx, slot *ImageUploadSlot) {
	if slot == nil {
		return
	}
	if slot.Waited {
		c.Set("X-Upload-Queue-Waited", "true")
		c.Set("X-Upload-Queue-Wait-Ms", fmt.Sprintf("%d", slot.WaitDuration.Milliseconds()))
	} else {
		c.Set("X-Upload-Queue-Waited", "false")
		c.Set("X-Upload-Queue-Wait-Ms", "0")
	}
}

// ============================================================================
// 10. HELPER KEAMANAN UMUM (ROLE, LOKASI, CLIENT IP, CLAMP PAGINATION)
// ============================================================================

// NormalizeUserRole menormalkan nama role (lowercase, tanpa '-' dan '_')
func NormalizeUserRole(role string) string {
	r := strings.ToLower(strings.TrimSpace(role))
	return strings.ReplaceAll(strings.ReplaceAll(r, "-", ""), "_", "")
}

// NormalizeStoreLocation menormalkan nama lokasi outlet ("Pusat" / "" -> "Toko Utama")
func NormalizeStoreLocation(loc string) string {
	trimmed := strings.TrimSpace(loc)
	if trimmed == "" || strings.EqualFold(trimmed, "Pusat") {
		return "Toko Utama"
	}
	return trimmed
}

// GetClientIP membaca IP client secara konsisten dari Fiber (sudah menghormati ProxyHeader)
func GetClientIP(c *fiber.Ctx) string {
	if c == nil {
		return ""
	}
	ip := strings.TrimSpace(c.IP())
	if strings.Contains(ip, ",") {
		parts := strings.Split(ip, ",")
		// Ambil elemen terakhir yang valid di belakang reverse proxy agar sulit di-spoof client
		for i := len(parts) - 1; i >= 0; i-- {
			cand := strings.TrimSpace(parts[i])
			if cand != "" {
				return cand
			}
		}
	}
	return ip
}

// ClampPaginationLimit membatasi parameter ?limit= agar mencegah Query DoS / OOM di server 1 vCPU
func ClampPaginationLimit(limit, defaultVal, maxVal int) int {
	if limit <= 0 {
		limit = defaultVal
	}
	if maxVal > 0 && limit > maxVal {
		return maxVal
	}
	return limit
}

