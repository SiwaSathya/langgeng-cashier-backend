package http_test

import (
	localHttp "backend-cashier/http"
	"backend-cashier/service"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"mime/multipart"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
)

func TestGlobalAPIAuthMiddleware(t *testing.T) {
	app := fiber.New()
	app.Use("/api", localHttp.RequireAPIAuthMiddleware(nil))

	app.Post("/api/auth/login", func(c *fiber.Ctx) error {
		return c.SendStatus(fiber.StatusOK)
	})
	app.Post("/api/auth/logout", func(c *fiber.Ctx) error {
		return c.SendStatus(fiber.StatusOK)
	})
	app.Post("/api/presence/leave", func(c *fiber.Ctx) error {
		return c.SendStatus(fiber.StatusOK)
	})
	app.Get("/api/products", func(c *fiber.Ctx) error {
		return c.JSON(fiber.Map{"role": c.Locals("user_role")})
	})
	app.Get("/api/accounting/journals", func(c *fiber.Ctx) error {
		return c.SendStatus(fiber.StatusOK)
	})

	// 1. Endpoint publik harus tetap bisa diakses tanpa token
	for _, pubPath := range []string{"/api/auth/login", "/api/auth/logout", "/api/presence/leave"} {
		req := httptest.NewRequest("POST", pubPath, nil)
		resp, err := app.Test(req)
		if err != nil {
			t.Fatalf("POST %s error: %v", pubPath, err)
		}
		if resp.StatusCode != fiber.StatusOK {
			t.Errorf("expected public POST %s = 200, got %d", pubPath, resp.StatusCode)
		}
	}

	// 2. Endpoint terproteksi tanpa JWT harus mengembalikan 401 Unauthorized
	for _, privPath := range []string{"/api/products", "/api/accounting/journals"} {
		req := httptest.NewRequest("GET", privPath, nil)
		resp, err := app.Test(req)
		if err != nil {
			t.Fatalf("GET %s error: %v", privPath, err)
		}
		if resp.StatusCode != fiber.StatusUnauthorized {
			t.Errorf("expected unauthenticated GET %s = 401, got %d", privPath, resp.StatusCode)
		}
	}

	// 3. Endpoint terproteksi dengan JWT valid harus lolos 200 OK
	reqAuth := httptest.NewRequest("GET", "/api/products", nil)
	reqAuth.Header.Set("Authorization", "Bearer "+makeTestJWT("U-1", "kasir"))
	respAuth, err := app.Test(reqAuth)
	if err != nil {
		t.Fatalf("authenticated GET /api/products error: %v", err)
	}
	if respAuth.StatusCode != fiber.StatusOK {
		t.Errorf("expected authenticated GET /api/products = 200, got %d", respAuth.StatusCode)
	}
}

func TestOpnameHeaderRoleSpoofingBlocked(t *testing.T) {
	handler := localHttp.NewOpnameHandler(nil, nil)
	app := fiber.New()
	handler.RegisterRoutes(app)

	req := httptest.NewRequest("GET", "/api/stock-opnames", nil)
	req.Header.Set("X-User-Role", "superadmin")
	req.Header.Set("X-User-ID", "superadmin-1")

	resp, err := app.Test(req)
	if err != nil {
		t.Fatalf("spoof test request failed: %v", err)
	}
	if resp.StatusCode != fiber.StatusForbidden {
		t.Fatalf("expected X-User-Role spoofing to be rejected with 403, got %d", resp.StatusCode)
	}
}

