package service

import (
	"backend-cashier/domain"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type ReturRequest struct {
	SalesID          uint    `json:"sales_id"`
	Reason           string  `json:"reason"`
	Status           string  `json:"status"`
	IsRetur          bool    `json:"is_retur"`
	IsReturToCompany bool    `json:"is_retur_to_company"`
	ReturType        string  `json:"retur_type"`    // refund (default) | exchange
	RefundMethod     string  `json:"refund_method"` // Tunai, Transfer - BCA, Potong Piutang, dll.
	DistributorRef   string  `json:"distributor_ref"`
	QtyRetur         int     `json:"qty_retur"`
	Location         string  `json:"location"`
	UserID           *string `json:"user_id"`
	UserName         string  `json:"user_name"`
	UserRole         string  `json:"user_role"`
}

type DirectReturRequest struct {
	ProductID        uint    `json:"product_id"`
	QtyRetur         int     `json:"qty_retur"`
	Reason           string  `json:"reason"`
	Status           string  `json:"status"`
	IsRetur          bool    `json:"is_retur"`
	IsReturToCompany bool    `json:"is_retur_to_company"`
	DistributorRef   string  `json:"distributor_ref"`
	Location         string  `json:"location"`
	UserID           *string `json:"user_id"`
	UserName         string  `json:"user_name"`
	UserRole         string  `json:"user_role"`
}

type ReturService interface {
	CreateRetur(req ReturRequest) (*domain.Retur, error)
	CreateDirectRetur(req DirectReturRequest) (*domain.Retur, error)
	GetAllRetur() ([]domain.Retur, error)
	GetAllReturForActor(actor domain.EditRequestActor) ([]domain.Retur, error)
	GetRetursFiltered(actor domain.EditRequestActor, filter domain.ReturFilter) ([]domain.Retur, error)
	ApproveRetur(id uint, reviewNote string, actor domain.EditRequestActor) (*domain.Retur, error)
	RejectRetur(id uint, reviewNote string, actor domain.EditRequestActor) (*domain.Retur, error)
	CancelPendingRetur(id uint, actor domain.EditRequestActor) (*domain.Retur, error)
	BatalkanRetur(id uint, actor domain.EditRequestActor) (*domain.Retur, error)
	KirimKeDistributor(id uint, distributorRef string, actor domain.EditRequestActor) (*domain.Retur, error)
	SelesaikanRetur(id uint, actor domain.EditRequestActor) (*domain.Retur, error)
}

type returService struct {
	db            *gorm.DB
	accountingSvc *AccountingService
}

func NewReturService(db *gorm.DB, accountingSvc ...*AccountingService) ReturService {
	var acc *AccountingService
	if len(accountingSvc) > 0 && accountingSvc[0] != nil {
		acc = accountingSvc[0]
	} else if db != nil {
		acc = NewAccountingService(db)
	}
	return &returService{db: db, accountingSvc: acc}
}

func broadcastReturSSEEvent(targetLocation, eventName string, payload map[string]interface{}) {
	if globalSSE == nil {
		return
	}
	globalSSE.Broadcast("sales:live", eventName, payload)
	loc := strings.TrimSpace(targetLocation)
	if loc != "" {
		globalSSE.Broadcast("sales:live:"+loc, eventName, payload)
	}
}

func normalizeReturType(raw string) string {
	v := strings.ToLower(strings.TrimSpace(raw))
	switch v {
	case "exchange", "tukar", "tukar_barang", "tukar_unit", "garansi", "swap":
		return "exchange"
	default:
		return "refund"
	}
}

func resolveActorIDOrFallback(actor domain.EditRequestActor) string {
	if strings.TrimSpace(actor.UserID) != "" {
		return strings.TrimSpace(actor.UserID)
	}
	if strings.TrimSpace(actor.Name) != "" {
		return strings.TrimSpace(actor.Name)
	}
	return "SYSTEM"
}

func enforceReturBranchAccess(actor domain.EditRequestActor, returLocation string, actionLabel string) error {
	normRole := normalizeEditRole(actor.Role)
	if normRole == "" || IsAutoApproveEditRole(actor.Role) {
		return nil
	}
	if normRole == "akuntan" {
		return fmt.Errorf("akses ditolak: role Akuntan tidak berwenang %s", actionLabel)
	}
	actorLoc := NormalizeStockLocation(actor.Location)
	retLoc := NormalizeStockLocation(returLocation)
	if strings.TrimSpace(actor.Location) != "" && !strings.EqualFold(actorLoc, retLoc) {
		return fmt.Errorf("akses ditolak: Anda hanya berwenang %s untuk cabang Anda (%s), bukan %s", actionLabel, actorLoc, retLoc)
	}
	return nil
}

// validateLocationStockForDeduction mengunci produk & product_stock lokasi (FOR UPDATE)
// serta memastikan stok global DAN stok lokasi tujuan cukup untuk dipotong (mencegah stok lokasi minus).
func validateLocationStockForDeduction(tx *gorm.DB, productID uint, location string, qty int) (*domain.Product, error) {
	loc := NormalizeStockLocation(location)

	var product domain.Product
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&product, productID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, errors.New("data produk tidak ditemukan")
		}
		return nil, err
	}
	if product.Saldo < float64(qty) {
		return nil, fmt.Errorf("stok global %s tidak mencukupi (sisa global: %.0f, dibutuhkan: %d)", product.Nama, product.Saldo, qty)
	}

	var locStock domain.ProductStock
	errLoc := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("product_id = ? AND location = ?", productID, loc).
		First(&locStock).Error

	if errLoc == nil {
		if locStock.Saldo < float64(qty) {
			return nil, fmt.Errorf("stok %s di %s tidak mencukupi (tersedia di %s: %.0f, dibutuhkan: %d)", product.Nama, loc, loc, locStock.Saldo, qty)
		}
		return &product, nil
	}

	if errors.Is(errLoc, gorm.ErrRecordNotFound) {
		// Cek apakah produk ini sudah memiliki catatan stok di lokasi lain
		var anyLocCount int64
		if err := tx.Model(&domain.ProductStock{}).Where("product_id = ?", productID).Count(&anyLocCount).Error; err != nil {
			return nil, err
		}
		if anyLocCount > 0 {
			return nil, fmt.Errorf("stok %s di %s tidak mencukupi (tersedia di %s: 0, dibutuhkan: %d)", product.Nama, loc, loc, qty)
		}
		// Produk legacy tanpa pemecahan product_stocks: lolos karena stok global sudah diverifikasi cukup
		return &product, nil
	}

	return nil, errLoc
}

