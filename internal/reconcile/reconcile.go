// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

// Package reconcile implements a read-only statement reconciliation and
// cross-channel deduplication engine. It never writes files and never mutates
// its inputs.
package reconcile

import (
	"fmt"
	"math/big"
	"sort"
	"strings"
	"time"

	"orangecount/internal/authoring"
	"orangecount/internal/ledger"
)

// Statement directions recognized by the engine.
const (
	DirectionExpense   = "expense"
	DirectionRefund    = "refund"
	DirectionIncome    = "income"
	DirectionRepayment = "repayment"
)

const defaultDateWindowDays = 2

// walletAdapters are the wallet channels that may be double counted together
// with a credit card channel.
var walletAdapters = map[string]bool{"alipay": true, "wechat": true}

// creditAdapters are the credit card channels that may duplicate a wallet item.
var creditAdapters = map[string]bool{"cmb-credit": true, "cgb-credit": true}

// Source is one imported statement channel: a file path, the adapter that
// produced it and the normalized entries extracted from it.
type Source struct {
	Path      string            `json:"path"`
	AdapterID string            `json:"adapter_id"`
	Entries   []authoring.Entry `json:"entries"`
}

// Options tunes reconciliation behavior.
type Options struct {
	// DateWindowDays is the maximum day distance accepted for cross-channel
	// deduplication and ledger matching. Zero selects the default of 2.
	DateWindowDays int `json:"date_window_days"`
	// AccountFilter restricts ledger matching and extra collection to ledger
	// transactions that contain a posting account with this substring.
	AccountFilter string `json:"account_filter"`
}

// StatementItem is one normalized statement line.
type StatementItem struct {
	Date          string   `json:"date"`
	Amount        string   `json:"amount"`
	Currency      string   `json:"currency"`
	Direction     string   `json:"direction"`
	Payee         string   `json:"payee"`
	Narration     string   `json:"narration"`
	PaymentMethod string   `json:"payment_method"`
	SourceFile    string   `json:"source_file"`
	AdapterID     string   `json:"adapter_id"`
	MergedFrom    []string `json:"merged_from,omitempty"`
}

// MatchedItem pairs a statement line with the ledger transaction it hit.
type MatchedItem struct {
	Statement       StatementItem `json:"statement"`
	LedgerDate      string        `json:"ledger_date"`
	LedgerPayee     string        `json:"ledger_payee"`
	LedgerNarration string        `json:"ledger_narration"`
	LedgerAccounts  []string      `json:"ledger_accounts"`
	// DateDeltaDays is statement date minus ledger date in whole days.
	DateDeltaDays int `json:"date_delta_days"`
}

// LedgerItem is one ledger transaction candidate.
type LedgerItem struct {
	Date      string   `json:"date"`
	Payee     string   `json:"payee"`
	Narration string   `json:"narration"`
	Amount    string   `json:"amount"`
	Currency  string   `json:"currency"`
	Accounts  []string `json:"accounts"`
}

// DedupedPair records a cross-channel duplicate that was merged away.
type DedupedPair struct {
	Kept    StatementItem `json:"kept"`
	Dropped StatementItem `json:"dropped"`
	Reason  string        `json:"reason"`
}

// Summary aggregates report counters and the covered statement date range.
type Summary struct {
	TotalRawItems        int    `json:"total_raw_items"`
	CrossChannelDeduped  int    `json:"cross_channel_deduped"`
	UniqueStatementItems int    `json:"unique_statement_items"`
	MatchedCount         int    `json:"matched_count"`
	MissingCount         int    `json:"missing_count"`
	ExtraCount           int    `json:"extra_count"`
	DateRangeFrom        string `json:"date_range_from"`
	DateRangeTo          string `json:"date_range_to"`
}

// Report is the complete reconciliation result.
type Report struct {
	Summary      Summary         `json:"summary"`
	Matched      []MatchedItem   `json:"matched"`
	Missing      []StatementItem `json:"missing"`
	Extra        []LedgerItem    `json:"extra"`
	DedupedPairs []DedupedPair   `json:"deduped_pairs"`
}

