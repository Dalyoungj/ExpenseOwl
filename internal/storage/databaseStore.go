package storage

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"
)

// databaseStore implements the Storage interface for PostgreSQL.
type databaseStore struct {
	db *sql.DB
	// default currency for expenses that omit one; loaded from config at startup
	defaultCurrency currencyDefault
}

// SQL queries as constants for reusability and clarity.
const (
	createExpensesTableSQL = `
	CREATE TABLE IF NOT EXISTS expenses (
		id VARCHAR(36) PRIMARY KEY,
		recurring_id VARCHAR(36),
		name VARCHAR(255) NOT NULL,
		category VARCHAR(255) NOT NULL,
		subcategory VARCHAR(255),
		amount NUMERIC(15, 2) NOT NULL,
		currency VARCHAR(3) NOT NULL,
		date TIMESTAMPTZ NOT NULL,
		tags TEXT,
		original_amount NUMERIC(20, 2),
		original_currency VARCHAR(3),
		exchange_rate NUMERIC(20, 10)
	);`

	createRecurringExpensesTableSQL = `
	CREATE TABLE IF NOT EXISTS recurring_expenses (
		id VARCHAR(36) PRIMARY KEY,
		name VARCHAR(255) NOT NULL,
		amount NUMERIC(15, 2) NOT NULL,
		currency VARCHAR(3) NOT NULL,
		category VARCHAR(255) NOT NULL,
		start_date TIMESTAMPTZ NOT NULL,
		interval VARCHAR(50) NOT NULL,
		occurrences INTEGER NOT NULL,
		tags TEXT
	);`

	createConfigTableSQL = `
	CREATE TABLE IF NOT EXISTS config (
		id VARCHAR(255) PRIMARY KEY DEFAULT 'default',
		categories TEXT NOT NULL,
		currency VARCHAR(255) NOT NULL,
		start_date INTEGER NOT NULL,
		subcategories TEXT,
		subcategory_mappings TEXT
	);`
)

func InitializePostgresStore(baseConfig SystemConfig) (Storage, error) {
	dbURL := makeDBURL(baseConfig)
	db, err := sql.Open("postgres", dbURL)
	if err != nil {
		return nil, fmt.Errorf("failed to open PostgreSQL database: %v", err)
	}
	if err := db.Ping(); err != nil {
		return nil, fmt.Errorf("failed to ping PostgreSQL database: %v", err)
	}
	log.Println("Connected to PostgreSQL database")

	if err := createTables(db); err != nil {
		return nil, fmt.Errorf("failed to create database tables: %v", err)
	}
	store := &databaseStore{db: db}
	config, err := store.GetConfig() // creates the default config row if missing
	if err != nil {
		return nil, fmt.Errorf("failed to load config: %v", err)
	}
	store.defaultCurrency.set(config.Currency)
	return store, nil
}

func makeDBURL(baseConfig SystemConfig) string {
	return fmt.Sprintf("postgres://%s:%s@%s?sslmode=%s", baseConfig.StorageUser, baseConfig.StoragePass, baseConfig.StorageURL, baseConfig.StorageSSL)
}

func createTables(db *sql.DB) error {
	for _, query := range []string{createExpensesTableSQL, createRecurringExpensesTableSQL, createConfigTableSQL} {
		if _, err := db.Exec(query); err != nil {
			return err
		}
	}
	// Run migration for existing databases
	if err := migrateSubCategorySupport(db); err != nil {
		return err
	}
	if err := migrateAmountPrecision(db); err != nil {
		return err
	}
	if err := migrateForeignCurrency(db); err != nil {
		return err
	}
	return nil
}

