package http_test

import (
	"backend-cashier/db"
	"backend-cashier/domain"
	localHttp "backend-cashier/http"
	"backend-cashier/service"
	"encoding/json"
	"fmt"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/joho/godotenv"
)

func TestExpenseDeleteRequestWorkflowEndToEnd(t *testing.T) {
	_ = godotenv.Load("../.env")
	db.New()
	if db.Postgres.DB == nil {
		t.Skip("Database not available")
	}
	db.RegisterTableToMigrate(db.Postgres.DB)

	authSvc := service.NewAuthService(db.Postgres.DB)
	accSvc := service.NewAccountingService(db.Postgres.DB)
	_, _ = accSvc.EnsureStandardAccounts(db.Postgres.DB)
	expSvc := service.NewExpenseService(db.Postgres.DB, accSvc)
	handler := localHttp.NewExpenseHandler(expSvc, authSvc)

	app := fiber.New()
	app.Use("/api", localHttp.RequireAPIAuthMiddleware(authSvc))
	app.Get("/api/expenses/delete-requests", localHttp.RequireRoles(authSvc, "superadmin", "admin", "super-kasir", "super-subkasir", "kasir", "akuntan"))
	app.Post("/api/expenses/delete-requests", localHttp.RequireRoles(authSvc, "superadmin", "admin", "super-kasir", "super-subkasir", "kasir"))
	app.Post("/api/expenses/delete-requests/:reqId/approve", localHttp.RequireRoles(authSvc, "superadmin", "admin"))
	app.Post("/api/expenses/delete-requests/:reqId/reject", localHttp.RequireRoles(authSvc, "superadmin", "admin"))
	app.Post("/api/expenses/delete-requests/:reqId/cancel", localHttp.RequireRoles(authSvc, "superadmin", "admin", "super-kasir", "super-subkasir", "kasir"))
	app.Delete("/api/expenses/:id", localHttp.RequireRoles(authSvc, "superadmin", "admin", "super-kasir", "super-subkasir", "kasir"))
	handler.RegisterRoutes(app)

	createTestExpense := func(notaSuffix, location string, total float64) *domain.Expense {
		exp := &domain.Expense{
			Nota:      fmt.Sprintf("EXP-TST-%s-%d", notaSuffix, time.Now().UnixNano()%1000000),
			Tanggal:   time.Now(),
			Deskripsi: "Uji Pengeluaran Approval " + notaSuffix,
			Total:     total,
			Kategori:  "Keperluan Kantor & Gudang",
			Location:  location,
		}
		if err := expSvc.CreateExpense(exp); err != nil {
			t.Fatalf("gagal membuat pengeluaran uji (%s): %v", notaSuffix, err)
		}
		t.Cleanup(func() {
			var entries []domain.JournalEntry
			db.Postgres.DB.Unscoped().Where("entry_number LIKE ?", fmt.Sprintf("JV-EXP-ID%d-%%", exp.ID)).Find(&entries)
			for _, e := range entries {
				db.Postgres.DB.Unscoped().Where("journal_entry_id = ?", e.ID).Delete(&domain.JournalItem{})
				db.Postgres.DB.Unscoped().Delete(&e)
			}
			db.Postgres.DB.Unscoped().Where("expense_id = ?", exp.ID).Delete(&domain.ExpenseDeleteRequest{})
			db.Postgres.DB.Unscoped().Delete(&domain.Expense{}, exp.ID)
		})
		return exp
	}

	expSudirman := createTestExpense("SDM1", "Toko Sudirman", 75000)
	expSudirman2 := createTestExpense("SDM2", "Toko Sudirman", 50000)
	expAdminAuto := createTestExpense("ADM1", "Toko Utama", 120000)

	tokKasirSudirman := makeDetailedTestJWT("U-KSR-SDM", "Siti Kasir", "kasir", "Toko Sudirman")
	tokKasirPaye := makeDetailedTestJWT("U-KSR-PYE", "Dewi Kasir Paye", "kasir", "Toko Paye")
	tokSuperKasirSudirman := makeDetailedTestJWT("U-SK-SDM", "Andi SuperKasir", "super-kasir", "Toko Sudirman")
	tokAkuntan := makeDetailedTestJWT("U-AKT-1", "Rina Akuntan", "akuntan", "Toko Utama")
	tokAdmin := makeDetailedTestJWT("U-ADM-1", "Budi Admin", "admin", "Toko Utama")
	tokSuperAdmin := makeDetailedTestJWT("U-SA-1", "Bos SuperAdmin", "superadmin", "Toko Utama")

	doReq := func(method, path, token, body string) (int, map[string]interface{}) {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatalf("%s %s error: %v", method, path, err)
		}
		raw, _ := io.ReadAll(resp.Body)
		var parsed map[string]interface{}
		_ = json.Unmarshal(raw, &parsed)
		return resp.StatusCode, parsed
	}

	// 1. Akuntan ditolak mengajukan / menghapus pengeluaran (403), tapi boleh melihat daftar (200)
	if code, _ := doReq("POST", "/api/expenses/delete-requests", tokAkuntan, fmt.Sprintf(`{"expense_id":%d,"reason":"coba akuntan"}`, expSudirman.ID)); code != 403 {
		t.Fatalf("expected 403 for akuntan POST delete-requests, got %d", code)
	}
	if code, _ := doReq("DELETE", fmt.Sprintf("/api/expenses/%d", expSudirman.ID), tokAkuntan, ""); code != 403 {
		t.Fatalf("expected 403 for akuntan DELETE /api/expenses/:id, got %d", code)
	}
	if code, _ := doReq("GET", "/api/expenses/delete-requests", tokAkuntan, ""); code != 200 {
		t.Fatalf("expected 200 for akuntan GET delete-requests, got %d", code)
	}

	// 2. BOLA/IDOR Prevention: Kasir Toko Paye tidak boleh mengajukan hapus pengeluaran Toko Sudirman
	if code, _ := doReq("POST", "/api/expenses/delete-requests", tokKasirPaye, fmt.Sprintf(`{"expense_id":%d,"reason":"coba cabang lain"}`, expSudirman.ID)); code != 403 {
		t.Fatalf("expected 403 for cross-branch delete request, got %d", code)
	}

	// 3. Validasi alasan minimal 3 karakter untuk Kasir
	if code, _ := doReq("POST", "/api/expenses/delete-requests", tokKasirSudirman, fmt.Sprintf(`{"expense_id":%d,"reason":"ok"}`, expSudirman.ID)); code != 400 {
		t.Fatalf("expected 400 for short reason, got %d", code)
	}

	// 4. Kasir Toko Sudirman mengajukan hapus -> 202 Accepted (Pending), data pengeluaran & jurnal tetap utuh
	code, respCreate := doReq("POST", "/api/expenses/delete-requests", tokKasirSudirman, fmt.Sprintf(`{"expense_id":%d,"reason":"Salah input nominal pengeluaran"}`, expSudirman.ID))
	if code != 202 {
		t.Fatalf("expected 202 Accepted for kasir delete request, got %d: %+v", code, respCreate)
	}
	if respCreate["pending_approval"] != true {
		t.Fatalf("expected pending_approval=true, got %+v", respCreate)
	}
	reqData := respCreate["data"].(map[string]interface{})
	req1ID := uint(reqData["ID"].(float64))
	if reqData["status"] != "Pending" {
		t.Fatalf("expected status=Pending, got %v", reqData["status"])
	}
	// Pastikan pengeluaran belum dihapus
	if _, err := expSvc.GetByID(fmt.Sprintf("%d", expSudirman.ID)); err != nil {
		t.Fatalf("pengeluaran seharusnya belum dihapus saat masih Pending: %v", err)
	}

	// 5. Duplikat Pending untuk expense_id yang sama ditolak (400)
	if code, _ := doReq("POST", "/api/expenses/delete-requests", tokSuperKasirSudirman, fmt.Sprintf(`{"expense_id":%d,"reason":"Pengajuan duplikat"}`, expSudirman.ID)); code != 400 {
		t.Fatalf("expected 400 for duplicate pending delete request, got %d", code)
	}

	// 6. Super-Kasir & Kasir tidak boleh self-approve atau reject (403)
	if code, _ := doReq("POST", fmt.Sprintf("/api/expenses/delete-requests/%d/approve", req1ID), tokSuperKasirSudirman, `{"review_note":"self approve"}`); code != 403 {
		t.Fatalf("expected 403 for super-kasir approve, got %d", code)
	}
	if code, _ := doReq("POST", fmt.Sprintf("/api/expenses/delete-requests/%d/reject", req1ID), tokKasirSudirman, `{"review_note":"self reject"}`); code != 403 {
		t.Fatalf("expected 403 for kasir reject, got %d", code)
	}

	// 7. Super-Kasir tidak boleh membatalkan pengajuan milik Kasir lain (403)
	if code, _ := doReq("POST", fmt.Sprintf("/api/expenses/delete-requests/%d/cancel", req1ID), tokSuperKasirSudirman, ""); code != 403 {
		t.Fatalf("expected 403 when non-owner super-kasir tries to cancel kasir's request, got %d", code)
	}

	// 8. Admin menolak req1 -> status Rejected, pengeluaran tetap utuh
	code, respReject := doReq("POST", fmt.Sprintf("/api/expenses/delete-requests/%d/reject", req1ID), tokAdmin, `{"review_note":"Bukti nota valid, jangan dihapus"}`)
	if code != 200 {
		t.Fatalf("expected 200 for admin reject, got %d: %+v", code, respReject)
	}
	if respReject["data"].(map[string]interface{})["status"] != "Rejected" {
		t.Fatalf("expected Rejected status, got %+v", respReject)
	}
	if _, err := expSvc.GetByID(fmt.Sprintf("%d", expSudirman.ID)); err != nil {
		t.Fatalf("pengeluaran harus tetap utuh setelah ditolak: %v", err)
	}

	// 9. Anti-bypass: Super-Kasir memanggil langsung DELETE /api/expenses/:id -> tetap masuk Pending (202), TIDAK langsung terhapus
	code, respDirect := doReq("DELETE", fmt.Sprintf("/api/expenses/%d", expSudirman2.ID), tokSuperKasirSudirman, `{"reason":"Double input nota bensin"}`)
	if code != 202 {
		t.Fatalf("expected 202 Accepted for super-kasir direct DELETE (anti-bypass), got %d: %+v", code, respDirect)
	}
	req2ID := uint(respDirect["data"].(map[string]interface{})["ID"].(float64))
	if _, err := expSvc.GetByID(fmt.Sprintf("%d", expSudirman2.ID)); err != nil {
		t.Fatalf("pengeluaran tidak boleh langsung terhapus saat super-kasir memanggil DELETE: %v", err)
	}

	// 10. Super-Kasir membatalkan pengajuannya sendiri (req2) -> Cancelled
	code, respCancel := doReq("POST", fmt.Sprintf("/api/expenses/delete-requests/%d/cancel", req2ID), tokSuperKasirSudirman, "")
	if code != 200 || respCancel["data"].(map[string]interface{})["status"] != "Cancelled" {
		t.Fatalf("expected 200 Cancelled for owner cancel, got %d: %+v", code, respCancel)
	}

	// 11. Super-Kasir mengajukan ulang untuk expSudirman -> Super Admin menyetujui -> Pengeluaran & Jurnal terhapus atomik!
	code, respCreate3 := doReq("POST", "/api/expenses/delete-requests", tokSuperKasirSudirman, fmt.Sprintf(`{"expense_id":%d,"reason":"Sudah konfirmasi salah catat kas"}`, expSudirman.ID))
	if code != 202 {
		t.Fatalf("expected 202 Accepted for super-kasir resubmit, got %d: %+v", code, respCreate3)
	}
	req3ID := uint(respCreate3["data"].(map[string]interface{})["ID"].(float64))

	// Verifikasi jurnal sebelum approve ada
	var journalCountBefore int64
	db.Postgres.DB.Model(&domain.JournalEntry{}).Where("entry_number LIKE ?", fmt.Sprintf("JV-EXP-ID%d-%%", expSudirman.ID)).Count(&journalCountBefore)
	if journalCountBefore == 0 {
		t.Fatalf("expected auto-posted journal entry before approve for expense #%d", expSudirman.ID)
	}

	code, respApprove := doReq("POST", fmt.Sprintf("/api/expenses/delete-requests/%d/approve", req3ID), tokSuperAdmin, `{"review_note":"Disetujui sesuai cek kas"}`)
	if code != 200 {
		t.Fatalf("expected 200 for superadmin approve, got %d: %+v", code, respApprove)
	}
	if respApprove["data"].(map[string]interface{})["status"] != "Approved" {
		t.Fatalf("expected Approved status, got %+v", respApprove)
	}
	// Verifikasi pengeluaran sudah soft-deleted dan jurnal terkait ikut terhapus
	if _, err := expSvc.GetByID(fmt.Sprintf("%d", expSudirman.ID)); err == nil {
		t.Fatalf("expected expense #%d to be deleted after approve", expSudirman.ID)
	}
	var journalCountAfter int64
	db.Postgres.DB.Model(&domain.JournalEntry{}).Where("entry_number LIKE ?", fmt.Sprintf("JV-EXP-ID%d-%%", expSudirman.ID)).Count(&journalCountAfter)
	if journalCountAfter != 0 {
		t.Fatalf("expected associated journal entries to be deleted after approve, still found %d", journalCountAfter)
	}

	// 12. Admin memanggil DELETE /api/expenses/:id langsung -> 200 OK (auto_approved: true) & langsung terhapus
	code, respAdminDel := doReq("DELETE", fmt.Sprintf("/api/expenses/%d", expAdminAuto.ID), tokAdmin, "")
	if code != 200 || respAdminDel["auto_approved"] != true {
		t.Fatalf("expected 200 auto_approved=true for admin DELETE, got %d: %+v", code, respAdminDel)
	}
	if _, err := expSvc.GetByID(fmt.Sprintf("%d", expAdminAuto.ID)); err == nil {
		t.Fatalf("expected expense #%d to be deleted immediately by admin", expAdminAuto.ID)
	}

	// 13. Verifikasi GET /api/expenses/delete-requests visibility scoping (Kasir hanya melihat pengajuannya sendiri)
	code, listKasir := doReq("GET", "/api/expenses/delete-requests?status=all&limit=50", tokKasirSudirman, "")
	if code != 200 {
		t.Fatalf("expected 200 for kasir list, got %d", code)
	}
	if items, ok := listKasir["data"].([]interface{}); ok {
		for _, item := range items {
			m := item.(map[string]interface{})
			if m["requested_by_id"] != "U-KSR-SDM" {
				t.Fatalf("kasir seharusnya hanya melihat pengajuannya sendiri, tapi mendapat requested_by_id=%v", m["requested_by_id"])
			}
		}
	}
}