// sumPendingReturQty menghitung total qty retur yang masih berstatus Pending pada satu baris item sales
// (opsional mengecualikan satu ID retur tertentu saat proses Approve).
func sumPendingReturQty(tx *gorm.DB, salesID uint, excludeReturID uint) (int, error) {
	var total int64
	q := tx.Model(&domain.Retur{}).
		Where("sales_id = ? AND approval_status = ?", salesID, "Pending")
	if excludeReturID > 0 {
		q = q.Where("id != ?", excludeReturID)
	}
	if err := q.Select("COALESCE(SUM(qty_retur), 0)").Scan(&total).Error; err != nil {
		return 0, err
	}
	return int(total), nil
}

// applyApprovedSalesReturTx mengeksekusi mutasi retur penjualan yang disetujui secara atomik:
// - Mendukung retur per-barang & retur parsial qty (hanya memotong item & qty yg diretur)
// - Menjaga PaymentMethods tetap menempel di item aktif lain pada nota multi-item
// - Membedakan skema "refund" (uang kembali / potong piutang + auto-jurnal 4102) vs "exchange" (tukar unit / garansi)
func (s *returService) applyApprovedSalesReturTx(tx *gorm.DB, retur *domain.Retur, sale *domain.Sales, loc string, actorID string) error {
	qty := retur.QtyRetur
	if qty <= 0 {
		qty = 1
	}

	if sale.Qty <= 0 || sale.IsReturs {
		return errors.New("seluruh qty pada item penjualan ini sudah diretur sebelumnya")
	}

	pendingOther, err := sumPendingReturQty(tx, sale.ID, retur.ID)
	if err != nil {
		return err
	}
	availableQty := int(sale.Qty) - pendingOther
	if qty > availableQty {
		return fmt.Errorf("qty retur (%d) melebihi sisa qty aktif yang tersedia (%d pcs)", qty, availableQty)
	}

	returType := normalizeReturType(retur.ReturType)
	retur.ReturType = returType
	if strings.TrimSpace(actorID) == "" {
		actorID = "SYSTEM"
	}

	// =========================================================================
	// MODE A: TUKAR BARANG / KLAIM GARANSI ("exchange") — Tanpa Refund Uang
	// =========================================================================
	if returType == "exchange" {
		retur.RefundAmount = 0
		retur.CashRefundAmount = 0
		retur.DebtReductionAmount = 0
		retur.ReturnedDiscount = 0
		retur.RefundMethod = "Tukar Barang / Garansi"

		if !retur.IsReturToCompany {
			// Toko langsung menyerahkan unit pengganti bagus dari rak toko ke customer;
			// barang rusak ditahan di toko (status Retur Sukses) untuk dikirim ke distributor.
			if _, err := validateLocationStockForDeduction(tx, sale.ProductID, loc, qty); err != nil {
				return err
			}
			if err := tx.Model(&domain.Product{}).
				Where("id = ?", sale.ProductID).
				Update("saldo", gorm.Expr("saldo - ?", qty)).Error; err != nil {
				return errors.New("gagal memotong stok unit pengganti untuk tukar barang")
			}
			_ = AdjustProductStock(tx, sale.ProductID, loc, -float64(qty), "RETUR_EXCHANGE_OUT", fmt.Sprintf("Tukar Barang (#%s)", sale.Invoice), retur.Reason, actorID)
			retur.ExchangeStockGiven = true
			retur.Status = "Retur Sukses"
		} else {
			// Customer menitipkan barang rusak ke toko untuk diklaim garansi langsung ke distributor.
			// Stok rak toko tidak berkurang & nanti saat barang pengganti tiba akan diserahkan ke customer.
			retur.ExchangeStockGiven = false
			retur.Status = "Retur ke Distributor"
		}
		return nil
	}

	// =========================================================================
	// MODE B: REFUND UANG / POTONG TAGIHAN ("refund") — Default
	// =========================================================================
	var refundVal, returnedDisc float64
	if float64(qty) >= sale.Qty {
		refundVal = sale.TotalNetto
		returnedDisc = sale.Discount
	} else {
		unitNetto := sale.TotalNetto / sale.Qty
		unitDisc := sale.Discount / sale.Qty
		refundVal = math.Round(unitNetto * float64(qty))
		returnedDisc = math.Round(unitDisc * float64(qty))
	}
	if refundVal < 0 {
		refundVal = 0
	}
	if returnedDisc < 0 {
		returnedDisc = 0
	}

	// Kunci seluruh baris aktif pada nota yang sama untuk kalkulasi piutang/pembayaran nota yang akurat
	var invoiceActiveSales []domain.Sales
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("invoice = ? AND is_returs = ?", sale.Invoice, false).
		Order("id asc").
		Find(&invoiceActiveSales).Error; err != nil {
		return err
	}

	var oldInvoiceNetto float64
	for _, row := range invoiceActiveSales {
		oldInvoiceNetto += row.TotalNetto
	}
	if oldInvoiceNetto <= 0 {
		oldInvoiceNetto = sale.TotalNetto
	}

	currentAmountPaid := sale.AmountPaid
	remainingDebt := math.Max(0, oldInvoiceNetto-currentAmountPaid)
	debtReduction := math.Min(remainingDebt, refundVal)
	cashRefund := math.Max(0, refundVal-debtReduction)

	// Snapshot kondisi sebelum retur untuk kebutuhan pembatalan (BatalkanRetur) yang akurat
	retur.PrevSaleStatus = sale.Status
	retur.PrevSaleIsDp = sale.IsDp
	retur.PrevSaleIsBon = sale.IsBon
	retur.RefundAmount = refundVal
	retur.CashRefundAmount = cashRefund
	retur.DebtReductionAmount = debtReduction
	retur.ReturnedDiscount = returnedDisc

	if strings.TrimSpace(retur.RefundMethod) == "" {
		if cashRefund <= 0 && debtReduction > 0 {
			retur.RefundMethod = "Potong Piutang"
		} else if strings.TrimSpace(sale.PaymentMethod) != "" && !strings.Contains(strings.ToLower(sale.PaymentMethod), "bon") {
			retur.RefundMethod = sale.PaymentMethod
		} else {
			retur.RefundMethod = "Tunai"
		}
	}

	// 1. Update HANYA item penjualan yang diretur (partial-safe)
	newQty := sale.Qty - float64(qty)
	if newQty < 0 {
		newQty = 0
	}
	newReturnedQty := sale.ReturnedQty + float64(qty)
	newTotalNetto := math.Max(0, sale.TotalNetto-refundVal)
	newDiscount := math.Max(0, sale.Discount-returnedDisc)
	isFullyReturned := newQty <= 0

	if err := tx.Model(&domain.Sales{}).Where("id = ?", sale.ID).Updates(map[string]interface{}{
		"qty":          newQty,
		"returned_qty": newReturnedQty,
		"total_netto":  newTotalNetto,
		"discount":     newDiscount,
		"is_returs":    isFullyReturned,
	}).Error; err != nil {
		return errors.New("gagal memperbarui rincian item penjualan saat retur")
	}

	// 2. Amankan PaymentMethods jika item ini habis diretur sementara item lain di nota yg sama masih aktif
	if isFullyReturned {
		var nextActiveSale domain.Sales
		if err := tx.Where("invoice = ? AND id != ? AND is_returs = ?", sale.Invoice, sale.ID, false).
			Order("id asc").First(&nextActiveSale).Error; err == nil && nextActiveSale.ID > 0 {
			_ = tx.Model(&domain.PaymentMethod{}).
				Where("sales_id = ?", sale.ID).
				Update("sales_id", nextActiveSale.ID).Error
		}
	}

	// 3. Sesuaikan AmountPaid & status Bon/DP nota secara proporsional
	newAmountPaid := math.Max(0, currentAmountPaid-cashRefund)
	newInvoiceNetto := math.Max(0, oldInvoiceNetto-refundVal)
	invoiceUpdates := map[string]interface{}{
		"amount_paid": newAmountPaid,
	}
	if newInvoiceNetto <= newAmountPaid+0.01 && (sale.IsBon || sale.IsDp || strings.EqualFold(sale.Status, "Belum Lunas") || strings.EqualFold(sale.Status, "DP") || strings.EqualFold(sale.Status, "Bon")) {
		invoiceUpdates["status"] = "Lunas"
		invoiceUpdates["is_dp"] = false
		invoiceUpdates["is_bon"] = false
	}
	if err := tx.Model(&domain.Sales{}).Where("invoice = ?", sale.Invoice).Updates(invoiceUpdates).Error; err != nil {
		return errors.New("gagal menyinkronkan pembayaran nota setelah retur")
	}

	// 4. Mutasi Stok (Global & Multi-Lokasi)
	if !retur.IsReturToCompany {
		if err := tx.Model(&domain.Product{}).
			Where("id = ?", sale.ProductID).
			Update("saldo", gorm.Expr("saldo + ?", qty)).Error; err != nil {
			return errors.New("gagal menambahkan kembali stok produk")
		}
		_ = AdjustProductStock(tx, sale.ProductID, loc, float64(qty), "RETUR_CUSTOMER", fmt.Sprintf("Retur Pelanggan (#%s)", sale.Invoice), retur.Reason, actorID)
		retur.Status = "Retur Sukses"
	} else {
		retur.Status = "Retur ke Distributor"
	}

	// 5. Integrasi Otomatis Akuntansi (Jurnal Kontra 4102) & Penyesuaian Piutang Dagang
	if s.accountingSvc != nil {
		s.accountingSvc.AutoPostReturJournal(tx, retur.ID, sale.Invoice, retur.RefundMethod, refundVal, cashRefund, debtReduction, time.Now(), loc)
		if debtReduction > 0 {
			s.accountingSvc.AutoAdjustPiutangOnRetur(tx, sale.Invoice, debtReduction, retur.Reason)
		}
	}

	return nil
}

