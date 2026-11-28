package storage

import (
	"testing"
	"time"
)

func utc(y int, m time.Month, d int) time.Time {
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// Monthly recurring expenses starting on the 31st must not drift (bug #3).
func TestGenerateRecurring_MonthlyMonthEndNoDrift(t *testing.T) {
	re := RecurringExpense{ID: "r", Name: "rent", Category: "Rent", Amount: -1, StartDate: utc(2026, 1, 31), Interval: "monthly", Occurrences: 4}
	got := generateExpensesFromRecurringAt(re, false, utc(2026, 1, 1))
	want := []time.Time{utc(2026, 1, 31), utc(2026, 2, 28), utc(2026, 3, 31), utc(2026, 4, 30)}
	if len(got) != len(want) {
		t.Fatalf("got %d expenses, want %d", len(got), len(want))
	}
	for i := range want {
		if !got[i].Date.Equal(want[i]) {
			t.Errorf("occurrence %d: got %v, want %v", i, got[i].Date, want[i])
		}
	}
}

func TestGenerateRecurring_YearlyLeapDay(t *testing.T) {
	re := RecurringExpense{ID: "r", Name: "x", Category: "c", Amount: -1, StartDate: utc(2028, 2, 29), Interval: "yearly", Occurrences: 2}
	got := generateExpensesFromRecurringAt(re, false, utc(2028, 1, 1))
	if !got[1].Date.Equal(utc(2029, 2, 28)) {
		t.Errorf("got %v, want 2029-02-28", got[1].Date)
	}
}

func TestGenerateRecurring_FromTodaySkipsPast(t *testing.T) {
	re := RecurringExpense{ID: "r", Name: "x", Category: "c", Amount: -1, StartDate: utc(2026, 1, 31), Interval: "monthly", Occurrences: 6}
	got := generateExpensesFromRecurringAt(re, true, utc(2026, 4, 1))
	if len(got) != 3 {
		t.Fatalf("got %d future expenses, want 3", len(got))
	}
	if !got[0].Date.Equal(utc(2026, 4, 30)) {
		t.Errorf("first future occurrence: got %v, want 2026-04-30", got[0].Date)
	}
}

func TestGenerateRecurring_WeeklyAndDaily(t *testing.T) {
	re := RecurringExpense{ID: "r", Name: "x", Category: "c", Amount: -1, StartDate: utc(2026, 1, 1), Interval: "weekly", Occurrences: 3}
	got := generateExpensesFromRecurringAt(re, false, utc(2026, 1, 1))
	if !got[2].Date.Equal(utc(2026, 1, 15)) {
		t.Errorf("weekly: got %v", got[2].Date)
	}
	re.Interval = "daily"
	got = generateExpensesFromRecurringAt(re, false, utc(2026, 1, 1))
	if !got[2].Date.Equal(utc(2026, 1, 3)) {
		t.Errorf("daily: got %v", got[2].Date)
	}
}

// Deleting from an empty JSON store must return an error, not panic (bug #4).
func TestJSONStore_RemoveExpenseFromEmptyStore(t *testing.T) {
	s, err := InitializeJsonStore(SystemConfig{StorageURL: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveExpense("missing"); err == nil {
		t.Error("expected not-found error")
	}
}

// Category names must be sanitized like other user-facing strings (XSS fix).
func TestValidate_SanitizesCategory(t *testing.T) {
	e := Expense{Name: "x", Category: `<img src=x onerror=alert(1)>Food`, Amount: -1, Date: utc(2026, 1, 1)}
	if err := e.Validate(); err != nil {
		t.Fatal(err)
	}
	if e.Category != "img src x onerror alert 1 Food" {
		t.Errorf("category not sanitized: %q", e.Category)
	}
	re := RecurringExpense{Name: "x", Category: "<script>", Amount: -1, StartDate: utc(2026, 1, 1), Interval: "monthly", Occurrences: 2}
	if err := re.Validate(); err != nil {
		t.Fatal(err)
	}
	if re.Category != "script" {
		t.Errorf("recurring category not sanitized: %q", re.Category)
	}
}

// The configured currency must be applied after a restart, not only after
// UpdateCurrency is called in the same process (bug #7).
func TestJSONStore_DefaultCurrencyLoadedOnStartup(t *testing.T) {
	dir := t.TempDir()
	s, err := InitializeJsonStore(SystemConfig{StorageURL: dir})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateCurrency("krw"); err != nil {
		t.Fatal(err)
	}

	// simulate a restart
	s, err = InitializeJsonStore(SystemConfig{StorageURL: dir})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AddExpense(Expense{Name: "x", Category: "Food", Amount: -1, Date: utc(2026, 1, 1)}); err != nil {
		t.Fatal(err)
	}
	expenses, _ := s.GetAllExpenses()
	if len(expenses) != 1 || expenses[0].Currency != "krw" {
		t.Errorf("want currency krw after restart, got %+v", expenses)
	}
}

func TestJSONStore_InvalidCurrencyKeepsDefault(t *testing.T) {
	s, err := InitializeJsonStore(SystemConfig{StorageURL: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateCurrency("xxx"); err == nil {
		t.Fatal("expected error for unsupported currency")
	}
	if got := s.defaultCurrency.get(); got != "usd" {
		t.Errorf("default currency changed to %q", got)
	}
}

// Concurrent reads/writes of the default currency must be race-free (bug #8).
// Run with: go test -race ./internal/storage/
func TestCurrencyDefault_Concurrent(t *testing.T) {
	var c currencyDefault
	done := make(chan struct{})
	for i := 0; i < 8; i++ {
		go func(i int) {
			defer func() { done <- struct{}{} }()
			for j := 0; j < 1000; j++ {
				if i%2 == 0 {
					c.set(SupportedCurrencies[j%len(SupportedCurrencies)])
				} else {
					_ = c.get()
				}
			}
		}(i)
	}
	for i := 0; i < 8; i++ {
		<-done
	}
}

func TestJSONStore_ForeignCurrencyRoundTrip(t *testing.T) {
	s, err := InitializeJsonStore(SystemConfig{StorageURL: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	in := Expense{Name: "lunch", Category: "Food", Amount: -56.17, Date: utc(2026, 11, 29),
		OriginalAmount: -50000, OriginalCurrency: "krw", ExchangeRate: 0.0011234}
	if err := s.AddExpense(in); err != nil {
		t.Fatal(err)
	}
	all, _ := s.GetAllExpenses()
	if all[0].OriginalAmount != -50000 || all[0].OriginalCurrency != "krw" || all[0].ExchangeRate != 0.0011234 {
		t.Errorf("foreign fields lost: %+v", all[0])
	}
}
