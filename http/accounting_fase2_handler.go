package http

import (
	"strconv"

	"backend-cashier/domain"

	"github.com/gofiber/fiber/v2"
)

// RegisterFase2Routes mendaftarkan seluruh endpoint Modul Operasional (Sub-Ledger) Fase 2:
// Kas & Bank, Rekonsiliasi Bank, Pembayaran Parsial AR/AP & Aging, Aset Tetap Dual Penyusutan, dan Persediaan.
func (h *AccountingHandler) RegisterFase2Routes(api fiber.Router) {
	// 1. Kas & Bank (Penerimaan, Pengeluaran, Transfer Antar Kas/Bank)
	api.Get("/cash-bank", h.GetCashBankTransactions)
	api.Post("/cash-bank", h.CreateCashBankTransaction)
	api.Post("/cash-bank/:id/void", h.VoidCashBankTransaction)

	// 2. Rekonsiliasi Bank
	api.Get("/bank-reconciliations", h.GetBankReconciliations)
	api.Post("/bank-reconciliations", h.CreateBankReconciliation)
	api.Get("/bank-reconciliations/:id", h.GetBankReconciliationDetail)
	api.Post("/bank-reconciliations/:id/lines", h.AddBankStatementLine)
	api.Delete("/bank-reconciliations/:id/lines/:line_id", h.DeleteBankStatementLine)
	api.Post("/bank-reconciliations/:id/match", h.MatchBankStatementLine)
	api.Post("/bank-reconciliations/:id/auto-match", h.AutoMatchBankReconciliation)
	api.Post("/bank-reconciliations/:id/finalize", h.FinalizeBankReconciliation)

	// 3. Penjualan & Piutang (AR Partial Payment & AR Aging)
	api.Post("/piutang/:id/payment", h.RecordARPayment)
	api.Get("/reports/ar-aging", h.GetARAgingReport)

	// 4. Pembelian & Utang (AP Sub-Ledger, Sync, Partial Payment & AP Aging)
	api.Get("/utang", h.GetAllUtang)
	api.Post("/utang", h.CreateUtang)
	api.Post("/utang/sync", h.SyncUtangFromPurchases)
	api.Put("/utang/:id", h.UpdateUtang)
	api.Delete("/utang/:id", h.DeleteUtang)
	api.Post("/utang/:id/payment", h.RecordAPPayment)
	api.Get("/reports/ap-aging", h.GetAPAgingReport)

	// 5. Aset Tetap (Dual Penyusutan Komersial vs Fiskal & Pelepasan Aset)
	api.Get("/fixed-assets", h.GetFixedAssets)
	api.Post("/fixed-assets", h.CreateFixedAsset)
	api.Get("/fixed-assets/depreciation-logs", h.GetAssetDepreciationLogs)
	api.Post("/fixed-assets/depreciate", h.RunMonthlyDepreciation)
	api.Put("/fixed-assets/:id", h.UpdateFixedAsset)
	api.Delete("/fixed-assets/:id", h.DeleteFixedAsset)
	api.Post("/fixed-assets/:id/dispose", h.DisposeFixedAsset)

	// 6. Persediaan (Valuasi Average HPP & Auto-Journal Stock Opname)
	api.Get("/inventory/valuation", h.GetInventoryValuation)
	api.Post("/inventory/opname-journal/:session_id", h.PostOpnameAdjustmentJournal)
}

// -------------------------------------------------------------
// 1. KAS & BANK
// -------------------------------------------------------------

func (h *AccountingHandler) GetCashBankTransactions(c *fiber.Ctx) error {
	limit, _ := strconv.Atoi(c.Query("limit", "50"))
	list, err := h.Service.GetCashBankTransactions(
		c.Query("tx_type"),
		c.Query("start_date"),
		c.Query("end_date"),
		c.Query("location"),
		limit,
	)
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"status": "success", "data": list})
}

func (h *AccountingHandler) CreateCashBankTransaction(c *fiber.Ctx) error {
	if err := requireAccountingRoles(c, "superadmin", "akuntan", "admin"); err != nil {
		return err
	}
	var req domain.CreateCashBankRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "format payload tidak valid"})
	}
	tx, err := h.Service.CreateCashBankTransaction(req, extractAccountingActor(c))
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}
	return c.Status(201).JSON(fiber.Map{"status": "success", "data": tx})
}

