// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package pricesource

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strings"
)

// ErrInvalidRoute reports a malformed route config entry or file.
var ErrInvalidRoute = errors.New("invalid price route")

// ErrNoRoute reports that no configured route matched a commodity. Callers
// must treat it as a hard stop and never fall back to an implicit online
// source.
var ErrNoRoute = errors.New("no price route matches commodity")

// RouteConfigFilename is the conventional route config name placed next to a
// ledger entry file. Discovery is always explicit: nothing loads it unless a
// caller asks for it or names the ledger directory.
const RouteConfigFilename = "orangecount.prices.json"

// routeConfigVersion is the original config schema version. A zero value
// means the field was omitted and is treated as version 1.
const routeConfigVersion = 1

// routeConfigVersionV2 adds config defaults, a target file, and per-route
// quote overrides. Version 1 files stay strictly compatible and cannot use
// any version 2 field.
const routeConfigVersionV2 = 2

const (
	defaultRouteMaxAgeDays  = 3
	defaultRouteConcurrency = 4
	minRouteConcurrency     = 1
	maxRouteConcurrency     = 16
)

// Route maps one commodity pattern to one online price source. Routes are
// evaluated in document order and the first matching pattern wins, so the
// file itself is the priority list.
type Route struct {
	Pattern string `json:"pattern"`
	Source  string `json:"source"`
	Name    string `json:"name,omitempty"`
	Symbol  string `json:"symbol,omitempty"`
	Product string `json:"product,omitempty"`
	Quote   string `json:"quote,omitempty"`
	// FallbackSource optionally names a second online source tried when Source
	// fails. It is validated against the supported online source kinds.
	FallbackSource string `json:"fallback_source,omitempty"`
}

// RouteConfig is the auditable on-disk form of the price routing table.
type RouteConfig struct {
	Version      int     `json:"version"`
	DefaultQuote string  `json:"default_quote,omitempty"`
	Target       string  `json:"target,omitempty"`
	MaxAgeDays   int     `json:"max_age_days"`
	Concurrency  int     `json:"concurrency"`
	Routes       []Route `json:"routes"`
}

// routeConfigWire keeps raw new fields so presence can be distinguished from
// zero values. That lets version 1 reject version 2 fields even when their
// JSON value is empty or zero, while version 2 still honors explicit zeros.
type routeConfigWire struct {
	Version      int             `json:"version"`
	DefaultQuote json.RawMessage `json:"default_quote"`
	Target       json.RawMessage `json:"target"`
	MaxAgeDays   json.RawMessage `json:"max_age_days"`
	Concurrency  json.RawMessage `json:"concurrency"`
	Routes       []routeWire     `json:"routes"`
}

type routeWire struct {
	Pattern        string          `json:"pattern"`
	Source         string          `json:"source"`
	Name           string          `json:"name,omitempty"`
	Symbol         string          `json:"symbol,omitempty"`
	Product        string          `json:"product,omitempty"`
	Quote          json.RawMessage `json:"quote"`
	FallbackSource json.RawMessage `json:"fallback_source"`
}

