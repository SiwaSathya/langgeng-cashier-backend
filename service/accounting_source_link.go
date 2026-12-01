package service

import (
	"backend-cashier/domain"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"
)

var (
	reExpenseEntryID = regexp.MustCompile(`(?i)^JV-EXP-ID([0-9]+)-`)
	reReturEntryID   = regexp.MustCompile(`(?i)^JV-RETUR-([0-9]+)$`)
)

func classifyJournalSource(entry domain.JournalEntry) (sourceType, sourceID, sourceRef string) {
	et := strings.ToUpper(strings.TrimSpace(entry.EntryType))
	en := strings.TrimSpace(entry.EntryNumber)
	enUpper := strings.ToUpper(en)
	ref := strings.TrimSpace(entry.Reference)

	switch {
	case et == "AUTO_SALES" || strings.HasPrefix(enUpper, "JV-SALES-"):
		sourceType = "sales"
		sourceRef = ref
		if sourceRef == "" && len(en) > len("JV-SALES-") {
			sourceRef = strings.TrimSpace(en[len("JV-SALES-"):])
		}
	case et == "AUTO_PELUNASAN" || strings.HasPrefix(enUpper, "JV-PELUNASAN-"):
		sourceType = "pelunasan"
		sourceRef = ref
	case et == "AUTO_EXPENSE" || strings.HasPrefix(enUpper, "JV-EXP-"):
		sourceType = "expense"
		sourceRef = ref
		if m := reExpenseEntryID.FindStringSubmatch(en); len(m) == 2 {
			sourceID = m[1]
		}
	case et == "AUTO_PURCHASE" || strings.HasPrefix(enUpper, "JV-BUY-"):
		sourceType = "purchase"
		sourceRef = ref
		if sourceRef == "" && len(en) > len("JV-BUY-") {
			sourceRef = strings.TrimSpace(en[len("JV-BUY-"):])
		}
	case et == "AUTO_RETUR" || strings.HasPrefix(enUpper, "JV-RETUR-"):
		sourceType = "retur"
		sourceRef = ref
		if m := reReturEntryID.FindStringSubmatch(en); len(m) == 2 {
			sourceID = m[1]
		}
	case et == "OPNAME_ADJUST" || strings.HasPrefix(enUpper, "JV-OPNAME-"):
		sourceType = "opname"
		sourceRef = ref
		if sourceRef == "" && len(en) > len("JV-OPNAME-") {
			sourceRef = strings.TrimSpace(en[len("JV-OPNAME-"):])
		}
	case et == "CASH_RECEIPT" || et == "CASH_PAYMENT" || et == "CASH_TRANSFER" ||
		strings.HasPrefix(enUpper, "JV-CBR-") || strings.HasPrefix(enUpper, "JV-CBP-") || strings.HasPrefix(enUpper, "JV-CBT-"):
		sourceType = "cash_bank"
		sourceRef = ref
		if sourceRef == "" && strings.HasPrefix(enUpper, "JV-") {
			sourceRef = strings.TrimSpace(en[3:])
		}
	case et == "AR_PAYMENT" || strings.HasPrefix(enUpper, "JV-ARPAY-"):
		sourceType = "ar_payment"
		sourceRef = ref
	case et == "AP_PAYMENT" || strings.HasPrefix(enUpper, "JV-APPAY-"):
		sourceType = "ap_payment"
		sourceRef = ref
	case et == "DEPRECIATION" || et == "ASSET_DISPOSAL" ||
		strings.HasPrefix(enUpper, "JV-DEP-") || strings.HasPrefix(enUpper, "JV-DISP-"):
		sourceType = "fixed_asset"
		sourceRef = ref
	case et == "REVERSING" || strings.HasPrefix(enUpper, "REV-"):
		sourceType = "reversing"
		sourceRef = ref
		if entry.ReversedFromID != nil && *entry.ReversedFromID > 0 {
			sourceID = strconv.FormatUint(uint64(*entry.ReversedFromID), 10)
		}
	case et == "CLOSING" || strings.HasPrefix(enUpper, "JV-CLOSE-"):
		sourceType = "closing"
		if entry.ID > 0 {
			sourceID = strconv.FormatUint(uint64(entry.ID), 10)
		}
		sourceRef = ref
	}

	return sourceType, sourceID, sourceRef
}

func appendUniqueString(slice []string, seen map[string]struct{}, val string) []string {
	v := strings.TrimSpace(val)
	if v == "" {
		return slice
	}
	if _, ok := seen[v]; ok {
		return slice
	}
	seen[v] = struct{}{}
	return append(slice, v)
}