func (s *returService) CreateRetur(req ReturRequest) (*domain.Retur, error) {
	if req.SalesID == 0 {
		return nil, errors.New("sales_id tidak valid")
	}
	if req.QtyRetur <= 0 {
		req.QtyRetur = 1
	}
	cleanReason := strings.TrimSpace(req.Reason)
	if cleanReason == "" {
		return nil, errors.New("alasan retur wajib diisi")
	}

	if strings.TrimSpace(req.UserRole) != "" && !CanRequestSalesDeleteOrRetur(req.UserRole) {
		return nil, errors.New("akses ditolak: role Anda tidak memiliki izin mengajukan retur penjualan")
	}

	isApprover := strings.TrimSpace(req.UserRole) == "" || IsAutoApproveEditRole(req.UserRole)
	returType := normalizeReturType(req.ReturType)

	var returData domain.Retur
	var targetLocation string
	var salesInvoice string

	err := s.db.Transaction(func(tx *gorm.DB) error {
		// 1. Kunci baris Sales (FOR UPDATE) agar bebas race-condition over-retur
		var sale domain.Sales
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&sale, req.SalesID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return errors.New("data transaksi penjualan tidak ditemukan")
			}
			return err
		}
		salesInvoice = sale.Invoice
		saleLoc := NormalizeStockLocation(sale.Location)
		targetLocation = saleLoc

		// 2. Cek apakah item masih punya sisa qty aktif & tidak melampaui sisa (qty - pending)
		if sale.Qty <= 0 || sale.IsReturs {
			return errors.New("seluruh qty pada item penjualan ini sudah diretur sebelumnya")
		}
		pendingQty, err := sumPendingReturQty(tx, sale.ID, 0)
		if err != nil {
			return err
		}
		availableQty := int(sale.Qty) - pendingQty
		if req.QtyRetur > availableQty {
			return fmt.Errorf("jumlah qty retur (%d) melebihi sisa qty aktif yang dapat diretur (%d pcs)", req.QtyRetur, availableQty)
		}

		// 3. BOLA/IDOR Prevention untuk role non-admin
		if !isApprover {
			if strings.TrimSpace(req.Location) != "" {
				actorLoc := NormalizeStockLocation(req.Location)
				if !strings.EqualFold(saleLoc, actorLoc) {
					return fmt.Errorf("akses ditolak: Anda hanya dapat mengajukan retur untuk nota transaksi cabang Anda (%s), bukan %s", actorLoc, saleLoc)
				}
			}
		}

		// 4. Resolusi User / Petugas Penanggung Jawab
		var resolvedUserID *string = req.UserID
		var resolvedUserName string = strings.TrimSpace(req.UserName)
		var resolvedUserRole string = strings.TrimSpace(req.UserRole)

		if resolvedUserID != nil && strings.TrimSpace(*resolvedUserID) != "" {
			var u domain.User
			if err := tx.Where("id = ? OR username = ?", *resolvedUserID, *resolvedUserID).First(&u).Error; err == nil {
				uid := u.ID
				resolvedUserID = &uid
				if resolvedUserName == "" {
					resolvedUserName = u.Name
				}
				if resolvedUserRole == "" {
					resolvedUserRole = u.Role
				}
			} else {
				resolvedUserID = nil
			}
		} else {
			resolvedUserID = nil
		}

		if resolvedUserName == "" {
			if sale.UserID != "" {
				var u domain.User
				if err := tx.Where("id = ? OR username = ?", sale.UserID, sale.UserID).First(&u).Error; err == nil {
					resolvedUserName = u.Name
					if resolvedUserRole == "" {
						resolvedUserRole = u.Role
					}
					if resolvedUserID == nil {
						resolvedUserID = &u.ID
					}
				}
			}
			if resolvedUserName == "" && sale.MemberName != "" {
				resolvedUserName = sale.MemberName
			}
		}

		now := time.Now()
		if !isApprover {
			// Hitung estimasi nilai refund agar tampil jelas di Inbox Approval Admin
			estRefund := 0.0
			if returType == "refund" && sale.Qty > 0 {
				if float64(req.QtyRetur) >= sale.Qty {
					estRefund = sale.TotalNetto
				} else {
					estRefund = math.Round((sale.TotalNetto / sale.Qty) * float64(req.QtyRetur))
				}
			}

			returData = domain.Retur{
				SalesID:          &req.SalesID,
				ProductID:        &sale.ProductID,
				QtyRetur:         req.QtyRetur,
				Location:         saleLoc,
				Reason:           cleanReason,
				Status:           "Menunggu Approval",
				IsRetur:          false,
				IsReturToCompany: req.IsReturToCompany,
				ReturType:        returType,
				RefundMethod:     strings.TrimSpace(req.RefundMethod),
				RefundAmount:     estRefund,
				DistributorRef:   strings.TrimSpace(req.DistributorRef),
				UserID:           resolvedUserID,
				UserName:         resolvedUserName,
				UserRole:         resolvedUserRole,
				ApprovalStatus:   "Pending",
				IsAutoApproved:   false,
				CreatedAt:        now,
				UpdatedAt:        now,
			}
			return tx.Create(&returData).Error
		}

		// Admin / Super Admin -> Auto-Approve & langsung eksekusi mutasi atomik
		approverID := ""
		if resolvedUserID != nil {
			approverID = *resolvedUserID
		}

		returData = domain.Retur{
			SalesID:          &req.SalesID,
			ProductID:        &sale.ProductID,
			QtyRetur:         req.QtyRetur,
			Location:         saleLoc,
			Reason:           cleanReason,
			Status:           "Retur Sukses",
			IsRetur:          true,
			IsReturToCompany: req.IsReturToCompany,
			ReturType:        returType,
			RefundMethod:     strings.TrimSpace(req.RefundMethod),
			DistributorRef:   strings.TrimSpace(req.DistributorRef),
			UserID:           resolvedUserID,
			UserName:         resolvedUserName,
			UserRole:         resolvedUserRole,
			ApprovalStatus:   "Approved",
			IsAutoApproved:   true,
			ApprovedByID:     approverID,
			ApprovedByName:   resolvedUserName,
			ApprovedByRole:   resolvedUserRole,
			ApprovedAt:       &now,
			ReviewNote:       "Auto-approved (Admin / Super Admin)",
			CreatedAt:        now,
			UpdatedAt:        now,
		}

		if err := tx.Create(&returData).Error; err != nil {
			return err
		}

		if err := s.applyApprovedSalesReturTx(tx, &returData, &sale, saleLoc, approverID); err != nil {
			return err
		}

		return tx.Save(&returData).Error
	})

	if err != nil {
		return nil, err
	}

	_ = s.db.Preload("Product").Preload("Sales.Product").Preload("User").First(&returData, returData.ID).Error

	eventName := "retur_created"
	if returData.ApprovalStatus == "Pending" {
		eventName = "retur_request_created"
	}
	broadcastReturSSEEvent(targetLocation, eventName, map[string]interface{}{
		"id":              returData.ID,
		"sales_id":        req.SalesID,
		"sales_invoice":   salesInvoice,
		"qty":             returData.QtyRetur,
		"status":          returData.Status,
		"retur_type":      returData.ReturType,
		"refund_amount":   returData.RefundAmount,
		"approval_status": returData.ApprovalStatus,
		"location":        targetLocation,
		"user_name":       returData.UserName,
		"reason":          returData.Reason,
	})

	return &returData, nil
}

