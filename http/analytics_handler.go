package http

import (
	"backend-cashier/domain"
	"backend-cashier/service"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v2"
)

type AnalyticsHandler struct {
	Service *service.AnalyticsService
}

func NewAnalyticsHandler(s *service.AnalyticsService) *AnalyticsHandler {
	return &AnalyticsHandler{Service: s}
}

func (h *AnalyticsHandler) RegisterRoutes(app *fiber.App) {
	api := app.Group("/api")
	api.Get("/analytics/report", h.GetReport)
	api.Get("/analytics/product-movement", h.GetProductMovement)
}

func (h *AnalyticsHandler) GetReport(c *fiber.Ctx) error {
	period := c.Query("period", "this-month")
	location := c.Query("location", "")
	result, err := h.Service.GetAnalyticsReport(period, location)
	if err != nil {
		return c.Status(500).JSON(fiber.Map{
			"error": err.Error(),
		})
	}
	return c.JSON(result)
}

// GetProductMovement mengembalikan klasifikasi perputaran barang (Fast / Normal / Slow Moving + Dead Stock)
func (h *AnalyticsHandler) GetProductMovement(c *fiber.Ctx) error {
	categoryIDVal, _ := strconv.ParseUint(c.Query("category_id", "0"), 10, 64)
	page, _ := strconv.Atoi(c.Query("page", "1"))
	limit, _ := strconv.Atoi(c.Query("limit", "20"))
	onlyInStockStr := strings.ToLower(strings.TrimSpace(c.Query("only_in_stock", "false")))
	onlyInStock := onlyInStockStr == "true" || onlyInStockStr == "1"

	filter := domain.ProductMovementFilter{
		Period:      c.Query("period", "this-month"),
		Location:    c.Query("location", ""),
		Movement:    c.Query("movement", "ALL"),
		CategoryID:  uint(categoryIDVal),
		Search:      c.Query("search", ""),
		Sort:        c.Query("sort", ""),
		Page:        page,
		Limit:       limit,
		OnlyInStock: onlyInStock,
	}

	result, err := h.Service.GetProductMovementAnalysis(filter)
	if err != nil {
		return c.Status(500).JSON(fiber.Map{
			"error": err.Error(),
		})
	}
	return c.JSON(result)
}
