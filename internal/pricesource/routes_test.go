// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package pricesource

import (
	"errors"
	"strconv"
	"strings"
	"testing"
)

func TestRouteReject(t *testing.T) {
	for _, raw := range []string{`{"routes":[{"pattern":"*","source":"ecb","endpoint":"http://localhost"}]}`, `{"routes":[{"pattern":"*","source":"ecb"}]}garbage`} {
		if _, err := ParseRouteConfig([]byte(raw)); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
}

func TestParseRouteConfigAcceptsVersionedRoutes(t *testing.T) {
	config, err := ParseRouteConfig([]byte(`{
		"version": 1,
		"routes": [
			{"pattern": "FUND_*", "source": "eastmoney"},
			{"pattern": "AU9999", "source": "sge", "product": "SHAU"},
			{"pattern": "AAPL", "source": "yahoo", "symbol": "AAPL"}
		]
	}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(config.Routes) != 3 {
		t.Fatalf("routes=%+v", config.Routes)
	}
	if config.Routes[0].Pattern != "FUND_*" || config.Routes[0].Source != "eastmoney" {
		t.Fatalf("first route=%+v", config.Routes[0])
	}
}

func TestParseRouteConfigRejectsMalformedInput(t *testing.T) {
	cases := []struct {
		name string
		data string
	}{
		{name: "unknown-field", data: `{"routes":[{"pattern":"*","source":"ecb","typo":"x"}]}`},
		{name: "trailing", data: `{"routes":[{"pattern":"*","source":"ecb"}]}{}`},
		{name: "empty-routes", data: `{"routes":[]}`},
		{name: "missing-pattern", data: `{"routes":[{"source":"ecb"}]}`},
		{name: "missing-source", data: `{"routes":[{"pattern":"*"}]}`},
		{name: "bad-pattern", data: `{"routes":[{"pattern":"[","source":"ecb"}]}`},
		{name: "unsupported-version", data: `{"version":2,"routes":[{"pattern":"*","source":"ecb"}]}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ParseRouteConfig([]byte(tc.data)); !errors.Is(err, ErrInvalidRoute) {
				t.Fatalf("err=%v, want ErrInvalidRoute", err)
			}
		})
	}
}

func TestParseRouteConfigRejectsUnknownSource(t *testing.T) {
	for _, source := range []string{"http", "fixed", "manual", "csv", "sqlite", "ECB?"} {
		t.Run(source, func(t *testing.T) {
			_, err := ParseRouteConfig([]byte(`{"routes":[{"pattern":"*","source":"` + source + `"}]}`))
			if !errors.Is(err, ErrInvalidRoute) || !strings.Contains(err.Error(), "unknown source") {
				t.Fatalf("err=%v", err)
			}
		})
	}
}

func TestRouteConfigSelectPrefersFirstMatchingRoute(t *testing.T) {
	config, err := ParseRouteConfig([]byte(`{
		"routes": [
			{"pattern": "FUND_*", "source": "eastmoney"},
			{"pattern": "*", "source": "ecb"}
		]
	}`))
	if err != nil {
		t.Fatal(err)
	}
	route, ok, err := config.Select("FUND_110022")
	if err != nil || !ok {
		t.Fatalf("select err=%v ok=%v", err, ok)
	}
	if route.Source != "eastmoney" {
		t.Fatalf("route=%+v, want first match eastmoney", route)
	}
	route, ok, err = config.Select("USD")
	if err != nil || !ok || route.Source != "ecb" {
		t.Fatalf("fallback route=%+v ok=%v err=%v", route, ok, err)
	}
}

