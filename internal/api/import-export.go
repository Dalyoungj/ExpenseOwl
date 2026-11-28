package api

import (
	"encoding/csv"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/tanq16/expenseowl/internal/storage"
)

// exports all expenses to CSV
func (h *Handler) ExportCSV(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, ErrorResponse{Error: "Method not allowed"})
		return
	}
	expenses, err := h.storage.GetAllExpenses()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, ErrorResponse{Error: "Failed to retrieve expenses"})
		log.Printf("API ERROR: Failed to retrieve expenses for CSV export: %v\n", err)
		return
	}
	w.Header().Set("Content-Type", "text/csv")
	w.Header().Set("Content-Disposition", "attachment; filename=expenses.csv")
	writer := csv.NewWriter(w)
	defer writer.Flush()

	// Write header
	headers := []string{"ID", "Name", "Category", "SubCategory", "Amount", "Date", "Tags", "OriginalAmount", "OriginalCurrency", "ExchangeRate"}
	if err := writer.Write(headers); err != nil {
		log.Printf("API ERROR: Failed to write CSV header: %v\n", err)
		return
	}

	// Write records
	for _, expense := range expenses {
		record := []string{
			expense.ID,
			expense.Name,
			expense.Category,
			expense.SubCategory,
			// expense.Currency,
			strconv.FormatFloat(expense.Amount, 'f', 2, 64),
			expense.Date.Format(time.RFC3339),
			strings.Join(expense.Tags, ","),
			"", "", "",
		}
		if expense.OriginalCurrency != "" {
			record[7] = strconv.FormatFloat(expense.OriginalAmount, 'f', 2, 64)
			record[8] = expense.OriginalCurrency
			record[9] = strconv.FormatFloat(expense.ExchangeRate, 'f', -1, 64)
		}
		if err := writer.Write(record); err != nil {
			log.Printf("API ERROR: Failed to write CSV record for expense ID %s: %v\n", expense.ID, err)
			continue
		}
	}
	log.Println("HTTP: Exported expenses to CSV")
}

