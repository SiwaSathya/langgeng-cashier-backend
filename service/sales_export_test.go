package service_test

import (
	"backend-cashier/db"
	"backend-cashier/domain"
	"backend-cashier/service"
	"bytes"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/xuri/excelize/v2"
)

func TestExportSalesExcel(t *testing.T) {
	setupFeatureTestDB(t)
	database := db.Postgres.DB
	accountingSvc := service.NewAccountingService(database)
	trxSvc := service.NewTransactionService(database, accountingSvc)

	// 1. Validasi format & rentang tanggal
	if _, err := trxSvc.ExportSalesExcel(domain.SalesFilter{StartDate: "2026/01/01"}, "Tester"); err == nil {
		t.Fatalf("diharapkan error untuk format start_date tidak valid")
	}
	if _, err := trxSvc.ExportSalesExcel(domain.SalesFilter{StartDate: "2026-05-10", EndDate: "2026-05-01"}, "Tester"); err == nil {
		t.Fatalf("diharapkan error ketika start_date > end_date")
	}

	var product domain.Product
	var user domain.User
	if err := database.Where("saldo >= ?", 10).First(&product).Error; err != nil {
		t.Skip("Tidak ada produk dengan saldo >= 10 di DB uji")
	}
	if err := database.First(&user).Error; err != nil {
		t.Skip("Tidak ada user di DB uji")
	}

	origSaldo := product.Saldo
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	invCash := "PJL-XLS-CASH-" + suffix
	invFif := "PJL-XLS-FIF-" + suffix
	invDP := "PJL-XLS-DP-" + suffix
	var createdCustomerIDs []uint

	t.Cleanup(func() {
		for _, inv := range []string{invCash, invFif, invDP} {
			_ = trxSvc.DeleteSales(inv)
			var saleIDs []uint
			database.Unscoped().Model(&domain.Sales{}).Where("invoice = ?", inv).Pluck("id", &saleIDs)
			if len(saleIDs) > 0 {
				database.Unscoped().Where("sales_id IN ?", saleIDs).Delete(&domain.PaymentMethod{})
			}
			database.Unscoped().Where("invoice = ?", inv).Delete(&domain.Sales{})
			database.Unscoped().Where("sales_invoice = ?", inv).Delete(&domain.PiutangDagang{})
			var jIDs []uint
			database.Unscoped().Model(&domain.JournalEntry{}).Where("entry_number = ?", "JV-SALES-"+inv).Pluck("id", &jIDs)
			if len(jIDs) > 0 {
				database.Unscoped().Where("journal_entry_id IN ?", jIDs).Delete(&domain.JournalItem{})
				database.Unscoped().Where("id IN ?", jIDs).Delete(&domain.JournalEntry{})
			}
		}
		if len(createdCustomerIDs) > 0 {
			database.Unscoped().Where("customer_id IN ?", createdCustomerIDs).Delete(&domain.PiutangDagang{})
			database.Unscoped().Where("id IN ?", createdCustomerIDs).Delete(&domain.Customer{})
		}
		database.Model(&domain.Product{}).Where("id = ?", product.ID).Update("saldo", origSaldo)
	})

	// Buat 3 transaksi: Tunai Lunas, Kredit FIF Lunas, dan DP Belum Lunas
	_, err := trxSvc.CreateSales(domain.CreateTransactionRequest{
		Invoice:       invCash,
		UserID:        user.ID,
		MemberName:    "Pelanggan Tunai XLS",
		Location:      "Toko Utama",
		PaymentMethod: "Bayar Tunai",
		AmountPaid:    250000,
		PaymentMethods: []domain.PaymentMethod{
			{Type: "Bayar Tunai", Amount: "250000", Status: "Lunas"},
		},
		Items: []domain.SalesItemRequest{
			{ProductSearch: product.Kode, Qty: 2, Price: 111000, Discount: 0},
		},
	})
	if err != nil {
		t.Fatalf("gagal membuat transaksi tunai: %v", err)
	}

	_, err = trxSvc.CreateSales(domain.CreateTransactionRequest{
		Invoice:       invFif,
		UserID:        user.ID,
		MemberName:    "Pelanggan FIF XLS",
		Location:      "Toko Utama",
		PaymentMethod: "Kredit - FIF",
		AmountPaid:    555000,
		Customer:      domain.CustomerRequest{Name: "Customer FIF Excel"},
		PaymentMethods: []domain.PaymentMethod{
			{Type: "Kredit - FIF", Amount: "555000", Status: "Lunas"},
		},
		Items: []domain.SalesItemRequest{
			{ProductSearch: product.Kode, Qty: 1, Price: 555000, Discount: 0},
		},
	})
	if err != nil {
		t.Fatalf("gagal membuat transaksi FIF: %v", err)
	}

	_, err = trxSvc.CreateSales(domain.CreateTransactionRequest{
		Invoice:       invDP,
		UserID:        user.ID,
		MemberName:    "Pelanggan DP XLS",
		Location:      "Toko Utama",
		PaymentMethod: "Transfer - BCA",
		AmountPaid:    100000,
		IsDp:          true,
		Customer: domain.CustomerRequest{
			Name:        "Customer DP Excel",
			PhoneNumber: "081234567899",
			Address:     "Jl. Gajah Mada No. 7",
		},
		PaymentMethods: []domain.PaymentMethod{
			{Type: "Transfer - BCA", Amount: "100000", Status: "DP"},
		},
		Items: []domain.SalesItemRequest{
			{ProductSearch: product.Kode, Qty: 1, Price: 300000, Discount: 0},
		},
	})
	if err != nil {
		t.Fatalf("gagal membuat transaksi DP: %v", err)
	}

	for _, inv := range []string{invFif, invDP} {
		var s domain.Sales
		if err := database.Where("invoice = ?", inv).First(&s).Error; err == nil && s.CustomerID != nil && *s.CustomerID > 0 {
			createdCustomerIDs = append(createdCustomerIDs, *s.CustomerID)
		}
	}

	today := time.Now().Format("2006-01-02")

	// 2. Export seluruh transaksi hari ini dengan filter search suffix
	xlsBytes, err := trxSvc.ExportSalesExcel(domain.SalesFilter{
		StartDate: today,
		EndDate:   today,
		Search:    suffix,
	}, "Super Admin (SUPERADMIN)")
	if err != nil {
		t.Fatalf("ExportSalesExcel gagal: %v", err)
	}
	if len(xlsBytes) == 0 {
		t.Fatalf("ExportSalesExcel mengembalikan byte kosong")
	}

	f, err := excelize.OpenReader(bytes.NewReader(xlsBytes))
	if err != nil {
		t.Fatalf("gagal membuka output Excel: %v", err)
	}
	defer func() { _ = f.Close() }()

	expectedSheets := []string{
		"Ringkasan Eksekutif",
		"Rekap Per Nota",
		"Detail Item Penjualan",
		"Rekap Metode Bayar",
		"Rekap Harian",
		"Piutang DP & Bon",
	}
	actualSheets := f.GetSheetList()
	if len(actualSheets) != len(expectedSheets) {
		t.Fatalf("jumlah sheet tidak sesuai: got %v, want %v", actualSheets, expectedSheets)
	}
	for i, name := range expectedSheets {
		if actualSheets[i] != name {
			t.Fatalf("sheet[%d] mismatch: got %q, want %q", i, actualSheets[i], name)
		}
	}

	// Cek 3 invoice muncul di Rekap Per Nota
	notaRows, err := f.GetRows("Rekap Per Nota")
	if err != nil {
		t.Fatalf("gagal membaca sheet Rekap Per Nota: %v", err)
	}
	foundInvs := map[string]bool{}
	for _, row := range notaRows {
		for _, cell := range row {
			if cell == invCash || cell == invFif || cell == invDP {
				foundInvs[cell] = true
			}
		}
	}
	for _, inv := range []string{invCash, invFif, invDP} {
		if !foundInvs[inv] {
			t.Fatalf("invoice %s tidak ditemukan di sheet Rekap Per Nota", inv)
		}
	}

	// Cek DP muncul di Piutang DP & Bon dengan data pelanggan lengkap
	piutangRows, err := f.GetRows("Piutang DP & Bon")
	if err != nil {
		t.Fatalf("gagal membaca sheet Piutang DP & Bon: %v", err)
	}
	foundDPInPiutang := false
	for _, row := range piutangRows {
		joined := strings.Join(row, " | ")
		if strings.Contains(joined, invDP) && strings.Contains(joined, "Customer DP Excel") && strings.Contains(joined, "081234567899") {
			foundDPInPiutang = true
		}
		if strings.Contains(joined, invCash) {
			t.Fatalf("transaksi Lunas %s seharusnya tidak masuk ke sheet Piutang DP & Bon", invCash)
		}
	}
	if !foundDPInPiutang {
		t.Fatalf("invoice DP %s tidak ditemukan di sheet Piutang DP & Bon", invDP)
	}

	// 3. Cek filter metode bayar 'FIF' (harus match 'Kredit - FIF' via LIKE)
	fifBytes, err := trxSvc.ExportSalesExcel(domain.SalesFilter{
		StartDate: today,
		EndDate:   today,
		Search:    suffix,
		Method:    "FIF",
	}, "Akuntan (AKUNTAN)")
	if err != nil {
		t.Fatalf("ExportSalesExcel filter FIF gagal: %v", err)
	}
	fFif, err := excelize.OpenReader(bytes.NewReader(fifBytes))
	if err != nil {
		t.Fatalf("gagal membuka output Excel FIF: %v", err)
	}
	defer func() { _ = fFif.Close() }()

	fifNotaRows, _ := fFif.GetRows("Rekap Per Nota")
	hasFif, hasCash := false, false
	for _, row := range fifNotaRows {
		for _, cell := range row {
			if cell == invFif {
				hasFif = true
			}
			if cell == invCash {
				hasCash = true
			}
		}
	}
	if !hasFif || hasCash {
		t.Fatalf("filter method=FIF harus hanya memuat %s (hasFif=%v, hasCash=%v)", invFif, hasFif, hasCash)
	}
}