func TestRouteConfigSelectIsCaseInsensitiveAndReportsNoMatch(t *testing.T) {
	config, err := ParseRouteConfig([]byte(`{"routes":[{"pattern":"fund_*","source":"eastmoney"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok, err := config.Select("FUND_019305"); err != nil || !ok {
		t.Fatalf("case-insensitive select ok=%v err=%v", ok, err)
	}
	route, ok, err := config.Select("AAPL")
	if err != nil {
		t.Fatal(err)
	}
	if ok {
		t.Fatalf("unexpected match route=%+v", route)
	}
	if _, err := config.Resolve("AAPL", "USD", "2026-08-06"); !errors.Is(err, ErrNoRoute) {
		t.Fatalf("resolve err=%v, want ErrNoRoute", err)
	}
}

func TestRouteSpecFallsBackForYahooAndSGE(t *testing.T) {
	yahoo := Route{Pattern: "AAPL", Source: "yahoo"}
	spec := yahoo.Spec("AAPL", "USD", "2026-08-06")
	if spec.Kind != "yahoo" || spec.Symbol != "AAPL" || spec.Base != "AAPL" || spec.Quote != "USD" || spec.Date != "2026-08-06" {
		t.Fatalf("yahoo spec=%+v", spec)
	}
	sge := Route{Pattern: "AU9999", Source: "sge", Product: "SHAU"}
	spec = sge.Spec("AU9999", "CNY", "2026-08-06")
	if spec.Product != "SHAU" {
		t.Fatalf("sge spec=%+v", spec)
	}
	sge = Route{Pattern: "AU9999", Source: "sge"}
	spec = sge.Spec("AU9999", "CNY", "2026-08-06")
	if spec.Product != "AU9999" {
		t.Fatalf("sge fallback spec=%+v", spec)
	}
	ecb := Route{Pattern: "USD", Source: "ecb"}
	spec = ecb.Spec("USD", "JPY", "2026-08-06")
	if spec.Endpoint != "" || spec.Symbol != "" || spec.Product != "" {
		t.Fatalf("ecb spec=%+v", spec)
	}
}

func TestParseRouteConfigV1DefaultsAndRejectsV2Fields(t *testing.T) {
	config, err := ParseRouteConfig([]byte(`{
		"version": 1,
		"routes": [{"pattern": "*", "source": "ecb"}]
	}`))
	if err != nil {
		t.Fatal(err)
	}
	if config.Version != 1 || config.MaxAgeDays != 3 || config.Concurrency != 4 {
		t.Fatalf("v1 defaults=%+v", config)
	}
	if config.DefaultQuote != "" || config.Target != "" {
		t.Fatalf("v1 v2 fields leaked=%+v", config)
	}
	cases := []string{
		`{"version":1,"default_quote":"USD","routes":[{"pattern":"*","source":"ecb"}]}`,
		`{"version":1,"target":"main.bean","routes":[{"pattern":"*","source":"ecb"}]}`,
		`{"version":1,"max_age_days":0,"routes":[{"pattern":"*","source":"ecb"}]}`,
		`{"version":1,"concurrency":4,"routes":[{"pattern":"*","source":"ecb"}]}`,
		`{"version":1,"routes":[{"pattern":"*","source":"ecb","quote":"USD"}]}`,
		`{"version":1,"routes":[{"pattern":"*","source":"ecb","quote":""}]}`,
	}
	for _, raw := range cases {
		if _, err := ParseRouteConfig([]byte(raw)); !errors.Is(err, ErrInvalidRoute) {
			t.Fatalf("v1 accepted v2 field %s: err=%v", raw, err)
		}
	}
}

func TestParseRouteConfigAcceptsVersion2(t *testing.T) {
	config, err := ParseRouteConfig([]byte(`{
		"version": 2,
		"default_quote": "CNY",
		"target": "sub/main.bean",
		"max_age_days": 0,
		"concurrency": 16,
		"routes": [
			{"pattern": "AAPL", "source": "yahoo", "symbol": "AAPL", "quote": "USD"},
			{"pattern": "AU9999", "source": "sge", "product": "SHAU"}
		]
	}`))
	if err != nil {
		t.Fatal(err)
	}
	if config.Version != 2 || config.DefaultQuote != "CNY" || config.Target != "sub/main.bean" {
		t.Fatalf("v2 config=%+v", config)
	}
	if config.MaxAgeDays != 0 || config.Concurrency != 16 {
		t.Fatalf("v2 numeric values=%+v", config)
	}
	if len(config.Routes) != 2 || config.Routes[0].Quote != "USD" || config.Routes[1].Quote != "" {
		t.Fatalf("v2 routes=%+v", config.Routes)
	}
	defaults, err := ParseRouteConfig([]byte(`{
		"version": 2,
		"default_quote": "USD",
		"routes": [{"pattern": "*", "source": "ecb"}]
	}`))
	if err != nil {
		t.Fatal(err)
	}
	if defaults.MaxAgeDays != 3 || defaults.Concurrency != 4 {
		t.Fatalf("v2 defaults=%+v", defaults)
	}
	for _, concurrency := range []int{1, 16} {
		raw := `{"version":2,"default_quote":"USD","concurrency":` + strconv.Itoa(concurrency) + `,"routes":[{"pattern":"*","source":"ecb"}]}`
		parsed, err := ParseRouteConfig([]byte(raw))
		if err != nil || parsed.Concurrency != concurrency {
			t.Fatalf("concurrency %d: config=%+v err=%v", concurrency, parsed, err)
		}
	}
}

func TestParseRouteConfigRejectsInvalidVersion2Values(t *testing.T) {
	cases := []struct {
		name string
		data string
	}{
		{name: "missing-default-quote", data: `{"version":2,"routes":[{"pattern":"*","source":"ecb"}]}`},
		{name: "empty-default-quote", data: `{"version":2,"default_quote":"","routes":[{"pattern":"*","source":"ecb"}]}`},
		{name: "lowercase-default-quote", data: `{"version":2,"default_quote":"usd","routes":[{"pattern":"*","source":"ecb"}]}`},
		{name: "symbol-default-quote", data: `{"version":2,"default_quote":"US$","routes":[{"pattern":"*","source":"ecb"}]}`},
		{name: "null-default-quote", data: `{"version":2,"default_quote":null,"routes":[{"pattern":"*","source":"ecb"}]}`},
		{name: "negative-max-age", data: `{"version":2,"default_quote":"USD","max_age_days":-1,"routes":[{"pattern":"*","source":"ecb"}]}`},
		{name: "float-max-age", data: `{"version":2,"default_quote":"USD","max_age_days":1.5,"routes":[{"pattern":"*","source":"ecb"}]}`},
		{name: "string-max-age", data: `{"version":2,"default_quote":"USD","max_age_days":"3","routes":[{"pattern":"*","source":"ecb"}]}`},
		{name: "zero-concurrency", data: `{"version":2,"default_quote":"USD","concurrency":0,"routes":[{"pattern":"*","source":"ecb"}]}`},
		{name: "negative-concurrency", data: `{"version":2,"default_quote":"USD","concurrency":-1,"routes":[{"pattern":"*","source":"ecb"}]}`},
		{name: "too-large-concurrency", data: `{"version":2,"default_quote":"USD","concurrency":17,"routes":[{"pattern":"*","source":"ecb"}]}`},
		{name: "string-concurrency", data: `{"version":2,"default_quote":"USD","concurrency":"4","routes":[{"pattern":"*","source":"ecb"}]}`},
		{name: "invalid-route-quote", data: `{"version":2,"default_quote":"USD","routes":[{"pattern":"*","source":"ecb","quote":"usd"}]}`},
		{name: "null-route-quote", data: `{"version":2,"default_quote":"USD","routes":[{"pattern":"*","source":"ecb","quote":null}]}`},
		{name: "empty-target", data: `{"version":2,"default_quote":"USD","target":"","routes":[{"pattern":"*","source":"ecb"}]}`},
		{name: "absolute-target", data: `{"version":2,"default_quote":"USD","target":"/main.bean","routes":[{"pattern":"*","source":"ecb"}]}`},
		{name: "escaping-target", data: `{"version":2,"default_quote":"USD","target":"../main.bean","routes":[{"pattern":"*","source":"ecb"}]}`},
		{name: "endpoint", data: `{"version":2,"default_quote":"USD","routes":[{"pattern":"*","source":"ecb","endpoint":"http://localhost"}]}`},
		{name: "config-endpoint", data: `{"version":2,"default_quote":"USD","endpoint":"http://localhost","routes":[{"pattern":"*","source":"ecb"}]}`},
		{name: "unknown-field", data: `{"version":2,"default_quote":"USD","typo":"x","routes":[{"pattern":"*","source":"ecb"}]}`},
		{name: "unsupported-version", data: `{"version":3,"default_quote":"USD","routes":[{"pattern":"*","source":"ecb"}]}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ParseRouteConfig([]byte(tc.data)); !errors.Is(err, ErrInvalidRoute) {
				t.Fatalf("err=%v, want ErrInvalidRoute", err)
			}
		})
	}
}