// ParseRouteConfig decodes and validates a route config. Unknown fields are
// rejected so a typo cannot silently change routing behaviour.
func ParseRouteConfig(data []byte) (*RouteConfig, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var wire routeConfigWire
	if err := decoder.Decode(&wire); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidRoute, err)
	}
	if err := decoder.Decode(new(struct{})); err != io.EOF {
		return nil, fmt.Errorf("%w: unexpected trailing JSON content", ErrInvalidRoute)
	}
	version := wire.Version
	if version == 0 {
		version = routeConfigVersion
	}
	if version != routeConfigVersion && version != routeConfigVersionV2 {
		return nil, fmt.Errorf("%w: unsupported version %d", ErrInvalidRoute, wire.Version)
	}
	hasV2Field := len(wire.DefaultQuote) > 0 || len(wire.Target) > 0 || len(wire.MaxAgeDays) > 0 || len(wire.Concurrency) > 0
	for _, route := range wire.Routes {
		if len(route.Quote) > 0 || len(route.FallbackSource) > 0 {
			hasV2Field = true
		}
	}
	if version == routeConfigVersion && hasV2Field {
		return nil, fmt.Errorf("%w: version 1 does not allow version 2 fields", ErrInvalidRoute)
	}
	config := &RouteConfig{
		Version:     version,
		MaxAgeDays:  defaultRouteMaxAgeDays,
		Concurrency: defaultRouteConcurrency,
	}
	if version == routeConfigVersionV2 {
		if len(wire.DefaultQuote) == 0 {
			return nil, fmt.Errorf("%w: version 2 requires default_quote", ErrInvalidRoute)
		}
		defaultQuote, err := decodePresentString(wire.DefaultQuote, "default_quote")
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrInvalidRoute, err)
		}
		config.DefaultQuote = strings.TrimSpace(defaultQuote)
		if err := validateCurrency(config.DefaultQuote); err != nil {
			return nil, fmt.Errorf("%w: default_quote: %v", ErrInvalidRoute, err)
		}
		if len(wire.Target) > 0 {
			target, err := decodePresentString(wire.Target, "target")
			if err != nil {
				return nil, fmt.Errorf("%w: %v", ErrInvalidRoute, err)
			}
			config.Target = strings.TrimSpace(target)
			if err := validateRouteTarget(config.Target); err != nil {
				return nil, fmt.Errorf("%w: %v", ErrInvalidRoute, err)
			}
		}
		if len(wire.MaxAgeDays) > 0 {
			days, err := decodePresentInt(wire.MaxAgeDays, "max_age_days")
			if err != nil {
				return nil, fmt.Errorf("%w: %v", ErrInvalidRoute, err)
			}
			if days < 0 {
				return nil, fmt.Errorf("%w: max_age_days must not be negative", ErrInvalidRoute)
			}
			config.MaxAgeDays = days
		}
		if len(wire.Concurrency) > 0 {
			concurrency, err := decodePresentInt(wire.Concurrency, "concurrency")
			if err != nil {
				return nil, fmt.Errorf("%w: %v", ErrInvalidRoute, err)
			}
			if concurrency < minRouteConcurrency || concurrency > maxRouteConcurrency {
				return nil, fmt.Errorf("%w: concurrency must be between %d and %d", ErrInvalidRoute, minRouteConcurrency, maxRouteConcurrency)
			}
			config.Concurrency = concurrency
		}
	}
	if len(wire.Routes) == 0 {
		return nil, fmt.Errorf("%w: at least one route is required", ErrInvalidRoute)
	}
	config.Routes = make([]Route, len(wire.Routes))
	for index, wireRoute := range wire.Routes {
		route := Route{
			Pattern: wireRoute.Pattern,
			Source:  wireRoute.Source,
			Name:    wireRoute.Name,
			Symbol:  wireRoute.Symbol,
			Product: wireRoute.Product,
		}
		if len(wireRoute.Quote) > 0 {
			quote, err := decodePresentString(wireRoute.Quote, "quote")
			if err != nil {
				return nil, fmt.Errorf("%w: route %d: %v", ErrInvalidRoute, index+1, err)
			}
			route.Quote = strings.TrimSpace(quote)
		}
		if len(wireRoute.FallbackSource) > 0 {
			fallback, err := decodePresentString(wireRoute.FallbackSource, "fallback_source")
			if err != nil {
				return nil, fmt.Errorf("%w: route %d: %v", ErrInvalidRoute, index+1, err)
			}
			route.FallbackSource = strings.TrimSpace(fallback)
		}
		if err := route.validate(); err != nil {
			return nil, fmt.Errorf("%w: route %d: %v", ErrInvalidRoute, index+1, err)
		}
		config.Routes[index] = route
	}
	return config, nil
}

func decodePresentString(raw json.RawMessage, field string) (string, error) {
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return "", fmt.Errorf("%s must not be null", field)
	}
	var value string
	if err := json.Unmarshal(raw, &value); err != nil {
		return "", fmt.Errorf("%s must be a string", field)
	}
	return value, nil
}

func decodePresentInt(raw json.RawMessage, field string) (int, error) {
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return 0, fmt.Errorf("%s must not be null", field)
	}
	var value int
	if err := json.Unmarshal(raw, &value); err != nil {
		return 0, fmt.Errorf("%s must be an integer", field)
	}
	return value, nil
}

func validateRouteTarget(target string) error {
	if target == "" {
		return errors.New("target must not be empty")
	}
	if strings.ContainsRune(target, '\x00') {
		return fmt.Errorf("invalid target %q", target)
	}
	if path.IsAbs(target) || strings.ContainsRune(target, '\\') {
		return fmt.Errorf("target must be relative: %q", target)
	}
	for _, segment := range strings.Split(target, "/") {
		if segment == ".." {
			return fmt.Errorf("target must not contain ..: %q", target)
		}
	}
	return nil
}

