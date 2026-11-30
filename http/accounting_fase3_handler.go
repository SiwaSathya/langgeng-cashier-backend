package http

import (
	"fmt"
	"strconv"
	"strings"

	"backend-cashier/domain"

	"github.com/gofiber/fiber/v2"
)

// RegisterFase3Routes mendaftarkan seluruh endpoint Fase 3:
// Master Kontak & Tarif Pajak, Koreksi Fiskal Manual, Kertas Kerja Rekonsiliasi Fiskal & Estimasi PPh Badan,
// Rekap Pajak Bulanan (PPN & Bukti Potong PPh), Ekspor Coretax DJP (CSV/XML), dan Tutup Buku Bulanan/Tahunan.
func (h *AccountingHandler) RegisterFase3Routes(api fiber.Router) {
	// 1. Master Kontak Pajak (NPWP / NIK / PKP)
	api.Get("/tax-contacts", h.GetTaxContacts)
	api.Post("/tax-contacts", h.CreateTaxContact)
	api.Put("/tax-contacts/:id", h.UpdateTaxContact)
	api.Delete("/tax-contacts/:id", h.DeleteTaxContact)

	// 2. Master Tarif Pajak
	api.Get("/tax-rates", h.GetTaxRates)
	api.Post("/tax-rates", h.CreateTaxRate)
	api.Put("/tax-rates/:id", h.UpdateTaxRate)
	api.Delete("/tax-rates/:id", h.DeleteTaxRate)

	// 3. Koreksi Fiskal Manual & Kertas Kerja Rekonsiliasi Fiskal + Estimasi PPh Badan
	api.Get("/fiscal-adjustments", h.GetManualFiscalAdjustments)
	api.Post("/fiscal-adjustments", h.CreateManualFiscalAdjustment)
	api.Delete("/fiscal-adjustments/:id", h.DeleteManualFiscalAdjustment)
	api.Get("/reports/fiscal-reconciliation", h.GetFiscalReconciliation)

	// 4. Rekap Pajak Bulanan (PPN & Bukti Potong PPh) + Ekspor Coretax DJP (CSV/XML)
	api.Get("/tax-records", h.GetTaxRecords)
	api.Post("/tax-records", h.CreateTaxRecord)
	api.Delete("/tax-records/:id", h.DeleteTaxRecord)
	api.Get("/reports/monthly-tax", h.GetMonthlyTaxRecap)
	api.Get("/tax-export/coretax", h.ExportCoretax)

	// 5. Tutup Buku Bulanan & Tahunan (Closing)
	api.Post("/closing/monthly", h.RunMonthlyClosing)
	api.Post("/closing/annual", h.RunAnnualClosing)
}

// -------------------------------------------------------------
// 1. MASTER KONTAK PAJAK (NPWP/NIK/PKP)
// -------------------------------------------------------------

func (h *AccountingHandler) GetTaxContacts(c *fiber.Ctx) error {
	list, err := h.Service.GetTaxContacts(c.Query("search"), c.Query("contact_type"))
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"status": "success", "data": list})
}

func (h *AccountingHandler) CreateTaxContact(c *fiber.Ctx) error {
	if err := requireAccountingRoles(c, "superadmin", "akuntan", "admin"); err != nil {
		return err
	}
	var req domain.TaxContactRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "format payload tidak valid"})
	}
	contact, err := h.Service.CreateTaxContact(req, extractAccountingActor(c))
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}
	return c.Status(201).JSON(fiber.Map{"status": "success", "data": contact})
}

func (h *AccountingHandler) UpdateTaxContact(c *fiber.Ctx) error {
	if err := requireAccountingRoles(c, "superadmin", "akuntan", "admin"); err != nil {
		return err
	}
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil || id <= 0 {
		return c.Status(400).JSON(fiber.Map{"error": "ID kontak pajak tidak valid"})
	}
	var req domain.TaxContactRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "format payload tidak valid"})
	}
	contact, err := h.Service.UpdateTaxContact(uint(id), req, extractAccountingActor(c))
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"status": "success", "data": contact})
}

