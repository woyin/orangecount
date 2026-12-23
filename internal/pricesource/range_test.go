// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package pricesource

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

func rangeQuoteDates(quotes []Quote) []string {
	dates := make([]string, 0, len(quotes))
	for _, quote := range quotes {
		dates = append(dates, quote.Date)
	}
	return dates
}

func rangeQuoteRates(quotes []Quote) []string {
	rates := make([]string, 0, len(quotes))
	for _, quote := range quotes {
		rates = append(rates, quote.Rate)
	}
	return rates
}

func TestValidateRangeRequest(t *testing.T) {
	normalized, err := ValidateRangeRequest(RangeRequest{
		Base:      " STOCKA_600519 ",
		Quote:     " CNY ",
		StartDate: " 2025-01-01 ",
		EndDate:   "2025-01-31",
	})
	if err != nil {
		t.Fatal(err)
	}
	if normalized.Base != "STOCKA_600519" || normalized.Quote != "CNY" || normalized.StartDate != "2025-01-01" || normalized.EndDate != "2025-01-31" {
		t.Fatalf("normalized=%+v", normalized)
	}
	if _, err := ValidateRangeRequest(RangeRequest{Base: "USD", Quote: "JPY", StartDate: "2025-02-01", EndDate: "2025-01-31"}); !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("start after end: err=%v", err)
	}
	cases := []RangeRequest{
		{Quote: "CNY", StartDate: "2025-01-01", EndDate: "2025-01-31"},
		{Base: "USD", StartDate: "2025-01-01", EndDate: "2025-01-31"},
		{Base: "USD", Quote: "JPY", StartDate: "2025-1-1", EndDate: "2025-01-31"},
		{Base: "USD", Quote: "JPY", StartDate: "2025-01-01", EndDate: "2025-13-01"},
	}
	for _, request := range cases {
		if _, err := ValidateRangeRequest(request); !errors.Is(err, ErrInvalidRequest) {
			t.Fatalf("request=%+v err=%v", request, err)
		}
	}
}

func TestSampleQuotesFrequencies(t *testing.T) {
	quotes := []Quote{
		{Base: "USD", Quote: "CNY", Date: "2024-02-01", Rate: "7.10"},
		{Base: "USD", Quote: "CNY", Date: "2024-01-08", Rate: "7.08"},
		{Base: "USD", Quote: "CNY", Date: "2024-01-05", Rate: "7.05"},
		{Base: "USD", Quote: "CNY", Date: "2024-01-05", Rate: "9.99"}, // duplicate date: first input wins
		{Base: "USD", Quote: "CNY", Date: "2024-01-02", Rate: "7.02"},
		{Base: "USD", Quote: "CNY", Date: "2024-01-31", Rate: "7.09"},
		{Base: "USD", Quote: "CNY", Date: "2024-02-29", Rate: "7.20"},
	}
	daily, err := SampleQuotes(quotes, "daily")
	if err != nil {
		t.Fatal(err)
	}
	wantDaily := []string{"2024-01-02", "2024-01-05", "2024-01-08", "2024-01-31", "2024-02-01", "2024-02-29"}
	if got := rangeQuoteDates(daily); strings.Join(got, ",") != strings.Join(wantDaily, ",") {
		t.Fatalf("daily dates=%v, want %v", got, wantDaily)
	}
	if daily[1].Rate != "7.05" {
		t.Fatalf("duplicate date kept rate %q, want 7.05", daily[1].Rate)
	}

	weekly, err := SampleQuotes(quotes, "weekly")
	if err != nil {
		t.Fatal(err)
	}
	// 2024-01-02/05 share ISO week 2024-W01, 2024-01-08 is W02,
	// 2024-01-31 and 2024-02-01 share W05, 2024-02-29 is W09.
	wantWeekly := []string{"2024-01-05", "2024-01-08", "2024-02-01", "2024-02-29"}
	if got := rangeQuoteDates(weekly); strings.Join(got, ",") != strings.Join(wantWeekly, ",") {
		t.Fatalf("weekly dates=%v, want %v", got, wantWeekly)
	}
	if got := rangeQuoteRates(weekly); strings.Join(got, ",") != "7.05,7.08,7.10,7.20" {
		t.Fatalf("weekly rates=%v", got)
	}

	monthly, err := SampleQuotes(quotes, "monthly")
	if err != nil {
		t.Fatal(err)
	}
	wantMonthly := []string{"2024-01-31", "2024-02-29"}
	if got := rangeQuoteDates(monthly); strings.Join(got, ",") != strings.Join(wantMonthly, ",") {
		t.Fatalf("monthly dates=%v, want %v", got, wantMonthly)
	}
	if got := rangeQuoteRates(monthly); strings.Join(got, ",") != "7.09,7.20" {
		t.Fatalf("monthly rates=%v", got)
	}
}

