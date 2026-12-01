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

func TestMatchPaymentMethodFilterPrecision(t *testing.T) {
	cases := []struct {
		pmType string
		filter string
		isBon  bool
		want   bool
	}{
		{"EDC - BRI", "EDC - BRI", false, true},
		{"EDC - BRI (Pelunasan)", "EDC - BRI", false, true},
		{"EDC - BCA", "EDC - BRI", false, false},
		{"Transfer - BRI", "EDC - BRI", false, false},
		{"EDC - BCA, Transfer - BRI", "EDC - BRI", false, false},
		{"EDC - BRI", "EDC", false, true},
		{"EDC - BCA", "EDC", false, true},
		{"Transfer - BRI", "EDC", false, false},
		{"Transfer - MANDIRI", "Transfer - MANDIRI", false, true},
		{"Transfer - MANDIRI", "Transfer", false, true},
		{"Kredit - FIF", "Kredit - FIF", false, true},
		{"FIF", "Kredit - FIF", false, true},
		{"Kredit - ADIRA", "Kredit - FIF", false, false},
		{"Kredit - ADIRA", "Kredit", false, true},
		{"Tunai", "Tunai", false, true},
		{"EDC - BRI", "Tunai", false, false},
		{"Bon / Utang", "Bon / Utang", true, true},
	}

	for _, tc := range cases {
		got := service.MatchPaymentMethodFilter(tc.pmType, tc.filter, tc.isBon)
		if got != tc.want {
			t.Errorf("MatchPaymentMethodFilter(%q, %q, %v) = %v, want %v", tc.pmType, tc.filter, tc.isBon, got, tc.want)
		}
	}
}

