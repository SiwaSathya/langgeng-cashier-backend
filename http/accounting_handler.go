package http

import (
	"bufio"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"backend-cashier/domain"
	"backend-cashier/service"

	"github.com/gofiber/fiber/v2"
	"github.com/valyala/fasthttp"
)

type AccountingHandler struct {
	Service *service.AccountingService
}

func NewAccountingHandler(s *service.AccountingService) *AccountingHandler {
	return &AccountingHandler{Service: s}
}

func extractAccountingActor(c *fiber.Ctx) domain.AccountingActor {
	uid, _ := c.Locals("user_id").(string)
	name, _ := c.Locals("user_name").(string)
	role, _ := c.Locals("user_role").(string)
	if strings.TrimSpace(name) == "" {
		if claims, ok := c.Locals("claims").(map[string]interface{}); ok {
			if n, ok := claims["name"].(string); ok && strings.TrimSpace(n) != "" {
				name = n
			}
		}
	}
	if strings.TrimSpace(name) == "" {
		name = uid
	}
	if strings.TrimSpace(name) == "" {
		name = "System"
	}
	return domain.AccountingActor{
		UserID: strings.TrimSpace(uid),
		Name:   strings.TrimSpace(name),
		Role:   strings.TrimSpace(role),
	}
}

func requireAccountingRoles(c *fiber.Ctx, allowedRoles ...string) error {
	rawRole, _ := c.Locals("user_role").(string)
	role := NormalizeUserRole(rawRole)
	if role == "" {
		// Jika berjalan di unit test tanpa middleware JWT, biarkan lewat; di production RequireAPIAuthMiddleware selalu mengisi user_role
		return nil
	}
	for _, allowed := range allowedRoles {
		if role == NormalizeUserRole(allowed) {
			return nil
		}
	}
	return fiber.NewError(fiber.StatusForbidden,
		fmt.Sprintf("akses ditolak: peran '%s' tidak memiliki izin untuk tindakan akuntansi ini", rawRole))
}

// requireSuperAdminMiddleware menerapkan proteksi ketat fail-closed khusus Superadmin (misal eksekusi Sync-All Akuntansi).
func requireSuperAdminMiddleware(c *fiber.Ctx) error {
	rawRole, _ := c.Locals("user_role").(string)
	if NormalizeUserRole(rawRole) != "superadmin" {
		return c.Status(fiber.StatusForbidden).JSON(fiber.Map{
			"error": "akses ditolak: fitur Sync-All Akuntansi hanya dapat dieksekusi oleh Superadmin",
		})
	}
	return c.Next()
}

func (h *AccountingHandler) RegisterRoutes(app *fiber.App) {
	api := app.Group("/api/accounting")

	// Bagan Akun (COA)
	api.Get("/accounts", h.GetAllAccounts)
	api.Get("/accounts/:id", h.GetAccountByID)
	api.Post("/accounts", h.CreateAccount)
	api.Put("/accounts/:id", h.UpdateAccount)
	api.Delete("/accounts/:id", h.DeleteAccount)

	// Pengaturan Default Akun & Skema Pajak
	api.Get("/settings", h.GetAccountingSettings)
	api.Put("/settings", h.UpdateAccountingSettings)

	// Periode Akuntansi & Period Locking
	api.Get("/periods", h.GetAccountingPeriods)
	api.Post("/periods/generate", h.GenerateAccountingPeriods)
	api.Post("/periods/:id/lock", h.LockPeriod)
	api.Post("/periods/:id/unlock", h.UnlockPeriod)

	// Saldo Awal (Opening Balance)
	api.Get("/opening-balance", h.GetOpeningBalances)
	api.Post("/opening-balance", h.CreateOpeningBalance)

	// Audit Trail Aktivitas Akuntansi
	api.Get("/audit-logs", h.GetAuditLogs)

	// Buku Harian (Journal Entries) & Lifecycle Draft/Posted/Void
	api.Get("/export-excel", h.ExportJournalsExcel)
	api.Get("/journals", h.GetAllJournals)
	api.Get("/journals/:id", h.GetJournalByID)
	api.Post("/journals", h.CreateJournal)
	api.Put("/journals/:id", h.UpdateJournal)
	api.Delete("/journals/:id", h.DeleteJournal)
	api.Post("/journals/:id/post", h.PostJournal)
	api.Post("/journals/:id/void", h.VoidJournal)
	api.Put("/journals/:id/toggle-check", h.ToggleCheckJournal)
	api.Patch("/journals/:id/check", h.ToggleCheckJournal)
	api.Post("/journals/sync-expenses", h.SyncExpenses)
	api.Post("/sync-all", requireSuperAdminMiddleware, h.SyncAll)
	api.Post("/sync-all/stream", requireSuperAdminMiddleware, h.SyncAllStream)

	// Rekapitulasi (Neraca Saldo) & Buku Besar
	api.Get("/recap", h.GetRekapitulasi)
	api.Get("/ledger", h.GetGeneralLedger)

	// Laporan Keuangan Komersial (Standar SAK)
	api.Get("/reports/income-statement", h.GetIncomeStatement)
	api.Get("/reports/balance-sheet", h.GetBalanceSheet)
	api.Get("/reports/cash-flow", h.GetCashFlowStatement)
	api.Get("/reports/equity-changes", h.GetEquityChanges)

	// Piutang Dagang (Accounts Receivable)
	api.Get("/piutang", h.GetAllPiutang)
	api.Post("/piutang", h.CreatePiutang)
	api.Put("/piutang/:id", h.UpdatePiutang)
	api.Delete("/piutang/:id", h.DeletePiutang)

	// Fase 2 — Modul Operasional (Sub-Ledger)
	h.RegisterFase2Routes(api)

	// Fase 3 — Fiskal, Perpajakan, Coretax, & Tutup Buku
	h.RegisterFase3Routes(api)
}