func TestRouteSpecQuotePrecedence(t *testing.T) {
	route := Route{Pattern: "AAPL", Source: "yahoo", Quote: "USD"}
	if spec := route.Spec("AAPL", "JPY", "2026-08-06"); spec.Quote != "JPY" {
		t.Fatalf("explicit quote lost: %+v", spec)
	}
	if spec := route.Spec("AAPL", "", "2026-08-06"); spec.Quote != "USD" {
		t.Fatalf("route quote fallback missing: %+v", spec)
	}
	if spec := route.Spec("AAPL", "   ", "2026-08-06"); spec.Quote != "USD" {
		t.Fatalf("blank explicit quote did not fall back: %+v", spec)
	}
	if spec := (Route{Pattern: "AAPL", Source: "yahoo"}).Spec("AAPL", "", "2026-08-06"); spec.Quote != "" {
		t.Fatalf("empty quote fallback=%+v", spec)
	}
	config, err := ParseRouteConfig([]byte(`{
		"version": 2,
		"default_quote": "CNY",
		"routes": [{"pattern": "AAPL", "source": "yahoo", "symbol": "AAPL", "quote": "USD"}]
	}`))
	if err != nil {
		t.Fatal(err)
	}
	spec, err := config.Resolve("AAPL", "", "2026-08-06")
	if err != nil || spec.Quote != "USD" {
		t.Fatalf("resolve fallback spec=%+v err=%v", spec, err)
	}
	spec, err = config.Resolve("AAPL", "EUR", "2026-08-06")
	if err != nil || spec.Quote != "EUR" {
		t.Fatalf("resolve explicit spec=%+v err=%v", spec, err)
	}
}