func TestSampleQuotesRejectsUnknownFrequency(t *testing.T) {
	quotes := []Quote{{Base: "USD", Quote: "CNY", Date: "2024-01-02", Rate: "7.02"}}
	for _, freq := range []string{"", "hourly", "quarterly", "year"} {
		if _, err := SampleQuotes(quotes, freq); !errors.Is(err, ErrInvalidRequest) {
			t.Fatalf("freq=%q err=%v", freq, err)
		}
	}
	if _, err := SampleQuotes([]Quote{{Base: "USD", Quote: "CNY", Date: "2024-13-02", Rate: "7.02"}}, "daily"); !errors.Is(err, ErrInvalidQuote) {
		t.Fatalf("invalid date err=%v", err)
	}
}

func TestTencentLookupRangeChunksAndSorts(t *testing.T) {
	rows := map[string]string{
		"2024-02-01": "10.00",
		"2024-03-01": "11.50",
		"2025-08-22": "20.00",
		"2025-09-01": "21.25",
	}
	var mu sync.Mutex
	var params []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		param := r.URL.Query().Get("param")
		mu.Lock()
		params = append(params, param)
		mu.Unlock()
		parts := strings.Split(param, ",")
		if len(parts) != 6 || parts[0] != "sh600519" || parts[1] != "day" || parts[4] != "640" {
			t.Errorf("param=%q", param)
			return
		}
		var body strings.Builder
		body.WriteString(`{"code":0,"msg":"","data":{"sh600519":{"day":[`)
		first := true
		dates := make([]string, 0, len(rows))
		for date := range rows {
			dates = append(dates, date)
		}
		sort.Strings(dates)
		for _, date := range dates {
			if date < parts[2] || date > parts[3] {
				continue
			}
			if !first {
				body.WriteString(",")
			}
			first = false
			fmt.Fprintf(&body, `["%s","0.00","%s","0.00","0.00","1"]`, date, rows[date])
		}
		body.WriteString(`]}}}`)
		_, _ = w.Write([]byte(body.String()))
	}))
	defer server.Close()

	source, err := NewTencent("tencent-range", server.URL, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	quotes, err := source.LookupRange(context.Background(), RangeRequest{
		Base:      "STOCKA_600519",
		Quote:     "CNY",
		StartDate: "2024-01-01",
		EndDate:   "2025-12-31",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(params) != 2 {
		t.Fatalf("chunks=%d params=%v", len(params), params)
	}
	if params[0] != "sh600519,day,2024-01-01,2025-08-22,640," || params[1] != "sh600519,day,2025-08-23,2025-12-31,640," {
		t.Fatalf("params=%v", params)
	}
	wantDates := []string{"2024-02-01", "2024-03-01", "2025-08-22", "2025-09-01"}
	if got := rangeQuoteDates(quotes); strings.Join(got, ",") != strings.Join(wantDates, ",") {
		t.Fatalf("dates=%v, want %v", got, wantDates)
	}
	if got := rangeQuoteRates(quotes); strings.Join(got, ",") != "10.00,11.50,20.00,21.25" {
		t.Fatalf("rates=%v", got)
	}
	for _, quote := range quotes {
		if quote.Base != "STOCKA_600519" || quote.Quote != "CNY" {
			t.Fatalf("quote=%+v", quote)
		}
	}
}

func TestTencentLookupRangeEmptyAndInvalid(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		_, _ = w.Write([]byte(`{"code":0,"msg":"","data":{}}`))
	}))
	defer server.Close()

	source, err := NewTencent("tencent-range", server.URL, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := source.LookupRange(context.Background(), RangeRequest{Base: "STOCKA_600519", Quote: "CNY", StartDate: "2025-01-01", EndDate: "2025-01-31"}); !errors.Is(err, ErrNoQuote) {
		t.Fatalf("empty range err=%v", err)
	}
	before := requests
	if _, err := source.LookupRange(context.Background(), RangeRequest{Base: "STOCKA_600519", Quote: "CNY", StartDate: "2025-02-01", EndDate: "2025-01-31"}); !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("invalid range err=%v", err)
	}
	if requests != before {
		t.Fatalf("invalid request reached upstream: %d -> %d", before, requests)
	}
	if _, err := source.LookupRange(context.Background(), RangeRequest{Base: "NOPE", Quote: "CNY", StartDate: "2025-01-01", EndDate: "2025-01-31"}); !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("unmapped base err=%v", err)
	}
}