// imports expenses from CSV
func (h *Handler) ImportCSV(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, ErrorResponse{Error: "Method not allowed"})
		return
	}
	if err := r.ParseMultipartForm(10 << 20); err != nil { // 10MB max file size
		writeJSON(w, http.StatusBadRequest, ErrorResponse{Error: "Could not parse multipart form"})
		return
	}
	file, _, err := r.FormFile("file")
	if err != nil {
		writeJSON(w, http.StatusBadRequest, ErrorResponse{Error: "Error retrieving the file"})
		return
	}
	defer file.Close()
	reader := csv.NewReader(file)
	records, err := reader.ReadAll()
	if err != nil {
		writeJSON(w, http.StatusBadRequest, ErrorResponse{Error: "Failed to read CSV file"})
		return
	}
	if len(records) < 2 {
		writeJSON(w, http.StatusBadRequest, ErrorResponse{Error: "CSV file must have a header and at least one data row"})
		return
	}

	header := records[0]
	colMap := make(map[string]int)
	for i, col := range header {
		normalized := strings.ToLower(strings.TrimSpace(col))
		colMap[normalized] = i
		// Map "transaction details" to "name"
		if normalized == "transaction details" {
			colMap["name"] = i
		}
	}
	// Check for mandatory columns
	requiredCols := []string{"name", "amount", "date"}
	for _, col := range requiredCols {
		if _, ok := colMap[col]; !ok {
			writeJSON(w, http.StatusBadRequest, ErrorResponse{Error: fmt.Sprintf("Missing required column: %s", col)})
			return
		}
	}
	// Get optional column indices
	idIdx, idExists := colMap["id"]
	tagsIdx, tagsExists := colMap["tags"]
	currencyIdx, currencyExists := colMap["currency"]
	categoryIdx, categoryExists := colMap["category"]
	subCategoryIdx, subCategoryExists := colMap["subcategory"]
	origAmountIdx, origAmountExists := colMap["originalamount"]
	origCurrencyIdx, origCurrencyExists := colMap["originalcurrency"]
	rateIdx, rateExists := colMap["exchangerate"]

	currentCategories, err := h.storage.GetCategories()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, ErrorResponse{Error: "Could not retrieve current categories"})
		return
	}
	categorySet := make(map[string]bool)
	for _, cat := range currentCategories {
		categorySet[strings.ToLower(cat)] = true
	}
	
	// Load subcategory mappings and create mapping engine
	mappingRules, err := h.storage.GetSubCategoryMappings()
	if err != nil {
		log.Printf("Warning: Could not retrieve subcategory mappings: %v\n", err)
		mappingRules = []storage.SubCategoryMappingRule{}
	}
	mappingEngine, err := NewMappingEngine(mappingRules)
	if err != nil {
		log.Printf("Warning: Could not create mapping engine: %v\n", err)
		mappingEngine = nil
	}
	
	// Track new subcategories to add
	newSubCategories := make(map[string]map[string]bool) // category -> set of subcategories
	
	var newCategories []string
	var importedCount, skippedCount int
	// TODO: might be worth setting default currency when we have currency updation behavior
	currencyVal, err := h.storage.GetCurrency()
	if err != nil {
		log.Printf("Error: Could not retrieve currency, shutting down import: %v\n", err)
		writeJSON(w, http.StatusInternalServerError, ErrorResponse{Error: "Could not retrieve currency"})
		return
	}

	for i, record := range records[1:] {
		if len(record) != len(header) {
			log.Printf("Warning: Skipping row %d due to incorrect column count\n", i+2)
			skippedCount++
			continue
		}

		// Check if expense exists by ID, if provided - without doing a clash resolution
		if idExists {
			id := record[idIdx]
			if _, err := h.storage.GetExpense(id); err == nil {
				log.Printf("Info: Skipping row %d because expense with ID '%s' already exists\n", i+2, id)
				skippedCount++
				continue
			}
		}

		// Check for currency field, if provided - default is retrieved
		localCurrency := currencyVal
		if currencyExists {
			currency := record[currencyIdx]
			if !slices.Contains(storage.SupportedCurrencies, currency) {
				log.Printf("Warning: Skipping row %d due to invalid currency: %s\n", i+2, currency)
				skippedCount++
				continue
			}
			localCurrency = strings.TrimSpace(currency)
		}

		amount, err := strconv.ParseFloat(record[colMap["amount"]], 64)
		if err != nil {
			log.Printf("Warning: Skipping row %d due to invalid amount: %s\n", i+2, record[colMap["amount"]])
			skippedCount++
			continue
		}
		date, err := parseDate(record[colMap["date"]])
		if err != nil {
			log.Printf("Warning: Skipping row %d due to invalid date: %v\n", i+2, err)
			skippedCount++
			continue
		}
		
		name := strings.TrimSpace(record[colMap["name"]])
		
		// Handle category - either from CSV or from mapping rules
		var category string
		if categoryExists {
			category = strings.TrimSpace(record[categoryIdx])
		}
		
		// If no category from CSV and we have mapping engine, try to get category from mapping
		if category == "" && mappingEngine != nil {
			mappedCategory, _ := mappingEngine.ApplyMappingWithCategory(name)
			if mappedCategory != "" {
				category = mappedCategory
			}
		}
		
		category = storage.SanitizeString(category)

		// If still no category, skip this row
		if category == "" {
			log.Printf("Warning: Skipping row %d due to missing category\n", i+2)
			skippedCount++
			continue
		}
		
		// Check for duplicate based on content (name, category, amount, date)
		isDuplicate, err := h.storage.FindDuplicateExpense(name, category, amount, date)
		if err != nil {
			log.Printf("Warning: Error checking for duplicate on row %d: %v\n", i+2, err)
		} else if isDuplicate {
			log.Printf("Info: Skipping row %d because identical expense already exists (name: %s, category: %s, amount: %.2f, date: %s)\n", 
				i+2, name, category, amount, date.Format("2006-01-02"))
			skippedCount++
			continue
		}
		
		if _, ok := categorySet[strings.ToLower(category)]; !ok {
			newCategories = append(newCategories, category)
			categorySet[strings.ToLower(category)] = true // Add to set to handle duplicates in the same file
		}
		
		// Handle subcategory
		var subCategory string
		
		// First, check if SubCategory column exists in CSV
		if subCategoryExists && record[subCategoryIdx] != "" {
			subCategory = strings.TrimSpace(record[subCategoryIdx])
		}
		
		// If no subcategory from CSV, apply mapping engine
		if subCategory == "" && mappingEngine != nil {
			if categoryExists {
				// CSV has category column - only map subcategory
				subCategory = mappingEngine.ApplyMapping(name, category)
			} else {
				// CSV doesn't have category column - get subcategory from full mapping
				_, subCategory = mappingEngine.ApplyMappingWithCategory(name)
			}
		}
		
		subCategory = storage.SanitizeString(subCategory)

		// If we have a subcategory, validate and track it
		if subCategory != "" {
			// Validate subcategory against category
			if err := storage.ValidateSubCategory(h.storage, category, subCategory); err != nil {
				// SubCategory doesn't exist yet, track it for creation
				if newSubCategories[category] == nil {
					newSubCategories[category] = make(map[string]bool)
				}
				newSubCategories[category][subCategory] = true
			}
		}
		
		var tags []string
		if tagsExists {
			tagsStr := record[tagsIdx]
			if tagsStr != "" {
				tags = strings.Split(tagsStr, ",")
				for i := range tags {
					tags[i] = strings.TrimSpace(tags[i])
				}
			}
		}

		expense := storage.Expense{
			Name:        name,
			Category:    category,
			SubCategory: subCategory,
			Amount:      amount,
			Currency:    localCurrency,
			Date:        date,
			Tags:        tags,
		}
		// Keep foreign currency details exported by ExpenseOwl (no re-conversion)
		if origAmountExists && origCurrencyExists && rateExists {
			origCurrency := strings.ToLower(strings.TrimSpace(record[origCurrencyIdx]))
			origAmount, errAmount := strconv.ParseFloat(strings.TrimSpace(record[origAmountIdx]), 64)
			rate, errRate := strconv.ParseFloat(strings.TrimSpace(record[rateIdx]), 64)
			if origCurrency != "" && slices.Contains(storage.SupportedCurrencies, origCurrency) && errAmount == nil && errRate == nil && rate > 0 {
				expense.OriginalCurrency = origCurrency
				expense.OriginalAmount = origAmount
				expense.ExchangeRate = rate
			}
		}
		if err := expense.Validate(); err != nil {
			log.Printf("Warning: Skipping row %d due to validation error: %v\n", i+2, err)
			skippedCount++
			continue
		}
		if err := h.storage.AddExpense(expense); err != nil {
			log.Printf("Error: Could not add expense from row %d: %v\n", i+2, err)
			skippedCount++
			continue
		}
		importedCount++
		time.Sleep(10 * time.Millisecond) // Throttle to reduce storage overhead
	}

	if len(newCategories) > 0 {
		if err := h.storage.UpdateCategories(append(currentCategories, newCategories...)); err != nil {
			log.Printf("Warning: Failed to add new categories to config: %v\n", err)
		}
	}
	
	// Add new subcategories to config
	if len(newSubCategories) > 0 {
		for category, subCats := range newSubCategories {
			for subCat := range subCats {
				if err := h.storage.AddSubCategory(category, subCat); err != nil {
					log.Printf("Warning: Failed to add subcategory '%s' to category '%s': %v\n", subCat, category, err)
				}
			}
		}
	}
	
	writeJSON(w, http.StatusOK, map[string]any{
		"status":          "success",
		"total_processed": len(records) - 1,
		"imported":        importedCount,
		"skipped":         skippedCount,
		"new_categories":  newCategories,
	})
	log.Printf("HTTP: Imported %d expenses from CSV file. Skipped %d records.", importedCount, skippedCount)
}

