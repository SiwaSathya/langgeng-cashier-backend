package http

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"

	"backend-cashier/domain"
	"backend-cashier/service"

	"github.com/gofiber/fiber/v2"
	"github.com/golang-jwt/jwt/v4"
)

type ProductHandler struct {
	Service *service.ProductService
	Storage service.StorageService
}

func NewProductHandler(s *service.ProductService, storage service.StorageService) *ProductHandler {
	return &ProductHandler{Service: s, Storage: storage}
}

func (h *ProductHandler) RegisterRoutes(app fiber.Router) {
	group := app.Group("api/products")
	group.Get("/live", h.LiveStock)
	group.Get("/historical-stock", h.GetHistoricalStock)
	group.Get("/export-stock", h.ExportHistoricalStock)

	// Sub-fitur Request Edit Produk (Approval Workflow) — WAJIB sebelum /:id
	group.Get("/edit-requests", h.ListEditRequests)
	group.Post("/edit-requests/:reqId/approve", h.ApproveEditRequest)
	group.Post("/edit-requests/:reqId/reject", h.RejectEditRequest)
	group.Post("/edit-requests/:reqId/cancel", h.CancelEditRequest)
	group.Post("/:id/edit-requests", h.CreateEditRequest)

	group.Get("/", h.FetchProducts)
	group.Get("/:id", h.GetByID)
	group.Post("/", h.Create)
	group.Put("/:id", h.Update)
	group.Delete("/:id", h.Delete)

	// Manajemen Galeri Foto Produk (Bisa per cabang / toko)
	group.Get("/:id/images", h.GetProductImages)
	group.Post("/:id/images", h.UploadProductImage)
	group.Delete("/images/:imageId", h.DeleteProductImage)
}

func cleanClaimString(v interface{}) string {
	if v == nil {
		return ""
	}
	s := strings.TrimSpace(fmt.Sprintf("%v", v))
	if s == "<nil>" {
		return ""
	}
	return s
}

// extractEditRequestActor mengekstrak identitas pengguna terverifikasi dari JWT / c.Locals
func extractEditRequestActor(c *fiber.Ctx) domain.EditRequestActor {
	actor := domain.EditRequestActor{}

	if claims, ok := c.Locals("claims").(jwt.MapClaims); ok && claims != nil {
		actor.UserID = cleanClaimString(claims["user_id"])
		actor.Name = cleanClaimString(claims["name"])
		if actor.Name == "" {
			actor.Name = cleanClaimString(claims["username"])
		}
		actor.Role = cleanClaimString(claims["role"])
		actor.Location = cleanClaimString(claims["location"])
	}

	if actor.UserID == "" {
		actor.UserID = cleanClaimString(c.Locals("user_id"))
	}
	if actor.Name == "" {
		actor.Name = cleanClaimString(c.Locals("user_name"))
	}
	if actor.Role == "" {
		actor.Role = cleanClaimString(c.Locals("user_role"))
	}
	if actor.Location == "" {
		actor.Location = cleanClaimString(c.Locals("user_location"))
	}

	if actor.Role != "" {
		return actor
	}

	// Fallback verifikasi token langsung apabila handler dipanggil di luar middleware global (mis. unit test terisolasi)
	authHeader := c.Get("Authorization")
	if authHeader == "" {
		authHeader = c.Query("token")
	}
	if authHeader != "" {
		tokenStr := strings.TrimSpace(strings.TrimPrefix(authHeader, "Bearer "))
		if tokenStr != "" {
			token, err := jwt.Parse(tokenStr, func(token *jwt.Token) (interface{}, error) {
				if _, ok := token.Method.(*jwt.SigningMethodHMAC); !ok {
					return nil, fmt.Errorf("algoritma JWT tidak valid")
				}
				return service.GetJWTSecret(), nil
			})
			if err == nil && token != nil && token.Valid {
				if claims, ok := token.Claims.(jwt.MapClaims); ok {
					actor.UserID = cleanClaimString(claims["user_id"])
					actor.Name = cleanClaimString(claims["name"])
					if actor.Name == "" {
						actor.Name = cleanClaimString(claims["username"])
					}
					actor.Role = cleanClaimString(claims["role"])
					actor.Location = cleanClaimString(claims["location"])
				}
			}
		}
	}

	return actor
}

