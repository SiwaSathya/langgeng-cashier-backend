package service

import (
	"backend-cashier/domain"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func generateExpenseDeleteRequestNo(tx *gorm.DB) string {
	now := time.Now()
	prefix := fmt.Sprintf("EXPDEL-%s-", now.Format("20060102"))
	baseSeq := now.UnixNano() % 10000
	for i := int64(0); i < 50; i++ {
		candidate := fmt.Sprintf("%s%04d", prefix, (baseSeq+i)%10000)
		var exists int64
		tx.Unscoped().Model(&domain.ExpenseDeleteRequest{}).Where("request_no = ?", candidate).Count(&exists)
		if exists == 0 {
			return candidate
		}
	}
	return fmt.Sprintf("EXPDEL-%s-%d", now.Format("20060102150405"), now.UnixNano()%100000)
}

// CanRequestExpenseDelete mengembalikan true untuk role yang berhak menghapus atau mengajukan penghapusan pengeluaran
// (admin, superadmin, super-kasir, super-subkasir, kasir). Akuntan tidak diperbolehkan.
func CanRequestExpenseDelete(role string) bool {
	norm := normalizeEditRole(role)
	switch norm {
	case "superadmin", "admin", "superkasir", "supersubkasir", "kasir":
		return true
	default:
		return false
	}
}

// deleteExpenseTx mengeksekusi penghapusan data pengeluaran beserta jurnal terkait secara atomik di dalam transaksi DB.
func (s *ExpenseService) deleteExpenseTx(tx *gorm.DB, id string) error {
	var expense domain.Expense
	if err := tx.First(&expense, "id = ?", id).Error; err != nil {
		return err
	}
	var entries []domain.JournalEntry
	tx.Where("entry_number LIKE ?", fmt.Sprintf("JV-EXP-ID%d-%%", expense.ID)).Find(&entries)
	if len(entries) == 0 && expense.Nota != "" {
		tx.Where("reference = ? AND entry_number LIKE 'JV-EXP-%' AND entry_number NOT LIKE 'JV-EXP-ID%'", expense.Nota).Find(&entries)
	}
	for _, e := range entries {
		tx.Select("Items").Delete(&e)
	}
	return tx.Delete(&expense).Error
}

// CreateExpenseDeleteRequest menangani penghapusan pengeluaran:
// - Admin / Super Admin -> Auto-Approve (langsung hapus pengeluaran & jurnal terkait + catat jejak audit)
// - Kasir / Super Kasir / Super Sub-Kasir -> Masuk Inbox Persetujuan (Status: Pending), data BELUM dihapus sampai di-approve Admin/Super Admin
func (s *ExpenseService) CreateExpenseDeleteRequest(expenseID uint, reason string, actor domain.EditRequestActor) (*domain.ExpenseDeleteRequest, error) {
	if expenseID == 0 {
		return nil, errors.New("ID pengeluaran tidak boleh kosong")
	}

	if !CanRequestExpenseDelete(actor.Role) {
		return nil, errors.New("akses ditolak: role Anda tidak memiliki izin menghapus atau mengajukan penghapusan pengeluaran")
	}

	autoApprove := IsAutoApproveEditRole(actor.Role)
	cleanReason := strings.TrimSpace(reason)
	if !autoApprove && len(cleanReason) < 3 {
		return nil, errors.New("alasan penghapusan pengeluaran wajib diisi (minimal 3 karakter)")
	}
	if cleanReason == "" {
		cleanReason = "Penghapusan langsung oleh " + strings.ToUpper(actor.Role)
	}

	var result domain.ExpenseDeleteRequest

	err := s.DB.Transaction(func(tx *gorm.DB) error {
		// 1. Cari data pengeluaran target
		var expense domain.Expense
		if err := tx.Preload("User").First(&expense, expenseID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return errors.New("data pengeluaran tidak ditemukan")
			}
			return err
		}

		expLoc := NormalizeStockLocation(expense.Location)

		// 2. BOLA/IDOR Prevention: role non-admin hanya boleh mengajukan hapus pengeluaran cabangnya sendiri
		if !autoApprove {
			actorLoc := NormalizeStockLocation(actor.Location)
			if !strings.EqualFold(expLoc, actorLoc) {
				return fmt.Errorf("akses ditolak: Anda hanya dapat mengajukan penghapusan pengeluaran dari lokasi cabang Anda (%s), bukan %s", actorLoc, expLoc)
			}

			// 3. Cegah duplikasi pengajuan Pending untuk pengeluaran yang sama
			var existingPending int64
			if err := tx.Model(&domain.ExpenseDeleteRequest{}).
				Where("expense_id = ? AND status = ?", expense.ID, "Pending").
				Count(&existingPending).Error; err != nil {
				return err
			}
			if existingPending > 0 {
				notaLabel := expense.Nota
				if notaLabel == "" {
					notaLabel = fmt.Sprintf("ID #%d", expense.ID)
				}
				return fmt.Errorf("pengeluaran #%s sudah memiliki pengajuan hapus yang sedang menunggu persetujuan Admin / Super Admin", notaLabel)
			}
		}

		// 4. Bangun snapshot pengeluaran agar tetap lengkap walau data sudah dihapus
		expDate := expense.Tanggal
		if expDate.IsZero() {
			expDate = expense.CreatedAt
		}
		expUserName := strings.TrimSpace(expense.User.Name)
		if expUserName == "" {
			expUserName = strings.TrimSpace(expense.User.Username)
		}
		actorLoc := NormalizeStockLocation(actor.Location)

		reqRecord := domain.ExpenseDeleteRequest{
			RequestNo:           generateExpenseDeleteRequestNo(tx),
			ExpenseID:           expense.ID,
			Nota:                expense.Nota,
			Location:            expLoc,
			Tanggal:             &expDate,
			Deskripsi:           expense.Deskripsi,
			Kategori:            expense.Kategori,
			Total:               expense.Total,
			Shift:               expense.Shift,
			ExpenseUserID:       expense.UserID,
			ExpenseUserName:     expUserName,
			Status:              "Pending",
			IsAutoApproved:      false,
			Reason:              cleanReason,
			RequestedByID:       actor.UserID,
			RequestedByName:     actor.Name,
			RequestedByRole:     actor.Role,
			RequestedByLocation: actorLoc,
		}

		// 5. Jika Admin / Super Admin -> langsung eksekusi hapus pengeluaran + jurnal terkait (Auto-Approve)
		if autoApprove {
			if err := s.deleteExpenseTx(tx, strconv.FormatUint(uint64(expense.ID), 10)); err != nil {
				return err
			}
			now := time.Now()
			reqRecord.Status = "Approved"
			reqRecord.IsAutoApproved = true
			reqRecord.ReviewedByID = actor.UserID
			reqRecord.ReviewedByName = actor.Name
			reqRecord.ReviewedByRole = actor.Role
			reqRecord.ReviewedAt = &now
			reqRecord.ReviewNote = "Auto-approved (Admin / Super Admin)"

			// Tutup pengajuan pending lama untuk pengeluaran yang sama (jika ada) agar inbox tetap bersih
			_ = tx.Model(&domain.ExpenseDeleteRequest{}).
				Where("expense_id = ? AND status = ?", expense.ID, "Pending").
				Updates(map[string]interface{}{
					"status":           "Approved",
					"reviewed_by_id":   actor.UserID,
					"reviewed_by_name": actor.Name,
					"reviewed_by_role": actor.Role,
					"reviewed_at":      &now,
					"review_note":      "Disetujui otomatis saat pengeluaran dihapus langsung oleh " + actor.Name,
				}).Error
		}

		if err := tx.Create(&reqRecord).Error; err != nil {
			return err
		}
		result = reqRecord
		return nil
	})

	if err != nil {
		return nil, err
	}

	return &result, nil
}