// handles importing from ExpenseOwl < v4.0
// TODO: remove this in the future
func (h *Handler) ImportOldCSV(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, ErrorResponse{Error: "Method not allowed"})
		return
	}
	if err := r.ParseMultipartForm(10 << 20); err != nil { // 10MB max file size
		writeJSON(w, http.StatusBadRequest, ErrorResponse{Error: "Could not parse multipart form"})
		return
	}
	file, _, err := r.FormFile("file")
	if err != nil {
		writeJSON(w, http.StatusBadRequest, ErrorResponse{Error: "Error retrieving the file"})
		return
	}
	defer file.Close()
	reader := csv.NewReader(file)
	records, err := reader.ReadAll()
	if err != nil {
		writeJSON(w, http.StatusBadRequest, ErrorResponse{Error: "Failed to read CSV file"})
		return
	}
	if len(records) < 2 {
		writeJSON(w, http.StatusBadRequest, ErrorResponse{Error: "CSV file must have a header and at least one data row"})
		return
	}

	header := records[0]
	colMap := make(map[string]int)
	for i, col := range header {
		colMap[strings.ToLower(strings.TrimSpace(col))] = i
	}
	requiredCols := []string{"name", "category", "amount", "date"}
	for _, col := range requiredCols {
		if _, ok := colMap[col]; !ok {
			writeJSON(w, http.StatusBadRequest, ErrorResponse{Error: fmt.Sprintf("Missing required column: %s", col)})
			return
		}
	}

	currentCategories, err := h.storage.GetCategories()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, ErrorResponse{Error: "Could not retrieve current categories"})
		return
	}
	categorySet := make(map[string]bool)
	for _, cat := range currentCategories {
		categorySet[strings.ToLower(cat)] = true
	}
	var newCategories []string
	var importedCount, skippedCount int

	for i, record := range records[1:] {
		if len(record) != len(header) {
			log.Printf("Warning: Skipping row %d due to incorrect column count\n", i+2)
			skippedCount++
			continue
		}
		amount, err := strconv.ParseFloat(record[colMap["amount"]], 64)
		if err != nil {
			log.Printf("Warning: Skipping row %d due to invalid amount: %s\n", i+2, record[colMap["amount"]])
			skippedCount++
			continue
		}
		date, err := parseDate(record[colMap["date"]])
		if err != nil {
			log.Printf("Warning: Skipping row %d due to invalid date: %v\n", i+2, err)
			skippedCount++
			continue
		}
		category := storage.SanitizeString(record[colMap["category"]])
		if category == "" {
			log.Printf("Warning: Skipping row %d due to missing category\n", i+2)
			skippedCount++
			continue
		}
		if _, ok := categorySet[strings.ToLower(category)]; !ok {
			newCategories = append(newCategories, category)
			categorySet[strings.ToLower(category)] = true // Add to set to handle duplicates in the same file
		}

		// switches sign for new expenseowl
		amountUpdated := amount
		if category != "Income" {
			amountUpdated = amount * -1
		}
		expense := storage.Expense{
			Name:     strings.TrimSpace(record[colMap["name"]]),
			Category: category,
			Amount:   amountUpdated,
			Date:     date,
		}
		if err := expense.Validate(); err != nil {
			log.Printf("Warning: Skipping row %d due to validation error: %v\n", i+2, err)
			skippedCount++
			continue
		}
		if err := h.storage.AddExpense(expense); err != nil {
			log.Printf("Error: Could not add expense from row %d: %v\n", i+2, err)
			skippedCount++
			continue
		}
		importedCount++
		time.Sleep(10 * time.Millisecond)
	}

	if len(newCategories) > 0 {
		if err := h.storage.UpdateCategories(append(currentCategories, newCategories...)); err != nil {
			log.Printf("Warning: Failed to add new categories to config: %v\n", err)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":          "success",
		"total_processed": len(records) - 1,
		"imported":        importedCount,
		"skipped":         skippedCount,
		"new_categories":  newCategories,
	})
	log.Printf("HTTP: Imported %d expenses from CSV file. Skipped %d records.", importedCount, skippedCount)
}

func parseDate(dateStr string) (time.Time, error) {
	dateFormats := []string{
		time.RFC3339,
		"2006-01-02T15:04:05Z07:00",
		"2006-01-02 15:04:05",
		"2006-01-02",
		"2006-1-2",
		"2006/01/02",
		"2006/1/2",
		"02 Jan 06",    // 25 Jan 26 format (2-digit day, 2-digit year)
		"2 Jan 06",     // 5 Jan 26 format (1-digit day, 2-digit year)
		"02 Jan 2006",  // 25 Jan 2026 format (2-digit day, full year)
		"2 Jan 2006",   // 5 Jan 2026 format (1-digit day, full year)
	}
	for _, format := range dateFormats {
		if d, err := time.Parse(format, dateStr); err == nil {
			return d.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("unable to parse date: %s", dateStr)
}