func (s *returService) CreateDirectRetur(req DirectReturRequest) (*domain.Retur, error) {
	if req.ProductID == 0 {
		return nil, errors.New("product_id tidak valid")
	}
	if req.QtyRetur <= 0 {
		req.QtyRetur = 1
	}
	cleanReason := strings.TrimSpace(req.Reason)
	if cleanReason == "" {
		return nil, errors.New("alasan retur wajib diisi")
	}

	if strings.TrimSpace(req.UserRole) != "" && !CanRequestSalesDeleteOrRetur(req.UserRole) {
		return nil, errors.New("akses ditolak: role Anda tidak memiliki izin mengajukan retur produk")
	}

	isApprover := strings.TrimSpace(req.UserRole) == "" || IsAutoApproveEditRole(req.UserRole)
	targetLocation := NormalizeStockLocation(req.Location)

	var returData domain.Retur

	err := s.db.Transaction(func(tx *gorm.DB) error {
		// 1. Kunci produk & validasi stok GLOBAL serta stok LOKASI spesifik (cegah stok lokasi minus)
		if _, err := validateLocationStockForDeduction(tx, req.ProductID, targetLocation, req.QtyRetur); err != nil {
			return err
		}

		// 2. Resolusi User / Petugas Penanggung Jawab
		var resolvedUserID *string = req.UserID
		var resolvedUserName string = strings.TrimSpace(req.UserName)
		var resolvedUserRole string = strings.TrimSpace(req.UserRole)

		if resolvedUserID != nil && strings.TrimSpace(*resolvedUserID) != "" {
			var u domain.User
			if err := tx.Where("id = ? OR username = ?", *resolvedUserID, *resolvedUserID).First(&u).Error; err == nil {
				uid := u.ID
				resolvedUserID = &uid
				if resolvedUserName == "" {
					resolvedUserName = u.Name
				}
				if resolvedUserRole == "" {
					resolvedUserRole = u.Role
				}
			} else {
				resolvedUserID = nil
			}
		} else {
			resolvedUserID = nil
		}

		now := time.Now()
		if !isApprover {
			returData = domain.Retur{
				SalesID:          nil,
				ProductID:        &req.ProductID,
				QtyRetur:         req.QtyRetur,
				Location:         targetLocation,
				Reason:           cleanReason,
				Status:           "Menunggu Approval",
				IsRetur:          false,
				IsReturToCompany: true,
				ReturType:        "exchange",
				DistributorRef:   strings.TrimSpace(req.DistributorRef),
				UserID:           resolvedUserID,
				UserName:         resolvedUserName,
				UserRole:         resolvedUserRole,
				ApprovalStatus:   "Pending",
				IsAutoApproved:   false,
				CreatedAt:        now,
				UpdatedAt:        now,
			}
			return tx.Create(&returData).Error
		}

		// Admin / Super Admin -> Auto-Approve & langsung potong stok global + lokasi
		finalStatus := strings.TrimSpace(req.Status)
		if finalStatus == "" || strings.EqualFold(finalStatus, "Menunggu Approval") {
			finalStatus = "Retur ke Distributor"
		}
		approverID := ""
		if resolvedUserID != nil {
			approverID = *resolvedUserID
		}

		returData = domain.Retur{
			SalesID:          nil,
			ProductID:        &req.ProductID,
			QtyRetur:         req.QtyRetur,
			Location:         targetLocation,
			Reason:           cleanReason,
			Status:           finalStatus,
			IsRetur:          true,
			IsReturToCompany: true,
			ReturType:        "exchange",
			DistributorRef:   strings.TrimSpace(req.DistributorRef),
			UserID:           resolvedUserID,
			UserName:         resolvedUserName,
			UserRole:         resolvedUserRole,
			ApprovalStatus:   "Approved",
			IsAutoApproved:   true,
			ApprovedByID:     approverID,
			ApprovedByName:   resolvedUserName,
			ApprovedByRole:   resolvedUserRole,
			ApprovedAt:       &now,
			ReviewNote:       "Auto-approved (Admin / Super Admin)",
			CreatedAt:        now,
			UpdatedAt:        now,
		}

		if err := tx.Create(&returData).Error; err != nil {
			return err
		}

		if err := tx.Model(&domain.Product{}).
			Where("id = ?", req.ProductID).
			Update("saldo", gorm.Expr("saldo - ?", req.QtyRetur)).Error; err != nil {
			return errors.New("gagal memotong stok produk untuk retur distributor")
		}
		_ = AdjustProductStock(tx, req.ProductID, targetLocation, -float64(req.QtyRetur), "RETUR_DISTRIBUTOR", fmt.Sprintf("Retur ke Pabrik (#%d)", returData.ID), cleanReason, approverID)

		return nil
	})

	if err != nil {
		return nil, err
	}

	_ = s.db.Preload("Product").Preload("User").First(&returData, returData.ID).Error

	eventName := "retur_created"
	if returData.ApprovalStatus == "Pending" {
		eventName = "retur_request_created"
	}
	broadcastReturSSEEvent(targetLocation, eventName, map[string]interface{}{
		"id":              returData.ID,
		"product_id":      req.ProductID,
		"qty":             returData.QtyRetur,
		"status":          returData.Status,
		"approval_status": returData.ApprovalStatus,
		"location":        targetLocation,
		"user_name":       returData.UserName,
		"reason":          returData.Reason,
	})

	return &returData, nil
}

