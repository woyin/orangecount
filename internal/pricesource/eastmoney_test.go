// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package pricesource

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestEastmoneyLookupSelectsLatestUnitNAVOnOrBeforeDate(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/f10/lsjz" {
			t.Fatalf("path=%q", r.URL.Path)
		}
		query := r.URL.Query()
		if query.Get("fundCode") != "110022" || query.Get("pageIndex") != "1" || query.Get("pageSize") != "20" || query.Get("endDate") != "2026-12-13" {
			t.Fatalf("query=%v", query)
		}
		if got := r.Header.Get("Referer"); got != "https://fundf10.eastmoney.com/" {
			t.Fatalf("Referer=%q", got)
		}
		_, _ = w.Write([]byte(`{"Data":{"LSJZList":[{"FSRQ":"2026-12-18","DWJZ":"3.0730","NAVTYPE":"1"},{"FSRQ":"2026-12-11","DWJZ":"3.1000","NAVTYPE":"1"},{"FSRQ":"2026-12-10","DWJZ":"3.0910","NAVTYPE":"1"}],"FundType":"001","SYType":null},"ErrCode":0,"ErrMsg":null}`))
	}))
	defer server.Close()

	source, err := NewEastmoneyFund("eastmoney-test", server.URL+"/f10/lsjz", server.Client())
	if err != nil {
		t.Fatal(err)
	}
	quote, err := source.Lookup(context.Background(), Request{Base: "FUND_110022", Quote: "CNY", Date: "2026-12-13"})
	if err != nil {
		t.Fatal(err)
	}
	if quote.Base != "FUND_110022" || quote.Quote != "CNY" || quote.Date != "2026-12-11" || quote.Rate != "3.1000" {
		t.Fatalf("quote=%+v", quote)
	}
}

func TestEastmoneyRetriesTransientFailureAndCachesSuccess(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requests.Add(1) < 3 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte(`{"Data":{"LSJZList":[{"FSRQ":"2026-12-18","DWJZ":"3.0730"}],"FundType":"001","SYType":null},"ErrCode":0}`))
	}))
	defer server.Close()
	source, err := NewEastmoneyFundWithOptions("eastmoney-test", EastmoneyOptions{Endpoint: server.URL + "/f10/lsjz", Client: server.Client(), MaxAttempts: 3, RetryDelay: time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	request := Request{Base: "FUND_110022", Quote: "CNY", Date: "2026-12-18"}
	quote, err := source.Lookup(context.Background(), request)
	if err != nil || quote.Rate != "3.0730" {
		t.Fatalf("quote=%+v err=%v", quote, err)
	}
	quote, err = source.Lookup(context.Background(), request)
	if err != nil || quote.Rate != "3.0730" {
		t.Fatalf("cached quote=%+v err=%v", quote, err)
	}
	if got := requests.Load(); got != 3 {
		t.Fatalf("requests=%d, want 3 including cached second lookup", got)
	}
}

func TestEastmoneyDoesNotRetryClientErrors(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer server.Close()
	source, err := NewEastmoneyFundWithOptions("eastmoney-test", EastmoneyOptions{Endpoint: server.URL + "/f10/lsjz", Client: server.Client(), MaxAttempts: 3, RetryDelay: time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	_, err = source.Lookup(context.Background(), Request{Base: "FUND_110022", Quote: "CNY", Date: "2026-12-18"})
	if err == nil || !strings.Contains(err.Error(), "HTTP 400") {
		t.Fatalf("err=%v", err)
	}
	if got := requests.Load(); got != 1 {
		t.Fatalf("requests=%d, want 1", got)
	}
}

func TestEastmoneyRejectsUnsupportedFundResponses(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("fundCode") {
		case "000009":
			_, _ = w.Write([]byte(`{"Data":{"LSJZList":[{"FSRQ":"2026-12-18","DWJZ":"0.3256"}],"FundType":"005","SYType":"每万份收益"},"ErrCode":0}`))
		case "000010":
			_, _ = w.Write([]byte(`{"Data":{"LSJZList":[],"FundType":"001","SYType":null},"ErrCode":0}`))
		case "000011":
			_, _ = w.Write([]byte(`{"Data":"","ErrCode":-999,"ErrMsg":"referer required"}`))
		default:
			_, _ = w.Write([]byte(`{"Data":{"LSJZList":[{"FSRQ":"2026-12-18","DWJZ":""}],"FundType":"001","SYType":null},"ErrCode":0}`))
		}
	}))
	defer server.Close()
	source, err := NewEastmoneyFund("eastmoney-test", server.URL+"/f10/lsjz", server.Client())
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		base string
		want error
	}{
		{base: "FUND_000009", want: ErrNoQuote},
		{base: "FUND_000010", want: ErrNoQuote},
		{base: "FUND_000011", want: nil},
		{base: "FUND_000012", want: ErrInvalidRate},
	}
	for _, tc := range cases {
		_, err := source.Lookup(context.Background(), Request{Base: tc.base, Quote: "CNY", Date: "2026-12-18"})
		if tc.want == nil {
			if err == nil || !strings.Contains(err.Error(), "ErrCode -999") {
				t.Errorf("%s err=%v, want ErrCode error", tc.base, err)
			}
			continue
		}
		if !errors.Is(err, tc.want) {
			t.Errorf("%s err=%v, want %v", tc.base, err, tc.want)
		}
	}
}

func TestEastmoneyLookupValidatesRequestAndEndpoint(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()
	source, err := NewEastmoneyFund("eastmoney-test", server.URL+"/f10/lsjz", server.Client())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := source.Lookup(context.Background(), Request{Base: "110022", Quote: "CNY", Date: "2026-12-18"}); !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("base error=%v, want ErrInvalidRequest", err)
	}
	if _, err := source.Lookup(context.Background(), Request{Base: "FUND_110022", Quote: "USD", Date: "2026-12-18"}); !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("quote error=%v, want ErrInvalidRequest", err)
	}
	if _, err := NewEastmoneyFundWithOptions("eastmoney-test", EastmoneyOptions{Endpoint: "ftp://example.com"}); !errors.Is(err, ErrInvalidSource) {
		t.Fatalf("endpoint error=%v, want ErrInvalidSource", err)
	}
}

func TestEastmoneySpecUsesConfiguredEndpoint(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"Data":{"LSJZList":[{"FSRQ":"2026-12-17","DWJZ":"1.5770"}],"FundType":"007","SYType":null},"ErrCode":0}`))
	}))
	defer server.Close()
	spec := Spec{Kind: "eastmoney", Base: "FUND_019305", Quote: "CNY", Date: "2026-12-18", Endpoint: server.URL + "/f10/lsjz"}
	source, request, err := spec.Source()
	if err != nil {
		t.Fatal(err)
	}
	if source.Name() != "eastmoney" || request.Base != "FUND_019305" {
		t.Fatalf("source=%q request=%+v", source.Name(), request)
	}
	quote, err := Fetch(context.Background(), spec)
	if err != nil {
		t.Fatal(err)
	}
	if quote.Date != "2026-12-17" || quote.Rate != "1.5770" {
		t.Fatalf("quote=%+v", quote)
	}
}