// isRestrictedStockRole memeriksa role pengguna secara eksklusif dari JWT terverifikasi (fail-closed)
func isRestrictedStockRole(c *fiber.Ctx) bool {
	if roleVal, ok := c.Locals("user_role").(string); ok && roleVal != "" {
		norm := strings.ToLower(strings.TrimSpace(roleVal))
		return norm != "superadmin" && norm != "admin" && norm != "akuntan"
	}

	authHeader := c.Get("Authorization")
	if authHeader == "" {
		authHeader = c.Query("token")
	}
	if authHeader != "" {
		tokenStr := strings.TrimSpace(strings.TrimPrefix(authHeader, "Bearer "))
		if tokenStr != "" {
			token, err := jwt.Parse(tokenStr, func(token *jwt.Token) (interface{}, error) {
				if _, ok := token.Method.(*jwt.SigningMethodHMAC); !ok {
					return nil, fmt.Errorf("algoritma JWT tidak valid")
				}
				return service.GetJWTSecret(), nil
			})
			if err == nil && token != nil && token.Valid {
				if claims, ok := token.Claims.(jwt.MapClaims); ok {
					if r, exists := claims["role"]; exists {
						userRole := strings.ToLower(strings.TrimSpace(fmt.Sprintf("%v", r)))
						norm := strings.ReplaceAll(strings.ReplaceAll(userRole, "-", ""), "_", "")
						return norm != "superadmin" && norm != "admin" && norm != "akuntan"
					}
				}
			}
		}
	}
	return true
}

// GetHistoricalStock mengambil laporan stok per tanggal tertentu beserta nilai nominal persediaan
func (h *ProductHandler) GetHistoricalStock(c *fiber.Ctx) error {
	if isRestrictedStockRole(c) {
		return c.Status(403).JSON(fiber.Map{
			"error": "Akses ditolak: Fitur nilai persediaan stok modal tidak dapat diakses oleh role kasir dan super-kasir",
		})
	}

	cutoffDate := c.Query("cutoff_date")
	location := c.Query("location")
	search := c.Query("search")

	report, err := h.Service.GetHistoricalStockReport(cutoffDate, location, search)
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(report)
}

// ExportHistoricalStock mengunduh file Excel laporan stok per tanggal tertentu
func (h *ProductHandler) ExportHistoricalStock(c *fiber.Ctx) error {
	if isRestrictedStockRole(c) {
		return c.Status(403).JSON(fiber.Map{
			"error": "Akses ditolak: Fitur ekspor nilai persediaan stok modal tidak dapat diakses oleh role kasir dan super-kasir",
		})
	}

	cutoffDate := c.Query("cutoff_date")
	location := c.Query("location")
	search := c.Query("search")

	excelBytes, err := h.Service.ExportHistoricalStockExcel(cutoffDate, location, search)
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": err.Error()})
	}

	fileName := fmt.Sprintf("Laporan_Stok_%s.xlsx", cutoffDate)
	if cutoffDate == "" {
		fileName = fmt.Sprintf("Laporan_Stok_%s.xlsx", "terkini")
	}

	c.Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
	c.Set("Content-Disposition", fmt.Sprintf("attachment; filename=%s", fileName))
	return c.Send(excelBytes)
}