// workItem carries a statement item plus its parsed date and absolute amount.
type workItem struct {
	item    StatementItem
	date    time.Time
	amount  *big.Rat
	dropped bool
}

// ledgerWork carries a ledger candidate plus its parsed date and amount.
type ledgerWork struct {
	item   LedgerItem
	date   time.Time
	amount *big.Rat
	used   bool
	index  int
}

// Reconcile performs a read-only reconciliation of the given statement sources
// against an evaluated ledger. It never modifies the ledger or any file.
func Reconcile(evaluation ledger.Evaluation, sources []Source, opts Options) Report {
	window := opts.DateWindowDays
	if window <= 0 {
		window = defaultDateWindowDays
	}

	items := extractStatementItems(sources)
	rawCount := len(items)

	deduped := dedupeCrossChannel(items, window)

	unique := make([]*workItem, 0, len(deduped.kept))
	unique = append(unique, deduped.kept...)
	sortStatementItems(unique)

	candidates := extractLedgerItems(evaluation, opts.AccountFilter)
	sortLedgerItems(candidates)

	matched, missing := matchLedger(unique, candidates, window)

	report := Report{
		Matched:      matched,
		Missing:      missing,
		Extra:        collectExtra(unique, candidates, opts.AccountFilter),
		DedupedPairs: deduped.pairs,
	}
	if report.Matched == nil {
		report.Matched = []MatchedItem{}
	}
	if report.Missing == nil {
		report.Missing = []StatementItem{}
	}
	if report.Extra == nil {
		report.Extra = []LedgerItem{}
	}
	if report.DedupedPairs == nil {
		report.DedupedPairs = []DedupedPair{}
	}

	summary := Summary{
		TotalRawItems:        rawCount,
		CrossChannelDeduped:  rawCount - len(unique),
		UniqueStatementItems: len(unique),
		MatchedCount:         len(report.Matched),
		MissingCount:         len(report.Missing),
		ExtraCount:           len(report.Extra),
	}
	if len(unique) > 0 {
		summary.DateRangeFrom = unique[0].item.Date
		summary.DateRangeTo = unique[len(unique)-1].item.Date
		for _, item := range unique {
			if item.item.Date < summary.DateRangeFrom {
				summary.DateRangeFrom = item.item.Date
			}
			if item.item.Date > summary.DateRangeTo {
				summary.DateRangeTo = item.item.Date
			}
		}
	}
	report.Summary = summary
	return report
}

// extractStatementItems normalizes every source entry into a statement item.
func extractStatementItems(sources []Source) []*workItem {
	items := make([]*workItem, 0, len(sources))
	for _, src := range sources {
		for _, entry := range src.Entries {
			kind := strings.ToLower(strings.TrimSpace(entry.Type))
			if kind != "" && kind != "transaction" && kind != "txn" {
				continue
			}
			date, ok := parseStatementDate(entry.Date)
			if !ok {
				continue
			}
			amount, currency, ok := entryAmount(entry)
			if !ok {
				continue
			}
			payee := strings.TrimSpace(entry.Payee)
			narration := strings.TrimSpace(entry.Narration)
			item := StatementItem{
				Date:          date.Format("2006-01-02"),
				Amount:        formatRat(new(big.Rat).Abs(amount)),
				Currency:      currency,
				Direction:     classifyDirection(amount, payee, narration),
				Payee:         payee,
				Narration:     narration,
				PaymentMethod: extractPaymentMethod(entry.Comment),
				SourceFile:    src.Path,
				AdapterID:     src.AdapterID,
			}
			items = append(items, &workItem{
				item:   item,
				date:   date,
				amount: new(big.Rat).Abs(amount),
			})
		}
	}
	return items
}