func (h *AccountingHandler) DeleteTaxContact(c *fiber.Ctx) error {
	if err := requireAccountingRoles(c, "superadmin", "akuntan"); err != nil {
		return err
	}
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil || id <= 0 {
		return c.Status(400).JSON(fiber.Map{"error": "ID kontak pajak tidak valid"})
	}
	if err := h.Service.DeleteTaxContact(uint(id), extractAccountingActor(c)); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"status": "success", "message": "Kontak pajak dihapus"})
}

// -------------------------------------------------------------
// 2. MASTER TARIF PAJAK
// -------------------------------------------------------------

func (h *AccountingHandler) GetTaxRates(c *fiber.Ctx) error {
	activeOnly := strings.EqualFold(c.Query("active_only"), "true")
	list, err := h.Service.GetTaxRates(activeOnly)
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"status": "success", "data": list})
}

func (h *AccountingHandler) CreateTaxRate(c *fiber.Ctx) error {
	if err := requireAccountingRoles(c, "superadmin", "akuntan"); err != nil {
		return err
	}
	var req domain.TaxRateRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "format payload tidak valid"})
	}
	rate, err := h.Service.CreateTaxRate(req, extractAccountingActor(c))
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}
	return c.Status(201).JSON(fiber.Map{"status": "success", "data": rate})
}

func (h *AccountingHandler) UpdateTaxRate(c *fiber.Ctx) error {
	if err := requireAccountingRoles(c, "superadmin", "akuntan"); err != nil {
		return err
	}
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil || id <= 0 {
		return c.Status(400).JSON(fiber.Map{"error": "ID tarif pajak tidak valid"})
	}
	var req domain.TaxRateRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "format payload tidak valid"})
	}
	rate, err := h.Service.UpdateTaxRate(uint(id), req, extractAccountingActor(c))
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"status": "success", "data": rate})
}

func (h *AccountingHandler) DeleteTaxRate(c *fiber.Ctx) error {
	if err := requireAccountingRoles(c, "superadmin", "akuntan"); err != nil {
		return err
	}
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil || id <= 0 {
		return c.Status(400).JSON(fiber.Map{"error": "ID tarif pajak tidak valid"})
	}
	if err := h.Service.DeleteTaxRate(uint(id), extractAccountingActor(c)); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"status": "success", "message": "Tarif pajak dihapus"})
}

// -------------------------------------------------------------
// 3. KOREKSI FISKAL MANUAL & REKONSILIASI FISKAL + PPH BADAN
// -------------------------------------------------------------

func (h *AccountingHandler) GetManualFiscalAdjustments(c *fiber.Ctx) error {
	year, _ := strconv.Atoi(c.Query("fiscal_year", "0"))
	list, err := h.Service.GetManualFiscalAdjustments(year, c.Query("location"))
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"status": "success", "data": list})
}

func (h *AccountingHandler) CreateManualFiscalAdjustment(c *fiber.Ctx) error {
	if err := requireAccountingRoles(c, "superadmin", "akuntan"); err != nil {
		return err
	}
	var req domain.ManualFiscalAdjustmentRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "format payload tidak valid"})
	}
	adj, err := h.Service.CreateManualFiscalAdjustment(req, extractAccountingActor(c))
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}
	return c.Status(201).JSON(fiber.Map{"status": "success", "data": adj})
}

func (h *AccountingHandler) DeleteManualFiscalAdjustment(c *fiber.Ctx) error {
	if err := requireAccountingRoles(c, "superadmin", "akuntan"); err != nil {
		return err
	}
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil || id <= 0 {
		return c.Status(400).JSON(fiber.Map{"error": "ID koreksi fiskal tidak valid"})
	}
	if err := h.Service.DeleteManualFiscalAdjustment(uint(id), extractAccountingActor(c)); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"status": "success", "message": "Koreksi fiskal manual dihapus"})
}