func TestValidateUploadedImageMagicBytes(t *testing.T) {
	app := fiber.New()
	app.Post("/upload", func(c *fiber.Ctx) error {
		fh, err := c.FormFile("photo")
		if err != nil {
			return c.Status(400).SendString(err.Error())
		}
		src, mimeType, valErr := localHttp.ValidateUploadedImage(fh)
		if valErr != nil {
			return c.Status(400).JSON(fiber.Map{"error": valErr.Error()})
		}
		defer src.Close()
		return c.JSON(fiber.Map{"mime": mimeType})
	})

	makeMultipart := func(filename string, content []byte) (*bytes.Buffer, string) {
		var buf bytes.Buffer
		w := multipart.NewWriter(&buf)
		part, _ := w.CreateFormFile("photo", filename)
		_, _ = part.Write(content)
		_ = w.Close()
		return &buf, w.FormDataContentType()
	}

	// 1. Tolak SVG / HTML
	bufSVG, ctSVG := makeMultipart("evil.svg", []byte(`<svg onload="alert(1)"></svg>`))
	reqSVG := httptest.NewRequest("POST", "/upload", bufSVG)
	reqSVG.Header.Set("Content-Type", ctSVG)
	respSVG, _ := app.Test(reqSVG)
	if respSVG.StatusCode != fiber.StatusBadRequest {
		t.Errorf("expected SVG upload to be rejected with 400, got %d", respSVG.StatusCode)
	}

	// 2. Tolak file .jpg palsu yang isinya HTML/JS (magic bytes spoofing)
	bufFake, ctFake := makeMultipart("fake.jpg", []byte(`<html><body><script>alert(1)</script></body></html>`))
	reqFake := httptest.NewRequest("POST", "/upload", bufFake)
	reqFake.Header.Set("Content-Type", ctFake)
	respFake, _ := app.Test(reqFake)
	if respFake.StatusCode != fiber.StatusBadRequest {
		t.Errorf("expected spoofed .jpg upload to be rejected with 400, got %d", respFake.StatusCode)
	}

	// 3. Terima file PNG asli (1x1 transparent pixel)
	validPNG, _ := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNkYAAAAAYAAjCB0C8AAAAASUVORK5CYII=")
	bufPNG, ctPNG := makeMultipart("valid.png", validPNG)
	reqPNG := httptest.NewRequest("POST", "/upload", bufPNG)
	reqPNG.Header.Set("Content-Type", ctPNG)
	respPNG, _ := app.Test(reqPNG)
	if respPNG.StatusCode != fiber.StatusOK {
		t.Errorf("expected valid PNG upload = 200, got %d", respPNG.StatusCode)
	}
}

func TestValidateSecurityConfigProduction(t *testing.T) {
	t.Setenv("ENV", "production")
	t.Setenv("JWT_SECRET", "")
	if err := service.ValidateSecurityConfig(); err == nil {
		t.Fatal("expected error when ENV=production and JWT_SECRET is empty")
	}

	t.Setenv("JWT_SECRET", "smartpos_secret_key")
	if err := service.ValidateSecurityConfig(); err == nil {
		t.Fatal("expected error when ENV=production and JWT_SECRET uses default value")
	}

	t.Setenv("JWT_SECRET", "short_secret_123")
	if err := service.ValidateSecurityConfig(); err == nil {
		t.Fatal("expected error when ENV=production and JWT_SECRET < 32 chars")
	}

	t.Setenv("JWT_SECRET", "a1b2c3d4e5f6g7h8i9j0k1l2m3n4o5p6q7r8s9t0")
	if err := service.ValidateSecurityConfig(); err != nil {
		t.Fatalf("expected valid strong JWT_SECRET to pass, got error: %v", err)
	}
}

func TestBcryptHashPassword(t *testing.T) {
	hashed, err := service.HashPassword("RahasiaKuat#2026")
	if err != nil {
		t.Fatalf("HashPassword failed: %v", err)
	}
	if hashed == "RahasiaKuat#2026" {
		t.Fatal("expected password to be hashed, got plain text")
	}
	// Idempotent jika sudah hash bcrypt
	hashedAgain, err := service.HashPassword(hashed)
	if err != nil || hashedAgain != hashed {
		t.Fatalf("expected HashPassword to keep existing bcrypt hash unchanged")
	}
}

func TestProductionSecurityHeadersAndAuthNoStore(t *testing.T) {
	t.Setenv("ENV", "production")
	app := fiber.New()
	app.Use(localHttp.SecurityHeadersMiddleware())
	app.Post("/api/auth/login", func(c *fiber.Ctx) error {
		return c.SendStatus(fiber.StatusOK)
	})

	req := httptest.NewRequest("POST", "/api/auth/login", nil)
	resp, err := app.Test(req)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	if hsts := resp.Header.Get("Strict-Transport-Security"); hsts == "" {
		t.Errorf("expected Strict-Transport-Security header in production")
	}
	if cc := resp.Header.Get("Cache-Control"); cc == "" {
		t.Errorf("expected Cache-Control no-store header on /api/auth/login")
	}
}

