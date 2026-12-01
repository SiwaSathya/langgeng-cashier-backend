package service

import (
	"backend-cashier/domain"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// StandardCOAHeaderAccounts mengembalikan 11 akun Header/Grup hierarkis (Level 1, IsHeader = true)
// agar COA memiliki struktur induk-anak standar SAK tanpa mengubah kode 69 akun detail yang sudah fix.
func StandardCOAHeaderAccounts() []domain.Account {
	return []domain.Account{
		{Code: "1000", Name: "ASET", Type: "ASSET", NormalPosition: "DEBET", IsHeader: true, Level: 1, AccountGroup: "CURRENT_ASSET", FiscalClassification: "DEDUCTIBLE", CashFlowCategory: "NONE", IsActive: true, Description: "Grup Utama Aset"},
		{Code: "1100", Name: "ASET LANCAR", Type: "ASSET", NormalPosition: "DEBET", IsHeader: true, Level: 1, AccountGroup: "CURRENT_ASSET", FiscalClassification: "DEDUCTIBLE", CashFlowCategory: "NONE", IsActive: true, Description: "Grup Kas, Bank, Piutang & Persediaan"},
		{Code: "1200", Name: "ASET TETAP", Type: "ASSET", NormalPosition: "DEBET", IsHeader: true, Level: 1, AccountGroup: "FIXED_ASSET", FiscalClassification: "DEDUCTIBLE", CashFlowCategory: "INVESTING", IsActive: true, Description: "Grup Inventaris, Kendaraan & Akumulasi Penyusutan"},
		{Code: "1300", Name: "INVESTASI & ASET LAINNYA", Type: "ASSET", NormalPosition: "DEBET", IsHeader: true, Level: 1, AccountGroup: "INVESTMENT", FiscalClassification: "DEDUCTIBLE", CashFlowCategory: "INVESTING", IsActive: true, Description: "Grup Investasi Jangka Panjang"},
		{Code: "2000", Name: "LIABILITAS", Type: "LIABILITY", NormalPosition: "KREDIT", IsHeader: true, Level: 1, AccountGroup: "CURRENT_LIABILITY", FiscalClassification: "DEDUCTIBLE", CashFlowCategory: "NONE", IsActive: true, Description: "Grup Utama Kewajiban / Utang"},
		{Code: "2100", Name: "LIABILITAS JANGKA PENDEK", Type: "LIABILITY", NormalPosition: "KREDIT", IsHeader: true, Level: 1, AccountGroup: "CURRENT_LIABILITY", FiscalClassification: "DEDUCTIBLE", CashFlowCategory: "OPERATING", IsActive: true, Description: "Grup Utang Dagang, Uang Muka & Pajak"},
		{Code: "2200", Name: "LIABILITAS JANGKA PANJANG", Type: "LIABILITY", NormalPosition: "KREDIT", IsHeader: true, Level: 1, AccountGroup: "LONG_TERM_LIABILITY", FiscalClassification: "DEDUCTIBLE", CashFlowCategory: "FINANCING", IsActive: true, Description: "Grup Pinjaman & Utang Bank Jangka Panjang"},
		{Code: "3000", Name: "EKUITAS", Type: "EQUITY", NormalPosition: "KREDIT", IsHeader: true, Level: 1, AccountGroup: "EQUITY", FiscalClassification: "DEDUCTIBLE", CashFlowCategory: "FINANCING", IsActive: true, Description: "Grup Modal, Prive & Laba Ditahan"},
		{Code: "4000", Name: "PENDAPATAN", Type: "REVENUE", NormalPosition: "KREDIT", IsHeader: true, Level: 1, AccountGroup: "REVENUE", FiscalClassification: "DEDUCTIBLE", CashFlowCategory: "OPERATING", IsActive: true, Description: "Grup Pendapatan Usaha & Lainnya"},
		{Code: "5000", Name: "HARGA POKOK PENJUALAN (HPP)", Type: "COGS", NormalPosition: "DEBET", IsHeader: true, Level: 1, AccountGroup: "COGS", FiscalClassification: "DEDUCTIBLE", CashFlowCategory: "OPERATING", IsActive: true, Description: "Grup Pembelian & Harga Pokok Penjualan"},
		{Code: "6000", Name: "BEBAN OPERASIONAL", Type: "EXPENSE", NormalPosition: "DEBET", IsHeader: true, Level: 1, AccountGroup: "OPERATING_EXPENSE", FiscalClassification: "DEDUCTIBLE", CashFlowCategory: "OPERATING", IsActive: true, Description: "Grup Biaya Operasional & Pajak"},
	}
}

// StandardCOAAccounts mengembalikan daftar resmi 69 Bagan Akun Standar (COA) fix perusahaan
// lengkap dengan kelompok laporan SAK, klasifikasi fiskal, dan kategori arus kas.
func StandardCOAAccounts() []domain.Account {
	return []domain.Account{
		// --- ASSET LANCAR & KAS/BANK (11xx) ---
		{Code: "1101", Name: "KAS", Type: "ASSET", NormalPosition: "DEBET", Level: 2, AccountGroup: "CURRENT_ASSET", FiscalClassification: "DEDUCTIBLE", CashFlowCategory: "CASH", IsActive: true, Description: "Kas Tunai Toko"},
		{Code: "1102", Name: "PIUTANG DAGANG", Type: "ASSET", NormalPosition: "DEBET", Level: 2, AccountGroup: "CURRENT_ASSET", FiscalClassification: "DEDUCTIBLE", CashFlowCategory: "OPERATING", IsActive: true, Description: "Piutang Usaha Pelanggan"},
		{Code: "1103", Name: "PIUTANG LAIN LAIN", Type: "ASSET", NormalPosition: "DEBET", Level: 2, AccountGroup: "CURRENT_ASSET", FiscalClassification: "DEDUCTIBLE", CashFlowCategory: "OPERATING", IsActive: true, Description: "Piutang Lain-lain"},
		{Code: "1104", Name: "PIUTANG KARYAWAN", Type: "ASSET", NormalPosition: "DEBET", Level: 2, AccountGroup: "CURRENT_ASSET", FiscalClassification: "DEDUCTIBLE", CashFlowCategory: "OPERATING", IsActive: true, Description: "Piutang / Kasbon Karyawan"},
		{Code: "1105", Name: "PPN MASUKAN", Type: "ASSET", NormalPosition: "DEBET", Level: 2, AccountGroup: "CURRENT_ASSET", FiscalClassification: "DEDUCTIBLE", CashFlowCategory: "OPERATING", IsActive: true, Description: "Pajak Pertambahan Nilai Masukan"},
		{Code: "1106", Name: "UANG MUKA PEMBELIAN", Type: "ASSET", NormalPosition: "DEBET", Level: 2, AccountGroup: "CURRENT_ASSET", FiscalClassification: "DEDUCTIBLE", CashFlowCategory: "OPERATING", IsActive: true, Description: "Uang Muka Pembelian ke Supplier"},
		{Code: "1107", Name: "BRI 4560", Type: "ASSET", NormalPosition: "DEBET", Level: 2, AccountGroup: "CURRENT_ASSET", FiscalClassification: "DEDUCTIBLE", CashFlowCategory: "CASH", IsActive: true, Description: "Rekening Bank BRI 4560 (EDC BRI)"},
		{Code: "1108", Name: "BRI 5563", Type: "ASSET", NormalPosition: "DEBET", Level: 2, AccountGroup: "CURRENT_ASSET", FiscalClassification: "DEDUCTIBLE", CashFlowCategory: "CASH", IsActive: true, Description: "Rekening Bank BRI 5563 (Transfer BRI)"},
		{Code: "1109", Name: "BRI 6500", Type: "ASSET", NormalPosition: "DEBET", Level: 2, AccountGroup: "CURRENT_ASSET", FiscalClassification: "DEDUCTIBLE", CashFlowCategory: "CASH", IsActive: true, Description: "Rekening Bank BRI 6500"},
		{Code: "1110", Name: "BNI 9442", Type: "ASSET", NormalPosition: "DEBET", Level: 2, AccountGroup: "CURRENT_ASSET", FiscalClassification: "DEDUCTIBLE", CashFlowCategory: "CASH", IsActive: true, Description: "Rekening Bank BNI 9442 (Transfer BNI)"},
		{Code: "1111", Name: "BNI 3815", Type: "ASSET", NormalPosition: "DEBET", Level: 2, AccountGroup: "CURRENT_ASSET", FiscalClassification: "DEDUCTIBLE", CashFlowCategory: "CASH", IsActive: true, Description: "Rekening Bank BNI 3815 (EDC BNI)"},
		{Code: "1112", Name: "BCA", Type: "ASSET", NormalPosition: "DEBET", Level: 2, AccountGroup: "CURRENT_ASSET", FiscalClassification: "DEDUCTIBLE", CashFlowCategory: "CASH", IsActive: true, Description: "Rekening Bank BCA"},
		{Code: "1113", Name: "BANK MANDIRI", Type: "ASSET", NormalPosition: "DEBET", Level: 2, AccountGroup: "CURRENT_ASSET", FiscalClassification: "DEDUCTIBLE", CashFlowCategory: "CASH", IsActive: true, Description: "Rekening Bank Mandiri (Transfer & EDC Mandiri)"},
		{Code: "1114", Name: "TITIPAN SEMENTARA", Type: "ASSET", NormalPosition: "DEBET", Level: 2, AccountGroup: "CURRENT_ASSET", FiscalClassification: "DEDUCTIBLE", CashFlowCategory: "OPERATING", IsActive: true, Description: "Dana Titipan Sementara"},
		{Code: "1115", Name: "PERSEDIAAN BARANG DAGANGAN", Type: "ASSET", NormalPosition: "DEBET", Level: 2, AccountGroup: "CURRENT_ASSET", FiscalClassification: "DEDUCTIBLE", CashFlowCategory: "OPERATING", IsActive: true, Description: "Persediaan Stok Barang Dagangan"},

		// --- ASSET TETAP & INVESTASI (12xx - 13xx) ---
		{Code: "1201", Name: "INVENTARIS TOKO", Type: "ASSET", NormalPosition: "DEBET", Level: 2, AccountGroup: "FIXED_ASSET", FiscalClassification: "DEDUCTIBLE", CashFlowCategory: "INVESTING", IsActive: true, Description: "Inventaris & Peralatan Toko"},
		{Code: "1202", Name: "KENDARAAN", Type: "ASSET", NormalPosition: "DEBET", Level: 2, AccountGroup: "FIXED_ASSET", FiscalClassification: "DEDUCTIBLE", CashFlowCategory: "INVESTING", IsActive: true, Description: "Kendaraan Operasional"},
		{Code: "1203", Name: "AKUMULASI PENYUSUTAN PERALATAN", Type: "ASSET", NormalPosition: "KREDIT", Level: 2, AccountGroup: "FIXED_ASSET", FiscalClassification: "DEDUCTIBLE", CashFlowCategory: "INVESTING", IsActive: true, Description: "Akumulasi Penyusutan Peralatan & Inventaris"},
		{Code: "1301", Name: "INVESTASI SAHAM", Type: "ASSET", NormalPosition: "DEBET", Level: 2, AccountGroup: "INVESTMENT", FiscalClassification: "FINAL_TAX", CashFlowCategory: "INVESTING", IsActive: true, Description: "Investasi Saham"},

		// --- LIABILITY / KEWAJIBAN (21xx - 22xx) ---
		{Code: "2101", Name: "UTANG DAGANG", Type: "LIABILITY", NormalPosition: "KREDIT", Level: 2, AccountGroup: "CURRENT_LIABILITY", FiscalClassification: "DEDUCTIBLE", CashFlowCategory: "OPERATING", IsActive: true, Description: "Utang Pembelian Barang ke Supplier"},
		{Code: "2102", Name: "UANG MUKA PENJUALAN", Type: "LIABILITY", NormalPosition: "KREDIT", Level: 2, AccountGroup: "CURRENT_LIABILITY", FiscalClassification: "DEDUCTIBLE", CashFlowCategory: "OPERATING", IsActive: true, Description: "Uang Muka / DP Penjualan Pelanggan"},
		{Code: "2103", Name: "UTANG LAIN LAIN", Type: "LIABILITY", NormalPosition: "KREDIT", Level: 2, AccountGroup: "CURRENT_LIABILITY", FiscalClassification: "DEDUCTIBLE", CashFlowCategory: "OPERATING", IsActive: true, Description: "Utang Lain-lain"},
		{Code: "2104", Name: "PPN KELUARAN", Type: "LIABILITY", NormalPosition: "KREDIT", Level: 2, AccountGroup: "CURRENT_LIABILITY", FiscalClassification: "DEDUCTIBLE", CashFlowCategory: "OPERATING", IsActive: true, Description: "Pajak Pertambahan Nilai Keluaran 11%"},
		{Code: "2201", Name: "UTANG BNI 6121", Type: "LIABILITY", NormalPosition: "KREDIT", Level: 2, AccountGroup: "LONG_TERM_LIABILITY", FiscalClassification: "DEDUCTIBLE", CashFlowCategory: "FINANCING", IsActive: true, Description: "Utang Bank BNI 6121"},

		// --- EQUITY / MODAL (31xx) ---
		{Code: "3101", Name: "MODAL PEMILIK", Type: "EQUITY", NormalPosition: "KREDIT", Level: 2, AccountGroup: "EQUITY", FiscalClassification: "DEDUCTIBLE", CashFlowCategory: "FINANCING", IsActive: true, Description: "Modal Pemilik Usaha"},
		{Code: "3102", Name: "PRIVE", Type: "EQUITY", NormalPosition: "DEBET", Level: 2, AccountGroup: "EQUITY", FiscalClassification: "NON_DEDUCTIBLE", CashFlowCategory: "FINANCING", IsActive: true, Description: "Pengambilan Pribadi Pemilik (Prive)"},
		{Code: "3103", Name: "LABA DITAHAN", Type: "EQUITY", NormalPosition: "KREDIT", Level: 2, AccountGroup: "EQUITY", FiscalClassification: "DEDUCTIBLE", CashFlowCategory: "FINANCING", IsActive: true, Description: "Laba Ditahan Periode Sebelumnya"},
		{Code: "3104", Name: "LABA TAHUN BERJALAN", Type: "EQUITY", NormalPosition: "KREDIT", Level: 2, AccountGroup: "EQUITY", FiscalClassification: "DEDUCTIBLE", CashFlowCategory: "FINANCING", IsActive: true, Description: "Laba / Rugi Tahun Berjalan"},

		// --- REVENUE / PENDAPATAN (41xx) ---
		{Code: "4101", Name: "PENJUALAN", Type: "REVENUE", NormalPosition: "KREDIT", Level: 2, AccountGroup: "REVENUE", FiscalClassification: "DEDUCTIBLE", CashFlowCategory: "OPERATING", IsActive: true, Description: "Pendapatan Hasil Penjualan Barang"},
		{Code: "4102", Name: "PENDAPATAN INSENTIF", Type: "REVENUE", NormalPosition: "KREDIT", Level: 2, AccountGroup: "REVENUE", FiscalClassification: "DEDUCTIBLE", CashFlowCategory: "OPERATING", IsActive: true, Description: "Pendapatan Insentif / Rabat Supplier"},
		{Code: "4103", Name: "PENDAPATAN LAIN LAIN", Type: "REVENUE", NormalPosition: "KREDIT", Level: 2, AccountGroup: "REVENUE", FiscalClassification: "DEDUCTIBLE", CashFlowCategory: "OPERATING", IsActive: true, Description: "Pendapatan Lain-lain"},
		{Code: "4104", Name: "PENDAPATAN JASA GIRO", Type: "REVENUE", NormalPosition: "KREDIT", Level: 2, AccountGroup: "REVENUE", FiscalClassification: "FINAL_TAX", CashFlowCategory: "OPERATING", IsActive: true, Description: "Pendapatan Jasa Giro / Bunga Bank (PPh Final)"},
		{Code: "4105", Name: "RETUR PENJUALAN", Type: "REVENUE", NormalPosition: "DEBET", Level: 2, AccountGroup: "REVENUE", FiscalClassification: "DEDUCTIBLE", CashFlowCategory: "OPERATING", IsActive: true, Description: "Retur Penjualan Barang Pelanggan (Kontra Pendapatan)"},

		// --- COGS / PEMBELIAN (51xx) ---
		{Code: "5101", Name: "PEMBELIAN", Type: "EXPENSE", NormalPosition: "DEBET", Level: 2, AccountGroup: "COGS", FiscalClassification: "DEDUCTIBLE", CashFlowCategory: "OPERATING", IsActive: true, Description: "Pembelian Stok Barang Dagangan"},
		{Code: "5102", Name: "PEMBELIAN YANG TIDAK DIKREDITKAN", Type: "EXPENSE", NormalPosition: "DEBET", Level: 2, AccountGroup: "COGS", FiscalClassification: "DEDUCTIBLE", CashFlowCategory: "OPERATING", IsActive: true, Description: "Pembelian Non-PPN / Tidak Dikreditkan"},
		{Code: "5103", Name: "POTONGAN PEMBELIAN", Type: "EXPENSE", NormalPosition: "KREDIT", Level: 2, AccountGroup: "COGS", FiscalClassification: "DEDUCTIBLE", CashFlowCategory: "OPERATING", IsActive: true, Description: "Potongan / Diskon Pembelian"},
		{Code: "5104", Name: "HARGA POKOK PENJUALAN", Type: "EXPENSE", NormalPosition: "DEBET", Level: 2, AccountGroup: "COGS", FiscalClassification: "DEDUCTIBLE", CashFlowCategory: "OPERATING", IsActive: true, Description: "Harga Pokok Penjualan (HPP)"},

		// --- EXPENSE / BEBAN OPERASIONAL (61xx) ---
		{Code: "6101", Name: "BIAYA GAJI PEGAWAI", Type: "EXPENSE", NormalPosition: "DEBET", Level: 2, AccountGroup: "OPERATING_EXPENSE", FiscalClassification: "DEDUCTIBLE", CashFlowCategory: "OPERATING", IsActive: true, Description: "Beban Gaji & Upah Karyawan"},
		{Code: "6102", Name: "BIAYA LISTRIK", Type: "EXPENSE", NormalPosition: "DEBET", Level: 2, AccountGroup: "OPERATING_EXPENSE", FiscalClassification: "DEDUCTIBLE", CashFlowCategory: "OPERATING", IsActive: true, Description: "Beban Listrik PLN"},
		{Code: "6103", Name: "BIAYA ADMINISTRASI BANK", Type: "EXPENSE", NormalPosition: "DEBET", Level: 2, AccountGroup: "OPERATING_EXPENSE", FiscalClassification: "DEDUCTIBLE", CashFlowCategory: "OPERATING", IsActive: true, Description: "Beban Administrasi Bank"},
		{Code: "6104", Name: "BIAYA BAHAN BAKAR", Type: "EXPENSE", NormalPosition: "DEBET", Level: 2, AccountGroup: "OPERATING_EXPENSE", FiscalClassification: "DEDUCTIBLE", CashFlowCategory: "OPERATING", IsActive: true, Description: "Beban BBM Operasional"},
		{Code: "6105", Name: "BIAYA KONSUMSI", Type: "EXPENSE", NormalPosition: "DEBET", Level: 2, AccountGroup: "OPERATING_EXPENSE", FiscalClassification: "DEDUCTIBLE", CashFlowCategory: "OPERATING", IsActive: true, Description: "Beban Konsumsi & Makanan Karyawan"},
		{Code: "6106", Name: "BIAYA KEPERLUAN TOKO", Type: "EXPENSE", NormalPosition: "DEBET", Level: 2, AccountGroup: "OPERATING_EXPENSE", FiscalClassification: "DEDUCTIBLE", CashFlowCategory: "OPERATING", IsActive: true, Description: "Beban Perlengkapan & Operasional Toko"},
		{Code: "6107", Name: "BIAYA SAMSAT KENDARAAN", Type: "EXPENSE", NormalPosition: "DEBET", Level: 2, AccountGroup: "OPERATING_EXPENSE", FiscalClassification: "DEDUCTIBLE", CashFlowCategory: "OPERATING", IsActive: true, Description: "Beban Pajak & Samsat Kendaraan Operasional"},
		{Code: "6108", Name: "BIAYA EKSPEDISI", Type: "EXPENSE", NormalPosition: "DEBET", Level: 2, AccountGroup: "OPERATING_EXPENSE", FiscalClassification: "DEDUCTIBLE", CashFlowCategory: "OPERATING", IsActive: true, Description: "Beban Ongkos Kirim / Ekspedisi"},
		{Code: "6109", Name: "BIAYA INTERNET", Type: "EXPENSE", NormalPosition: "DEBET", Level: 2, AccountGroup: "OPERATING_EXPENSE", FiscalClassification: "DEDUCTIBLE", CashFlowCategory: "OPERATING", IsActive: true, Description: "Beban Internet & WiFi"},
		{Code: "6110", Name: "BIAYA IURAN SAMPAH", Type: "EXPENSE", NormalPosition: "DEBET", Level: 2, AccountGroup: "OPERATING_EXPENSE", FiscalClassification: "DEDUCTIBLE", CashFlowCategory: "OPERATING", IsActive: true, Description: "Beban Iuran Kebersihan & Sampah"},
		{Code: "6111", Name: "BIAYA OPERASIONAL KENDARAAN", Type: "EXPENSE", NormalPosition: "DEBET", Level: 2, AccountGroup: "OPERATING_EXPENSE", FiscalClassification: "DEDUCTIBLE", CashFlowCategory: "OPERATING", IsActive: true, Description: "Beban Servis & Operasional Kendaraan"},
		{Code: "6112", Name: "BIAYA TELKOM", Type: "EXPENSE", NormalPosition: "DEBET", Level: 2, AccountGroup: "OPERATING_EXPENSE", FiscalClassification: "DEDUCTIBLE", CashFlowCategory: "OPERATING", IsActive: true, Description: "Beban Telepon / Telkom"},
		{Code: "6113", Name: "BIAYA BUNGA", Type: "EXPENSE", NormalPosition: "DEBET", Level: 2, AccountGroup: "OPERATING_EXPENSE", FiscalClassification: "DEDUCTIBLE", CashFlowCategory: "OPERATING", IsActive: true, Description: "Beban Bunga Pinjaman / Bank"},
		{Code: "6114", Name: "BIAYA SUMBANGAN", Type: "EXPENSE", NormalPosition: "DEBET", Level: 2, AccountGroup: "OPERATING_EXPENSE", FiscalClassification: "NON_DEDUCTIBLE", CashFlowCategory: "OPERATING", IsActive: true, Description: "Beban Sumbangan & Sosial (Non-Deductible Fiskal)"},
		{Code: "6115", Name: "PPH PASAL 21", Type: "EXPENSE", NormalPosition: "DEBET", Level: 2, AccountGroup: "TAX_EXPENSE", FiscalClassification: "NON_DEDUCTIBLE", CashFlowCategory: "OPERATING", IsActive: true, Description: "Pajak Penghasilan Pasal 21"},
		{Code: "6116", Name: "PPH PASAL 22", Type: "EXPENSE", NormalPosition: "DEBET", Level: 2, AccountGroup: "TAX_EXPENSE", FiscalClassification: "NON_DEDUCTIBLE", CashFlowCategory: "OPERATING", IsActive: true, Description: "Pajak Penghasilan Pasal 22"},
		{Code: "6117", Name: "PPH PASAL 23", Type: "EXPENSE", NormalPosition: "DEBET", Level: 2, AccountGroup: "TAX_EXPENSE", FiscalClassification: "NON_DEDUCTIBLE", CashFlowCategory: "OPERATING", IsActive: true, Description: "Pajak Penghasilan Pasal 23"},
		{Code: "6118", Name: "PPH PASAL 23 FINAL", Type: "EXPENSE", NormalPosition: "DEBET", Level: 2, AccountGroup: "TAX_EXPENSE", FiscalClassification: "NON_DEDUCTIBLE", CashFlowCategory: "OPERATING", IsActive: true, Description: "Pajak Penghasilan Pasal 23 Final"},
		{Code: "6119", Name: "PPH PASAL 25", Type: "EXPENSE", NormalPosition: "DEBET", Level: 2, AccountGroup: "TAX_EXPENSE", FiscalClassification: "NON_DEDUCTIBLE", CashFlowCategory: "OPERATING", IsActive: true, Description: "Pajak Penghasilan Pasal 25"},
		{Code: "6120", Name: "PPH PASAL 29", Type: "EXPENSE", NormalPosition: "DEBET", Level: 2, AccountGroup: "TAX_EXPENSE", FiscalClassification: "NON_DEDUCTIBLE", CashFlowCategory: "OPERATING", IsActive: true, Description: "Pajak Penghasilan Pasal 29"},
		{Code: "6121", Name: "BPJS KESEHATAN", Type: "EXPENSE", NormalPosition: "DEBET", Level: 2, AccountGroup: "OPERATING_EXPENSE", FiscalClassification: "DEDUCTIBLE", CashFlowCategory: "OPERATING", IsActive: true, Description: "Iuran BPJS Kesehatan"},
		{Code: "6122", Name: "BPJS KETENAGAKERJAAN", Type: "EXPENSE", NormalPosition: "DEBET", Level: 2, AccountGroup: "OPERATING_EXPENSE", FiscalClassification: "DEDUCTIBLE", CashFlowCategory: "OPERATING", IsActive: true, Description: "Iuran BPJS Ketenagakerjaan"},
		{Code: "6123", Name: "BIAYA PULSA", Type: "EXPENSE", NormalPosition: "DEBET", Level: 2, AccountGroup: "OPERATING_EXPENSE", FiscalClassification: "DEDUCTIBLE", CashFlowCategory: "OPERATING", IsActive: true, Description: "Beban Pulsa & Paket Data"},
		{Code: "6124", Name: "BIAYA PDAM", Type: "EXPENSE", NormalPosition: "DEBET", Level: 2, AccountGroup: "OPERATING_EXPENSE", FiscalClassification: "DEDUCTIBLE", CashFlowCategory: "OPERATING", IsActive: true, Description: "Beban Air PDAM"},
		{Code: "6125", Name: "BIAYA BAJU SERAGAM KARYAWAN", Type: "EXPENSE", NormalPosition: "DEBET", Level: 2, AccountGroup: "OPERATING_EXPENSE", FiscalClassification: "DEDUCTIBLE", CashFlowCategory: "OPERATING", IsActive: true, Description: "Beban Seragam Karyawan"},
		{Code: "6126", Name: "BIAYA APLIKASI", Type: "EXPENSE", NormalPosition: "DEBET", Level: 2, AccountGroup: "OPERATING_EXPENSE", FiscalClassification: "DEDUCTIBLE", CashFlowCategory: "OPERATING", IsActive: true, Description: "Beban Langganan Aplikasi & Software"},
		{Code: "6127", Name: "BIAYA IKLAN", Type: "EXPENSE", NormalPosition: "DEBET", Level: 2, AccountGroup: "OPERATING_EXPENSE", FiscalClassification: "DEDUCTIBLE", CashFlowCategory: "OPERATING", IsActive: true, Description: "Beban Promosi & Iklan"},
		{Code: "6128", Name: "BIAYA CANANG", Type: "EXPENSE", NormalPosition: "DEBET", Level: 2, AccountGroup: "OPERATING_EXPENSE", FiscalClassification: "NON_DEDUCTIBLE", CashFlowCategory: "OPERATING", IsActive: true, Description: "Beban Canang / Sembahyang Toko"},
		{Code: "6129", Name: "BIAYA TUNJANGAN HARI RAYA", Type: "EXPENSE", NormalPosition: "DEBET", Level: 2, AccountGroup: "OPERATING_EXPENSE", FiscalClassification: "DEDUCTIBLE", CashFlowCategory: "OPERATING", IsActive: true, Description: "Beban Tunjangan Hari Raya (THR)"},
		{Code: "6130", Name: "GAJI PEGAWAI", Type: "EXPENSE", NormalPosition: "DEBET", Level: 2, AccountGroup: "OPERATING_EXPENSE", FiscalClassification: "DEDUCTIBLE", CashFlowCategory: "OPERATING", IsActive: true, Description: "Gaji Pegawai"},
		{Code: "6131", Name: "IURAN SAMPAH", Type: "EXPENSE", NormalPosition: "DEBET", Level: 2, AccountGroup: "OPERATING_EXPENSE", FiscalClassification: "DEDUCTIBLE", CashFlowCategory: "OPERATING", IsActive: true, Description: "Iuran Sampah"},
		{Code: "6132", Name: "BIAYA LAIN LAIN", Type: "EXPENSE", NormalPosition: "DEBET", Level: 2, AccountGroup: "OPERATING_EXPENSE", FiscalClassification: "DEDUCTIBLE", CashFlowCategory: "OPERATING", IsActive: true, Description: "Beban Operasional Lain-lain"},
	}
}

// EnsureCOAEnrichmentAndDefaults memastikan akun Header hierarkis, klasifikasi fiskal/arus kas,
// relasi parent_id, pengaturan default sistem, dan periode tahun buku berjalan tersedia secara non-destruktif.
func (s *AccountingService) EnsureCOAEnrichmentAndDefaults(tx *gorm.DB) {
	if tx == nil {
		tx = s.DB
	}

	// 1. Seed akun Header/Grup (Level 1) tanpa bentrok kode
	headerByCode := make(map[string]uint)
	for _, hdr := range StandardCOAHeaderAccounts() {
		var existing domain.Account
		if err := tx.Unscoped().Where("code = ? OR (is_header = true AND LOWER(name) = ?)", hdr.Code, strings.ToLower(hdr.Name)).First(&existing).Error; err == nil && existing.ID > 0 {
			if existing.DeletedAt.Valid {
				_ = tx.Unscoped().Model(&domain.Account{}).Where("id = ?", existing.ID).Update("deleted_at", nil).Error
			}
			headerByCode[hdr.Code] = existing.ID
		} else {
			newHdr := hdr
			newHdr.IsManual = false
			if err := tx.Create(&newHdr).Error; err == nil && newHdr.ID > 0 {
				headerByCode[hdr.Code] = newHdr.ID
			}
		}
	}

	// Tautkan sub-header ke main header (1100/1200/1300 -> 1000, 2100/2200 -> 2000)
	subHeaderParent := map[string]string{
		"1100": "1000", "1200": "1000", "1300": "1000",
		"2100": "2000", "2200": "2000",
	}
	for childCode, parentCode := range subHeaderParent {
		if cid, ok1 := headerByCode[childCode]; ok1 {
			if pid, ok2 := headerByCode[parentCode]; ok2 {
				_ = tx.Model(&domain.Account{}).Where("id = ? AND parent_id IS NULL", cid).Update("parent_id", pid).Error
			}
		}
	}

	// 2. Enrich akun detail standar yang sudah ada (parent_id, account_group, fiscal_classification, cash_flow_category)
	//    Hanya mengisi field yang masih kosong/default tanpa menimpa editan akuntan.
	parentCodeForGroup := map[string]string{
		"CURRENT_ASSET":       "1100",
		"FIXED_ASSET":         "1200",
		"INVESTMENT":          "1300",
		"CURRENT_LIABILITY":   "2100",
		"LONG_TERM_LIABILITY": "2200",
		"EQUITY":              "3000",
		"REVENUE":             "4000",
		"COGS":                "5000",
		"OPERATING_EXPENSE":   "6000",
		"TAX_EXPENSE":         "6000",
	}

	for _, std := range StandardCOAAccounts() {
		var acc domain.Account
		if err := tx.Where("LOWER(name) = ?", strings.ToLower(std.Name)).First(&acc).Error; err != nil || acc.ID == 0 {
			continue
		}
		updates := map[string]interface{}{}
		if acc.ParentID == nil {
			if pCode, ok := parentCodeForGroup[std.AccountGroup]; ok {
				if pid, ok2 := headerByCode[pCode]; ok2 {
					updates["parent_id"] = pid
				}
			}
		}
		if strings.TrimSpace(acc.AccountGroup) == "" {
			updates["account_group"] = std.AccountGroup
		}
		if strings.TrimSpace(acc.FiscalClassification) == "" || (!acc.IsManual && acc.FiscalClassification == "DEDUCTIBLE" && std.FiscalClassification != "DEDUCTIBLE") {
			updates["fiscal_classification"] = std.FiscalClassification
		}
		if strings.TrimSpace(acc.CashFlowCategory) == "" || (acc.CashFlowCategory == "OPERATING" && std.CashFlowCategory != "OPERATING" && acc.UpdatedAt.Equal(acc.CreatedAt)) {
			updates["cash_flow_category"] = std.CashFlowCategory
		}
		if acc.Level == 0 {
			updates["level"] = 2
		}
		if len(updates) > 0 {
			_ = tx.Model(&domain.Account{}).Where("id = ?", acc.ID).Updates(updates).Error
		}
	}

	// 3. Pastikan pengaturan default sistem & periode tahun buku berjalan tersedia
	_ = s.EnsureDefaultSettings(tx)
	_, _ = s.EnsureFiscalYearPeriods(tx, time.Now().Year(), resolveActor())
}

// findOrCreateStandardAccount memastikan sebuah akun standar aktif tersedia di COA tanpa
// pernah gagal akibat bentrok kode akun legacy maupun menimpa akun manual yang dibuat akuntan.
func (s *AccountingService) findOrCreateStandardAccount(tx *gorm.DB, preferredCode, name, accType, normalPos, desc string) (domain.Account, bool, error) {
	if tx == nil {
		tx = s.DB
	}
	cleanName := strings.TrimSpace(name)
	cleanCode := strings.TrimSpace(preferredCode)

	// 1. Cari dulu berdasarkan nama (termasuk yang soft-deleted)
	var byName domain.Account
	if err := tx.Unscoped().Where("LOWER(name) = ?", strings.ToLower(cleanName)).First(&byName).Error; err == nil && byName.ID > 0 {
		if byName.DeletedAt.Valid {
			updates := map[string]interface{}{
				"deleted_at": nil,
			}
			if accType != "" && byName.Type == "" {
				updates["type"] = accType
			}
			if normalPos != "" && byName.NormalPosition == "" {
				updates["normal_position"] = normalPos
			}
			if desc != "" && byName.Description == "" {
				updates["description"] = desc
			}
			if err := tx.Unscoped().Model(&domain.Account{}).Where("id = ?", byName.ID).Updates(updates).Error; err != nil {
				return byName, false, err
			}
			byName.DeletedAt = gorm.DeletedAt{}
			return byName, true, nil
		}
		return byName, false, nil
	}

	// 2. Belum ada akun bernama cleanName -> tentukan kode yang bebas bentrok
	chosenCode := cleanCode
	var codeCount int64
	tx.Unscoped().Model(&domain.Account{}).Where("code = ?", chosenCode).Count(&codeCount)
	if codeCount > 0 {
		chosenCode = s.allocateNextFreeAccountCode(tx, cleanCode)
	}

	// Cari metadata tambahan dari daftar 69 COA standar jika cocok
	accGroup := ""
	fiscalClass := "DEDUCTIBLE"
	cfCat := "OPERATING"
	for _, std := range StandardCOAAccounts() {
		if strings.EqualFold(std.Name, cleanName) {
			accGroup = std.AccountGroup
			fiscalClass = std.FiscalClassification
			cfCat = std.CashFlowCategory
			break
		}
	}

	newAcc := domain.Account{
		Code:                 chosenCode,
		Name:                 cleanName,
		Type:                 accType,
		NormalPosition:       normalPos,
		Description:          desc,
		IsManual:             false,
		IsHeader:             false,
		Level:                2,
		AccountGroup:         accGroup,
		FiscalClassification: fiscalClass,
		CashFlowCategory:     cfCat,
		IsActive:             true,
	}
	if err := tx.Create(&newAcc).Error; err != nil {
		// Race fallback: jika baru saja dibuat proses lain, ambil kembali
		var retry domain.Account
		if err2 := tx.Where("LOWER(name) = ?", strings.ToLower(cleanName)).First(&retry).Error; err2 == nil && retry.ID > 0 {
			return retry, false, nil
		}
		return domain.Account{}, false, err
	}
	return newAcc, true, nil
}

// allocateNextFreeAccountCode mencari kode angka 4-digit kosong berikutnya mulai dari baseCode
// agar pembuatan akun standar baru tidak pernah melanggar unique index idx_accounts_code.
func (s *AccountingService) allocateNextFreeAccountCode(tx *gorm.DB, baseCode string) string {
	if num, err := strconv.Atoi(strings.TrimSpace(baseCode)); err == nil && num > 0 {
		for offset := 1; offset <= 500; offset++ {
			candidate := strconv.Itoa(num + offset)
			var cnt int64
			tx.Unscoped().Model(&domain.Account{}).Where("code = ?", candidate).Count(&cnt)
			if cnt == 0 {
				return candidate
			}
		}
	}
	return fmt.Sprintf("%s-%d", strings.TrimSpace(baseCode), time.Now().UnixNano()%100000)
}

// resolveCashOrBankAccount memetakan string metode pembayaran (mis. "EDC - MANDIRI",
// "Transfer - MANDIRI", "EDC - BRI", "Transfer - BRI", "EDC - BNI", "Transfer - BNI", "BCA", "Tunai")
// ke akun COA Kas/Bank resmi yang tepat sesuai daftar COA fix:
//   - Tunai               -> 1101 KAS
//   - EDC - BRI           -> 1107 BRI 4560
//   - Transfer - BRI      -> 1108 BRI 5563
//   - BRI 6500            -> 1109 BRI 6500
//   - Transfer - BNI      -> 1110 BNI 9442
//   - EDC - BNI           -> 1111 BNI 3815
//   - BCA (EDC/Transfer)  -> 1112 BCA
//   - MANDIRI (EDC/Trf)   -> 1113 BANK MANDIRI
func (s *AccountingService) resolveCashOrBankAccount(tx *gorm.DB, paymentMethod string) (domain.Account, string) {
	if tx == nil {
		tx = s.DB
	}

	methodUpper := strings.ToUpper(strings.TrimSpace(paymentMethod))
	isEDC := strings.Contains(methodUpper, "EDC")

	preferredCode := "1101"
	canonicalName := "KAS"
	fuzzyKeyword := ""
	desc := "Kas Tunai Toko"

	switch {
	case strings.Contains(methodUpper, "MANDIRI"):
		preferredCode = "1113"
		canonicalName = "BANK MANDIRI"
		fuzzyKeyword = "mandiri"
		desc = "Rekening Bank Mandiri (Transfer & EDC Mandiri)"
	case strings.Contains(methodUpper, "BCA"):
		preferredCode = "1112"
		canonicalName = "BCA"
		fuzzyKeyword = "bca"
		desc = "Rekening Bank BCA"
	case strings.Contains(methodUpper, "BRI 6500"):
		preferredCode = "1109"
		canonicalName = "BRI 6500"
		fuzzyKeyword = "bri 6500"
		desc = "Rekening Bank BRI 6500"
	case strings.Contains(methodUpper, "BRI 4560") || (strings.Contains(methodUpper, "BRI") && isEDC):
		preferredCode = "1107"
		canonicalName = "BRI 4560"
		fuzzyKeyword = "bri 4560"
		desc = "Rekening Bank BRI 4560 (EDC BRI)"
	case strings.Contains(methodUpper, "BRI 5563") || strings.Contains(methodUpper, "BRI"):
		preferredCode = "1108"
		canonicalName = "BRI 5563"
		fuzzyKeyword = "bri 5563"
		desc = "Rekening Bank BRI 5563 (Transfer BRI)"
	case strings.Contains(methodUpper, "BNI 3815") || (strings.Contains(methodUpper, "BNI") && isEDC):
		preferredCode = "1111"
		canonicalName = "BNI 3815"
		fuzzyKeyword = "bni 3815"
		desc = "Rekening Bank BNI 3815 (EDC BNI)"
	case strings.Contains(methodUpper, "BNI 9442") || strings.Contains(methodUpper, "BNI"):
		preferredCode = "1110"
		canonicalName = "BNI 9442"
		fuzzyKeyword = "bni 9442"
		desc = "Rekening Bank BNI 9442 (Transfer BNI)"
	}

	// 1. Cari exact active match berdasarkan nama kanonis (bukan header)
	var acc domain.Account
	if err := tx.Where("is_header = false AND LOWER(name) = ?", strings.ToLower(canonicalName)).First(&acc).Error; err == nil && acc.ID > 0 {
		return acc, acc.Name
	}

	// 2. Untuk akun bank, dukung juga penamaan variasi di COA (misal: "MANDIRI" pada DB lama)
	if fuzzyKeyword != "" {
		if err := tx.Where("is_header = false AND UPPER(type) = 'ASSET' AND LOWER(name) LIKE ?", "%"+fuzzyKeyword+"%").Order("code asc").First(&acc).Error; err == nil && acc.ID > 0 {
			return acc, acc.Name
		}
	}

	// 3. Pulihkan jika soft-deleted, atau buat otomatis di COA dengan kode bebas bentrok
	acc, _, _ = s.findOrCreateStandardAccount(tx, preferredCode, canonicalName, "ASSET", "DEBET", desc)
	if acc.ID > 0 {
		return acc, acc.Name
	}

	// Fallback terakhir ke KAS
	kasAcc, _, _ := s.findOrCreateStandardAccount(tx, "1101", "KAS", "ASSET", "DEBET", "Kas Tunai Toko")
	return kasAcc, kasAcc.Name
}

func parsePaymentMethodAmount(raw string) float64 {
	clean := strings.TrimSpace(raw)
	if clean == "" {
		return 0
	}
	clean = strings.ReplaceAll(clean, "Rp", "")
	clean = strings.ReplaceAll(clean, "rp", "")
	clean = strings.ReplaceAll(clean, " ", "")
	if v, err := strconv.ParseFloat(clean, 64); err == nil && !math.IsNaN(v) && !math.IsInf(v, 0) && v > 0 {
		return roundMoney(v)
	}
	return 0
}

type debetAllocation struct {
	account     domain.Account
	methodLabel string
	amount      float64
	isCash      bool
}

// buildSalesDebetItems membentuk baris-baris Debet jurnal penjualan berdasarkan rincian
// tabel payment_methods (mendukung pembayaran tunggal maupun split payment) dengan total Debet PASTI == paid.
func (s *AccountingService) buildSalesDebetItems(tx *gorm.DB, pms []domain.PaymentMethod, fallbackMethod string, paid float64) []domain.JournalItem {
	paid = roundMoney(paid)
	if paid <= 0 {
		return nil
	}

	var allocs []debetAllocation
	var sumAlloc float64

	for _, pm := range pms {
		label := strings.TrimSpace(pm.Type)
		labelUpper := strings.ToUpper(label)
		if strings.Contains(labelUpper, "BON") || strings.Contains(labelUpper, "UTANG") {
			continue
		}
		amt := parsePaymentMethodAmount(pm.Amount)
		if amt <= 0 {
			continue
		}
		acc, _ := s.resolveCashOrBankAccount(tx, label)
		if acc.ID == 0 {
			continue
		}
		allocs = append(allocs, debetAllocation{
			account:     acc,
			methodLabel: label,
			amount:      amt,
			isCash:      strings.EqualFold(acc.Name, "KAS") || acc.Code == "1101",
		})
		sumAlloc = roundMoney(sumAlloc + amt)
	}

	if len(allocs) > 0 {
		if sumAlloc > paid+0.01 {
			excess := roundMoney(sumAlloc - paid)
			for i := len(allocs) - 1; i >= 0 && excess > 0.01; i-- {
				if !allocs[i].isCash {
					continue
				}
				deduct := math.Min(allocs[i].amount, excess)
				allocs[i].amount = roundMoney(allocs[i].amount - deduct)
				excess = roundMoney(excess - deduct)
			}
			for i := len(allocs) - 1; i >= 0 && excess > 0.01; i-- {
				if allocs[i].amount <= 0 {
					continue
				}
				deduct := math.Min(allocs[i].amount, excess)
				allocs[i].amount = roundMoney(allocs[i].amount - deduct)
				excess = roundMoney(excess - deduct)
			}
		} else if sumAlloc < paid-0.01 {
			rem := roundMoney(paid - sumAlloc)
			acc, _ := s.resolveCashOrBankAccount(tx, fallbackMethod)
			if acc.ID > 0 {
				allocs = append(allocs, debetAllocation{
					account:     acc,
					methodLabel: strings.TrimSpace(fallbackMethod),
					amount:      rem,
					isCash:      strings.EqualFold(acc.Name, "KAS") || acc.Code == "1101",
				})
			}
		}

		items := make([]domain.JournalItem, 0, len(allocs))
		for _, a := range allocs {
			if a.amount <= 0.001 {
				continue
			}
			desc := fmt.Sprintf("Penerimaan %s", a.account.Name)
			if a.methodLabel != "" && !strings.EqualFold(a.methodLabel, a.account.Name) {
				desc = fmt.Sprintf("Penerimaan %s (%s)", a.account.Name, a.methodLabel)
			}
			items = append(items, domain.JournalItem{
				AccountID:   a.account.ID,
				Description: desc,
				Debet:       math.Round(a.amount),
				Kredit:      0,
			})
		}

		if len(items) > 0 {
			var roundedSum float64
			for _, it := range items {
				roundedSum = roundMoney(roundedSum + it.Debet)
			}
			diff := roundMoney(math.Round(paid) - roundedSum)
			if diff != 0 {
				items[len(items)-1].Debet = roundMoney(items[len(items)-1].Debet + diff)
			}
			return items
		}
	}

	acc, _ := s.resolveCashOrBankAccount(tx, fallbackMethod)
	if acc.ID == 0 {
		return nil
	}
	cleanMethod := strings.TrimSpace(fallbackMethod)
	desc := fmt.Sprintf("Penerimaan %s", acc.Name)
	if cleanMethod != "" && !strings.EqualFold(cleanMethod, acc.Name) {
		desc = fmt.Sprintf("Penerimaan %s (%s)", acc.Name, cleanMethod)
	}
	return []domain.JournalItem{
		{
			AccountID:   acc.ID,
			Description: desc,
			Debet:       paid,
			Kredit:      0,
		},
	}
}

// AutoPostPelunasanJournal membukukan pelunasan transaksi DP atau Bon ke Buku Harian
// menggunakan metode pembayaran pelunasan yang sebenarnya tanpa pernah menggandakan pendapatan.
func (s *AccountingService) AutoPostPelunasanJournal(
	tx *gorm.DB,
	invoice string,
	pelunasanMethods []domain.PaymentMethod,
	fallbackMethod string,
	pelunasanAmount float64,
	totalNetto float64,
	date time.Time,
	location ...string,
) {
	if tx == nil {
		tx = s.DB
	}
	if tx == nil || strings.TrimSpace(invoice) == "" || pelunasanAmount <= 0 {
		return
	}

	loc := "Toko Utama"
	if len(location) > 0 && strings.TrimSpace(location[0]) != "" {
		loc = strings.TrimSpace(location[0])
	}

	entryNumber := fmt.Sprintf("JV-SALES-%s", invoice)
	var existingSalesEntry domain.JournalEntry
	errExisting := tx.Preload("Items").Where("entry_number = ?", entryNumber).First(&existingSalesEntry).Error
	if errExisting != nil || existingSalesEntry.ID == 0 {
		s.AutoPostSalesJournal(tx, invoice, fallbackMethod, totalNetto, totalNetto, false, date, loc)
		return
	}

	var existingBooked float64
	_ = tx.Table("journal_items").
		Select("COALESCE(SUM(journal_items.debet), 0)").
		Joins("JOIN journal_entries ON journal_entries.id = journal_items.journal_entry_id").
		Where("journal_items.deleted_at IS NULL AND journal_entries.deleted_at IS NULL").
		Where("journal_entries.reference = ? AND (journal_entries.entry_number LIKE 'JV-SALES-%' OR journal_entries.entry_number LIKE 'JV-PELUNASAN-%')", invoice).
		Scan(&existingBooked).Error

	if totalNetto > 0 && existingBooked < totalNetto-0.01 {
		toBook := pelunasanAmount
		remaining := totalNetto - existingBooked
		if toBook > remaining {
			toBook = remaining
		}
		if toBook <= 0.01 {
			return
		}

		debetItems := s.buildSalesDebetItems(tx, pelunasanMethods, fallbackMethod, toBook)
		if len(debetItems) == 0 {
			return
		}

		salesAcc, _, _ := s.findOrCreateStandardAccount(tx, "4101", "PENJUALAN", "REVENUE", "KREDIT", "Pendapatan Hasil Penjualan Barang")
		ppnAcc, _, _ := s.findOrCreateStandardAccount(tx, "2104", "PPN KELUARAN", "LIABILITY", "KREDIT", "Pajak Pertambahan Nilai Keluaran 11%")
		if salesAcc.ID == 0 {
			return
		}

		dppPenjualan := math.Round(toBook / 1.11)
		ppnKeluaran := roundMoney(toBook - dppPenjualan)

		items := make([]domain.JournalItem, 0, len(debetItems)+2)
		items = append(items, debetItems...)
		if ppnAcc.ID > 0 && ppnKeluaran > 0 {
			items = append(items,
				domain.JournalItem{
					AccountID:   salesAcc.ID,
					Description: "Pendapatan Penjualan (Pelunasan)",
					Branch:      loc,
					Debet:       0,
					Kredit:      dppPenjualan,
				},
				domain.JournalItem{
					AccountID:   ppnAcc.ID,
					Description: "PPN Keluaran (11%)",
					Branch:      loc,
					Debet:       0,
					Kredit:      ppnKeluaran,
				},
			)
		} else {
			items = append(items, domain.JournalItem{
				AccountID:   salesAcc.ID,
				Description: "Pendapatan Penjualan (Pelunasan)",
				Branch:      loc,
				Debet:       0,
				Kredit:      toBook,
			})
		}

		pelShift := lookupPelunasanShift(tx, invoice)
		now := time.Now()
		uuidPart := strings.ToUpper(strings.ReplaceAll(uuid.New().String(), "-", "")[:6])
		pelEntry := domain.JournalEntry{
			EntryNumber: fmt.Sprintf("JV-PELUNASAN-%s-%s", invoice, uuidPart),
			Date:        date,
			Description: fmt.Sprintf("PELUNASAN NOTA %s (%s)", invoice, fallbackMethod),
			Reference:   invoice,
			Location:    loc,
			Shift:       pelShift,
			Status:      "POSTED",
			EntryType:   "AUTO_PELUNASAN",
			IsManual:    false,
			CreatedBy:   "SYSTEM",
			PostedBy:    "SYSTEM",
			PostedAt:    &now,
			Items:       items,
		}
		_ = tx.Create(&pelEntry).Error
		return
	}

	var allPms []domain.PaymentMethod
	_ = tx.Where("sales_id IN (SELECT id FROM sales WHERE invoice = ? AND deleted_at IS NULL)", invoice).
		Order("id asc").Find(&allPms).Error
	sourcePms := allPms
	if len(sourcePms) == 0 {
		sourcePms = pelunasanMethods
	}

	newDebets := s.buildSalesDebetItems(tx, sourcePms, fallbackMethod, existingBooked)
	if len(newDebets) == 0 {
		return
	}

	_ = tx.Where("journal_entry_id = ? AND debet > 0 AND kredit = 0", existingSalesEntry.ID).Delete(&domain.JournalItem{}).Error
	for i := range newDebets {
		newDebets[i].JournalEntryID = existingSalesEntry.ID
		newDebets[i].Branch = loc
		_ = tx.Create(&newDebets[i]).Error
	}
	_ = tx.Model(&existingSalesEntry).Updates(map[string]interface{}{
		"description": fmt.Sprintf("PENJUALAN NOTA %s (%s)", invoice, fallbackMethod),
		"location":    loc,
	}).Error
}