// entryAmount reads the absolute amount and currency of an authoring entry,
// falling back to the first posting that carries an amount.
func entryAmount(entry authoring.Entry) (*big.Rat, string, bool) {
	currency := strings.ToUpper(strings.TrimSpace(entry.Currency))
	if amount, ok := parseAmount(entry.Amount); ok {
		if currency == "" {
			currency = postingCurrency(entry)
		}
		if currency == "" {
			currency = "CNY"
		}
		return amount, currency, true
	}
	// Prefer the funding account posting (Assets/Liabilities) so its sign
	// reflects cashflow direction: negative = expense, positive = income/refund/repayment.
	for _, posting := range entry.Postings {
		acct := strings.TrimSpace(posting.Account)
		if !strings.HasPrefix(acct, "Assets:") && !strings.HasPrefix(acct, "Liabilities:") {
			continue
		}
		amount, ok := parseAmount(posting.Amount)
		if !ok {
			continue
		}
		if currency == "" {
			currency = strings.ToUpper(strings.TrimSpace(posting.Currency))
		}
		if currency == "" {
			currency = "CNY"
		}
		return amount, currency, true
	}
	for _, posting := range entry.Postings {
		amount, ok := parseAmount(posting.Amount)
		if !ok {
			continue
		}
		if currency == "" {
			currency = strings.ToUpper(strings.TrimSpace(posting.Currency))
		}
		if currency == "" {
			currency = "CNY"
		}
		return amount, currency, true
	}
	return nil, "", false
}

func postingCurrency(entry authoring.Entry) string {
	for _, posting := range entry.Postings {
		if value := strings.ToUpper(strings.TrimSpace(posting.Currency)); value != "" {
			return value
		}
	}
	return ""
}

// extractPaymentMethod reads a "method:" prefixed token from an entry comment.
func extractPaymentMethod(comment string) string {
	index := strings.Index(comment, "method:")
	if index < 0 {
		return ""
	}
	rest := comment[index+len("method:"):]
	if stop := strings.IndexAny(rest, " \t\r\n,;"); stop >= 0 {
		rest = rest[:stop]
	}
	return strings.TrimSpace(rest)
}

// classifyDirection derives the statement direction from the signed amount and
// the payee/narration keywords.
func classifyDirection(amount *big.Rat, payee, narration string) string {
	text := strings.ToLower(payee + " " + narration)
	switch {
	case containsAny(text, "退款", "退货", "refund"):
		return DirectionRefund
	case containsAny(text, "还款", "repay"):
		return DirectionRepayment
	case containsAny(text, "工资", "收入", "salary", "income"):
		return DirectionIncome
	}
	if amount != nil && amount.Sign() < 0 {
		return DirectionExpense
	}
	return DirectionIncome
}

func containsAny(text string, needles ...string) bool {
	for _, needle := range needles {
		if strings.Contains(text, needle) {
			return true
		}
	}
	return false
}

type dedupeResult struct {
	kept  []*workItem
	pairs []DedupedPair
}

// dedupeCrossChannel merges wallet and credit-card duplicates that describe
// the same payment within the date window.
func dedupeCrossChannel(items []*workItem, window int) dedupeResult {
	wallets := make([]*workItem, 0, len(items))
	credits := make([]*workItem, 0, len(items))
	for _, item := range items {
		adapter := strings.ToLower(strings.TrimSpace(item.item.AdapterID))
		switch {
		case walletAdapters[adapter]:
			wallets = append(wallets, item)
		case creditAdapters[adapter]:
			credits = append(credits, item)
		}
	}
	sortStatementItems(wallets)

	pairs := make([]DedupedPair, 0)
	for _, wallet := range wallets {
		if wallet.dropped {
			continue
		}
		if wallet.item.Direction != DirectionExpense && wallet.item.Direction != DirectionRefund {
			continue
		}
		bestIndex := -1
		bestDelta := 0
		for index, credit := range credits {
			if credit.dropped {
				continue
			}
			if credit.item.Direction != wallet.item.Direction {
				continue
			}
			if !sameCurrency(wallet.item.Currency, credit.item.Currency) {
				continue
			}
			if wallet.amount.Cmp(credit.amount) != 0 {
				continue
			}
			delta := dayDelta(wallet.date, credit.date)
			if absInt(delta) > window {
				continue
			}
			if !channelsLinked(wallet.item, credit.item) {
				continue
			}
			if bestIndex < 0 || absInt(delta) < bestDelta {
				bestIndex = index
				bestDelta = absInt(delta)
			}
		}
		if bestIndex < 0 {
			continue
		}
		credit := credits[bestIndex]
		credit.dropped = true
		kept := wallet.item
		kept.MergedFrom = mergedChannels(wallet.item, credit.item)
		wallet.item = kept
		pairs = append(pairs, DedupedPair{
			Kept:    cloneItem(kept),
			Dropped: cloneItem(credit.item),
			Reason:  fmt.Sprintf("cross-channel %s+%s", strings.ToLower(wallet.item.AdapterID), strings.ToLower(credit.item.AdapterID)),
		})
	}

	kept := make([]*workItem, 0, len(items))
	for _, item := range items {
		if item.dropped {
			continue
		}
		kept = append(kept, item)
	}
	sortPairs(pairs)
	return dedupeResult{kept: kept, pairs: pairs}
}