func TestEastmoneyLookupRangePaginates(t *testing.T) {
	const total = 250
	start := time.Date(2025, 6, 30, 0, 0, 0, 0, time.UTC)
	all := make([]eastmoneyNAV, 0, total)
	for index := 0; index < total; index++ {
		all = append(all, eastmoneyNAV{
			FSRQ: start.AddDate(0, 0, -index).Format("2006-01-02"),
			DWJZ: fmt.Sprintf("1.%04d", index),
		})
	}
	var mu sync.Mutex
	var pages []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		if query.Get("fundCode") != "110022" || query.Get("pageSize") != "200" || query.Get("startDate") != "2024-10-01" || query.Get("endDate") != "2025-06-30" {
			t.Errorf("query=%s", r.URL.RawQuery)
			return
		}
		pageIndex := query.Get("pageIndex")
		mu.Lock()
		pages = append(pages, pageIndex)
		mu.Unlock()
		offset := 0
		switch pageIndex {
		case "1":
			offset = 0
		case "2":
			offset = 200
		default:
			t.Errorf("unexpected pageIndex=%q", pageIndex)
			return
		}
		end := offset + 200
		if end > total {
			end = total
		}
		var list strings.Builder
		for index := offset; index < end; index++ {
			if index > offset {
				list.WriteString(",")
			}
			fmt.Fprintf(&list, `{"FSRQ":%q,"DWJZ":%q}`, all[index].FSRQ, all[index].DWJZ)
		}
		fmt.Fprintf(w, `{"Data":{"LSJZList":[%s],"FundType":"002","TotalCount":%d},"ErrCode":0,"ErrMsg":null}`, list.String(), total)
	}))
	defer server.Close()

	source, err := NewEastmoneyFund("eastmoney-range", server.URL, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	quotes, err := source.LookupRange(context.Background(), RangeRequest{
		Base:      "FUND_110022",
		Quote:     "CNY",
		StartDate: "2024-10-01",
		EndDate:   "2025-06-30",
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(pages, ",") != "1,2" {
		t.Fatalf("pages=%v", pages)
	}
	want := make([]eastmoneyNAV, 0, total)
	for _, row := range all {
		if row.FSRQ >= "2024-10-01" && row.FSRQ <= "2025-06-30" {
			want = append(want, row)
		}
	}
	sort.Slice(want, func(i, j int) bool { return want[i].FSRQ < want[j].FSRQ })
	if len(quotes) != len(want) {
		t.Fatalf("quotes=%d, want %d", len(quotes), len(want))
	}
	for index, quote := range quotes {
		if quote.Date != want[index].FSRQ || quote.Rate != want[index].DWJZ || quote.Base != "FUND_110022" || quote.Quote != "CNY" {
			t.Fatalf("quote[%d]=%+v, want %s=%s", index, quote, want[index].FSRQ, want[index].DWJZ)
		}
	}
	if _, err := source.LookupRange(context.Background(), RangeRequest{Base: "FUND_110022", Quote: "USD", StartDate: "2024-10-01", EndDate: "2025-06-30"}); !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("non-CNY quote err=%v", err)
	}
	if _, err := source.LookupRange(context.Background(), RangeRequest{Base: "USD", Quote: "CNY", StartDate: "2024-10-01", EndDate: "2025-06-30"}); !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("non-fund base err=%v", err)
	}
}

func TestECBLookupRangeCrossRate(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		if query.Get("format") != "csvdata" || query.Get("startPeriod") != "2025-01-01" || query.Get("endPeriod") != "2025-01-31" {
			t.Errorf("query=%s", r.URL.RawQuery)
			return
		}
		w.Header().Set("Content-Type", "text/csv")
		switch {
		case strings.Contains(r.URL.Path, "D.USD.EUR"):
			_, _ = w.Write([]byte("KEY,FREQ,CURRENCY,CURRENCY_DENOM,TIME_PERIOD,OBS_VALUE\n" +
				"D.USD.EUR.SP00.A,D,USD,EUR,2025-01-02,1.0300\n" +
				"D.USD.EUR.SP00.A,D,USD,EUR,2025-01-03,1.0400\n" +
				"D.USD.EUR.SP00.A,D,USD,EUR,2025-01-06,1.0500\n"))
		case strings.Contains(r.URL.Path, "D.JPY.EUR"):
			_, _ = w.Write([]byte("KEY,FREQ,CURRENCY,CURRENCY_DENOM,TIME_PERIOD,OBS_VALUE\n" +
				"D.JPY.EUR.SP00.A,D,JPY,EUR,2025-01-02,160.00\n" +
				"D.JPY.EUR.SP00.A,D,JPY,EUR,2025-01-06,162.00\n"))
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}))
	defer server.Close()

	source, err := NewECB("ecb-range", server.URL, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	quotes, err := source.LookupRange(context.Background(), RangeRequest{
		Base:      "USD",
		Quote:     "JPY",
		StartDate: "2025-01-01",
		EndDate:   "2025-01-31",
	})
	if err != nil {
		t.Fatal(err)
	}
	wantDates := []string{"2025-01-02", "2025-01-06"}
	if got := rangeQuoteDates(quotes); strings.Join(got, ",") != strings.Join(wantDates, ",") {
		t.Fatalf("dates=%v, want %v", got, wantDates)
	}
	// 160/1.03 and 162/1.05 rounded to 12 decimal places.
	if got := rangeQuoteRates(quotes); strings.Join(got, ",") != "155.339805825243,154.285714285714" {
		t.Fatalf("rates=%v", got)
	}

	eurBase, err := source.LookupRange(context.Background(), RangeRequest{
		Base:      "EUR",
		Quote:     "USD",
		StartDate: "2025-01-01",
		EndDate:   "2025-01-31",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := rangeQuoteRates(eurBase); strings.Join(got, ",") != "1.03,1.04,1.05" {
		t.Fatalf("EUR/USD rates=%v", got)
	}
	if _, err := source.LookupRange(context.Background(), RangeRequest{Base: "USD", Quote: "USD", StartDate: "2025-01-01", EndDate: "2025-01-31"}); !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("same currency err=%v", err)
	}
}