// FetchProducts godoc
// @Summary      Get All Products
// @Description  Mengambil semua data produk dengan pagination dan pencarian nama/kode.
// @Tags         Products
// @Accept       json
// @Produce      json
// @Param        search  query     string  false  "Search by Name or Code"
// @Param        page    query     int     false  "Page number (default 1)"
// @Param        limit   query     int     false  "Items per page (default 10)"
// @Success      200     {object}  map[string]interface{}
// @Failure      500     {object}  map[string]string
// @Router       /produ2cts [get]
func (h *ProductHandler) FetchProducts(c *fiber.Ctx) error {
	search := c.Query("search")
	rawLocation := strings.TrimSpace(c.Query("location"))
	resolvedLocation, locErr := service.ResolveOfficialFilterLocation(rawLocation)
	if locErr != nil {
		return c.Status(400).JSON(fiber.Map{"error": locErr.Error(), "message": locErr.Error()})
	}
	page, _ := strconv.Atoi(c.Query("page", "1"))
	if page < 1 {
		page = 1
	}
	limit, _ := strconv.Atoi(c.Query("limit", "10"))
	limit = ClampPaginationLimit(limit, 10, 200)
	data, total, err := h.Service.GetAll(strings.ToUpper(search), page, limit, resolvedLocation)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "lokasi tidak valid") {
			return c.Status(400).JSON(fiber.Map{"error": err.Error(), "message": err.Error()})
		}
		return c.Status(500).JSON(fiber.Map{"error": err.Error(), "message": err.Error()})
	}
	return c.Status(200).JSON(fiber.Map{"data": data, "total": total, "page": page, "limit": limit, "location": resolvedLocation})
}

// GetByID godoc
// @Summary      Get Product by ID
// @Tags         Products
// @Produce      json
// @Param        id   path      int  true  "Product ID"
// @Success      200  {object}  domain.ProductRequest
// @Failure      404  {object}  map[string]string
// @Router       /products/{id} [get]
func (h *ProductHandler) GetByID(c *fiber.Ctx) error {
	id := c.Params("id")
	data, err := h.Service.GetByID(id)
	if err != nil {
		return c.Status(404).JSON(fiber.Map{"message": "product not found"})
	}
	return c.Status(200).JSON(fiber.Map{"data": data})
}

// Create godoc
// @Summary      Create Product
// @Tags         Products
// @Accept       json
// @Produce      json
// @Param        product  body      domain.ProductRequest  true  "Product data"
// @Success      200      {object}  map[string]string
// @Failure      400      {object}  map[string]string
// @Router       /products [post]
func (h *ProductHandler) Create(c *fiber.Ctx) error {
	var req domain.ProductRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(400).JSON(fiber.Map{"message": err.Error()})
	}

	prod := domain.Product{
		Kode:       req.Kode,
		Nama:       req.Nama,
		Satuan:     req.Satuan,
		Saldo:      req.Saldo,
		HBeli:      req.HBeli,
		HPokok:     req.HPokok,
		HJual:      req.HJual,
		SupplierID: req.SupplierID,
		CategoryID: req.CategoryID,
		BrandID:    req.BrandID,
	}

	if err := h.Service.Create(prod); err != nil {
		return c.Status(400).JSON(fiber.Map{"message": err.Error()})
	}

	return c.Status(200).JSON(fiber.Map{"message": "product created successfully"})
}

