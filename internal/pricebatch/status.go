// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package pricebatch

import (
	"fmt"
	"strings"
	"time"

	"orangecount/internal/ledger"
	"orangecount/internal/pricesource"
)

// StatusKind classifies the price freshness of one held commodity.
type StatusKind string

const (
	StatusOK       StatusKind = "OK"
	StatusStale    StatusKind = "STALE"
	StatusMissing  StatusKind = "MISSING"
	StatusUnrouted StatusKind = "UNROUTED"
)

const defaultStatusMaxAgeDays = 3

// CommodityStatus describes the local price status of one held commodity.
type CommodityStatus struct {
	Commodity     string     `json:"commodity"`
	QuoteCurrency string     `json:"quote_currency,omitempty"`
	Source        string     `json:"source,omitempty"`
	LastPrice     string     `json:"last_price,omitempty"`
	LastDate      string     `json:"last_date,omitempty"`
	AgeDays       *int       `json:"age_days,omitempty"`
	Status        StatusKind `json:"status"`
}

// StatusReport summarizes the local price status of all held commodities as of
// one date. It is pure and never accesses the network.
type StatusReport struct {
	Date         string            `json:"date"`
	DefaultQuote string            `json:"default_quote,omitempty"`
	MaxAgeDays   int               `json:"max_age_days"`
	Items        []CommodityStatus `json:"items"`
}

// EvaluateStatus inspects the evaluated ledger snapshot and optional route
// config to classify each held commodity as OK, STALE, MISSING, or UNROUTED.
// It performs no network access.
func EvaluateStatus(ev ledger.Evaluation, config *pricesource.RouteConfig, asOfDate, defaultQuoteOverride string, maxAgeDaysOverride int) (StatusReport, error) {
	asOf := strings.TrimSpace(asOfDate)
	asOfTime, err := time.Parse("2006-01-02", asOf)
	if err != nil {
		return StatusReport{}, fmt.Errorf("invalid date %q: expected YYYY-MM-DD", asOfDate)
	}

	defaultQuote := strings.TrimSpace(defaultQuoteOverride)
	if defaultQuote == "" && config != nil {
		defaultQuote = strings.TrimSpace(config.DefaultQuote)
	}
	if defaultQuote == "" {
		defaultQuote = operatingCurrency(ev)
	}

	maxAgeDays := maxAgeDaysOverride
	if maxAgeDays < 0 {
		if config != nil {
			maxAgeDays = config.MaxAgeDays
		} else {
			maxAgeDays = defaultStatusMaxAgeDays
		}
	}

	commodities := Commodities(ev, asOf)
	items := make([]CommodityStatus, 0, len(commodities))
	for _, commodity := range commodities {
		var source string
		quoteCurrency := defaultQuote
		routed := false
		if config != nil {
			route, ok, selectErr := config.Select(commodity)
			if selectErr != nil {
				return StatusReport{}, selectErr
			}
			if ok {
				routed = true
				source = strings.ToLower(strings.TrimSpace(route.Source))
				if strings.TrimSpace(route.Quote) != "" {
					quoteCurrency = strings.TrimSpace(route.Quote)
				}
			}
		}

		// The quote currency itself needs no self-price.
		if quoteCurrency != "" && commodity == quoteCurrency {
			continue
		}

		item := CommodityStatus{
			Commodity:     commodity,
			QuoteCurrency: quoteCurrency,
			Source:        source,
		}

		var found bool
		if quoteCurrency != "" {
			if latest, ok := Latest(ev, commodity, quoteCurrency, asOf); ok {
				found = true
				item.LastPrice = latest.Amount.String()
				item.LastDate = latest.Date.Raw
				if quoteTime, parseErr := time.Parse("2006-01-02", latest.Date.Raw); parseErr == nil {
					days := int(asOfTime.Sub(quoteTime).Hours() / 24)
					if days < 0 {
						days = 0
					}
					item.AgeDays = &days
				}
			}
		}

		switch {
		case config != nil && !routed:
			item.Status = StatusUnrouted
		case !found:
			item.Status = StatusMissing
		case item.AgeDays != nil && *item.AgeDays > maxAgeDays:
			item.Status = StatusStale
		default:
			item.Status = StatusOK
		}
		items = append(items, item)
	}

	return StatusReport{
		Date:         asOf,
		DefaultQuote: defaultQuote,
		MaxAgeDays:   maxAgeDays,
		Items:        items,
	}, nil
}

func operatingCurrency(ev ledger.Evaluation) string {
	raw := strings.TrimSpace(ev.Options["operating_currency"])
	if raw == "" {
		return ""
	}
	parts := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ' ' || r == '\t' || r == '\n'
	})
	if len(parts) == 0 {
		return ""
	}
	return strings.TrimSpace(parts[0])
}
