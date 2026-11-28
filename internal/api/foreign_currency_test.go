package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/tanq16/expenseowl/internal/storage"
)

type fakeFX struct {
	rate    float64
	err     error
	gotDay  time.Time
	gotFrom string
	gotTo   string
}

func (f *fakeFX) Rate(_ context.Context, from, to string, day time.Time) (float64, string, error) {
	f.gotFrom, f.gotTo, f.gotDay = from, to, day
	return f.rate, day.Format("2006-01-02"), f.err
}

// fxStorage records saved expenses and uses AUD as the base currency
type fxStorage struct {
	mockStorage
	added   []storage.Expense
	updated []storage.Expense
}

func (s *fxStorage) GetCurrency() (string, error) { return "aud", nil }
func (s *fxStorage) AddExpense(e storage.Expense) error {
	s.added = append(s.added, e)
	return nil
}
func (s *fxStorage) UpdateExpense(_ string, e storage.Expense) error {
	s.updated = append(s.updated, e)
	return nil
}

func newFXHandler(rate float64, err error) (*Handler, *fxStorage, *fakeFX) {
	st := &fxStorage{}
	conv := &fakeFX{rate: rate, err: err}
	return &Handler{storage: st, fx: conv}, st, conv
}

func putExpense(h http.HandlerFunc, url, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPut, url, strings.NewReader(body))
	w := httptest.NewRecorder()
	h(w, req)
	return w
}

func TestAddExpense_ConvertsForeignCurrency(t *testing.T) {
	h, st, conv := newFXHandler(0.0011234, nil)
	w := putExpense(h.AddExpense, "/expense", `{"name":"lunch","category":"Food","amount":-50000,
		"originalAmount":-50000,"originalCurrency":"KRW","rateDate":"2026-11-29","date":"2026-11-28T14:00:00Z"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	e := st.added[0]
	if e.Amount != -56.17 || e.Currency != "aud" {
		t.Errorf("amount/currency = %v %s, want -56.17 aud", e.Amount, e.Currency)
	}
	if e.OriginalAmount != -50000 || e.OriginalCurrency != "krw" || e.ExchangeRate != 0.0011234 {
		t.Errorf("original fields not recorded: %+v", e)
	}
	// the user's local date is used for the rate, not the UTC date of Date (Nov 28)
	if conv.gotDay.Format("2006-01-02") != "2026-11-29" || conv.gotFrom != "krw" || conv.gotTo != "aud" {
		t.Errorf("rate lookup: %s->%s on %v", conv.gotFrom, conv.gotTo, conv.gotDay)
	}
}

func TestAddExpense_BaseCurrencyClearsOriginalFields(t *testing.T) {
	h, st, _ := newFXHandler(0, errors.New("must not be called"))
	w := putExpense(h.AddExpense, "/expense", `{"name":"x","category":"Food","amount":-12.5,
		"originalAmount":-99,"originalCurrency":"aud","exchangeRate":3,"date":"2026-11-28T14:00:00Z"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	e := st.added[0]
	if e.Amount != -12.5 || e.OriginalCurrency != "" || e.OriginalAmount != 0 || e.ExchangeRate != 0 {
		t.Errorf("unexpected: %+v", e)
	}
}

func TestAddExpense_RateServiceDownIsNotSaved(t *testing.T) {
	h, st, _ := newFXHandler(0, errors.New("timeout"))
	w := putExpense(h.AddExpense, "/expense", `{"name":"x","category":"Food","amount":-1,
		"originalAmount":-1000,"originalCurrency":"krw","date":"2026-11-28T14:00:00Z"}`)
	if w.Code != http.StatusBadGateway || len(st.added) != 0 {
		t.Errorf("status %d, saved %d; want 502 and nothing saved", w.Code, len(st.added))
	}
}

func TestAddExpense_ForeignCurrencyValidation(t *testing.T) {
	cases := map[string]string{
		"unsupported currency": `{"name":"x","category":"Food","amount":-1,"originalAmount":-1,"originalCurrency":"vnd","date":"2026-11-28T00:00:00Z"}`,
		"missing amount":       `{"name":"x","category":"Food","amount":-1,"originalCurrency":"krw","date":"2026-11-28T00:00:00Z"}`,
		"bad rate date":        `{"name":"x","category":"Food","amount":-1,"originalAmount":-1,"originalCurrency":"krw","rateDate":"29/11/2026","date":"2026-11-28T00:00:00Z"}`,
		"rounds to zero":       `{"name":"x","category":"Food","amount":-1,"originalAmount":-1,"originalCurrency":"krw","date":"2026-11-28T00:00:00Z"}`,
	}
	for name, body := range cases {
		h, st, _ := newFXHandler(0.0011234, nil)
		w := putExpense(h.AddExpense, "/expense", body)
		if w.Code != http.StatusBadRequest || len(st.added) != 0 {
			t.Errorf("%s: status %d, saved %d; want 400 and nothing saved", name, w.Code, len(st.added))
		}
	}
}

func TestEditExpense_ReconvertsForeignCurrency(t *testing.T) {
	h, st, _ := newFXHandler(0.0011, nil)
	w := putExpense(h.EditExpense, "/expense/edit?id=abc", `{"name":"x","category":"Food","amount":-1,
		"originalAmount":-100000,"originalCurrency":"krw","rateDate":"2026-11-20","date":"2026-11-20T00:00:00Z"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	if e := st.updated[0]; e.Amount != -110 || e.OriginalAmount != -100000 {
		t.Errorf("unexpected: %+v", e)
	}
}

func TestGetExchangeRateAndCurrencies(t *testing.T) {
	h, _, _ := newFXHandler(0.0011234, nil)

	w := httptest.NewRecorder()
	h.GetExchangeRate(w, httptest.NewRequest(http.MethodGet, "/fx/rate?from=krw&date=2026-11-29", nil))
	var rate map[string]any
	json.NewDecoder(w.Body).Decode(&rate)
	if w.Code != http.StatusOK || rate["rate"] != 0.0011234 || rate["to"] != "aud" {
		t.Errorf("rate: %d %v", w.Code, rate)
	}

	currencies := func() string {
		w := httptest.NewRecorder()
		h.GetExchangeCurrencies(w, httptest.NewRequest(http.MethodGet, "/fx/currencies", nil))
		var list []string
		json.NewDecoder(w.Body).Decode(&list)
		return strings.Join(list, ",")
	}
	// default order; base currency (aud) excluded
	if got := currencies(); got != "krw,usd,jpy,sgd,cny,nzd" {
		t.Errorf("default currencies: %s", got)
	}
	// override; unsupported (vnd), base (aud) and duplicates dropped
	t.Setenv("FX_CURRENCIES", " EUR, krw ,vnd,aud,eur")
	if got := currencies(); got != "eur,krw" {
		t.Errorf("FX_CURRENCIES override: %s", got)
	}
}