// Update godoc
// @Summary      Update Product (Admin / Super Admin Auto-Approve)
// @Tags         Products
// @Accept       json
// @Produce      json
// @Param        id       path      int                         true  "Product ID"
// @Param        product  body      domain.ProductRequestUpdate true  "Product data"
// @Success      200      {object}  map[string]interface{}
// @Failure      400      {object}  map[string]string
// @Failure      403      {object}  map[string]string
// @Router       /products/{id} [put]
func (h *ProductHandler) Update(c *fiber.Ctx) error {
	id := c.Params("id")
	actor := extractEditRequestActor(c)

	// Defense-in-depth: role di bawah admin wajib melewati alur request edit (/edit-requests)
	if actor.Role != "" && !service.IsAutoApproveEditRole(actor.Role) {
		return c.Status(403).JSON(fiber.Map{
			"error":   "Akses ditolak: Role Anda wajib mengajukan Request Edit Produk untuk disetujui Admin / Super Admin",
			"message": "Akses ditolak: Role Anda wajib mengajukan Request Edit Produk untuk disetujui Admin / Super Admin",
		})
	}

	var payload domain.CreateProductEditRequestPayload
	if err := c.BodyParser(&payload); err != nil {
		return c.Status(400).JSON(fiber.Map{"message": err.Error(), "error": err.Error()})
	}

	// Jika dipanggil oleh Admin/Super Admin terautentikasi, catat otomatis ke histori Auto-Approve
	if actor.Role != "" && service.IsAutoApproveEditRole(actor.Role) {
		if idNum, err := strconv.Atoi(id); err == nil && idNum > 0 {
			reqRec, reqErr := h.Service.CreateOrApplyEditRequest(uint(idNum), payload, actor)
			if reqErr == nil {
				return c.Status(200).JSON(fiber.Map{
					"message":       "product updated successfully",
					"auto_approved": true,
					"edit_request":  reqRec,
				})
			}
			// Bila tidak ada perubahan field, tetap sukses tanpa error agar kompatibel dengan caller legacy
			if strings.Contains(strings.ToLower(reqErr.Error()), "tidak ada perubahan") {
				return c.Status(200).JSON(fiber.Map{"message": "product updated successfully", "auto_approved": true})
			}
			return c.Status(400).JSON(fiber.Map{"message": reqErr.Error(), "error": reqErr.Error()})
		}
	}

	if err := h.Service.Update(id, payload.ProductRequestUpdate); err != nil {
		return c.Status(400).JSON(fiber.Map{"message": err.Error(), "error": err.Error()})
	}

	return c.Status(200).JSON(fiber.Map{"message": "product updated successfully"})
}

// CreateEditRequest mengajukan perubahan data produk (Pending untuk role bawah, Auto-Approve untuk Admin/Super Admin)
func (h *ProductHandler) CreateEditRequest(c *fiber.Ctx) error {
	idNum, err := strconv.Atoi(c.Params("id"))
	if err != nil || idNum <= 0 {
		return c.Status(400).JSON(fiber.Map{"error": "ID produk tidak valid"})
	}

	actor := extractEditRequestActor(c)
	if actor.Role == "" {
		return c.Status(401).JSON(fiber.Map{"error": "Otentikasi diperlukan untuk mengajukan edit produk"})
	}

	var payload domain.CreateProductEditRequestPayload
	if err := c.BodyParser(&payload); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "Format data perubahan tidak valid: " + err.Error()})
	}

	reqRec, err := h.Service.CreateOrApplyEditRequest(uint(idNum), payload, actor)
	if err != nil {
		statusCode := 400
		lowerErr := strings.ToLower(err.Error())
		if strings.Contains(lowerErr, "akses ditolak") {
			statusCode = 403
		} else if strings.Contains(lowerErr, "tidak ditemukan") {
			statusCode = 404
		}
		return c.Status(statusCode).JSON(fiber.Map{"error": err.Error(), "message": err.Error()})
	}

	if reqRec.IsAutoApproved {
		return c.Status(200).JSON(fiber.Map{
			"message":       "Perubahan produk langsung diterapkan (Auto-Approve)",
			"auto_approved": true,
			"data":          reqRec,
		})
	}

	return c.Status(201).JSON(fiber.Map{
		"message":       "Request edit produk berhasil diajukan dan menunggu persetujuan Admin / Super Admin",
		"auto_approved": false,
		"data":          reqRec,
	})
}

// ListEditRequests mengambil daftar pengajuan edit produk beserta ringkasan counter status
func (h *ProductHandler) ListEditRequests(c *fiber.Ctx) error {
	actor := extractEditRequestActor(c)

	page, _ := strconv.Atoi(c.Query("page", "1"))
	if page < 1 {
		page = 1
	}
	limit, _ := strconv.Atoi(c.Query("limit", "20"))
	limit = ClampPaginationLimit(limit, 20, 200)

	var productID uint
	if pidStr := strings.TrimSpace(c.Query("product_id")); pidStr != "" {
		if pid, err := strconv.Atoi(pidStr); err == nil && pid > 0 {
			productID = uint(pid)
		}
	}

	filter := domain.ProductEditRequestFilter{
		Status:    strings.TrimSpace(c.Query("status")),
		Search:    strings.TrimSpace(c.Query("search")),
		ProductID: productID,
		Page:      page,
		Limit:     limit,
	}

	mineOnly := strings.ToLower(strings.TrimSpace(c.Query("mine_only")))
	if mineOnly == "true" || mineOnly == "1" {
		if actor.UserID != "" {
			filter.RequestedByID = actor.UserID
		} else {
			filter.RequestedByID = "__no_user__"
		}
	}

	list, total, summary, err := h.Service.ListEditRequests(filter)
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": err.Error()})
	}

	return c.Status(200).JSON(fiber.Map{
		"data":    list,
		"total":   total,
		"page":    page,
		"limit":   limit,
		"summary": summary,
	})
}