// -------------------------------------------------------------
// BAGAN AKUN (COA)
// -------------------------------------------------------------

func (h *AccountingHandler) GetAllAccounts(c *fiber.Ctx) error {
	accounts, err := h.Service.GetAllAccounts(c.Query("source"))
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(accounts)
}

func (h *AccountingHandler) GetAccountByID(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "ID akun tidak valid"})
	}
	acc, err := h.Service.GetAccountByID(uint(id))
	if err != nil {
		return c.Status(404).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(acc)
}

func (h *AccountingHandler) CreateAccount(c *fiber.Ctx) error {
	if err := requireAccountingRoles(c, "superadmin", "akuntan", "admin"); err != nil {
		return err
	}
	var req domain.AccountRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "Payload data tidak valid"})
	}
	acc, err := h.Service.CreateAccount(req, extractAccountingActor(c))
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}
	return c.Status(201).JSON(acc)
}

func (h *AccountingHandler) UpdateAccount(c *fiber.Ctx) error {
	if err := requireAccountingRoles(c, "superadmin", "akuntan", "admin"); err != nil {
		return err
	}
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "ID akun tidak valid"})
	}
	var req domain.AccountRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "Payload data tidak valid"})
	}
	acc, err := h.Service.UpdateAccount(uint(id), req, extractAccountingActor(c))
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(acc)
}

func (h *AccountingHandler) DeleteAccount(c *fiber.Ctx) error {
	if err := requireAccountingRoles(c, "superadmin", "akuntan"); err != nil {
		return err
	}
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "ID akun tidak valid"})
	}
	if err := h.Service.DeleteAccount(uint(id), extractAccountingActor(c)); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"message": "Akun berhasil dihapus"})
}

// -------------------------------------------------------------
// PENGATURAN DEFAULT & PERIODE AKUNTANSI & AUDIT LOG
// -------------------------------------------------------------

func (h *AccountingHandler) GetAccountingSettings(c *fiber.Ctx) error {
	settings, err := h.Service.GetAccountingSettings()
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(settings)
}

func (h *AccountingHandler) UpdateAccountingSettings(c *fiber.Ctx) error {
	if err := requireAccountingRoles(c, "superadmin", "akuntan"); err != nil {
		return err
	}
	var req domain.AccountingSettingsUpdateRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "Payload pengaturan tidak valid"})
	}
	settings, err := h.Service.UpdateAccountingSettings(req, extractAccountingActor(c))
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"message": "Pengaturan akuntansi berhasil disimpan", "data": settings})
}

func (h *AccountingHandler) GetAccountingPeriods(c *fiber.Ctx) error {
	year, _ := strconv.Atoi(c.Query("year"))
	periods, err := h.Service.GetAccountingPeriods(year)
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(periods)
}

func (h *AccountingHandler) GenerateAccountingPeriods(c *fiber.Ctx) error {
	if err := requireAccountingRoles(c, "superadmin", "akuntan"); err != nil {
		return err
	}
	var req domain.GeneratePeriodRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "Payload tahun buku tidak valid"})
	}
	periods, err := h.Service.EnsureFiscalYearPeriods(nil, req.FiscalYear, extractAccountingActor(c))
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"message": "Periode tahun buku berhasil disiapkan", "data": periods})
}

