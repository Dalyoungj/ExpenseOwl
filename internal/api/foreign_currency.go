package api

import (
	"fmt"
	"log"
	"math"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/tanq16/expenseowl/internal/fx"
	"github.com/tanq16/expenseowl/internal/storage"
)

// expenseRequest is the body for adding/editing an expense. To enter an expense
// in a foreign currency, set originalAmount and originalCurrency; the server
// converts it into the base currency using the rate for rateDate.
type expenseRequest struct {
	storage.Expense
	// RateDate is the expense date as the user entered it (YYYY-MM-DD, local date).
	// It's only used to pick the exchange rate; defaults to the UTC date of Date.
	RateDate string `json:"rateDate,omitempty"`
}

// applyForeignCurrency converts an expense entered in a foreign currency into the
// base currency, recording the original amount, currency and rate. Expenses in the
// base currency get their original_* fields cleared. Returns an HTTP status on error.
func (h *Handler) applyForeignCurrency(r *http.Request, e *storage.Expense, rateDate string) (int, error) {
	original := strings.ToLower(strings.TrimSpace(e.OriginalCurrency))
	base, err := h.storage.GetCurrency()
	if err != nil {
		return http.StatusInternalServerError, fmt.Errorf("failed to get base currency")
	}
	base = strings.ToLower(base)

	if original == "" || original == base {
		e.OriginalAmount, e.OriginalCurrency, e.ExchangeRate = 0, "", 0
		return 0, nil
	}
	if !fx.IsSupported(original) || !fx.IsSupported(base) {
		return http.StatusBadRequest, fmt.Errorf("conversion from %s to %s is not supported", strings.ToUpper(original), strings.ToUpper(base))
	}
	if e.OriginalAmount == 0 || math.IsNaN(e.OriginalAmount) || math.IsInf(e.OriginalAmount, 0) {
		return http.StatusBadRequest, fmt.Errorf("expense 'originalAmount' is required for foreign currency expenses")
	}

	day, err := rateDay(rateDate, e.Date)
	if err != nil {
		return http.StatusBadRequest, err
	}
	rate, rateDateUsed, err := h.fx.Rate(r.Context(), original, base, day)
	if err != nil {
		log.Printf("API ERROR: Failed to get exchange rate %s->%s for %s: %v\n", original, base, day.Format("2006-01-02"), err)
		return http.StatusBadGateway, fmt.Errorf("could not get the %s to %s exchange rate, please try again later", strings.ToUpper(original), strings.ToUpper(base))
	}

	e.OriginalCurrency = original
	e.ExchangeRate = rate
	e.Amount = math.Round(e.OriginalAmount*rate*100) / 100
	e.Currency = base
	if e.Amount == 0 {
		return http.StatusBadRequest, fmt.Errorf("converted amount rounds to 0 %s", strings.ToUpper(base))
	}
	log.Printf("Converted %.2f %s to %.2f %s (rate %g from %s)\n", e.OriginalAmount, original, e.Amount, base, rate, rateDateUsed)
	return 0, nil
}

func rateDay(rateDate string, fallback time.Time) (time.Time, error) {
	if rateDate != "" {
		day, err := time.Parse("2006-01-02", rateDate)
		if err != nil {
			return time.Time{}, fmt.Errorf("invalid 'rateDate', expected YYYY-MM-DD")
		}
		return day, nil
	}
	if fallback.IsZero() {
		return time.Now().UTC(), nil
	}
	return fallback.UTC(), nil
}

// GetExchangeRate returns the rate from ?from= into the base currency for ?date=
// (YYYY-MM-DD, default today), used by the UI to preview conversions.
func (h *Handler) GetExchangeRate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, ErrorResponse{Error: "Method not allowed"})
		return
	}
	from := strings.ToLower(r.URL.Query().Get("from"))
	base, err := h.storage.GetCurrency()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, ErrorResponse{Error: "Failed to get base currency"})
		return
	}
	base = strings.ToLower(base)
	if !fx.IsSupported(from) || !fx.IsSupported(base) {
		writeJSON(w, http.StatusBadRequest, ErrorResponse{Error: "unsupported currency"})
		return
	}
	day, err := rateDay(r.URL.Query().Get("date"), time.Time{})
	if err != nil {
		writeJSON(w, http.StatusBadRequest, ErrorResponse{Error: err.Error()})
		return
	}
	rate, rateDate, err := h.fx.Rate(r.Context(), from, base, day)
	if err != nil {
		log.Printf("API ERROR: Failed to get exchange rate %s->%s: %v\n", from, base, err)
		writeJSON(w, http.StatusBadGateway, ErrorResponse{Error: "Could not get exchange rate"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"from": from, "to": base, "rate": rate, "rateDate": rateDate})
}

// defaultEntryCurrencies are the foreign currencies offered in the expense form,
// in display order. Override with FX_CURRENCIES (comma-separated, e.g. "krw,usd,jpy").
var defaultEntryCurrencies = []string{"krw", "usd", "jpy", "sgd", "cny", "nzd"}

func entryCurrencies() []string {
	env := strings.TrimSpace(os.Getenv("FX_CURRENCIES"))
	if env == "" {
		return defaultEntryCurrencies
	}
	var list []string
	for _, c := range strings.Split(env, ",") {
		if c = strings.ToLower(strings.TrimSpace(c)); c != "" {
			list = append(list, c)
		}
	}
	return list
}

// GetExchangeCurrencies lists the foreign currencies offered in the expense form,
// in display order (the base currency is listed first by the UI). Empty if the
// base currency itself has no exchange rates. Other supported currencies are still
// accepted by the API (e.g. for imports), just not offered in the form.
func (h *Handler) GetExchangeCurrencies(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, ErrorResponse{Error: "Method not allowed"})
		return
	}
	base, err := h.storage.GetCurrency()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, ErrorResponse{Error: "Failed to get base currency"})
		return
	}
	base = strings.ToLower(base)
	currencies := []string{}
	if fx.IsSupported(base) {
		for _, c := range entryCurrencies() {
			if c != base && fx.IsSupported(c) && slices.Contains(storage.SupportedCurrencies, c) && !slices.Contains(currencies, c) {
				currencies = append(currencies, c)
			}
		}
	}
	writeJSON(w, http.StatusOK, currencies)
}
