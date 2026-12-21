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

// routeConfigVersion is the only accepted config schema version. A zero value
// means the field was omitted and is treated as version 1.
const routeConfigVersion = 1

// routedOnlineSources are the online source kinds a route may select. Offline
// sources stay command-line only so routing can never hide a network call.
var routedOnlineSources = map[string]bool{
	"eastmoney": true,
	"ecb":       true,
	"sge":       true,
	"yahoo":     true,
}

// Route maps one commodity pattern to one online price source. Routes are
// evaluated in document order and the first matching pattern wins, so the
// file itself is the priority list.
type Route struct {
	Pattern  string `json:"pattern"`
	Source   string `json:"source"`
	Name     string `json:"name,omitempty"`
	Symbol   string `json:"symbol,omitempty"`
	Product  string `json:"product,omitempty"`
	Endpoint string `json:"endpoint,omitempty"`
}

// RouteConfig is the auditable on-disk form of the price routing table.
type RouteConfig struct {
	Version int     `json:"version"`
	Routes  []Route `json:"routes"`
}

// ParseRouteConfig decodes and validates a route config. Unknown fields are
// rejected so a typo cannot silently change routing behaviour.
func ParseRouteConfig(data []byte) (*RouteConfig, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var config RouteConfig
	if err := decoder.Decode(&config); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidRoute, err)
	}
	if err := decoder.Decode(new(struct{})); err == nil {
		return nil, fmt.Errorf("%w: unexpected trailing JSON content", ErrInvalidRoute)
	}
	if config.Version != 0 && config.Version != routeConfigVersion {
		return nil, fmt.Errorf("%w: unsupported version %d", ErrInvalidRoute, config.Version)
	}
	if len(config.Routes) == 0 {
		return nil, fmt.Errorf("%w: at least one route is required", ErrInvalidRoute)
	}
	for index, route := range config.Routes {
		if err := route.validate(); err != nil {
			return nil, fmt.Errorf("%w: route %d: %v", ErrInvalidRoute, index+1, err)
		}
	}
	return &config, nil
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
	if !routedOnlineSources[source] {
		return fmt.Errorf("unknown source %q (allowed: eastmoney, ecb, sge, yahoo)", r.Source)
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
	spec := Spec{
		Kind:     strings.ToLower(strings.TrimSpace(r.Source)),
		Name:     strings.TrimSpace(r.Name),
		Base:     strings.TrimSpace(base),
		Quote:    strings.TrimSpace(quote),
		Date:     strings.TrimSpace(date),
		Endpoint: strings.TrimSpace(r.Endpoint),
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
	return route.Spec(commodity, quote, date), nil
}