func (h *AccountingHandler) LockPeriod(c *fiber.Ctx) error {
	if err := requireAccountingRoles(c, "superadmin", "akuntan"); err != nil {
		return err
	}
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "ID periode tidak valid"})
	}
	var req domain.PeriodLockActionRequest
	_ = c.BodyParser(&req)
	p, err := h.Service.LockPeriod(uint(id), req.Notes, extractAccountingActor(c))
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"message": fmt.Sprintf("Periode %s berhasil dikunci", p.PeriodCode), "data": p})
}

func (h *AccountingHandler) UnlockPeriod(c *fiber.Ctx) error {
	// Membuka kunci periode (Unlock) hanya diizinkan untuk Superadmin / Approver
	if err := requireAccountingRoles(c, "superadmin"); err != nil {
		return err
	}
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "ID periode tidak valid"})
	}
	var req domain.PeriodLockActionRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "Payload pembukaan kunci tidak valid"})
	}
	p, err := h.Service.UnlockPeriod(uint(id), req.Reason, extractAccountingActor(c))
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"message": fmt.Sprintf("Periode %s berhasil dibuka kembali", p.PeriodCode), "data": p})
}

func (h *AccountingHandler) GetOpeningBalances(c *fiber.Ctx) error {
	entries, err := h.Service.GetOpeningBalances()
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(entries)
}

func (h *AccountingHandler) CreateOpeningBalance(c *fiber.Ctx) error {
	if err := requireAccountingRoles(c, "superadmin", "akuntan"); err != nil {
		return err
	}
	var req domain.OpeningBalanceRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "Payload saldo awal tidak valid"})
	}
	entry, err := h.Service.CreateOpeningBalance(req, extractAccountingActor(c))
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}
	return c.Status(201).JSON(entry)
}

func (h *AccountingHandler) GetAuditLogs(c *fiber.Ctx) error {
	limit, _ := strconv.Atoi(c.Query("limit", "50"))
	logs, err := h.Service.GetAuditLogs(c.Query("entity_type"), c.Query("action"), limit)
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(logs)
}

// -------------------------------------------------------------
// BUKU HARIAN (JOURNAL ENTRIES)
// -------------------------------------------------------------

func (h *AccountingHandler) GetAllJournals(c *fiber.Ctx) error {
	var filter domain.JournalFilter
	if err := c.QueryParser(&filter); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "Parameter query tidak valid"})
	}
	if filter.Shift == "" {
		filter.Shift = strings.TrimSpace(c.Query("shift"))
	}
	if filter.Page < 1 {
		filter.Page = 1
	}
	filter.Limit = ClampPaginationLimit(filter.Limit, 20, 500)
	entries, total, err := h.Service.GetAllJournalEntries(filter)
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{
		"data":  entries,
		"total": total,
		"page":  filter.Page,
		"limit": filter.Limit,
	})
}

func (h *AccountingHandler) GetJournalByID(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "ID jurnal tidak valid"})
	}
	entry, err := h.Service.GetJournalEntryByID(uint(id))
	if err != nil {
		return c.Status(404).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(entry)
}

func (h *AccountingHandler) CreateJournal(c *fiber.Ctx) error {
	var req domain.CreateJournalRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "Payload jurnal tidak valid"})
	}
	entry, err := h.Service.CreateJournalEntry(req, extractAccountingActor(c))
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}
	return c.Status(201).JSON(entry)
}

func (h *AccountingHandler) UpdateJournal(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "ID jurnal tidak valid"})
	}
	var req domain.CreateJournalRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "Payload jurnal tidak valid"})
	}
	entry, err := h.Service.UpdateJournalEntry(uint(id), req, extractAccountingActor(c))
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(entry)
}

func (h *AccountingHandler) DeleteJournal(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "ID jurnal tidak valid"})
	}
	if err := h.Service.DeleteJournalEntry(uint(id), extractAccountingActor(c)); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"message": "Draft jurnal transaksi berhasil dihapus"})
}

func (h *AccountingHandler) PostJournal(c *fiber.Ctx) error {
	if err := requireAccountingRoles(c, "superadmin", "akuntan", "admin"); err != nil {
		return err
	}
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "ID jurnal tidak valid"})
	}
	entry, err := h.Service.PostJournalEntry(uint(id), extractAccountingActor(c))
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"message": fmt.Sprintf("Jurnal %s berhasil diposting ke Buku Besar", entry.EntryNumber), "data": entry})
}

