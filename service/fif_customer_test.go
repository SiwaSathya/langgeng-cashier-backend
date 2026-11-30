package service_test

import (
	"backend-cashier/db"
	"backend-cashier/domain"
	"backend-cashier/service"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestFIFPaymentRequiresCustomerNameOnly(t *testing.T) {
	setupFeatureTestDB(t)
	database := db.Postgres.DB
	accountingSvc := service.NewAccountingService(database)
	trxSvc := service.NewTransactionService(database, accountingSvc)

	var product domain.Product
	var user domain.User
	if err := database.Where("saldo >= ?", 5).First(&product).Error; err != nil {
		t.Skip("Tidak ada produk dengan saldo >= 5 di DB uji")
	}
	if err := database.First(&user).Error; err != nil {
		t.Skip("Tidak ada user di DB uji")
	}

	origSaldo := product.Saldo
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	invFif := "PJL-FIF-TEST-" + suffix
	invAdira := "PJL-ADIRA-TEST-" + suffix

	var createdCustomerIDs []uint
	t.Cleanup(func() {
		for _, inv := range []string{invFif, invAdira} {
			_ = trxSvc.DeleteSales(inv)
			var saleIDs []uint
			database.Unscoped().Model(&domain.Sales{}).Where("invoice = ?", inv).Pluck("id", &saleIDs)
			if len(saleIDs) > 0 {
				database.Unscoped().Where("sales_id IN ?", saleIDs).Delete(&domain.PaymentMethod{})
			}
			database.Unscoped().Where("invoice = ?", inv).Delete(&domain.Sales{})
		}
		if len(createdCustomerIDs) > 0 {
			database.Unscoped().Where("id IN ?", createdCustomerIDs).Delete(&domain.Customer{})
		}
		database.Model(&domain.Product{}).Where("id = ?", product.ID).Update("saldo", origSaldo)
	})

	// 1. FIF tanpa Nama Customer -> harus ditolak
	_, err := trxSvc.CreateSales(domain.CreateTransactionRequest{
		Invoice:       "PJL-FIF-FAIL-" + suffix,
		UserID:        user.ID,
		MemberName:    user.Name,
		Location:      "Toko Utama",
		PaymentMethod: "Kredit - FIF",
		AmountPaid:    100000,
		PaymentMethods: []domain.PaymentMethod{
			{Type: "Kredit - FIF", Amount: "100000", Status: "Lunas"},
		},
		Items: []domain.SalesItemRequest{
			{ProductSearch: product.Kode, Qty: 1, Price: 100000},
		},
	})
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "fif") {
		t.Fatalf("diharapkan error validasi FIF saat nama customer kosong, got: %v", err)
	}

	// 2. FIF hanya dengan Nama Customer (No HP, KTP, Umur, Alamat kosong/nullable) -> harus berhasil
	resFif, err := trxSvc.CreateSales(domain.CreateTransactionRequest{
		Invoice:       invFif,
		UserID:        user.ID,
		MemberName:    user.Name,
		Location:      "Toko Utama",
		PaymentMethod: "Kredit - FIF",
		AmountPaid:    100000,
		Customer: domain.CustomerRequest{
			Name: "Budi Santoso FIF",
		},
		PaymentMethods: []domain.PaymentMethod{
			{Type: "Kredit - FIF", Amount: "100000", Status: "Lunas"},
		},
		Items: []domain.SalesItemRequest{
			{ProductSearch: product.Kode, Qty: 1, Price: 100000},
		},
	})
	if err != nil {
		t.Fatalf("transaksi FIF dengan Nama Customer saja seharusnya berhasil, got: %v", err)
	}
	var savedFif domain.Sales
	if err := database.Preload("Customer").Where("invoice = ?", resFif.Invoice).First(&savedFif).Error; err != nil {
		t.Fatalf("gagal membaca transaksi FIF tersimpan: %v", err)
	}
	if savedFif.CustomerID == nil || *savedFif.CustomerID == 0 {
		t.Fatalf("transaksi FIF seharusnya menyimpan dan menautkan CustomerID")
	}
	createdCustomerIDs = append(createdCustomerIDs, *savedFif.CustomerID)
	if savedFif.Customer.Name != "Budi Santoso FIF" {
		t.Fatalf("nama customer mismatch: got %q, want %q", savedFif.Customer.Name, "Budi Santoso FIF")
	}
	if savedFif.Customer.PhoneNumber != "" || savedFif.Customer.IdentityNumber != "" || savedFif.Customer.Address != "" || savedFif.Customer.Age != 0 {
		t.Fatalf("field customer opsional seharusnya tetap kosong/0, got: %+v", savedFif.Customer)
	}

	// 3. Kredit non-FIF (ADIRA) tanpa Nama Customer -> tetap diizinkan
	resAdira, err := trxSvc.CreateSales(domain.CreateTransactionRequest{
		Invoice:       invAdira,
		UserID:        user.ID,
		MemberName:    user.Name,
		Location:      "Toko Utama",
		PaymentMethod: "Kredit - ADIRA",
		AmountPaid:    100000,
		PaymentMethods: []domain.PaymentMethod{
			{Type: "Kredit - ADIRA", Amount: "100000", Status: "Lunas"},
		},
		Items: []domain.SalesItemRequest{
			{ProductSearch: product.Kode, Qty: 1, Price: 100000},
		},
	})
	if err != nil {
		t.Fatalf("transaksi Kredit - ADIRA tanpa nama customer seharusnya tetap berhasil, got: %v", err)
	}
	var savedAdira domain.Sales
	if err := database.Where("invoice = ?", resAdira.Invoice).First(&savedAdira).Error; err == nil && savedAdira.CustomerID != nil {
		createdCustomerIDs = append(createdCustomerIDs, *savedAdira.CustomerID)
	}
}