// migrateSubCategorySupport adds subcategory columns to existing tables if they don't exist
// migrateAmountPrecision widens amount columns from NUMERIC(10,2) (max 99,999,999.99)
// to NUMERIC(15,2) so that large amounts (e.g. in KRW, JPY, VND) can be stored.
// Increasing precision with the same scale doesn't rewrite the table in PostgreSQL.
func migrateAmountPrecision(db *sql.DB) error {
	for _, table := range []string{"expenses", "recurring_expenses"} {
		var precision sql.NullInt64
		err := db.QueryRow(`
			SELECT numeric_precision FROM information_schema.columns
			WHERE table_schema = current_schema() AND table_name = $1 AND column_name = 'amount'
		`, table).Scan(&precision)
		if err != nil {
			return fmt.Errorf("failed to check amount precision for %s: %v", table, err)
		}
		if precision.Valid && precision.Int64 >= 15 {
			continue
		}
		if _, err := db.Exec(fmt.Sprintf(`ALTER TABLE %s ALTER COLUMN amount TYPE NUMERIC(15, 2)`, table)); err != nil {
			return fmt.Errorf("failed to widen amount column for %s: %v", table, err)
		}
		log.Printf("Widened %s.amount to NUMERIC(15, 2)\n", table)
	}
	return nil
}

// migrateForeignCurrency adds columns that record the original amount, currency
// and exchange rate of expenses entered in a foreign currency.
func migrateForeignCurrency(db *sql.DB) error {
	for _, q := range []string{
		`ALTER TABLE expenses ADD COLUMN IF NOT EXISTS original_amount NUMERIC(20, 2)`,
		`ALTER TABLE expenses ADD COLUMN IF NOT EXISTS original_currency VARCHAR(3)`,
		`ALTER TABLE expenses ADD COLUMN IF NOT EXISTS exchange_rate NUMERIC(20, 10)`,
	} {
		if _, err := db.Exec(q); err != nil {
			return fmt.Errorf("failed to add foreign currency columns: %v", err)
		}
	}
	return nil
}

// foreignCurrencyArgs returns SQL args for the original_* columns (NULL when not converted)
func foreignCurrencyArgs(e Expense) (any, any, any) {
	if e.OriginalCurrency == "" {
		return nil, nil, nil
	}
	return e.OriginalAmount, e.OriginalCurrency, e.ExchangeRate
}

func migrateSubCategorySupport(db *sql.DB) error {
	// Check if subcategory column exists in expenses table
	var columnExists bool
	err := db.QueryRow(`
		SELECT EXISTS (
			SELECT 1 FROM information_schema.columns 
			WHERE table_name = 'expenses' AND column_name = 'subcategory'
		)
	`).Scan(&columnExists)
	if err != nil {
		return fmt.Errorf("failed to check for subcategory column: %v", err)
	}
	
	// Add subcategory column to expenses table if it doesn't exist
	if !columnExists {
		_, err = db.Exec(`ALTER TABLE expenses ADD COLUMN subcategory VARCHAR(255)`)
		if err != nil {
			return fmt.Errorf("failed to add subcategory column to expenses: %v", err)
		}
		log.Println("Added subcategory column to expenses table")
	}
	
	// Check if subcategories column exists in config table
	err = db.QueryRow(`
		SELECT EXISTS (
			SELECT 1 FROM information_schema.columns 
			WHERE table_name = 'config' AND column_name = 'subcategories'
		)
	`).Scan(&columnExists)
	if err != nil {
		return fmt.Errorf("failed to check for subcategories column: %v", err)
	}
	
	// Add subcategories column to config table if it doesn't exist
	if !columnExists {
		_, err = db.Exec(`ALTER TABLE config ADD COLUMN subcategories TEXT`)
		if err != nil {
			return fmt.Errorf("failed to add subcategories column to config: %v", err)
		}
		log.Println("Added subcategories column to config table")
	}
	
	// Check if subcategory_mappings column exists in config table
	err = db.QueryRow(`
		SELECT EXISTS (
			SELECT 1 FROM information_schema.columns 
			WHERE table_name = 'config' AND column_name = 'subcategory_mappings'
		)
	`).Scan(&columnExists)
	if err != nil {
		return fmt.Errorf("failed to check for subcategory_mappings column: %v", err)
	}
	
	// Add subcategory_mappings column to config table if it doesn't exist
	if !columnExists {
		_, err = db.Exec(`ALTER TABLE config ADD COLUMN subcategory_mappings TEXT`)
		if err != nil {
			return fmt.Errorf("failed to add subcategory_mappings column to config: %v", err)
		}
		log.Println("Added subcategory_mappings column to config table")
	}
	
	return nil
}