// ApproveRetur menyetujui pengajuan retur yang berstatus Pending dan mengeksekusi mutasi stok + akuntansi secara atomik.
func (s *returService) ApproveRetur(id uint, reviewNote string, actor domain.EditRequestActor) (*domain.Retur, error) {
	if !IsAutoApproveEditRole(actor.Role) {
		return nil, errors.New("akses ditolak: hanya Admin atau Super Admin yang berhak menyetujui pengajuan retur")
	}

	var retur domain.Retur
	var targetLocation string
	var salesInvoice string

	err := s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&retur, id).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return errors.New("data pengajuan retur tidak ditemukan")
			}
			return err
		}
		if retur.ApprovalStatus != "Pending" {
			return fmt.Errorf("pengajuan retur ini sudah diproses sebelumnya (status approval: %s)", retur.ApprovalStatus)
		}

		qty := retur.QtyRetur
		if qty <= 0 {
			qty = 1
		}

		now := time.Now()
		actorID := resolveActorIDOrFallback(actor)

		if retur.SalesID != nil && *retur.SalesID > 0 {
			var sale domain.Sales
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&sale, *retur.SalesID).Error; err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return errors.New("transaksi penjualan asal sudah tidak ditemukan atau telah dihapus")
				}
				return err
			}
			salesInvoice = sale.Invoice
			loc := retur.Location
			if strings.TrimSpace(loc) == "" {
				loc = sale.Location
			}
			loc = NormalizeStockLocation(loc)
			targetLocation = loc
			retur.Location = loc

			if err := s.applyApprovedSalesReturTx(tx, &retur, &sale, loc, actorID); err != nil {
				return err
			}
		} else {
			// Retur langsung produk toko ke pabrik/distributor
			if retur.ProductID == nil || *retur.ProductID == 0 {
				return errors.New("product_id pada pengajuan retur langsung tidak valid")
			}
			loc := NormalizeStockLocation(retur.Location)
			targetLocation = loc
			retur.Location = loc

			if _, err := validateLocationStockForDeduction(tx, *retur.ProductID, loc, qty); err != nil {
				return err
			}

			if err := tx.Model(&domain.Product{}).
				Where("id = ?", *retur.ProductID).
				Update("saldo", gorm.Expr("saldo - ?", qty)).Error; err != nil {
				return errors.New("gagal memotong stok produk untuk retur distributor")
			}
			_ = AdjustProductStock(tx, *retur.ProductID, loc, -float64(qty), "RETUR_DISTRIBUTOR", fmt.Sprintf("Retur ke Pabrik (#%d)", retur.ID), retur.Reason, actorID)
			retur.Status = "Retur ke Distributor"
			retur.IsReturToCompany = true
		}

		retur.IsRetur = true
		retur.ApprovalStatus = "Approved"
		retur.ApprovedByID = actor.UserID
		retur.ApprovedByName = actor.Name
		retur.ApprovedByRole = actor.Role
		retur.ApprovedAt = &now
		retur.ReviewNote = strings.TrimSpace(reviewNote)
		retur.UpdatedAt = now

		return tx.Save(&retur).Error
	})

	if err != nil {
		return nil, err
	}

	_ = s.db.Preload("Product").Preload("Sales.Product").Preload("User").First(&retur, retur.ID).Error

	broadcastReturSSEEvent(targetLocation, "retur_request_updated", map[string]interface{}{
		"id":              retur.ID,
		"sales_invoice":   salesInvoice,
		"qty":             retur.QtyRetur,
		"status":          retur.Status,
		"retur_type":      retur.ReturType,
		"refund_amount":   retur.RefundAmount,
		"approval_status": retur.ApprovalStatus,
		"location":        targetLocation,
		"approved_by":     retur.ApprovedByName,
	})

	return &retur, nil
}

