package fx

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func newTestServer(t *testing.T, calls *int32) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(calls, 1)
		if r.URL.Query().Get("from") != "KRW" || r.URL.Query().Get("to") != "AUD" {
			http.Error(w, "bad pair", http.StatusBadRequest)
			return
		}
		switch r.URL.Path {
		case "/2026-11-29": // Sunday -> previous business day
			w.Write([]byte(`{"amount":1.0,"base":"KRW","date":"2026-11-27","rates":{"AUD":0.0011234}}`))
		case "/latest":
			w.Write([]byte(`{"amount":1.0,"base":"KRW","date":"2026-12-01","rates":{"AUD":0.00115}}`))
		default:
			http.NotFound(w, r)
		}
	}))
}

func newTestConverter(srv *httptest.Server, now time.Time) *Frankfurter {
	f := NewFrankfurter()
	f.BaseURL = srv.URL
	f.now = func() time.Time { return now }
	return f
}

func TestFrankfurter_HistoricalRateIsCached(t *testing.T) {
	var calls int32
	srv := newTestServer(t, &calls)
	defer srv.Close()
	f := newTestConverter(srv, time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC))

	for i := 0; i < 3; i++ {
		rate, rateDate, err := f.Rate(context.Background(), "krw", "aud", time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC))
		if err != nil {
			t.Fatal(err)
		}
		if rate != 0.0011234 || rateDate != "2026-11-27" {
			t.Errorf("got %v %s", rate, rateDate)
		}
	}
	if calls != 1 {
		t.Errorf("expected 1 upstream call, got %d", calls)
	}
}

func TestFrankfurter_TodayAndFutureUseLatest(t *testing.T) {
	var calls int32
	srv := newTestServer(t, &calls)
	defer srv.Close()
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	f := newTestConverter(srv, now)

	for _, day := range []time.Time{now, now.AddDate(0, 0, 5)} {
		rate, _, err := f.Rate(context.Background(), "KRW", "AUD", day)
		if err != nil || rate != 0.00115 {
			t.Errorf("day %v: got %v, %v", day, rate, err)
		}
	}
	if calls != 1 {
		t.Errorf("latest should be cached, got %d calls", calls)
	}
	// cache expires after the TTL
	f.now = func() time.Time { return now.Add(latestTTL + time.Minute) }
	if _, _, err := f.Rate(context.Background(), "KRW", "AUD", now); err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Errorf("expected refetch after TTL, got %d calls", calls)
	}
}

func TestFrankfurter_SameCurrencyAndUnsupported(t *testing.T) {
	f := NewFrankfurter()
	f.BaseURL = "http://invalid.invalid" // must not be called
	if rate, _, err := f.Rate(context.Background(), "aud", "AUD", time.Now()); err != nil || rate != 1 {
		t.Errorf("same currency: %v %v", rate, err)
	}
	if _, _, err := f.Rate(context.Background(), "vnd", "aud", time.Now()); err == nil {
		t.Error("expected error for unsupported currency")
	}
}

func TestFrankfurter_UpstreamError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "down", http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	f := newTestConverter(srv, time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC))
	if _, _, err := f.Rate(context.Background(), "krw", "aud", time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)); err == nil {
		t.Error("expected error when upstream fails")
	}
}