func (s *databaseStore) Close() error {
	return s.db.Close()
}

func (s *databaseStore) saveConfig(config *Config) error {
	categoriesJSON, err := json.Marshal(config.Categories)
	if err != nil {
		return fmt.Errorf("failed to marshal categories: %v", err)
	}
	subCategoriesJSON, err := json.Marshal(config.SubCategories)
	if err != nil {
		return fmt.Errorf("failed to marshal subcategories: %v", err)
	}
	subCategoryMapJSON, err := json.Marshal(config.SubCategoryMap)
	if err != nil {
		return fmt.Errorf("failed to marshal subcategory map: %v", err)
	}
	query := `
		INSERT INTO config (id, categories, currency, start_date, subcategories, subcategory_mappings)
		VALUES ('default', $1, $2, $3, $4, $5)
		ON CONFLICT (id) DO UPDATE SET
			categories = EXCLUDED.categories,
			currency = EXCLUDED.currency,
			start_date = EXCLUDED.start_date,
			subcategories = EXCLUDED.subcategories,
			subcategory_mappings = EXCLUDED.subcategory_mappings;
	`
	if _, err := s.db.Exec(query, string(categoriesJSON), config.Currency, config.StartDate, string(subCategoriesJSON), string(subCategoryMapJSON)); err != nil {
		return err
	}
	s.defaultCurrency.set(config.Currency)
	return nil
}

func (s *databaseStore) updateConfig(updater func(c *Config) error) error {
	config, err := s.GetConfig()
	if err != nil {
		return err
	}
	if err := updater(config); err != nil {
		return err
	}
	return s.saveConfig(config)
}

func (s *databaseStore) GetConfig() (*Config, error) {
	query := `SELECT categories, currency, start_date, subcategories, subcategory_mappings FROM config WHERE id = 'default'`
	var categoriesStr, currency string
	var subCategoriesStr, subCategoryMapStr sql.NullString
	var startDate int
	err := s.db.QueryRow(query).Scan(&categoriesStr, &currency, &startDate, &subCategoriesStr, &subCategoryMapStr)

	if err != nil {
		if err == sql.ErrNoRows {
			config := &Config{}
			config.SetBaseConfig()
			if err := s.saveConfig(config); err != nil {
				return nil, fmt.Errorf("failed to save initial default config: %v", err)
			}
			return config, nil
		}
		return nil, fmt.Errorf("failed to get config from db: %v", err)
	}

	var config Config
	config.Currency = currency
	config.StartDate = startDate
	if err := json.Unmarshal([]byte(categoriesStr), &config.Categories); err != nil {
		return nil, fmt.Errorf("failed to parse categories from db: %v", err)
	}
	
	// Parse subcategories (handle null/empty)
	if subCategoriesStr.Valid && subCategoriesStr.String != "" {
		if err := json.Unmarshal([]byte(subCategoriesStr.String), &config.SubCategories); err != nil {
			return nil, fmt.Errorf("failed to parse subcategories from db: %v", err)
		}
	} else {
		config.SubCategories = make(map[string][]string)
	}
	
	// Parse subcategory mappings (handle null/empty)
	if subCategoryMapStr.Valid && subCategoryMapStr.String != "" {
		if err := json.Unmarshal([]byte(subCategoryMapStr.String), &config.SubCategoryMap); err != nil {
			return nil, fmt.Errorf("failed to parse subcategory map from db: %v", err)
		}
	} else {
		config.SubCategoryMap = []SubCategoryMappingRule{}
	}

	recurring, err := s.GetRecurringExpenses()
	if err != nil {
		return nil, fmt.Errorf("failed to get recurring expenses for config: %v", err)
	}
	config.RecurringExpenses = recurring

	return &config, nil
}

func (s *databaseStore) GetCategories() ([]string, error) {
	config, err := s.GetConfig()
	if err != nil {
		return nil, err
	}
	return config.Categories, nil
}

func (s *databaseStore) UpdateCategories(categories []string) error {
	return s.updateConfig(func(c *Config) error {
		c.Categories = categories
		return nil
	})
}

func (s *databaseStore) GetCurrency() (string, error) {
	config, err := s.GetConfig()
	if err != nil {
		return "", err
	}
	return config.Currency, nil
}