// channelsLinked reports whether the wallet item's payment method or the credit
// item's narration ties the two channels together.
func channelsLinked(wallet, credit StatementItem) bool {
	walletAdapter := strings.ToLower(strings.TrimSpace(wallet.AdapterID))
	creditAdapter := strings.ToLower(strings.TrimSpace(credit.AdapterID))
	method := wallet.PaymentMethod
	if method != "" {
		if strings.Contains(method, "广发") && creditAdapter == "cgb-credit" {
			return true
		}
		if containsAny(method, "招商", "招行") && creditAdapter == "cmb-credit" {
			return true
		}
		if strings.Contains(method, "信用卡") && creditAdapters[creditAdapter] {
			return true
		}
	}
	summary := credit.Payee + " " + credit.Narration
	if walletAdapter == "wechat" && containsAny(summary, "财付通-", "财付通 -", "微信") {
		return true
	}
	if walletAdapter == "alipay" && containsAny(summary, "支付宝-", "支付宝 -") {
		return true
	}
	return false
}

func mergedChannels(wallet, credit StatementItem) []string {
	seen := map[string]bool{}
	merged := make([]string, 0, 2)
	for _, value := range []string{wallet.AdapterID, credit.AdapterID} {
		key := strings.ToLower(strings.TrimSpace(value))
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		merged = append(merged, value)
	}
	sort.Strings(merged)
	return merged
}

// extractLedgerItems converts evaluated ledger transactions into candidates.
func extractLedgerItems(evaluation ledger.Evaluation, accountFilter string) []*ledgerWork {
	filter := strings.TrimSpace(accountFilter)
	candidates := make([]*ledgerWork, 0, len(evaluation.Entries))
	for _, record := range evaluation.Entries {
		var transaction ledger.Transaction
		switch directive := record.Directive.(type) {
		case ledger.Transaction:
			transaction = directive
		case *ledger.Transaction:
			if directive == nil {
				continue
			}
			transaction = *directive
		default:
			continue
		}
		date, ok := ledgerDate(transaction.Date)
		if !ok {
			date, ok = ledgerDate(record.Date)
			if !ok {
				continue
			}
		}
		accounts := make([]string, 0, len(transaction.Postings))
		for _, posting := range transaction.Postings {
			accounts = append(accounts, posting.Account)
		}
		amount, currency, ok := primaryPosting(transaction, filter)
		if !ok {
			continue
		}
		candidates = append(candidates, &ledgerWork{
			item: LedgerItem{
				Date:      date.Format("2006-01-02"),
				Payee:     strings.TrimSpace(transaction.Payee),
				Narration: strings.TrimSpace(transaction.Narration),
				Amount:    formatRat(new(big.Rat).Abs(amount)),
				Currency:  currency,
				Accounts:  accounts,
			},
			date:   date,
			amount: new(big.Rat).Abs(amount),
			index:  len(candidates),
		})
	}
	return candidates
}

// primaryPosting picks the posting whose amount represents the transaction: the
// first posting matching the account filter when set, else the first posting
// that carries an explicit amount.
func primaryPosting(transaction ledger.Transaction, filter string) (*big.Rat, string, bool) {
	fallback := -1
	for index, posting := range transaction.Postings {
		if posting.Units == nil {
			continue
		}
		if filter != "" {
			if strings.Contains(posting.Account, filter) {
				if amount, ok := postingAmount(posting); ok {
					return amount, postingCurrencyOf(posting), true
				}
			}
			continue
		}
		if fallback < 0 {
			fallback = index
		}
	}
	if fallback >= 0 {
		posting := transaction.Postings[fallback]
		if amount, ok := postingAmount(posting); ok {
			return amount, postingCurrencyOf(posting), true
		}
	}
	return nil, "", false
}