func (h *AccountingHandler) VoidCashBankTransaction(c *fiber.Ctx) error {
	if err := requireAccountingRoles(c, "superadmin", "akuntan"); err != nil {
		return err
	}
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil || id <= 0 {
		return c.Status(400).JSON(fiber.Map{"error": "ID transaksi tidak valid"})
	}
	var body struct {
		Reason string `json:"reason"`
	}
	_ = c.BodyParser(&body)
	tx, err := h.Service.VoidCashBankTransaction(uint(id), body.Reason, extractAccountingActor(c))
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"status": "success", "data": tx})
}

// -------------------------------------------------------------
// 2. REKONSILIASI BANK
// -------------------------------------------------------------

func (h *AccountingHandler) GetBankReconciliations(c *fiber.Ctx) error {
	accID, _ := strconv.Atoi(c.Query("account_id", "0"))
	list, err := h.Service.GetBankReconciliations(uint(accID))
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"status": "success", "data": list})
}

func (h *AccountingHandler) CreateBankReconciliation(c *fiber.Ctx) error {
	if err := requireAccountingRoles(c, "superadmin", "akuntan", "admin"); err != nil {
		return err
	}
	var req domain.CreateBankReconciliationRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "format payload tidak valid"})
	}
	res, err := h.Service.CreateBankReconciliation(req, extractAccountingActor(c))
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}
	return c.Status(201).JSON(fiber.Map{"status": "success", "data": res})
}

func (h *AccountingHandler) GetBankReconciliationDetail(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil || id <= 0 {
		return c.Status(400).JSON(fiber.Map{"error": "ID rekonsiliasi tidak valid"})
	}
	res, err := h.Service.GetBankReconciliationDetail(uint(id))
	if err != nil {
		return c.Status(404).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"status": "success", "data": res})
}

func (h *AccountingHandler) AddBankStatementLine(c *fiber.Ctx) error {
	if err := requireAccountingRoles(c, "superadmin", "akuntan", "admin"); err != nil {
		return err
	}
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil || id <= 0 {
		return c.Status(400).JSON(fiber.Map{"error": "ID rekonsiliasi tidak valid"})
	}
	var req domain.AddBankStatementLineRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "format payload tidak valid"})
	}
	res, err := h.Service.AddBankStatementLine(uint(id), req)
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}
	return c.Status(201).JSON(fiber.Map{"status": "success", "data": res})
}

func (h *AccountingHandler) DeleteBankStatementLine(c *fiber.Ctx) error {
	if err := requireAccountingRoles(c, "superadmin", "akuntan", "admin"); err != nil {
		return err
	}
	id, err := strconv.Atoi(c.Params("id"))
	lineID, err2 := strconv.Atoi(c.Params("line_id"))
	if err != nil || err2 != nil || id <= 0 || lineID <= 0 {
		return c.Status(400).JSON(fiber.Map{"error": "ID tidak valid"})
	}
	res, err := h.Service.DeleteBankStatementLine(uint(id), uint(lineID))
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"status": "success", "data": res})
}

func (h *AccountingHandler) MatchBankStatementLine(c *fiber.Ctx) error {
	if err := requireAccountingRoles(c, "superadmin", "akuntan", "admin"); err != nil {
		return err
	}
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil || id <= 0 {
		return c.Status(400).JSON(fiber.Map{"error": "ID rekonsiliasi tidak valid"})
	}
	var req domain.MatchBankLineRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "format payload tidak valid"})
	}
	res, err := h.Service.MatchBankStatementLine(uint(id), req)
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"status": "success", "data": res})
}

func (h *AccountingHandler) AutoMatchBankReconciliation(c *fiber.Ctx) error {
	if err := requireAccountingRoles(c, "superadmin", "akuntan", "admin"); err != nil {
		return err
	}
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil || id <= 0 {
		return c.Status(400).JSON(fiber.Map{"error": "ID rekonsiliasi tidak valid"})
	}
	res, matchedCount, err := h.Service.AutoMatchBankReconciliation(uint(id))
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{
		"status":        "success",
		"matched_count": matchedCount,
		"data":          res,
	})
}

func (h *AccountingHandler) FinalizeBankReconciliation(c *fiber.Ctx) error {
	if err := requireAccountingRoles(c, "superadmin", "akuntan"); err != nil {
		return err
	}
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil || id <= 0 {
		return c.Status(400).JSON(fiber.Map{"error": "ID rekonsiliasi tidak valid"})
	}
	res, err := h.Service.FinalizeBankReconciliation(uint(id), extractAccountingActor(c))
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"status": "success", "data": res})
}

