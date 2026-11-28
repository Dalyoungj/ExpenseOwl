package api

import (
	"log"
	"net/http"
	"time"

	"github.com/tanq16/expenseowl/internal/storage"
)

// TRMNLResponse represents the data structure for TRMNL polling
type TRMNLResponse struct {
	Month          string              `json:"month"`           // e.g., "January 2026"
	TotalIncome    float64             `json:"total_income"`    // positive amounts
	TotalExpenses  float64             `json:"total_expenses"`  // negative amounts (absolute value)
	Balance        float64             `json:"balance"`         // income - expenses
	Currency       string              `json:"currency"`        // e.g., "usd"
	TopCategories  []CategorySummary   `json:"top_categories"`  // top 5 expense categories
	AllCategories  []CategorySummary   `json:"all_categories"`  // all categories with amounts and percentages
	MonthlyTrend   []MonthlyData       `json:"monthly_trend"`   // last 12 months trend
	LastUpdated    string              `json:"last_updated"`    // ISO timestamp
}

type CategorySummary struct {
	Name       string  `json:"name"`
	Amount     float64 `json:"amount"`     // absolute value
	Percentage float64 `json:"percentage"` // percentage of total expenses
}

type MonthlyData struct {
	Month         string  `json:"month"`          // e.g., "2026-01" or "Jan 2026"
	TotalIncome   float64 `json:"total_income"`   // income for the month
	TotalExpenses float64 `json:"total_expenses"` // expenses for the month
	Balance       float64 `json:"balance"`        // net balance
}

// GetTRMNLData returns current month's expense summary for TRMNL polling
func (h *Handler) GetTRMNLData(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, ErrorResponse{Error: "Method not allowed"})
		return
	}

	// Get all expenses
	expenses, err := h.storage.GetAllExpenses()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, ErrorResponse{Error: "Failed to retrieve expenses"})
		log.Printf("API ERROR: Failed to retrieve expenses for TRMNL: %v\n", err)
		return
	}

	// Get currency
	currency, err := h.storage.GetCurrency()
	if err != nil {
		currency = "usd" // default fallback
	}

	// Get start date
	startDate, err := h.storage.GetStartDate()
	if err != nil {
		startDate = 1 // default fallback
	}

	// Calculate current month range based on start date
	now := time.Now()
	year, month := currentPeriodAnchor(now, startDate)
	monthStart, monthEnd := periodBounds(year, month, startDate)

	// Calculate totals and category breakdown for current month
	var totalIncome, totalExpenses float64
	categoryTotals := make(map[string]float64)

	for _, expense := range expenses {
		// Check if expense is in current period [monthStart, monthEnd)
		if !inPeriod(expense.Date, monthStart, monthEnd) {
			continue
		}

		if expense.Amount >= 0 {
			// Income
			totalIncome += expense.Amount
		} else {
			// Expense
			absAmount := -expense.Amount
			totalExpenses += absAmount
			categoryTotals[expense.Category] += absAmount
		}
	}

	// Get top 5 categories by spending
	topCategories := getTopCategories(categoryTotals, totalExpenses, 5)

	// Get all categories sorted by amount
	allCategories := getTopCategories(categoryTotals, totalExpenses, len(categoryTotals))

	// Calculate last 12 months trend
	monthlyTrend := calculateMonthlyTrend(expenses, startDate, 12)

	response := TRMNLResponse{
		Month:         monthStart.Format("January 2006"),
		TotalIncome:   totalIncome,
		TotalExpenses: totalExpenses,
		Balance:       totalIncome - totalExpenses,
		Currency:      currency,
		TopCategories: topCategories,
		AllCategories: allCategories,
		MonthlyTrend:  monthlyTrend,
		LastUpdated:   time.Now().UTC().Format(time.RFC3339),
	}

	writeJSON(w, http.StatusOK, response)
	log.Println("HTTP: Served TRMNL data")
}