// ListExpenseDeleteRequests mengambil daftar pengajuan hapus pengeluaran beserta ringkasan jumlah per status
func (s *ExpenseService) ListExpenseDeleteRequests(filter domain.ExpenseDeleteRequestFilter, actor domain.EditRequestActor) ([]domain.ExpenseDeleteRequest, int64, domain.ExpenseDeleteRequestSummary, error) {
	var list []domain.ExpenseDeleteRequest
	var total int64
	var summary domain.ExpenseDeleteRequestSummary

	if filter.Page < 1 {
		filter.Page = 1
	}
	if filter.Limit <= 0 {
		filter.Limit = 50
	}
	if filter.Limit > 200 {
		filter.Limit = 200
	}

	baseQ := s.DB.Model(&domain.ExpenseDeleteRequest{})
	isApprover := IsAutoApproveEditRole(actor.Role)
	normRole := normalizeEditRole(actor.Role)

	// Isolasi visibilitas: Admin/Superadmin/Akuntan melihat semua; Super-Kasir melihat cabangnya; Kasir melihat miliknya sendiri
	if !isApprover && normRole != "akuntan" {
		actorLoc := NormalizeStockLocation(actor.Location)
		if normRole == "superkasir" || normRole == "supersubkasir" {
			if actor.UserID != "" {
				baseQ = baseQ.Where("(requested_by_id = ? OR LOWER(location) = LOWER(?))", actor.UserID, actorLoc)
			} else {
				baseQ = baseQ.Where("LOWER(location) = LOWER(?)", actorLoc)
			}
		} else {
			baseQ = baseQ.Where("requested_by_id = ?", actor.UserID)
		}
	}

	if filter.Location != "" && !strings.EqualFold(filter.Location, "Semua Toko") {
		baseQ = baseQ.Where("LOWER(location) = LOWER(?)", NormalizeStockLocation(filter.Location))
	}

	// Hitung ringkasan jumlah per status dalam scope user
	type statusCountRow struct {
		Status string
		Cnt    int64
	}
	var counts []statusCountRow
	_ = baseQ.Session(&gorm.Session{}).
		Select("status, COUNT(*) AS cnt").
		Group("status").
		Scan(&counts).Error
	for _, row := range counts {
		switch row.Status {
		case "Pending":
			summary.PendingCount = row.Cnt
		case "Approved":
			summary.ApprovedCount = row.Cnt
		case "Rejected":
			summary.RejectedCount = row.Cnt
		case "Cancelled":
			summary.CancelledCount = row.Cnt
		}
		summary.TotalCount += row.Cnt
	}

	q := baseQ.Session(&gorm.Session{})
	if filter.Status != "" && !strings.EqualFold(filter.Status, "all") && !strings.EqualFold(filter.Status, "semua") {
		q = q.Where("status = ?", filter.Status)
	}
	if filter.RequestedByID != "" {
		q = q.Where("requested_by_id = ?", filter.RequestedByID)
	}
	if sTrim := strings.TrimSpace(filter.Search); sTrim != "" {
		like := "%" + sTrim + "%"
		q = q.Where(
			"(request_no ILIKE ? OR nota ILIKE ? OR deskripsi ILIKE ? OR kategori ILIKE ? OR requested_by_name ILIKE ? OR reason ILIKE ? OR location ILIKE ?)",
			like, like, like, like, like, like, like,
		)
	}

	if err := q.Count(&total).Error; err != nil {
		return nil, 0, summary, err
	}

	offset := (filter.Page - 1) * filter.Limit
	if err := q.Order("CASE WHEN status = 'Pending' THEN 0 ELSE 1 END ASC, created_at DESC, id DESC").
		Offset(offset).Limit(filter.Limit).
		Find(&list).Error; err != nil {
		return nil, 0, summary, err
	}

	return list, total, summary, nil
}