// -------------------------------------------------------------
// 3. PENJUALAN & PIUTANG (AR PARTIAL PAYMENT & AR AGING)
// -------------------------------------------------------------

func (h *AccountingHandler) RecordARPayment(c *fiber.Ctx) error {
	if err := requireAccountingRoles(c, "superadmin", "akuntan", "admin"); err != nil {
		return err
	}
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil || id <= 0 {
		return c.Status(400).JSON(fiber.Map{"error": "ID piutang tidak valid"})
	}
	var req domain.RecordSubLedgerPaymentRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "format payload tidak valid"})
	}
	piutang, journal, err := h.Service.RecordARPayment(uint(id), req, extractAccountingActor(c))
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{
		"status":  "success",
		"data":    piutang,
		"journal": journal,
	})
}

func (h *AccountingHandler) GetARAgingReport(c *fiber.Ctx) error {
	res, err := h.Service.GetARAgingReport(c.Query("as_of_date"), c.Query("location"))
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"status": "success", "data": res})
}

// -------------------------------------------------------------
// 4. PEMBELIAN & UTANG (AP SUB-LEDGER & AP AGING)
// -------------------------------------------------------------

func (h *AccountingHandler) GetAllUtang(c *fiber.Ctx) error {
	limit, _ := strconv.Atoi(c.Query("limit", "100"))
	list, err := h.Service.GetAllUtang(
		c.Query("search"),
		c.Query("status"),
		c.Query("source"),
		c.Query("location"),
		limit,
	)
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"status": "success", "data": list})
}

func (h *AccountingHandler) CreateUtang(c *fiber.Ctx) error {
	if err := requireAccountingRoles(c, "superadmin", "akuntan", "admin"); err != nil {
		return err
	}
	var req domain.UtangDagangRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "format payload tidak valid"})
	}
	u, err := h.Service.CreateUtang(req, extractAccountingActor(c))
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}
	return c.Status(201).JSON(fiber.Map{"status": "success", "data": u})
}

func (h *AccountingHandler) UpdateUtang(c *fiber.Ctx) error {
	if err := requireAccountingRoles(c, "superadmin", "akuntan", "admin"); err != nil {
		return err
	}
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil || id <= 0 {
		return c.Status(400).JSON(fiber.Map{"error": "ID utang tidak valid"})
	}
	var req domain.UtangDagangRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "format payload tidak valid"})
	}
	u, err := h.Service.UpdateUtang(uint(id), req, extractAccountingActor(c))
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"status": "success", "data": u})
}

func (h *AccountingHandler) DeleteUtang(c *fiber.Ctx) error {
	if err := requireAccountingRoles(c, "superadmin", "akuntan"); err != nil {
		return err
	}
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil || id <= 0 {
		return c.Status(400).JSON(fiber.Map{"error": "ID utang tidak valid"})
	}
	if err := h.Service.DeleteUtang(uint(id), extractAccountingActor(c)); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"status": "success", "message": "Data utang dagang dihapus"})
}

func (h *AccountingHandler) SyncUtangFromPurchases(c *fiber.Ctx) error {
	if err := requireAccountingRoles(c, "superadmin", "akuntan", "admin"); err != nil {
		return err
	}
	count, err := h.Service.SyncUtangFromPurchases(extractAccountingActor(c))
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{
		"status":       "success",
		"synced_count": count,
		"message":      "Sinkronisasi utang dagang dari pembelian tempo selesai (data manual tetap terjaga)",
	})
}

func (h *AccountingHandler) RecordAPPayment(c *fiber.Ctx) error {
	if err := requireAccountingRoles(c, "superadmin", "akuntan", "admin"); err != nil {
		return err
	}
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil || id <= 0 {
		return c.Status(400).JSON(fiber.Map{"error": "ID utang tidak valid"})
	}
	var req domain.RecordSubLedgerPaymentRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "format payload tidak valid"})
	}
	utang, journal, err := h.Service.RecordAPPayment(uint(id), req, extractAccountingActor(c))
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{
		"status":  "success",
		"data":    utang,
		"journal": journal,
	})
}

