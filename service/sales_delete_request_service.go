package service

import (
	"backend-cashier/domain"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func generateSalesDeleteRequestNo() string {
	now := time.Now()
	return fmt.Sprintf("DEL-%s-%04d", now.Format("20060102"), now.UnixNano()%10000)
}

func hydrateSalesDeleteRequest(req *domain.SalesDeleteRequest) {
	if req == nil {
		return
	}
	if req.ItemsJSON != "" {
		var items []domain.SalesDeleteItemSnapshot
		if err := json.Unmarshal([]byte(req.ItemsJSON), &items); err == nil {
			req.Items = items
		}
	}
	if req.Items == nil {
		req.Items = []domain.SalesDeleteItemSnapshot{}
	}
}

// CanRequestSalesDeleteOrRetur mengembalikan true untuk role yang berhak mengajukan hapus penjualan / retur
// (admin, superadmin, super-kasir, super-subkasir, kasir). Akuntan tidak diperbolehkan.
func CanRequestSalesDeleteOrRetur(role string) bool {
	norm := normalizeEditRole(role)
	switch norm {
	case "superadmin", "admin", "superkasir", "supersubkasir", "kasir":
		return true
	default:
		return false
	}
}

// CreateSalesDeleteRequest menangani penghapusan penjualan:
// - Admin / Super Admin -> Auto-Approve (langsung hapus & rollback stok + catat audit log)
// - Kasir / Super Kasir / Super Sub-Kasir -> Masuk Inbox Persetujuan (Status: Pending), penjualan BELUM dihapus sampai di-approve Admin/Super Admin
func (s *TransactionService) CreateSalesDeleteRequest(identifier string, reason string, actor domain.EditRequestActor) (*domain.SalesDeleteRequest, error) {
	identifier = strings.TrimSpace(identifier)
	if identifier == "" {
		return nil, errors.New("nomor invoice atau ID transaksi tidak boleh kosong")
	}

	if !CanRequestSalesDeleteOrRetur(actor.Role) {
		return nil, errors.New("akses ditolak: role Anda tidak memiliki izin menghapus atau mengajukan penghapusan penjualan")
	}

	autoApprove := IsAutoApproveEditRole(actor.Role)
	cleanReason := strings.TrimSpace(reason)
	if !autoApprove && len(cleanReason) < 3 {
		return nil, errors.New("alasan penghapusan penjualan wajib diisi (minimal 3 karakter)")
	}
	if cleanReason == "" {
		cleanReason = "Penghapusan langsung oleh " + strings.ToUpper(actor.Role)
	}

	var result domain.SalesDeleteRequest
	var targetLocation string

	err := s.DB.Transaction(func(tx *gorm.DB) error {
		// 1. Resolusi invoice dari ID atau nomor invoice
		var invoice string
		if id, err := strconv.Atoi(identifier); err == nil && id > 0 {
			var singleSale domain.Sales
			if err := tx.First(&singleSale, id).Error; err != nil {
				return errors.New("data transaksi penjualan tidak ditemukan")
			}
			invoice = singleSale.Invoice
		} else {
			invoice = identifier
		}

		var salesList []domain.Sales
		if err := tx.Preload("Product").Preload("Customer").Where("invoice = ?", invoice).Order("id asc").Find(&salesList).Error; err != nil || len(salesList) == 0 {
			return errors.New("data transaksi penjualan tidak ditemukan")
		}

		saleLoc := NormalizeStockLocation(salesList[0].Location)
		targetLocation = saleLoc

		// 2. BOLA/IDOR Prevention: role non-admin hanya boleh mengajukan hapus untuk nota cabangnya sendiri
		if !autoApprove {
			actorLoc := NormalizeStockLocation(actor.Location)
			if !strings.EqualFold(saleLoc, actorLoc) {
				return fmt.Errorf("akses ditolak: Anda hanya dapat mengajukan penghapusan transaksi dari lokasi cabang Anda (%s), bukan %s", actorLoc, saleLoc)
			}

			// 3. Cegah duplikasi pengajuan Pending untuk nota yang sama
			var existingPending int64
			if err := tx.Model(&domain.SalesDeleteRequest{}).
				Where("invoice = ? AND status = ?", invoice, "Pending").
				Count(&existingPending).Error; err != nil {
				return err
			}
			if existingPending > 0 {
				return fmt.Errorf("nota #%s sudah memiliki pengajuan hapus yang sedang menunggu persetujuan Admin / Super Admin", invoice)
			}
		}

		// 4. Bangun snapshot rincian nota penjualan
		items := make([]domain.SalesDeleteItemSnapshot, 0, len(salesList))
		var totalAmount float64
		for _, item := range salesList {
			sub := item.TotalNetto
			if sub == 0 {
				sub = (item.HJual - item.Discount) * item.Qty
			}
			totalAmount += sub
			pName := item.Product.Nama
			if pName == "" {
				pName = fmt.Sprintf("Produk #%d", item.ProductID)
			}
			items = append(items, domain.SalesDeleteItemSnapshot{
				ProductID:   item.ProductID,
				ProductCode: item.Product.Kode,
				ProductName: pName,
				Qty:         item.Qty,
				Price:       item.HJual,
				Subtotal:    sub,
			})
		}

		itemsBytes, _ := json.Marshal(items)
		first := salesList[0]
		customerName := first.MemberName
		if strings.TrimSpace(first.Customer.Name) != "" {
			customerName = first.Customer.Name
		}
		saleDate := first.CreatedAt

		actorLoc := NormalizeStockLocation(actor.Location)
		reqRecord := domain.SalesDeleteRequest{
			RequestNo:           generateSalesDeleteRequestNo(),
			Invoice:             invoice,
			Location:            saleLoc,
			CustomerName:        customerName,
			MemberName:          first.MemberName,
			PaymentMethod:       first.PaymentMethod,
			SaleStatus:          first.Status,
			SaleDate:            &saleDate,
			TotalAmount:         totalAmount,
			TotalItems:          len(items),
			ItemsJSON:           string(itemsBytes),
			Status:              "Pending",
			IsAutoApproved:      false,
			Reason:              cleanReason,
			RequestedByID:       actor.UserID,
			RequestedByName:     actor.Name,
			RequestedByRole:     actor.Role,
			RequestedByLocation: actorLoc,
		}

		// 5. Jika Admin / Super Admin -> langsung eksekusi hapus + rollback stok (Auto-Approve)
		if autoApprove {
			if _, err := s.deleteSalesTx(tx, invoice, actor.UserID); err != nil {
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

			// Tutup pengajuan pending lama untuk invoice yang sama (jika ada) agar inbox tetap bersih
			_ = tx.Model(&domain.SalesDeleteRequest{}).
				Where("invoice = ? AND status = ?", invoice, "Pending").
				Updates(map[string]interface{}{
					"status":           "Approved",
					"reviewed_by_id":   actor.UserID,
					"reviewed_by_name": actor.Name,
					"reviewed_by_role": actor.Role,
					"reviewed_at":      &now,
					"review_note":      "Disetujui otomatis saat nota dihapus langsung oleh " + actor.Name,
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

	hydrateSalesDeleteRequest(&result)

	if globalSSE != nil {
		eventName := "sales_delete_request_created"
		if result.IsAutoApproved {
			eventName = "sale_deleted"
		}
		payload := map[string]interface{}{
			"id":                result.ID,
			"request_no":        result.RequestNo,
			"invoice":           result.Invoice,
			"location":          targetLocation,
			"status":            result.Status,
			"is_auto_approved":  result.IsAutoApproved,
			"requested_by_name": result.RequestedByName,
			"requested_by_role": result.RequestedByRole,
			"total_amount":      result.TotalAmount,
		}
		globalSSE.Broadcast("sales:live", eventName, payload)
		if targetLocation != "" {
			globalSSE.Broadcast("sales:live:"+targetLocation, eventName, payload)
		}
	}

	return &result, nil
}

// ListSalesDeleteRequests mengambil daftar pengajuan penghapusan penjualan beserta ringkasan jumlah per status
func (s *TransactionService) ListSalesDeleteRequests(filter domain.SalesDeleteRequestFilter, actor domain.EditRequestActor) ([]domain.SalesDeleteRequest, int64, domain.SalesDeleteRequestSummary, error) {
	var list []domain.SalesDeleteRequest
	var total int64
	var summary domain.SalesDeleteRequestSummary

	if filter.Page < 1 {
		filter.Page = 1
	}
	if filter.Limit <= 0 {
		filter.Limit = 50
	}
	if filter.Limit > 200 {
		filter.Limit = 200
	}

	baseQ := s.DB.Model(&domain.SalesDeleteRequest{})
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
			"(request_no ILIKE ? OR invoice ILIKE ? OR customer_name ILIKE ? OR requested_by_name ILIKE ? OR reason ILIKE ? OR location ILIKE ?)",
			like, like, like, like, like, like,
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

	for i := range list {
		hydrateSalesDeleteRequest(&list[i])
	}

	return list, total, summary, nil
}

// ApproveSalesDeleteRequest menyetujui pengajuan hapus penjualan (KHUSUS Admin / Super Admin)
// dan secara atomik mengeksekusi penghapusan nota + rollback stok + hapus jurnal & piutang.
func (s *TransactionService) ApproveSalesDeleteRequest(reqID uint, reviewNote string, actor domain.EditRequestActor) (*domain.SalesDeleteRequest, error) {
	if !IsAutoApproveEditRole(actor.Role) {
		return nil, errors.New("akses ditolak: hanya Admin atau Super Admin yang berhak menyetujui penghapusan penjualan")
	}

	var result domain.SalesDeleteRequest

	err := s.DB.Transaction(func(tx *gorm.DB) error {
		var reqRecord domain.SalesDeleteRequest
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&reqRecord, reqID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return errors.New("pengajuan penghapusan penjualan tidak ditemukan")
			}
			return err
		}

		if reqRecord.Status != "Pending" {
			return fmt.Errorf("pengajuan ini tidak dapat disetujui karena statusnya sudah '%s'", reqRecord.Status)
		}

		// Eksekusi penghapusan penjualan + rollback stok secara atomik di dalam transaksi yang sama
		if _, err := s.deleteSalesTx(tx, reqRecord.Invoice, actor.UserID); err != nil {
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

	hydrateSalesDeleteRequest(&result)

	if globalSSE != nil {
		payload := map[string]interface{}{
			"id":               result.ID,
			"request_no":       result.RequestNo,
			"invoice":          result.Invoice,
			"location":         result.Location,
			"status":           result.Status,
			"reviewed_by_name": result.ReviewedByName,
			"reviewed_by_role": result.ReviewedByRole,
		}
		globalSSE.Broadcast("sales:live", "sales_delete_request_updated", payload)
		if result.Location != "" {
			globalSSE.Broadcast("sales:live:"+result.Location, "sales_delete_request_updated", payload)
		}
	}

	return &result, nil
}

// RejectSalesDeleteRequest menolak pengajuan hapus penjualan (KHUSUS Admin / Super Admin). Nota tetap utuh.
func (s *TransactionService) RejectSalesDeleteRequest(reqID uint, reviewNote string, actor domain.EditRequestActor) (*domain.SalesDeleteRequest, error) {
	if !IsAutoApproveEditRole(actor.Role) {
		return nil, errors.New("akses ditolak: hanya Admin atau Super Admin yang berhak menolak penghapusan penjualan")
	}

	var result domain.SalesDeleteRequest

	err := s.DB.Transaction(func(tx *gorm.DB) error {
		var reqRecord domain.SalesDeleteRequest
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&reqRecord, reqID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return errors.New("pengajuan penghapusan penjualan tidak ditemukan")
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

	hydrateSalesDeleteRequest(&result)

	if globalSSE != nil {
		payload := map[string]interface{}{
			"id":               result.ID,
			"request_no":       result.RequestNo,
			"invoice":          result.Invoice,
			"location":         result.Location,
			"status":           result.Status,
			"reviewed_by_name": result.ReviewedByName,
		}
		globalSSE.Broadcast("sales:live", "sales_delete_request_updated", payload)
		if result.Location != "" {
			globalSSE.Broadcast("sales:live:"+result.Location, "sales_delete_request_updated", payload)
		}
	}

	return &result, nil
}

// CancelSalesDeleteRequest membatalkan pengajuan hapus yang masih Pending (oleh pengaju sendiri atau Admin/Super Admin)
func (s *TransactionService) CancelSalesDeleteRequest(reqID uint, actor domain.EditRequestActor) (*domain.SalesDeleteRequest, error) {
	var result domain.SalesDeleteRequest

	err := s.DB.Transaction(func(tx *gorm.DB) error {
		var reqRecord domain.SalesDeleteRequest
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&reqRecord, reqID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return errors.New("pengajuan penghapusan penjualan tidak ditemukan")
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

	hydrateSalesDeleteRequest(&result)
	return &result, nil
}

// GetPendingApprovalSummary menghitung jumlah total pengajuan Pending (Hapus Penjualan + Retur) untuk badge Inbox
func (s *TransactionService) GetPendingApprovalSummary(actor domain.EditRequestActor) (domain.CombinedApprovalSummary, error) {
	var out domain.CombinedApprovalSummary
	isApprover := IsAutoApproveEditRole(actor.Role)
	normRole := normalizeEditRole(actor.Role)
	actorLoc := NormalizeStockLocation(actor.Location)

	delQ := s.DB.Model(&domain.SalesDeleteRequest{}).Where("status = ?", "Pending")
	retQ := s.DB.Model(&domain.Retur{}).Where("approval_status = ?", "Pending")

	if !isApprover && normRole != "akuntan" {
		if normRole == "superkasir" || normRole == "supersubkasir" {
			if actor.UserID != "" {
				delQ = delQ.Where("(requested_by_id = ? OR LOWER(location) = LOWER(?))", actor.UserID, actorLoc)
				retQ = retQ.Where("(user_id = ? OR LOWER(location) = LOWER(?))", actor.UserID, actorLoc)
			} else {
				delQ = delQ.Where("LOWER(location) = LOWER(?)", actorLoc)
				retQ = retQ.Where("LOWER(location) = LOWER(?)", actorLoc)
			}
		} else {
			delQ = delQ.Where("requested_by_id = ?", actor.UserID)
			retQ = retQ.Where("user_id = ?", actor.UserID)
		}
	}

	if err := delQ.Count(&out.SalesDeletePending).Error; err != nil {
		return out, err
	}
	if err := retQ.Count(&out.ReturPending).Error; err != nil {
		return out, err
	}
	out.TotalPending = out.SalesDeletePending + out.ReturPending
	return out, nil
}
