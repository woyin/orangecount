// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package pricesource

import (
	"context"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
)

const (
	defaultSGEHistoricalEndpoint = "https://www.sge.com.cn/sjzx/quotation_daily_new"
	defaultSGEBenchmarkEndpoint  = "https://www.sge.com.cn/sjzx/shanghaiAuAuto"
	sgeQuoteCurrency             = "CNY"
)

// SGEOptions configures an SGE source. Endpoint is injectable for deterministic
// tests and local mirrors; Product optionally selects an official contract
// independently of the requested base commodity code.
type SGEOptions struct {
	Endpoint string
	Client   *http.Client
	Product  string
}

// SGE retrieves Shanghai Gold Exchange daily quotes and Shanghai Gold Benchmark
// prices from official HTML tables. It is an isolated online provider: source
// construction and default ledger builds never perform network requests.
type SGE struct {
	name     string
	endpoint string
	product  string
	client   *http.Client
}

type sgeInstrument struct {
	code      string
	benchmark bool
	aliases   []string
}

// sgeInstrumentCatalog maps Beancount-friendly uppercase commodity codes to the
// official SGE contract names shown in the exchange HTML tables.
var sgeInstrumentCatalog = []sgeInstrument{
	{code: "Au99.99", aliases: []string{"AU9999", "XAU"}},
	{code: "Au99.95", aliases: []string{"AU9995"}},
	{code: "Au100g", aliases: []string{"AU100G"}},
	{code: "Au(T+D)", aliases: []string{"AUTD"}},
	{code: "Au(T+N1)", aliases: []string{"AUTN1"}},
	{code: "Au(T+N2)", aliases: []string{"AUTN2"}},
	{code: "mAu(T+D)", aliases: []string{"MAUTD"}},
	{code: "iAu99.99", aliases: []string{"IAU9999"}},
	{code: "iAu99.5", aliases: []string{"IAU995"}},
	{code: "iAu100g", aliases: []string{"IAU100G"}},
	{code: "Pt99.95", aliases: []string{"PT9995"}},
	{code: "Ag(T+D)", aliases: []string{"AGTD"}},
	{code: "Ag99.99", aliases: []string{"AG9999"}},
	{code: "NYAuTN06", aliases: []string{"NYAUTN06"}},
	{code: "NYAuTN12", aliases: []string{"NYAUTN12"}},
	{code: "PGC30g", aliases: []string{"PGC30G"}},
	{code: "SHAU", benchmark: true, aliases: []string{"XAU"}},
}

// sgeRecord is one parsed row carrying the date, official product and price.
type sgeRecord struct {
	Date      string
	Product   string
	Session   string
	Round     int
	Price     string
	Benchmark bool
}

type sgeColumnLayout struct {
	benchmark bool
	date      int
	product   int
	price     int
	session   int
	round     int
}

// NewSGE creates an SGE source. A blank endpoint selects the official SGE page
// for the requested product; an explicit endpoint is used for tests or mirrors.
func NewSGE(name, endpoint string, client *http.Client) (*SGE, error) {
	return NewSGEWithOptions(name, SGEOptions{Endpoint: endpoint, Client: client})
}

// NewSGEWithOptions creates an SGE source with explicit product and client settings.
func NewSGEWithOptions(name string, options SGEOptions) (*SGE, error) {
	normalized, err := normalizeSourceName(name)
	if err != nil {
		return nil, err
	}
	endpoint := strings.TrimSpace(options.Endpoint)
	if endpoint != "" {
		parsed, err := url.Parse(endpoint)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			return nil, fmt.Errorf("%w: invalid SGE endpoint", ErrInvalidSource)
		}
	}
	if options.Client == nil {
		options.Client = &http.Client{Timeout: 15 * time.Second}
	}
	return &SGE{
		name:     normalized,
		endpoint: endpoint,
		product:  strings.TrimSpace(options.Product),
		client:   options.Client,
	}, nil
}

// Name returns the registered source name.
func (s *SGE) Name() string { return s.name }