// RejectRetur menolak pengajuan retur yang berstatus Pending tanpa mengubah stok maupun transaksi penjualan.
func (s *returService) RejectRetur(id uint, reviewNote string, actor domain.EditRequestActor) (*domain.Retur, error) {
	if !IsAutoApproveEditRole(actor.Role) {
		return nil, errors.New("akses ditolak: hanya Admin atau Super Admin yang berhak menolak pengajuan retur")
	}

	var retur domain.Retur
	err := s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&retur, id).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return errors.New("data pengajuan retur tidak ditemukan")
			}
			return err
		}
		if retur.ApprovalStatus != "Pending" {
			return fmt.Errorf("pengajuan retur ini sudah diproses sebelumnya (status approval: %s)", retur.ApprovalStatus)
		}

		now := time.Now()
		retur.ApprovalStatus = "Rejected"
		retur.Status = "Retur Ditolak"
		retur.IsRetur = false
		retur.ApprovedByID = actor.UserID
		retur.ApprovedByName = actor.Name
		retur.ApprovedByRole = actor.Role
		retur.ApprovedAt = &now
		retur.ReviewNote = strings.TrimSpace(reviewNote)
		retur.UpdatedAt = now

		return tx.Save(&retur).Error
	})

	if err != nil {
		return nil, err
	}

	_ = s.db.Preload("Product").Preload("Sales.Product").Preload("User").First(&retur, retur.ID).Error

	broadcastReturSSEEvent(retur.Location, "retur_request_updated", map[string]interface{}{
		"id":              retur.ID,
		"status":          retur.Status,
		"approval_status": retur.ApprovalStatus,
		"location":        retur.Location,
		"approved_by":     retur.ApprovedByName,
	})

	return &retur, nil
}

// CancelPendingRetur memungkinkan pengaju asli (atau Admin/Super Admin) membatalkan pengajuan retur yang masih Pending.
func (s *returService) CancelPendingRetur(id uint, actor domain.EditRequestActor) (*domain.Retur, error) {
	var retur domain.Retur
	err := s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&retur, id).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return errors.New("data pengajuan retur tidak ditemukan")
			}
			return err
		}
		if retur.ApprovalStatus != "Pending" {
			return errors.New("hanya pengajuan retur yang masih menunggu persetujuan yang dapat dibatalkan")
		}
		ownerID := ""
		if retur.UserID != nil {
			ownerID = *retur.UserID
		}
		if !IsAutoApproveEditRole(actor.Role) && (ownerID == "" || ownerID != actor.UserID) {
			return errors.New("akses ditolak: Anda hanya dapat membatalkan pengajuan retur milik Anda sendiri")
		}

		now := time.Now()
		retur.ApprovalStatus = "Cancelled"
		retur.Status = "Retur Dibatalkan"
		retur.IsRetur = false
		retur.ReviewNote = "Dibatalkan oleh pengaju sebelum disetujui"
		retur.UpdatedAt = now
		return tx.Save(&retur).Error
	})

	if err != nil {
		return nil, err
	}

	broadcastReturSSEEvent(retur.Location, "retur_request_updated", map[string]interface{}{
		"id":              retur.ID,
		"status":          retur.Status,
		"approval_status": retur.ApprovalStatus,
		"location":        retur.Location,
	})

	return &retur, nil
}

// hydrateReturUsers menyelesaikan nama & role user menggunakan 1 batch query (anti N+1).
func (s *returService) hydrateReturUsers(results []domain.Retur) {
	if len(results) == 0 {
		return
	}

	userIDSet := make(map[string]struct{})
	for i := range results {
		if results[i].User == nil || results[i].User.Name == "" {
			if results[i].UserID != nil && strings.TrimSpace(*results[i].UserID) != "" {
				userIDSet[strings.TrimSpace(*results[i].UserID)] = struct{}{}
			}
			if strings.TrimSpace(results[i].Sales.UserID) != "" {
				userIDSet[strings.TrimSpace(results[i].Sales.UserID)] = struct{}{}
			}
		}
	}

	userMap := make(map[string]domain.User)
	if len(userIDSet) > 0 {
		ids := make([]string, 0, len(userIDSet))
		for id := range userIDSet {
			ids = append(ids, id)
		}
		var users []domain.User
		if err := s.db.Where("id IN ? OR username IN ?", ids, ids).Find(&users).Error; err == nil {
			for _, u := range users {
				userMap[u.ID] = u
				if u.Username != "" {
					userMap[u.Username] = u
				}
			}
		}
	}

	for i := range results {
		if results[i].User == nil || results[i].User.Name == "" {
			if results[i].UserID != nil && strings.TrimSpace(*results[i].UserID) != "" {
				if u, ok := userMap[strings.TrimSpace(*results[i].UserID)]; ok {
					uCopy := u
					results[i].User = &uCopy
					if results[i].UserName == "" {
						results[i].UserName = u.Name
					}
					if results[i].UserRole == "" {
						results[i].UserRole = u.Role
					}
				}
			}
		}
		if results[i].UserName == "" && results[i].Sales.User.Name != "" {
			results[i].UserName = results[i].Sales.User.Name
			if results[i].UserRole == "" {
				results[i].UserRole = results[i].Sales.User.Role
			}
		}
		if results[i].UserName == "" && strings.TrimSpace(results[i].Sales.UserID) != "" {
			if u, ok := userMap[strings.TrimSpace(results[i].Sales.UserID)]; ok {
				results[i].UserName = u.Name
				if results[i].UserRole == "" {
					results[i].UserRole = u.Role
				}
			}
		}
		if results[i].UserName == "" && results[i].Sales.MemberName != "" {
			results[i].UserName = results[i].Sales.MemberName
		}
		if results[i].Location == "" && results[i].Sales.Location != "" {
			results[i].Location = results[i].Sales.Location
		}
		if results[i].ReturType == "" {
			results[i].ReturType = "refund"
		}
	}
}

func (s *returService) GetAllRetur() ([]domain.Retur, error) {
	return s.GetRetursFiltered(domain.EditRequestActor{Role: "superadmin"}, domain.ReturFilter{})
}

func (s *returService) GetAllReturForActor(actor domain.EditRequestActor) ([]domain.Retur, error) {
	return s.GetRetursFiltered(actor, domain.ReturFilter{})
}