func TestSalesPaymentFilterAndSplitPaymentExport(t *testing.T) {
	setupFeatureTestDB(t)
	database := db.Postgres.DB

	accountingSvc := service.NewAccountingService(database)
	txSvc := service.NewTransactionService(database, accountingSvc)

	var product domain.Product
	var user domain.User
	if err := database.First(&product).Error; err != nil {
		t.Skip("skip karena tidak ada data product di DB test")
	}
	if err := database.First(&user).Error; err != nil {
		t.Skip("skip karena tidak ada data user di DB test")
	}

	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	testDate := time.Date(2026, 12, 6, 14, 0, 0, 0, time.Local)
	startDate := "2026-12-01"
	endDate := "2026-12-10"
	testLoc := "Toko Split Test " + suffix

	// 1. Nota Split Payment: Total 5.000.000 -> Tunai 2.100.000 (kembalian 100.000 -> Tunai bersih 2.000.000) + EDC - BRI 3.000.000
	invSplit := "INV-SPL-BRI-" + suffix
	saleSplit := domain.Sales{
		Invoice:       invSplit,
		ProductID:     product.ID,
		UserID:        user.ID,
		MemberName:    "Kasir Split",
		Qty:           1,
		HJual:         5000000,
		TotalNetto:    5000000,
		AmountPaid:    5100000,
		PaymentMethod: "Tunai, EDC - BRI",
		Status:        "Lunas",
		Location:      testLoc,
	}
	saleSplit.CreatedAt = testDate
	if err := database.Create(&saleSplit).Error; err != nil {
		t.Fatalf("gagal create saleSplit: %v", err)
	}
	pmSplit1 := domain.PaymentMethod{SalesID: saleSplit.ID, Type: "Tunai", Amount: "2100000", Status: "Bayar"}
	pmSplit2 := domain.PaymentMethod{SalesID: saleSplit.ID, Type: "EDC - BRI", Amount: "3000000", Status: "Bayar"}
	if err := database.Create(&pmSplit1).Error; err != nil {
		t.Fatalf("gagal create pmSplit1: %v", err)
	}
	if err := database.Create(&pmSplit2).Error; err != nil {
		t.Fatalf("gagal create pmSplit2: %v", err)
	}

	// 2. Nota Pengecoh (Decoy): Split EDC - BCA 1.000.000 + Transfer - BRI 1.000.000
	// HARUS TIDAK MUNCUL saat filter "EDC - BRI"!
	invDecoy := "INV-DEC-BCABRI-" + suffix
	saleDecoy := domain.Sales{
		Invoice:       invDecoy,
		ProductID:     product.ID,
		UserID:        user.ID,
		MemberName:    "Kasir Decoy",
		Qty:           1,
		HJual:         2000000,
		TotalNetto:    2000000,
		AmountPaid:    2000000,
		PaymentMethod: "EDC - BCA, Transfer - BRI",
		Status:        "Lunas",
		Location:      testLoc,
	}
	saleDecoy.CreatedAt = testDate
	if err := database.Create(&saleDecoy).Error; err != nil {
		t.Fatalf("gagal create saleDecoy: %v", err)
	}
	pmDecoy1 := domain.PaymentMethod{SalesID: saleDecoy.ID, Type: "EDC - BCA", Amount: "1000000", Status: "Bayar"}
	pmDecoy2 := domain.PaymentMethod{SalesID: saleDecoy.ID, Type: "Transfer - BRI", Amount: "1000000", Status: "Bayar"}
	if err := database.Create(&pmDecoy1).Error; err != nil {
		t.Fatalf("gagal create pmDecoy1: %v", err)
	}
	if err := database.Create(&pmDecoy2).Error; err != nil {
		t.Fatalf("gagal create pmDecoy2: %v", err)
	}

	t.Cleanup(func() {
		database.Unscoped().Where("sales_id IN ?", []uint{saleSplit.ID, saleDecoy.ID}).Delete(&domain.PaymentMethod{})
		database.Unscoped().Delete(&saleSplit)
		database.Unscoped().Delete(&saleDecoy)
	})

	// A. Filter "EDC - BRI" di GetPaginatedSales
	groupsBRI, _, err := txSvc.GetPaginatedSales(domain.SalesFilter{
		StartDate: startDate,
		EndDate:   endDate,
		Location:  testLoc,
		Method:    "EDC - BRI",
		Page:      1,
		Limit:     20,
	})
	if err != nil {
		t.Fatalf("GetPaginatedSales EDC - BRI error: %v", err)
	}
	if len(groupsBRI) != 1 || groupsBRI[0].Invoice != invSplit {
		t.Fatalf("expected only invSplit (%s) for EDC - BRI, got %d groups", invSplit, len(groupsBRI))
	}
	if !groupsBRI[0].IsSplitPayment {
		t.Fatalf("expected IsSplitPayment=true")
	}
	if groupsBRI[0].FilteredMethodPaid != 3000000 || groupsBRI[0].FilteredMethodNet != 3000000 {
		t.Fatalf("expected FilteredMethodPaid/Net=3000000 (hanya porsi EDC - BRI), got paid=%.0f net=%.0f",
			groupsBRI[0].FilteredMethodPaid, groupsBRI[0].FilteredMethodNet)
	}

	// B. Filter "Tunai" pada nota Split yang sama -> kembalian 100.000 harus dipotong dari Tunai (2.100.000 - 100.000 = 2.000.000)
	groupsTunai, _, err := txSvc.GetPaginatedSales(domain.SalesFilter{
		StartDate: startDate,
		EndDate:   endDate,
		Location:  testLoc,
		Method:    "Tunai",
		Page:      1,
		Limit:     20,
	})
	if err != nil {
		t.Fatalf("GetPaginatedSales Tunai error: %v", err)
	}
	if len(groupsTunai) != 1 || groupsTunai[0].FilteredMethodPaid != 2100000 || groupsTunai[0].FilteredMethodNet != 2000000 {
		t.Fatalf("expected Tunai paid=2100000 net=2000000, got len=%d paid=%.0f net=%.0f",
			len(groupsTunai), groupsTunai[0].FilteredMethodPaid, groupsTunai[0].FilteredMethodNet)
	}

	// C. Filter kategori "EDC" (Semua Bank EDC) -> harus menampilkan invSplit (3jt) DAN invDecoy (1jt)
	groupsAllEDC, _, err := txSvc.GetPaginatedSales(domain.SalesFilter{
		StartDate: startDate,
		EndDate:   endDate,
		Location:  testLoc,
		Method:    "EDC",
		Page:      1,
		Limit:     20,
	})
	if err != nil {
		t.Fatalf("GetPaginatedSales EDC error: %v", err)
	}
	if len(groupsAllEDC) != 2 {
		t.Fatalf("expected 2 groups for broad EDC filter, got %d", len(groupsAllEDC))
	}

	// D. Export Excel Riwayat Transaksi dengan filter "EDC - BRI" -> HANYA nominal 3.000.000 yang masuk!
	xlsxBytes, err := txSvc.ExportSalesExcel(domain.SalesFilter{
		StartDate: startDate,
		EndDate:   endDate,
		Location:  testLoc,
		Method:    "EDC - BRI",
	}, "Tester Akuntan")
	if err != nil {
		t.Fatalf("ExportSalesExcel EDC - BRI error: %v", err)
	}

	wb, err := excelize.OpenReader(bytes.NewReader(xlsxBytes))
	if err != nil {
		t.Fatalf("gagal baca workbook excel: %v", err)
	}
	defer wb.Close()

	// Cek Sheet 4: Rekap Metode Bayar -> hanya boleh ada EDC - BRI (3.000.000), TIDAK BOLEH ada Tunai!
	rowsPM, err := wb.GetRows("Rekap Metode Bayar")
	if err != nil {
		t.Fatalf("gagal baca sheet Rekap Metode Bayar: %v", err)
	}
	joinedPM := ""
	for _, r := range rowsPM {
		joinedPM += strings.Join(r, " | ") + "\n"
	}
	if !strings.Contains(joinedPM, "EDC - BRI") || !strings.Contains(joinedPM, "3,000,000") {
		t.Fatalf("Rekap Metode Bayar seharusnya memuat EDC - BRI sebesar 3,000,000:\n%s", joinedPM)
	}
	if strings.Contains(joinedPM, "2,100,000") || strings.Contains(joinedPM, "2,000,000") {
		t.Fatalf("Rekap Metode Bayar filter EDC - BRI tidak boleh memuat nominal Tunai dari split payment:\n%s", joinedPM)
	}

	// Cek Sheet 2: Rekap Per Nota -> kolom Dibayar & Diterima untuk invSplit harus 3,000,000 (bukan 5,100,000 atau 5,000,000)
	rowsNota, err := wb.GetRows("Rekap Per Nota")
	if err != nil {
		t.Fatalf("gagal baca sheet Rekap Per Nota: %v", err)
	}
	foundSplitNota := false
	for _, r := range rowsNota {
		line := strings.Join(r, " | ")
		if strings.Contains(line, invDecoy) {
			t.Fatalf("invDecoy (%s) tidak boleh muncul di export filter EDC - BRI", invDecoy)
		}
		if strings.Contains(line, invSplit) {
			foundSplitNota = true
			if !strings.Contains(line, "3,000,000") {
				t.Fatalf("baris Rekap Per Nota untuk split payment harus mencatat nominal EDC - BRI 3,000,000:\n%s", line)
			}
			if strings.Contains(line, "5,100,000") {
				t.Fatalf("baris Rekap Per Nota untuk split payment tidak boleh memakai total bayar nota 5,100,000:\n%s", line)
			}
		}
	}
	if !foundSplitNota {
		t.Fatalf("invSplit (%s) tidak ditemukan di sheet Rekap Per Nota", invSplit)
	}
}