// Lookup fetches the official SGE table for the requested date and selects the
// requested product. SGE prices are quoted in CNY per gram; the returned rate is
// the table's strict decimal price string.
func (s *SGE) Lookup(ctx context.Context, request Request) (Quote, error) {
	if err := checkContext(ctx); err != nil {
		return Quote{}, err
	}
	if err := request.Validate(); err != nil {
		return Quote{}, err
	}
	if request.Quote != sgeQuoteCurrency {
		return Quote{}, fmt.Errorf("%w: SGE quotes require quote currency CNY, got %q", ErrNoQuote, request.Quote)
	}
	product := s.product
	if product == "" {
		product = request.Base
	}
	candidates := sgeCandidates(product)
	if len(candidates) == 0 {
		return Quote{}, fmt.Errorf("%w: SGE product is required", ErrNoQuote)
	}
	endpoint := s.endpoint
	if endpoint == "" {
		if candidates[0].benchmark {
			endpoint = defaultSGEBenchmarkEndpoint
		} else {
			endpoint = defaultSGEHistoricalEndpoint
		}
	}
	selected := candidates[0]
	if sgeEndpointLooksBenchmark(endpoint) {
		for _, candidate := range candidates {
			if candidate.benchmark {
				selected = candidate
				break
			}
		}
	}
	requestURL, err := sgeRequestURL(endpoint, request.Date, selected.code, selected.benchmark)
	if err != nil {
		return Quote{}, err
	}
	records, err := s.fetchRecords(ctx, requestURL)
	if err != nil {
		return Quote{}, err
	}
	record, err := selectSGERecord(records, request.Date, candidates)
	if err != nil {
		return Quote{}, err
	}
	quote := Quote{Base: request.Base, Quote: request.Quote, Date: record.Date, Rate: record.Price}
	if err := quote.Validate(); err != nil {
		return Quote{}, err
	}
	return quote, nil
}

func sgeProductKey(value string) string {
	return strings.ToUpper(strings.Join(strings.Fields(value), ""))
}

func sgeCandidates(product string) []sgeInstrument {
	key := sgeProductKey(product)
	if key == "" {
		return nil
	}
	var candidates []sgeInstrument
	for _, instrument := range sgeInstrumentCatalog {
		matched := sgeProductKey(instrument.code) == key
		if !matched {
			for _, alias := range instrument.aliases {
				if sgeProductKey(alias) == key {
					matched = true
					break
				}
			}
		}
		if matched {
			candidates = append(candidates, instrument)
		}
	}
	if len(candidates) == 0 {
		candidates = append(candidates, sgeInstrument{code: strings.TrimSpace(product)})
	}
	return candidates
}

func sgeEndpointLooksBenchmark(endpoint string) bool {
	parsed, err := url.Parse(endpoint)
	if err != nil {
		return false
	}
	path := strings.ToLower(parsed.Path)
	return strings.Contains(path, "shanghaiauauto") || strings.Contains(path, "/jzj")
}

func sgeRequestURL(endpoint, date, product string, benchmark bool) (string, error) {
	parsed, err := url.Parse(endpoint)
	if err != nil {
		return "", fmt.Errorf("%w: invalid SGE endpoint", ErrInvalidSource)
	}
	query := parsed.Query()
	query.Set("start_date", date)
	query.Set("end_date", date)
	query.Set("inst_ids", product)
	if benchmark {
		query.Set("session_id", "")
	}
	parsed.RawQuery = query.Encode()
	return parsed.String(), nil
}

func (s *SGE) fetchRecords(ctx context.Context, requestURL string) ([]sgeRecord, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, requestURL, nil)
	if err != nil {
		return nil, fmt.Errorf("SGE request: %w", err)
	}
	req.Header.Set("Accept", "text/html,application/xhtml+xml")
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; OrangeCount/1.0)")
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, upstreamRequestError("SGE request", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &UpstreamHTTPError{Operation: "SGE request", Code: resp.StatusCode, Status: resp.Status}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, fmt.Errorf("SGE response: read: %w", err)
	}
	return parseSGEHTML(string(body))
}

func parseSGEHTML(document string) ([]sgeRecord, error) {
	var records []sgeRecord
	recognized := false
	for _, table := range extractHTMLTables(document) {
		parsed, ok, err := parseSGETable(table)
		if err != nil {
			return nil, err
		}
		if ok {
			recognized = true
			records = append(records, parsed...)
		}
	}
	if len(records) == 0 {
		if !recognized {
			return nil, upstreamResponseError(fmt.Errorf("%w: SGE response has no recognized quote table", ErrNoQuote))
		}
		return nil, fmt.Errorf("%w: SGE response has no quote rows", ErrNoQuote)
	}
	return records, nil
}