// GetRetursFiltered mendukung filter approval_status, status, location, search, limit, offset + isolasi cabang/role.
func (s *returService) GetRetursFiltered(actor domain.EditRequestActor, filter domain.ReturFilter) ([]domain.Retur, error) {
	var results []domain.Retur
	q := s.db.Preload("Product").
		Preload("Sales.Product").
		Preload("Sales.User").
		Preload("User")

	normRole := normalizeEditRole(actor.Role)
	isApprover := normRole == "" || IsAutoApproveEditRole(actor.Role)
	if !isApprover && normRole != "akuntan" {
		actorLoc := NormalizeStockLocation(actor.Location)
		if normRole == "superkasir" || normRole == "supersubkasir" {
			if actor.UserID != "" {
				q = q.Where("(user_id = ? OR LOWER(location) = LOWER(?))", actor.UserID, actorLoc)
			} else {
				q = q.Where("LOWER(location) = LOWER(?)", actorLoc)
			}
		} else {
			q = q.Where("user_id = ?", actor.UserID)
		}
	}

	if strings.TrimSpace(filter.ApprovalStatus) != "" {
		q = q.Where("LOWER(approval_status) = LOWER(?)", strings.TrimSpace(filter.ApprovalStatus))
	}
	if strings.TrimSpace(filter.Status) != "" {
		q = q.Where("LOWER(status) = LOWER(?)", strings.TrimSpace(filter.Status))
	}
	if strings.TrimSpace(filter.Location) != "" && !strings.EqualFold(strings.TrimSpace(filter.Location), "Semua Toko") {
		q = q.Where("LOWER(location) = LOWER(?)", NormalizeStockLocation(filter.Location))
	}
	if strings.TrimSpace(filter.Search) != "" {
		pat := "%" + strings.ToLower(strings.TrimSpace(filter.Search)) + "%"
		q = q.Where(
			"LOWER(reason) LIKE ? OR LOWER(user_name) LIKE ? OR LOWER(distributor_ref) LIKE ? OR sales_id IN (SELECT id FROM sales WHERE LOWER(invoice) LIKE ?) OR product_id IN (SELECT id FROM products WHERE LOWER(nama) LIKE ? OR LOWER(kode) LIKE ?)",
			pat, pat, pat, pat, pat, pat,
		)
	}

	q = q.Order("CASE WHEN approval_status = 'Pending' THEN 0 ELSE 1 END ASC, created_at desc, id desc")
	if filter.Limit > 0 {
		if filter.Limit > 500 {
			filter.Limit = 500
		}
		q = q.Limit(filter.Limit)
	}
	if filter.Offset > 0 {
		q = q.Offset(filter.Offset)
	}

	if err := q.Find(&results).Error; err != nil {
		return nil, err
	}

	s.hydrateReturUsers(results)
	return results, nil
}

// 1. BATALKAN RETUR: Mengembalikan qty/total_netto/is_returs/pembayaran/piutang/jurnal & stok secara persis.
func (s *returService) BatalkanRetur(id uint, actor domain.EditRequestActor) (*domain.Retur, error) {
	if actor.Role != "" && !IsAutoApproveEditRole(actor.Role) {
		return nil, errors.New("akses ditolak: hanya Admin atau Super Admin yang berhak membatalkan retur yang sudah disetujui")
	}

	var retur domain.Retur
	actorID := resolveActorIDOrFallback(actor)

	err := s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Preload("Sales").First(&retur, id).Error; err != nil {
			return errors.New("data retur tidak ditemukan")
		}
		if retur.ApprovalStatus != "" && retur.ApprovalStatus != "Approved" {
			return errors.New("hanya retur yang sudah disetujui yang dapat dibatalkan melalui aksi ini")
		}
		if retur.Status != "Retur Sukses" {
			return errors.New("hanya retur berstatus Retur Sukses (Di Toko) yang dapat dibatalkan")
		}

		qtyDibatalkan := retur.QtyRetur
		if qtyDibatalkan <= 0 {
			qtyDibatalkan = 1
		}

		prodID := retur.Sales.ProductID
		if prodID == 0 && retur.ProductID != nil {
			prodID = *retur.ProductID
		}
		loc := retur.Location
		if loc == "" {
			loc = retur.Sales.Location
		}
		loc = NormalizeStockLocation(loc)
		returType := normalizeReturType(retur.ReturType)

		if returType == "exchange" {
			// Pembatalan tukar barang: unit bagus pengganti kembali ke rak toko (+qty)
			if prodID > 0 && retur.ExchangeStockGiven {
				if err := tx.Model(&domain.Product{}).Where("id = ?", prodID).Update("saldo", gorm.Expr("saldo + ?", qtyDibatalkan)).Error; err != nil {
					return err
				}
				_ = AdjustProductStock(tx, prodID, loc, float64(qtyDibatalkan), "RETUR_EXCHANGE_CANCEL", fmt.Sprintf("Batal Tukar Barang (#%d)", retur.ID), retur.Reason, actorID)
			}
		} else {
			// Pembatalan retur refund: kembalikan qty, total_netto, discount, is_returs, pembayaran, piutang & jurnal
			if retur.SalesID != nil && *retur.SalesID > 0 {
				var sale domain.Sales
				if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&sale, *retur.SalesID).Error; err == nil {
					restoreNetto := retur.RefundAmount
					if restoreNetto <= 0 && sale.HJual > 0 {
						restoreNetto = sale.HJual * float64(qtyDibatalkan)
					}
					newQty := sale.Qty + float64(qtyDibatalkan)
					newReturnedQty := math.Max(0, sale.ReturnedQty-float64(qtyDibatalkan))
					newTotalNetto := sale.TotalNetto + restoreNetto
					newDiscount := sale.Discount + retur.ReturnedDiscount

					if err := tx.Model(&domain.Sales{}).Where("id = ?", sale.ID).Updates(map[string]interface{}{
						"qty":          newQty,
						"returned_qty": newReturnedQty,
						"total_netto":  newTotalNetto,
						"discount":     newDiscount,
						"is_returs":    newQty <= 0,
					}).Error; err != nil {
						return err
					}

					// Kembalikan AmountPaid & status Bon/DP nota jika sempat berubah
					invUpdates := map[string]interface{}{}
					if retur.CashRefundAmount > 0 {
						invUpdates["amount_paid"] = gorm.Expr("amount_paid + ?", retur.CashRefundAmount)
					}
					if retur.DebtReductionAmount > 0 {
						prevStatus := strings.TrimSpace(retur.PrevSaleStatus)
						if prevStatus == "" {
							prevStatus = "Belum Lunas"
						}
						invUpdates["status"] = prevStatus
						invUpdates["is_dp"] = retur.PrevSaleIsDp
						invUpdates["is_bon"] = retur.PrevSaleIsBon
					}
					if len(invUpdates) > 0 {
						if err := tx.Model(&domain.Sales{}).Where("invoice = ?", sale.Invoice).Updates(invUpdates).Error; err != nil {
							return err
						}
					}

					if s.accountingSvc != nil {
						s.accountingSvc.ReverseReturJournal(tx, retur.ID)
						if retur.DebtReductionAmount > 0 {
							s.accountingSvc.ReversePiutangOnReturCancel(tx, sale.Invoice, retur.DebtReductionAmount)
						}
					}
				}
			}

			// Kurangi stok toko (karena barang kembali dibawa oleh customer)
			if prodID > 0 {
				if _, err := validateLocationStockForDeduction(tx, prodID, loc, qtyDibatalkan); err != nil {
					return err
				}
				if err := tx.Model(&domain.Product{}).Where("id = ?", prodID).Update("saldo", gorm.Expr("saldo - ?", qtyDibatalkan)).Error; err != nil {
					return err
				}
				_ = AdjustProductStock(tx, prodID, loc, -float64(qtyDibatalkan), "RETUR_CANCEL", fmt.Sprintf("Batal Retur (#%d)", retur.ID), retur.Reason, actorID)
			}
		}

		retur.Status = "Retur Dibatalkan"
		retur.UpdatedAt = time.Now()
		return tx.Save(&retur).Error
	})

	if err == nil {
		broadcastReturSSEEvent(retur.Location, "retur_request_updated", map[string]interface{}{
			"id":              retur.ID,
			"status":          retur.Status,
			"approval_status": retur.ApprovalStatus,
			"location":        retur.Location,
		})
	}
	return &retur, err
}

