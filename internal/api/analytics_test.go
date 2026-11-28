package api

import (
	"testing"
	"time"

	"github.com/tanq16/expenseowl/internal/storage"
)

func utc(y int, m time.Month, d int) time.Time {
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// An expense exactly on the next period's start must be counted only once (bug #1).
func TestMonthlyTrend_BoundaryNotDoubleCounted(t *testing.T) {
	expenses := []storage.Expense{
		{Name: "boundary", Category: "Food", Amount: -100, Date: utc(2026, 2, 1)},
	}
	trend := calculateMonthlyTrendAt(expenses, 1, 2, utc(2026, 2, 15))
	if len(trend) != 2 {
		t.Fatalf("expected 2 months, got %d", len(trend))
	}
	if trend[0].Month != "Jan 2026" || trend[0].TotalExpenses != 0 {
		t.Errorf("Jan should not include Feb 1 expense: %+v", trend[0])
	}
	if trend[1].Month != "Feb 2026" || trend[1].TotalExpenses != 100 {
		t.Errorf("Feb should include Feb 1 expense: %+v", trend[1])
	}
}

// On month-end days, months must not repeat or be skipped (bug #2).
func TestMonthlyTrend_MonthEndNoDuplicateMonths(t *testing.T) {
	trend := calculateMonthlyTrendAt(nil, 1, 3, utc(2026, 3, 31))
	want := []string{"Jan 2026", "Feb 2026", "Mar 2026"}
	for i, w := range want {
		if trend[i].Month != w {
			t.Errorf("month %d: got %s, want %s", i, trend[i].Month, w)
		}
	}
}

// Start date 31 must clamp to the last day of short months (bug #2).
func TestPeriodBounds_StartDateClamped(t *testing.T) {
	start, end := periodBounds(2026, time.February, 31)
	if !start.Equal(utc(2026, 2, 28)) || !end.Equal(utc(2026, 3, 31)) {
		t.Errorf("Feb period with startDate 31: got [%v, %v)", start, end)
	}
	y, m := currentPeriodAnchor(utc(2026, 2, 28), 31)
	if y != 2026 || m != time.February {
		t.Errorf("Feb 28 with startDate 31 should be in Feb period, got %d-%v", y, m)
	}
	y, m = currentPeriodAnchor(utc(2026, 3, 30), 31)
	if y != 2026 || m != time.February {
		t.Errorf("Mar 30 with startDate 31 should be in Feb period, got %d-%v", y, m)
	}
}

func TestMonthlyTrend_YearRollover(t *testing.T) {
	trend := calculateMonthlyTrendAt(nil, 1, 3, utc(2026, 1, 10))
	want := []string{"Nov 2025", "Dec 2025", "Jan 2026"}
	for i, w := range want {
		if trend[i].Month != w {
			t.Errorf("month %d: got %s, want %s", i, trend[i].Month, w)
		}
	}
}
