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

// findOrCreateStandardAccount memastikan sebuah akun standar aktif tersedia di COA tanpa
// pernah gagal akibat bentrok kode akun legacy (misal: DB lama memakai 1106 untuk BNI 9442
// sementara standar baru memakai 1106 untuk MANDIRI, atau 2102 untuk HUTANG BANK BNI 6121
// sementara standar baru memakai 2102 untuk PPN KELUARAN).
//
// Urutan resolusi:
//  1. Cari berdasarkan LOWER(name) secara Unscoped: jika ada & soft-deleted -> pulihkan;
//     jika aktif -> gunakan akun beserta kode eksistingnya.
//  2. Jika belum ada akun dengan nama tsb: gunakan preferredCode jika kosong/belum dipakai,
//     atau alokasikan kode 4-digit kosong berikutnya pada seri yang sama agar unik & aman.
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

	newAcc := domain.Account{
		Code:           chosenCode,
		Name:           cleanName,
		Type:           accType,
		NormalPosition: normalPos,
		Description:    desc,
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
// "Transfer - MANDIRI", "Transfer Mandiri", "EDC - BCA", "Transfer - BRI", "Tunai")
// ke akun COA Kas/Bank yang tepat. Jika akun belum ada di COA (atau ter-soft-delete),
// akun otomatis dibuat/dipulihkan sehingga jurnal tidak pernah diam-diam hilang.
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
		preferredCode = "1107"
		canonicalName = "MANDIRI"
		fuzzyKeyword = "mandiri"
		desc = "Rekening Bank Mandiri (Transfer & EDC Mandiri)"
	case strings.Contains(methodUpper, "BCA"):
		preferredCode = "1102"
		canonicalName = "BCA"
		fuzzyKeyword = "bca"
		desc = "Rekening Bank BCA"
	case strings.Contains(methodUpper, "BRI 4560") || (strings.Contains(methodUpper, "BRI") && isEDC):
		// Pembayaran EDC BRI masuk ke akun BRI 4560
		preferredCode = "1103"
		canonicalName = "BRI 4560"
		fuzzyKeyword = "bri 4560"
		desc = "Rekening Bank BRI 4560 (EDC BRI)"
	case strings.Contains(methodUpper, "BRI 5563") || strings.Contains(methodUpper, "BRI"):
		// Pembayaran Transfer BRI masuk ke akun BRI 5563
		preferredCode = "1104"
		canonicalName = "BRI 5563"
		fuzzyKeyword = "bri 5563"
		desc = "Rekening Bank BRI 5563 (Transfer BRI)"
	case strings.Contains(methodUpper, "BNI 3815") || (strings.Contains(methodUpper, "BNI") && isEDC):
		// Pembayaran EDC BNI masuk ke akun BNI 3815
		preferredCode = "1105"
		canonicalName = "BNI 3815"
		fuzzyKeyword = "bni 3815"
		desc = "Rekening Bank BNI 3815 (EDC BNI)"
	case strings.Contains(methodUpper, "BNI 9442") || strings.Contains(methodUpper, "BNI"):
		// Pembayaran Transfer BNI masuk ke akun BNI 9442
		preferredCode = "1106"
		canonicalName = "BNI 9442"
		fuzzyKeyword = "bni 9442"
		desc = "Rekening Bank BNI 9442 (Transfer BNI)"
	}

	// 1. Cari exact active match berdasarkan nama kanonis
	var acc domain.Account
	if err := tx.Where("LOWER(name) = ?", strings.ToLower(canonicalName)).First(&acc).Error; err == nil && acc.ID > 0 {
		return acc, acc.Name
	}

	// 2. Untuk akun bank, dukung juga penamaan custom di COA (misal: "BANK MANDIRI" / "REK MANDIRI")
	if fuzzyKeyword != "" {
		if err := tx.Where("UPPER(type) = 'ASSET' AND LOWER(name) LIKE ?", "%"+fuzzyKeyword+"%").Order("code asc").First(&acc).Error; err == nil && acc.ID > 0 {
			return acc, acc.Name
		}
	}

	// 3. Pulihkan jika soft-deleted, atau buat otomatis di COA dengan kode bebas bentrok
	acc, _, _ = s.findOrCreateStandardAccount(tx, preferredCode, canonicalName, "ASSET", "DEBET", desc)
	if acc.ID > 0 {
		return acc, acc.Name
	}

	// Fallback terakhir ke KAS jika terjadi error DB tak terduga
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
		return v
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
// tabel payment_methods (mendukung pembayaran tunggal maupun split payment seperti
// Tunai + EDC MANDIRI atau Transfer BCA + Transfer MANDIRI) dengan total Debet PASTI == paid.
func (s *AccountingService) buildSalesDebetItems(tx *gorm.DB, pms []domain.PaymentMethod, fallbackMethod string, paid float64) []domain.JournalItem {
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
		sumAlloc += amt
	}

	// Jika ada rincian payment_methods yang valid, selaraskan totalnya agar tepat == paid
	if len(allocs) > 0 {
		if sumAlloc > paid+0.01 {
			// Ada kembalian (umumnya berasal dari pembayaran Tunai) -> potong dari alokasi Tunai dulu
			excess := sumAlloc - paid
			for i := len(allocs) - 1; i >= 0 && excess > 0.01; i-- {
				if !allocs[i].isCash {
					continue
				}
				deduct := math.Min(allocs[i].amount, excess)
				allocs[i].amount -= deduct
				excess -= deduct
			}
			// Jika masih lebih (misal input nominal non-tunai melebihi total nota), potong dari akhir
			for i := len(allocs) - 1; i >= 0 && excess > 0.01; i-- {
				if allocs[i].amount <= 0 {
					continue
				}
				deduct := math.Min(allocs[i].amount, excess)
				allocs[i].amount -= deduct
				excess -= deduct
			}
		} else if sumAlloc < paid-0.01 {
			// Sisa yang belum tercover di payment_methods dialokasikan ke fallbackMethod
			rem := paid - sumAlloc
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

		// Pastikan tidak ada selisih pembulatan 1 rupiah antara total Debet dan paid
		if len(items) > 0 {
			var roundedSum float64
			for _, it := range items {
				roundedSum += it.Debet
			}
			diff := math.Round(paid) - roundedSum
			if diff != 0 {
				items[len(items)-1].Debet += diff
			}
			return items
		}
	}

	// Fallback single-method jika tidak ada baris payment_methods yang valid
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
// menggunakan metode pembayaran pelunasan yang sebenarnya (termasuk EDC MANDIRI / Transfer MANDIRI / split payment),
// tanpa pernah menyebabkan pencatatan pendapatan ganda.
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
		// Belum ada jurnal penjualan awal -> buat langsung dengan metode pelunasan aktual
		s.AutoPostSalesJournal(tx, invoice, fallbackMethod, totalNetto, totalNetto, false, date, loc)
		return
	}

	// Hitung total Debet yang sudah dibukukan untuk invoice ini (JV-SALES + JV-PELUNASAN sebelumnya)
	var existingBooked float64
	_ = tx.Table("journal_items").
		Select("COALESCE(SUM(journal_items.debet), 0)").
		Joins("JOIN journal_entries ON journal_entries.id = journal_items.journal_entry_id").
		Where("journal_items.deleted_at IS NULL AND journal_entries.deleted_at IS NULL").
		Where("journal_entries.reference = ? AND (journal_entries.entry_number LIKE 'JV-SALES-%' OR journal_entries.entry_number LIKE 'JV-PELUNASAN-%')", invoice).
		Scan(&existingBooked).Error

	// Kasus A: Transaksi DP -> jurnal awal hanya mencatat DP; catat jurnal pelunasan untuk sisa pembayaran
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
		ppnAcc, _, _ := s.findOrCreateStandardAccount(tx, "2102", "PPN KELUARAN", "LIABILITY", "KREDIT", "Pajak Pertambahan Nilai Keluaran 11%")
		if salesAcc.ID == 0 {
			return
		}

		dppPenjualan := math.Round(toBook / 1.11)
		ppnKeluaran := toBook - dppPenjualan

		items := make([]domain.JournalItem, 0, len(debetItems)+2)
		items = append(items, debetItems...)
		if ppnAcc.ID > 0 && ppnKeluaran > 0 {
			items = append(items,
				domain.JournalItem{
					AccountID:   salesAcc.ID,
					Description: "Pendapatan Penjualan (Pelunasan)",
					Debet:       0,
					Kredit:      dppPenjualan,
				},
				domain.JournalItem{
					AccountID:   ppnAcc.ID,
					Description: "PPN Keluaran (11%)",
					Debet:       0,
					Kredit:      ppnKeluaran,
				},
			)
		} else {
			items = append(items, domain.JournalItem{
				AccountID:   salesAcc.ID,
				Description: "Pendapatan Penjualan (Pelunasan)",
				Debet:       0,
				Kredit:      toBook,
			})
		}

		uuidPart := strings.ToUpper(strings.ReplaceAll(uuid.New().String(), "-", "")[:6])
		pelEntry := domain.JournalEntry{
			EntryNumber: fmt.Sprintf("JV-PELUNASAN-%s-%s", invoice, uuidPart),
			Date:        date,
			Description: fmt.Sprintf("PELUNASAN NOTA %s (%s)", invoice, fallbackMethod),
			Reference:   invoice,
			Location:    loc,
			IsManual:    false,
			Items:       items,
		}
		_ = tx.Create(&pelEntry).Error
		return
	}

	// Kasus B: Transaksi Bon penuh yang sebelumnya sudah tercatat penuh ke KAS sebagai placeholder ->
	// perbarui baris Debet pada JV-SALES agar berpindah ke akun rekening pembayaran aktual (mis. MANDIRI)
	// tanpa menggandakan pendapatan.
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
		_ = tx.Create(&newDebets[i]).Error
	}
	_ = tx.Model(&existingSalesEntry).Updates(map[string]interface{}{
		"description": fmt.Sprintf("PENJUALAN NOTA %s (%s)", invoice, fallbackMethod),
		"location":    loc,
	}).Error
}