// 2. RETUR KE DISTRIBUTOR: Mengirim barang retur ke distributor dengan proteksi BOLA & audit trail actor.
func (s *returService) KirimKeDistributor(id uint, distributorRef string, actor domain.EditRequestActor) (*domain.Retur, error) {
	var retur domain.Retur
	actorID := resolveActorIDOrFallback(actor)

	err := s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Preload("Sales").First(&retur, id).Error; err != nil {
			return errors.New("data retur tidak ditemukan")
		}
		if retur.ApprovalStatus != "" && retur.ApprovalStatus != "Approved" {
			return errors.New("retur ini belum disetujui Admin / Super Admin sehingga belum bisa dikirim ke distributor")
		}
		if retur.Status != "Retur Sukses" {
			return errors.New("hanya retur berstatus Retur Sukses (Di Toko) yang bisa dikirim ke distributor")
		}

		loc := retur.Location
		if loc == "" {
			loc = retur.Sales.Location
		}
		loc = NormalizeStockLocation(loc)
		if err := enforceReturBranchAccess(actor, loc, "mengirim retur ke distributor"); err != nil {
			return err
		}

		qtyKirim := retur.QtyRetur
		if qtyKirim <= 0 {
			qtyKirim = 1
		}

		prodID := retur.Sales.ProductID
		if prodID == 0 && retur.ProductID != nil {
			prodID = *retur.ProductID
		}

		returType := normalizeReturType(retur.ReturType)
		// Jika returType == "exchange" & ExchangeStockGiven == true, unit bagus sudah dipotong saat approval,
		// sehingga barang yang dikirim ke distributor adalah unit rusak (jangan potong stok rak bagus lagi).
		if !(returType == "exchange" && retur.ExchangeStockGiven) && prodID > 0 {
			if _, err := validateLocationStockForDeduction(tx, prodID, loc, qtyKirim); err != nil {
				return err
			}
			if err := tx.Model(&domain.Product{}).Where("id = ?", prodID).Update("saldo", gorm.Expr("saldo - ?", qtyKirim)).Error; err != nil {
				return err
			}
			_ = AdjustProductStock(tx, prodID, loc, -float64(qtyKirim), "RETUR_DISTRIBUTOR", fmt.Sprintf("Kirim Retur ke Distributor (#%d)", retur.ID), retur.Reason, actorID)
		}

		if strings.TrimSpace(distributorRef) != "" {
			retur.DistributorRef = strings.TrimSpace(distributorRef)
		}
		retur.Status = "Retur ke Distributor"
		retur.IsReturToCompany = true
		retur.UpdatedAt = time.Now()
		return tx.Save(&retur).Error
	})

	if err == nil {
		broadcastReturSSEEvent(retur.Location, "retur_request_updated", map[string]interface{}{
			"id":              retur.ID,
			"status":          retur.Status,
			"approval_status": retur.ApprovalStatus,
			"location":        retur.Location,
		})
	}
	return &retur, err
}

// 3. SELESAIKAN RETUR: Barang pengganti dari distributor telah tiba (dengan BOLA, audit trail & logika stok exchange-aware).
func (s *returService) SelesaikanRetur(id uint, actor domain.EditRequestActor) (*domain.Retur, error) {
	var retur domain.Retur
	actorID := resolveActorIDOrFallback(actor)

	err := s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Preload("Sales").First(&retur, id).Error; err != nil {
			return errors.New("data retur tidak ditemukan")
		}
		if retur.ApprovalStatus != "" && retur.ApprovalStatus != "Approved" {
			return errors.New("retur ini belum disetujui Admin / Super Admin")
		}
		if retur.Status != "Retur ke Distributor" {
			return errors.New("hanya retur yang sedang diproses di distributor yang bisa diselesaikan")
		}

		loc := retur.Location
		if loc == "" {
			loc = retur.Sales.Location
		}
		loc = NormalizeStockLocation(loc)
		if err := enforceReturBranchAccess(actor, loc, "menyelesaikan retur distributor"); err != nil {
			return err
		}

		qtyKembali := retur.QtyRetur
		if qtyKembali <= 0 {
			qtyKembali = 1
		}

		prodID := retur.Sales.ProductID
		if prodID == 0 && retur.ProductID != nil {
			prodID = *retur.ProductID
		}

		returType := normalizeReturType(retur.ReturType)
		// Tambah stok toko apabila:
		// - Direct retur (SalesID == nil), ATAU
		// - Retur refund (customer sudah dapat uang kembali, sehingga barang pengganti milik toko), ATAU
		// - Retur tukar barang di mana toko sudah menyerahkan unit rak ke customer (ExchangeStockGiven == true).
		// Sebaliknya, jika retur titip klaim garansi customer (exchange & !ExchangeStockGiven & SalesID != nil),
		// barang pengganti dari distributor diserahkan langsung ke customer sehingga stok toko tidak bertambah.
		shouldRestock := retur.SalesID == nil || returType == "refund" || retur.ExchangeStockGiven

		if shouldRestock && prodID > 0 {
			if err := tx.Model(&domain.Product{}).Where("id = ?", prodID).Update("saldo", gorm.Expr("saldo + ?", qtyKembali)).Error; err != nil {
				return err
			}
			_ = AdjustProductStock(tx, prodID, loc, float64(qtyKembali), "RETUR_DISTRIBUTOR_IN", fmt.Sprintf("Selesai Retur Distributor (#%d)", retur.ID), retur.Reason, actorID)
		}

		retur.Status = "Selesai (Distributor)"
		retur.UpdatedAt = time.Now()
		return tx.Save(&retur).Error
	})

	if err == nil {
		broadcastReturSSEEvent(retur.Location, "retur_request_updated", map[string]interface{}{
			"id":              retur.ID,
			"status":          retur.Status,
			"approval_status": retur.ApprovalStatus,
			"location":        retur.Location,
		})
	}
	return &retur, err
}