func (h *AccountingHandler) GetAPAgingReport(c *fiber.Ctx) error {
	res, err := h.Service.GetAPAgingReport(c.Query("as_of_date"), c.Query("location"))
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"status": "success", "data": res})
}

// -------------------------------------------------------------
// 5. ASET TETAP (DUAL PENYUSUTAN & PELEPASAN)
// -------------------------------------------------------------

func (h *AccountingHandler) GetFixedAssets(c *fiber.Ctx) error {
	list, err := h.Service.GetFixedAssets(c.Query("status"), c.Query("location"))
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"status": "success", "data": list})
}

func (h *AccountingHandler) CreateFixedAsset(c *fiber.Ctx) error {
	if err := requireAccountingRoles(c, "superadmin", "akuntan", "admin"); err != nil {
		return err
	}
	var req domain.CreateFixedAssetRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "format payload tidak valid"})
	}
	asset, err := h.Service.CreateFixedAsset(req, extractAccountingActor(c))
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}
	return c.Status(201).JSON(fiber.Map{"status": "success", "data": asset})
}

func (h *AccountingHandler) UpdateFixedAsset(c *fiber.Ctx) error {
	if err := requireAccountingRoles(c, "superadmin", "akuntan", "admin"); err != nil {
		return err
	}
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil || id <= 0 {
		return c.Status(400).JSON(fiber.Map{"error": "ID aset tidak valid"})
	}
	var req domain.CreateFixedAssetRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "format payload tidak valid"})
	}
	asset, err := h.Service.UpdateFixedAsset(uint(id), req, extractAccountingActor(c))
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"status": "success", "data": asset})
}

func (h *AccountingHandler) DeleteFixedAsset(c *fiber.Ctx) error {
	if err := requireAccountingRoles(c, "superadmin", "akuntan"); err != nil {
		return err
	}
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil || id <= 0 {
		return c.Status(400).JSON(fiber.Map{"error": "ID aset tidak valid"})
	}
	if err := h.Service.DeleteFixedAsset(uint(id), extractAccountingActor(c)); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"status": "success", "message": "Aset tetap berhasil dihapus"})
}

func (h *AccountingHandler) GetAssetDepreciationLogs(c *fiber.Ctx) error {
	assetID, _ := strconv.Atoi(c.Query("asset_id", "0"))
	logs, err := h.Service.GetAssetDepreciationLogs(c.Query("period_code"), uint(assetID))
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"status": "success", "data": logs})
}

func (h *AccountingHandler) RunMonthlyDepreciation(c *fiber.Ctx) error {
	if err := requireAccountingRoles(c, "superadmin", "akuntan"); err != nil {
		return err
	}
	var req domain.RunDepreciationRequest
	_ = c.BodyParser(&req)
	res, err := h.Service.RunMonthlyDepreciation(req.PeriodCode, extractAccountingActor(c))
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"status": "success", "data": res})
}

func (h *AccountingHandler) DisposeFixedAsset(c *fiber.Ctx) error {
	if err := requireAccountingRoles(c, "superadmin", "akuntan"); err != nil {
		return err
	}
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil || id <= 0 {
		return c.Status(400).JSON(fiber.Map{"error": "ID aset tidak valid"})
	}
	var req domain.DisposeFixedAssetRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "format payload tidak valid"})
	}
	asset, journal, err := h.Service.DisposeFixedAsset(uint(id), req, extractAccountingActor(c))
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{
		"status":  "success",
		"data":    asset,
		"journal": journal,
	})
}

// -------------------------------------------------------------
// 6. PERSEDIAAN (AVERAGE HPP & AUTO-JOURNAL STOCK OPNAME)
// -------------------------------------------------------------

func (h *AccountingHandler) GetInventoryValuation(c *fiber.Ctx) error {
	res, err := h.Service.GetInventoryValuation(c.Query("location"))
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"status": "success", "data": res})
}

func (h *AccountingHandler) PostOpnameAdjustmentJournal(c *fiber.Ctx) error {
	if err := requireAccountingRoles(c, "superadmin", "akuntan"); err != nil {
		return err
	}
	sessionID, err := strconv.Atoi(c.Params("session_id"))
	if err != nil || sessionID <= 0 {
		return c.Status(400).JSON(fiber.Map{"error": "ID sesi stock opname tidak valid"})
	}
	journal, err := h.Service.PostOpnameAdjustmentJournal(uint(sessionID), extractAccountingActor(c))
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"status": "success", "data": journal})
}