func parseSGETable(rows [][]string) ([]sgeRecord, bool, error) {
	headerIndex := -1
	var layout sgeColumnLayout
	for index, row := range rows {
		detected, ok := detectSGELayout(row)
		if ok {
			layout = detected
			headerIndex = index
			break
		}
	}
	if headerIndex < 0 {
		return nil, false, nil
	}
	var records []sgeRecord
	for _, row := range rows[headerIndex+1:] {
		record, skip, err := parseSGERecordRow(layout, row)
		if err != nil {
			return nil, true, err
		}
		if !skip {
			records = append(records, record)
		}
	}
	return records, true, nil
}

func detectSGELayout(row []string) (sgeColumnLayout, bool) {
	layout := sgeColumnLayout{date: -1, product: -1, price: -1, session: -1, round: -1}
	closePrice, genericPrice := -1, -1
	for index, cell := range row {
		header := compactHeader(cell)
		switch {
		case layout.date < 0 && strings.Contains(header, "日期"):
			layout.date = index
		case layout.product < 0 && strings.Contains(header, "合约"):
			layout.product = index
		case layout.session < 0 && strings.Contains(header, "场次"):
			layout.session = index
		case layout.round < 0 && strings.Contains(header, "轮次"):
			layout.round = index
		}
		if closePrice < 0 && strings.Contains(header, "收盘价") {
			closePrice = index
		}
		if genericPrice < 0 && (header == "价格" || strings.HasPrefix(header, "价格/")) {
			genericPrice = index
		}
	}
	if layout.date < 0 || layout.product < 0 {
		return sgeColumnLayout{}, false
	}
	switch {
	case closePrice >= 0:
		layout.price = closePrice
		layout.benchmark = false
	case genericPrice >= 0:
		layout.price = genericPrice
		layout.benchmark = true
	default:
		return sgeColumnLayout{}, false
	}
	return layout, true
}

func compactHeader(value string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, value)
}

func parseSGERecordRow(layout sgeColumnLayout, row []string) (sgeRecord, bool, error) {
	maxIndex := layout.date
	for _, index := range []int{layout.product, layout.price, layout.session, layout.round} {
		if index > maxIndex {
			maxIndex = index
		}
	}
	if maxIndex >= len(row) {
		return sgeRecord{}, true, nil
	}
	date := strings.TrimSpace(row[layout.date])
	product := strings.TrimSpace(row[layout.product])
	price := strings.TrimSpace(row[layout.price])
	if date == "" || date == "-" || product == "" || product == "-" || price == "" || price == "-" || price == "—" {
		return sgeRecord{}, true, nil
	}
	if err := validateDate(date); err != nil {
		return sgeRecord{}, false, upstreamResponseError(fmt.Errorf("%w: SGE row date %q: %v", ErrInvalidQuote, date, err))
	}
	if err := validateRate(price); err != nil {
		return sgeRecord{}, false, upstreamResponseError(fmt.Errorf("%w: %w", ErrInvalidQuote, err))
	}
	record := sgeRecord{Date: date, Product: product, Price: price, Benchmark: layout.benchmark}
	if layout.benchmark {
		if layout.session >= 0 {
			record.Session = strings.TrimSpace(row[layout.session])
		}
		if layout.round >= 0 {
			rawRound := strings.TrimSpace(row[layout.round])
			if rawRound != "" && rawRound != "-" {
				round, err := strconv.Atoi(rawRound)
				if err != nil {
					return sgeRecord{}, false, upstreamResponseError(fmt.Errorf("%w: SGE row round %q is not an integer", ErrInvalidQuote, rawRound))
				}
				record.Round = round
			}
		}
	}
	return record, false, nil
}

func selectSGERecord(records []sgeRecord, date string, candidates []sgeInstrument) (sgeRecord, error) {
	bestIndex := -1
	for index, record := range records {
		if record.Date != date || !sgeRecordMatches(candidates, record.Product) {
			continue
		}
		if bestIndex < 0 || sgeRecordLater(record, records[bestIndex]) {
			bestIndex = index
		}
	}
	if bestIndex < 0 {
		return sgeRecord{}, fmt.Errorf("%w: SGE quote for %s on %s", ErrNoQuote, sgeCandidateCodes(candidates), date)
	}
	return records[bestIndex], nil
}

func sgeRecordMatches(candidates []sgeInstrument, product string) bool {
	key := sgeProductKey(product)
	for _, candidate := range candidates {
		if sgeProductKey(candidate.code) == key {
			return true
		}
	}
	return false
}

func sgeRecordLater(after, before sgeRecord) bool {
	afterSession, beforeSession := sgeSessionRank(after.Session), sgeSessionRank(before.Session)
	if afterSession != beforeSession {
		return afterSession > beforeSession
	}
	if after.Round != before.Round {
		return after.Round > before.Round
	}
	return true
}