// getTopCategories returns top N categories sorted by amount with percentages
func getTopCategories(categoryTotals map[string]float64, totalExpenses float64, limit int) []CategorySummary {
	// Convert map to slice
	categories := make([]CategorySummary, 0, len(categoryTotals))
	for name, amount := range categoryTotals {
		percentage := 0.0
		if totalExpenses > 0 {
			percentage = (amount / totalExpenses) * 100
		}
		categories = append(categories, CategorySummary{
			Name:       name,
			Amount:     amount,
			Percentage: percentage,
		})
	}

	// Simple bubble sort (good enough for small datasets)
	for i := 0; i < len(categories); i++ {
		for j := i + 1; j < len(categories); j++ {
			if categories[j].Amount > categories[i].Amount {
				categories[i], categories[j] = categories[j], categories[i]
			}
		}
	}

	// Return top N
	if len(categories) > limit {
		return categories[:limit]
	}
	return categories
}

// calculateMonthlyTrend calculates income, expenses, and balance for the last N months
func calculateMonthlyTrend(expenses []storage.Expense, startDate int, months int) []MonthlyData {
	return calculateMonthlyTrendAt(expenses, startDate, months, time.Now())
}

// calculateMonthlyTrendAt is calculateMonthlyTrend with an explicit "now" (for testing)
func calculateMonthlyTrendAt(expenses []storage.Expense, startDate int, months int, now time.Time) []MonthlyData {
	trend := make([]MonthlyData, 0, months)
	curYear, curMonth := currentPeriodAnchor(now, startDate)

	// Calculate for each of the last N periods, stepping by calendar month
	// (not now.AddDate, which overflows on the 29th-31st, e.g. Mar 31 - 1 month = Mar 3)
	for i := months - 1; i >= 0; i-- {
		monthStart, monthEnd := periodBounds(curYear, curMonth-time.Month(i), startDate)

		// Calculate totals for this month
		var income, expenseTotal float64
		for _, expense := range expenses {
			if !inPeriod(expense.Date, monthStart, monthEnd) {
				continue
			}

			if expense.Amount >= 0 {
				income += expense.Amount
			} else {
				expenseTotal += -expense.Amount
			}
		}

		trend = append(trend, MonthlyData{
			Month:         monthStart.Format("Jan 2006"),
			TotalIncome:   income,
			TotalExpenses: expenseTotal,
			Balance:       income - expenseTotal,
		})
	}

	return trend
}

// filterExpensesByCategories filters expenses to only include specified categories
func filterExpensesByCategories(expenses []storage.Expense, categories []string) []storage.Expense {
	if len(categories) == 0 {
		return expenses
	}

	// Create a set for O(1) lookup
	categorySet := make(map[string]bool)
	for _, cat := range categories {
		categorySet[cat] = true
	}

	// Filter expenses
	filtered := make([]storage.Expense, 0)
	for _, exp := range expenses {
		if categorySet[exp.Category] {
			filtered = append(filtered, exp)
		}
	}

	return filtered
}

// dayInMonth returns the given day of (year, month) at 00:00 UTC, clamped to the
// last day of that month (e.g. day 31 in February -> Feb 28/29).
// month may be out of range (0, -1, 13, ...); it is normalized like time.Date.
func dayInMonth(year int, month time.Month, day int) time.Time {
	first := time.Date(year, month, 1, 0, 0, 0, 0, time.UTC)
	lastDay := first.AddDate(0, 1, -1).Day()
	if day > lastDay {
		day = lastDay
	}
	if day < 1 {
		day = 1
	}
	return time.Date(first.Year(), first.Month(), day, 0, 0, 0, 0, time.UTC)
}

// periodBounds returns the [start, end) range of the budgeting period that
// begins in (year, month) on startDate.
func periodBounds(year int, month time.Month, startDate int) (time.Time, time.Time) {
	return dayInMonth(year, month, startDate), dayInMonth(year, month+1, startDate)
}

// currentPeriodAnchor returns the (year, month) in which the period containing now begins.
func currentPeriodAnchor(now time.Time, startDate int) (int, time.Month) {
	year, month := now.Year(), now.Month()
	if now.Day() < dayInMonth(year, month, startDate).Day() {
		prev := time.Date(year, month-1, 1, 0, 0, 0, 0, time.UTC)
		return prev.Year(), prev.Month()
	}
	return year, month
}

// inPeriod reports whether t falls in [start, end)
func inPeriod(t, start, end time.Time) bool {
	return !t.Before(start) && t.Before(end)
}