func TestSanitizeUploadedImageStripsPolyglotAndBlocksBomb(t *testing.T) {
	app := fiber.New()
	app.Post("/sanitize", func(c *fiber.Ctx) error {
		fh, err := c.FormFile("photo")
		if err != nil {
			return c.Status(400).SendString(err.Error())
		}
		sanitized, valErr := localHttp.SanitizeUploadedImage(fh)
		if valErr != nil {
			return c.Status(400).JSON(fiber.Map{"error": valErr.Error()})
		}
		c.Set("Content-Type", sanitized.ContentType)
		return c.Send(sanitized.Data)
	})

	makeMultipart := func(filename string, content []byte) (*bytes.Buffer, string) {
		var buf bytes.Buffer
		w := multipart.NewWriter(&buf)
		part, _ := w.CreateFormFile("photo", filename)
		_, _ = part.Write(content)
		_ = w.Close()
		return &buf, w.FormDataContentType()
	}

	// 1. Polyglot PNG: PNG asli + payload skrip PHP/XSS ditempel di ekor file setelah IEND
	validPNG, _ := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNkYAAAAAYAAjCB0C8AAAAASUVORK5CYII=")
	polyglotPNG := append(append([]byte{}, validPNG...), []byte("<?php system($_GET['cmd']); ?><script>alert('polyglot')</script>")...)
	bufPolyPNG, ctPolyPNG := makeMultipart("evil_polyglot.png", polyglotPNG)
	reqPolyPNG := httptest.NewRequest("POST", "/sanitize", bufPolyPNG)
	reqPolyPNG.Header.Set("Content-Type", ctPolyPNG)
	respPolyPNG, err := app.Test(reqPolyPNG)
	if err != nil {
		t.Fatalf("polyglot PNG test failed: %v", err)
	}
	if respPolyPNG.StatusCode != fiber.StatusOK {
		t.Fatalf("expected sanitized polyglot PNG = 200, got %d", respPolyPNG.StatusCode)
	}
	outPNG, _ := io.ReadAll(respPolyPNG.Body)
	if bytes.Contains(outPNG, []byte("<?php")) || bytes.Contains(outPNG, []byte("<script>")) || bytes.Contains(outPNG, []byte("polyglot")) {
		t.Fatalf("polyglot payload survived PNG re-encoding!")
	}
	if _, _, decErr := image.Decode(bytes.NewReader(outPNG)); decErr != nil {
		t.Fatalf("re-encoded PNG is not decodable: %v", decErr)
	}

	// 2. Polyglot JPEG: JPEG asli + komentar EXIF/COM disisipkan tepat setelah SOI (FF D8)
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	img.Set(0, 0, color.RGBA{R: 37, G: 99, B: 235, A: 255})
	var jpgBuf bytes.Buffer
	_ = jpeg.Encode(&jpgBuf, img, &jpeg.Options{Quality: 90})
	rawJPG := jpgBuf.Bytes()
	commentPayload := []byte("GPS_LAT=-8.5833;SECRET_EXIF;<script>stealToken()</script>")
	comLen := uint16(len(commentPayload) + 2)
	var polyglotJPG bytes.Buffer
	polyglotJPG.Write(rawJPG[:2]) // FF D8 (SOI)
	polyglotJPG.Write([]byte{0xFF, 0xFE, byte(comLen >> 8), byte(comLen)})
	polyglotJPG.Write(commentPayload)
	polyglotJPG.Write(rawJPG[2:])

	bufPolyJPG, ctPolyJPG := makeMultipart("camera_exif.jpg", polyglotJPG.Bytes())
	reqPolyJPG := httptest.NewRequest("POST", "/sanitize", bufPolyJPG)
	reqPolyJPG.Header.Set("Content-Type", ctPolyJPG)
	respPolyJPG, err := app.Test(reqPolyJPG)
	if err != nil {
		t.Fatalf("polyglot JPEG test failed: %v", err)
	}
	if respPolyJPG.StatusCode != fiber.StatusOK {
		t.Fatalf("expected sanitized polyglot JPEG = 200, got %d", respPolyJPG.StatusCode)
	}
	outJPG, _ := io.ReadAll(respPolyJPG.Body)
	if bytes.Contains(outJPG, []byte("GPS_LAT")) || bytes.Contains(outJPG, []byte("SECRET_EXIF")) || bytes.Contains(outJPG, []byte("stealToken")) {
		t.Fatalf("EXIF/COM payload survived JPEG re-encoding!")
	}
	if _, _, decErr := image.Decode(bytes.NewReader(outJPG)); decErr != nil {
		t.Fatalf("re-encoded JPEG is not decodable: %v", decErr)
	}

	// 3. Image Decompression Bomb: header PNG dengan dimensi 10000x10000 harus langsung ditolak 400
	bombPNG := append([]byte{}, validPNG...)
	binary.BigEndian.PutUint32(bombPNG[16:20], 10000) // IHDR width
	binary.BigEndian.PutUint32(bombPNG[20:24], 10000) // IHDR height
	bufBomb, ctBomb := makeMultipart("bomb.png", bombPNG)
	reqBomb := httptest.NewRequest("POST", "/sanitize", bufBomb)
	reqBomb.Header.Set("Content-Type", ctBomb)
	respBomb, _ := app.Test(reqBomb)
	if respBomb.StatusCode != fiber.StatusBadRequest {
		t.Fatalf("expected image bomb (10000x10000) to be rejected with 400, got %d", respBomb.StatusCode)
	}

	// 4. File korup dengan magic bytes PNG palsu harus ditolak 400
	corruptPNG := append([]byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A}, []byte("not-actually-a-png-payload")...)
	bufCorrupt, ctCorrupt := makeMultipart("corrupt.png", corruptPNG)
	reqCorrupt := httptest.NewRequest("POST", "/sanitize", bufCorrupt)
	reqCorrupt.Header.Set("Content-Type", ctCorrupt)
	respCorrupt, _ := app.Test(reqCorrupt)
	if respCorrupt.StatusCode != fiber.StatusBadRequest {
		t.Fatalf("expected corrupt PNG to be rejected with 400, got %d", respCorrupt.StatusCode)
	}
}

