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
	"unicode"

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

const (
	defaultDateWindowDays   = 2
	refundPairWindowDays    = 14
	refundGatewayWindowDays = 3
	amountDiffTolerance     = "1.00"
	cardPeriodReason        = "card_period_covered"
)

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
	// From and To optionally clip statement items and extra ledger entries to
	// the inclusive [From, To] date range (YYYY-MM-DD).
	From string `json:"from,omitempty"`
	To   string `json:"to,omitempty"`
	// ExcludeCardPassthrough routes wallet items paid by a credit card directly
	// into Report.Deferred.
	ExcludeCardPassthrough bool `json:"exclude_card_passthrough,omitempty"`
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

// AmountDiffItem records a statement line and a ledger posting whose amounts
// differ by a small tolerance while matching in currency, date and direction.
type AmountDiffItem struct {
	Statement       StatementItem `json:"statement"`
	LedgerDate      string        `json:"ledger_date"`
	LedgerPayee     string        `json:"ledger_payee"`
	LedgerNarration string        `json:"ledger_narration"`
	LedgerAmount    string        `json:"ledger_amount"`
	Currency        string        `json:"currency"`
	Diff            string        `json:"diff"`
	LedgerAccounts  []string      `json:"ledger_accounts"`
	DateDeltaDays   int           `json:"date_delta_days"`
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

// OffsetPair records a full refund that cancelled an expense statement line.
type OffsetPair struct {
	Expense StatementItem `json:"expense"`
	Refund  StatementItem `json:"refund"`
}

// Summary aggregates report counters and the covered statement date range.
type Summary struct {
	TotalRawItems        int    `json:"total_raw_items"`
	CrossChannelDeduped  int    `json:"cross_channel_deduped"`
	UniqueStatementItems int    `json:"unique_statement_items"`
	MatchedCount         int    `json:"matched_count"`
	MissingCount         int    `json:"missing_count"`
	ExtraCount           int    `json:"extra_count"`
	OffsetRefundCount    int    `json:"offset_refund_count"`
	AmountDiffCount      int    `json:"amount_diff_count"`
	DeferredCount        int    `json:"deferred_count"`
	DateRangeFrom        string `json:"date_range_from"`
	DateRangeTo          string `json:"date_range_to"`
}

// Report is the complete reconciliation result.
type Report struct {
	Summary       Summary          `json:"summary"`
	Matched       []MatchedItem    `json:"matched"`
	Missing       []StatementItem  `json:"missing"`
	Extra         []LedgerItem     `json:"extra"`
	DedupedPairs  []DedupedPair    `json:"deduped_pairs"`
	OffsetRefunds []OffsetPair     `json:"offset_refunds"`
	AmountDiffs   []AmountDiffItem `json:"amount_diffs"`
	Deferred      []StatementItem  `json:"deferred"`
}

// workItem carries a statement item plus its parsed date and absolute amount.
type workItem struct {
	item                 StatementItem
	date                 time.Time
	amount               *big.Rat
	dropped              bool
	deferred             bool
	passthroughUncovered bool
	consumed             bool
	claimed              bool
}

// ledgerWork carries one posting-level ledger candidate slot.
type ledgerWork struct {
	item      LedgerItem
	account   string
	date      time.Time
	amount    *big.Rat // absolute value used for matching
	signed    *big.Rat
	currency  string
	used      bool
	balancing bool
	index     int
}

type dateRange struct {
	from time.Time
	to   time.Time
}

// Reconcile performs a read-only reconciliation of the given statement sources
// against an evaluated ledger. It never modifies the ledger or any file.
func Reconcile(evaluation ledger.Evaluation, sources []Source, opts Options) Report {
	window := opts.DateWindowDays
	if window <= 0 {
		window = defaultDateWindowDays
	}

	fromOpt, hasFrom := parseStatementDate(opts.From)
	toOpt, hasTo := parseStatementDate(opts.To)

	items := extractStatementItems(sources)
	if hasFrom || hasTo {
		items = clipStatementItems(items, fromOpt, hasFrom, toOpt, hasTo)
	}
	rawCount := len(items)

	ranges := creditChannelRanges(items, window)
	deduped := dedupeCrossChannel(items, window, opts, ranges)

	unique := make([]*workItem, 0, len(deduped.kept))
	unique = append(unique, deduped.kept...)
	sortStatementItems(unique)

	candidates := extractLedgerItems(evaluation, opts.AccountFilter)
	sortLedgerItems(candidates)

	matched, remaining := matchLedger(unique, candidates, window)

	offsets, remaining := offsetFullRefunds(remaining)
	partialMatched, remaining := matchPartialRefunds(remaining, candidates, window)
	matched = append(matched, partialMatched...)
	amountDiffs, remaining := matchAmountDiffs(remaining, candidates, window)

	missing := make([]StatementItem, 0, len(remaining))
	for _, item := range remaining {
		if item.consumed {
			continue
		}
		missing = append(missing, cloneItem(item.item))
	}

	deferred := make([]StatementItem, 0)
	for _, item := range unique {
		if item.deferred {
			deferred = append(deferred, cloneItem(item.item))
		}
	}

	report := Report{
		Matched:       matched,
		Missing:       missing,
		Extra:         collectExtra(unique, candidates, opts, fromOpt, hasFrom, toOpt, hasTo),
		DedupedPairs:  deduped.pairs,
		OffsetRefunds: offsets,
		AmountDiffs:   amountDiffs,
		Deferred:      deferred,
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
	if report.OffsetRefunds == nil {
		report.OffsetRefunds = []OffsetPair{}
	}
	if report.AmountDiffs == nil {
		report.AmountDiffs = []AmountDiffItem{}
	}
	if report.Deferred == nil {
		report.Deferred = []StatementItem{}
	}

	summary := Summary{
		TotalRawItems:        rawCount,
		CrossChannelDeduped:  rawCount - len(unique),
		UniqueStatementItems: len(unique),
		MatchedCount:         len(report.Matched),
		MissingCount:         len(report.Missing),
		ExtraCount:           len(report.Extra),
		OffsetRefundCount:    len(report.OffsetRefunds),
		AmountDiffCount:      len(report.AmountDiffs),
		DeferredCount:        len(report.Deferred),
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

func clipStatementItems(items []*workItem, from time.Time, hasFrom bool, to time.Time, hasTo bool) []*workItem {
	kept := make([]*workItem, 0, len(items))
	for _, item := range items {
		if hasFrom && item.date.Before(from) {
			continue
		}
		if hasTo && item.date.After(to) {
			continue
		}
		kept = append(kept, item)
	}
	return kept
}

func creditChannelRanges(items []*workItem, window int) map[string]dateRange {
	ranges := make(map[string]dateRange)
	for _, item := range items {
		adapter := strings.ToLower(strings.TrimSpace(item.item.AdapterID))
		if !creditAdapters[adapter] {
			continue
		}
		current, ok := ranges[adapter]
		if !ok || item.date.Before(current.from) {
			current.from = item.date
		}
		if !ok || item.date.After(current.to) {
			current.to = item.date
		}
		ranges[adapter] = current
	}
	for adapter, current := range ranges {
		current.from = current.from.AddDate(0, 0, -window)
		current.to = current.to.AddDate(0, 0, window)
		ranges[adapter] = current
	}
	return ranges
}

func withinRange(date time.Time, r dateRange) bool {
	return !date.Before(r.from) && !date.After(r.to)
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
// Whitespace after "method:" is trimmed first, then the value is truncated at
// CR, LF or ';' while preserving spaces inside the method name.
func extractPaymentMethod(comment string) string {
	index := strings.Index(comment, "method:")
	if index < 0 {
		return ""
	}
	rest := comment[index+len("method:"):]
	rest = strings.TrimSpace(rest)
	if stop := strings.IndexAny(rest, "\r\n;"); stop >= 0 {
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

func isCardPassthrough(item StatementItem) bool {
	adapter := strings.ToLower(strings.TrimSpace(item.AdapterID))
	if !walletAdapters[adapter] {
		return false
	}
	return containsAny(item.PaymentMethod, "信用卡", "广发", "招行", "招商")
}

func creditTargetsForMethod(method string) []string {
	targets := make([]string, 0, 2)
	if strings.Contains(method, "广发") {
		targets = append(targets, "cgb-credit")
	}
	if containsAny(method, "招行", "招商") {
		targets = append(targets, "cmb-credit")
	}
	if len(targets) == 0 && strings.Contains(method, "信用卡") {
		targets = append(targets, "cgb-credit", "cmb-credit")
	}
	return targets
}

func targetContains(targets []string, adapter string) bool {
	for _, target := range targets {
		if target == adapter {
			return true
		}
	}
	return false
}

// dedupeCrossChannel merges wallet and credit-card duplicates that describe
// the same payment within the date window, and routes card-passthrough wallet
// items according to the imported credit card statement periods.
func dedupeCrossChannel(items []*workItem, window int, opts Options, ranges map[string]dateRange) dedupeResult {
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

	// Credit card passthrough routing.
	for _, wallet := range wallets {
		if wallet.dropped {
			continue
		}
		if !isCardPassthrough(wallet.item) {
			continue
		}
		if opts.ExcludeCardPassthrough {
			wallet.deferred = true
			continue
		}
		targets := creditTargetsForMethod(wallet.item.PaymentMethod)
		covered := false
		for _, target := range targets {
			if r, ok := ranges[target]; ok && withinRange(wallet.date, r) {
				covered = true
				break
			}
		}
		if !covered {
			wallet.passthroughUncovered = true
			continue
		}
		bestIndex := -1
		bestDelta := 0
		for index, credit := range credits {
			if credit.dropped || credit.claimed {
				continue
			}
			creditAdapter := strings.ToLower(strings.TrimSpace(credit.item.AdapterID))
			if !targetContains(targets, creditAdapter) {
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
			if bestIndex < 0 || absInt(delta) < bestDelta {
				bestIndex = index
				bestDelta = absInt(delta)
			}
		}
		if bestIndex < 0 {
			wallet.dropped = true
			pairs = append(pairs, DedupedPair{
				Kept:    cloneItem(wallet.item),
				Dropped: cloneItem(wallet.item),
				Reason:  cardPeriodReason,
			})
			continue
		}
		credit := credits[bestIndex]
		credit.claimed = true
		merged := credit.item
		if wallet.item.Payee != "" {
			merged.Payee = wallet.item.Payee
		}
		if wallet.item.Narration != "" {
			merged.Narration = wallet.item.Narration
		}
		if merged.PaymentMethod == "" {
			merged.PaymentMethod = wallet.item.PaymentMethod
		}
		merged.MergedFrom = mergedChannels(wallet.item, credit.item)
		credit.item = merged
		wallet.dropped = true
		pairs = append(pairs, DedupedPair{
			Kept:    cloneItem(merged),
			Dropped: cloneItem(wallet.item),
			Reason:  fmt.Sprintf("cross-channel %s+%s", strings.ToLower(credit.item.AdapterID), strings.ToLower(wallet.item.AdapterID)),
		})
	}

	// Generic wallet-credit dedupe for non card-passthrough wallet items.
	for _, wallet := range wallets {
		if wallet.dropped {
			continue
		}
		if isCardPassthrough(wallet.item) {
			continue
		}
		if wallet.item.Direction != DirectionExpense && wallet.item.Direction != DirectionRefund {
			continue
		}
		bestIndex := -1
		bestDelta := 0
		for index, credit := range credits {
			if credit.dropped || credit.claimed {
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
		credit.claimed = true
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

// extractLedgerItems converts evaluated ledger transactions into posting-level
// candidate slots: each funding posting (Assets/Liabilities) becomes an
// independent slot, falling back to all non-zero postings when none exists.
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
		balancing := strings.Contains(transaction.Narration, "配平")
		for _, posting := range transaction.Postings {
			if strings.Contains(posting.Account, "Equity:CapitalBalancing") {
				balancing = true
				break
			}
		}
		type slot struct {
			account  string
			amount   *big.Rat
			currency string
		}
		funding := make([]slot, 0, len(transaction.Postings))
		others := make([]slot, 0, len(transaction.Postings))
		for _, posting := range transaction.Postings {
			amount, ok := postingAmount(posting)
			if !ok || amount.Sign() == 0 {
				continue
			}
			entry := slot{account: posting.Account, amount: amount, currency: postingCurrencyOf(posting)}
			if strings.HasPrefix(posting.Account, "Assets:") || strings.HasPrefix(posting.Account, "Liabilities:") {
				funding = append(funding, entry)
			} else {
				others = append(others, entry)
			}
		}
		slots := funding
		if len(slots) == 0 {
			slots = others
		}
		for _, current := range slots {
			if filter != "" && !strings.Contains(current.account, filter) {
				continue
			}
			abs := new(big.Rat).Abs(current.amount)
			candidates = append(candidates, &ledgerWork{
				item: LedgerItem{
					Date:      date.Format("2006-01-02"),
					Payee:     strings.TrimSpace(transaction.Payee),
					Narration: strings.TrimSpace(transaction.Narration),
					Amount:    formatRat(abs),
					Currency:  current.currency,
					Accounts:  accounts,
				},
				account:   current.account,
				date:      date,
				amount:    abs,
				signed:    new(big.Rat).Set(current.amount),
				currency:  current.currency,
				balancing: balancing,
				index:     len(candidates),
			})
		}
	}
	return candidates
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

// matchLedger greedily pairs statement items with unused ledger posting slots,
// preferring the smallest date distance.
func matchLedger(items []*workItem, candidates []*ledgerWork, window int) ([]MatchedItem, []*workItem) {
	matched := make([]MatchedItem, 0, len(items))
	remaining := make([]*workItem, 0, len(items))
	for _, item := range items {
		if item.deferred {
			continue
		}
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
			if item.passthroughUncovered {
				item.deferred = true
				continue
			}
			remaining = append(remaining, item)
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
	return matched, remaining
}

func normalizeMerchant(text string) string {
	cleaned := text
	for _, token := range []string{"(消费)", "(退款)", "(还款)", "（消费）", "（退款）", "（还款）"} {
		cleaned = strings.ReplaceAll(cleaned, token, "")
	}
	cleaned = strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, cleaned)
	return strings.ToLower(strings.TrimSpace(cleaned))
}

func merchantKey(item StatementItem) string {
	key := normalizeMerchant(item.Payee)
	if key == "" {
		key = normalizeMerchant(item.Narration)
	}
	return key
}

func sameAdapter(a, b string) bool {
	return strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b))
}

func isRefundLike(item StatementItem) bool {
	if item.Direction == DirectionRefund {
		return true
	}
	if item.Direction != DirectionIncome {
		return false
	}
	adapter := strings.ToLower(strings.TrimSpace(item.AdapterID))
	if creditAdapters[adapter] {
		return true
	}
	return containsAny(strings.ToLower(item.Payee+" "+item.Narration), "退款", "退货", "refund")
}

// gatewayPrefix returns the normalized payment gateway prefix of text: the
// non-empty part before the first ASCII or full-width hyphen.
func gatewayPrefix(text string) string {
	trimmed := strings.TrimSpace(text)
	index := strings.IndexAny(trimmed, "-－")
	if index <= 0 {
		return ""
	}
	prefix := strings.ToLower(strings.TrimSpace(trimmed[:index]))
	return prefix
}

func itemGatewayPrefix(item StatementItem) string {
	if prefix := gatewayPrefix(item.Payee); prefix != "" {
		return prefix
	}
	return gatewayPrefix(item.Narration)
}

func sameGatewayPrefix(a, b StatementItem) bool {
	prefix := itemGatewayPrefix(a)
	if prefix == "" {
		return false
	}
	return prefix == itemGatewayPrefix(b)
}

// offsetFullRefunds cancels equal-amount expense/refund pairs: same channel,
// same normalized merchant within 14 days, or same payment gateway prefix
// within 3 days.
func offsetFullRefunds(items []*workItem) ([]OffsetPair, []*workItem) {
	pairs := make([]OffsetPair, 0)
	for i, expense := range items {
		if expense.consumed || expense.item.Direction != DirectionExpense {
			continue
		}
		expenseKey := merchantKey(expense.item)
		if expenseKey == "" {
			continue
		}
		best := -1
		bestDelta := 0
		for j, refund := range items {
			if i == j || refund.consumed || !isRefundLike(refund.item) {
				continue
			}
			if !sameAdapter(expense.item.AdapterID, refund.item.AdapterID) {
				continue
			}
			if !sameCurrency(expense.item.Currency, refund.item.Currency) {
				continue
			}
			if expense.amount.Cmp(refund.amount) != 0 {
				continue
			}
			merchantMatch := merchantKey(refund.item) == expenseKey
			gatewayMatch := sameGatewayPrefix(expense.item, refund.item)
			allowedWindow := 0
			if merchantMatch {
				allowedWindow = refundPairWindowDays
			}
			if gatewayMatch && refundGatewayWindowDays > allowedWindow {
				allowedWindow = refundGatewayWindowDays
			}
			if allowedWindow == 0 {
				continue
			}
			delta := absInt(dayDelta(expense.date, refund.date))
			if delta > allowedWindow {
				continue
			}
			if best < 0 || delta < bestDelta {
				best = j
				bestDelta = delta
			}
		}
		if best < 0 {
			continue
		}
		refund := items[best]
		expense.consumed = true
		refund.consumed = true
		pairs = append(pairs, OffsetPair{
			Expense: cloneItem(expense.item),
			Refund:  cloneItem(refund.item),
		})
	}
	leftover := make([]*workItem, 0, len(items))
	for _, item := range items {
		if item.consumed {
			continue
		}
		leftover = append(leftover, item)
	}
	return pairs, leftover
}

// matchPartialRefunds nets partial refunds against an expense and matches the
// net amount to an unused ledger posting.
func matchPartialRefunds(items []*workItem, candidates []*ledgerWork, window int) ([]MatchedItem, []*workItem) {
	matched := make([]MatchedItem, 0)
	for _, expense := range items {
		if expense.consumed || expense.item.Direction != DirectionExpense {
			continue
		}
		expenseKey := merchantKey(expense.item)
		if expenseKey == "" {
			continue
		}
		refunds := make([]*workItem, 0)
		for _, refund := range items {
			if refund == expense || refund.consumed || !isRefundLike(refund.item) {
				continue
			}
			if !sameAdapter(expense.item.AdapterID, refund.item.AdapterID) {
				continue
			}
			if !sameCurrency(expense.item.Currency, refund.item.Currency) {
				continue
			}
			if merchantKey(refund.item) != expenseKey {
				continue
			}
			if absInt(dayDelta(expense.date, refund.date)) > refundPairWindowDays {
				continue
			}
			refunds = append(refunds, refund)
		}
		if len(refunds) == 0 {
			continue
		}
		sum := new(big.Rat)
		for _, refund := range refunds {
			sum.Add(sum, refund.amount)
		}
		net := new(big.Rat).Sub(expense.amount, sum)
		if net.Sign() <= 0 {
			continue
		}
		best := -1
		bestDelta := 0
		for index, candidate := range candidates {
			if candidate.used {
				continue
			}
			if !sameCurrency(expense.item.Currency, candidate.item.Currency) {
				continue
			}
			if candidate.amount.Cmp(net) != 0 {
				continue
			}
			delta := dayDelta(expense.date, candidate.date)
			if absInt(delta) > window {
				continue
			}
			if best < 0 || absInt(delta) < bestDelta {
				best = index
				bestDelta = absInt(delta)
			}
		}
		if best < 0 {
			continue
		}
		candidate := candidates[best]
		candidate.used = true
		expense.consumed = true
		for _, refund := range refunds {
			refund.consumed = true
		}
		matched = append(matched, MatchedItem{
			Statement:       cloneItem(expense.item),
			LedgerDate:      candidate.item.Date,
			LedgerPayee:     candidate.item.Payee,
			LedgerNarration: candidate.item.Narration,
			LedgerAccounts:  append([]string(nil), candidate.item.Accounts...),
			DateDeltaDays:   dayDelta(candidate.date, expense.date),
		})
	}
	leftover := make([]*workItem, 0, len(items))
	for _, item := range items {
		if item.consumed {
			continue
		}
		leftover = append(leftover, item)
	}
	return matched, leftover
}

func ledgerDirection(candidate *ledgerWork) string {
	if candidate.signed == nil {
		return ""
	}
	if candidate.signed.Sign() < 0 {
		return DirectionExpense
	}
	if candidate.signed.Sign() > 0 {
		return DirectionRefund
	}
	return ""
}

func statementDirectionGroup(direction string) string {
	switch direction {
	case DirectionExpense:
		return DirectionExpense
	case DirectionRefund, DirectionIncome:
		return DirectionRefund
	default:
		return ""
	}
}

// matchAmountDiffs greedily pairs remaining statement items with unused ledger
// postings whose amounts differ by at most 1.00, preferring smaller amount
// differences and then smaller date distances.
func matchAmountDiffs(items []*workItem, candidates []*ledgerWork, window int) ([]AmountDiffItem, []*workItem) {
	tolerance, ok := parseAmount(amountDiffTolerance)
	if !ok {
		tolerance = big.NewRat(1, 1)
	}
	type diffCandidate struct {
		itemIndex int
		candIndex int
		diff      *big.Rat
		dateDelta int
	}
	pairs := make([]diffCandidate, 0)
	for i, item := range items {
		if item.consumed || item.deferred {
			continue
		}
		group := statementDirectionGroup(item.item.Direction)
		if group == "" {
			continue
		}
		for index, candidate := range candidates {
			if candidate.used || candidate.balancing {
				continue
			}
			if !sameCurrency(item.item.Currency, candidate.item.Currency) {
				continue
			}
			ledgerGroup := statementDirectionGroup(ledgerDirection(candidate))
			if ledgerGroup != group {
				continue
			}
			delta := dayDelta(item.date, candidate.date)
			if absInt(delta) > window {
				continue
			}
			diff := new(big.Rat).Sub(item.amount, candidate.amount)
			absDiff := new(big.Rat).Abs(diff)
			if absDiff.Sign() == 0 || absDiff.Cmp(tolerance) > 0 {
				continue
			}
			pairs = append(pairs, diffCandidate{
				itemIndex: i,
				candIndex: index,
				diff:      diff,
				dateDelta: absInt(delta),
			})
		}
	}
	sort.SliceStable(pairs, func(i, j int) bool {
		a, b := pairs[i], pairs[j]
		aAbs := new(big.Rat).Abs(a.diff)
		bAbs := new(big.Rat).Abs(b.diff)
		if cmp := aAbs.Cmp(bAbs); cmp != 0 {
			return cmp < 0
		}
		if a.dateDelta != b.dateDelta {
			return a.dateDelta < b.dateDelta
		}
		aItem := items[a.itemIndex]
		bItem := items[b.itemIndex]
		if aItem.item.Date != bItem.item.Date {
			return aItem.item.Date < bItem.item.Date
		}
		return aItem.item.Payee < bItem.item.Payee
	})
	diffs := make([]AmountDiffItem, 0)
	for _, pair := range pairs {
		item := items[pair.itemIndex]
		candidate := candidates[pair.candIndex]
		if item.consumed || candidate.used {
			continue
		}
		item.consumed = true
		candidate.used = true
		diffText := formatRat(pair.diff)
		if pair.diff.Sign() > 0 {
			diffText = "+" + diffText
		}
		diffs = append(diffs, AmountDiffItem{
			Statement:       cloneItem(item.item),
			LedgerDate:      candidate.item.Date,
			LedgerPayee:     candidate.item.Payee,
			LedgerNarration: candidate.item.Narration,
			LedgerAmount:    candidate.item.Amount,
			Currency:        item.item.Currency,
			Diff:            diffText,
			LedgerAccounts:  append([]string(nil), candidate.item.Accounts...),
			DateDeltaDays:   dayDelta(candidate.date, item.date),
		})
	}
	leftover := make([]*workItem, 0, len(items))
	for _, item := range items {
		if item.consumed {
			continue
		}
		leftover = append(leftover, item)
	}
	return diffs, leftover
}

// collectExtra returns unused ledger posting slots inside the requested date
// range that touch the requested account, skipping capital-balancing entries.
func collectExtra(items []*workItem, candidates []*ledgerWork, opts Options, fromOpt time.Time, hasFrom bool, toOpt time.Time, hasTo bool) []LedgerItem {
	filter := strings.TrimSpace(opts.AccountFilter)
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
	if hasFrom {
		from = fromOpt
	}
	if hasTo {
		to = toOpt
	}
	if from.After(to) {
		return []LedgerItem{}
	}
	extra := make([]LedgerItem, 0)
	for _, candidate := range candidates {
		if candidate.used || candidate.balancing {
			continue
		}
		if candidate.date.Before(from) || candidate.date.After(to) {
			continue
		}
		if !accountMatches([]string{candidate.account}, filter) {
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