func sgeSessionRank(session string) int {
	normalized := strings.ToUpper(compactHeader(session))
	switch {
	case strings.Contains(normalized, "午盘") || normalized == "PM":
		return 2
	case strings.Contains(normalized, "早盘") || normalized == "AM":
		return 1
	default:
		return 0
	}
}

func sgeCandidateCodes(candidates []sgeInstrument) string {
	codes := make([]string, 0, len(candidates))
	for _, candidate := range candidates {
		codes = append(codes, candidate.code)
	}
	return strings.Join(codes, "/")
}

func extractHTMLTables(document string) [][][]string {
	var tables [][][]string
	var table [][]string
	var row []string
	var cell strings.Builder
	inTable, inRow, inCell := false, false, false
	tableDepth := 0

	finalizeCell := func() {
		if inCell {
			row = append(row, normalizeCellText(cell.String()))
			cell.Reset()
			inCell = false
		}
	}
	finalizeRow := func() {
		finalizeCell()
		if inRow {
			table = append(table, row)
			row = nil
			inRow = false
		}
	}

	index := 0
	for index < len(document) {
		if document[index] != '<' {
			next := strings.IndexByte(document[index:], '<')
			var text string
			if next < 0 {
				text = document[index:]
				index = len(document)
			} else {
				text = document[index : index+next]
				index += next
			}
			if inCell {
				cell.WriteString(text)
			}
			continue
		}
		if strings.HasPrefix(document[index:], "<!--") {
			end := strings.Index(document[index+4:], "-->")
			if end < 0 {
				break
			}
			index += 4 + end + 3
			continue
		}
		end := findHTMLTagEnd(document, index+1)
		if end < 0 {
			break
		}
		rawTag := document[index+1 : end]
		index = end + 1
		tag := strings.TrimSpace(rawTag)
		closing := strings.HasPrefix(tag, "/")
		if closing {
			tag = strings.TrimSpace(tag[1:])
		}
		name := htmlTagName(tag)
		if !closing && (name == "script" || name == "style") {
			closingIndex := indexCaseInsensitive(document[index:], "</"+name)
			if closingIndex < 0 {
				index = len(document)
				continue
			}
			tagEnd := strings.IndexByte(document[index+closingIndex:], '>')
			if tagEnd < 0 {
				index = len(document)
			} else {
				index += closingIndex + tagEnd + 1
			}
			continue
		}
		switch name {
		case "table":
			if closing {
				if tableDepth > 0 {
					tableDepth--
					if tableDepth == 0 && inTable {
						finalizeRow()
						tables = append(tables, table)
						table = nil
						inTable = false
					}
				}
				continue
			}
			if tableDepth == 0 {
				table = nil
				row = nil
				cell.Reset()
				inTable, inRow, inCell = true, false, false
			}
			tableDepth++
		case "tr":
			if !inTable || tableDepth != 1 {
				continue
			}
			if closing {
				finalizeRow()
				continue
			}
			finalizeRow()
			inRow = true
		case "td", "th":
			if !inTable || tableDepth != 1 || !inRow {
				continue
			}
			if closing {
				finalizeCell()
				continue
			}
			finalizeCell()
			inCell = true
		default:
			if inCell {
				cell.WriteByte(' ')
			}
		}
	}
	if inTable {
		finalizeRow()
		tables = append(tables, table)
	}
	return tables
}

func findHTMLTagEnd(document string, start int) int {
	var quote byte
	previousSignificant := byte(0)
	for index := start; index < len(document); index++ {
		character := document[index]
		if quote != 0 {
			if character == quote {
				quote = 0
			}
			continue
		}
		if (character == 0x22 || character == 0x27) && previousSignificant == '=' {
			quote = character
			continue
		}
		if character == '>' {
			return index
		}
		if character != ' ' && character != '\t' && character != '\r' && character != '\n' {
			previousSignificant = character
		}
	}
	return -1
}

func htmlTagName(tag string) string {
	index := 0
	for index < len(tag) {
		character := tag[index]
		if unicode.IsSpace(rune(character)) || character == '/' {
			break
		}
		index++
	}
	return strings.ToLower(tag[:index])
}

func indexCaseInsensitive(haystack, needle string) int {
	if needle == "" {
		return 0
	}
	lowerHaystack := strings.ToLower(haystack)
	return strings.Index(lowerHaystack, strings.ToLower(needle))
}

func normalizeCellText(raw string) string {
	return strings.Join(strings.Fields(html.UnescapeString(raw)), " ")
}