func (s *databaseStore) UpdateCurrency(currency string) error {
	if !slices.Contains(SupportedCurrencies, currency) {
		return fmt.Errorf("invalid currency: %s", currency)
	}
	return s.updateConfig(func(c *Config) error {
		c.Currency = currency
		return nil
	})
}

func (s *databaseStore) GetStartDate() (int, error) {
	config, err := s.GetConfig()
	if err != nil {
		return 0, err
	}
	return config.StartDate, nil
}

func (s *databaseStore) UpdateStartDate(startDate int) error {
	if startDate < 1 || startDate > 31 {
		return fmt.Errorf("invalid start date: %d", startDate)
	}
	return s.updateConfig(func(c *Config) error {
		c.StartDate = startDate
		return nil
	})
}

func scanExpense(scanner interface{ Scan(...any) error }) (Expense, error) {
	var expense Expense
	var tagsStr sql.NullString
	var recurringID sql.NullString
	var subCategory sql.NullString
	var originalAmount, exchangeRate sql.NullFloat64
	var originalCurrency sql.NullString
	err := scanner.Scan(&expense.ID, &recurringID, &expense.Name, &expense.Category, &subCategory, &expense.Amount, &expense.Currency, &expense.Date, &tagsStr, &originalAmount, &originalCurrency, &exchangeRate)
	if err != nil {
		return Expense{}, err
	}
	if originalCurrency.Valid && originalCurrency.String != "" {
		expense.OriginalCurrency = originalCurrency.String
		expense.OriginalAmount = originalAmount.Float64
		expense.ExchangeRate = exchangeRate.Float64
	}
	if recurringID.Valid {
		expense.RecurringID = recurringID.String
	}
	if subCategory.Valid {
		expense.SubCategory = subCategory.String
	}
	if tagsStr.Valid && tagsStr.String != "" {
		if err := json.Unmarshal([]byte(tagsStr.String), &expense.Tags); err != nil {
			return Expense{}, fmt.Errorf("failed to parse tags for expense %s: %v", expense.ID, err)
		}
	}
	return expense, nil
}

func (s *databaseStore) GetAllExpenses() ([]Expense, error) {
	query := `SELECT id, recurring_id, name, category, subcategory, amount, currency, date, tags, original_amount, original_currency, exchange_rate FROM expenses ORDER BY date DESC`
	rows, err := s.db.Query(query)
	if err != nil {
		return nil, fmt.Errorf("failed to query expenses: %v", err)
	}
	defer rows.Close()

	var expenses []Expense
	for rows.Next() {
		expense, err := scanExpense(rows)
		if err != nil {
			return nil, fmt.Errorf("failed to scan expense: %v", err)
		}
		expenses = append(expenses, expense)
	}
	return expenses, nil
}

func (s *databaseStore) GetExpense(id string) (Expense, error) {
	query := `SELECT id, recurring_id, name, category, subcategory, amount, currency, date, tags, original_amount, original_currency, exchange_rate FROM expenses WHERE id = $1`
	expense, err := scanExpense(s.db.QueryRow(query, id))
	if err != nil {
		if err == sql.ErrNoRows {
			return Expense{}, fmt.Errorf("expense with ID %s not found", id)
		}
		return Expense{}, fmt.Errorf("failed to get expense: %v", err)
	}
	return expense, nil
}

func (s *databaseStore) FindDuplicateExpense(name string, category string, amount float64, date time.Time) (bool, error) {
	// Normalize date to day precision (ignore time)
	targetDate := time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, time.UTC)
	nextDay := targetDate.AddDate(0, 0, 1)
	
	// Normalize name and category for comparison (case-insensitive, trimmed)
	normalizedName := strings.ToLower(strings.TrimSpace(name))
	normalizedCategory := strings.ToLower(strings.TrimSpace(category))
	
	query := `
		SELECT COUNT(*) FROM expenses 
		WHERE LOWER(TRIM(name)) = $1 
		AND LOWER(TRIM(category)) = $2 
		AND amount = $3 
		AND date >= $4 
		AND date < $5
	`
	var count int
	err := s.db.QueryRow(query, normalizedName, normalizedCategory, amount, targetDate, nextDay).Scan(&count)
	if err != nil {
		return false, fmt.Errorf("failed to check for duplicate expense: %v", err)
	}
	return count > 0, nil
}

