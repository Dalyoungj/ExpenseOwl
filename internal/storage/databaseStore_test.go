package storage

import (
	"database/sql"
	"os"
	"testing"
)

// Integration tests against a real PostgreSQL. Skipped unless EXPENSEOWL_TEST_PG_URL is set.
// The target database is wiped, so point it at a dedicated test database, e.g.:
//
//	docker exec expenseowl-postgres-1 psql -U expenseowl -c "CREATE DATABASE expenseowl_test"
//	EXPENSEOWL_TEST_PG_URL=localhost:5432/expenseowl_test EXPENSEOWL_TEST_PG_USER=expenseowl \
//	  EXPENSEOWL_TEST_PG_PASS=expenseowl123 go test ./internal/storage/
func pgTestConfig(t *testing.T) (SystemConfig, *sql.DB) {
	t.Helper()
	url := os.Getenv("EXPENSEOWL_TEST_PG_URL")
	if url == "" {
		t.Skip("EXPENSEOWL_TEST_PG_URL not set")
	}
	cfg := SystemConfig{
		StorageType: BackendTypePostgres,
		StorageURL:  url,
		StorageUser: os.Getenv("EXPENSEOWL_TEST_PG_USER"),
		StoragePass: os.Getenv("EXPENSEOWL_TEST_PG_PASS"),
		StorageSSL:  "disable",
	}
	db, err := sql.Open("postgres", makeDBURL(cfg))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec(`DROP TABLE IF EXISTS expenses, recurring_expenses, config`); err != nil {
		t.Fatal(err)
	}
	return cfg, db
}

// Existing DBs created with NUMERIC(10,2) must be migrated without losing data (bug #9).
func TestPostgres_MigratesAmountPrecision(t *testing.T) {
	cfg, db := pgTestConfig(t)
	// schema as created by older versions
	for _, q := range []string{
		`CREATE TABLE expenses (id VARCHAR(36) PRIMARY KEY, recurring_id VARCHAR(36), name VARCHAR(255) NOT NULL,
			category VARCHAR(255) NOT NULL, amount NUMERIC(10, 2) NOT NULL, currency VARCHAR(3) NOT NULL,
			date TIMESTAMPTZ NOT NULL, tags TEXT)`,
		`CREATE TABLE recurring_expenses (id VARCHAR(36) PRIMARY KEY, name VARCHAR(255) NOT NULL,
			amount NUMERIC(10, 2) NOT NULL, currency VARCHAR(3) NOT NULL, category VARCHAR(255) NOT NULL,
			start_date TIMESTAMPTZ NOT NULL, interval VARCHAR(50) NOT NULL, occurrences INTEGER NOT NULL, tags TEXT)`,
		`CREATE TABLE config (id VARCHAR(255) PRIMARY KEY DEFAULT 'default', categories TEXT NOT NULL,
			currency VARCHAR(255) NOT NULL, start_date INTEGER NOT NULL)`,
		`INSERT INTO expenses VALUES ('old', NULL, 'old row', 'Food', -12.34, 'usd', '2025-01-01', '[]')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}

	s, err := InitializePostgresStore(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	for _, table := range []string{"expenses", "recurring_expenses"} {
		var precision int
		if err := db.QueryRow(`SELECT numeric_precision FROM information_schema.columns
			WHERE table_schema = current_schema() AND table_name = $1 AND column_name = 'amount'`, table).Scan(&precision); err != nil {
			t.Fatal(err)
		}
		if precision != 15 {
			t.Errorf("%s.amount precision = %d, want 15", table, precision)
		}
	}
	old, err := s.GetExpense("old")
	if err != nil || old.Amount != -12.34 || old.Currency != "usd" {
		t.Errorf("old row not preserved: %+v, %v", old, err)
	}

	// running the migration again must be a no-op
	s2, err := InitializePostgresStore(cfg)
	if err != nil {
		t.Fatalf("second init failed: %v", err)
	}
	s2.Close()
}

// Large KRW amounts and currency must round-trip (bugs #6, #9); single recurring
// expense lookup must work (bug #5).
func TestPostgres_CurrencyLargeAmountAndRecurringLookup(t *testing.T) {
	cfg, _ := pgTestConfig(t)
	s, err := InitializePostgresStore(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.UpdateCurrency("krw"); err != nil {
		t.Fatal(err)
	}

	if err := s.AddExpense(Expense{Name: "salary", Category: "Income", Amount: 150_000_000, Date: utc(2026, 11, 1)}); err != nil {
		t.Fatalf("large amount rejected: %v", err)
	}
	all, err := s.GetAllExpenses()
	if err != nil || len(all) != 1 {
		t.Fatalf("GetAllExpenses: %+v, %v", all, err)
	}
	if all[0].Amount != 150_000_000 || all[0].Currency != "krw" {
		t.Errorf("got amount %v currency %q, want 150000000 krw", all[0].Amount, all[0].Currency)
	}
	one, err := s.GetExpense(all[0].ID)
	if err != nil || one.Currency != "krw" {
		t.Errorf("GetExpense currency = %q, %v", one.Currency, err)
	}

	if err := s.AddRecurringExpense(RecurringExpense{ID: "rec1", Name: "rent", Category: "Rent", Amount: -1_200_000,
		StartDate: utc(2026, 1, 31), Interval: "monthly", Occurrences: 3}); err != nil {
		t.Fatal(err)
	}
	re, err := s.GetRecurringExpense("rec1")
	if err != nil {
		t.Fatalf("GetRecurringExpense failed: %v", err)
	}
	if re.Currency != "krw" || re.Amount != -1_200_000 || re.Interval != "monthly" {
		t.Errorf("unexpected recurring expense: %+v", re)
	}
}

// Foreign currency details must round-trip through Postgres, and existing DBs
// must get the new columns.
func TestPostgres_ForeignCurrencyRoundTrip(t *testing.T) {
	cfg, _ := pgTestConfig(t)
	s, err := InitializePostgresStore(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	in := Expense{Name: "lunch", Category: "Food", Amount: -56.17, Currency: "aud", Date: utc(2026, 11, 29),
		OriginalAmount: -50000, OriginalCurrency: "krw", ExchangeRate: 0.0011234}
	if err := s.AddExpense(in); err != nil {
		t.Fatal(err)
	}
	if err := s.AddExpense(Expense{Name: "plain", Category: "Food", Amount: -1, Date: utc(2026, 11, 29)}); err != nil {
		t.Fatal(err)
	}
	all, err := s.GetAllExpenses()
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]Expense{}
	for _, e := range all {
		byName[e.Name] = e
	}
	got := byName["lunch"]
	if got.OriginalAmount != -50000 || got.OriginalCurrency != "krw" || got.ExchangeRate != 0.0011234 || got.Amount != -56.17 {
		t.Errorf("foreign fields lost: %+v", got)
	}
	if p := byName["plain"]; p.OriginalCurrency != "" || p.OriginalAmount != 0 || p.ExchangeRate != 0 {
		t.Errorf("plain expense should have no foreign fields: %+v", p)
	}

	// editing to base currency clears the fields
	got.OriginalAmount, got.OriginalCurrency, got.ExchangeRate = 0, "", 0
	if err := s.UpdateExpense(got.ID, got); err != nil {
		t.Fatal(err)
	}
	if e, _ := s.GetExpense(got.ID); e.OriginalCurrency != "" || e.ExchangeRate != 0 {
		t.Errorf("fields not cleared on update: %+v", e)
	}
}