func postingAmount(posting ledger.Posting) (*big.Rat, bool) {
	if posting.Units == nil {
		return nil, false
	}
	if posting.Units.Number.Rat != nil {
		return new(big.Rat).Set(posting.Units.Number.Rat), true
	}
	return parseAmount(posting.Units.Number.Raw)
}

func postingCurrencyOf(posting ledger.Posting) string {
	currency := strings.ToUpper(strings.TrimSpace(posting.Units.Currency))
	if currency == "" {
		currency = "CNY"
	}
	return currency
}

// matchLedger greedily pairs statement items with unused ledger candidates,
// preferring the smallest date distance.
func matchLedger(items []*workItem, candidates []*ledgerWork, window int) ([]MatchedItem, []StatementItem) {
	matched := make([]MatchedItem, 0, len(items))
	missing := make([]StatementItem, 0)
	for _, item := range items {
		best := -1
		bestDelta := 0
		for index, candidate := range candidates {
			if candidate.used {
				continue
			}
			if !sameCurrency(item.item.Currency, candidate.item.Currency) {
				continue
			}
			if item.amount.Cmp(candidate.amount) != 0 {
				continue
			}
			delta := dayDelta(item.date, candidate.date)
			if absInt(delta) > window {
				continue
			}
			if best < 0 || absInt(delta) < bestDelta {
				best = index
				bestDelta = absInt(delta)
			}
		}
		if best < 0 {
			missing = append(missing, cloneItem(item.item))
			continue
		}
		candidate := candidates[best]
		candidate.used = true
		matched = append(matched, MatchedItem{
			Statement:       cloneItem(item.item),
			LedgerDate:      candidate.item.Date,
			LedgerPayee:     candidate.item.Payee,
			LedgerNarration: candidate.item.Narration,
			LedgerAccounts:  append([]string(nil), candidate.item.Accounts...),
			DateDeltaDays:   dayDelta(candidate.date, item.date),
		})
	}
	return matched, missing
}

// collectExtra returns unused ledger transactions inside the statement date
// range that touch the requested account.
func collectExtra(items []*workItem, candidates []*ledgerWork, accountFilter string) []LedgerItem {
	filter := strings.TrimSpace(accountFilter)
	if filter == "" || len(items) == 0 {
		return []LedgerItem{}
	}
	from := items[0].date
	to := items[len(items)-1].date
	for _, item := range items {
		if item.date.Before(from) {
			from = item.date
		}
		if item.date.After(to) {
			to = item.date
		}
	}
	extra := make([]LedgerItem, 0)
	for _, candidate := range candidates {
		if candidate.used {
			continue
		}
		if candidate.date.Before(from) || candidate.date.After(to) {
			continue
		}
		if !accountMatches(candidate.item.Accounts, filter) {
			continue
		}
		extra = append(extra, LedgerItem{
			Date:      candidate.item.Date,
			Payee:     candidate.item.Payee,
			Narration: candidate.item.Narration,
			Amount:    candidate.item.Amount,
			Currency:  candidate.item.Currency,
			Accounts:  append([]string(nil), candidate.item.Accounts...),
		})
	}
	sort.SliceStable(extra, func(i, j int) bool {
		if extra[i].Date != extra[j].Date {
			return extra[i].Date < extra[j].Date
		}
		if extra[i].Amount != extra[j].Amount {
			return extra[i].Amount < extra[j].Amount
		}
		return extra[i].Payee < extra[j].Payee
	})
	return extra
}

func accountMatches(accounts []string, filter string) bool {
	for _, account := range accounts {
		if strings.Contains(account, filter) {
			return true
		}
	}
	return false
}