func TestSanitizeUploadedImageCompressesLargeImageUnder500KB(t *testing.T) {
	// Buat gambar besar ber-entropy tinggi (> 800KB JPEG) untuk menguji kompresi otomatis server <= 500KB
	w, h := 1200, 900
	noisy := image.NewRGBA(image.Rect(0, 0, w, h))
	var seed uint32 = 123456789
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			seed = seed*1664525 + 1013904223
			noisy.SetRGBA(x, y, color.RGBA{
				R: uint8(seed >> 24),
				G: uint8(seed >> 16),
				B: uint8(seed >> 8),
				A: 255,
			})
		}
	}
	var rawBuf bytes.Buffer
	if err := jpeg.Encode(&rawBuf, noisy, &jpeg.Options{Quality: 92}); err != nil {
		t.Fatalf("failed to encode test noisy JPEG: %v", err)
	}
	if int64(rawBuf.Len()) <= localHttp.MaxSanitizedImageBytes {
		t.Fatalf("expected raw noisy JPEG > 500KB for test validity, got %d bytes", rawBuf.Len())
	}

	app := fiber.New(fiber.Config{BodyLimit: 4 * 1024 * 1024})
	app.Post("/compress", func(c *fiber.Ctx) error {
		fh, err := c.FormFile("photo")
		if err != nil {
			return c.Status(400).SendString(err.Error())
		}
		sanitized, err := localHttp.SanitizeUploadedImage(fh)
		if err != nil {
			return c.Status(400).JSON(fiber.Map{"error": err.Error()})
		}
		return c.Send(sanitized.Data)
	})

	var mp bytes.Buffer
	mw := multipart.NewWriter(&mp)
	part, _ := mw.CreateFormFile("photo", "large_camera.jpg")
	_, _ = part.Write(rawBuf.Bytes())
	_ = mw.Close()

	req := httptest.NewRequest("POST", "/compress", &mp)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := app.Test(req, 15000)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	if resp.StatusCode != fiber.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("expected 200 OK, got %d: %s", resp.StatusCode, string(body))
	}
	outBytes, _ := io.ReadAll(resp.Body)
	if int64(len(outBytes)) > localHttp.MaxSanitizedImageBytes {
		t.Fatalf("expected compressed output <= 500KB (%d), got %d bytes", localHttp.MaxSanitizedImageBytes, len(outBytes))
	}
	if _, _, decErr := image.Decode(bytes.NewReader(outBytes)); decErr != nil {
		t.Fatalf("compressed image not decodable: %v", decErr)
	}
	t.Logf("Compressed noisy photo: %d KB -> %d KB", rawBuf.Len()/1024, len(outBytes)/1024)
}

