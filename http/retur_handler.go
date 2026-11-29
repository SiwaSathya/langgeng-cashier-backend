package http

import (
	"backend-cashier/domain"
	"backend-cashier/service"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v2"
)

type ReturHandler struct {
	returService service.ReturService
}

func NewReturHandler(returService service.ReturService) *ReturHandler {
	return &ReturHandler{returService: returService}
}

func (h *ReturHandler) RegisterRoutes(router fiber.Router) {
	api := router.Group("/api")
	api.Post("/retur", h.PostRetur)
	api.Get("/retur", h.GetReturList)
	api.Post("/retur/direct", h.PostDirectRetur)
	api.Post("/retur/:id/approve", h.ApproveRetur)
	api.Post("/retur/:id/reject", h.RejectRetur)
	api.Post("/retur/:id/cancel", h.CancelPendingRetur)
	api.Put("/retur/:id/batal", h.CancelRetur)
	api.Put("/retur/:id/distributor", h.ToDistributor)
	api.Put("/retur/:id/selesai", h.CompleteRetur)
}

func returErrorStatus(err error) int {
	if err == nil {
		return fiber.StatusOK
	}
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "akses ditolak") {
		return fiber.StatusForbidden
	}
	if strings.Contains(msg, "tidak ditemukan") {
		return fiber.StatusNotFound
	}
	return fiber.StatusBadRequest
}

func (h *ReturHandler) PostRetur(c *fiber.Ctx) error {
	var req service.ReturRequest

	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "Format data tidak valid: " + err.Error(),
		})
	}

	// Anti-Spoofing Identitas Retur: selalu paksa identitas dari JWT terverifikasi bila tersedia
	actor := extractEditRequestActor(c)
	if actor.UserID != "" {
		uid := actor.UserID
		req.UserID = &uid
	}
	if actor.Name != "" {
		req.UserName = actor.Name
	}
	if actor.Role != "" {
		req.UserRole = actor.Role
	}
	if actor.Location != "" {
		if !service.IsAutoApproveEditRole(actor.Role) || strings.TrimSpace(req.Location) == "" {
			req.Location = actor.Location
		}
	}

	if req.Status == "" {
		req.Status = "Retur Sukses"
	}

	result, err := h.returService.CreateRetur(req)
	if err != nil {
		return c.Status(returErrorStatus(err)).JSON(fiber.Map{
			"error": err.Error(),
		})
	}

	if result.ApprovalStatus == "Pending" {
		return c.Status(fiber.StatusAccepted).JSON(fiber.Map{
			"message":          "Pengajuan retur telah dikirim ke Inbox Admin / Super Admin untuk persetujuan",
			"pending_approval": true,
			"auto_approved":    false,
			"data":             result,
		})
	}

	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"message":          "Retur berhasil diproses dan disetujui otomatis",
		"pending_approval": false,
		"auto_approved":    true,
		"data":             result,
	})
}

func (h *ReturHandler) PostDirectRetur(c *fiber.Ctx) error {
	var req service.DirectReturRequest

	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": "Format data tidak valid: " + err.Error(),
		})
	}

	// Anti-Spoofing Identitas Retur: selalu paksa identitas dari JWT terverifikasi bila tersedia
	actor := extractEditRequestActor(c)
	if actor.UserID != "" {
		uid := actor.UserID
		req.UserID = &uid
	}
	if actor.Name != "" {
		req.UserName = actor.Name
	}
	if actor.Role != "" {
		req.UserRole = actor.Role
	}
	if actor.Location != "" {
		if !service.IsAutoApproveEditRole(actor.Role) || strings.TrimSpace(req.Location) == "" {
			req.Location = actor.Location
		}
	}

	if req.Status == "" {
		req.Status = "Retur ke Distributor"
	}

	result, err := h.returService.CreateDirectRetur(req)
	if err != nil {
		return c.Status(returErrorStatus(err)).JSON(fiber.Map{
			"error": err.Error(),
		})
	}

	if result.ApprovalStatus == "Pending" {
		return c.Status(fiber.StatusAccepted).JSON(fiber.Map{
			"message":          "Pengajuan retur produk langsung telah dikirim ke Inbox Admin / Super Admin untuk persetujuan",
			"pending_approval": true,
			"auto_approved":    false,
			"data":             result,
		})
	}

	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"message":          "Retur langsung berhasil diproses dan disetujui otomatis",
		"pending_approval": false,
		"auto_approved":    true,
		"data":             result,
	})
}

