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
	"net/url"
	"strings"
	"testing"
)

const sgeHistoricalHTML = `<!DOCTYPE html>
<html><body>
<script>var fake = "<table><tr><th>日期</th><th>合约</th><th>收盘价</th></tr><tr><td>2026-12-18</td><td>Au99.99</td><td>1.00</td></tr></table>";</script>
<table class="nav"><tr><td>栏目</td></tr></table>
<table class="daily_new_table">
<thead>
<tr>
<th>日期</th><th>合约</th><th>开盘价</th><th>最高价</th><th>最低价</th><th>收盘价</th><th>加权平均价</th>
</tr>
</thead>
<tbody>
<tr><td>2026-12-17</td><td>Au99.99</td><td>780.00</td><td>780.00</td><td>780.00</td><td>781.00</td><td>780.50</td></tr>
<tr><td>2026-12-18</td><td>Au99.95</td><td>810.00</td><td>810.00</td><td>810.00</td><td>810.00</td><td>810.00</td></tr>
<tr><td>2026-12-18</td><td>Au99.99</td><td>798.99</td><td>802.00</td><td>791.48</td><td>792.82</td><td>795.33</td></tr>
<tr><td>2026-12-18</td><td>iAu100g</td><td>-</td><td>-</td><td>-</td><td>-</td><td>-</td></tr>
</tbody>
</table>
</body></html>`

const sgeBenchmarkHTML = `<html><body>
<span><a href=“/sjzx/shanghaiAuAuto”>上海金基准价行情</a></span>
<table class="daily_new_table">
<thead>
<tr>
<th>序号/SerialNo.</th><th>交易日期/Trade Date</th><th>合约代码/CONT</th><th>场次/Session</th><th>轮次编号/RND</th><th>价格/PRC</th><th>市场申报买量/BID</th><th>市场申报卖量/ASK</th><th>补充申报量/SUP. BAL.VOL</th>
</tr>
</thead>
<tbody>
<tr><td>1</td><td>2026-12-18</td><td>SHAU</td><td>早盘</td><td>2</td><td>798.55</td><td>1690</td><td>1923</td><td>106</td></tr>
<tr><td>2</td><td>2026-12-18</td><td>SHAU</td><td>早盘</td><td>1</td><td>799.15</td><td>1600</td><td>2077</td><td>0</td></tr>
<tr><td>3</td><td>2026-12-18</td><td>SHAU</td><td>午盘</td><td>2</td><td>792.56</td><td>4506</td><td>4235</td><td>11</td></tr>
<tr><td>4</td><td>2026-12-18</td><td>SHAU</td><td>午盘</td><td>1</td><td>793.10</td><td>4506</td><td>4235</td><td>11</td></tr>
</tbody>
</table>
</body></html>`

func sgeSingleHistoricalHTML(date, product, price string) string {
	return fmt.Sprintf("<table><tr><th>日期</th><th>合约</th><th>收盘价</th></tr><tr><td>%s</td><td>%s</td><td>%s</td></tr></table>", date, product, price)
}

func sgeTestServer(t *testing.T, body string, capture *url.Values) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if capture != nil {
			*capture = r.URL.Query()
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	return server
}