func TestImageUploadSemaphoreQueuesThirdParallelUpload(t *testing.T) {
	limiter := localHttp.NewImageUploadLimiter(2, 2*time.Second)

	// 1. Ambil 2 slot paralel pertama -> keduanya langsung jalan tanpa antre
	slot1, err := limiter.Acquire(context.Background())
	if err != nil {
		t.Fatalf("slot1 acquire failed: %v", err)
	}
	if slot1.Waited {
		t.Fatalf("expected slot1 not to wait")
	}

	slot2, err := limiter.Acquire(context.Background())
	if err != nil {
		t.Fatalf("slot2 acquire failed: %v", err)
	}
	if slot2.Waited {
		t.Fatalf("expected slot2 not to wait")
	}

	st := limiter.Status()
	if st.Active != 2 || st.Waiting != 0 || !st.Busy || st.MaxConcurrent != 2 {
		t.Fatalf("unexpected busy status: %+v", st)
	}

	// 2. Upload ke-3 masuk -> harus menunggu di antrean sampai salah satu selesai
	type res3 struct {
		slot *localHttp.ImageUploadSlot
		err  error
	}
	ch3 := make(chan res3, 1)
	go func() {
		s, e := limiter.Acquire(context.Background())
		ch3 <- res3{slot: s, err: e}
	}()

	// Tunggu sebentar sampai upload ke-3 tercatat di waiting queue
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if limiter.Status().Waiting == 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if stWait := limiter.Status(); stWait.Waiting != 1 || stWait.Active != 2 || !stWait.Busy {
		t.Fatalf("expected 2 active + 1 waiting, got %+v", stWait)
	}

	// Pastikan slot ke-3 belum jalan selama slot1 & slot2 masih aktif
	select {
	case r := <-ch3:
		t.Fatalf("slot3 should still be waiting, but acquired early: %+v", r)
	case <-time.After(60 * time.Millisecond):
	}

	// 3. Lepas slot1 -> slot3 otomatis masuk giliran dan Waited == true
	slot1.Release()

	select {
	case r := <-ch3:
		if r.err != nil {
			t.Fatalf("slot3 acquire failed: %v", r.err)
		}
		if !r.slot.Waited {
			t.Fatalf("expected slot3.Waited == true")
		}
		if r.slot.WaitDuration < 40*time.Millisecond {
			t.Fatalf("expected slot3 wait duration >= 40ms, got %v", r.slot.WaitDuration)
		}
		r.slot.Release()
	case <-time.After(1 * time.Second):
		t.Fatalf("slot3 did not resume after slot1 released")
	}

	slot2.Release()

	if finalSt := limiter.Status(); finalSt.Active != 0 || finalSt.Waiting != 0 || finalSt.Busy {
		t.Fatalf("expected clean idle limiter after releases, got %+v", finalSt)
	}
}

func TestImageUploadSemaphoreTimeoutAndCancel(t *testing.T) {
	limiter := localHttp.NewImageUploadLimiter(2, 80*time.Millisecond)

	s1, _ := limiter.Acquire(context.Background())
	s2, _ := limiter.Acquire(context.Background())
	defer s1.Release()
	defer s2.Release()

	// Test timeout antrean
	if _, err := limiter.Acquire(context.Background()); !errors.Is(err, localHttp.ErrUploadQueueTimeout) {
		t.Fatalf("expected ErrUploadQueueTimeout, got %v", err)
	}

	// Test context cancel
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if _, err := limiter.Acquire(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected context.DeadlineExceeded, got %v", err)
	}

	if st := limiter.Status(); st.Waiting != 0 {
		t.Fatalf("expected waiting=0 after timeout/cancel, got %d", st.Waiting)
	}
}

func TestUploadQueueStatusEndpoint(t *testing.T) {
	app := fiber.New()
	app.Get("/api/uploads/status", localHttp.UploadQueueStatusHandler)

	req := httptest.NewRequest("GET", "/api/uploads/status", nil)
	resp, err := app.Test(req, 5000)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("expected 200 OK, got %d", resp.StatusCode)
	}
	var status localHttp.ImageUploadQueueStatus
	if err := json.NewDecoder(resp.Body).Decode(&status); err != nil {
		t.Fatalf("failed decoding status json: %v", err)
	}
	if status.MaxConcurrent != localHttp.MaxConcurrentImageUploads {
		t.Fatalf("expected max_concurrent=%d, got %d", localHttp.MaxConcurrentImageUploads, status.MaxConcurrent)
	}
}