func (h *AccountingHandler) GetFiscalReconciliation(c *fiber.Ctx) error {
	year, _ := strconv.Atoi(c.Query("fiscal_year", "0"))
	res, err := h.Service.GetFiscalReconciliation(
		year,
		c.Query("start_date"),
		c.Query("end_date"),
		c.Query("location"),
		c.Query("tax_scheme"),
	)
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"status": "success", "data": res})
}

// -------------------------------------------------------------
// 4. REKAP PAJAK BULANAN (PPN & PPH) + EKSPOR CORETAX CSV/XML
// -------------------------------------------------------------

func (h *AccountingHandler) GetTaxRecords(c *fiber.Ctx) error {
	list, err := h.Service.GetTaxRecords(
		c.Query("period_code"),
		c.Query("tax_type"),
		c.Query("location"),
	)
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"status": "success", "data": list})
}

func (h *AccountingHandler) CreateTaxRecord(c *fiber.Ctx) error {
	if err := requireAccountingRoles(c, "superadmin", "akuntan", "admin"); err != nil {
		return err
	}
	var req domain.TaxWithholdingRecordRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "format payload tidak valid"})
	}
	rec, err := h.Service.CreateTaxRecord(req, extractAccountingActor(c))
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}
	return c.Status(201).JSON(fiber.Map{"status": "success", "data": rec})
}

func (h *AccountingHandler) DeleteTaxRecord(c *fiber.Ctx) error {
	if err := requireAccountingRoles(c, "superadmin", "akuntan"); err != nil {
		return err
	}
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil || id <= 0 {
		return c.Status(400).JSON(fiber.Map{"error": "ID catatan pajak tidak valid"})
	}
	if err := h.Service.DeleteTaxRecord(uint(id), extractAccountingActor(c)); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"status": "success", "message": "Catatan pajak dihapus"})
}

func (h *AccountingHandler) GetMonthlyTaxRecap(c *fiber.Ctx) error {
	res, err := h.Service.GetMonthlyTaxRecap(c.Query("period_code"), c.Query("location"))
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"status": "success", "data": res})
}

func (h *AccountingHandler) ExportCoretax(c *fiber.Ctx) error {
	format := strings.ToLower(strings.TrimSpace(c.Query("format", "csv")))
	periodCode := c.Query("period_code")
	category := c.Query("category", "ALL")
	location := c.Query("location")

	if format == "xml" {
		data, filename, err := h.Service.ExportCoretaxXML(periodCode, category, location)
		if err != nil {
			return c.Status(400).JSON(fiber.Map{"error": err.Error()})
		}
		c.Set("Content-Type", "application/xml; charset=utf-8")
		c.Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filename))
		return c.Send(data)
	}

	data, filename, err := h.Service.ExportCoretaxCSV(periodCode, category, location)
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}
	c.Set("Content-Type", "text/csv; charset=utf-8")
	c.Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filename))
	return c.Send(data)
}

// -------------------------------------------------------------
// 5. TUTUP BUKU BULANAN & TAHUNAN (CLOSING)
// -------------------------------------------------------------

func (h *AccountingHandler) RunMonthlyClosing(c *fiber.Ctx) error {
	if err := requireAccountingRoles(c, "superadmin", "akuntan"); err != nil {
		return err
	}
	var req domain.MonthlyClosingRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "format payload tidak valid"})
	}
	res, err := h.Service.RunMonthlyClosing(req, extractAccountingActor(c))
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"status": "success", "data": res})
}

func (h *AccountingHandler) RunAnnualClosing(c *fiber.Ctx) error {
	if err := requireAccountingRoles(c, "superadmin", "akuntan"); err != nil {
		return err
	}
	var req domain.AnnualClosingRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "format payload tidak valid"})
	}
	res, err := h.Service.RunAnnualClosing(req, extractAccountingActor(c))
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"status": "success", "data": res})
}