func (s *databaseStore) AddExpense(expense Expense) error {
	if expense.ID == "" {
		expense.ID = uuid.New().String()
	}
	if expense.Currency == "" {
		expense.Currency = s.defaultCurrency.get()
	}
	if expense.Date.IsZero() {
		expense.Date = time.Now()
	}
	tagsJSON, err := json.Marshal(expense.Tags)
	if err != nil {
		return err
	}
	query := `
		INSERT INTO expenses (id, recurring_id, name, category, subcategory, amount, currency, date, tags, original_amount, original_currency, exchange_rate)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
	`
	origAmount, origCurrency, rate := foreignCurrencyArgs(expense)
	_, err = s.db.Exec(query, expense.ID, expense.RecurringID, expense.Name, expense.Category, expense.SubCategory, expense.Amount, expense.Currency, expense.Date, string(tagsJSON), origAmount, origCurrency, rate)
	return err
}

func (s *databaseStore) UpdateExpense(id string, expense Expense) error {
	tagsJSON, err := json.Marshal(expense.Tags)
	if err != nil {
		return err
	}
	// TODO: revisit to maybe remove this later, might not be a good default for update
	if expense.Currency == "" {
		expense.Currency = s.defaultCurrency.get()
	}
	query := `
		UPDATE expenses
		SET name = $1, category = $2, subcategory = $3, amount = $4, currency = $5, date = $6, tags = $7, recurring_id = $8,
			original_amount = $9, original_currency = $10, exchange_rate = $11
		WHERE id = $12
	`
	origAmount, origCurrency, rate := foreignCurrencyArgs(expense)
	result, err := s.db.Exec(query, expense.Name, expense.Category, expense.SubCategory, expense.Amount, expense.Currency, expense.Date, string(tagsJSON), expense.RecurringID, origAmount, origCurrency, rate, id)
	if err != nil {
		return fmt.Errorf("failed to update expense: %v", err)
	}
	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to get rows affected: %v", err)
	}
	if rowsAffected == 0 {
		return fmt.Errorf("expense with ID %s not found", id)
	}
	return nil
}

func (s *databaseStore) RemoveExpense(id string) error {
	query := `DELETE FROM expenses WHERE id = $1`
	result, err := s.db.Exec(query, id)
	if err != nil {
		return fmt.Errorf("failed to delete expense: %v", err)
	}
	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to get rows affected: %v", err)
	}
	if rowsAffected == 0 {
		return fmt.Errorf("expense with ID %s not found", id)
	}
	return nil
}

func (s *databaseStore) AddMultipleExpenses(expenses []Expense) error {
	if len(expenses) == 0 {
		return nil
	}
	// use the same addexpense method
	for _, exp := range expenses {
		if err := s.AddExpense(exp); err != nil {
			return err
		}
	}
	return nil
}

func (s *databaseStore) RemoveMultipleExpenses(ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	query := `DELETE FROM expenses WHERE id = ANY($1)`
	_, err := s.db.Exec(query, pq.Array(ids))
	if err != nil {
		return fmt.Errorf("failed to delete multiple expenses: %v", err)
	}
	return nil
}

func scanRecurringExpense(scanner interface{ Scan(...any) error }) (RecurringExpense, error) {
	var re RecurringExpense
	var tagsStr sql.NullString
	err := scanner.Scan(&re.ID, &re.Name, &re.Amount, &re.Currency, &re.Category, &re.StartDate, &re.Interval, &re.Occurrences, &tagsStr)
	if err != nil {
		return RecurringExpense{}, err
	}
	if tagsStr.Valid && tagsStr.String != "" {
		if err := json.Unmarshal([]byte(tagsStr.String), &re.Tags); err != nil {
			return RecurringExpense{}, fmt.Errorf("failed to parse tags for recurring expense %s: %v", re.ID, err)
		}
	}
	return re, nil
}