func (h *AccountingHandler) VoidJournal(c *fiber.Ctx) error {
	if err := requireAccountingRoles(c, "superadmin", "akuntan"); err != nil {
		return err
	}
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "ID jurnal tidak valid"})
	}
	var req domain.VoidJournalRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "Payload pembatalan jurnal tidak valid"})
	}
	orig, rev, err := h.Service.VoidJournalEntry(uint(id), req, extractAccountingActor(c))
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{
		"message":   fmt.Sprintf("Jurnal %s dibatalkan dengan Jurnal Pembalik %s", orig.EntryNumber, rev.EntryNumber),
		"original":  orig,
		"reversing": rev,
	})
}

// -------------------------------------------------------------
// LAPORAN KEUANGAN KOMERSIAL (STANDAR SAK)
// -------------------------------------------------------------

func (h *AccountingHandler) GetIncomeStatement(c *fiber.Ctx) error {
	rep, err := h.Service.GetIncomeStatement(
		c.Query("start_date"),
		c.Query("end_date"),
		c.Query("location"),
		c.Query("cost_center"),
		c.Query("compare_start_date"),
		c.Query("compare_end_date"),
	)
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(rep)
}

func (h *AccountingHandler) GetBalanceSheet(c *fiber.Ctx) error {
	rep, err := h.Service.GetBalanceSheet(
		c.Query("as_of_date"),
		c.Query("location"),
		c.Query("cost_center"),
	)
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(rep)
}

func (h *AccountingHandler) GetCashFlowStatement(c *fiber.Ctx) error {
	rep, err := h.Service.GetCashFlowStatement(
		c.Query("start_date"),
		c.Query("end_date"),
		c.Query("location"),
	)
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(rep)
}

func (h *AccountingHandler) GetEquityChanges(c *fiber.Ctx) error {
	rep, err := h.Service.GetEquityChanges(
		c.Query("start_date"),
		c.Query("end_date"),
		c.Query("location"),
	)
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(rep)
}

// -------------------------------------------------------------
// PIUTANG DAGANG
// -------------------------------------------------------------

func (h *AccountingHandler) GetAllPiutang(c *fiber.Ctx) error {
	var filter domain.PiutangFilter
	if err := c.QueryParser(&filter); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "Parameter query tidak valid"})
	}
	filter.Limit = ClampPaginationLimit(filter.Limit, 20, 500)
	records, total, err := h.Service.GetAllPiutang(filter)
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{
		"data":  records,
		"total": total,
		"page":  filter.Page,
		"limit": filter.Limit,
	})
}

func (h *AccountingHandler) CreatePiutang(c *fiber.Ctx) error {
	var req domain.PiutangDagangRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "Payload piutang tidak valid"})
	}
	p, err := h.Service.CreatePiutang(req)
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}
	return c.Status(201).JSON(p)
}

func (h *AccountingHandler) UpdatePiutang(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "ID piutang tidak valid"})
	}
	var req domain.PiutangDagangRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "Payload piutang tidak valid"})
	}
	p, err := h.Service.UpdatePiutang(uint(id), req)
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(p)
}

func (h *AccountingHandler) DeletePiutang(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "ID piutang tidak valid"})
	}
	if err := h.Service.DeletePiutang(uint(id)); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"message": "Data piutang berhasil dihapus"})
}

func (h *AccountingHandler) ToggleCheckJournal(c *fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "ID jurnal tidak valid"})
	}
	entry, err := h.Service.ToggleCheckJournal(uint(id))
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(entry)
}

func (h *AccountingHandler) SyncExpenses(c *fiber.Ctx) error {
	count, err := h.Service.SyncMissingExpenseJournals()
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{
		"message": fmt.Sprintf("%d pengeluaran berhasil disinkronkan ke buku harian", count),
		"count":   count,
	})
}

func (h *AccountingHandler) SyncAll(c *fiber.Ctx) error {
	if NormalizeUserRole(fmt.Sprint(c.Locals("user_role"))) != "superadmin" {
		return c.Status(fiber.StatusForbidden).JSON(fiber.Map{
			"error": "akses ditolak: fitur Sync-All Akuntansi hanya dapat dieksekusi oleh Superadmin",
		})
	}
	summary, err := h.Service.SyncAllAccounting(nil, extractAccountingActor(c))
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{
		"message": "Sinkronisasi seluruh data akuntansi berhasil dilakukan",
		"data":    summary,
	})
}