func sortStatementItems(items []*workItem) {
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i].item, items[j].item
		if a.Date != b.Date {
			return a.Date < b.Date
		}
		if a.Amount != b.Amount {
			return a.Amount < b.Amount
		}
		if a.Payee != b.Payee {
			return a.Payee < b.Payee
		}
		if a.Narration != b.Narration {
			return a.Narration < b.Narration
		}
		return a.AdapterID < b.AdapterID
	})
}

func sortLedgerItems(items []*ledgerWork) {
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i].item, items[j].item
		if a.Date != b.Date {
			return a.Date < b.Date
		}
		if a.Amount != b.Amount {
			return a.Amount < b.Amount
		}
		return a.Payee < b.Payee
	})
}

func sortPairs(pairs []DedupedPair) {
	sort.SliceStable(pairs, func(i, j int) bool {
		a, b := pairs[i], pairs[j]
		if a.Kept.Date != b.Kept.Date {
			return a.Kept.Date < b.Kept.Date
		}
		if a.Kept.Amount != b.Kept.Amount {
			return a.Kept.Amount < b.Kept.Amount
		}
		if a.Dropped.AdapterID != b.Dropped.AdapterID {
			return a.Dropped.AdapterID < b.Dropped.AdapterID
		}
		return a.Dropped.Date < b.Dropped.Date
	})
}

func cloneItem(item StatementItem) StatementItem {
	clone := item
	if len(item.MergedFrom) > 0 {
		clone.MergedFrom = append([]string(nil), item.MergedFrom...)
	}
	return clone
}

func sameCurrency(a, b string) bool {
	return strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b))
}

func dayDelta(from, to time.Time) int {
	return int(to.Sub(from).Hours() / 24)
}

func absInt(value int) int {
	if value < 0 {
		return -value
	}
	return value
}

func parseStatementDate(text string) (time.Time, bool) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return time.Time{}, false
	}
	parsed, err := time.Parse("2006-01-02", trimmed)
	if err != nil {
		return time.Time{}, false
	}
	return parsed, true
}

func ledgerDate(date ledger.Date) (time.Time, bool) {
	if date.Year > 0 && date.Month >= 1 && date.Month <= 12 && date.Day >= 1 && date.Day <= 31 {
		value := time.Date(date.Year, time.Month(date.Month), date.Day, 0, 0, 0, 0, time.UTC)
		if value.Year() == date.Year && int(value.Month()) == date.Month && value.Day() == date.Day {
			return value, true
		}
	}
	if parsed, ok := parseStatementDate(date.Raw); ok {
		return parsed, true
	}
	return time.Time{}, false
}

// parseAmount parses an exact decimal amount, tolerating thousands separators.
func parseAmount(text string) (*big.Rat, bool) {
	trimmed := strings.TrimSpace(text)
	trimmed = strings.ReplaceAll(trimmed, ",", "")
	trimmed = strings.ReplaceAll(trimmed, "_", "")
	if trimmed == "" {
		return nil, false
	}
	value := new(big.Rat)
	if _, ok := value.SetString(trimmed); !ok {
		return nil, false
	}
	return value, true
}

// formatRat renders an exact rational as a plain decimal without trailing
// zeros, falling back to six decimals for non-terminating values.
func formatRat(value *big.Rat) string {
	if value == nil {
		return "0"
	}
	if value.IsInt() {
		return value.Num().String()
	}
	denominator := new(big.Int).Set(value.Denom())
	two := big.NewInt(2)
	five := big.NewInt(5)
	mod := new(big.Int)
	scale := 0
	for {
		if mod.Mod(denominator, two).Sign() == 0 {
			denominator.Div(denominator, two)
			scale++
			continue
		}
		if mod.Mod(denominator, five).Sign() == 0 {
			denominator.Div(denominator, five)
			scale++
			continue
		}
		break
	}
	if denominator.Cmp(big.NewInt(1)) == 0 {
		text := value.FloatString(scale)
		if strings.Contains(text, ".") {
			text = strings.TrimRight(strings.TrimRight(text, "0"), ".")
		}
		return text
	}
	text := strings.TrimRight(strings.TrimRight(value.FloatString(6), "0"), ".")
	if text == "" || text == "-" {
		return "0"
	}
	return text
}