// ApproveEditRequest menyetujui request edit produk Pending (khusus Admin & Super Admin)
func (h *ProductHandler) ApproveEditRequest(c *fiber.Ctx) error {
	reqID, err := strconv.Atoi(c.Params("reqId"))
	if err != nil || reqID <= 0 {
		return c.Status(400).JSON(fiber.Map{"error": "ID request edit tidak valid"})
	}

	actor := extractEditRequestActor(c)
	if !service.IsAutoApproveEditRole(actor.Role) {
		return c.Status(403).JSON(fiber.Map{
			"error": "Akses ditolak: Hanya Admin atau Super Admin yang dapat menyetujui request edit produk",
		})
	}

	var payload domain.ReviewProductEditRequestPayload
	_ = c.BodyParser(&payload) // Catatan approval bersifat opsional

	reqRec, err := h.Service.ApproveEditRequest(uint(reqID), payload.ReviewNote, actor)
	if err != nil {
		statusCode := 400
		lower := strings.ToLower(err.Error())
		if strings.Contains(lower, "akses ditolak") {
			statusCode = 403
		} else if strings.Contains(lower, "tidak ditemukan") {
			statusCode = 404
		}
		return c.Status(statusCode).JSON(fiber.Map{"error": err.Error(), "message": err.Error()})
	}

	return c.Status(200).JSON(fiber.Map{
		"message": "Request edit produk disetujui dan data master produk telah diperbarui",
		"data":    reqRec,
	})
}

// RejectEditRequest menolak request edit produk Pending (khusus Admin & Super Admin)
func (h *ProductHandler) RejectEditRequest(c *fiber.Ctx) error {
	reqID, err := strconv.Atoi(c.Params("reqId"))
	if err != nil || reqID <= 0 {
		return c.Status(400).JSON(fiber.Map{"error": "ID request edit tidak valid"})
	}

	actor := extractEditRequestActor(c)
	if !service.IsAutoApproveEditRole(actor.Role) {
		return c.Status(403).JSON(fiber.Map{
			"error": "Akses ditolak: Hanya Admin atau Super Admin yang dapat menolak request edit produk",
		})
	}

	var payload domain.ReviewProductEditRequestPayload
	_ = c.BodyParser(&payload)

	reqRec, err := h.Service.RejectEditRequest(uint(reqID), payload.ReviewNote, actor)
	if err != nil {
		statusCode := 400
		lower := strings.ToLower(err.Error())
		if strings.Contains(lower, "akses ditolak") {
			statusCode = 403
		} else if strings.Contains(lower, "tidak ditemukan") {
			statusCode = 404
		}
		return c.Status(statusCode).JSON(fiber.Map{"error": err.Error(), "message": err.Error()})
	}

	return c.Status(200).JSON(fiber.Map{
		"message": "Request edit produk telah ditolak",
		"data":    reqRec,
	})
}