func TestSGELookupParsesOfficialHistoricalTable(t *testing.T) {
	var query url.Values
	server := sgeTestServer(t, sgeHistoricalHTML, &query)
	source, err := NewSGE("sge-test", server.URL, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	if source.Name() != "sge-test" {
		t.Fatalf("name=%q", source.Name())
	}
	quote, err := source.Lookup(context.Background(), Request{Base: "AU9999", Quote: "CNY", Date: "2026-12-18"})
	if err != nil {
		t.Fatal(err)
	}
	want := Quote{Base: "AU9999", Quote: "CNY", Date: "2026-12-18", Rate: "792.82"}
	if quote != want {
		t.Fatalf("quote=%+v want=%+v", quote, want)
	}
	if query.Get("start_date") != "2026-12-18" || query.Get("end_date") != "2026-12-18" || query.Get("inst_ids") != "Au99.99" {
		t.Fatalf("query=%v", query)
	}
	quote, err = source.Lookup(context.Background(), Request{Base: "XAU", Quote: "CNY", Date: "2026-12-18"})
	if err != nil {
		t.Fatal(err)
	}
	if quote.Rate != "792.82" {
		t.Fatalf("XAU alias quote=%+v", quote)
	}
}

func TestSGELookupParsesBenchmarkPageFinalSessionAndRound(t *testing.T) {
	var query url.Values
	server := sgeTestServer(t, sgeBenchmarkHTML, &query)
	source, err := NewSGEWithOptions("sge-bench", SGEOptions{Endpoint: server.URL, Client: server.Client(), Product: "SHAU"})
	if err != nil {
		t.Fatal(err)
	}
	quote, err := source.Lookup(context.Background(), Request{Base: "XAU", Quote: "CNY", Date: "2026-12-18"})
	if err != nil {
		t.Fatal(err)
	}
	want := Quote{Base: "XAU", Quote: "CNY", Date: "2026-12-18", Rate: "792.56"}
	if quote != want {
		t.Fatalf("quote=%+v want=%+v", quote, want)
	}
	if query.Get("inst_ids") != "SHAU" {
		t.Fatalf("query=%v", query)
	}
	if _, ok := query["session_id"]; !ok {
		t.Fatalf("benchmark query lacks session_id: %v", query)
	}
}

func TestSpecResolvesSGEWithEndpointAndProduct(t *testing.T) {
	server := sgeTestServer(t, sgeBenchmarkHTML, nil)
	spec := Spec{
		Kind:     "sge",
		Base:     "XAU",
		Quote:    "CNY",
		Date:     "2026-12-18",
		Endpoint: server.URL,
		Product:  "SHAU",
	}
	quote, err := Fetch(context.Background(), spec)
	if err != nil {
		t.Fatal(err)
	}
	if quote.Rate != "792.56" {
		t.Fatalf("quote=%+v", quote)
	}
	server2 := sgeTestServer(t, sgeAuTDTable(), nil)
	spec = Spec{
		Kind:     "sge",
		Base:     "AUTD",
		Quote:    "CNY",
		Date:     "2026-12-18",
		Endpoint: server2.URL,
		Product:  "Au(T+D)",
	}
	quote, err = Fetch(context.Background(), spec)
	if err != nil {
		t.Fatal(err)
	}
	if quote.Rate != "792.68" {
		t.Fatalf("Au(T+D) quote=%+v", quote)
	}
}

func sgeAuTDTable() string {
	return sgeSingleHistoricalHTML("2026-12-18", "Au(T+D)", "792.68")
}

func TestSGERejectsNonDecimalPricesAndInvalidDates(t *testing.T) {
	for _, price := range []string{"1e3", "1,000", "792.82元", "+792.82", "-792.82", "0"} {
		t.Run("price "+price, func(t *testing.T) {
			server := sgeTestServer(t, sgeSingleHistoricalHTML("2026-12-18", "Au99.99", price), nil)
			source, err := NewSGE("sge-test", server.URL, server.Client())
			if err != nil {
				t.Fatal(err)
			}
			_, err = source.Lookup(context.Background(), Request{Base: "AU9999", Quote: "CNY", Date: "2026-12-18"})
			if !errors.Is(err, ErrInvalidQuote) || !errors.Is(err, ErrInvalidRate) {
				t.Fatalf("price %q err=%v, want ErrInvalidQuote and ErrInvalidRate", price, err)
			}
		})
	}
	t.Run("date", func(t *testing.T) {
		server := sgeTestServer(t, sgeSingleHistoricalHTML("2026-02-30", "Au99.99", "792.82"), nil)
		source, err := NewSGE("sge-test", server.URL, server.Client())
		if err != nil {
			t.Fatal(err)
		}
		_, err = source.Lookup(context.Background(), Request{Base: "AU9999", Quote: "CNY", Date: "2026-12-18"})
		if !errors.Is(err, ErrInvalidQuote) {
			t.Fatalf("invalid row date err=%v", err)
		}
	})
}

func TestSGEReturnsNoQuoteForMissingProductRowCurrencyOrTable(t *testing.T) {
	server := sgeTestServer(t, sgeHistoricalHTML, nil)
	source, err := NewSGE("sge-test", server.URL, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name    string
		source  *SGE
		request Request
	}{
		{name: "product", source: source, request: Request{Base: "AU100G", Quote: "CNY", Date: "2026-12-18"}},
		{name: "date", source: source, request: Request{Base: "AU9999", Quote: "CNY", Date: "2026-12-16"}},
		{name: "currency", source: source, request: Request{Base: "AU9999", Quote: "USD", Date: "2026-12-18"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := tc.source.Lookup(context.Background(), tc.request); !errors.Is(err, ErrNoQuote) {
				t.Fatalf("err=%v, want ErrNoQuote", err)
			}
		})
	}
	emptyServer := sgeTestServer(t, sgeEmptyTable(), nil)
	emptySource, err := NewSGE("sge-empty", emptyServer.URL, emptyServer.Client())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := emptySource.Lookup(context.Background(), Request{Base: "AU9999", Quote: "CNY", Date: "2026-12-18"}); !errors.Is(err, ErrNoQuote) {
		t.Fatalf("empty table err=%v, want ErrNoQuote", err)
	}
	noTableServer := sgeTestServer(t, "<html><body>no table</body></html>", nil)
	noTableSource, err := NewSGE("sge-notable", noTableServer.URL, noTableServer.Client())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := noTableSource.Lookup(context.Background(), Request{Base: "AU9999", Quote: "CNY", Date: "2026-12-18"}); !errors.Is(err, ErrNoQuote) {
		t.Fatalf("no table err=%v, want ErrNoQuote", err)
	}
}

func sgeEmptyTable() string {
	return "<table><tr><th>日期</th><th>合约</th><th>收盘价</th></tr></table>"
}

func TestSGEValidatesSourceOptionsAndContext(t *testing.T) {
	if _, err := NewSGE(" ", "", nil); !errors.Is(err, ErrInvalidSource) {
		t.Fatalf("blank name err=%v", err)
	}
	if _, err := NewSGE("sge", "ftp://example.com", nil); !errors.Is(err, ErrInvalidSource) {
		t.Fatalf("invalid endpoint err=%v", err)
	}
	server := sgeTestServer(t, sgeHistoricalHTML, nil)
	source, err := NewSGE("sge-test", server.URL, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = source.Lookup(ctx, Request{Base: "AU9999", Quote: "CNY", Date: "2026-12-18"})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled lookup err=%v", err)
	}
	serverError := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
	}))
	defer serverError.Close()
	failing, err := NewSGE("sge-fail", serverError.URL, serverError.Client())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := failing.Lookup(context.Background(), Request{Base: "AU9999", Quote: "CNY", Date: "2026-12-18"}); err == nil || !strings.Contains(err.Error(), "HTTP 503") {
		t.Fatalf("HTTP failure err=%v", err)
	}
}