// LoadRouteConfigFile reads and validates a route config file.
func LoadRouteConfigFile(filename string) (*RouteConfig, error) {
	data, err := os.ReadFile(filename)
	if err != nil {
		return nil, err
	}
	return ParseRouteConfig(data)
}

func (r Route) validate() error {
	pattern := strings.TrimSpace(r.Pattern)
	if pattern == "" {
		return errors.New("pattern is required")
	}
	if _, err := path.Match(strings.ToLower(pattern), ""); err != nil {
		return fmt.Errorf("invalid pattern %q", r.Pattern)
	}
	source := strings.ToLower(strings.TrimSpace(r.Source))
	if source == "" {
		return errors.New("source is required")
	}
	if !IsOnlineKind(source) {
		return fmt.Errorf("unknown source %q (allowed: eastmoney, ecb, cfets, sge, tencent, yahoo)", r.Source)
	}
	if fallback := strings.ToLower(strings.TrimSpace(r.FallbackSource)); fallback != "" {
		if !IsOnlineKind(fallback) {
			return fmt.Errorf("unknown fallback_source %q (allowed: eastmoney, ecb, cfets, sge, tencent, yahoo)", r.FallbackSource)
		}
	}
	if quote := strings.TrimSpace(r.Quote); quote != "" {
		if err := validateCurrency(quote); err != nil {
			return fmt.Errorf("quote: %v", err)
		}
	}
	return nil
}

// Select returns the first route whose pattern matches commodity. Matching is
// case-insensitive and treats "*" and "?" as wildcards.
func (c *RouteConfig) Select(commodity string) (Route, bool, error) {
	if c == nil {
		return Route{}, false, fmt.Errorf("%w: config is nil", ErrInvalidRoute)
	}
	target := strings.ToLower(strings.TrimSpace(commodity))
	if target == "" {
		return Route{}, false, fmt.Errorf("%w: commodity is required", ErrInvalidRoute)
	}
	for _, route := range c.Routes {
		matched, err := path.Match(strings.ToLower(strings.TrimSpace(route.Pattern)), target)
		if err != nil {
			return Route{}, false, fmt.Errorf("%w: route pattern %q: %v", ErrInvalidRoute, route.Pattern, err)
		}
		if matched {
			return route, true, nil
		}
	}
	return Route{}, false, nil
}

// Spec builds the price lookup spec for one request. Yahoo and SGE fall back
// to the base commodity when the route omits symbol or product.
func (r Route) Spec(base, quote, date string) Spec {
	quoteValue := strings.TrimSpace(quote)
	if quoteValue == "" {
		quoteValue = strings.TrimSpace(r.Quote)
	}
	spec := Spec{
		Kind:           strings.ToLower(strings.TrimSpace(r.Source)),
		Name:           strings.TrimSpace(r.Name),
		Base:           strings.TrimSpace(base),
		Quote:          quoteValue,
		Date:           strings.TrimSpace(date),
		FallbackSource: strings.ToLower(strings.TrimSpace(r.FallbackSource)),
	}
	switch spec.Kind {
	case "yahoo":
		spec.Symbol = strings.TrimSpace(r.Symbol)
		if spec.Symbol == "" {
			spec.Symbol = spec.Base
		}
	case "sge":
		spec.Product = strings.TrimSpace(r.Product)
		if spec.Product == "" {
			spec.Product = spec.Base
		}
	case "tencent":
		spec.Symbol = strings.TrimSpace(r.Symbol)
	}
	return spec
}

// Resolve selects the route for commodity and builds its lookup spec. It
// returns ErrNoRoute when nothing matches; it never constructs a source.
func (c *RouteConfig) Resolve(commodity, quote, date string) (Spec, error) {
	route, ok, err := c.Select(commodity)
	if err != nil {
		return Spec{}, err
	}
	if !ok {
		return Spec{}, fmt.Errorf("%w: %q", ErrNoRoute, commodity)
	}
	spec := route.Spec(commodity, quote, date)
	if spec.Quote == "" {
		spec.Quote = strings.TrimSpace(c.DefaultQuote)
	}
	return spec, nil
}