func (s *databaseStore) GetRecurringExpenses() ([]RecurringExpense, error) {
	query := `SELECT id, name, amount, currency, category, start_date, interval, occurrences, tags FROM recurring_expenses`
	rows, err := s.db.Query(query)
	if err != nil {
		return nil, fmt.Errorf("failed to query recurring expenses: %v", err)
	}
	defer rows.Close()
	var recurringExpenses []RecurringExpense
	for rows.Next() {
		re, err := scanRecurringExpense(rows)
		if err != nil {
			return nil, fmt.Errorf("failed to scan recurring expense: %v", err)
		}
		recurringExpenses = append(recurringExpenses, re)
	}
	return recurringExpenses, nil
}

func (s *databaseStore) GetRecurringExpense(id string) (RecurringExpense, error) {
	query := `SELECT id, name, amount, currency, category, start_date, interval, occurrences, tags FROM recurring_expenses WHERE id = $1`
	re, err := scanRecurringExpense(s.db.QueryRow(query, id))
	if err != nil {
		if err == sql.ErrNoRows {
			return RecurringExpense{}, fmt.Errorf("recurring expense with ID %s not found", id)
		}
		return RecurringExpense{}, fmt.Errorf("failed to get recurring expense: %v", err)
	}
	return re, nil
}

func (s *databaseStore) AddRecurringExpense(recurringExpense RecurringExpense) error {
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %v", err)
	}
	defer tx.Rollback() // Rollback on error

	if recurringExpense.ID == "" {
		recurringExpense.ID = uuid.New().String()
	}
	if recurringExpense.Currency == "" {
		recurringExpense.Currency = s.defaultCurrency.get()
	}
	tagsJSON, _ := json.Marshal(recurringExpense.Tags)
	ruleQuery := `
		INSERT INTO recurring_expenses (id, name, amount, currency, category, start_date, interval, occurrences, tags)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
	`
	_, err = tx.Exec(ruleQuery, recurringExpense.ID, recurringExpense.Name, recurringExpense.Amount, recurringExpense.Currency, recurringExpense.Category, recurringExpense.StartDate, recurringExpense.Interval, recurringExpense.Occurrences, string(tagsJSON))
	if err != nil {
		return fmt.Errorf("failed to insert recurring expense rule: %v", err)
	}

	expensesToAdd := generateExpensesFromRecurring(recurringExpense, false)
	if len(expensesToAdd) > 0 {
		stmt, err := tx.Prepare(pq.CopyIn("expenses", "id", "recurring_id", "name", "category", "subcategory", "amount", "currency", "date", "tags"))
		if err != nil {
			return fmt.Errorf("failed to prepare copy in: %v", err)
		}
		defer stmt.Close()
		for _, exp := range expensesToAdd {
			expTagsJSON, _ := json.Marshal(exp.Tags)
			_, err = stmt.Exec(exp.ID, exp.RecurringID, exp.Name, exp.Category, exp.SubCategory, exp.Amount, exp.Currency, exp.Date, string(expTagsJSON))
			if err != nil {
				return fmt.Errorf("failed to execute copy in: %v", err)
			}
		}
		if _, err = stmt.Exec(); err != nil {
			return fmt.Errorf("failed to finalize copy in: %v", err)
		}
	}
	return tx.Commit()
}

