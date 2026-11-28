// Package fx provides currency exchange rates for converting expenses entered
// in a foreign currency into the configured base currency.
package fx

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

// Converter returns the exchange rate to convert 1 unit of `from` into `to`
// on the given day, along with the date the rate was published for
// (rates are only published on business days, so this may be earlier than day).
type Converter interface {
	Rate(ctx context.Context, from, to string, day time.Time) (rate float64, rateDate string, err error)
}

// Supported lists the currencies (lowercase) for which rates are available.
// These are the app's supported currencies that the ECB publishes reference rates for.
var Supported = []string{
	"usd", "eur", "gbp", "jpy", "cny", "krw", "inr", "brl", "zar", "aud",
	"cad", "chf", "hkd", "sgd", "thb", "try", "mxn", "php", "pln", "sek",
	"nzd", "dkk", "idr", "ils", "myr",
}

// IsSupported reports whether rates are available for the currency.
func IsSupported(currency string) bool {
	currency = strings.ToLower(currency)
	for _, c := range Supported {
		if c == currency {
			return true
		}
	}
	return false
}

const defaultBaseURL = "https://api.frankfurter.dev/v1"

// latestTTL is how long rates for today/future dates are cached; historical
// rates never change and are cached for the lifetime of the process.
const latestTTL = time.Hour

// Frankfurter fetches ECB reference rates from the Frankfurter API
// (https://frankfurter.dev). No API key is required.
type Frankfurter struct {
	BaseURL string
	Client  *http.Client
	now     func() time.Time

	mu    sync.Mutex
	cache map[string]cachedRate
}

type cachedRate struct {
	rate     float64
	rateDate string
	expires  time.Time // zero = never expires
}

// NewFrankfurter creates a converter. The API base URL can be overridden with
// FX_API_URL (e.g. a self-hosted Frankfurter instance).
func NewFrankfurter() *Frankfurter {
	baseURL := os.Getenv("FX_API_URL")
	if baseURL == "" {
		baseURL = defaultBaseURL
	}
	return &Frankfurter{
		BaseURL: strings.TrimRight(baseURL, "/"),
		Client:  &http.Client{Timeout: 10 * time.Second},
		now:     time.Now,
		cache:   map[string]cachedRate{},
	}
}

func (f *Frankfurter) Rate(ctx context.Context, from, to string, day time.Time) (float64, string, error) {
	from, to = strings.ToUpper(from), strings.ToUpper(to)
	if from == to {
		return 1, day.Format("2006-01-02"), nil
	}
	if !IsSupported(from) || !IsSupported(to) {
		return 0, "", fmt.Errorf("exchange rates are not available for %s to %s", from, to)
	}

	now := f.now().UTC()
	today := now.Format("2006-01-02")
	date := day.Format("2006-01-02")
	path, expires := date, time.Time{}
	if date >= today {
		// today's rate may not be published yet, and future rates don't exist
		path, expires = "latest", now.Add(latestTTL)
	}

	key := from + "|" + to + "|" + path
	f.mu.Lock()
	if c, ok := f.cache[key]; ok && (c.expires.IsZero() || now.Before(c.expires)) {
		f.mu.Unlock()
		return c.rate, c.rateDate, nil
	}
	f.mu.Unlock()

	url := fmt.Sprintf("%s/%s?from=%s&to=%s", f.BaseURL, path, from, to)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, "", err
	}
	resp, err := f.Client.Do(req)
	if err != nil {
		return 0, "", fmt.Errorf("failed to fetch exchange rate: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, "", fmt.Errorf("exchange rate service returned status %d", resp.StatusCode)
	}
	var body struct {
		Date  string             `json:"date"`
		Rates map[string]float64 `json:"rates"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return 0, "", fmt.Errorf("invalid exchange rate response: %v", err)
	}
	rate, ok := body.Rates[to]
	if !ok || rate <= 0 {
		return 0, "", fmt.Errorf("exchange rate for %s to %s not found", from, to)
	}

	f.mu.Lock()
	f.cache[key] = cachedRate{rate: rate, rateDate: body.Date, expires: expires}
	f.mu.Unlock()
	return rate, body.Date, nil
}
