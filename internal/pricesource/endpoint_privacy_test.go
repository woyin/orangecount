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
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

type failingRoundTripper struct{ err error }

func (f failingRoundTripper) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, f.err
}

// TestSourceEndpointErrorsDoNotEchoCredentials pins that an invalid endpoint
// override cannot leak embedded credentials or access tokens through the
// constructor error.
func TestSourceEndpointErrorsDoNotEchoCredentials(t *testing.T) {
	const secret = "mirror-access-token-do-not-leak"
	raw := "ftp://user:" + secret + "@example.invalid/mirror?token=" + secret
	cases := []struct {
		name  string
		build func() error
	}{
		{name: "ecb", build: func() error { _, err := NewECB("ecb", raw, nil); return err }},
		{name: "eastmoney", build: func() error { _, err := NewEastmoneyFund("eastmoney", raw, nil); return err }},
		{name: "yahoo", build: func() error { _, err := NewYahoo("yahoo", "AAPL", raw, nil); return err }},
		{name: "sge", build: func() error { _, err := NewSGE("sge", raw, nil); return err }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.build()
			if err == nil {
				t.Fatal("invalid endpoint was accepted")
			}
			if strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), "user:") {
				t.Fatalf("endpoint error leaked credentials: %v", err)
			}
		})
	}
}

// TestUpstreamTransportErrorsDoNotEchoEndpointSecrets pins that transport
// failures redact the request URL, because a valid mirror endpoint may carry a
// credential or access token in its path or query.
func TestUpstreamTransportErrorsDoNotEchoEndpointSecrets(t *testing.T) {
	const secret = "mirror-access-token-do-not-leak"
	endpoint := "http://mirror.invalid/base?token=" + secret
	client := &http.Client{Transport: failingRoundTripper{err: errors.New("boom")}}
	cases := []struct {
		name   string
		lookup func() error
	}{
		{name: "ecb", lookup: func() error {
			source, err := NewECBWithOptions("ecb", ECBOptions{Endpoint: endpoint, Client: client, MaxAttempts: 1})
			if err != nil {
				return err
			}
			_, err = source.Lookup(context.Background(), Request{Base: "USD", Quote: "JPY", Date: "2026-12-18"})
			return err
		}},
		{name: "eastmoney", lookup: func() error {
			source, err := NewEastmoneyFundWithOptions("eastmoney", EastmoneyOptions{Endpoint: endpoint, Client: client, MaxAttempts: 1})
			if err != nil {
				return err
			}
			_, err = source.Lookup(context.Background(), Request{Base: "FUND_110022", Quote: "CNY", Date: "2026-12-18"})
			return err
		}},
		{name: "yahoo", lookup: func() error {
			source, err := NewYahooWithOptions("yahoo", YahooOptions{Symbol: "AAPL", Endpoint: endpoint, Client: client, MaxAttempts: 1})
			if err != nil {
				return err
			}
			_, err = source.Lookup(context.Background(), Request{Base: "AAPL", Quote: "USD", Date: "2026-08-06"})
			return err
		}},
		{name: "sge", lookup: func() error {
			source, err := NewSGEWithOptions("sge", SGEOptions{Endpoint: endpoint, Client: client})
			if err != nil {
				return err
			}
			_, err = source.Lookup(context.Background(), Request{Base: "AU9999", Quote: "CNY", Date: "2026-12-18"})
			return err
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.lookup()
			if err == nil {
				t.Fatal("transport failure was not reported")
			}
			if strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), "mirror.invalid") {
				t.Fatalf("transport error leaked endpoint: %v", err)
			}
		})
	}
}

// TestFetchCachedDoesNotPersistEndpointOverride proves the persistent cache
// stores only the hashed source identity, never the endpoint string itself.
func TestFetchCachedDoesNotPersistEndpointOverride(t *testing.T) {
	const secret = "mirror-access-token-do-not-leak"
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "text/csv")
		if strings.Contains(r.URL.Path, "USD") {
			_, _ = w.Write([]byte("KEY,FREQ,CURRENCY,CURRENCY_DENOM,TIME_PERIOD,OBS_VALUE\nD.USD.EUR.SP00.A,D,USD,EUR,2026-12-18,7.2000\n"))
			return
		}
		_, _ = w.Write([]byte("KEY,FREQ,CURRENCY,CURRENCY_DENOM,TIME_PERIOD,OBS_VALUE\nD.JPY.EUR.SP00.A,D,JPY,EUR,2026-12-18,162.0000\n"))
	}))
	defer server.Close()
	dir := t.TempDir()
	cache, err := NewQuoteCache(dir, QuoteCacheOptions{})
	if err != nil {
		t.Fatal(err)
	}
	spec := Spec{Kind: "ecb", Endpoint: server.URL + "/mirror-" + secret, Base: "USD", Quote: "JPY", Date: "2026-12-18"}
	if _, err := FetchCached(context.Background(), spec, cache); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "quotes.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), secret) || strings.Contains(string(data), server.URL) {
		t.Fatalf("cache file persisted endpoint override: %s", data)
	}
	if got := requests.Load(); got != 2 {
		t.Fatalf("upstream requests=%d, want 2", got)
	}
}