// ApproveExpenseDeleteRequest menyetujui pengajuan hapus pengeluaran (KHUSUS Admin / Super Admin)
// dan secara atomik menghapus pengeluaran beserta jurnal akuntansi terkait.
func (s *ExpenseService) ApproveExpenseDeleteRequest(reqID uint, reviewNote string, actor domain.EditRequestActor) (*domain.ExpenseDeleteRequest, error) {
	if !IsAutoApproveEditRole(actor.Role) {
		return nil, errors.New("akses ditolak: hanya Admin atau Super Admin yang berhak menyetujui penghapusan pengeluaran")
	}

	var result domain.ExpenseDeleteRequest

	err := s.DB.Transaction(func(tx *gorm.DB) error {
		var reqRecord domain.ExpenseDeleteRequest
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&reqRecord, reqID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return errors.New("pengajuan penghapusan pengeluaran tidak ditemukan")
			}
			return err
		}

		if reqRecord.Status != "Pending" {
			return fmt.Errorf("pengajuan ini tidak dapat disetujui karena statusnya sudah '%s'", reqRecord.Status)
		}

		// Eksekusi penghapusan pengeluaran + jurnal akuntansi secara atomik
		if err := s.deleteExpenseTx(tx, strconv.FormatUint(uint64(reqRecord.ExpenseID), 10)); err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return errors.New("data pengeluaran tidak ditemukan atau sudah dihapus sebelumnya")
			}
			return err
		}

		now := time.Now()
		reqRecord.Status = "Approved"
		reqRecord.ReviewedByID = actor.UserID
		reqRecord.ReviewedByName = actor.Name
		reqRecord.ReviewedByRole = actor.Role
		reqRecord.ReviewedAt = &now
		reqRecord.ReviewNote = strings.TrimSpace(reviewNote)

		if err := tx.Save(&reqRecord).Error; err != nil {
			return err
		}
		result = reqRecord
		return nil
	})

	if err != nil {
		return nil, err
	}

	return &result, nil
}