func (h *ReturHandler) GetReturList(c *fiber.Ctx) error {
	actor := extractEditRequestActor(c)
	var filter domain.ReturFilter
	_ = c.QueryParser(&filter)

	results, err := h.returService.GetRetursFiltered(actor, filter)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	return c.Status(fiber.StatusOK).JSON(results)
}

func (h *ReturHandler) ApproveRetur(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil || id <= 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "ID retur tidak valid"})
	}

	actor := extractEditRequestActor(c)
	if !service.IsAutoApproveEditRole(actor.Role) {
		return c.Status(fiber.StatusForbidden).JSON(fiber.Map{
			"error": "Akses ditolak: hanya Admin atau Super Admin yang berhak menyetujui pengajuan retur",
		})
	}

	var payload domain.ReviewApprovalPayload
	_ = c.BodyParser(&payload)

	result, err := h.returService.ApproveRetur(uint(id), payload.ReviewNote, actor)
	if err != nil {
		return c.Status(returErrorStatus(err)).JSON(fiber.Map{"error": err.Error()})
	}

	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"message": "Pengajuan retur berhasil disetujui, stok & pembukuan telah diperbarui",
		"data":    result,
	})
}

func (h *ReturHandler) RejectRetur(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil || id <= 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "ID retur tidak valid"})
	}

	actor := extractEditRequestActor(c)
	if !service.IsAutoApproveEditRole(actor.Role) {
		return c.Status(fiber.StatusForbidden).JSON(fiber.Map{
			"error": "Akses ditolak: hanya Admin atau Super Admin yang berhak menolak pengajuan retur",
		})
	}

	var payload domain.ReviewApprovalPayload
	_ = c.BodyParser(&payload)

	result, err := h.returService.RejectRetur(uint(id), payload.ReviewNote, actor)
	if err != nil {
		return c.Status(returErrorStatus(err)).JSON(fiber.Map{"error": err.Error()})
	}

	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"message": "Pengajuan retur telah ditolak. Stok dan nota penjualan tetap utuh.",
		"data":    result,
	})
}

func (h *ReturHandler) CancelPendingRetur(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil || id <= 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "ID retur tidak valid"})
	}

	actor := extractEditRequestActor(c)
	result, err := h.returService.CancelPendingRetur(uint(id), actor)
	if err != nil {
		return c.Status(returErrorStatus(err)).JSON(fiber.Map{"error": err.Error()})
	}

	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"message": "Pengajuan retur yang masih menunggu approval berhasil dibatalkan",
		"data":    result,
	})
}

func (h *ReturHandler) CancelRetur(c *fiber.Ctx) error {
	actor := extractEditRequestActor(c)
	if actor.Role != "" && !service.IsAutoApproveEditRole(actor.Role) {
		return c.Status(fiber.StatusForbidden).JSON(fiber.Map{
			"error": "Akses ditolak: hanya Admin atau Super Admin yang berhak membatalkan retur yang sudah disetujui",
		})
	}

	id, err := strconv.Atoi(c.Params("id"))
	if err != nil || id <= 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "ID retur tidak valid"})
	}
	result, err := h.returService.BatalkanRetur(uint(id), actor)
	if err != nil {
		return c.Status(returErrorStatus(err)).JSON(fiber.Map{"error": err.Error()})
	}
	return c.Status(fiber.StatusOK).JSON(fiber.Map{"message": "Retur berhasil dibatalkan & data penjualan/stok dipulihkan", "data": result})
}

func (h *ReturHandler) ToDistributor(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil || id <= 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "ID retur tidak valid"})
	}
	actor := extractEditRequestActor(c)
	var body struct {
		DistributorRef string `json:"distributor_ref"`
	}
	_ = c.BodyParser(&body)

	result, err := h.returService.KirimKeDistributor(uint(id), body.DistributorRef, actor)
	if err != nil {
		return c.Status(returErrorStatus(err)).JSON(fiber.Map{"error": err.Error()})
	}
	return c.Status(fiber.StatusOK).JSON(fiber.Map{"message": "Status berubah: Dikirim ke distributor", "data": result})
}

func (h *ReturHandler) CompleteRetur(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil || id <= 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "ID retur tidak valid"})
	}
	actor := extractEditRequestActor(c)
	result, err := h.returService.SelesaikanRetur(uint(id), actor)
	if err != nil {
		return c.Status(returErrorStatus(err)).JSON(fiber.Map{"error": err.Error()})
	}
	return c.Status(fiber.StatusOK).JSON(fiber.Map{"message": "Retur distributor selesai", "data": result})
}