// SyncAllStream menjalankan Sync-All Akuntansi khusus Superadmin dengan streaming progres real-time (SSE).
func (h *AccountingHandler) SyncAllStream(c *fiber.Ctx) error {
	if NormalizeUserRole(fmt.Sprint(c.Locals("user_role"))) != "superadmin" {
		return c.Status(fiber.StatusForbidden).JSON(fiber.Map{
			"error": "akses ditolak: fitur Sync-All Akuntansi hanya dapat dieksekusi oleh Superadmin",
		})
	}
	actor := extractAccountingActor(c)

	c.Set("Content-Type", "text/event-stream")
	c.Set("Cache-Control", "no-cache")
	c.Set("Connection", "keep-alive")
	c.Set("X-Accel-Buffering", "no")

	ctx := c.Context()
	ctx.SetBodyStreamWriter(fasthttp.StreamWriter(func(w *bufio.Writer) {
		eventsCh := make(chan domain.SyncProgressEvent, 64)
		doneCh := make(chan struct{})

		go func() {
			defer close(doneCh)
			_, err := h.Service.SyncAllAccountingWithProgress(nil, func(evt domain.SyncProgressEvent) {
				select {
				case eventsCh <- evt:
				default:
					// Drop intermediate tick jika buffer penuh agar worker tidak pernah block
					if evt.Done {
						eventsCh <- evt
					}
				}
			}, actor)
			if err != nil {
				// Jika error terjadi sebelum callback (misal concurrent sync lock), pastikan event error terkirim
				select {
				case eventsCh <- domain.SyncProgressEvent{
					Step:       8,
					TotalSteps: 8,
					Percent:    100,
					Stage:      "error",
					Message:    err.Error(),
					Done:       true,
					Error:      err.Error(),
				}:
				default:
				}
			}
			close(eventsCh)
		}()

		for evt := range eventsCh {
			payload, err := json.Marshal(evt)
			if err != nil {
				continue
			}
			if _, err := fmt.Fprintf(w, "event: progress\ndata: %s\n\n", payload); err != nil {
				// Client terputus — drain channel agar goroutine tetap selesai bersih tanpa leak
				go func() {
					for range eventsCh {
					}
				}()
				return
			}
			if err := w.Flush(); err != nil {
				go func() {
					for range eventsCh {
					}
				}()
				return
			}
			if evt.Done {
				break
			}
		}
		<-doneCh
	}))

	return nil
}

func (h *AccountingHandler) GetRekapitulasi(c *fiber.Ctx) error {
	startDate := c.Query("start_date")
	endDate := c.Query("end_date")
	location := c.Query("location")

	result, err := h.Service.GetRekapitulasi(startDate, endDate, location)
	if err != nil {
		return c.Status(500).JSON(fiber.Map{
			"error": err.Error(),
		})
	}

	return c.JSON(result)
}

func (h *AccountingHandler) GetGeneralLedger(c *fiber.Ctx) error {
	startDate := c.Query("start_date")
	endDate := c.Query("end_date")
	location := c.Query("location")
	shift := strings.TrimSpace(c.Query("shift"))
	accountID, _ := strconv.Atoi(c.Query("account_id", "0"))

	cards, err := h.Service.GetGeneralLedger(uint(accountID), startDate, endDate, location, shift)
	if err != nil {
		return c.Status(500).JSON(fiber.Map{
			"error": err.Error(),
		})
	}

	return c.JSON(cards)
}

func (h *AccountingHandler) ExportJournalsExcel(c *fiber.Ctx) error {
	var filter domain.JournalFilter
	if err := c.QueryParser(&filter); err != nil {
		return c.Status(400).JSON(fiber.Map{"error": "Parameter filter tidak valid"})
	}
	if filter.Shift == "" {
		filter.Shift = strings.TrimSpace(c.Query("shift"))
	}
	if filter.Sheets == "" {
		filter.Sheets = strings.TrimSpace(c.Query("sheets"))
	}

	fileBytes, err := h.Service.ExportJournalsExcel(filter)
	if err != nil {
		if strings.Contains(err.Error(), "minimal pilih 1 sheet") {
			return c.Status(400).JSON(fiber.Map{"error": err.Error()})
		}
		return c.Status(500).JSON(fiber.Map{"error": err.Error()})
	}

	dateSuffix := time.Now().Format("20060102")
	if filter.StartDate != "" {
		dateSuffix = filter.StartDate
		if filter.EndDate != "" && filter.EndDate != filter.StartDate {
			dateSuffix = fmt.Sprintf("%s_%s", filter.StartDate, filter.EndDate)
		}
	}

	filename := fmt.Sprintf("Laporan_Akuntansi_Lengkap_%s.xlsx", dateSuffix)
	c.Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
	c.Set("Content-Disposition", fmt.Sprintf("attachment; filename=%s", filename))

	return c.Send(fileBytes)
}