// RejectExpenseDeleteRequest menolak pengajuan hapus pengeluaran (KHUSUS Admin / Super Admin). Data pengeluaran tetap utuh.
func (s *ExpenseService) RejectExpenseDeleteRequest(reqID uint, reviewNote string, actor domain.EditRequestActor) (*domain.ExpenseDeleteRequest, error) {
	if !IsAutoApproveEditRole(actor.Role) {
		return nil, errors.New("akses ditolak: hanya Admin atau Super Admin yang berhak menolak penghapusan pengeluaran")
	}

	var result domain.ExpenseDeleteRequest

	err := s.DB.Transaction(func(tx *gorm.DB) error {
		var reqRecord domain.ExpenseDeleteRequest
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&reqRecord, reqID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return errors.New("pengajuan penghapusan pengeluaran tidak ditemukan")
			}
			return err
		}

		if reqRecord.Status != "Pending" {
			return fmt.Errorf("pengajuan ini tidak dapat ditolak karena statusnya sudah '%s'", reqRecord.Status)
		}

		now := time.Now()
		reqRecord.Status = "Rejected"
		reqRecord.ReviewedByID = actor.UserID
		reqRecord.ReviewedByName = actor.Name
		reqRecord.ReviewedByRole = actor.Role
		reqRecord.ReviewedAt = &now
		reqRecord.ReviewNote = strings.TrimSpace(reviewNote)

		if err := tx.Save(&reqRecord).Error; err != nil {
			return err
		}
		result = reqRecord
		return nil
	})

	if err != nil {
		return nil, err
	}

	return &result, nil
}

// CancelExpenseDeleteRequest membatalkan pengajuan hapus yang masih Pending (oleh pengaju sendiri atau Admin/Super Admin)
func (s *ExpenseService) CancelExpenseDeleteRequest(reqID uint, actor domain.EditRequestActor) (*domain.ExpenseDeleteRequest, error) {
	var result domain.ExpenseDeleteRequest

	err := s.DB.Transaction(func(tx *gorm.DB) error {
		var reqRecord domain.ExpenseDeleteRequest
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&reqRecord, reqID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return errors.New("pengajuan penghapusan pengeluaran tidak ditemukan")
			}
			return err
		}

		if reqRecord.Status != "Pending" {
			return fmt.Errorf("pengajuan tidak dapat dibatalkan karena statusnya sudah '%s'", reqRecord.Status)
		}

		isApprover := IsAutoApproveEditRole(actor.Role)
		if !isApprover && (actor.UserID == "" || reqRecord.RequestedByID != actor.UserID) {
			return errors.New("akses ditolak: Anda hanya dapat membatalkan pengajuan milik Anda sendiri")
		}

		now := time.Now()
		reqRecord.Status = "Cancelled"
		reqRecord.ReviewedByID = actor.UserID
		reqRecord.ReviewedByName = actor.Name
		reqRecord.ReviewedByRole = actor.Role
		reqRecord.ReviewedAt = &now
		reqRecord.ReviewNote = "Dibatalkan oleh " + actor.Name

		if err := tx.Save(&reqRecord).Error; err != nil {
			return err
		}
		result = reqRecord
		return nil
	})

	if err != nil {
		return nil, err
	}

	return &result, nil
}