// CancelEditRequest membatalkan request edit Pending oleh pemilik request atau Admin/Super Admin
func (h *ProductHandler) CancelEditRequest(c *fiber.Ctx) error {
	reqID, err := strconv.Atoi(c.Params("reqId"))
	if err != nil || reqID <= 0 {
		return c.Status(400).JSON(fiber.Map{"error": "ID request edit tidak valid"})
	}

	actor := extractEditRequestActor(c)
	if actor.Role == "" {
		return c.Status(401).JSON(fiber.Map{"error": "Otentikasi diperlukan untuk membatalkan request"})
	}

	reqRec, err := h.Service.CancelEditRequest(uint(reqID), actor)
	if err != nil {
		statusCode := 400
		lower := strings.ToLower(err.Error())
		if strings.Contains(lower, "akses ditolak") {
			statusCode = 403
		} else if strings.Contains(lower, "tidak ditemukan") {
			statusCode = 404
		}
		return c.Status(statusCode).JSON(fiber.Map{"error": err.Error(), "message": err.Error()})
	}

	return c.Status(200).JSON(fiber.Map{
		"message": "Request edit produk berhasil dibatalkan",
		"data":    reqRec,
	})
}

// Delete godoc
// @Summary      Delete Product
// @Tags         Products
// @Produce      json
// @Param        id   path      int  true  "Product ID"
// @Success      200  {object}  map[string]string
// @Failure      400  {object}  map[string]string
// @Router       /products/{id} [delete]
func (h *ProductHandler) Delete(c *fiber.Ctx) error {
	id := c.Params("id")
	if err := h.Service.Delete(id); err != nil {
		return c.Status(400).JSON(fiber.Map{"message": err.Error()})
	}

	return c.Status(200).JSON(fiber.Map{"message": "product deleted successfully"})
}

// LiveStock menyiarkan event perubahan stok produk secara real-time via SSE
func (h *ProductHandler) LiveStock(c *fiber.Ctx) error {
	return StreamSSE(c, service.GetGlobalSSE(), "products:stock")
}

// GetProductImages mengambil seluruh foto produk
func (h *ProductHandler) GetProductImages(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil || id <= 0 {
		return c.Status(400).JSON(fiber.Map{"error": "ID produk tidak valid"})
	}
	location := c.Query("location")
	images, err := h.Service.GetProductImages(uint(id), location)
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"data": images})
}

// UploadProductImage mengunggah foto produk baru ke MinIO / storage
func (h *ProductHandler) UploadProductImage(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil || id <= 0 {
		return c.Status(400).JSON(fiber.Map{"error": "ID produk tidak valid"})
	}

	file, err := c.FormFile("photo")
	if err != nil {
		file, err = c.FormFile("image")
		if err != nil {
			file, err = c.FormFile("file")
		}
	}
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "File foto wajib diunggah (form field: photo, image, atau file)"})
	}

	slot, err := AcquireImageUploadSlot(c.UserContext())
	if err != nil {
		return HandleUploadQueueError(c, err)
	}
	defer slot.Release()
	SetUploadQueueHeaders(c, slot)

	sanitized, err := SanitizeUploadedImage(file)
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}

	location := strings.TrimSpace(c.FormValue("location"))
	caption := strings.TrimSpace(c.FormValue("caption"))

	imageURL, err := h.Storage.UploadFile(c.Context(), "products", "product"+sanitized.Extension, bytes.NewReader(sanitized.Data), sanitized.Size, sanitized.ContentType)
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": "Gagal menyimpan foto produk: " + err.Error()})
	}

	img, err := h.Service.AddProductImage(uint(id), location, imageURL, caption)
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": err.Error()})
	}

	return c.JSON(fiber.Map{
		"message":       "Foto produk berhasil diunggah",
		"data":          img,
		"queue_waited":  slot.Waited,
		"queue_wait_ms": slot.WaitDuration.Milliseconds(),
	})
}

// DeleteProductImage menghapus foto produk
func (h *ProductHandler) DeleteProductImage(c *fiber.Ctx) error {
	imageId, err := strconv.Atoi(c.Params("imageId"))
	if err != nil || imageId <= 0 {
		return c.Status(400).JSON(fiber.Map{"error": "ID foto tidak valid"})
	}

	if err := h.Service.DeleteProductImage(uint(imageId)); err != nil {
		return c.Status(500).JSON(fiber.Map{"error": err.Error()})
	}

	return c.JSON(fiber.Map{"message": "Foto berhasil dihapus"})
}
