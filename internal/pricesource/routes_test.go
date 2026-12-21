// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package pricesource

import (
	"errors"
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
