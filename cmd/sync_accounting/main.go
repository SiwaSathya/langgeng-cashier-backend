package main

import (
	"fmt"
	"log"
	"os"

	"backend-cashier/domain"
	"backend-cashier/service"

	"github.com/joho/godotenv"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func main() {
	fmt.Println("==================================================")
	fmt.Println("    LANGGENG ELEKTRONIK - RESYNC DATA AKUNTANSI   ")
	fmt.Println("==================================================")

	_ = godotenv.Load(".env", "../.env", "../../.env")

	dbHost := os.Getenv("DB_HOST")
	dbPort := os.Getenv("DB_PORT")
	dbUser := os.Getenv("DB_USER")
	dbPassword := os.Getenv("DB_PASSWORD")
	dbName := os.Getenv("DB_DATABASE")

	if dbHost == "" {
		dbHost = "127.0.0.1"
	}
	if dbPort == "" {
		dbPort = "5432"
	}

	dsn := fmt.Sprintf("host=%s user=%s password=%s dbname=%s port=%s TimeZone=Asia/Jakarta sslmode=disable",
		dbHost, dbUser, dbPassword, dbName, dbPort)

	database, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	if err != nil {
		log.Fatalf("[FATAL] Gagal menghubungkan ke database: %v\n", err)
	}

	fmt.Printf("[OK] Terhubung ke database '%s' di %s:%s\n", dbName, dbHost, dbPort)
	fmt.Println("[INFO] Memulai Sync-All Akuntansi (melindungi data manual & jurnal Penyusutan/Closing/Opname)...")

	accountingSvc := service.NewAccountingService(database)
	actor := domain.AccountingActor{
		UserID: "cli-superadmin",
		Name:   "CLI Superadmin",
		Role:   "superadmin",
	}

	summary, err := accountingSvc.SyncAllAccountingWithProgress(database, func(evt domain.SyncProgressEvent) {
		fmt.Printf("[%3d%%] Tahap %d/%d (%s): %s\n", evt.Percent, evt.Step, evt.TotalSteps, evt.Stage, evt.Message)
	}, actor)
	if err != nil {
		log.Fatalf("[FATAL] Sinkronisasi akuntansi gagal: %v\n", err)
	}

	fmt.Println("--------------------------------------------------")
	fmt.Println("             RINGKASAN SINKRONISASI               ")
	fmt.Println("--------------------------------------------------")
	fmt.Printf("• Jurnal POS Lama Dibersihkan         : %d jurnal (%d item)\n", summary.DeletedJournals, summary.DeletedItems)
	fmt.Printf("• Piutang Otomatis Lama Dibersihkan   : %d piutang\n", summary.DeletedPiutang)
	fmt.Printf("• Data Manual Dilindungi              : %d akun, %d jurnal, %d piutang, %d utang\n",
		summary.PreservedManualAccounts, summary.PreservedManualJournals, summary.PreservedManualPiutang, summary.PreservedManualUtang)
	fmt.Printf("• Jurnal Sistem Fase 2-3 Dilindungi   : %d jurnal (Penyusutan/Closing/Opname/Void)\n", summary.PreservedSystemJournals)
	fmt.Printf("• Akun COA Baru Dipastikan            : %d akun\n", summary.AccountsCreated)
	fmt.Printf("• Master Tarif Pajak Dipastikan       : %d tarif\n", summary.TaxRatesEnsured)
	fmt.Printf("• Periode Tahun Buku Dipastikan       : %d bulan\n", summary.PeriodsEnsured)
	fmt.Printf("• Jurnal Penjualan (Sales)            : %d transaksi\n", summary.SalesSynced)
	fmt.Printf("• Jurnal Retur Penjualan              : %d retur\n", summary.ReturSynced)
	fmt.Printf("• Jurnal Pembelian (Purchases)        : %d nota\n", summary.PurchasesSynced)
	fmt.Printf("• Jurnal Biaya Operasional (Expenses) : %d pengeluaran\n", summary.ExpensesSynced)
	fmt.Printf("• Jurnal Stock Opname (Completed)     : %d sesi\n", summary.OpnameSynced)
	fmt.Printf("• Piutang Dagang (Bon/DP + AR Aging)  : %d nota\n", summary.PiutangSynced)
	fmt.Printf("• Utang Dagang Baru (AP + AP Aging)   : %d faktur\n", summary.UtangSynced)
	fmt.Printf("• Total Entri Jurnal Baru Tercipta    : %d jurnal\n", summary.TotalNewJournals)
	fmt.Println("==================================================")
	fmt.Println("[SELESAI] Seluruh data akuntansi kini telah bersih & sinkron!")
	fmt.Println("==================================================")
}