func TestAdminCannotEscalateToSuperadminOrSelfDelete(t *testing.T) {
	authHandler := localHttp.NewAuthHandler(nil, nil, nil)
	app := fiber.New()
	app.Use(func(c *fiber.Ctx) error {
		c.Locals("user_role", "admin")
		c.Locals("user_id", "ADMIN-1")
		return c.Next()
	})
	app.Post("/api/users", authHandler.CreateUser)
	app.Put("/api/users/:id", authHandler.UpdateUser)
	app.Delete("/api/users/:id", authHandler.DeleteUser)

	// 1. Admin mencoba buat akun superadmin -> wajib ditolak 403
	reqCreate := httptest.NewRequest("POST", "/api/users", bytes.NewBufferString(`{"name":"Hacker","username":"evil","password":"123","role":"super-admin"}`))
	reqCreate.Header.Set("Content-Type", "application/json")
	respCreate, err := app.Test(reqCreate, 5000)
	if err != nil {
		t.Fatalf("create request failed: %v", err)
	}
	if respCreate.StatusCode != fiber.StatusForbidden {
		t.Fatalf("expected 403 when admin creates superadmin, got %d", respCreate.StatusCode)
	}

	// 2. Admin mencoba upgrade role menjadi superadmin -> wajib ditolak 403
	reqUpd := httptest.NewRequest("PUT", "/api/users/USER-2", bytes.NewBufferString(`{"role":"superadmin"}`))
	reqUpd.Header.Set("Content-Type", "application/json")
	respUpd, err := app.Test(reqUpd, 5000)
	if err != nil {
		t.Fatalf("update request failed: %v", err)
	}
	if respUpd.StatusCode != fiber.StatusForbidden {
		t.Fatalf("expected 403 when admin escalates role to superadmin, got %d", respUpd.StatusCode)
	}

	// 3. Admin mencoba hapus akunnya sendiri -> wajib ditolak 400
	reqDelSelf := httptest.NewRequest("DELETE", "/api/users/ADMIN-1", nil)
	respDelSelf, err := app.Test(reqDelSelf, 5000)
	if err != nil {
		t.Fatalf("delete self request failed: %v", err)
	}
	if respDelSelf.StatusCode != fiber.StatusBadRequest {
		t.Fatalf("expected 400 when user deletes self, got %d", respDelSelf.StatusCode)
	}
}

func TestAttendanceIDORBlockedForKasir(t *testing.T) {
	attHandler := localHttp.NewAttendanceHandler(nil)
	app := fiber.New()
	app.Use(func(c *fiber.Ctx) error {
		c.Locals("user_role", "kasir")
		c.Locals("user_id", "KASIR-1")
		return c.Next()
	})
	app.Get("/api/attendance/today/:user_id", attHandler.GetTodayAttendance)

	req := httptest.NewRequest("GET", "/api/attendance/today/SUPERADMIN-99", nil)
	resp, err := app.Test(req, 5000)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	if resp.StatusCode != fiber.StatusForbidden {
		t.Fatalf("expected 403 BOLA/IDOR for kasir viewing other user's attendance, got %d", resp.StatusCode)
	}
}

func TestClampPaginationLimitAndUsernameBruteForceGuard(t *testing.T) {
	if got := localHttp.ClampPaginationLimit(9999999, 20, 200); got != 200 {
		t.Fatalf("expected clamped limit 200, got %d", got)
	}
	if got := localHttp.ClampPaginationLimit(0, 20, 200); got != 20 {
		t.Fatalf("expected default limit 20, got %d", got)
	}
	if got := localHttp.ClampPaginationLimit(50, 20, 200); got != 50 {
		t.Fatalf("expected unchanged limit 50, got %d", got)
	}

	ug := localHttp.GetUsernameBruteForceGuard()
	testKey := "test_distributed_bf_target"
	ug.RecordSuccess(testKey)
	for i := 0; i < 15; i++ {
		ug.RecordFailure(testKey)
	}
	if blocked, waitSec := ug.IsBlocked(testKey); !blocked || waitSec <= 0 {
		t.Fatalf("expected username guard to block after 15 failures, got blocked=%v waitSec=%d", blocked, waitSec)
	}
	ug.RecordSuccess(testKey)
}