func appendUniqueUint(slice []uint, seen map[uint]struct{}, val uint) []uint {
	if val == 0 {
		return slice
	}
	if _, ok := seen[val]; ok {
		return slice
	}
	seen[val] = struct{}{}
	return append(slice, val)
}

// populateJournalSourceLinks mengisi metadata link sumber (source_type, source_id, source_ref)
// secara batch (zero N+1) agar tombol "Jump To" di Buku Harian dapat langsung loncat ke ID data sumber.
func populateJournalSourceLinks(db *gorm.DB, entries []domain.JournalEntry) {
	if len(entries) == 0 {
		return
	}

	populateJournalSourceLabels(entries)

	salesInvoices := []string{}
	salesSeen := map[string]struct{}{}

	legacyExpNotas := []string{}
	legacyExpSeen := map[string]struct{}{}

	purchaseNotas := []string{}
	purchaseSeen := map[string]struct{}{}

	returInvoices := []string{}
	returSeen := map[string]struct{}{}

	opnameNos := []string{}
	opnameSeen := map[string]struct{}{}

	cashBankJournalIDs := []uint{}
	cashBankSeen := map[uint]struct{}{}

	arInvoices := []string{}
	arSeen := map[string]struct{}{}

	apNotas := []string{}
	apSeen := map[string]struct{}{}

	assetJournalIDs := []uint{}
	assetJournalSeen := map[uint]struct{}{}
	assetCodes := []string{}
	assetCodeSeen := map[string]struct{}{}

	for i := range entries {
		st, sid, sref := classifyJournalSource(entries[i])
		entries[i].SourceType = st
		entries[i].SourceID = sid
		entries[i].SourceRef = sref

		switch st {
		case "sales", "pelunasan":
			salesInvoices = appendUniqueString(salesInvoices, salesSeen, sref)
		case "expense":
			if sid == "" && sref != "" {
				legacyExpNotas = appendUniqueString(legacyExpNotas, legacyExpSeen, sref)
			}
		case "purchase":
			purchaseNotas = appendUniqueString(purchaseNotas, purchaseSeen, sref)
		case "retur":
			if sid == "" && sref != "" {
				returInvoices = appendUniqueString(returInvoices, returSeen, sref)
			}
		case "opname":
			opnameNos = appendUniqueString(opnameNos, opnameSeen, sref)
		case "cash_bank":
			cashBankJournalIDs = appendUniqueUint(cashBankJournalIDs, cashBankSeen, entries[i].ID)
		case "ar_payment":
			arInvoices = appendUniqueString(arInvoices, arSeen, sref)
		case "ap_payment":
			apNotas = appendUniqueString(apNotas, apSeen, sref)
		case "fixed_asset":
			assetJournalIDs = appendUniqueUint(assetJournalIDs, assetJournalSeen, entries[i].ID)
			if sref != "" && !strings.HasPrefix(strings.ToUpper(sref), "DEP-") {
				assetCodes = appendUniqueString(assetCodes, assetCodeSeen, sref)
			}
		}
	}

	if db == nil {
		return
	}

	// 1. Batch lookup Sales ID by invoice
	salesIDMap := map[string]uint{}
	if len(salesInvoices) > 0 {
		var rows []struct {
			Invoice string `gorm:"column:invoice"`
			ID      uint   `gorm:"column:id"`
		}
		if err := db.Table("sales").
			Select("invoice, MIN(id) AS id").
			Where("deleted_at IS NULL AND invoice IN ?", salesInvoices).
			Group("invoice").
			Scan(&rows).Error; err == nil {
			for _, r := range rows {
				salesIDMap[strings.TrimSpace(r.Invoice)] = r.ID
			}
		}
	}

	// 2. Batch lookup legacy Expense IDs by nota + location + date (fallback nota)
	legacyExpByExact := map[string]uint{}
	legacyExpByNota := map[string]uint{}
	if len(legacyExpNotas) > 0 {
		var rows []struct {
			ID        uint      `gorm:"column:id"`
			CleanNota string    `gorm:"column:clean_nota"`
			Location  string    `gorm:"column:loc"`
			Tanggal   time.Time `gorm:"column:tanggal"`
		}
		if err := db.Table("expenses").
			Select("id, TRIM(COALESCE(NULLIF(nota, ''), 'EXP-' || id::text)) AS clean_nota, COALESCE(NULLIF(TRIM(location), ''), 'Toko Utama') AS loc, tanggal").
			Where("deleted_at IS NULL AND TRIM(COALESCE(NULLIF(nota, ''), 'EXP-' || id::text)) IN ?", legacyExpNotas).
			Order("id asc").
			Scan(&rows).Error; err == nil {
			for _, r := range rows {
				cn := strings.TrimSpace(r.CleanNota)
				key := fmt.Sprintf("%s|%s|%s", cn, strings.TrimSpace(r.Location), r.Tanggal.Format("2006-01-02"))
				if _, exists := legacyExpByExact[key]; !exists {
					legacyExpByExact[key] = r.ID
				}
				if _, exists := legacyExpByNota[cn]; !exists {
					legacyExpByNota[cn] = r.ID
				}
			}
		}
	}

	// 3. Batch lookup Purchase ID by nota
	purchaseIDMap := map[string]uint{}
	if len(purchaseNotas) > 0 {
		var rows []struct {
			Nota string `gorm:"column:nota"`
			ID   uint   `gorm:"column:id"`
		}
		if err := db.Table("purchases").
			Select("nota, MIN(id) AS id").
			Where("deleted_at IS NULL AND nota IN ?", purchaseNotas).
			Group("nota").
			Scan(&rows).Error; err == nil {
			for _, r := range rows {
				purchaseIDMap[strings.TrimSpace(r.Nota)] = r.ID
			}
		}
	}

	// 4. Batch lookup Retur ID by invoice (jika EntryNumber tidak memuat ID)
	returIDMap := map[string]uint{}
	if len(returInvoices) > 0 {
		var rows []struct {
			Invoice string `gorm:"column:invoice"`
			ID      uint   `gorm:"column:id"`
		}
		if err := db.Table("returs").
			Select("sales.invoice AS invoice, MIN(returs.id) AS id").
			Joins("JOIN sales ON sales.id = returs.sales_id").
			Where("returs.deleted_at IS NULL AND sales.deleted_at IS NULL AND sales.invoice IN ?", returInvoices).
			Group("sales.invoice").
			Scan(&rows).Error; err == nil {
			for _, r := range rows {
				returIDMap[strings.TrimSpace(r.Invoice)] = r.ID
			}
		}
	}

	// 5. Batch lookup Stock Opname ID by opname_no
	opnameIDMap := map[string]uint{}
	if len(opnameNos) > 0 {
		var rows []struct {
			OpnameNo string `gorm:"column:opname_no"`
			ID       uint   `gorm:"column:id"`
		}
		if err := db.Table("stock_opnames").
			Select("opname_no, id").
			Where("deleted_at IS NULL AND opname_no IN ?", opnameNos).
			Scan(&rows).Error; err == nil {
			for _, r := range rows {
				opnameIDMap[strings.TrimSpace(r.OpnameNo)] = r.ID
			}
		}
	}

	// 6. Batch lookup Cash & Bank transaction ID by journal_entry_id
	cashBankIDMap := map[uint]uint{}
	cashBankRefMap := map[uint]string{}
	if len(cashBankJournalIDs) > 0 {
		var rows []struct {
			JournalEntryID uint   `gorm:"column:journal_entry_id"`
			ID             uint   `gorm:"column:id"`
			TxNumber       string `gorm:"column:tx_number"`
		}
		if err := db.Table("cash_bank_transactions").
			Select("journal_entry_id, id, tx_number").
			Where("deleted_at IS NULL AND journal_entry_id IN ?", cashBankJournalIDs).
			Scan(&rows).Error; err == nil {
			for _, r := range rows {
				cashBankIDMap[r.JournalEntryID] = r.ID
				if strings.TrimSpace(r.TxNumber) != "" {
					cashBankRefMap[r.JournalEntryID] = strings.TrimSpace(r.TxNumber)
				}
			}
		}
	}

	// 7. Batch lookup Piutang Dagang (AR) ID by invoice
	arIDMap := map[string]uint{}
	if len(arInvoices) > 0 {
		var rows []struct {
			Invoice string `gorm:"column:invoice"`
			ID      uint   `gorm:"column:id"`
		}
		if err := db.Table("piutang_dagangs").
			Select("invoice, MIN(id) AS id").
			Where("deleted_at IS NULL AND invoice IN ?", arInvoices).
			Group("invoice").
			Scan(&rows).Error; err == nil {
			for _, r := range rows {
				arIDMap[strings.TrimSpace(r.Invoice)] = r.ID
			}
		}
	}

	// 8. Batch lookup Utang Dagang (AP) ID by purchase_nota
	apIDMap := map[string]uint{}
	if len(apNotas) > 0 {
		var rows []struct {
			PurchaseNota string `gorm:"column:purchase_nota"`
			ID           uint   `gorm:"column:id"`
		}
		if err := db.Table("utang_dagangs").
			Select("purchase_nota, MIN(id) AS id").
			Where("deleted_at IS NULL AND purchase_nota IN ?", apNotas).
			Group("purchase_nota").
			Scan(&rows).Error; err == nil {
			for _, r := range rows {
				apIDMap[strings.TrimSpace(r.PurchaseNota)] = r.ID
			}
		}
	}

	// 9. Batch lookup Fixed Asset ID by disposal_journal_id, depreciation log, or asset_code
	assetIDByJournal := map[uint]uint{}
	assetIDByCode := map[string]uint{}
	if len(assetJournalIDs) > 0 {
		var dispRows []struct {
			DisposalJournalID uint `gorm:"column:disposal_journal_id"`
			ID                uint `gorm:"column:id"`
		}
		if err := db.Table("fixed_assets").
			Select("disposal_journal_id, id").
			Where("deleted_at IS NULL AND disposal_journal_id IN ?", assetJournalIDs).
			Scan(&dispRows).Error; err == nil {
			for _, r := range dispRows {
				assetIDByJournal[r.DisposalJournalID] = r.ID
			}
		}

		var depRows []struct {
			JournalEntryID uint `gorm:"column:journal_entry_id"`
			FixedAssetID   uint `gorm:"column:fixed_asset_id"`
		}
		if err := db.Table("asset_depreciation_logs").
			Select("journal_entry_id, MIN(fixed_asset_id) AS fixed_asset_id").
			Where("deleted_at IS NULL AND journal_entry_id IN ?", assetJournalIDs).
			Group("journal_entry_id").
			Scan(&depRows).Error; err == nil {
			for _, r := range depRows {
				if _, ok := assetIDByJournal[r.JournalEntryID]; !ok {
					assetIDByJournal[r.JournalEntryID] = r.FixedAssetID
				}
			}
		}
	}
	if len(assetCodes) > 0 {
		var codeRows []struct {
			AssetCode string `gorm:"column:asset_code"`
			ID        uint   `gorm:"column:id"`
		}
		if err := db.Table("fixed_assets").
			Select("asset_code, id").
			Where("deleted_at IS NULL AND asset_code IN ?", assetCodes).
			Scan(&codeRows).Error; err == nil {
			for _, r := range codeRows {
				assetIDByCode[strings.TrimSpace(r.AssetCode)] = r.ID
			}
		}
	}

	// Apply resolved IDs back to entries
	for i := range entries {
		if entries[i].SourceID != "" {
			continue
		}
		ref := strings.TrimSpace(entries[i].SourceRef)
		switch entries[i].SourceType {
		case "sales", "pelunasan":
			if id, ok := salesIDMap[ref]; ok && id > 0 {
				entries[i].SourceID = strconv.FormatUint(uint64(id), 10)
			}
		case "expense":
			loc := strings.TrimSpace(entries[i].Location)
			if loc == "" {
				loc = "Toko Utama"
			}
			key := fmt.Sprintf("%s|%s|%s", ref, loc, entries[i].Date.Format("2006-01-02"))
			if id, ok := legacyExpByExact[key]; ok && id > 0 {
				entries[i].SourceID = strconv.FormatUint(uint64(id), 10)
			} else if id, ok := legacyExpByNota[ref]; ok && id > 0 {
				entries[i].SourceID = strconv.FormatUint(uint64(id), 10)
			}
		case "purchase":
			if id, ok := purchaseIDMap[ref]; ok && id > 0 {
				entries[i].SourceID = strconv.FormatUint(uint64(id), 10)
			}
		case "retur":
			if id, ok := returIDMap[ref]; ok && id > 0 {
				entries[i].SourceID = strconv.FormatUint(uint64(id), 10)
			}
		case "opname":
			if id, ok := opnameIDMap[ref]; ok && id > 0 {
				entries[i].SourceID = strconv.FormatUint(uint64(id), 10)
			}
		case "cash_bank":
			if id, ok := cashBankIDMap[entries[i].ID]; ok && id > 0 {
				entries[i].SourceID = strconv.FormatUint(uint64(id), 10)
			}
			if txNo, ok := cashBankRefMap[entries[i].ID]; ok && txNo != "" {
				entries[i].SourceRef = txNo
			}
		case "ar_payment":
			if id, ok := arIDMap[ref]; ok && id > 0 {
				entries[i].SourceID = strconv.FormatUint(uint64(id), 10)
			}
		case "ap_payment":
			if id, ok := apIDMap[ref]; ok && id > 0 {
				entries[i].SourceID = strconv.FormatUint(uint64(id), 10)
			}
		case "fixed_asset":
			if id, ok := assetIDByJournal[entries[i].ID]; ok && id > 0 {
				entries[i].SourceID = strconv.FormatUint(uint64(id), 10)
			} else if id, ok := assetIDByCode[ref]; ok && id > 0 {
				entries[i].SourceID = strconv.FormatUint(uint64(id), 10)
			}
		}
	}
}