func (s *databaseStore) UpdateRecurringExpense(id string, recurringExpense RecurringExpense, updateAll bool) error {
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %v", err)
	}
	defer tx.Rollback()
	recurringExpense.ID = id // Ensure ID is preserved
	if recurringExpense.Currency == "" {
		recurringExpense.Currency = s.defaultCurrency.get()
	}
	tagsJSON, _ := json.Marshal(recurringExpense.Tags)
	ruleQuery := `
		UPDATE recurring_expenses
		SET name = $1, amount = $2, category = $3, start_date = $4, interval = $5, occurrences = $6, tags = $7, currency = $8
		WHERE id = $9
	`
	res, err := tx.Exec(ruleQuery, recurringExpense.Name, recurringExpense.Amount, recurringExpense.Category, recurringExpense.StartDate, recurringExpense.Interval, recurringExpense.Occurrences, string(tagsJSON), recurringExpense.Currency, id)
	if err != nil {
		return fmt.Errorf("failed to update recurring expense rule: %v", err)
	}
	rowsAffected, _ := res.RowsAffected()
	if rowsAffected == 0 {
		return fmt.Errorf("recurring expense with ID %s not found to update", id)
	}

	var deleteQuery string
	if updateAll {
		deleteQuery = `DELETE FROM expenses WHERE recurring_id = $1`
		_, err = tx.Exec(deleteQuery, id)
	} else {
		deleteQuery = `DELETE FROM expenses WHERE recurring_id = $1 AND date > $2`
		_, err = tx.Exec(deleteQuery, id, time.Now())
	}
	if err != nil {
		return fmt.Errorf("failed to delete old expense instances for update: %v", err)
	}

	expensesToAdd := generateExpensesFromRecurring(recurringExpense, !updateAll)
	if len(expensesToAdd) > 0 {
		stmt, err := tx.Prepare(pq.CopyIn("expenses", "id", "recurring_id", "name", "category", "subcategory", "amount", "currency", "date", "tags"))
		if err != nil {
			return fmt.Errorf("failed to prepare copy in for update: %v", err)
		}
		defer stmt.Close()
		for _, exp := range expensesToAdd {
			expTagsJSON, _ := json.Marshal(exp.Tags)
			_, err = stmt.Exec(exp.ID, exp.RecurringID, exp.Name, exp.Category, exp.SubCategory, exp.Amount, exp.Currency, exp.Date, string(expTagsJSON))
			if err != nil {
				return fmt.Errorf("failed to execute copy in for update: %v", err)
			}
		}
		if _, err = stmt.Exec(); err != nil {
			return fmt.Errorf("failed to finalize copy in for update: %v", err)
		}
	}
	return tx.Commit()
}

func (s *databaseStore) RemoveRecurringExpense(id string, removeAll bool) error {
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %v", err)
	}
	defer tx.Rollback()
	res, err := tx.Exec(`DELETE FROM recurring_expenses WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("failed to delete recurring expense rule: %v", err)
	}
	rowsAffected, _ := res.RowsAffected()
	if rowsAffected == 0 {
		return fmt.Errorf("recurring expense with ID %s not found", id)
	}

	var deleteQuery string
	if removeAll {
		deleteQuery = `DELETE FROM expenses WHERE recurring_id = $1`
		_, err = tx.Exec(deleteQuery, id)
	} else {
		deleteQuery = `DELETE FROM expenses WHERE recurring_id = $1 AND date > $2`
		_, err = tx.Exec(deleteQuery, id, time.Now())
	}
	if err != nil {
		return fmt.Errorf("failed to delete expense instances: %v", err)
	}
	return tx.Commit()
}

func generateExpensesFromRecurring(recExp RecurringExpense, fromToday bool) []Expense {
	return generateExpensesFromRecurringAt(recExp, fromToday, time.Now())
}

// generateExpensesFromRecurringAt is generateExpensesFromRecurring with an explicit "today" (for testing).
// Every occurrence is computed from StartDate (not from the previous occurrence), so
// month-end dates don't drift: Jan 31 -> Feb 28 -> Mar 31 -> Apr 30, not Jan 31 -> Mar 3 -> Apr 3.
func generateExpensesFromRecurringAt(recExp RecurringExpense, fromToday bool, today time.Time) []Expense {
	n := 0
	if fromToday {
		// skip occurrences in the past; they are kept as-is by the caller
		for n < recExp.Occurrences {
			date, ok := recurringOccurrenceDate(recExp.StartDate, recExp.Interval, n)
			if !ok {
				return nil
			}
			if !date.Before(today) {
				break
			}
			n++
		}
	}

	var expenses []Expense
	for ; n < recExp.Occurrences; n++ {
		date, ok := recurringOccurrenceDate(recExp.StartDate, recExp.Interval, n)
		if !ok {
			return expenses // Stop if interval is invalid
		}
		expenses = append(expenses, Expense{
			ID:          uuid.New().String(),
			RecurringID: recExp.ID,
			Name:        recExp.Name,
			Category:    recExp.Category,
			Amount:      recExp.Amount,
			Currency:    recExp.Currency,
			Date:        date,
			Tags:        recExp.Tags,
		})
	}
	return expenses
}

// recurringOccurrenceDate returns the n-th (0-based) occurrence date starting from start.
func recurringOccurrenceDate(start time.Time, interval string, n int) (time.Time, bool) {
	switch interval {
	case "daily":
		return start.AddDate(0, 0, n), true
	case "weekly":
		return start.AddDate(0, 0, 7*n), true
	case "monthly":
		return addMonthsClamped(start, n), true
	case "yearly":
		return addMonthsClamped(start, 12*n), true
	default:
		return time.Time{}, false
	}
}

// addMonthsClamped adds months to t, clamping the day to the last day of the
// target month instead of overflowing into the next one (unlike time.AddDate).
func addMonthsClamped(t time.Time, months int) time.Time {
	first := time.Date(t.Year(), t.Month()+time.Month(months), 1, t.Hour(), t.Minute(), t.Second(), t.Nanosecond(), t.Location())
	lastDay := first.AddDate(0, 1, -1).Day()
	day := t.Day()
	if day > lastDay {
		day = lastDay
	}
	return time.Date(first.Year(), first.Month(), day, t.Hour(), t.Minute(), t.Second(), t.Nanosecond(), t.Location())
}

// SubCategory Management

func (s *databaseStore) GetSubCategories(category string) ([]string, error) {
	config, err := s.GetConfig()
	if err != nil {
		return nil, err
	}
	if config.SubCategories == nil {
		return []string{}, nil
	}
	subCategories, exists := config.SubCategories[category]
	if !exists {
		return []string{}, nil
	}
	return subCategories, nil
}

func (s *databaseStore) AddSubCategory(category string, subCategory string) error {
	return s.updateConfig(func(c *Config) error {
		if c.SubCategories == nil {
			c.SubCategories = make(map[string][]string)
		}
		// Check if subcategory already exists
		for _, sc := range c.SubCategories[category] {
			if sc == subCategory {
				return fmt.Errorf("subcategory '%s' already exists in category '%s'", subCategory, category)
			}
		}
		c.SubCategories[category] = append(c.SubCategories[category], subCategory)
		return nil
	})
}

func (s *databaseStore) RemoveSubCategory(category string, subCategory string) error {
	return s.updateConfig(func(c *Config) error {
		if c.SubCategories == nil {
			return fmt.Errorf("subcategory '%s' not found in category '%s'", subCategory, category)
		}
		subCategories, exists := c.SubCategories[category]
		if !exists {
			return fmt.Errorf("subcategory '%s' not found in category '%s'", subCategory, category)
		}
		found := false
		var updatedSubCategories []string
		for _, sc := range subCategories {
			if sc != subCategory {
				updatedSubCategories = append(updatedSubCategories, sc)
			} else {
				found = true
			}
		}
		if !found {
			return fmt.Errorf("subcategory '%s' not found in category '%s'", subCategory, category)
		}
		c.SubCategories[category] = updatedSubCategories
		return nil
	})
}

func (s *databaseStore) RenameSubCategory(category string, oldName string, newName string) error {
	return s.updateConfig(func(c *Config) error {
		if c.SubCategories == nil {
			return fmt.Errorf("subcategory '%s' not found in category '%s'", oldName, category)
		}
		subCategories, exists := c.SubCategories[category]
		if !exists {
			return fmt.Errorf("subcategory '%s' not found in category '%s'", oldName, category)
		}
		found := false
		for i, sc := range subCategories {
			if sc == oldName {
				c.SubCategories[category][i] = newName
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("subcategory '%s' not found in category '%s'", oldName, category)
		}
		return nil
	})
}

// SubCategory Mapping

func (s *databaseStore) GetSubCategoryMappings() ([]SubCategoryMappingRule, error) {
	config, err := s.GetConfig()
	if err != nil {
		return nil, err
	}
	if config.SubCategoryMap == nil {
		return []SubCategoryMappingRule{}, nil
	}
	return config.SubCategoryMap, nil
}

func (s *databaseStore) UpdateSubCategoryMappings(rules []SubCategoryMappingRule) error {
	return s.updateConfig(func(c *Config) error {
		c.SubCategoryMap = rules
		return nil
	})
}
